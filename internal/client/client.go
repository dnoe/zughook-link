package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	DefaultAPIURL        = "https://api.zughook.dev"
	maxResponseBodyBytes = 20 << 20 // 20 MiB
)

// ValidationIssue represents a structured preflight or EN 16931 finding returned on HTTP 422.
type ValidationIssue struct {
	RuleID     string `json:"rule_id"`
	Term       string `json:"term,omitempty"`
	Field      string `json:"field,omitempty"`
	Message    string `json:"message"`
	FixCommand string `json:"fix_command,omitempty"`
}

// ValidationError is returned when api.zughook.dev rejects a render request with HTTP 422 preflight errors.
type ValidationError struct {
	StatusCode int
	Message    string
	Issues     []ValidationIssue
}

func (e *ValidationError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("zughook preflight rejected (%d): %s", e.StatusCode, e.Message)
	}
	return fmt.Sprintf("zughook preflight rejected (%d) with %d issue(s)", e.StatusCode, len(e.Issues))
}

func readBounded(r io.Reader, maxBytes int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > maxBytes {
		return nil, fmt.Errorf("response body exceeds %d byte limit", maxBytes)
	}
	return b, nil
}

// RenderResponse holds the official KoSIT-verified PDF or XML output from api.zughook.dev.
type RenderResponse struct {
	Profile         string      `json:"profile"`
	Filename        string      `json:"filename"`
	ContentType     string      `json:"content_type"`
	DocumentB64     string      `json:"document_b64"`
	XML             string      `json:"xml,omitempty"`
	Watermarked     bool        `json:"watermarked"`
	KoSITStatus     string      `json:"kosit_status"`
	KoSITAcceptable bool        `json:"kosit_acceptable"`
	KoSITReportHTML string      `json:"kosit_report_html"`
	Errors          []RuleIssue `json:"errors,omitempty"`
	Warnings        []RuleIssue `json:"warnings,omitempty"`
	DurationMs      int64       `json:"duration_ms"`
}

// RuleIssue represents a KoSIT or pre-flight validation error or warning.
type RuleIssue struct {
	RuleID   string `json:"rule_id"`
	Severity string `json:"severity"`
	Location string `json:"location,omitempty"`
	Message  string `json:"message"`
}

// Client communicates with api.zughook.dev (/v1/sandbox/render, /v1/render, /v1/sandbox/diff).
type Client struct {
	BaseURL    string
	APIKey     string
	HTTPClient *http.Client
}

// DefaultTransport and defaultHTTPClient reuse pooled keep-alive connections across CLI calls.
var (
	defaultTransport = func() *http.Transport {
		t := http.DefaultTransport.(*http.Transport).Clone()
		t.MaxIdleConns = 64
		t.MaxIdleConnsPerHost = 16
		t.IdleConnTimeout = 90 * time.Second
		return t
	}()
	defaultHTTPClient = &http.Client{
		Timeout:   30 * time.Second,
		Transport: defaultTransport,
	}
)

// New constructs a Zughook API client.
func New(baseURL, apiKey string) *Client {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = DefaultAPIURL
	}
	return &Client{
		BaseURL:    base,
		APIKey:     strings.TrimSpace(apiKey),
		HTTPClient: defaultHTTPClient,
	}
}

// Render submits a Stripe invoice JSON payload for official KoSIT validation and ZUGFeRD/XRechnung generation.
func (c *Client) Render(ctx context.Context, profile string, invoiceJSON []byte) (*RenderResponse, error) {
	path := "/v1/sandbox/render"
	if c.APIKey != "" {
		path = "/v1/render"
	}

	reqBody, err := json.Marshal(struct {
		Profile string          `json:"profile"`
		Invoice json.RawMessage `json:"invoice"`
	}{
		Profile: profile,
		Invoice: json.RawMessage(invoiceJSON),
	})
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+path, bytes.NewReader(reqBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}

	hc := c.HTTPClient
	if hc == nil {
		hc = defaultHTTPClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request %s%s: %w", c.BaseURL, path, err)
	}
	defer resp.Body.Close()

	raw, err := readBounded(resp.Body, maxResponseBodyBytes)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnprocessableEntity {
		var payload struct {
			Error  string            `json:"error"`
			Issues []ValidationIssue `json:"issues"`
		}
		if json.Unmarshal(raw, &payload) == nil && (payload.Error != "" || len(payload.Issues) > 0) {
			return nil, &ValidationError{
				StatusCode: resp.StatusCode,
				Message:    payload.Error,
				Issues:     payload.Issues,
			}
		}
		return nil, &ValidationError{
			StatusCode: resp.StatusCode,
			Message:    strings.TrimSpace(string(raw)),
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("zughook api %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	var out RenderResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("decode render response: %w", err)
	}
	return &out, nil
}
