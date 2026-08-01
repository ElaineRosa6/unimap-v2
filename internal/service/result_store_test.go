package service

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestFileResultStoreRoundTripAndRetention(t *testing.T) {
	dir := t.TempDir()
	store := NewFileResultStore(dir, 30, 2)
	for i := 0; i < 3; i++ {
		record := &PersistedQuery{
			CreatedAt: time.Now().UTC().Add(time.Duration(i) * time.Millisecond),
			Queries:   map[string]string{"fofa": "title=login"},
			PageSize:  50,
			Response:  &QueryResponse{TotalCount: i + 1},
		}
		if err := store.Save(context.Background(), record); err != nil {
			t.Fatalf("save record %d: %v", i, err)
		}
		time.Sleep(2 * time.Millisecond)
	}
	recent, err := store.LoadRecent(10)
	if err != nil {
		t.Fatalf("load recent: %v", err)
	}
	if len(recent) != 2 || recent[1].Response.TotalCount != 3 {
		t.Fatalf("unexpected retained results: %+v", recent)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
			t.Fatalf("result file %s is accessible by group/others: %o", filepath.Join(dir, entry.Name()), info.Mode().Perm())
		}
	}
}
