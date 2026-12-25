package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const validInvoiceJSON = `{
	"id": "in_valid_cli",
	"number": "INV-CLI-1",
	"currency": "eur",
	"created": 1775001600,
	"period_end": 1777593600,
	"paid": true,
	"subtotal": 10000,
	"tax": 1900,
	"total": 11900,
	"total_tax_amounts": [{"amount": 1900, "inclusive": false, "taxable_amount": 10000, "tax_rate": {"id": "txr_19", "percentage": 19.0}}],
	"customer": "cus_valid_cli",
	"customer_name": "Kunde GmbH",
	"customer_email": "ap@kunde.de",
	"customer_address": {"line1": "Main 1", "city": "Berlin", "postal_code": "10115", "country": "DE"},
	"metadata": {"zh_buyer_ref": "04011000-1234512345-06"},
	"lines": {"data": [{"id": "il_1", "amount": 10000, "quantity": 1}]},
	"seller_profile": {
		"legal_name": "Seller GmbH",
		"seller_contact_name": "Max",
		"seller_phone": "+49 30 12345",
		"seller_email": "billing@seller.de"
	}
}`

func TestRunDispatchAndUsage(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := run(nil, strings.NewReader(""), &out, &errBuf); code != 1 || !strings.Contains(errBuf.String(), "Usage:") {
		t.Fatalf("expected exit 1 with usage on empty args, got %d (%s)", code, errBuf.String())
	}

	for _, arg := range []string{"version", "--version", "-v"} {
		out.Reset()
		errBuf.Reset()
		if code := run([]string{arg}, strings.NewReader(""), &out, &errBuf); code != 0 || !strings.Contains(out.String(), "zughook-link") {
			t.Fatalf("version flag %q failed: code=%d out=%s", arg, code, out.String())
		}
	}

	for _, arg := range []string{"help", "-h", "--help"} {
		out.Reset()
		errBuf.Reset()
		if code := run([]string{arg}, strings.NewReader(""), &out, &errBuf); code != 0 || !strings.Contains(out.String(), "Usage:") {
			t.Fatalf("help flag %q failed: code=%d out=%s", arg, code, out.String())
		}
	}

	out.Reset()
	errBuf.Reset()
	if code := run([]string{"nope"}, strings.NewReader(""), &out, &errBuf); code != 1 || !strings.Contains(errBuf.String(), "unknown subcommand") {
		t.Fatalf("expected unknown subcommand error, got %d (%s)", code, errBuf.String())
	}
}

func TestCmdCheckVariants(t *testing.T) {
	var out, errBuf bytes.Buffer

	// Bad flag & missing positional arg.
	if code := run([]string{"check", "--bad-flag"}, strings.NewReader(""), &out, &errBuf); code != 1 {
		t.Fatalf("expected exit 1 on bad flag, got %d", code)
	}
	if code := run([]string{"check"}, strings.NewReader(""), &out, &errBuf); code != 1 {
		t.Fatalf("expected exit 1 on missing arg, got %d", code)
	}
	if code := run([]string{"check", "/nonexistent/invoice.json"}, strings.NewReader(""), &out, &errBuf); code != 1 {
		t.Fatalf("expected exit 1 on missing file, got %d", code)
	}
	if code := run([]string{"check", "-"}, strings.NewReader("{bad"), &out, &errBuf); code != 1 {
		t.Fatalf("expected exit 1 on invalid stdin JSON, got %d", code)
	}

	// Ready invoice via stdin.
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"check", "-"}, strings.NewReader(validInvoiceJSON), &out, &errBuf); code != 0 {
		t.Fatalf("expected exit 0 on ready invoice, got %d (%s)", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "READY") || !strings.Contains(out.String(), "BT-10 BuyerRef") {
		t.Fatalf("unexpected stdout: %s", out.String())
	}

	// Broken fixture with --json flag after file path.
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"check", "../../testdata/stripe_proration_broken.json", "--json"}, strings.NewReader(""), &out, &errBuf); code != 2 {
		t.Fatalf("expected exit 2 on broken fixture, got %d", code)
	}
	var parsed map[string]any
	if err := json.Unmarshal(out.Bytes(), &parsed); err != nil {
		t.Fatalf("expected valid JSON report, got %v (%s)", err, out.String())
	}

	// Live in_... without STRIPE_API_KEY.
	t.Setenv("STRIPE_API_KEY", "")
	if code := run([]string{"check", "in_missing_key"}, strings.NewReader(""), &out, &errBuf); code != 1 {
		t.Fatalf("expected exit 1 when STRIPE_API_KEY is unset, got %d", code)
	}

	// Live in_... with STRIPE_API_KEY and mock Stripe server.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "in_err") {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("not found"))
			return
		}
		_, _ = w.Write([]byte(validInvoiceJSON))
	}))
	defer srv.Close()

	t.Setenv("STRIPE_API_KEY", "sk_test_cli")
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"check", "in_valid_cli", "--stripe-api-url", srv.URL}, strings.NewReader(""), &out, &errBuf); code != 0 {
		t.Fatalf("expected exit 0 fetching live invoice, got %d (%s)", code, errBuf.String())
	}
	if code := run([]string{"check", "in_err", "--stripe-api-url", srv.URL}, strings.NewReader(""), &out, &errBuf); code != 1 {
		t.Fatalf("expected exit 1 on Stripe fetch error, got %d", code)
	}
}

func TestCmdScrubVariants(t *testing.T) {
	var out, errBuf bytes.Buffer

	if code := run([]string{"scrub", "--bad-flag"}, strings.NewReader(""), &out, &errBuf); code != 1 {
		t.Fatalf("expected exit 1 on bad flag, got %d", code)
	}
	if code := run([]string{"scrub"}, strings.NewReader(""), &out, &errBuf); code != 1 {
		t.Fatalf("expected exit 1 on missing arg, got %d", code)
	}
	if code := run([]string{"scrub", "/nonexistent/inv.json"}, strings.NewReader(""), &out, &errBuf); code != 1 {
		t.Fatalf("expected exit 1 on missing file, got %d", code)
	}
	if code := run([]string{"scrub", "-"}, strings.NewReader("{bad"), &out, &errBuf); code != 1 {
		t.Fatalf("expected exit 1 on invalid json, got %d", code)
	}

	// Stdout via stdin.
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"scrub", "-"}, strings.NewReader(validInvoiceJSON), &out, &errBuf); code != 0 {
		t.Fatalf("scrub stdin failed: %d (%s)", code, errBuf.String())
	}
	if strings.Contains(out.String(), "Kunde GmbH") {
		t.Fatalf("expected PII redacted on stdout")
	}

	// File output via -o and unwritable directory failure.
	tmpDir := t.TempDir()
	scrubPath := filepath.Join(tmpDir, "scrubbed.json")
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"scrub", "../../testdata/stripe_proration_broken.json", "-o", scrubPath}, strings.NewReader(""), &out, &errBuf); code != 0 {
		t.Fatalf("scrub -o failed (%d): %s", code, errBuf.String())
	}
	rawScrubbed, err := os.ReadFile(scrubPath)
	if err != nil || strings.Contains(string(rawScrubbed), "Nordwerk Logistics AG") {
		t.Fatalf("scrubbed file invalid: err=%v", err)
	}
	if code := run([]string{"scrub", "-", "-o", filepath.Join(tmpDir, "missing_dir", "out.json")}, strings.NewReader(validInvoiceJSON), &out, &errBuf); code != 1 {
		t.Fatalf("expected exit 1 writing into nonexistent directory, got %d", code)
	}
}

func TestCmdTagVariants(t *testing.T) {
	var out, errBuf bytes.Buffer

	if code := run([]string{"tag", "--bad"}, strings.NewReader(""), &out, &errBuf); code != 1 {
		t.Fatalf("expected exit 1 on bad flag, got %d", code)
	}
	if code := run([]string{"tag", "--customer", "cus_1"}, strings.NewReader(""), &out, &errBuf); code != 1 {
		t.Fatalf("expected exit 1 on missing buyer-ref/vat-id, got %d", code)
	}
	if code := run([]string{"tag", "--customer", "cus_1", "--buyer-ref", "04011000-1234512345-99"}, strings.NewReader(""), &out, &errBuf); code != 2 {
		t.Fatalf("expected exit 2 on invalid Leitweg-ID checksum, got %d", code)
	}

	var gotVer string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotVer = r.Header.Get("Stripe-Version")
		if strings.Contains(r.URL.Path, "cus_fail") {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"invalid customer"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"cus_123"}`))
	}))
	defer srv.Close()

	t.Setenv("STRIPE_API_KEY", "sk_test_tag")
	out.Reset()
	errBuf.Reset()
	code := run([]string{
		"tag",
		"--customer", "cus_123",
		"--buyer-ref", "04011000-1234512345-06",
		"--vat-id", "DE123456789",
		"--stripe-api-url", srv.URL,
		"--stripe-version", "2025-03-31.basil",
	}, strings.NewReader(""), &out, &errBuf)
	if code != 0 || !strings.Contains(out.String(), "Tagged Stripe customer cus_123") || gotVer != "2025-03-31.basil" {
		t.Fatalf("expected exit 0 on valid tag, got %d ver=%q (out=%s err=%s)", code, gotVer, out.String(), errBuf.String())
	}

	if code := run([]string{
		"tag",
		"--customer", "cus_fail",
		"--buyer-ref", "PO-100",
		"--stripe-api-url", srv.URL,
	}, strings.NewReader(""), &out, &errBuf); code != 1 {
		t.Fatalf("expected exit 1 on Stripe API error, got %d", code)
	}
}

func TestCmdPreviewVariants(t *testing.T) {
	var out, errBuf bytes.Buffer

	if code := run([]string{"preview", "--bad"}, strings.NewReader(""), &out, &errBuf); code != 1 {
		t.Fatalf("expected exit 1 on bad flag, got %d", code)
	}
	if code := run([]string{"preview"}, strings.NewReader(""), &out, &errBuf); code != 1 {
		t.Fatalf("expected exit 1 on missing arg, got %d", code)
	}
	if code := run([]string{"preview", "/nonexistent.json"}, strings.NewReader(""), &out, &errBuf); code != 1 {
		t.Fatalf("expected exit 1 on missing file, got %d", code)
	}
	if code := run([]string{"preview", "-", "--scrub"}, strings.NewReader("{bad"), &out, &errBuf); code != 1 {
		t.Fatalf("expected exit 1 on bad json with --scrub, got %d", code)
	}

	mode := "pdf"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "err":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("boom"))
		case "preflight422":
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(`{"error":"preflight failed","issues":[{"rule_id":"BR-DE-15","term":"BT-10","field":"metadata.zh_buyer_ref","message":"missing Leitweg-ID","fix_command":"stripe customers update cus_1 -d metadata[zh_buyer_ref]=PO-1"},{"rule_id":"BR-DE-2","message":"missing seller email"}]}`))
		case "badb64":
			_, _ = w.Write([]byte(`{"profile":"zugferd-2.5","filename":"out.pdf","content_type":"application/pdf","document_b64":"!!!","kosit_status":"ACCEPT","kosit_acceptable":true}`))
		case "xml":
			b64 := base64.StdEncoding.EncodeToString([]byte("<Invoice/>"))
			_, _ = w.Write([]byte(`{"profile":"xrechnung-3.0","filename":"xrechnung.xml","content_type":"application/xml","document_b64":"` + b64 + `","kosit_status":"ACCEPT","kosit_acceptable":true,"kosit_report_html":"<html>ok</html>","duration_ms":21}`))
		case "reject":
			b64 := base64.StdEncoding.EncodeToString([]byte("<Invoice/>"))
			_, _ = w.Write([]byte(`{"profile":"xrechnung-3.0","filename":"xrechnung.xml","content_type":"application/xml","document_b64":"` + b64 + `","kosit_status":"REJECT","kosit_acceptable":false,"kosit_report_html":"<html>fail</html>","duration_ms":19}`))
		case "traversal":
			b64 := base64.StdEncoding.EncodeToString([]byte("%PDF-1.7 SAFE"))
			_, _ = w.Write([]byte(`{"profile":"zugferd-2.5","filename":"../../etc/passwd.pdf","content_type":"application/pdf","document_b64":"` + b64 + `","kosit_status":"ACCEPT","kosit_acceptable":true,"kosit_report_html":"<html>ok</html>","duration_ms":10}`))
		default:
			b64 := base64.StdEncoding.EncodeToString([]byte("%PDF-1.7 SANDBOX"))
			_, _ = w.Write([]byte(`{"profile":"zugferd-2.5","filename":"out.pdf","content_type":"application/pdf","document_b64":"` + b64 + `","watermarked":true,"kosit_status":"ACCEPT","kosit_acceptable":true,"kosit_report_html":"<html>ACCEPT</html>","duration_ms":38}`))
		}
	}))
	defer srv.Close()

	// Sandbox PDF mode with upsell line (and verify 0700/0600 permissions).
	tmpDir := filepath.Join(t.TempDir(), "nested-out")
	out.Reset()
	errBuf.Reset()
	code := run([]string{"preview", "../../testdata/stripe_br_co_15_drift.json", "--scrub", "--api-url", srv.URL, "-o", tmpDir}, strings.NewReader(""), &out, &errBuf)
	if code != 0 || !strings.Contains(out.String(), "https://zughook.dev/start") {
		t.Fatalf("preview PDF failed (%d): out=%s err=%s", code, out.String(), errBuf.String())
	}
	if info, err := os.Stat(tmpDir); err != nil {
		t.Fatalf("expected outDir: %v", err)
	} else if info.Mode().Perm()&0077 != 0 {
		t.Fatalf("expected 0700 permissions on preview dir, got %o", info.Mode().Perm())
	}
	if info, err := os.Stat(filepath.Join(tmpDir, "out.pdf")); err != nil {
		t.Fatalf("expected out.pdf: %v", err)
	} else if info.Mode().Perm()&0077 != 0 {
		t.Fatalf("expected 0600 permissions on out.pdf, got %o", info.Mode().Perm())
	}
	if info, err := os.Stat(filepath.Join(tmpDir, "kosit-report.html")); err != nil {
		t.Fatalf("expected kosit-report.html: %v", err)
	} else if info.Mode().Perm()&0077 != 0 {
		t.Fatalf("expected 0600 permissions on kosit-report.html, got %o", info.Mode().Perm())
	}

	// Authenticated XML mode (no upsell line) via stdin + --api-key.
	mode = "xml"
	xmlDir := t.TempDir()
	out.Reset()
	errBuf.Reset()
	code = run([]string{"preview", "-", "--profile=xrechnung-3.0", "--api-key", "zh_live_abc", "--api-url", srv.URL, "-o", xmlDir}, strings.NewReader(validInvoiceJSON), &out, &errBuf)
	if code != 0 {
		t.Fatalf("preview XML failed (%d): %s", code, errBuf.String())
	}
	if strings.Contains(out.String(), "https://zughook.dev/start") {
		t.Fatalf("did not expect upsell hook when --api-key is set")
	}
	if _, err := os.Stat(filepath.Join(xmlDir, "xrechnung.xml")); err != nil {
		t.Fatalf("expected xrechnung.xml: %v", err)
	}

	// Server filename traversal must be neutralized via filepath.Base.
	mode = "traversal"
	travDir := t.TempDir()
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"preview", "-", "--api-url", srv.URL, "-o", travDir}, strings.NewReader(validInvoiceJSON), &out, &errBuf); code != 0 {
		t.Fatalf("preview traversal test failed (%d): %s", code, errBuf.String())
	}
	if _, err := os.Stat(filepath.Join(travDir, "passwd.pdf")); err != nil {
		t.Fatalf("expected sanitized basename passwd.pdf inside travDir: %v", err)
	}

	// KoSIT REJECT exits 2.
	mode = "reject"
	if code := run([]string{"preview", "-", "--api-key", "zh_live_abc", "--api-url", srv.URL, "-o", t.TempDir()}, strings.NewReader(validInvoiceJSON), &out, &errBuf); code != 2 {
		t.Fatalf("expected exit 2 on KoSIT REJECT, got %d", code)
	}

	// 422 preflight rejection formats issues to stderr and exits 2.
	mode = "preflight422"
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"preview", "-", "--api-url", srv.URL}, strings.NewReader(validInvoiceJSON), &out, &errBuf); code != 2 {
		t.Fatalf("expected exit 2 on 422 preflight rejection, got %d (err=%s)", code, errBuf.String())
	}
	if !strings.Contains(errBuf.String(), "[BR-DE-15]") || !strings.Contains(errBuf.String(), "Fix: stripe customers update") || !strings.Contains(errBuf.String(), "[BR-DE-2]") {
		t.Fatalf("expected formatted preflight issues on stderr, got: %s", errBuf.String())
	}

	// API error & invalid base64.
	mode = "err"
	if code := run([]string{"preview", "-", "--api-url", srv.URL}, strings.NewReader(validInvoiceJSON), &out, &errBuf); code != 1 {
		t.Fatalf("expected exit 1 on API error, got %d", code)
	}
	mode = "badb64"
	if code := run([]string{"preview", "-", "--api-url", srv.URL}, strings.NewReader(validInvoiceJSON), &out, &errBuf); code != 1 {
		t.Fatalf("expected exit 1 on bad base64, got %d", code)
	}

	// Usage output includes xrechnung-3.0-cii and factur-x-1.09.
	out.Reset()
	errBuf.Reset()
	_ = run([]string{"help"}, strings.NewReader(""), &out, &errBuf)
	if !strings.Contains(out.String(), "xrechnung-3.0-cii") || !strings.Contains(out.String(), "factur-x-1.09") {
		t.Fatalf("expected usage to list xrechnung-3.0-cii and factur-x-1.09, got: %s", out.String())
	}
	if _, err := readBounded(strings.NewReader("abcd"), 3); err == nil || !strings.Contains(err.Error(), "exceeds 3 byte limit") {
		t.Fatalf("expected readBounded limit error, got %v", err)
	}

	// preview also supports live Stripe in_xxx lookup.
	stripeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/invoices/in_prev1" {
			_, _ = w.Write([]byte(validInvoiceJSON))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer stripeSrv.Close()
	t.Setenv("STRIPE_API_KEY", "sk_test_prev")
	mode = "default"
	liveDir := t.TempDir()
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"preview", "in_prev1", "--stripe-api-url", stripeSrv.URL, "--api-url", srv.URL, "-o", liveDir}, strings.NewReader(""), &out, &errBuf); code != 0 {
		t.Fatalf("preview in_xxx failed (%d): %s", code, errBuf.String())
	}
	if _, err := os.Stat(filepath.Join(liveDir, "out.pdf")); err != nil {
		t.Fatalf("expected out.pdf from in_xxx preview: %v", err)
	}
}

func TestReorderFlagsHandlesTerminatorAndHelp(t *testing.T) {
	got := reorderFlags([]string{"invoice.json", "-h"})
	want := []string{"-h", "invoice.json"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("help reorder mismatch: got %v want %v", got, want)
	}

	got = reorderFlags([]string{"--json", "--", "-dash-file.json", "--not-a-flag"})
	want = []string{"--json", "--", "-dash-file.json", "--not-a-flag"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("-- terminator reorder mismatch: got %v want %v", got, want)
	}
}

func TestCmdPreviewProviderAndDATEV(t *testing.T) {
	var seenPath, seenBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPath = r.URL.Path
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(r.Body)
		seenBody = buf.String()
		if r.URL.Path == "/v1/sandbox/datev" {
			_, _ = w.Write([]byte(`{"chart":"SKR04","direction":"outbound","csv_filename":"EXTF_SKR04_1.csv","csv":"\"EXTF\";700;21","document_xml":"<archive/>","ledger_xml":"<LedgerImport/>","row_count":1,"invoice_number":"INV-1","currency":"EUR","grand_total":"121.00"}`))
			return
		}
		_, _ = w.Write([]byte(`{"profile":"peppol-be","filename":"peppol-bis3-be.xml","content_type":"application/xml","document_b64":"` + base64.StdEncoding.EncodeToString([]byte("<Invoice/>")) + `","kosit_status":"ACCEPT","kosit_acceptable":true,"kosit_report_html":"<div/>"}`))
	}))
	defer srv.Close()

	// preview --provider paddle --profile peppol-be
	dir := t.TempDir()
	var out, errBuf bytes.Buffer
	if code := run([]string{"preview", "-", "--provider", "paddle", "--profile", "peppol-be", "--api-url", srv.URL, "-o", dir}, strings.NewReader(`{"event_type":"transaction.completed"}`), &out, &errBuf); code != 0 {
		t.Fatalf("preview paddle failed (%d): %s", code, errBuf.String())
	}
	if seenPath != "/v1/sandbox/render" || !strings.Contains(seenBody, `"provider":"paddle"`) {
		t.Fatalf("expected provider=paddle on /v1/sandbox/render, got path=%q body=%s", seenPath, seenBody)
	}
	if _, err := os.Stat(filepath.Join(dir, "peppol-bis3-be.xml")); err != nil {
		t.Fatalf("expected peppol-bis3-be.xml: %v", err)
	}

	// datev JSON input
	datevDir := t.TempDir()
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"datev", "-", "--provider", "paddle", "--chart", "SKR04", "--api-url", srv.URL, "-o", datevDir}, strings.NewReader(`{"event_type":"transaction.completed"}`), &out, &errBuf); code != 0 {
		t.Fatalf("datev JSON failed (%d): %s", code, errBuf.String())
	}
	if seenPath != "/v1/sandbox/datev" || !strings.Contains(seenBody, `"provider":"paddle"`) || !strings.Contains(seenBody, `"chart":"SKR04"`) {
		t.Fatalf("unexpected datev JSON request: path=%q body=%s", seenPath, seenBody)
	}
	for _, fn := range []string{"EXTF_SKR04_1.csv", "document.xml", "ledger.xml"} {
		if _, err := os.Stat(filepath.Join(datevDir, fn)); err != nil {
			t.Fatalf("expected %s: %v", fn, err)
		}
	}

	// datev XML input
	xmlDir := t.TempDir()
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"datev", "-", "--direction", "inbound", "--api-url", srv.URL, "-o", xmlDir}, strings.NewReader(`<Invoice/>`), &out, &errBuf); code != 0 {
		t.Fatalf("datev XML failed (%d): %s", code, errBuf.String())
	}
	var gotReq map[string]any
	if err := json.Unmarshal([]byte(seenBody), &gotReq); err != nil {
		t.Fatalf("invalid datev XML request JSON: %v (%s)", err, seenBody)
	}
	if gotReq["xml"] != "<Invoice/>" || gotReq["direction"] != "inbound" {
		t.Fatalf("unexpected datev XML request: %+v", gotReq)
	}
}
