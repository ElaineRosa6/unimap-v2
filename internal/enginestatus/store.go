// Package enginestatus 记录每台引擎"最近一次真实结局"。
//
// 为什么需要它：凭据槽位显示 usable 只说明"配上了"，不说明"上游认"。
// 实测过一次 daydaymap 槽位报 usable、真查询回 `api code 2001 请检查api-key
// 是否正确`——只看配置的探针永远发现不了这种。这里记的是发生过的事实：
// 什么时候成功过、什么时候失败过、失败原文是什么。
package enginestatus

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// FileName 是状态账本的文件名，落在 persistence.directory 下。
const FileName = "engine_status.json"

// Entry 是一台引擎的累计状态。时间用字符串存，读的人不必依赖本进程的时区。
type Entry struct {
	Engine      string `json:"engine"`
	LastOKAt    string `json:"last_ok_at,omitempty"`
	LastErrorAt string `json:"last_error_at,omitempty"`
	LastError   string `json:"last_error,omitempty"`
	Successes   int64  `json:"successes"`
	Failures    int64  `json:"failures"`
}

// Store 是账本的读写口。dir 为空时构造出来的 Store 所有方法都是空操作，
// 调用方不必到处判空。
type Store struct {
	path string
	mu   sync.Mutex
}

// NewStore 用 persistence.directory 建账本；dir 为空返回 nil。
// 返回 nil 是刻意的：没有落盘位置就没有账本，调用方用 nil 检查表达"没开"。
func NewStore(dir string) *Store {
	if dir == "" {
		return nil
	}
	return &Store{path: filepath.Join(dir, FileName)}
}

// Path 返回账本文件路径（未启用时为空串）。
func (s *Store) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

// Record 记一次结局。写盘失败不返回错误给调用方——查询已经成功了，
// 不能因为记不上账就把结果丢掉；但失败会体现在下一次 Load 的缺失上。
func (s *Store) Record(engine string, ok bool, errMsg string) {
	if s == nil || engine == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	entries, _ := s.loadLocked()
	entry := entries[engine]
	entry.Engine = engine
	now := time.Now().Format(time.RFC3339)
	if ok {
		entry.LastOKAt = now
		entry.LastError = ""
		entry.Successes++
	} else {
		entry.LastErrorAt = now
		entry.LastError = errMsg
		entry.Failures++
	}
	entries[engine] = entry
	_ = s.saveLocked(entries)
}

// Load 读回账本。文件不存在时返回空表（不是错误）。
func (s *Store) Load() (map[string]Entry, error) {
	if s == nil {
		return map[string]Entry{}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadLocked()
}

func (s *Store) loadLocked() (map[string]Entry, error) {
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]Entry{}, nil
	}
	if err != nil {
		return map[string]Entry{}, fmt.Errorf("read %s: %w", s.path, err)
	}
	entries := map[string]Entry{}
	if len(data) == 0 {
		return entries, nil
	}
	if err := json.Unmarshal(data, &entries); err != nil {
		return map[string]Entry{}, fmt.Errorf("parse %s: %w", s.path, err)
	}
	return entries, nil
}

func (s *Store) saveLocked(entries map[string]Entry) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	encoded, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, append(encoded, '\n'), 0o644); err != nil {
		return err
	}
	// 原子替换：读的人不会看到半份账本。
	return os.Rename(tmp, s.path)
}
