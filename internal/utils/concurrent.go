package utils

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

type WorkerPool struct {
	workers   int
	tasks     chan func() error
	errChan   chan error
	wg        sync.WaitGroup
	ctx       context.Context
	cancel    context.CancelFunc
	mu        sync.RWMutex
	active    int32
	completed int32
	failed    int32
	closed    bool
	closedMu  sync.Mutex
}

func NewWorkerPool(workers int, bufferSize int) *WorkerPool {
	if workers <= 0 {
		workers = 1
	}
	if bufferSize <= 0 {
		bufferSize = workers * 2
	}

	ctx, cancel := context.WithCancel(context.Background())

	return &WorkerPool{
		workers: workers,
		tasks:   make(chan func() error, bufferSize),
		errChan: make(chan error, bufferSize),
		ctx:     ctx,
		cancel:  cancel,
	}
}

func (p *WorkerPool) Start() {
	for i := 0; i < p.workers; i++ {
		p.wg.Add(1)
		go p.worker()
	}
}

func (p *WorkerPool) worker() {
	defer p.wg.Done()

	for {
		select {
		case <-p.ctx.Done():
			return
		case task, ok := <-p.tasks:
			if !ok {
				return
			}
			p.mu.Lock()
			p.active++
			p.mu.Unlock()

			if err := task(); err != nil {
				atomic.AddInt32(&p.failed, 1)
				select {
				case p.errChan <- err:
				default:
				}
			}

			atomic.AddInt32(&p.completed, 1)
			p.mu.Lock()
			p.active--
			p.mu.Unlock()
		}
	}
}

func (p *WorkerPool) Submit(task func() error) bool {
	select {
	case <-p.ctx.Done():
		return false
	case p.tasks <- task:
		return true
	default:
		return false
	}
}

func (p *WorkerPool) SubmitWait(task func() error) error {
	done := make(chan error, 1)

	wrapper := func() error {
		err := task()
		done <- err
		return err
	}

	if !p.Submit(wrapper) {
		return ErrFull
	}

	select {
	case err := <-done:
		return err
	case <-p.ctx.Done():
		return p.ctx.Err()
	}
}

func (p *WorkerPool) Wait() []error {
	p.closedMu.Lock()
	if p.closed {
		p.closedMu.Unlock()
		return nil
	}
	p.closed = true
	p.closedMu.Unlock()

	close(p.tasks)
	p.wg.Wait()
	close(p.errChan)

	errors := make([]error, 0)
	for err := range p.errChan {
		errors = append(errors, err)
	}
	return errors
}

func (p *WorkerPool) Stop() {
	p.cancel()
	p.Wait()
}

func (p *WorkerPool) Active() int {
	return int(atomic.LoadInt32(&p.active))
}

func (p *WorkerPool) Completed() int {
	return int(atomic.LoadInt32(&p.completed))
}

func (p *WorkerPool) Failed() int {
	return int(atomic.LoadInt32(&p.failed))
}

func (p *WorkerPool) Stats() WorkerPoolStats {
	p.mu.RLock()
	defer p.mu.RUnlock()

	return WorkerPoolStats{
		Workers:   p.workers,
		Active:    int(atomic.LoadInt32(&p.active)),
		Completed: int(atomic.LoadInt32(&p.completed)),
		Failed:    int(atomic.LoadInt32(&p.failed)),
	}
}

type WorkerPoolStats struct {
	Workers   int
	Active    int
	Completed int
	Failed    int
}

type RateLimiter struct {
	mu         sync.Mutex
	tokens     int
	max        int
	refillMs   int64
	lastRefill int64
}

func NewRateLimiter(maxRequests int, refillMs int64) *RateLimiter {
	return &RateLimiter{
		tokens:     maxRequests,
		max:        maxRequests,
		refillMs:   refillMs,
		lastRefill: nowMs(),
	}
}

func (l *RateLimiter) Allow() bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.refill()

	if l.tokens > 0 {
		l.tokens--
		return true
	}
	return false
}

func (l *RateLimiter) AllowN(n int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.refill()

	if l.tokens >= n {
		l.tokens -= n
		return true
	}
	return false
}

func (l *RateLimiter) Wait(ctx context.Context) error {
	for {
		if l.Allow() {
			return nil
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(l.refillMs) * time.Millisecond):
		}
	}
}

func (l *RateLimiter) refill() {
	now := nowMs()
	elapsed := now - l.lastRefill

	if elapsed >= l.refillMs {
		tokensToAdd := int(elapsed / l.refillMs)
		l.tokens += tokensToAdd
		if l.tokens > l.max {
			l.tokens = l.max
		}
		l.lastRefill = now
	}
}

func (l *RateLimiter) Tokens() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.refill()
	return l.tokens
}

func (l *RateLimiter) Max() int {
	return l.max
}

func nowMs() int64 {
	return time.Now().UnixNano() / 1e6
}

type Semaphore struct {
	mu    sync.Mutex
	cond  *sync.Cond
	limit int
	used  int
}

func NewSemaphore(limit int) *Semaphore {
	if limit <= 0 {
		limit = 1
	}
	s := &Semaphore{limit: limit}
	s.cond = sync.NewCond(&s.mu)
	return s
}

func (s *Semaphore) Acquire() error {
	return s.AcquireN(1)
}

func (s *Semaphore) AcquireN(n int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	for s.used+n > s.limit {
		s.cond.Wait()
	}

	s.used += n
	return nil
}

func (s *Semaphore) Release() {
	s.ReleaseN(1)
}

func (s *Semaphore) ReleaseN(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.used -= n
	if s.used < 0 {
		s.used = 0
	}
	s.cond.Broadcast()
}

func (s *Semaphore) Used() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.used
}

func (s *Semaphore) Limit() int {
	return s.limit
}

func (s *Semaphore) Available() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.limit - s.used
}

type OnceError struct {
	mu    sync.Mutex
	done  bool
	error error
}

func (e *OnceError) Set(err error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if !e.done {
		e.error = err
		e.done = true
	}
}

func (e *OnceError) Get() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.error
}

func (e *OnceError) Done() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.done
}

func (e *OnceError) Error() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.error != nil {
		return e.error.Error()
	}
	return ""
}

type ErrPoolFull struct{}

func (e *ErrPoolFull) Error() string {
	return "worker pool is full"
}

var ErrFull = &ErrPoolFull{}
