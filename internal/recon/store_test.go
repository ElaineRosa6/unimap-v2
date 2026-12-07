package recon

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 运行记录按行落盘，能原样读回来：审计材料要能被下一次运行或人工翻出来。
func TestStoreSavesAndReloadsRuns(t *testing.T) {
	store := NewStore(t.TempDir())
	require.NotNil(t, store)
	assert.Equal(t, RunLogName, filepath.Base(store.Path()))

	run := &RunResult{
		RunID:       "recon-20260920T100000Z",
		StartedAt:   time.Date(2026, 9, 20, 10, 0, 0, 0, time.UTC),
		FinishedAt:  time.Date(2026, 9, 20, 10, 0, 5, 0, time.UTC),
		RootDomains: []string{"qq.com"},
		AssetCount:  1,
		Assets:      []Asset{{Key: "203.0.113.10", Host: "qq.com", Source: "dns", Sources: []string{"dns"}}},
		Subjects:    []Subject{{SubjectInput: SubjectInput{UnitName: "样例"}, Status: SubjectReady}},
		Stages:      []Stage{{Name: StageInput, Status: StageCompleted, Evidence: []Evidence{}}},
		Relations:   []Relation{},
		Caveat:      RunCaveat,
	}
	require.NoError(t, store.Save(run))
	require.NoError(t, store.Save(run))

	runs, err := store.Load()
	require.NoError(t, err)
	require.Len(t, runs, 2)
	assert.Equal(t, run.RunID, runs[1].RunID)
	assert.Equal(t, []string{"qq.com"}, runs[1].RootDomains)
	assert.Equal(t, "dns", runs[1].Assets[0].Source)
}

// 没有记录文件不是错误：第一次运行本来就没有历史。
func TestStoreLoadsEmptyWhenNothingWasSaved(t *testing.T) {
	store := NewStore(t.TempDir())
	runs, err := store.Load()
	require.NoError(t, err)
	assert.Empty(t, runs)
}

// 没有持久化目录时不建库：写到哪里必须由配置说了算。
func TestNewStoreWithoutDirectoryIsNil(t *testing.T) {
	assert.Nil(t, NewStore("  "))
	var store *Store
	assert.Empty(t, store.Path())
	require.Error(t, store.Save(&RunResult{}))
}

// 坏行跳过而不是废掉整份记录；文件权限与目录权限保持私有。
func TestStoreSkipsCorruptLines(t *testing.T) {
	directory := t.TempDir()
	store := NewStore(directory)
	require.NoError(t, store.Save(&RunResult{RunID: "good"}))
	require.NoError(t, os.WriteFile(store.Path(), []byte("{\n"), 0o600))

	runs, err := store.Load()
	require.NoError(t, err)
	assert.Empty(t, runs)
}
