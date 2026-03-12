package dispatcher

import (
	"context"
	"fmt"
	"time"

	"github.com/Emmanuel326/recon/internal/store"
	"github.com/Emmanuel326/recon/internal/tinyfish"
	"github.com/Emmanuel326/recon/internal/worker"
)

// ── Event Types ───────────────────────────────────────
// Events are emitted to the TUI and CLI progress listeners

type EventKind string

const (
	EventJobStarted   EventKind = "job_started"
	EventTaskStarted  EventKind = "task_started"
	EventTaskDone     EventKind = "task_done"
	EventTaskFailed   EventKind = "task_failed"
	EventTaskRetrying EventKind = "task_retrying"
	EventTaskDead     EventKind = "task_dead"
	EventJobComplete  EventKind = "job_complete"
	EventJobFailed    EventKind = "job_failed"
)

type Event struct {
	Kind      EventKind
	JobID     string
	TaskID    string
	TaskURL   string
	Error     string
	Timestamp time.Time
}

// ── Dispatcher ────────────────────────────────────────

type Dispatcher struct {
	job      *store.Job
	pool     *worker.Pool
	st       *store.Store
	eventBus chan Event       // TUI and CLI subscribe to this
	ctx      context.Context
	cancel   context.CancelFunc
}

// New creates a Dispatcher for a given job
// eventBusSize controls how many events can buffer before blocking
func New(
	job *store.Job,
	client *tinyfish.Client,
	st *store.Store,
	parentCtx context.Context,
	eventBusSize int,
) (*Dispatcher, error) {
	if job == nil {
		return nil, fmt.Errorf("job cannot be nil")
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
	if eventBusSize <= 0 {
		return nil, fmt.Errorf("eventBusSize must be greater than 0")
	}

	ctx, cancel := context.WithCancel(parentCtx)

	workerCount := job.Config.Workers
	bufferSize := len(job.Config.Targets) + workerCount

	pool, err := worker.NewPool(workerCount, bufferSize, client, st, ctx)
	if err != nil {
		cancel() // prevent context leak if pool creation fails
		return nil, fmt.Errorf("failed to create worker pool: %w", err)
	}

	return &Dispatcher{
		job:      job,
		pool:     pool,
		st:       st,
		eventBus: make(chan Event, eventBusSize),
		ctx:      ctx,
		cancel:   cancel,
	}, nil
}

// Events returns the read-only event channel
// TUI and CLI listen on this for live updates
func (d *Dispatcher) Events() <-chan Event {
	return d.eventBus
}

// Run starts the pool, submits all tasks, collects results
// Blocks until all tasks reach a terminal state or context is cancelled
func (d *Dispatcher) Run() error {
	// update job state to running
	d.job.State = store.JobRunning
	if err := d.st.SaveJob(d.job); err != nil {
		return fmt.Errorf("failed to persist job running state: %w", err)
	}

	d.emit(Event{
		Kind:  EventJobStarted,
		JobID: d.job.ID,
	})

	// build tasks from job config targets
	tasks, err := d.buildTasks()
	if err != nil {
		return fmt.Errorf("failed to build tasks: %w", err)
	}

	// start worker pool
	d.pool.Start()

	// submit all tasks
	for _, task := range tasks {
		if err := d.pool.Submit(task); err != nil {
			// context was cancelled mid-submission
			return fmt.Errorf("failed to submit task %s: %w", task.ID, err)
		}
	}

	// signal no more tasks are coming
	d.pool.Drain()

	// collect results
	if err := d.collectResults(len(tasks)); err != nil {
		return err
	}

	return nil
}

// Shutdown cancels the dispatcher and all workers immediately
func (d *Dispatcher) Shutdown() {
	d.cancel()
	d.pool.Shutdown()
	close(d.eventBus)
}

// buildTasks creates a Task for each target in the job config
// persists all tasks as pending before any are submitted
func (d *Dispatcher) buildTasks() ([]*store.Task, error) {
	targets := d.job.Config.Targets
	tasks := make([]*store.Task, 0, len(targets))

	for i, target := range targets {
		task := &store.Task{
			ID:         fmt.Sprintf("%s:task:%d", d.job.ID, i),
			JobID:      d.job.ID,
			Target:     target,
			Stage:      store.StageFetch,
			State:      store.StatePending,
			MaxRetries: 3,
		}

		// persist before submitting — guarantee auditability
		if err := d.st.SaveTask(task); err != nil {
			return nil, fmt.Errorf("failed to persist task %s: %w", task.ID, err)
		}

		tasks = append(tasks, task)
	}

	return tasks, nil
}

// collectResults reads from the result channel until all tasks
// reach a terminal state or context is cancelled
func (d *Dispatcher) collectResults(total int) error {
	completed := 0

	for {
		select {
		case <-d.ctx.Done():
			return fmt.Errorf("dispatcher context cancelled: %w", d.ctx.Err())

		case task, ok := <-d.pool.Results():
			if !ok {
				// result channel closed — all workers done
				return d.finaliseJob()
			}

			completed++

			// emit appropriate event based on task state
			switch task.State {
			case store.StateDone:
				d.emit(Event{
					Kind:    EventTaskDone,
					JobID:   d.job.ID,
					TaskID:  task.ID,
					TaskURL: task.Target.URL,
				})
			case store.StateDead:
				d.emit(Event{
					Kind:    EventTaskDead,
					JobID:   d.job.ID,
					TaskID:  task.ID,
					TaskURL: task.Target.URL,
					Error:   task.Error,
				})
			case store.StateRetrying:
				d.emit(Event{
					Kind:    EventTaskRetrying,
					JobID:   d.job.ID,
					TaskID:  task.ID,
					TaskURL: task.Target.URL,
				})
			}

			_ = completed // used for future progress tracking
		}
	}
}

// finaliseJob marks the job complete or failed based on task states
func (d *Dispatcher) finaliseJob() error {
	tasks, err := d.st.GetTasksByJob(d.job.ID)
	if err != nil {
		return fmt.Errorf("failed to retrieve tasks for finalisation: %w", err)
	}

	allDead := true
	for _, t := range tasks {
		if t.State != store.StateDead {
			allDead = false
			break
		}
	}

	if allDead {
		d.job.State = store.JobFailed
		d.job.CompletedAt = time.Now()
		if err := d.st.SaveJob(d.job); err != nil {
			return fmt.Errorf("failed to persist job failed state: %w", err)
		}
		d.emit(Event{
			Kind:  EventJobFailed,
			JobID: d.job.ID,
		})
		return fmt.Errorf("job %s failed — all tasks dead", d.job.ID)
	}

	d.job.State = store.JobComplete
	d.job.CompletedAt = time.Now()
	if err := d.st.SaveJob(d.job); err != nil {
		return fmt.Errorf("failed to persist job complete state: %w", err)
	}

	d.emit(Event{
		Kind:  EventJobComplete,
		JobID: d.job.ID,
	})

	return nil
}

// emit sends an event to the event bus
// non-blocking — if bus is full, event is dropped
// to prevent dispatcher from stalling on a slow TUI
func (d *Dispatcher) emit(e Event) {
	e.Timestamp = time.Now()
	select {
	case d.eventBus <- e:
	default:
		// bus full — drop event, never block dispatcher
		// TUI can reconcile state from store directly
	}
}
