package recon

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// RunLogName 是运行记录的文件名，放在配置的持久化目录的 recon 子目录下。
const RunLogName = "runs.jsonl"

// Store 把每次运行按行追加成 JSONL：单次追加是原子的，进程中途退出也不会丢掉
// 已经完成的运行。
//
// 它是审计材料，不是断点续跑：第一版不声明"可恢复"。要真的能从断点继续，至少还要
// 逐来源的页码/游标、已完成操作与候选集合，那是后续工作包。
type Store struct {
	mu   sync.Mutex
	path string
}

// NewStore 在给定目录下建线索库。目录为空时返回 nil：运行记录写到哪里必须由配置
// 说了算，猜一个位置只会让使用者在别处发现一个意外的文件。
func NewStore(directory string) *Store {
	trimmed := strings.TrimSpace(directory)
	if trimmed == "" {
		return nil
	}
	return &Store{path: filepath.Join(trimmed, RunLogName)}
}

// Path 返回运行记录的文件路径。
func (s *Store) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

// Save 追加一条运行记录。
func (s *Store) Save(run *RunResult) error {
	if s == nil {
		return fmt.Errorf("recon store is not configured")
	}
	if run == nil {
		return fmt.Errorf("nothing to save: run is nil")
	}
	encoded, err := json.Marshal(run)
	if err != nil {
		return fmt.Errorf("encode recon run: %w", err)
	}
	line := append(encoded, '\n')

	s.mu.Lock()
	defer s.mu.Unlock()

	if mkdirErr := os.MkdirAll(filepath.Dir(s.path), 0o700); mkdirErr != nil {
		return fmt.Errorf("create recon directory: %w", mkdirErr)
	}
	file, err := os.OpenFile(s.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("open recon run log: %w", err)
	}
	if _, err := file.Write(line); err != nil {
		_ = file.Close()
		return fmt.Errorf("write recon run: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close recon run log: %w", err)
	}
	return nil
}

func isSafeArtifactSegment(seg string) bool {
	if seg == "" || seg == "." || seg == ".." {
		return false
	}
	for _, r := range seg {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			continue
		}
		return false
	}
	return !strings.Contains(seg, "..")
}

// SaveArtifact 把一次运行的完整清单落盘成文本文件（每行一条），返回可引用的
// 路径。它是运行记录的附件：返回体里只带计数与样本，完整清单在这里可审计——
// 不把它整个拼进返回体，是以调用方（AI）的上下文为代价重复携带可再生的数据。
func (s *Store) SaveArtifact(runID, name string, lines []string) (string, error) {
	if s == nil {
		return "", fmt.Errorf("recon store is not configured")
	}
	if !isSafeArtifactSegment(runID) {
		return "", fmt.Errorf("invalid artifact run id: %q", runID)
	}
	if !isSafeArtifactSegment(name) {
		return "", fmt.Errorf("invalid artifact name: %q", name)
	}
	artifactsRoot := filepath.Clean(filepath.Join(filepath.Dir(s.path), "artifacts"))
	dir := filepath.Join(artifactsRoot, runID)
	path := filepath.Join(dir, name+".txt")
	rel, err := filepath.Rel(artifactsRoot, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("invalid artifact path: %q/%q", runID, name)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create recon artifact directory: %w", err)
	}
	var builder strings.Builder
	for _, line := range lines {
		builder.WriteString(line)
		builder.WriteString("\n")
	}
	if err := os.WriteFile(path, []byte(builder.String()), 0o600); err != nil {
		return "", fmt.Errorf("write recon artifact: %w", err)
	}
	return path, nil
}

// Load 回读已经落盘的运行记录；单行解析失败就跳过，不因一行坏数据废掉整份记录。
func (s *Store) Load() ([]RunResult, error) {
	if s == nil {
		return nil, fmt.Errorf("recon store is not configured")
	}
	file, err := os.Open(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return []RunResult{}, nil
		}
		return nil, fmt.Errorf("open recon run log: %w", err)
	}
	defer file.Close()

	runs := make([]RunResult, 0, 8)
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var run RunResult
		if err := json.Unmarshal([]byte(line), &run); err != nil {
			continue
		}
		runs = append(runs, run)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read recon run log: %w", err)
	}
	return runs, nil
}
