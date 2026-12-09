package main

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLICheckScrubPreview(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := run([]string{"check", "../../testdata/stripe_proration_broken.json"}, strings.NewReader(""), &out, &errBuf)
	if code != 2 {
		t.Fatalf("expected exit 2 on broken fixture, got %d (out=%s err=%s)", code, out.String(), errBuf.String())
	}
	if !strings.Contains(out.String(), "BG-26") || !strings.Contains(out.String(), "BR-DE-15") {
		t.Fatalf("expected BG-26 and BR-DE-15 diagnostics, got:\n%s", out.String())
	}

	out.Reset()
	errBuf.Reset()
	tmpDir := t.TempDir()
	scrubPath := filepath.Join(tmpDir, "scrubbed.json")
	code = run([]string{"scrub", "../../testdata/stripe_proration_broken.json", "-o", scrubPath}, strings.NewReader(""), &out, &errBuf)
	if code != 0 {
		t.Fatalf("scrub failed (%d): %s", code, errBuf.String())
	}
	rawScrubbed, err := os.ReadFile(scrubPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawScrubbed), "Nordwerk Logistics AG") {
		t.Fatalf("PII leaked in scrubbed file")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b64 := base64.StdEncoding.EncodeToString([]byte("%PDF-1.7 SANDBOX"))
		_, _ = w.Write([]byte(`{"profile":"zugferd-2.5","filename":"out.pdf","content_type":"application/pdf","document_b64":"` + b64 + `","watermarked":true,"kosit_status":"ACCEPT","kosit_acceptable":true,"kosit_report_html":"<html>ACCEPT</html>","duration_ms":38}`))
	}))
	defer srv.Close()

	out.Reset()
	errBuf.Reset()
	code = run([]string{"preview", "../../testdata/stripe_br_co_15_drift.json", "--scrub", "--api-url", srv.URL, "-o", tmpDir}, strings.NewReader(""), &out, &errBuf)
	if code != 0 {
		t.Fatalf("preview failed (%d): out=%s err=%s", code, out.String(), errBuf.String())
	}
	if !strings.Contains(out.String(), "https://zughook.dev/start") {
		t.Fatalf("expected upsell hook in stdout, got: %s", out.String())
	}
	if _, err := os.Stat(filepath.Join(tmpDir, "out.pdf")); err != nil {
		t.Fatalf("expected out.pdf: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tmpDir, "kosit-report.html")); err != nil {
		t.Fatalf("expected kosit-report.html: %v", err)
	}
}
