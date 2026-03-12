package tui

import (
	"fmt"
	"time"

	"github.com/Emmanuel326/recon/internal/dispatcher"
	"github.com/Emmanuel326/recon/internal/store"
)

// ── TUI Modes ─────────────────────────────────────────

type Mode int

const (
	ModeWatching  Mode = iota // watching job progress
	ModeBriefPrompt           // asking user y/n for YAML prompt
	ModeChat                  // interactive chat session
	ModeDone                  // job complete
	ModeError                 // unrecoverable error
)

// ── Task Row ──────────────────────────────────────────
// Represents a single task row in the TUI table

type TaskRow struct {
	ID       string
	URL      string
	State    store.TaskState
	Stage    store.TaskStage
	Attempts int
	Error    string
	Elapsed  time.Duration
}

// ── Chat Entry ────────────────────────────────────────

type ChatEntry struct {
	Role    string // "user" | "assistant"
	Content string
}

// ── Model ─────────────────────────────────────────────
// Central state for the TUI — bubbletea owns this

type Model struct {
	// job being watched
	job *store.Job

	// live task rows — keyed by task ID for fast update
	tasks map[string]*TaskRow

	// ordered task IDs for stable rendering
	taskOrder []string

	// selected row index for keyboard navigation
	cursor int

	// current TUI mode
	mode Mode

	// event channel from dispatcher
	events <-chan dispatcher.Event

	// chat session
	chatHistory []ChatEntry
	chatInput   string

	// brief prompt decision
	useYAMLPrompt *bool // nil = not yet decided

	// channels for synthesizer communication
	// sendFn delivers assistant responses to TUI
	synthResponseCh chan string

	// recvFn delivers user messages to synthesizer
	synthInputCh chan string

	// quit signal for chat session
	synthQuitCh chan struct{}

	// error state
	err error

	// job stats
	totalTasks     int
	completedTasks int
	failedTasks    int
	startedAt      time.Time

	// terminal dimensions
	width  int
	height int
}

// NewModel creates the initial TUI model
func NewModel(
	job *store.Job,
	events <-chan dispatcher.Event,
) (*Model, error) {
	if job == nil {
		return nil, fmt.Errorf("job cannot be nil")
	}
	if events == nil {
		return nil, fmt.Errorf("events channel cannot be nil")
	}

	return &Model{
		job:             job,
		tasks:           make(map[string]*TaskRow),
		taskOrder:       []string{},
		cursor:          0,
		mode:            ModeWatching,
		events:          events,
		chatHistory:     []ChatEntry{},
		chatInput:       "",
		synthResponseCh: make(chan string, 10),
		synthInputCh:    make(chan string, 10),
		synthQuitCh:     make(chan struct{}, 1),
		startedAt:       time.Now(),
		totalTasks:      len(job.Config.Targets),
	}, nil
}

// ── Accessors ─────────────────────────────────────────
// Safe read-only access for the view layer

func (m *Model) Job() *store.Job {
	return m.job
}

func (m *Model) Mode() Mode {
	return m.mode
}

func (m *Model) Cursor() int {
	return m.cursor
}

func (m *Model) TaskRows() []*TaskRow {
	rows := make([]*TaskRow, 0, len(m.taskOrder))
	for _, id := range m.taskOrder {
		if row, ok := m.tasks[id]; ok {
			rows = append(rows, row)
		}
	}
	return rows
}

func (m *Model) ChatHistory() []ChatEntry {
	return m.chatHistory
}

func (m *Model) ChatInput() string {
	return m.chatInput
}

func (m *Model) Stats() (total, completed, failed int, elapsed time.Duration) {
	return m.totalTasks,
		m.completedTasks,
		m.failedTasks,
		time.Since(m.startedAt)
}

func (m *Model) Err() error {
	return m.err
}

// SynthResponseCh returns write end for synthesizer to deliver responses
func (m *Model) SynthResponseCh() chan<- string {
	return m.synthResponseCh
}

// SynthInputCh returns read end for synthesizer to receive user input
func (m *Model) SynthInputCh() <-chan string {
	return m.synthInputCh
}

// SynthQuitCh returns read end for synthesizer to detect quit
func (m *Model) SynthQuitCh() <-chan struct{} {
	return m.synthQuitCh
}
