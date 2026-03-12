package store

import "time"

// ── Task States ──────────────────────────────────────

type TaskState string

const (
	StatePending  TaskState = "pending"
	StateRunning  TaskState = "running"
	StateDone     TaskState = "done"
	StateFailed   TaskState = "failed"
	StateRetrying TaskState = "retrying"
	StateDead     TaskState = "dead"
)

// ── Pipeline Stages ───────────────────────────────────

type TaskStage string

const (
	StageFetch      TaskStage = "fetch"
	StageExtract    TaskStage = "extract"
	StageEnrich     TaskStage = "enrich"
	StageDiff       TaskStage = "diff"
	StageSynthesize TaskStage = "synthesize"
)

// ── Job States ────────────────────────────────────────

type JobState string

const (
	JobPending   JobState = "pending"
	JobRunning   JobState = "running"
	JobComplete  JobState = "complete"
	JobFailed    JobState = "failed"
	JobPaused    JobState = "paused"
)

// ── YAML Config Structures ────────────────────────────

type BrowserProfile struct {
	Profile    string `yaml:"profile"`
	Javascript bool   `yaml:"javascript"`
}

type OutputSchema struct {
	Schema map[string]string `yaml:"schema"`
}

type SynthesizerConfig struct {
	Context string   `yaml:"context"`
	Focus   []string `yaml:"focus"`
	Tone    string   `yaml:"tone"`
	Prompt  string   `yaml:"prompt"`
}

type Target struct {
	URL     string         `yaml:"url"`
	Goal    string         `yaml:"goal"`
	Output  OutputSchema   `yaml:"output"`
	Browser BrowserProfile `yaml:"browser"`
}

type JobConfig struct {
	Name        string            `yaml:"name"`
	Workers     int               `yaml:"workers"`
	Targets     []Target          `yaml:"targets"`
	Synthesizer SynthesizerConfig `yaml:"synthesizer"`
}

// ── Core Models ───────────────────────────────────────

type Task struct {
	ID          string
	JobID       string
	Target      Target
	Stage       TaskStage
	State       TaskState
	Attempts    int
	MaxRetries  int
	Error       string
	RawResult   string
	Extracted   string
	Enriched    string
	StartedAt   time.Time
	CompletedAt time.Time
}

type Job struct {
	ID          string
	Config      JobConfig
	State       JobState
	CreatedAt   time.Time
	CompletedAt time.Time
}

// ── Chat / Brief Models ───────────────────────────────

type ChatMessage struct {
	Role      string // "user" | "assistant"
	Content   string
	Timestamp time.Time
}

type BriefSession struct {
	JobID     string
	Messages  []ChatMessage
	CreatedAt time.Time
}
