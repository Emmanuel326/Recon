package worker

import (
	"context"
	"fmt"
	"sync"

	"github.com/Emmanuel326/recon/internal/store"
	"github.com/Emmanuel326/recon/internal/tinyfish"
)

// ── Pool ──────────────────────────────────────────────

type Pool struct {
	workers    []*Worker
	taskQueue  chan *store.Task
	resultChan chan *store.Task
	wg         sync.WaitGroup
	ctx        context.Context
	cancel     context.CancelFunc
	store      *store.Store
	client     *tinyfish.Client
}

// NewPool creates a worker pool with a fixed number of workers
// bufferSize controls how many tasks can queue before blocking
func NewPool(
	workerCount int,
	bufferSize int,
	client *tinyfish.Client,
	st *store.Store,
	parentCtx context.Context,
) (*Pool, error) {
	if workerCount <= 0 {
		return nil, fmt.Errorf("workerCount must be greater than 0")
	}
	if bufferSize <= 0 {
		return nil, fmt.Errorf("bufferSize must be greater than 0")
	}
	if client == nil {
		return nil, fmt.Errorf("tinyfish client cannot be nil")
	}
	if st == nil {
		return nil, fmt.Errorf("store cannot be nil")
	}
	if parentCtx == nil {
		return nil, fmt.Errorf("parentCtx cannot be nil")
	}

	ctx, cancel := context.WithCancel(parentCtx)

	pool := &Pool{
		taskQueue:  make(chan *store.Task, bufferSize),
		resultChan: make(chan *store.Task, bufferSize),
		ctx:        ctx,
		cancel:     cancel,
		store:      st,
		client:     client,
	}

	// spin up workers
	for i := 0; i < workerCount; i++ {
		w := New(i+1, pool.taskQueue, pool.resultChan, client, st, ctx)
		pool.workers = append(pool.workers, w)
	}

	return pool, nil
}

// Start launches all workers in goroutines
// Each worker exits when taskQueue is closed or context cancelled
func (p *Pool) Start() {
	for _, w := range p.workers {
		p.wg.Add(1)
		w := w // capture loop variable — prevent closure bug
		go func() {
			defer p.wg.Done()
			w.Start()
		}()
	}
}

// Submit sends a task into the queue
// Returns error if context is cancelled before task is accepted
func (p *Pool) Submit(task *store.Task) error {
	if task == nil {
		return fmt.Errorf("cannot submit nil task")
	}
	select {
	case p.taskQueue <- task:
		return nil
	case <-p.ctx.Done():
		return fmt.Errorf("pool context cancelled — task %s not submitted: %w",
			task.ID, p.ctx.Err())
	}
}

// Results returns the read-only result channel
// Caller reads completed tasks from here
func (p *Pool) Results() <-chan *store.Task {
	return p.resultChan
}

// Drain closes the task queue and waits for all workers to finish
// Must be called after all tasks are submitted
// Closes resultChan when all workers are done
func (p *Pool) Drain() {
	// closing taskQueue signals workers no more tasks are coming
	close(p.taskQueue)

	// wait for all workers to finish in a goroutine
	// then close resultChan so the aggregator knows we are done
	go func() {
		p.wg.Wait()
		close(p.resultChan)
	}()
}

// Shutdown cancels context and waits for all workers to exit
// Use when you need to force stop — e.g. user hits ctrl+c
func (p *Pool) Shutdown() {
	p.cancel()
	p.wg.Wait()
	close(p.resultChan)
}

// WorkerCount returns the number of workers in the pool
func (p *Pool) WorkerCount() int {
	return len(p.workers)
}
