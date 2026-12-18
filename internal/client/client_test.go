package client

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestRenderSandboxAndLivePaths(t *testing.T) {
	var seenPath, seenAuth, seenBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPath = r.URL.Path
		seenAuth = r.Header.Get("Authorization")
		raw, _ := io.ReadAll(r.Body)
		seenBody = string(raw)
		b64 := base64.StdEncoding.EncodeToString([]byte("%PDF-1.7 test"))
		_, _ = w.Write([]byte(`{"profile":"zugferd-2.5","filename":"out.pdf","content_type":"application/pdf","document_b64":"` + b64 + `","watermarked":true,"kosit_status":"ACCEPT","kosit_acceptable":true,"kosit_report_html":"<html>ok</html>","duration_ms":42}`))
	}))
	defer srv.Close()

	c := New(srv.URL+"/", "")
	res, err := c.Render(context.Background(), "zugferd-2.5", []byte(`{"id":"in_1"}`))
	if err != nil {
		t.Fatal(err)
	}
	if seenPath != "/v1/sandbox/render" || seenAuth != "" {
		t.Fatalf("expected sandbox path without auth, got path=%q auth=%q", seenPath, seenAuth)
	}
	if !strings.Contains(seenBody, `"profile":"zugferd-2.5"`) || !strings.Contains(seenBody, `"id":"in_1"`) {
		t.Fatalf("unexpected request JSON payload: %s", seenBody)
	}
	if !res.KoSITAcceptable || res.KoSITStatus != "ACCEPT" {
		t.Fatalf("unexpected response: %+v", res)
	}

	cLive := New(srv.URL, " zh_live_secret ")
	cLive.HTTPClient = nil
	if _, err := cLive.Render(context.Background(), "xrechnung-3.0", []byte(`{"id":"in_1"}`)); err != nil {
		t.Fatal(err)
	}
	if seenPath != "/v1/render" || seenAuth != "Bearer zh_live_secret" {
		t.Fatalf("expected live path with bearer auth, got path=%q auth=%q", seenPath, seenAuth)
	}
}

func TestClientDefaultsErrorsCancellationAndConcurrency(t *testing.T) {
	def := New("", "")
	if def.BaseURL != DefaultAPIURL {
		t.Fatalf("expected DefaultAPIURL %q, got %q", DefaultAPIURL, def.BaseURL)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("Authorization") {
		case "Bearer ok":
			var req struct {
				Profile string `json:"profile"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			b64 := base64.StdEncoding.EncodeToString([]byte("%PDF"))
			_, _ = w.Write([]byte(`{"profile":"` + req.Profile + `","filename":"out.pdf","content_type":"application/pdf","document_b64":"` + b64 + `","kosit_status":"ACCEPT","kosit_acceptable":true}`))
		case "Bearer bad_json":
			_, _ = w.Write([]byte(`{not-json`))
		default:
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte("rate limit exceeded"))
		}
	}))
	defer srv.Close()

	cRate := New(srv.URL, "")
	if _, err := cRate.Render(context.Background(), "zugferd-2.5", []byte(`{"id":"in_1"}`)); err == nil || !strings.Contains(err.Error(), "zughook api 429") {
		t.Fatalf("expected 429 error, got %v", err)
	}

	cBadJSON := New(srv.URL, "bad_json")
	if _, err := cBadJSON.Render(context.Background(), "zugferd-2.5", []byte(`{"id":"in_1"}`)); err == nil || !strings.Contains(err.Error(), "decode render response") {
		t.Fatalf("expected decode error, got %v", err)
	}

	if _, err := cBadJSON.Render(context.Background(), "zugferd-2.5", []byte(`{broken`)); err == nil {
		t.Fatalf("expected marshal error on invalid invoice json")
	}

	// Cancelled context returns promptly with context error
	ctxCancel, cancel := context.WithCancel(context.Background())
	cancel()
	cOK := New(srv.URL, "ok")
	if _, err := cOK.Render(ctxCancel, "zugferd-2.5", []byte(`{"id":"in_1"}`)); err == nil {
		t.Fatalf("expected error on cancelled context")
	}

	// Concurrent renders under -race
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := cOK.Render(context.Background(), "zugferd-2.5", []byte(`{"id":"in_conc"}`))
			if err != nil || !res.KoSITAcceptable {
				t.Errorf("concurrent Render failed: %+v err=%v", res, err)
			}
		}()
	}
	wg.Wait()
}

func TestRenderValidationErrorAndBoundedRead(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("Authorization") {
		case "Bearer json422":
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(`{"error":"missing required EN 16931 fields","issues":[{"rule_id":"BR-DE-15","term":"BT-10","field":"metadata.zh_buyer_ref","message":"missing Leitweg-ID","fix_command":"stripe customers update cus_1 -d metadata[zh_buyer_ref]=PO-1"}]}`))
		case "Bearer raw422":
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(`plain text 422`))
		}
	}))
	defer srv.Close()

	cJSON := New(srv.URL, "json422")
	_, err := cJSON.Render(context.Background(), "zugferd-2.5", []byte(`{"id":"in_1"}`))
	var valErr *ValidationError
	if !errors.As(err, &valErr) {
		t.Fatalf("expected *ValidationError, got %T (%v)", err, err)
	}
	if valErr.StatusCode != http.StatusUnprocessableEntity || len(valErr.Issues) != 1 || valErr.Issues[0].RuleID != "BR-DE-15" {
		t.Fatalf("unexpected ValidationError fields: %+v", valErr)
	}
	if !strings.Contains(valErr.Error(), "missing required EN 16931 fields") {
		t.Fatalf("unexpected ValidationError.Error(): %q", valErr.Error())
	}

	cRaw := New(srv.URL, "raw422")
	_, err = cRaw.Render(context.Background(), "zugferd-2.5", []byte(`{"id":"in_1"}`))
	var rawValErr *ValidationError
	if !errors.As(err, &rawValErr) || rawValErr.Message != "plain text 422" {
		t.Fatalf("expected fallback ValidationError, got %T (%v)", err, err)
	}
	if !strings.Contains((&ValidationError{StatusCode: 422, Issues: []ValidationIssue{{RuleID: "BR-DE-1"}}}).Error(), "1 issue") {
		t.Fatalf("unexpected fallback Error() formatting")
	}

	if b, err := readBounded(strings.NewReader("abc"), 3); err != nil || string(b) != "abc" {
		t.Fatalf("expected exact-limit readBounded to succeed, got %q err=%v", b, err)
	}
	if _, err := readBounded(strings.NewReader("abcd"), 3); err == nil || !strings.Contains(err.Error(), "exceeds 3 byte limit") {
		t.Fatalf("expected bounded limit error, got %v", err)
	}
}
