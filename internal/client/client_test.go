package client

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRenderSandboxAndLivePaths(t *testing.T) {
	var seenPath, seenAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPath = r.URL.Path
		seenAuth = r.Header.Get("Authorization")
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
	if !res.KoSITAcceptable || res.KoSITStatus != "ACCEPT" {
		t.Fatalf("unexpected response: %+v", res)
	}

	cLive := New(srv.URL, " zh_live_secret ")
	cLive.HTTPClient = nil // exercise nil HTTPClient fallback
	if _, err := cLive.Render(context.Background(), "xrechnung-3.0", []byte(`{"id":"in_1"}`)); err != nil {
		t.Fatal(err)
	}
	if seenPath != "/v1/render" || seenAuth != "Bearer zh_live_secret" {
		t.Fatalf("expected live path with bearer auth, got path=%q auth=%q", seenPath, seenAuth)
	}
}

func TestClientDefaultsAndErrors(t *testing.T) {
	def := New("", "")
	if def.BaseURL != DefaultAPIURL {
		t.Fatalf("expected DefaultAPIURL %q, got %q", DefaultAPIURL, def.BaseURL)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("Authorization") {
		case "Bearer bad_json":
			_, _ = w.Write([]byte(`{not-json`))
		default:
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte("rate limit exceeded"))
		}
	}))

	cRate := New(srv.URL, "")
	if _, err := cRate.Render(context.Background(), "zugferd-2.5", []byte(`{"id":"in_1"}`)); err == nil || !strings.Contains(err.Error(), "zughook api 429") {
		t.Fatalf("expected 429 error, got %v", err)
	}

	cBadJSON := New(srv.URL, "bad_json")
	if _, err := cBadJSON.Render(context.Background(), "zugferd-2.5", []byte(`{"id":"in_1"}`)); err == nil || !strings.Contains(err.Error(), "decode render response") {
		t.Fatalf("expected decode error, got %v", err)
	}

	// Invalid raw invoice JSON fails json.Marshal
	if _, err := cBadJSON.Render(context.Background(), "zugferd-2.5", []byte(`{broken`)); err == nil {
		t.Fatalf("expected marshal error on invalid invoice json")
	}

	srv.Close()
	if _, err := cRate.Render(context.Background(), "zugferd-2.5", []byte(`{"id":"in_1"}`)); err == nil {
		t.Fatalf("expected connection error on closed server")
	}
}
