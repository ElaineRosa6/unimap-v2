// Package evidence 保存"由调用方搜到、再回填给我们"的线索。
//
// 这些线索不是本服务搜出来的：服务端不发任何搜索引擎请求，也拿不到原始响应。所以
// 每条记录都带来源标识与不确定性说明；去重按规范化后的 URL 做；同一个 URL 的多次
// 命中各留一条 sighting（谁、在什么时候、用哪条查询看到的），"来源与时间可查"才
// 是真的可查，而不是只剩最后一次。
//
// 存储是一个按行追加的 JSONL 文件，落在配置的持久化目录下。这样单次追加是原子的，
// 也不会因为进程中途退出而丢掉整份线索；超出保留期或条数上限时整体重写一次。
package evidence

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// SourceAIClientSearch 是所有回填记录的来源标识：这些线索来自调用方自己的搜索，
	// 不是本服务发起的查询。
	SourceAIClientSearch = "ai_client_search"
	// Caveat 跟着每条记录一起返回，防止调用方把"回填进来的候选"当成已核实的事实。
	Caveat = "This lead came from the calling client's own search, not from this service: it may be incomplete and it is not reproducible, because the server never sent the query and keeps no raw response. Treat it as a candidate to verify."
	// FileName 是线索日志的文件名，放在持久化目录的 evidence 子目录下。
	FileName = "leads.jsonl"
	// DefaultMaxEntriesPerCall 是单次回填的条数上限的内置默认值：一次塞进几千条
	// 既写不动也审不了。可被 evidence.max_entries_per_call 覆盖。
	DefaultMaxEntriesPerCall = 1000
)

// Entry 是一次回填里的一条命中。字段名与回填契约一致。
type Entry struct {
	// Query 是产生这条命中的查询语句；它是来源的一部分，不能空。
	Query string
	// URL 是命中的地址。
	URL string
	// Title / Snippet 是搜索后端给出的标题与摘要，可以为空。
	Title   string
	Snippet string
	// FoundAt 是调用方看到这条结果的时间；为零表示调用方没给，这时按入库时间记，
	// 并把 FoundAtReported 置为 false，而不是假装问到了时间。
	FoundAt time.Time
	// Client 是执行这次搜索的客户端标识（例如 codex/1.2.3 或某个搜索 MCP 的名字）。
	Client string
}

// Sighting 是落盘的一条记录：一次回填里的一次命中。
type Sighting struct {
	URL             string    `json:"url"`
	NormalizedURL   string    `json:"normalized_url"`
	Query           string    `json:"query"`
	Title           string    `json:"title,omitempty"`
	Snippet         string    `json:"snippet,omitempty"`
	FoundAt         time.Time `json:"found_at"`
	FoundAtReported bool      `json:"found_at_reported"`
	Client          string    `json:"client,omitempty"`
	RecordedAt      time.Time `json:"recorded_at"`
	Source          string    `json:"source"`
	Caveat          string    `json:"caveat"`
}

// Lead 是一个去重后的线索：同一个 URL 的历次命中合在一起。
type Lead struct {
	NormalizedURL string    `json:"normalized_url"`
	URL           string    `json:"url"`
	Sightings     int       `json:"sightings"`
	Queries       []string  `json:"queries"`
	Clients       []string  `json:"clients"`
	FirstSeenAt   time.Time `json:"first_seen_at"`
	LastSeenAt    time.Time `json:"last_seen_at"`
	Title         string    `json:"title,omitempty"`
	Snippet       string    `json:"snippet,omitempty"`
	Source        string    `json:"source"`
	Caveat        string    `json:"caveat"`
}

// RejectedEntry 说明第 index 条为什么不能入库。
type RejectedEntry struct {
	Index  int    `json:"index"`
	URL    string `json:"url,omitempty"`
	Reason string `json:"reason"`
}

// Warning 说明第 index 条能入库、但有一处要提醒的地方（例如时间格式不对）。
type Warning struct {
	Index   int    `json:"index"`
	Message string `json:"message"`
}

// RecordResult 是一次回填的完整结果。
type RecordResult struct {
	// Received 是本批收到的条数。
	Received int `json:"received"`
	// Stored 是本批真正落盘的条数（含同一 URL 的重复命中：重复也仍然是证据）。
	Stored int `json:"stored"`
	// Duplicates 是本批里 URL 已经见过的条数，Stored 与它并不互斥。
	Duplicates int `json:"duplicates"`
	// NewLeads 是本批首次出现的 URL 数。
	NewLeads int `json:"new_leads"`
	// KnownLeads 是入库后线索库里的去重总数。
	KnownLeads int             `json:"known_leads"`
	Rejected   []RejectedEntry `json:"rejected,omitempty"`
	Warnings   []Warning       `json:"warnings,omitempty"`
	// Leads 是本批涉及到的线索（含历史命中），按最近一次命中时间倒序。
	Leads  []Lead `json:"leads"`
	Source string `json:"source"`
	Caveat string `json:"caveat"`
}

// Store 是线索库。它只有本地文件，没有远端。
type Store struct {
	path       string
	retention  time.Duration
	maxRecords int
	// maxEntriesPerCall 是单次回填的条数上限。它是对外契约的一部分：调用方一次
	// 交多少条由它决定，超了整批被拒，所以必须能按部署调。
	maxEntriesPerCall int

	mu        sync.Mutex
	loaded    bool
	sightings []Sighting
}

// Option 覆盖 Store 的默认行为。
type Option func(*Store)

// WithMaxEntriesPerCall 设置单次回填的条数上限，对应
// evidence.max_entries_per_call。<=0 表示用内置默认值。
func WithMaxEntriesPerCall(n int) Option {
	return func(s *Store) {
		if n > 0 {
			s.maxEntriesPerCall = n
		}
	}
}

// NewStore 建一个线索库。directory 为空时报错由调用方处理（Record 会返回错误）；
// retentionDays / maxRecords 非正数时按 30 天、1000 条处理。
func NewStore(directory string, retentionDays, maxRecords int, opts ...Option) *Store {
	if retentionDays <= 0 {
		retentionDays = 30
	}
	if maxRecords <= 0 {
		maxRecords = 1000
	}
	store := &Store{
		path:              filepath.Join(directory, FileName),
		retention:         time.Duration(retentionDays) * 24 * time.Hour,
		maxRecords:        maxRecords,
		maxEntriesPerCall: DefaultMaxEntriesPerCall,
	}
	for _, opt := range opts {
		opt(store)
	}
	return store
}

// MaxEntriesPerCall 返回这个库实际生效的单次回填条数上限。技能把它写进自己的
// schema，所以调用方在撞错误码之前就知道该分几批交。
//
// 收 nil 指针和 Path 一样：调用方手里可能只是一个没建起来的库（没配持久化目录），
// 这时候报内置默认值比让装配阶段崩掉合理。
func (s *Store) MaxEntriesPerCall() int {
	if s == nil {
		return DefaultMaxEntriesPerCall
	}
	return s.maxEntriesPerCall
}

// Path 返回线索日志的落点，给文档与排查用。
func (s *Store) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

// Record 把一批命中写进线索库，并返回去重结果。校验失败的条目单列进 Rejected，
// 不因为一条坏输入丢掉整批。
func (s *Store) Record(ctx context.Context, entries []Entry) (RecordResult, error) {
	if s == nil {
		return RecordResult{}, errors.New("evidence store is nil")
	}
	if err := ctx.Err(); err != nil {
		return RecordResult{}, err
	}
	if s.path == "" || s.path == FileName {
		return RecordResult{}, errors.New("evidence store has no directory configured")
	}
	if len(entries) > s.maxEntriesPerCall {
		return RecordResult{}, fmt.Errorf("at most %d entries per call, got %d", s.maxEntriesPerCall, len(entries))
	}

	now := time.Now().UTC()
	candidates := make([]Sighting, 0, len(entries))
	result := RecordResult{Received: len(entries), Source: SourceAIClientSearch, Caveat: Caveat}
	for index, entry := range entries {
		normalized, err := NormalizeURL(entry.URL)
		if err != nil {
			result.Rejected = append(result.Rejected, RejectedEntry{Index: index, URL: strings.TrimSpace(entry.URL), Reason: err.Error()})
			continue
		}
		query := strings.TrimSpace(entry.Query)
		if query == "" {
			result.Rejected = append(result.Rejected, RejectedEntry{Index: index, URL: entry.URL, Reason: "query is empty: without the query that produced it, a lead cannot be traced back"})
			continue
		}
		foundAt := entry.FoundAt
		reported := !foundAt.IsZero()
		if !reported {
			foundAt = now
			result.Warnings = append(result.Warnings, Warning{
				Index:   index,
				Message: "found_at was not reported: the recording time was used instead, so this sighting is dated by the server clock",
			})
		} else {
			foundAt = foundAt.UTC()
		}
		candidates = append(candidates, Sighting{
			URL:             strings.TrimSpace(entry.URL),
			NormalizedURL:   normalized,
			Query:           query,
			Title:           strings.TrimSpace(entry.Title),
			Snippet:         strings.TrimSpace(entry.Snippet),
			FoundAt:         foundAt,
			FoundAtReported: reported,
			Client:          strings.TrimSpace(entry.Client),
			RecordedAt:      now,
			Source:          SourceAIClientSearch,
			Caveat:          Caveat,
		})
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return RecordResult{}, err
	}

	known := make(map[string]bool, len(s.sightings))
	for _, existing := range s.sightings {
		known[existing.NormalizedURL] = true
	}
	touched := make(map[string]bool, len(candidates))
	for _, candidate := range candidates {
		touched[candidate.NormalizedURL] = true
		if known[candidate.NormalizedURL] {
			result.Duplicates++
			continue
		}
		known[candidate.NormalizedURL] = true
		result.NewLeads++
	}
	if len(candidates) > 0 {
		if err := s.append(candidates); err != nil {
			return RecordResult{}, err
		}
		s.sightings = append(s.sightings, candidates...)
	}
	result.Stored = len(candidates)
	if err := s.compact(now); err != nil {
		return RecordResult{}, err
	}

	result.KnownLeads = countUniqueURLs(s.sightings)
	result.Leads = aggregate(s.sightings, touched)
	return result, nil
}

func countUniqueURLs(sightings []Sighting) int {
	seen := make(map[string]struct{}, len(sightings))
	for _, s := range sightings {
		if s.NormalizedURL != "" {
			seen[s.NormalizedURL] = struct{}{}
		}
	}
	return len(seen)
}

// Leads 返回线索库当前的内容，按最近一次命中时间倒序；limit 非正表示全部。它是
// "来源与时间可查"的查询口。
func (s *Store) Leads(ctx context.Context, limit int) ([]Lead, error) {
	if s == nil {
		return nil, errors.New("evidence store is nil")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return nil, err
	}
	leads := aggregate(s.sightings, nil)
	if limit > 0 && limit < len(leads) {
		leads = leads[:limit]
	}
	return leads, nil
}

// load 只读一次盘，之后靠内存里的切片。单行解析失败就跳过：线索日志是尽力而为的
// 线索表，一行坏数据不该让整个工具不可用；坏行会随下一次重写自然消失。
func (s *Store) load() error {
	if s.loaded {
		return nil
	}
	file, err := os.Open(s.path)
	if errors.Is(err, os.ErrNotExist) {
		s.loaded = true
		return nil
	}
	if err != nil {
		return fmt.Errorf("open evidence log: %w", err)
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var sighting Sighting
		if err := json.Unmarshal([]byte(line), &sighting); err != nil {
			continue
		}
		if sighting.NormalizedURL == "" {
			continue
		}
		s.sightings = append(s.sightings, sighting)
	}
	if err := scanner.Err(); err != nil {
		s.sightings = nil
		return fmt.Errorf("read evidence log: %w", err)
	}
	s.loaded = true
	return nil
}

func (s *Store) append(sightings []Sighting) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return fmt.Errorf("create evidence directory: %w", err)
	}
	file, err := os.OpenFile(s.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open evidence log for append: %w", err)
	}
	writer := bufio.NewWriter(file)
	for _, sighting := range sightings {
		line, err := json.Marshal(sighting)
		if err != nil {
			_ = file.Close()
			return fmt.Errorf("encode evidence sighting: %w", err)
		}
		if _, err := writer.Write(append(line, '\n')); err != nil {
			_ = file.Close()
			return fmt.Errorf("write evidence sighting: %w", err)
		}
	}
	if err := writer.Flush(); err != nil {
		_ = file.Close()
		return fmt.Errorf("flush evidence log: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close evidence log: %w", err)
	}
	return nil
}

// compact 按保留期与条数上限裁剪，只在真的裁掉东西时重写文件。
func (s *Store) compact(now time.Time) error {
	cutoff := now.Add(-s.retention)
	kept := make([]Sighting, 0, len(s.sightings))
	for _, sighting := range s.sightings {
		if sighting.RecordedAt.After(cutoff) {
			kept = append(kept, sighting)
		}
	}
	if len(kept) > s.maxRecords {
		kept = kept[len(kept)-s.maxRecords:]
	}
	if len(kept) == len(s.sightings) {
		return nil
	}
	if err := s.rewrite(kept); err != nil {
		return err
	}
	s.sightings = kept
	return nil
}

func (s *Store) rewrite(sightings []Sighting) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return fmt.Errorf("create evidence directory: %w", err)
	}
	tmp := s.path + ".tmp"
	file, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open evidence log for rewrite: %w", err)
	}
	writer := bufio.NewWriter(file)
	for _, sighting := range sightings {
		line, err := json.Marshal(sighting)
		if err != nil {
			_ = file.Close()
			_ = os.Remove(tmp)
			return fmt.Errorf("encode evidence sighting: %w", err)
		}
		if _, err := writer.Write(append(line, '\n')); err != nil {
			_ = file.Close()
			_ = os.Remove(tmp)
			return fmt.Errorf("write evidence sighting: %w", err)
		}
	}
	if err := writer.Flush(); err != nil {
		_ = file.Close()
		_ = os.Remove(tmp)
		return fmt.Errorf("flush evidence log: %w", err)
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("close evidence log: %w", err)
	}
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("commit evidence log: %w", err)
	}
	return nil
}

// aggregate 把逐条 sighting 合成线索。only 非 nil 时只返回这些 URL 的线索。
func aggregate(sightings []Sighting, only map[string]bool) []Lead {
	leads := make(map[string]*Lead)
	for _, sighting := range sightings {
		if only != nil && !only[sighting.NormalizedURL] {
			continue
		}
		lead, ok := leads[sighting.NormalizedURL]
		if !ok {
			lead = &Lead{
				NormalizedURL: sighting.NormalizedURL,
				URL:           sighting.URL,
				FirstSeenAt:   sighting.FoundAt,
				LastSeenAt:    sighting.FoundAt,
				Source:        SourceAIClientSearch,
				Caveat:        Caveat,
			}
			leads[sighting.NormalizedURL] = lead
		}
		lead.Sightings++
		lead.Queries = appendUnique(lead.Queries, sighting.Query)
		lead.Clients = appendUnique(lead.Clients, sighting.Client)
		if sighting.FoundAt.Before(lead.FirstSeenAt) {
			lead.FirstSeenAt = sighting.FoundAt
		}
		if !sighting.FoundAt.Before(lead.LastSeenAt) {
			lead.LastSeenAt = sighting.FoundAt
			lead.URL = sighting.URL
			if sighting.Title != "" {
				lead.Title = sighting.Title
			}
			if sighting.Snippet != "" {
				lead.Snippet = sighting.Snippet
			}
		}
	}
	result := make([]Lead, 0, len(leads))
	for _, lead := range leads {
		result = append(result, *lead)
	}
	sort.Slice(result, func(i, j int) bool {
		if !result[i].LastSeenAt.Equal(result[j].LastSeenAt) {
			return result[i].LastSeenAt.After(result[j].LastSeenAt)
		}
		return result[i].NormalizedURL < result[j].NormalizedURL
	})
	return result
}

func appendUnique(values []string, value string) []string {
	if value == "" {
		return values
	}
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}

// NormalizeURL 生成去重用的键：小写协议与主机、去掉默认端口与片段、空路径补成
// "/"。查询串保留——同一个页面的不同参数往往是不同的线索。
//
// 地址里内嵌的 userinfo（user:pass@）会被丢掉：去重键不该把凭据带进日志。
func NormalizeURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("url is empty")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("not a valid url: %w", err)
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("only http/https urls are accepted, got %q", parsed.Scheme)
	}
	host := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
	if host == "" {
		return "", errors.New("url has no host")
	}
	port := parsed.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	authority := host
	if port != "" {
		authority = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		authority = "[" + host + "]"
	}
	path := parsed.EscapedPath()
	if path == "" {
		path = "/"
	}
	if parsed.RawQuery != "" {
		path += "?" + parsed.RawQuery
	}
	return scheme + "://" + authority + path, nil
}
