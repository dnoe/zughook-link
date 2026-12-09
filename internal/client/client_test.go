package client

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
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

	c := New(srv.URL, "")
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

	cLive := New(srv.URL, "zh_live_secret")
	if _, err := cLive.Render(context.Background(), "xrechnung-3.0", []byte(`{"id":"in_1"}`)); err != nil {
		t.Fatal(err)
	}
	if seenPath != "/v1/render" || seenAuth != "Bearer zh_live_secret" {
		t.Fatalf("expected live path with bearer auth, got path=%q auth=%q", seenPath, seenAuth)
	}
}
