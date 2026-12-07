package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type PersistedQuery struct {
	ID        string            `json:"id"`
	CreatedAt time.Time         `json:"created_at"`
	Queries   map[string]string `json:"queries"`
	PageSize  int               `json:"page_size"`
	Page      int               `json:"page"`
	Response  *QueryResponse    `json:"response"`
}

type ResultStore interface {
	Save(context.Context, *PersistedQuery) error
}

type FileResultStore struct {
	directory  string
	retention  time.Duration
	maxRecords int
	mu         sync.Mutex
}

func NewFileResultStore(directory string, retentionDays, maxRecords int) *FileResultStore {
	if retentionDays <= 0 {
		retentionDays = 30
	}
	if maxRecords <= 0 {
		maxRecords = 1000
	}
	return &FileResultStore{directory: directory, retention: time.Duration(retentionDays) * 24 * time.Hour, maxRecords: maxRecords}
}

func (s *FileResultStore) Save(ctx context.Context, record *PersistedQuery) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if record == nil || record.Response == nil {
		return errors.New("persisted query response is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if record.CreatedAt.IsZero() {
		record.CreatedAt = time.Now().UTC()
	}
	if record.ID == "" {
		record.ID = newResultID(record.CreatedAt)
	}
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return fmt.Errorf("encode query result: %w", err)
	}
	if err := os.MkdirAll(s.directory, 0o700); err != nil {
		return fmt.Errorf("create result directory: %w", err)
	}
	name := record.CreatedAt.Format("20060102T150405.000000000") + "_" + record.ID + ".json"
	path := filepath.Join(s.directory, name)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write query result: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("commit query result: %w", err)
	}
	return s.cleanup(record.CreatedAt)
}

func (s *FileResultStore) LoadRecent(limit int) ([]PersistedQuery, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	files, err := s.resultFiles()
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > len(files) {
		limit = len(files)
	}
	results := make([]PersistedQuery, 0, limit)
	for _, file := range files[len(files)-limit:] {
		data, err := os.ReadFile(file.path)
		if err != nil {
			return nil, err
		}
		var record PersistedQuery
		if err := json.Unmarshal(data, &record); err != nil {
			return nil, fmt.Errorf("decode %s: %w", file.path, err)
		}
		results = append(results, record)
	}
	return results, nil
}

type resultFile struct {
	path    string
	modTime time.Time
}

func (s *FileResultStore) resultFiles() ([]resultFile, error) {
	entries, err := os.ReadDir(s.directory)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	files := make([]resultFile, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		modTime, ok := parseResultFileTimestamp(entry.Name())
		if !ok {
			info, err := entry.Info()
			if err != nil {
				return nil, err
			}
			modTime = info.ModTime()
		}
		files = append(files, resultFile{path: filepath.Join(s.directory, entry.Name()), modTime: modTime})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].modTime.Before(files[j].modTime) })
	return files, nil
}

func parseResultFileTimestamp(name string) (time.Time, bool) {
	tsPart, _, ok := strings.Cut(name, "_")
	if !ok {
		return time.Time{}, false
	}
	t, err := time.Parse("20060102T150405.000000000", tsPart)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

func (s *FileResultStore) cleanup(now time.Time) error {
	files, err := s.resultFiles()
	if err != nil {
		return err
	}
	cutoff := now.Add(-s.retention)
	removeCount := len(files) - s.maxRecords
	for i, file := range files {
		if file.modTime.Before(cutoff) || i < removeCount {
			if err := os.Remove(file.path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}

func newResultID(createdAt time.Time) string {
	random := make([]byte, 6)
	_, _ = rand.Read(random)
	return fmt.Sprintf("%x-%s", createdAt.UnixNano(), hex.EncodeToString(random))
}
