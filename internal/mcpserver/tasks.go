package mcpserver

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sync"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/snapshot"
)

// 长任务的上限：TTL 决定结果留多久，maxKeep 决定同时留几个。
// 两个都是保守值——它们只影响"能不能回头取结果"，不影响执行本身。
const (
	defaultTaskTTL     = 30 * time.Minute
	defaultTaskMaxKeep = 200
)

type taskState string

const (
	taskRunning taskState = "running"
	taskDone    taskState = "done"
	taskFailed  taskState = "failed"
)

type taskEntry struct {
	id        string
	tool      string
	ownerID   string
	state     taskState
	createdAt time.Time
	doneAt    time.Time
	result    any
	errText   string
	snapshot  *snapshot.Record
}

// taskStore 保存异步执行的中间与最终状态。
//
// 为什么需要它：expand_entity、query_assets 这类工具一次会跑几十秒到几分钟
// （多阶段串行 + 上游限流）。让客户端守着一个 POST 干等只会撞超时，而超时的
// 调用在上游还在跑，结果是"钱花了、结果丢了"。异步 + 轮询把这两件事分开。
type taskStore struct {
	mu      sync.Mutex
	items   map[string]*taskEntry
	ttl     time.Duration
	maxKeep int
}

func newTaskStore(ttl time.Duration, maxKeep int) *taskStore {
	if ttl <= 0 {
		ttl = defaultTaskTTL
	}
	if maxKeep <= 0 {
		maxKeep = defaultTaskMaxKeep
	}
	return &taskStore{items: make(map[string]*taskEntry), ttl: ttl, maxKeep: maxKeep}
}

func (s *taskStore) create(tool, ownerID string) (*taskEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gcLocked(s.maxKeep - 1)
	if len(s.items) >= s.maxKeep {
		return nil, fmt.Errorf("async task capacity reached (%d active tasks)", s.maxKeep)
	}

	entry := &taskEntry{
		id:        newTaskID(),
		tool:      tool,
		ownerID:   ownerID,
		state:     taskRunning,
		createdAt: time.Now().UTC(),
	}
	s.items[entry.id] = entry
	return entry, nil
}

func (s *taskStore) finish(id string, result any, execErr error, rec *snapshot.Record) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.items[id]
	if !ok {
		return
	}
	entry.doneAt = time.Now().UTC()
	entry.snapshot = rec
	if execErr != nil {
		entry.state = taskFailed
		entry.errText = execErr.Error()
		return
	}
	entry.state = taskDone
	entry.result = result
}

func (s *taskStore) get(id string) (*taskEntry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gcLocked(s.maxKeep)
	entry, ok := s.items[id]
	return entry, ok
}

// view 返回一份可以安全并发读的快照（拷出值，不暴露内部指针）。
func (s *taskStore) view(entry *taskEntry) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]any{
		"task_id":    entry.id,
		"tool":       entry.tool,
		"state":      string(entry.state),
		"created_at": entry.createdAt.Format(time.RFC3339),
	}
	if !entry.doneAt.IsZero() {
		out["finished_at"] = entry.doneAt.Format(time.RFC3339)
		out["duration_ms"] = entry.doneAt.Sub(entry.createdAt).Milliseconds()
	}
	if entry.errText != "" {
		out["error"] = entry.errText
	}
	if entry.snapshot != nil {
		out["snapshot"] = entry.snapshot
	}
	if entry.state == taskDone {
		out["result"] = entry.result
	}
	return out
}

// gcLocked 清掉过期与超量的任务。调用方必须已持锁。
func (s *taskStore) gcLocked(limit int) {
	now := time.Now()
	for id, entry := range s.items {
		if now.Sub(entry.createdAt) > s.ttl {
			delete(s.items, id)
		}
	}
	if limit < 0 {
		limit = 0
	}
	if len(s.items) <= limit {
		return
	}
	// 超量时先删最老的已完成任务；正在跑的不动——删掉它等于让调用方永远查不到结果。
	type candidate struct {
		id   string
		when time.Time
	}
	candidates := make([]candidate, 0, len(s.items))
	for id, entry := range s.items {
		if entry.state == taskRunning {
			continue
		}
		candidates = append(candidates, candidate{id: id, when: entry.createdAt})
	}
	for len(s.items) > limit && len(candidates) > 0 {
		oldest := 0
		for i := range candidates {
			if candidates[i].when.Before(candidates[oldest].when) {
				oldest = i
			}
		}
		delete(s.items, candidates[oldest].id)
		candidates = append(candidates[:oldest], candidates[oldest+1:]...)
	}
}

func newTaskID() string {
	buf := make([]byte, 9)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("task-%d", time.Now().UnixNano())
	}
	return "task_" + hex.EncodeToString(buf)
}
