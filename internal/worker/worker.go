package worker

import (
	"context"
	"fmt"
	"time"

	"github.com/Emmanuel326/recon/internal/store"
	"github.com/Emmanuel326/recon/internal/tinyfish"
)

// ── Constants ─────────────────────────────────────────

const (
	defaultMaxRetries = 3
	baseBackoff       = 2 * time.Second
)

// ── Worker ────────────────────────────────────────────

type Worker struct {
	ID         int
	taskQueue  <-chan *store.Task      // read only — worker never owns the queue
	resultChan chan<- *store.Task      // write only — worker reports back here
	client     *tinyfish.Client
	store      *store.Store
	ctx        context.Context        // parent context — worker respects cancellation
}

func New(
	id int,
	taskQueue <-chan *store.Task,
	resultChan chan<- *store.Task,
	client *tinyfish.Client,
	st *store.Store,
	ctx context.Context,
) *Worker {
	return &Worker{
		ID:         id,
		taskQueue:  taskQueue,
		resultChan: resultChan,
		client:     client,
		store:      st,
		ctx:        ctx,
	}
}

// Start begins the worker loop
// It runs until taskQueue is closed or parent context is cancelled
// Must be called in a goroutine by the caller
func (w *Worker) Start() {
	for {
		select {
		case <-w.ctx.Done():
			// parent cancelled — exit cleanly, no leak
			return

		case task, ok := <-w.taskQueue:
			if !ok {
				// channel closed — all tasks dispatched, exit
				return
			}

			w.process(task)
		}
	}
}

// process handles a single task through fetch + retry logic
func (w *Worker) process(task *store.Task) {
	task.State = store.StateRunning
	task.StartedAt = time.Now()

	if err := w.store.SaveTask(task); err != nil {
		// if we can't persist running state, mark dead immediately
		// do not proceed — we can't guarantee auditability
		task.State = store.StateDead
		task.Error = fmt.Sprintf("failed to persist running state: %v", err)
		_ = w.store.SaveTask(task) // best effort — log intent with _
		w.resultChan <- task
		return
	}

	err := w.executeWithRetry(task)
	if err != nil {
		task.State = store.StateDead
		task.Error = err.Error()
		task.CompletedAt = time.Now()

		if saveErr := w.store.SaveTask(task); saveErr != nil {
			// wrap both errors so nothing is silently lost
			task.Error = fmt.Sprintf(
				"task error: %v | failed to persist dead state: %v",
				err, saveErr,
			)
		}
	} else {
		task.State = store.StateDone
		task.CompletedAt = time.Now()

		if saveErr := w.store.SaveTask(task); saveErr != nil {
			task.State = store.StateDead
			task.Error = fmt.Sprintf("task succeeded but failed to persist: %v", saveErr)
		}
	}

	w.resultChan <- task
}

// executeWithRetry runs the fetch with exponential backoff
// permanent errors are not retried — only retryable ones
func (w *Worker) executeWithRetry(task *store.Task) error {
	maxRetries := task.MaxRetries
	if maxRetries <= 0 {
		maxRetries = defaultMaxRetries
	}

	var lastErr error

	for attempt := 0; attempt < maxRetries; attempt++ {
		task.Attempts = attempt + 1

		// persist attempt count before each try
		if err := w.store.SaveTask(task); err != nil {
			return fmt.Errorf("failed to persist attempt count: %w", err)
		}

		// per-attempt context with timeout
		// parent context cancellation is also respected
		attemptCtx, cancel := context.WithTimeout(w.ctx, 30*time.Second)
		err := w.fetch(attemptCtx, task)
		cancel() // always cancel — never leak context

		if err == nil {
			return nil
		}

		// type assert to check if retryable
		if tfErr, ok := err.(*tinyfish.TinyFishError); ok {
			if !tfErr.IsRetryable() {
				// permanent error — no point retrying
				return fmt.Errorf("permanent error on %s: %w", task.Target.URL, err)
			}
		}

		// check parent context before sleeping
		if w.ctx.Err() != nil {
			return fmt.Errorf("worker context cancelled during retry: %w", w.ctx.Err())
		}

		lastErr = err
		task.State = store.StateRetrying

		if saveErr := w.store.SaveTask(task); saveErr != nil {
			return fmt.Errorf("failed to persist retrying state: %w", saveErr)
		}

		// exponential backoff: 2s, 4s, 8s
		backoff := baseBackoff * time.Duration(1<<attempt)
		select {
		case <-time.After(backoff):
			// continue to next attempt
		case <-w.ctx.Done():
			return fmt.Errorf("worker context cancelled during backoff: %w", w.ctx.Err())
		}
	}

	return fmt.Errorf("max retries (%d) exceeded for %s: last error: %w",
		maxRetries, task.Target.URL, lastErr)
}

// fetch makes a single TinyFish scrape call
func (w *Worker) fetch(ctx context.Context, task *store.Task) error {
	req := tinyfish.ScrapeRequest{
		URL:  task.Target.URL,
		Goal: task.Target.Goal,
	}
	req.Browser.Profile = task.Target.Browser.Profile
	req.Browser.Javascript = task.Target.Browser.Javascript

	resp, err := w.client.Scrape(ctx, req)
	if err != nil {
		return fmt.Errorf("scrape failed for %s: %w", task.Target.URL, err)
	}

	task.RawResult = resp.Content
	return nil
}
