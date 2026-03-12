package pipeline

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
)

const (
	maxLLMResponseBytes = 10 * 1024 * 1024 // 10MB cap
)

// ── Exported LLM Types ────────────────────────────────
// Exported so synthesizer and other packages can share
// the same request/response structures

type LLMMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type LLMRequest struct {
	Model       string       `json:"model"`
	Messages    []LLMMessage `json:"messages"`
	MaxTokens   int          `json:"max_tokens"`
	Temperature float64      `json:"temperature"`
}

type LLMChoice struct {
	Message LLMMessage `json:"message"`
}

type LLMResponse struct {
	Choices []LLMChoice `json:"choices"`
	Error   *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error"`
}

// BuildLLMRequest constructs an authenticated HTTP request
// for any OpenAI compatible endpoint
// apiKey is never logged — only set in header
func BuildLLMRequest(
	ctx context.Context,
	url string,
	apiKey string,
	body []byte,
) (*http.Request, error) {
	if url == "" {
		return nil, fmt.Errorf("llm url cannot be empty")
	}
	if apiKey == "" {
		return nil, fmt.Errorf("llm apiKey cannot be empty")
	}
	if len(body) == 0 {
		return nil, fmt.Errorf("llm request body cannot be empty")
	}

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		url,
		bytes.NewReader(body),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to build llm http request: %w", err)
	}

	// apiKey never logged — only set in header
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", apiKey))

	return req, nil
}

// ExecuteLLMRequest executes an HTTP request and returns the body
// caps response size to prevent memory exhaustion
func ExecuteLLMRequest(req *http.Request) ([]byte, error) {
	if req == nil {
		return nil, fmt.Errorf("http request cannot be nil")
	}

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("llm http request failed: %w", err)
	}
	defer resp.Body.Close()

	// cap response to prevent memory exhaustion
	limited := io.LimitReader(resp.Body, maxLLMResponseBytes)
	respBody, err := io.ReadAll(limited)
	if err != nil {
		return nil, fmt.Errorf("failed to read llm response body: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf(
			"llm api returned non-2xx status %d: %s",
			resp.StatusCode,
			string(respBody),
		)
	}

	return respBody, nil
}
