package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/ElaineRosa6/unimap-v2/internal/executor"
)

type QueryTaskStatus string

const (
	TaskQueued    QueryTaskStatus = "queued"
	TaskRunning   QueryTaskStatus = "running"
	TaskSucceeded QueryTaskStatus = "succeeded"
	TaskFailed    QueryTaskStatus = "failed"
	TaskCanceled  QueryTaskStatus = "canceled"
	TaskTimedOut  QueryTaskStatus = "timed_out"
	// TaskPartial：至少一台引擎答了、至少一台没答。终态词表与执行 outcome
	// 一致，调用方不需要在传输之间做翻译。
	TaskPartial QueryTaskStatus = "partial"
)

type QueryTaskEvent struct {
	At       time.Time       `json:"at"`
	Status   QueryTaskStatus `json:"status"`
	Progress int             `json:"progress"`
	Message  string          `json:"message"`
}

type QueryTask struct {
	ID string `json:"id"`
	// Status 的终态取值就是统一的执行 outcome（succeeded / partial / failed /
	// canceled / timed_out）；queued 与 running 是只有任务才有的中间态。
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
	// 无论成功、部分成功、失败还是被中断，都保留这次运行已经拿到的结果：
	// 资产、逐引擎错误和来源状态都在里面，丢掉它们只会留下一个空任务。
	task.Result = result
	switch {
	case result != nil:
		// 执行真的跑到管线，就以管线自己的 outcome 为准：逐引擎失败已经记在
		// 结果里，不能只看 Execute 的 Go error 是否为 nil。
		task.Status = taskStatusFor(result.Outcome)
		if err != nil {
			task.Error = err.Error()
		}
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		task.Status, task.Error = TaskTimedOut, context.DeadlineExceeded.Error()
	case errors.Is(ctx.Err(), context.Canceled):
		task.Status, task.Error = TaskCanceled, context.Canceled.Error()
	case err != nil:
		task.Status, task.Error = TaskFailed, err.Error()
	default:
		task.Status, task.Error = TaskFailed, "query produced no result"
	}
	task.Events = append(task.Events, QueryTaskEvent{At: completed, Status: task.Status, Progress: 100, Message: "execution finished: " + string(task.Status)})
}

// taskStatusFor 把执行 outcome 映射成任务状态。终态直接用同一套词表：某台引擎
// 不存在或全部失败时必须读出 failed，而不是旧行为里的 succeeded。
func taskStatusFor(outcome executor.Outcome) QueryTaskStatus {
	switch outcome {
	case executor.OutcomeSucceeded:
		return TaskSucceeded
	case executor.OutcomePartial:
		return TaskPartial
	case executor.OutcomeCanceled:
		return TaskCanceled
	case executor.OutcomeTimedOut:
		return TaskTimedOut
	default:
		// failed、以及任何没被分类的结果：宁可报失败，也不谎报成功。
		return TaskFailed
	}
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
