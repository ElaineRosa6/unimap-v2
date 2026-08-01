package service

import (
	"testing"
	"time"
)

func TestAsyncTaskCapacityRequiresRoom(t *testing.T) {
	manager := &AsyncQueryManager{tasks: make(map[string]*QueryTask), maxTasks: 2}
	manager.tasks["active-a"] = &QueryTask{Status: TaskRunning}
	manager.tasks["active-b"] = &QueryTask{Status: TaskQueued}
	if manager.makeRoomLocked() {
		t.Fatal("active tasks must not be evicted")
	}
	if len(manager.tasks) != 2 {
		t.Fatalf("capacity changed unexpectedly: %d", len(manager.tasks))
	}

	completed := time.Now().Add(-time.Minute)
	manager.tasks["active-a"].CompletedAt = &completed
	manager.tasks["active-a"].Status = TaskSucceeded
	if !manager.makeRoomLocked() {
		t.Fatal("completed task should make room")
	}
	if _, exists := manager.tasks["active-a"]; exists {
		t.Fatal("oldest completed task was not evicted")
	}
}
