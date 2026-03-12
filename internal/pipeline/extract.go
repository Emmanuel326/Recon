package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/Emmanuel326/recon/internal/store"
)

// ── Constants ─────────────────────────────────────────

const (
	extractTimeout    = 60 * time.Second
	openAIBaseURL     = "https://api.openai.com/v1/chat/completions"
	extractModel      = "gpt-4o"
	maxExtractTokens  = 2000
)

// ── LLM Request / Response ────────────────────────────

// use exported types from llm.go
// llmRequest, llmMessage, llmResponse, llmChoice
// are aliases for readability within this file
type llmRequest = LLMRequest
type llmMessage = LLMMessage
type llmChoice = LLMChoice
type llmResponse = LLMResponse

// ── Extract Stage ─────────────────────────────────────

type ExtractStage struct {
	apiKey string
	st     *store.Store
}

func NewExtractStage(st *store.Store) (*ExtractStage, error) {
	if st == nil {
		return nil, fmt.Errorf("store cannot be nil")
	}

	apiKey := os.Getenv("OPENAI_API_KEY")
	if apiKey == "" {
		return nil, fmt.Errorf("OPENAI_API_KEY environment variable is not set")
	}

	return &ExtractStage{
		apiKey: apiKey,
		st:     st,
	}, nil
}

// Run processes all completed fetch tasks for a job
// extracts structured JSON from raw content per target schema
func (e *ExtractStage) Run(
	ctx context.Context,
	job *store.Job,
) error {
	if ctx == nil {
		return fmt.Errorf("context cannot be nil")
	}
	if job == nil {
		return fmt.Errorf("job cannot be nil")
	}

	tasks, err := e.st.GetTasksByJob(job.ID)
	if err != nil {
		return fmt.Errorf("failed to retrieve tasks for extract stage: %w", err)
	}

	successCount := 0
	for _, task := range tasks {
		// only extract from successfully fetched tasks
		if task.State != store.StateDone || task.RawResult == "" {
			continue
		}

		if extractErr := e.extractTask(ctx, task); extractErr != nil {
			// mark task dead if extraction fails permanently
			task.State = store.StateDead
			task.Error = fmt.Sprintf("extract failed: %v", extractErr)
			task.CompletedAt = time.Now()

			if saveErr := e.st.SaveTask(task); saveErr != nil {
				return fmt.Errorf(
					"failed to persist dead state for task %s: %w",
					task.ID, saveErr,
				)
			}
			continue
		}

		successCount++
	}

	if successCount == 0 {
		return fmt.Errorf("extract stage: no tasks extracted successfully for job %s", job.ID)
	}

	return nil
}

// extractTask runs LLM extraction on a single task
func (e *ExtractStage) extractTask(ctx context.Context, task *store.Task) error {
	prompt := e.buildPrompt(task)

	// per-task context with timeout
	extractCtx, cancel := context.WithTimeout(ctx, extractTimeout)
	defer cancel() // always cancel — never leak

	result, err := e.callLLM(extractCtx, prompt)
	if err != nil {
		return fmt.Errorf("llm call failed for %s: %w", task.Target.URL, err)
	}

	// validate that result is parseable JSON
	if !isValidJSON(result) {
		return fmt.Errorf("llm returned non-JSON response for %s", task.Target.URL)
	}

	task.Extracted = result
	task.Stage = store.StageExtract

	if err := e.st.SaveTask(task); err != nil {
		return fmt.Errorf("failed to persist extracted result for task %s: %w", task.ID, err)
	}

	return nil
}

// buildPrompt constructs a strict extraction prompt
// using the target goal and output schema from YAML
func (e *ExtractStage) buildPrompt(task *store.Task) string {
	schemaLines := make([]string, 0, len(task.Target.Output.Schema))
	for field, kind := range task.Target.Output.Schema {
		schemaLines = append(schemaLines, fmt.Sprintf("  - %s: %s", field, kind))
	}
	schema := strings.Join(schemaLines, "\n")

	return fmt.Sprintf(`You are a precise data extraction engine.

Goal: %s

Extract ONLY the following fields from the content below.
Return a single valid JSON object with these fields:
%s

Rules:
- Return ONLY raw JSON. No markdown, no explanation, no preamble.
- Use null for any field not found in the content.
- Do not invent or assume data not present in the content.
- Arrays should be empty [] not null when no items found.

Content:
%s`,
		task.Target.Goal,
		schema,
		task.RawResult,
	)
}

// callLLM sends a prompt to OpenAI and returns the response string
func (e *ExtractStage) callLLM(ctx context.Context, prompt string) (string, error) {
	reqBody := llmRequest{
		Model: extractModel,
		Messages: []llmMessage{
			{Role: "user", Content: prompt},
		},
		MaxTokens:   maxExtractTokens,
		Temperature: 0, // deterministic extraction — no creativity
	}

	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return "", fmt.Errorf("failed to marshal llm request: %w", err)
	}

	httpReq, err := BuildLLMRequest(ctx, openAIBaseURL, e.apiKey, bodyBytes)
	if err != nil {
		return "", err
	}

	respBody, err := ExecuteLLMRequest(httpReq)
	if err != nil {
		return "", err
	}

	var llmResp llmResponse
	if err := json.Unmarshal(respBody, &llmResp); err != nil {
		return "", fmt.Errorf("failed to unmarshal llm response: %w", err)
	}

	if llmResp.Error != nil {
		return "", fmt.Errorf("llm api error [%s]: %s",
			llmResp.Error.Type, llmResp.Error.Message)
	}

	if len(llmResp.Choices) == 0 {
		return "", fmt.Errorf("llm returned no choices")
	}

	content := strings.TrimSpace(llmResp.Choices[0].Message.Content)
	if content == "" {
		return "", fmt.Errorf("llm returned empty content")
	}

	return content, nil
}

// isValidJSON checks if a string is parseable JSON
func isValidJSON(s string) bool {
	var js json.RawMessage
	return json.Unmarshal([]byte(s), &js) == nil
}
