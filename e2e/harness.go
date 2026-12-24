package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// Config controls how the E2E suite targets an instance under test.
type Config struct {
	BaseURL      string
	WebURL       string
	Mode         string // "quick" (primary profile per case) or "full" (all profiles)
	UpdateGolden bool
	Filter       string
	APIKey       string
	PaceDiff     time.Duration
	PaceRender   time.Duration
	RetryDelay   time.Duration
}

// ConfigFromEnv loads E2E execution settings from environment variables.
// When ZUGHOOK_E2E_URL is unset, live network tests skip cleanly so offline
// `go test ./...` remains fast and deterministic.
func ConfigFromEnv() Config {
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("ZUGHOOK_E2E_URL")), "/")
	web := strings.TrimRight(strings.TrimSpace(os.Getenv("ZUGHOOK_E2E_WEB_URL")), "/")
	if web == "" && base != "" {
		if u, err := url.Parse(base); err == nil && strings.EqualFold(u.Hostname(), "api.zughook.dev") {
			web = "https://zughook.dev"
		} else {
			web = base
		}
	}

	mode := strings.ToLower(strings.TrimSpace(os.Getenv("ZUGHOOK_E2E_MODE")))
	if mode != "quick" && mode != "full" {
		if isLocalURL(base) {
			mode = "full"
		} else {
			mode = "quick"
		}
	}

	paceDiff := time.Duration(0)
	paceRender := time.Duration(0)
	if !isLocalURL(base) && mode == "full" {
		// Remote production rate limits are 20/min diff and 5/min render.
		paceDiff = 3100 * time.Millisecond
		paceRender = 12500 * time.Millisecond
	}
	if msStr := strings.TrimSpace(os.Getenv("ZUGHOOK_E2E_PACE_MS")); msStr != "" {
		if ms, err := strconv.Atoi(msStr); err == nil && ms >= 0 {
			paceDiff = time.Duration(ms) * time.Millisecond
			paceRender = time.Duration(ms) * time.Millisecond
		}
	}

	return Config{
		BaseURL:      base,
		WebURL:       web,
		Mode:         mode,
		UpdateGolden: strings.TrimSpace(os.Getenv("ZUGHOOK_E2E_UPDATE_GOLDEN")) == "1",
		Filter:       strings.TrimSpace(os.Getenv("ZUGHOOK_E2E_FILTER")),
		APIKey:       strings.TrimSpace(os.Getenv("ZUGHOOK_E2E_API_KEY")),
		PaceDiff:     paceDiff,
		PaceRender:   paceRender,
		RetryDelay:   3500 * time.Millisecond,
	}
}

func isLocalURL(raw string) bool {
	if raw == "" {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}

// HealthResponse matches GET /healthz.
type HealthResponse struct {
	OK          bool   `json:"ok"`
	KoSITOK     bool   `json:"kosit_ok"`
	KoSITBundle string `json:"kosit_bundle"`
}

// ProfileInfo matches an entry from GET /v1/profiles.
type ProfileInfo struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Syntax          string `json:"syntax"`
	CustomizationID string `json:"customization_id"`
	ProfileID       string `json:"profile_id"`
	MustangProfile  string `json:"mustang_profile,omitempty"`
	OutputType      string `json:"output_type"`
	Filename        string `json:"filename"`
	StandardVersion string `json:"standard_version"`
	FrenchSIRENMode bool   `json:"french_siren_mode,omitempty"`
}

// RuleIssue represents a KoSIT or preflight validation finding.
type RuleIssue struct {
	RuleID   string `json:"rule_id"`
	Severity string `json:"severity"`
	Location string `json:"location,omitempty"`
	Message  string `json:"message"`
}

// DiffResponse matches POST /v1/sandbox/diff.
type DiffResponse struct {
	Profile             string          `json:"profile"`
	ProfileName         string          `json:"profile_name,omitempty"`
	KoSITStatus         string          `json:"kosit_status"`
	KoSITAcceptable     bool            `json:"kosit_acceptable"`
	XML                 string          `json:"xml,omitempty"`
	Preflight           json.RawMessage `json:"preflight,omitempty"`
	Errors              []RuleIssue     `json:"errors"`
	Warnings            []RuleIssue     `json:"warnings"`
	ReportHTML          string          `json:"report_html,omitempty"`
	ReconciliationNotes []string        `json:"reconciliation_notes,omitempty"`
	DurationMs          int64           `json:"duration_ms"`
}

// RenderResponse matches POST /v1/sandbox/render and POST /v1/render.
type RenderResponse struct {
	Profile             string      `json:"profile"`
	Filename            string      `json:"filename"`
	ContentType         string      `json:"content_type"`
	DocumentB64         string      `json:"document_b64"`
	XML                 string      `json:"xml,omitempty"`
	Watermarked         bool        `json:"watermarked"`
	PDFValid            bool        `json:"pdf_valid"`
	KoSITStatus         string      `json:"kosit_status"`
	KoSITAcceptable     bool        `json:"kosit_acceptable"`
	KoSITReportHTML     string      `json:"kosit_report_html,omitempty"`
	ReconciliationNotes []string    `json:"reconciliation_notes,omitempty"`
	VATDriftWarning     string      `json:"vat_drift_warning,omitempty"`
	Errors              []RuleIssue `json:"errors,omitempty"`
	Warnings            []RuleIssue `json:"warnings,omitempty"`
	DurationMs          int64       `json:"duration_ms"`
}

// VerifyXMLResponse matches POST /v1/verify.
type VerifyXMLResponse struct {
	Acceptable     bool        `json:"acceptable"`
	Recommendation string      `json:"recommendation"`
	Errors         []RuleIssue `json:"errors"`
	Warnings       []RuleIssue `json:"warnings"`
	ReportHTML     string      `json:"report_html,omitempty"`
	DurationMs     int64       `json:"duration_ms"`
}

// Client is an HTTP driver for running E2E protocol assertions against any zughook instance.
type Client struct {
	cfg         Config
	httpClient  *http.Client
	diffCalls   atomic.Int64
	renderCalls atomic.Int64
}

// NewClient constructs an E2E HTTP client from Config.
func NewClient(cfg Config) *Client {
	return &Client{
		cfg: cfg,
		httpClient: &http.Client{
			Timeout: 35 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

func (c *Client) retryDelay() time.Duration {
	if c.cfg.RetryDelay > 0 {
		return c.cfg.RetryDelay
	}
	return 3500 * time.Millisecond
}

func (c *Client) doWithRetry(ctx context.Context, method, fullURL, contentType, authHeader string, body []byte, default429Wait time.Duration) (int, []byte, error) {
	const maxAttempts = 4
	for attempt := 0; attempt < maxAttempts; attempt++ {
		var rdr io.Reader
		if body != nil {
			rdr = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, fullURL, rdr)
		if err != nil {
			return 0, nil, err
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		if authHeader != "" {
			req.Header.Set("Authorization", authHeader)
		}
		resp, err := c.httpClient.Do(req)
		if err != nil {
			return 0, nil, fmt.Errorf("%s %s: %w", method, fullURL, err)
		}
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		resp.Body.Close()
		if readErr != nil {
			return resp.StatusCode, nil, readErr
		}
		if resp.StatusCode == http.StatusTooManyRequests && attempt < maxAttempts-1 {
			const maxRetryAfter = 30 * time.Second
			wait := default429Wait
			if ra := strings.TrimSpace(resp.Header.Get("Retry-After")); ra != "" {
				if sec, convErr := strconv.Atoi(ra); convErr == nil && sec > 0 {
					raWait := time.Duration(sec) * time.Second
					if raWait > wait {
						wait = raWait
					}
				}
			}
			if wait > maxRetryAfter {
				wait = maxRetryAfter
			}
			select {
			case <-ctx.Done():
				return resp.StatusCode, raw, ctx.Err()
			case <-time.After(wait):
			}
			continue
		}
		return resp.StatusCode, raw, nil
	}
	return http.StatusTooManyRequests, nil, fmt.Errorf("%s %s: exhausted retries on 429", method, fullURL)
}

// Healthz fetches GET /healthz from WebURL (or BaseURL fallback).
func (c *Client) Healthz(ctx context.Context) (*HealthResponse, int, error) {
	base := c.cfg.WebURL
	if base == "" {
		base = c.cfg.BaseURL
	}
	code, raw, err := c.doWithRetry(ctx, http.MethodGet, base+"/healthz", "", "", nil, c.retryDelay())
	if err != nil {
		return nil, code, err
	}
	if code < 200 || code >= 300 {
		return nil, code, fmt.Errorf("GET %s/healthz returned %d: %s", base, code, strings.TrimSpace(string(raw)))
	}
	var out HealthResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, code, fmt.Errorf("decode /healthz: %w", err)
	}
	return &out, code, nil
}

// Profiles fetches GET /v1/profiles.
func (c *Client) Profiles(ctx context.Context) ([]ProfileInfo, int, error) {
	code, raw, err := c.doWithRetry(ctx, http.MethodGet, c.cfg.BaseURL+"/v1/profiles", "", "", nil, c.retryDelay())
	if err != nil {
		return nil, code, err
	}
	if code < 200 || code >= 300 {
		return nil, code, fmt.Errorf("GET /v1/profiles returned %d: %s", code, strings.TrimSpace(string(raw)))
	}
	var wrap struct {
		Profiles []ProfileInfo `json:"profiles"`
	}
	if err := json.Unmarshal(raw, &wrap); err != nil {
		return nil, code, fmt.Errorf("decode /v1/profiles: %w", err)
	}
	return wrap.Profiles, code, nil
}

// CheckStatus issues an unauthenticated request and returns only the HTTP status code.
func (c *Client) CheckStatus(ctx context.Context, method, path string) (int, error) {
	base := c.cfg.BaseURL
	if strings.HasPrefix(path, "/statusz") && c.cfg.WebURL != "" {
		base = c.cfg.WebURL
	}
	code, _, err := c.doWithRetry(ctx, method, base+path, "", "", nil, c.retryDelay())
	return code, err
}

// SandboxDiff posts a Stripe invoice JSON object to POST /v1/sandbox/diff.
func (c *Client) SandboxDiff(ctx context.Context, profile string, invoiceJSON []byte) (*DiffResponse, error) {
	calls := c.diffCalls.Add(1)
	if c.cfg.PaceDiff > 0 && calls > 18 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(c.cfg.PaceDiff):
		}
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
	code, raw, err := c.doWithRetry(ctx, http.MethodPost, c.cfg.BaseURL+"/v1/sandbox/diff", "application/json", "", reqBody, c.retryDelay())
	if err != nil {
		return nil, err
	}
	if code < 200 || code >= 300 {
		return nil, fmt.Errorf("POST /v1/sandbox/diff returned %d: %s", code, strings.TrimSpace(string(raw)))
	}
	var out DiffResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("decode /v1/sandbox/diff: %w", err)
	}
	return &out, nil
}

// SandboxRender posts a Stripe invoice JSON object to POST /v1/sandbox/render.
func (c *Client) SandboxRender(ctx context.Context, profile string, invoiceJSON []byte) (*RenderResponse, error) {
	calls := c.renderCalls.Add(1)
	if c.cfg.PaceRender > 0 && calls > 4 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(c.cfg.PaceRender):
		}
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
	wait := c.retryDelay()
	if wait < 12*time.Second && c.cfg.RetryDelay == 0 {
		wait = 13 * time.Second
	}
	code, raw, err := c.doWithRetry(ctx, http.MethodPost, c.cfg.BaseURL+"/v1/sandbox/render", "application/json", "", reqBody, wait)
	if err != nil {
		return nil, err
	}
	if code < 200 || code >= 300 {
		return nil, fmt.Errorf("POST /v1/sandbox/render returned %d: %s", code, strings.TrimSpace(string(raw)))
	}
	var out RenderResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("decode /v1/sandbox/render: %w", err)
	}
	return &out, nil
}

// LiveRender posts a Stripe invoice JSON object to POST /v1/render using Bearer APIKey.
func (c *Client) LiveRender(ctx context.Context, profile string, invoiceJSON []byte) (*RenderResponse, error) {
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
	code, raw, err := c.doWithRetry(ctx, http.MethodPost, c.cfg.BaseURL+"/v1/render", "application/json", "Bearer "+c.cfg.APIKey, reqBody, c.retryDelay())
	if err != nil {
		return nil, err
	}
	if code < 200 || code >= 300 {
		return nil, fmt.Errorf("POST /v1/render returned %d: %s", code, strings.TrimSpace(string(raw)))
	}
	var out RenderResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("decode /v1/render: %w", err)
	}
	return &out, nil
}

// VerifyXML posts raw XML bytes to POST /v1/verify using Bearer APIKey.
func (c *Client) VerifyXML(ctx context.Context, xmlBytes []byte) (*VerifyXMLResponse, error) {
	code, raw, err := c.doWithRetry(ctx, http.MethodPost, c.cfg.BaseURL+"/v1/verify", "application/xml", "Bearer "+c.cfg.APIKey, xmlBytes, c.retryDelay())
	if err != nil {
		return nil, err
	}
	if code < 200 || code >= 300 {
		return nil, fmt.Errorf("POST /v1/verify returned %d: %s", code, strings.TrimSpace(string(raw)))
	}
	var out VerifyXMLResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("decode /v1/verify: %w", err)
	}
	return &out, nil
}
