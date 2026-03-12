package pipeline

import (
	"context"
	"fmt"

	"github.com/Emmanuel326/recon/internal/dispatcher"
	"github.com/Emmanuel326/recon/internal/store"
	"github.com/Emmanuel326/recon/internal/tinyfish"
	"github.com/Emmanuel326/recon/internal/worker"
)

// ── Fetch Stage ───────────────────────────────────────
// Responsible for fanning out TinyFish scrape calls
// across all targets in a job concurrently

type FetchStage struct {
	st     *store.Store
	client *tinyfish.Client
}

func NewFetchStage(st *store.Store, client *tinyfish.Client) (*FetchStage, error) {
	if st == nil {
		return nil, fmt.Errorf("store cannot be nil")
	}
	if client == nil {
		return nil, fmt.Errorf("tinyfish client cannot be nil")
	}
	return &FetchStage{st: st, client: client}, nil
}

// Run executes the fetch stage for a job
// Creates a dispatcher, runs it, and returns when all tasks
// reach a terminal state or context is cancelled
func (f *FetchStage) Run(
	ctx context.Context,
	job *store.Job,
	events chan<- dispatcher.Event,
) error {
	if ctx == nil {
		return fmt.Errorf("context cannot be nil")
	}
	if job == nil {
		return fmt.Errorf("job cannot be nil")
	}
	if events == nil {
		return fmt.Errorf("events channel cannot be nil")
	}

	d, err := dispatcher.New(job, f.client, f.st, ctx, 100)
	if err != nil {
		return fmt.Errorf("failed to create dispatcher for fetch stage: %w", err)
	}

	// forward dispatcher events to the caller's event channel
	// runs in a goroutine — exits when dispatcher event bus closes
	go func() {
		for e := range d.Events() {
			select {
			case events <- e:
			case <-ctx.Done():
				return
			}
		}
	}()

	if err := d.Run(); err != nil {
		return fmt.Errorf("fetch stage failed for job %s: %w", job.ID, err)
	}

	// verify at least one task succeeded before declaring stage done
	tasks, err := f.st.GetTasksByJob(job.ID)
	if err != nil {
		return fmt.Errorf("failed to retrieve tasks after fetch: %w", err)
	}

	successCount := 0
	for _, t := range tasks {
		if t.State == store.StateDone {
			successCount++
		}
	}

	if successCount == 0 {
		return fmt.Errorf("fetch stage: no tasks succeeded for job %s", job.ID)
	}

	return nil
}

// ResumableTasks returns tasks that are safe to retry
// Used by the resume command to skip already completed tasks
func ResumableTasks(tasks []*store.Task) []*store.Task {
	var resumable []*store.Task
	for _, t := range tasks {
		switch t.State {
		case store.StatePending,
			store.StateFailed,
			store.StateRetrying,
			store.StateDead:
			resumable = append(resumable, t)
		}
	}
	return resumable
}

// ── Pool Builder ──────────────────────────────────────
// Builds a fresh worker pool directly from a task list
// Used during resume flows where tasks are pre-built

func BuildPoolFromTasks(
	tasks []*store.Task,
	workerCount int,
	client *tinyfish.Client,
	st *store.Store,
	ctx context.Context,
) (*worker.Pool, error) {
	if len(tasks) == 0 {
		return nil, fmt.Errorf("task list cannot be empty")
	}
	if workerCount <= 0 {
		return nil, fmt.Errorf("workerCount must be greater than 0")
	}

	bufferSize := len(tasks) + workerCount

	pool, err := worker.NewPool(workerCount, bufferSize, client, st, ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to build pool from tasks: %w", err)
	}

	return pool, nil
}
