package mcpserver

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTaskStoreEvictsCompletedTasksWhenFull(t *testing.T) {
	store := newTaskStore(time.Hour, 3)

	// Fill to capacity with finished tasks: creating the next task must evict the oldest finished task.
	now := time.Now().UTC()
	first, err := store.create("query_assets", "owner-1")
	require.NoError(t, err)
	first.createdAt = now.Add(-3 * time.Minute)
	store.finish(first.id, "ok", nil, nil)

	second, err := store.create("query_assets", "owner-1")
	require.NoError(t, err)
	second.createdAt = now.Add(-2 * time.Minute)
	store.finish(second.id, "ok", nil, nil)

	third, err := store.create("query_assets", "owner-1")
	require.NoError(t, err)
	third.createdAt = now.Add(-1 * time.Minute)
	store.finish(third.id, "ok", nil, nil)

	fourth, err := store.create("query_assets", "owner-1")
	require.NoError(t, err)
	assert.NotEmpty(t, fourth.id)

	// Oldest finished task was evicted; latest running task remains accessible.
	_, existsFirst := store.get(first.id)
	assert.False(t, existsFirst)
	_, existsFourth := store.get(fourth.id)
	assert.True(t, existsFourth)

	// If all maxKeep slots are still actively running, creation must reject cleanly.
	runningStore := newTaskStore(time.Hour, 2)
	for i := 0; i < 2; i++ {
		_, rErr := runningStore.create(fmt.Sprintf("tool-%d", i), "owner-1")
		require.NoError(t, rErr)
	}
	_, capErr := runningStore.create("overflow", "owner-1")
	require.Error(t, capErr)
	assert.Contains(t, capErr.Error(), "async task capacity reached")
}
