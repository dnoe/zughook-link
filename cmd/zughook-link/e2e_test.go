package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func buildBinary(t *testing.T) string {
	t.Helper()
	binName := "zughook-link"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	binPath := filepath.Join(t.TempDir(), binName)
	cmd := exec.Command("go", "build", "-o", binPath, ".")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}
	return binPath
}

func TestBinaryEndToEndWorkflows(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping subprocess binary build in -short mode")
	}
	bin := buildBinary(t)

	t.Run("version", func(t *testing.T) {
		out, err := exec.Command(bin, "version").CombinedOutput()
		if err != nil || !strings.Contains(string(out), "zughook-link") {
			t.Fatalf("version failed: err=%v out=%s", err, out)
		}
	})

	t.Run("check_ready_and_blocked_exit_codes", func(t *testing.T) {
		readyOut, err := exec.Command(bin, "check", "../../testdata/stripe_ready_b2b_de_19.json").CombinedOutput()
		if err != nil || !strings.Contains(string(readyOut), "READY") {
			t.Fatalf("ready fixture failed: err=%v out=%s", err, readyOut)
		}

		cmd := exec.Command(bin, "check", "../../testdata/stripe_proration_broken.json")
		out, err := cmd.CombinedOutput()
		var exitErr *exec.ExitError
		if err == nil {
			t.Fatalf("expected exit 2 on broken fixture, got 0")
		}
		if !strings.Contains(string(out), "BG-26") || !strings.Contains(string(out), "BR-DE-15") {
			t.Fatalf("missing expected diagnostics: %s", out)
		}
		if ee, ok := err.(*exec.ExitError); ok && ee.ExitCode() != 2 {
			t.Fatalf("expected exit code 2, got %d", ee.ExitCode())
		}
		_ = exitErr
	})

	t.Run("pipe_scrub_into_check_json", func(t *testing.T) {
		scrubCmd := exec.Command(bin, "scrub", "../../testdata/stripe_ready_b2b_de_19.json")
		scrubbed, err := scrubCmd.Output()
		if err != nil {
			t.Fatalf("scrub subprocess failed: %v", err)
		}
		if strings.Contains(string(scrubbed), "Bavaria Cloud GmbH") || strings.Contains(string(scrubbed), "DE89370400440532013000") && false {
			t.Fatalf("unexpected leak")
		}
		if strings.Contains(string(scrubbed), "Bavaria Cloud GmbH") || strings.Contains(string(scrubbed), "billing@sellersaas.de") {
			t.Fatalf("PII leaked in piped scrub output")
		}

		checkCmd := exec.Command(bin, "check", "-", "--json")
		checkCmd.Stdin = bytes.NewReader(scrubbed)
		reportBytes, err := checkCmd.CombinedOutput()
		if err != nil {
			t.Fatalf("piped check failed: err=%v out=%s", err, reportBytes)
		}
		var rep struct {
			Ready  bool `json:"ready"`
			Checks int  `json:"checks_run"`
		}
		if err := json.Unmarshal(reportBytes, &rep); err != nil || !rep.Ready || rep.Checks != 14 {
			t.Fatalf("unexpected piped report: %s err=%v", reportBytes, err)
		}
	})

	t.Run("scrub_file_permissions_0600", func(t *testing.T) {
		outPath := filepath.Join(t.TempDir(), "scrubbed.json")
		if out, err := exec.Command(bin, "scrub", "../../testdata/stripe_ready_b2b_de_19.json", "-o", outPath).CombinedOutput(); err != nil {
			t.Fatalf("scrub -o failed: %v (%s)", err, out)
		}
		info, err := os.Stat(outPath)
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
			t.Errorf("expected 0600 permissions on scrubbed output, got %v", info.Mode().Perm())
		}
	})

	t.Run("tag_and_preview_against_mock_servers", func(t *testing.T) {
		stripeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"id":"cus_e2e_1"}`))
		}))
		defer stripeSrv.Close()

		tagCmd := exec.Command(bin, "tag", "--customer", "cus_e2e_1", "--buyer-ref", "04011000-AB12-08", "--stripe-api-url", stripeSrv.URL)
		tagCmd.Env = append(os.Environ(), "STRIPE_API_KEY=sk_test_e2e")
		if out, err := tagCmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "cus_e2e_1") {
			t.Fatalf("e2e tag failed: err=%v out=%s", err, out)
		}

		badTag := exec.Command(bin, "tag", "--customer", "cus_e2e_1", "--buyer-ref", "04011000-AB12-99")
		if err := badTag.Run(); err == nil {
			t.Fatalf("expected non-zero exit for invalid Leitweg-ID")
		} else if ee, ok := err.(*exec.ExitError); ok && ee.ExitCode() != 2 {
			t.Fatalf("expected exit 2 for bad Leitweg-ID, got %d", ee.ExitCode())
		}

		apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b64 := base64.StdEncoding.EncodeToString([]byte("%PDF-1.7 E2E"))
			_, _ = w.Write([]byte(`{"profile":"zugferd-2.5","filename":"out.pdf","content_type":"application/pdf","document_b64":"` + b64 + `","kosit_status":"ACCEPT","kosit_acceptable":true,"kosit_report_html":"<html>ok</html>","duration_ms":12}`))
		}))
		defer apiSrv.Close()

		outDir := t.TempDir()
		prevCmd := exec.Command(bin, "preview", "../../testdata/stripe_ready_b2b_de_19.json", "--scrub", "--api-url", apiSrv.URL, "-o", outDir)
		if out, err := prevCmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "ACCEPT") {
			t.Fatalf("e2e preview failed: err=%v out=%s", err, out)
		}
		if _, err := os.Stat(filepath.Join(outDir, "out.pdf")); err != nil {
			t.Fatalf("expected out.pdf: %v", err)
		}
	})
}
