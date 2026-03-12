package tui

import (
	"fmt"
	"time"

	"github.com/Emmanuel326/recon/internal/dispatcher"
	"github.com/Emmanuel326/recon/internal/store"
	tea "github.com/charmbracelet/bubbletea"
)

// ── Messages ──────────────────────────────────────────
// bubbletea messages are how external events enter the update loop

// EventMsg wraps a dispatcher event for bubbletea
type EventMsg struct {
	Event dispatcher.Event
}

// SynthResponseMsg carries an assistant response into the TUI
type SynthResponseMsg struct {
	Content string
}

// ErrorMsg carries an unrecoverable error into the TUI
type ErrorMsg struct {
	Err error
}

// TickMsg is sent on a regular interval to refresh elapsed time
type TickMsg struct {
	Time time.Time
}

// ── Init ──────────────────────────────────────────────

func (m *Model) Init() tea.Cmd {
	return tea.Batch(
		listenForEvents(m.events),
		listenForSynthResponse(m.synthResponseCh),
		tickCmd(),
	)
}

// ── Update ────────────────────────────────────────────

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case TickMsg:
		return m, tickCmd()

	case EventMsg:
		return m.handleEvent(msg.Event)

	case SynthResponseMsg:
		return m.handleSynthResponse(msg.Content)

	case ErrorMsg:
		m.mode = ModeError
		m.err = msg.Err
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)
	}

	return m, nil
}

// ── Event Handler ─────────────────────────────────────

func (m *Model) handleEvent(e dispatcher.Event) (tea.Model, tea.Cmd) {
	switch e.Kind {

	case dispatcher.EventTaskStarted:
		m.upsertTaskRow(e.TaskID, e.TaskURL, store.StateRunning, store.StageFetch, 0, "")

	case dispatcher.EventTaskDone:
		m.upsertTaskRow(e.TaskID, e.TaskURL, store.StateDone, store.StageFetch, 0, "")
		m.completedTasks++

	case dispatcher.EventTaskFailed:
		m.upsertTaskRow(e.TaskID, e.TaskURL, store.StateFailed, store.StageFetch, 0, e.Error)

	case dispatcher.EventTaskRetrying:
		if row, ok := m.tasks[e.TaskID]; ok {
			row.State = store.StateRetrying
			row.Attempts++
		}

	case dispatcher.EventTaskDead:
		m.upsertTaskRow(e.TaskID, e.TaskURL, store.StateDead, store.StageFetch, 0, e.Error)
		m.failedTasks++

	case dispatcher.EventJobComplete:
		m.mode = ModeBriefPrompt

	case dispatcher.EventJobFailed:
		m.mode = ModeError
		m.err = fmt.Errorf("job %s failed — all tasks dead", e.JobID)
	}

	return m, listenForEvents(m.events)
}

// ── Synth Response Handler ────────────────────────────

func (m *Model) handleSynthResponse(content string) (tea.Model, tea.Cmd) {
	m.chatHistory = append(m.chatHistory, ChatEntry{
		Role:    "assistant",
		Content: content,
	})
	return m, listenForSynthResponse(m.synthResponseCh)
}

// ── Key Handler ───────────────────────────────────────

func (m *Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch m.mode {

	case ModeWatching:
		return m.handleWatchingKey(msg)

	case ModeBriefPrompt:
		return m.handleBriefPromptKey(msg)

	case ModeChat:
		return m.handleChatKey(msg)

	case ModeDone, ModeError:
		if msg.String() == "q" || msg.String() == "ctrl+c" {
			return m, tea.Quit
		}
	}

	return m, nil
}

// ── Watching Mode Keys ────────────────────────────────

func (m *Model) handleWatchingKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {

	case "q", "ctrl+c":
		// quit TUI but job keeps running in background
		return m, tea.Quit

	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}

	case "down", "j":
		if m.cursor < len(m.taskOrder)-1 {
			m.cursor++
		}

	case "r":
		// retry selected task — emit via event bus in future iteration
		// for now move cursor to signal intent
		_ = m.cursor

	case "x":
		// cancel selected task — future iteration
		_ = m.cursor

	case "p":
		// pause job — future iteration
		_ = m.job
	}

	return m, nil
}

// ── Brief Prompt Mode Keys ────────────────────────────

func (m *Model) handleBriefPromptKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {

	case "y", "Y":
		yes := true
		m.useYAMLPrompt = &yes
		m.mode = ModeDone
		return m, tea.Quit // caller handles YAML synthesis after TUI exits

	case "n", "N":
		no := false
		m.useYAMLPrompt = &no
		m.mode = ModeChat
		return m, nil

	case "q", "ctrl+c":
		return m, tea.Quit
	}

	return m, nil
}

// ── Chat Mode Keys ────────────────────────────────────

func (m *Model) handleChatKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {

	case "enter":
		input := m.chatInput
		if input == "" {
			return m, nil
		}

		// clear input
		m.chatInput = ""

		// append to chat history
		m.chatHistory = append(m.chatHistory, ChatEntry{
			Role:    "user",
			Content: input,
		})

		// send to synthesizer — non-blocking
		// synthInputCh is buffered
		select {
		case m.synthInputCh <- input:
		default:
			// channel full — synthesizer is busy
			// message is dropped, user sees no response
			// acceptable tradeoff — avoids blocking TUI
		}

		return m, nil

	case "q", "ctrl+c":
		// signal synthesizer to quit
		select {
		case m.synthQuitCh <- struct{}{}:
		default:
			// already signalled — ignore
		}
		m.mode = ModeDone
		return m, tea.Quit

	case "backspace":
		if len(m.chatInput) > 0 {
			m.chatInput = m.chatInput[:len(m.chatInput)-1]
		}

	default:
		// append printable characters to input
		if len(msg.String()) == 1 {
			m.chatInput += msg.String()
		}
	}

	return m, nil
}

// ── Helpers ───────────────────────────────────────────

// upsertTaskRow creates or updates a task row in the model
func (m *Model) upsertTaskRow(
	id, url string,
	state store.TaskState,
	stage store.TaskStage,
	attempts int,
	errStr string,
) {
	if _, exists := m.tasks[id]; !exists {
		m.tasks[id] = &TaskRow{ID: id, URL: url}
		m.taskOrder = append(m.taskOrder, id)
	}
	row := m.tasks[id]
	row.State = state
	row.Stage = stage
	row.Attempts = attempts
	row.Error = errStr
}

// ── Commands ──────────────────────────────────────────
// bubbletea commands run outside the update loop
// they return messages back into the update loop

// listenForEvents waits for the next dispatcher event
// returns immediately with the event as a message
func listenForEvents(events <-chan dispatcher.Event) tea.Cmd {
	return func() tea.Msg {
		e, ok := <-events
		if !ok {
			// channel closed — no more events
			return nil
		}
		return EventMsg{Event: e}
	}
}

// listenForSynthResponse waits for next synthesizer response
func listenForSynthResponse(ch <-chan string) tea.Cmd {
	return func() tea.Msg {
		resp, ok := <-ch
		if !ok {
			return nil
		}
		return SynthResponseMsg{Content: resp}
	}
}

// tickCmd fires a TickMsg every second to refresh elapsed time
func tickCmd() tea.Cmd {
	return tea.Every(time.Second, func(t time.Time) tea.Msg {
		return TickMsg{Time: t}
	})
}
