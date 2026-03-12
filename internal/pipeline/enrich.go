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
	enrichTimeout   = 60 * time.Second
	maxEnrichTokens = 1000
)

// ── Enriched Signal ───────────────────────────────────
// Structured classification on top of raw extracted data

type EnrichedSignal struct {
	HiringVelocity  string   `json:"hiring_velocity"`  // accelerating | stable | contracting
	PricingTrend    string   `json:"pricing_trend"`    // increased | decreased | unchanged | unknown
	ProductMomentum string   `json:"product_momentum"` // high | medium | low
	RiskSignals     []string `json:"risk_signals"`
	Opportunities   []string `json:"opportunities"`
}

// ── Enrich Stage ──────────────────────────────────────

type EnrichStage struct {
	apiKey string
	st     *store.Store
}

func NewEnrichStage(st *store.Store) (*EnrichStage, error) {
	if st == nil {
		return nil, fmt.Errorf("store cannot be nil")
	}

	// reuse OPENAI_API_KEY — same provider as extract
	apiKey := getEnvStrict("OPENAI_API_KEY")
	if apiKey == "" {
		return nil, fmt.Errorf("OPENAI_API_KEY environment variable is not set")
	}

	return &EnrichStage{
		apiKey: apiKey,
		st:     st,
	}, nil
}

// Run processes all tasks that have extracted data
// classifies signals into structured enrichment JSON
func (e *EnrichStage) Run(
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
		return fmt.Errorf("failed to retrieve tasks for enrich stage: %w", err)
	}

	successCount := 0

	for _, task := range tasks {
		// only enrich tasks that have extracted data
		if task.Extracted == "" {
			continue
		}

		if enrichErr := e.enrichTask(ctx, task); enrichErr != nil {
			// non-fatal — log in task error but do not halt pipeline
			task.Error = fmt.Sprintf("enrich failed: %v", enrichErr)
			task.CompletedAt = time.Now()

			if saveErr := e.st.SaveTask(task); saveErr != nil {
				return fmt.Errorf(
					"failed to persist enrich error for task %s: %w",
					task.ID, saveErr,
				)
			}
			continue
		}

		successCount++
	}

	if successCount == 0 {
		return fmt.Errorf("enrich stage: no tasks enriched successfully for job %s", job.ID)
	}

	return nil
}

// enrichTask runs LLM classification on a single task's extracted data
func (e *EnrichStage) enrichTask(ctx context.Context, task *store.Task) error {
	prompt := e.buildPrompt(task)

	enrichCtx, cancel := context.WithTimeout(ctx, enrichTimeout)
	defer cancel() // always cancel — never leak

	result, err := e.callEnrichLLM(enrichCtx, prompt)
	if err != nil {
		return fmt.Errorf("llm enrichment failed for %s: %w", task.Target.URL, err)
	}

	// validate JSON before persisting
	if !isValidJSON(result) {
		return fmt.Errorf("llm returned non-JSON enrichment for %s", task.Target.URL)
	}

	// validate the enrichment has expected fields
	if err := validateEnrichedSignal(result); err != nil {
		return fmt.Errorf("invalid enrichment structure for %s: %w", task.Target.URL, err)
	}

	task.Enriched = result
	task.Stage = store.StageEnrich

	if err := e.st.SaveTask(task); err != nil {
		return fmt.Errorf(
			"failed to persist enriched result for task %s: %w",
			task.ID, err,
		)
	}

	return nil
}

// buildPrompt constructs a strict classification prompt
// using the extracted JSON as input
func (e *EnrichStage) buildPrompt(task *store.Task) string {
	return fmt.Sprintf(`You are a competitive intelligence classifier.

Analyse the extracted data below and classify it.
Return ONLY a single valid JSON object with exactly these fields:

{
  "hiring_velocity": "accelerating" | "stable" | "contracting",
  "pricing_trend": "increased" | "decreased" | "unchanged" | "unknown",
  "product_momentum": "high" | "medium" | "low",
  "risk_signals": ["string"],
  "opportunities": ["string"]
}

Rules:
- Return ONLY raw JSON. No markdown, no explanation, no preamble.
- hiring_velocity: accelerating if job count growing, contracting if shrinking
- pricing_trend: based on any pricing data present, unknown if no pricing data
- product_momentum: high if many new features/announcements, low if stagnant
- risk_signals: specific observable risks e.g. "key engineer departures"
- opportunities: specific observable opportunities e.g. "expanding into enterprise"
- Use empty arrays [] for risk_signals and opportunities if none found
- Base classification ONLY on data provided, never assume

Extracted data:
%s`, task.Extracted)
}

// callEnrichLLM sends enrichment prompt to OpenAI
func (e *EnrichStage) callEnrichLLM(ctx context.Context, prompt string) (string, error) {
	reqBody := llmRequest{
		Model: extractModel,
		Messages: []llmMessage{
			{Role: "user", Content: prompt},
		},
		MaxTokens:   maxEnrichTokens,
		Temperature: 0, // deterministic classification
	}

	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return "", fmt.Errorf("failed to marshal enrich llm request: %w", err)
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
		return "", fmt.Errorf("failed to unmarshal enrich llm response: %w", err)
	}

	if llmResp.Error != nil {
		return "", fmt.Errorf("llm api error [%s]: %s",
			llmResp.Error.Type, llmResp.Error.Message)
	}

	if len(llmResp.Choices) == 0 {
		return "", fmt.Errorf("llm returned no choices for enrichment")
	}

	content := strings.TrimSpace(llmResp.Choices[0].Message.Content)
	if content == "" {
		return "", fmt.Errorf("llm returned empty enrichment content")
	}

	return content, nil
}

// validateEnrichedSignal checks the enriched JSON has required fields
func validateEnrichedSignal(raw string) error {
	var signal EnrichedSignal
	if err := json.Unmarshal([]byte(raw), &signal); err != nil {
		return fmt.Errorf("failed to parse enriched signal: %w", err)
	}

	validVelocities := map[string]bool{
		"accelerating": true,
		"stable":       true,
		"contracting":  true,
	}
	if !validVelocities[signal.HiringVelocity] {
		return fmt.Errorf("invalid hiring_velocity value: %s", signal.HiringVelocity)
	}

	validTrends := map[string]bool{
		"increased": true,
		"decreased": true,
		"unchanged": true,
		"unknown":   true,
	}
	if !validTrends[signal.PricingTrend] {
		return fmt.Errorf("invalid pricing_trend value: %s", signal.PricingTrend)
	}

	validMomentum := map[string]bool{
		"high":   true,
		"medium": true,
		"low":    true,
	}
	if !validMomentum[signal.ProductMomentum] {
		return fmt.Errorf("invalid product_momentum value: %s", signal.ProductMomentum)
	}

	return nil
}

// getEnvStrict reads an env var — returns empty string if not set
// never panics — caller decides how to handle missing value
func getEnvStrict(key string) string {
	return strings.TrimSpace(os.Getenv(key))
}
