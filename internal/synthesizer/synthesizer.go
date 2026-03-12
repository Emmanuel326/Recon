package synthesizer

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/Emmanuel326/recon/internal/pipeline"
	"github.com/Emmanuel326/recon/internal/store"
)

// ── Constants ─────────────────────────────────────────

const (
	synthesizeTimeout  = 90 * time.Second
	maxSynthesisTokens = 3000
	synthesizeModel    = "gpt-4o"
	synthesizeURL      = "https://api.openai.com/v1/chat/completions"
)

// ── Synthesizer ───────────────────────────────────────

type Synthesizer struct {
	apiKey string
	st     *store.Store
}

func New(st *store.Store) (*Synthesizer, error) {
	if st == nil {
		return nil, fmt.Errorf("store cannot be nil")
	}

	apiKey := strings.TrimSpace(os.Getenv("OPENAI_API_KEY"))
	if apiKey == "" {
		return nil, fmt.Errorf("OPENAI_API_KEY environment variable is not set")
	}

	return &Synthesizer{
		apiKey: apiKey,
		st:     st,
	}, nil
}

// ── YAML Mode ─────────────────────────────────────────
// RunFromYAML uses the synthesizer config baked into the job YAML
// No human in the loop — runs immediately, returns brief
// Used by reconctl brief (default, no --interactive flag)

func (s *Synthesizer) RunFromYAML(
	ctx context.Context,
	job *store.Job,
) (*store.BriefSession, error) {
	if ctx == nil {
		return nil, fmt.Errorf("context cannot be nil")
	}
	if job == nil {
		return nil, fmt.Errorf("job cannot be nil")
	}

	cfg := job.Config.Synthesizer
	if cfg.Prompt == "" && cfg.Context == "" {
		return nil, fmt.Errorf(
			"job %s has no synthesizer config — use --interactive flag or add synthesizer block to YAML",
			job.ID,
		)
	}

	prompt, err := s.buildYAMLPrompt(ctx, job)
	if err != nil {
		return nil, fmt.Errorf("failed to build YAML prompt: %w", err)
	}

	synthCtx, cancel := context.WithTimeout(ctx, synthesizeTimeout)
	defer cancel()

	response, err := s.callLLM(synthCtx, []pipeline.LLMMessage{
		{Role: "user", Content: prompt},
	})
	if err != nil {
		return nil, fmt.Errorf("synthesis failed for job %s: %w", job.ID, err)
	}

	session := &store.BriefSession{
		JobID:     job.ID,
		CreatedAt: time.Now(),
		Messages: []store.ChatMessage{
			{
				Role:      "assistant",
				Content:   response,
				Timestamp: time.Now(),
			},
		},
	}

	if err := s.st.SaveBrief(session); err != nil {
		return nil, fmt.Errorf("failed to persist brief session: %w", err)
	}

	return session, nil
}

// ── Interactive Mode ──────────────────────────────────
// RunInteractive opens a chat session against job results
// Used by reconctl brief --interactive and recontui (when user picks N)
// sendFn delivers each assistant response to the caller
// (CLI prints to stdout, TUI renders in chat panel)
// recvFn blocks waiting for the next user message
// returning ("", true) signals the user wants to quit

func (s *Synthesizer) RunInteractive(
	ctx context.Context,
	job *store.Job,
	sendFn func(response string) error,
	recvFn func() (message string, quit bool, err error),
) (*store.BriefSession, error) {
	if ctx == nil {
		return nil, fmt.Errorf("context cannot be nil")
	}
	if job == nil {
		return nil, fmt.Errorf("job cannot be nil")
	}
	if sendFn == nil {
		return nil, fmt.Errorf("sendFn cannot be nil")
	}
	if recvFn == nil {
		return nil, fmt.Errorf("recvFn cannot be nil")
	}

	// build system prompt from job context + enriched results
	systemPrompt, err := s.buildSystemPrompt(ctx, job)
	if err != nil {
		return nil, fmt.Errorf("failed to build system prompt: %w", err)
	}

	session := &store.BriefSession{
		JobID:     job.ID,
		CreatedAt: time.Now(),
	}

	// conversation history — grows with each exchange
	// system prompt is always first
	history := []pipeline.LLMMessage{
		{Role: "system", Content: systemPrompt},
	}

	for {
		// check context before blocking on user input
		if ctx.Err() != nil {
			break
		}

		userMsg, quit, err := recvFn()
		if err != nil {
			return nil, fmt.Errorf("failed to receive user message: %w", err)
		}
		if quit {
			break
		}

		userMsg = strings.TrimSpace(userMsg)
		if userMsg == "" {
			continue
		}

		// append user message to history
		history = append(history, pipeline.LLMMessage{
			Role:    "user",
			Content: userMsg,
		})

		session.Messages = append(session.Messages, store.ChatMessage{
			Role:      "user",
			Content:   userMsg,
			Timestamp: time.Now(),
		})

		// call LLM with full conversation history
		synthCtx, cancel := context.WithTimeout(ctx, synthesizeTimeout)
		response, err := s.callLLM(synthCtx, history)
		cancel() // always cancel — never leak

		if err != nil {
			return nil, fmt.Errorf("llm call failed during chat: %w", err)
		}

		// append assistant response to history for next turn
		history = append(history, pipeline.LLMMessage{
			Role:    "assistant",
			Content: response,
		})

		session.Messages = append(session.Messages, store.ChatMessage{
			Role:      "assistant",
			Content:   response,
			Timestamp: time.Now(),
		})

		// deliver response to caller
		if err := sendFn(response); err != nil {
			return nil, fmt.Errorf("failed to send response to caller: %w", err)
		}

		// persist session after every exchange
		// so partial sessions survive crashes
		if err := s.st.SaveBrief(session); err != nil {
			return nil, fmt.Errorf("failed to persist brief session: %w", err)
		}
	}

	// final persist on exit
	if err := s.st.SaveBrief(session); err != nil {
		return nil, fmt.Errorf("failed to persist final brief session: %w", err)
	}

	return session, nil
}

// ── Prompt Builders ───────────────────────────────────

// buildYAMLPrompt constructs a one-shot prompt from YAML config + results
func (s *Synthesizer) buildYAMLPrompt(
	ctx context.Context,
	job *store.Job,
) (string, error) {
	results, err := s.buildResultsContext(ctx, job)
	if err != nil {
		return "", err
	}

	cfg := job.Config.Synthesizer

	focusLine := ""
	if len(cfg.Focus) > 0 {
		focusLine = fmt.Sprintf("Focus specifically on: %s\n", strings.Join(cfg.Focus, ", "))
	}

	toneLine := "professional"
	if cfg.Tone != "" {
		toneLine = cfg.Tone
	}

	prompt := cfg.Prompt
	if prompt == "" {
		prompt = fmt.Sprintf(
			"Provide a %s intelligence brief based on the data below.",
			toneLine,
		)
	}

	return fmt.Sprintf(`%s

Context: %s
%s
Intelligence data:
%s`,
		prompt,
		cfg.Context,
		focusLine,
		results,
	), nil
}

// buildSystemPrompt constructs the system prompt for interactive mode
func (s *Synthesizer) buildSystemPrompt(
	ctx context.Context,
	job *store.Job,
) (string, error) {
	results, err := s.buildResultsContext(ctx, job)
	if err != nil {
		return "", err
	}

	cfg := job.Config.Synthesizer

	contextLine := ""
	if cfg.Context != "" {
		contextLine = fmt.Sprintf("Company context: %s\n", cfg.Context)
	}

	return fmt.Sprintf(`You are a competitive intelligence analyst.
Answer questions about the intelligence data below accurately and concisely.
Base your answers ONLY on the data provided. Do not assume or invent information.
If data is not available to answer a question, say so explicitly.

%s
Intelligence data collected on %s:
%s`,
		contextLine,
		job.Config.Name,
		results,
	), nil
}

// buildResultsContext assembles enriched task results into a single string
func (s *Synthesizer) buildResultsContext(
	ctx context.Context,
	job *store.Job,
) (string, error) {
	tasks, err := s.st.GetTasksByJob(job.ID)
	if err != nil {
		return "", fmt.Errorf("failed to retrieve tasks for synthesis: %w", err)
	}

	if len(tasks) == 0 {
		return "", fmt.Errorf("no tasks found for job %s", job.ID)
	}

	var builder strings.Builder

	for _, task := range tasks {
		if task.State != store.StateDone {
			continue
		}

		builder.WriteString(fmt.Sprintf("--- %s ---\n", task.Target.URL))

		// prefer enriched data if available, fall back to extracted
		if task.Enriched != "" {
			builder.WriteString(fmt.Sprintf("Enriched signals:\n%s\n", task.Enriched))
		} else if task.Extracted != "" {
			builder.WriteString(fmt.Sprintf("Extracted data:\n%s\n", task.Extracted))
		} else {
			builder.WriteString("No structured data available.\n")
		}

		builder.WriteString("\n")
	}

	result := strings.TrimSpace(builder.String())
	if result == "" {
		return "", fmt.Errorf("no completed task data available for synthesis in job %s", job.ID)
	}

	return result, nil
}

// ── LLM Call ──────────────────────────────────────────

func (s *Synthesizer) callLLM(
	ctx context.Context,
	messages []pipeline.LLMMessage,
) (string, error) {
	if len(messages) == 0 {
		return "", fmt.Errorf("messages cannot be empty")
	}

	reqBody := pipeline.LLMRequest{
		Model:       synthesizeModel,
		Messages:    messages,
		MaxTokens:   maxSynthesisTokens,
		Temperature: 0.3, // slight creativity for narrative synthesis
	}

	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return "", fmt.Errorf("failed to marshal synthesis request: %w", err)
	}

	httpReq, err := pipeline.BuildLLMRequest(ctx, synthesizeURL, s.apiKey, bodyBytes)
	if err != nil {
		return "", err
	}

	respBody, err := pipeline.ExecuteLLMRequest(httpReq)
	if err != nil {
		return "", err
	}

	var llmResp pipeline.LLMResponse
	if err := json.Unmarshal(respBody, &llmResp); err != nil {
		return "", fmt.Errorf("failed to unmarshal synthesis response: %w", err)
	}

	if llmResp.Error != nil {
		return "", fmt.Errorf("llm api error [%s]: %s",
			llmResp.Error.Type, llmResp.Error.Message)
	}

	if len(llmResp.Choices) == 0 {
		return "", fmt.Errorf("llm returned no choices for synthesis")
	}

	content := strings.TrimSpace(llmResp.Choices[0].Message.Content)
	if content == "" {
		return "", fmt.Errorf("llm returned empty synthesis content")
	}

	return content, nil
}
