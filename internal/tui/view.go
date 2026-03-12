package tui

import (
	"fmt"
	"strings"

	"github.com/Emmanuel326/recon/internal/store"
	"github.com/charmbracelet/lipgloss"
)

// ── Styles ────────────────────────────────────────────

var (
	styleHeader = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("12")).
			PaddingLeft(1)

	styleBorder = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("8"))

	styleSelected = lipgloss.NewStyle().
			Background(lipgloss.Color("8")).
			Foreground(lipgloss.Color("15"))

	styleDone = lipgloss.NewStyle().
			Foreground(lipgloss.Color("10"))

	styleFailed = lipgloss.NewStyle().
			Foreground(lipgloss.Color("9"))

	styleRetrying = lipgloss.NewStyle().
			Foreground(lipgloss.Color("11"))

	styleRunning = lipgloss.NewStyle().
			Foreground(lipgloss.Color("14"))

	stylePending = lipgloss.NewStyle().
			Foreground(lipgloss.Color("8"))

	styleDim = lipgloss.NewStyle().
			Foreground(lipgloss.Color("8"))

	styleChat = lipgloss.NewStyle().
			Foreground(lipgloss.Color("15"))

	styleUser = lipgloss.NewStyle().
			Foreground(lipgloss.Color("12")).
			Bold(true)

	styleAssistant = lipgloss.NewStyle().
			Foreground(lipgloss.Color("10")).
			Bold(true)

	styleInput = lipgloss.NewStyle().
			Foreground(lipgloss.Color("15")).
			BorderBottom(true).
			BorderStyle(lipgloss.NormalBorder()).
			BorderForeground(lipgloss.Color("12"))
)

// ── View ──────────────────────────────────────────────

func (m *Model) View() string {
	switch m.mode {
	case ModeWatching:
		return m.viewWatching()
	case ModeBriefPrompt:
		return m.viewBriefPrompt()
	case ModeChat:
		return m.viewChat()
	case ModeDone:
		return m.viewDone()
	case ModeError:
		return m.viewError()
	default:
		return ""
	}
}

// ── Watching View ─────────────────────────────────────

func (m *Model) viewWatching() string {
	var b strings.Builder

	total, completed, failed, elapsed := m.Stats()

	// header
	b.WriteString(styleHeader.Render(
		fmt.Sprintf(" RECON  job:%-20s  elapsed:%s",
			m.job.Config.Name,
			formatDuration(elapsed),
		),
	))
	b.WriteString("\n")

	// stats bar
	b.WriteString(styleDim.Render(fmt.Sprintf(
		" workers:%-3d  total:%-4d  done:%-4d  failed:%-4d",
		m.job.Config.Workers,
		total,
		completed,
		failed,
	)))
	b.WriteString("\n\n")

	// task table header
	b.WriteString(styleDim.Render(
		fmt.Sprintf(" %-4s  %-40s  %-10s  %-10s  %s",
			"#", "URL", "STATE", "STAGE", "ATTEMPTS",
		),
	))
	b.WriteString("\n")
	b.WriteString(styleDim.Render(strings.Repeat("─", 80)))
	b.WriteString("\n")

	// task rows
	rows := m.TaskRows()
	for i, row := range rows {
		line := fmt.Sprintf(" %-4d  %-40s  %-10s  %-10s  %d",
			i+1,
			truncate(row.URL, 40),
			stateLabel(row.State),
			string(row.Stage),
			row.Attempts,
		)

		if i == m.cursor {
			b.WriteString(styleSelected.Render(line))
		} else {
			b.WriteString(stateStyle(row.State).Render(line))
		}
		b.WriteString("\n")
	}

	// controls
	b.WriteString("\n")
	b.WriteString(styleDim.Render(
		" [↑↓] navigate  [r] retry  [x] cancel  [p] pause  [q] quit",
	))

	return styleBorder.Render(b.String())
}

// ── Brief Prompt View ─────────────────────────────────

func (m *Model) viewBriefPrompt() string {
	var b strings.Builder

	_, completed, failed, elapsed := m.Stats()

	b.WriteString(styleHeader.Render(
		fmt.Sprintf(" RECON  job:%-20s  COMPLETE", m.job.Config.Name),
	))
	b.WriteString("\n\n")

	b.WriteString(styleDone.Render(
		fmt.Sprintf(" ✓  %d tasks completed  %d failed  elapsed:%s",
			completed, failed, formatDuration(elapsed),
		),
	))
	b.WriteString("\n\n")

	b.WriteString(styleChat.Render(" Use YAML synthesizer prompt? [y/n]"))
	b.WriteString("\n")
	b.WriteString(styleDim.Render(" [q] skip synthesis and quit"))

	return styleBorder.Render(b.String())
}

// ── Chat View ─────────────────────────────────────────

func (m *Model) viewChat() string {
	var b strings.Builder

	b.WriteString(styleHeader.Render(
		fmt.Sprintf(" RECON  job:%-20s  CHAT  [q: exit]",
			m.job.Config.Name,
		),
	))
	b.WriteString("\n\n")

	// chat history
	for _, entry := range m.chatHistory {
		switch entry.Role {
		case "user":
			b.WriteString(styleUser.Render(" You: "))
			b.WriteString(styleChat.Render(entry.Content))
		case "assistant":
			b.WriteString(styleAssistant.Render(" Recon: "))
			b.WriteString(styleChat.Render(entry.Content))
		}
		b.WriteString("\n\n")
	}

	// input line
	b.WriteString(styleDim.Render(strings.Repeat("─", 60)))
	b.WriteString("\n")
	b.WriteString(styleInput.Render(
		fmt.Sprintf(" > %s█", m.chatInput),
	))
	b.WriteString("\n")
	b.WriteString(styleDim.Render(" [enter] send  [q] exit chat"))

	return styleBorder.Render(b.String())
}

// ── Done View ─────────────────────────────────────────

func (m *Model) viewDone() string {
	var b strings.Builder

	b.WriteString(styleHeader.Render(
		fmt.Sprintf(" RECON  job:%-20s  DONE ✓", m.job.Config.Name),
	))
	b.WriteString("\n\n")
	b.WriteString(styleDone.Render(" Job complete. Chat session saved to job log."))
	b.WriteString("\n")
	b.WriteString(styleDim.Render(
		fmt.Sprintf(" export: reconctl export --job=%s", m.job.ID),
	))

	return styleBorder.Render(b.String())
}

// ── Error View ────────────────────────────────────────

func (m *Model) viewError() string {
	var b strings.Builder

	b.WriteString(styleHeader.Render(
		fmt.Sprintf(" RECON  job:%-20s  ERROR", m.job.Config.Name),
	))
	b.WriteString("\n\n")

	errMsg := "unknown error"
	if m.err != nil {
		errMsg = m.err.Error()
	}

	b.WriteString(styleFailed.Render(fmt.Sprintf(" ✗  %s", errMsg)))
	b.WriteString("\n\n")
	b.WriteString(styleDim.Render(" [q] quit"))

	return styleBorder.Render(b.String())
}

// ── Helpers ───────────────────────────────────────────

func stateLabel(state store.TaskState) string {
	switch state {
	case store.StatePending:
		return "PENDING"
	case store.StateRunning:
		return "RUNNING"
	case store.StateDone:
		return "DONE"
	case store.StateFailed:
		return "FAILED"
	case store.StateRetrying:
		return "RETRYING"
	case store.StateDead:
		return "DEAD"
	default:
		return string(state)
	}
}

func stateStyle(state store.TaskState) lipgloss.Style {
	switch state {
	case store.StateDone:
		return styleDone
	case store.StateFailed, store.StateDead:
		return styleFailed
	case store.StateRetrying:
		return styleRetrying
	case store.StateRunning:
		return styleRunning
	default:
		return stylePending
	}
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max-3] + "..."
}

func formatDuration(d interface{}) string {
	dur, ok := d.(interface{ Seconds() float64 })
	if !ok {
		return "?"
	}
	total := int(dur.Seconds())
	hours := total / 3600
	minutes := (total % 3600) / 60
	seconds := total % 60
	return fmt.Sprintf("%02d:%02d:%02d", hours, minutes, seconds)
}
