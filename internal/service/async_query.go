package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"
)

type QueryTaskStatus string

const (
	TaskQueued    QueryTaskStatus = "queued"
	TaskRunning   QueryTaskStatus = "running"
	TaskSucceeded QueryTaskStatus = "succeeded"
	TaskFailed    QueryTaskStatus = "failed"
	TaskCanceled  QueryTaskStatus = "canceled"
	TaskTimedOut  QueryTaskStatus = "timed_out"
)

type QueryTaskEvent struct {
	At       time.Time       `json:"at"`
	Status   QueryTaskStatus `json:"status"`
	Progress int             `json:"progress"`
	Message  string          `json:"message"`
}

type QueryTask struct {
	ID          string           `json:"id"`
	Status      QueryTaskStatus  `json:"status"`
	Progress    int              `json:"progress"`
	CreatedAt   time.Time        `json:"created_at"`
	StartedAt   *time.Time       `json:"started_at,omitempty"`
	CompletedAt *time.Time       `json:"completed_at,omitempty"`
	Result      *QueryResponse   `json:"result,omitempty"`
	Error       string           `json:"error,omitempty"`
	Events      []QueryTaskEvent `json:"events"`
	cancel      context.CancelFunc
}

type AsyncQueryManager struct {
	mu       sync.RWMutex
	service  *V2QueryService
	tasks    map[string]*QueryTask
	maxTasks int
}

func NewAsyncQueryManager(service *V2QueryService) *AsyncQueryManager {
	return &AsyncQueryManager{service: service, tasks: make(map[string]*QueryTask), maxTasks: 200}
}

func (m *AsyncQueryManager) Start(req QueryRequest, timeout time.Duration) (*QueryTask, error) {
	if m.service == nil {
		return nil, fmt.Errorf("query service is not configured")
	}
	if len(req.Queries) == 0 {
		return nil, fmt.Errorf("at least one engine query must be specified")
	}
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	task := &QueryTask{ID: newTaskID(), Status: TaskQueued, CreatedAt: time.Now().UTC(), cancel: cancel}
	task.Events = append(task.Events, QueryTaskEvent{At: task.CreatedAt, Status: TaskQueued, Progress: 0, Message: "query accepted"})
	m.mu.Lock()
	if !m.makeRoomLocked() {
		m.mu.Unlock()
		cancel()
		return nil, fmt.Errorf("query task capacity reached (%d active tasks)", m.maxTasks)
	}
	m.tasks[task.ID] = task
	accepted := cloneTask(task)
	m.mu.Unlock()
	go m.run(ctx, task.ID, req)
	return accepted, nil
}

func (m *AsyncQueryManager) run(ctx context.Context, id string, req QueryRequest) {
	now := time.Now().UTC()
	m.mu.Lock()
	task := m.tasks[id]
	if task == nil || task.Status == TaskCanceled {
		m.mu.Unlock()
		return
	}
	task.Status, task.Progress, task.StartedAt = TaskRunning, 10, &now
	task.Events = append(task.Events, QueryTaskEvent{At: now, Status: TaskRunning, Progress: 10, Message: "execution started"})
	m.mu.Unlock()

	result, err := m.service.Execute(ctx, req)
	completed := time.Now().UTC()
	m.mu.Lock()
	defer m.mu.Unlock()
	task = m.tasks[id]
	if task == nil || task.Status == TaskCanceled {
		return
	}
	task.CompletedAt, task.Progress = &completed, 100
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		task.Status, task.Error = TaskTimedOut, context.DeadlineExceeded.Error()
	case errors.Is(ctx.Err(), context.Canceled):
		task.Status, task.Error = TaskCanceled, context.Canceled.Error()
	case err != nil:
		task.Status, task.Error = TaskFailed, err.Error()
	default:
		task.Status, task.Result = TaskSucceeded, result
	}
	task.Events = append(task.Events, QueryTaskEvent{At: completed, Status: task.Status, Progress: 100, Message: "execution finished"})
}

func (m *AsyncQueryManager) Get(id string) (*QueryTask, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	task, ok := m.tasks[id]
	return cloneTask(task), ok
}

func (m *AsyncQueryManager) Cancel(id string) (*QueryTask, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	task, ok := m.tasks[id]
	if !ok {
		return nil, false
	}
	if task.Status == TaskQueued || task.Status == TaskRunning {
		task.cancel()
		now := time.Now().UTC()
		task.Status, task.Progress, task.CompletedAt, task.Error = TaskCanceled, 100, &now, context.Canceled.Error()
		task.Events = append(task.Events, QueryTaskEvent{At: now, Status: TaskCanceled, Progress: 100, Message: "query canceled"})
	}
	return cloneTask(task), true
}

func (m *AsyncQueryManager) makeRoomLocked() bool {
	if len(m.tasks) < m.maxTasks {
		return true
	}
	var oldestID string
	var oldest time.Time
	for id, task := range m.tasks {
		if task.CompletedAt == nil {
			continue
		}
		if oldestID == "" || task.CompletedAt.Before(oldest) {
			oldestID, oldest = id, *task.CompletedAt
		}
	}
	if oldestID != "" {
		delete(m.tasks, oldestID)
		return true
	}
	return false
}

func cloneTask(task *QueryTask) *QueryTask {
	if task == nil {
		return nil
	}
	clone := *task
	clone.Result = cloneQueryResponse(task.Result)
	clone.Events = append([]QueryTaskEvent(nil), task.Events...)
	clone.cancel = nil
	return &clone
}

func newTaskID() string {
	var data [12]byte
	if _, err := rand.Read(data[:]); err != nil {
		return fmt.Sprintf("query-%d", time.Now().UnixNano())
	}
	return "query-" + hex.EncodeToString(data[:])
}
