package tinyfish

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

// ── Constants ─────────────────────────────────────────

const (
	baseURL        = "https://api.tinyfish.io/v1"
	defaultTimeout = 30 * time.Second
	maxBodyBytes   = 5 * 1024 * 1024 // 5MB response cap
)

// ── Error Types ───────────────────────────────────────

type ErrorKind int

const (
	ErrKindRetryable  ErrorKind = iota // 429, 503 — try again
	ErrKindPermanent                   // 400, 404 — do not retry
	ErrKindTimeout                     // context deadline exceeded
)

type TinyFishError struct {
	Kind       ErrorKind
	StatusCode int
	Message    string
}

func (e *TinyFishError) Error() string {
	return fmt.Sprintf("tinyfish error [%d]: %s", e.StatusCode, e.Message)
}

func (e *TinyFishError) IsRetryable() bool {
	return e.Kind == ErrKindRetryable
}

// ── Request / Response ────────────────────────────────

type ScrapeRequest struct {
	URL     string `json:"url"`
	Goal    string `json:"goal"`
	Browser struct {
		Profile    string `json:"profile"`
		Javascript bool   `json:"javascript"`
	} `json:"browser"`
}

type ScrapeResponse struct {
	Content  string `json:"content"`
	TokensUsed int  `json:"tokens_used"`
}

// ── Client ────────────────────────────────────────────

type Client struct {
	apiKey     string
	httpClient *http.Client
}

// New reads the API key from environment — never from args
// to prevent key exposure in process list or logs
func New() (*Client, error) {
	apiKey := os.Getenv("TINYFISH_API_KEY")
	if apiKey == "" {
		return nil, fmt.Errorf(
			"TINYFISH_API_KEY environment variable is not set",
		)
	}

	return &Client{
		apiKey: apiKey,
		httpClient: &http.Client{
			Timeout: defaultTimeout,
		},
	}, nil
}

// Scrape calls the TinyFish API with a context for timeout control
// The caller is responsible for passing a context with deadline
func (c *Client) Scrape(ctx context.Context, req ScrapeRequest) (*ScrapeResponse, error) {
	if req.URL == "" {
		return nil, &TinyFishError{
			Kind:    ErrKindPermanent,
			Message: "url cannot be empty",
		}
	}
	if req.Goal == "" {
		return nil, &TinyFishError{
			Kind:    ErrKindPermanent,
			Message: "goal cannot be empty",
		}
	}

	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal scrape request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		fmt.Sprintf("%s/scrape", baseURL),
		bytes.NewReader(body),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to build http request: %w", err)
	}

	// set headers — never log apiKey
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", fmt.Sprintf("Bearer %s", c.apiKey))

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		// check if context was cancelled or timed out
		if ctx.Err() != nil {
			return nil, &TinyFishError{
				Kind:    ErrKindTimeout,
				Message: fmt.Sprintf("request cancelled or timed out: %v", ctx.Err()),
			}
		}
		return nil, fmt.Errorf("http request failed: %w", err)
	}
	defer resp.Body.Close()

	// cap response body to prevent memory exhaustion
	limited := io.LimitReader(resp.Body, maxBodyBytes)
	respBody, err := io.ReadAll(limited)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}

	if err := classifyStatusCode(resp.StatusCode, respBody); err != nil {
		return nil, err
	}

	var result ScrapeResponse
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("failed to unmarshal response: %w", err)
	}

	if result.Content == "" {
		return nil, &TinyFishError{
			Kind:    ErrKindRetryable,
			Message: "tinyfish returned empty content",
		}
	}

	return &result, nil
}

// classifyStatusCode maps HTTP status to a typed error
// so retry logic upstream knows what to do
func classifyStatusCode(code int, body []byte) error {
	if code >= 200 && code < 300 {
		return nil
	}

	msg := string(body)

	switch {
	case code == 429:
		return &TinyFishError{
			Kind:       ErrKindRetryable,
			StatusCode: code,
			Message:    fmt.Sprintf("rate limited: %s", msg),
		}
	case code == 503:
		return &TinyFishError{
			Kind:       ErrKindRetryable,
			StatusCode: code,
			Message:    fmt.Sprintf("service unavailable: %s", msg),
		}
	case code == 400:
		return &TinyFishError{
			Kind:       ErrKindPermanent,
			StatusCode: code,
			Message:    fmt.Sprintf("bad request: %s", msg),
		}
	case code == 401:
		return &TinyFishError{
			Kind:       ErrKindPermanent,
			StatusCode: code,
			Message:    "unauthorised — check TINYFISH_API_KEY",
		}
	case code == 404:
		return &TinyFishError{
			Kind:       ErrKindPermanent,
			StatusCode: code,
			Message:    fmt.Sprintf("not found: %s", msg),
		}
	default:
		return &TinyFishError{
			Kind:       ErrKindRetryable,
			StatusCode: code,
			Message:    fmt.Sprintf("unexpected status %d: %s", code, msg),
		}
	}
}
