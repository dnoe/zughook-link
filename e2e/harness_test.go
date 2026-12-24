package e2e

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func buildSyntheticPDFA3(t *testing.T, compressed bool, includeXMP bool, includeXML bool) []byte {
	t.Helper()
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n1 0 obj\n<< /Type /Catalog >>\nendobj\n")
	if includeXMP {
		xmp := `<?xpacket begin="" id="W5M0MpCehiHzreSzNTczkc9d"?><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:pdfaid="http://www.aiim.org/pdfa/ns/id/" pdfaid:part="3" pdfaid:conformance="B"><fx:DocumentFileName xmlns:fx="urn:factur-x:pdfa:CrossIndustryDocument:invoice:1p0#">factur-x.xml</fx:DocumentFileName><fx:ConformanceLevel xmlns:fx="urn:factur-x:pdfa:CrossIndustryDocument:invoice:1p0#">EN 16931</fx:ConformanceLevel></rdf:Description></rdf:RDF></x:xmpmeta><?xpacket end="w"?>`
		buf.WriteString("2 0 obj\n<< /Type /Metadata /Subtype /XML >>\nstream\n")
		buf.WriteString(xmp)
		buf.WriteString("\nendstream\nendobj\n")
	}
	if includeXML {
		cii := `<?xml version="1.0" encoding="UTF-8"?><rsm:CrossIndustryInvoice xmlns:rsm="urn:un:unece:uncefact:data:standard:CrossIndustryInvoice:100"><rsm:ExchangedDocument/></rsm:CrossIndustryInvoice>`
		payload := []byte(cii)
		if compressed {
			var z bytes.Buffer
			zw := zlib.NewWriter(&z)
			_, _ = zw.Write(payload)
			_ = zw.Close()
			payload = z.Bytes()
		}
		buf.WriteString("3 0 obj\n<< /Type /EmbeddedFile >>\nstream\n")
		buf.Write(payload)
		buf.WriteString("\nendstream\nendobj\n")
	}
	buf.WriteString("xref\n0 1\n0000000000 65535 f \ntrailer\n<< /Size 1 >>\nstartxref\n0\n%%EOF\n")
	return buf.Bytes()
}

func TestConfigFromEnvModes(t *testing.T) {
	t.Setenv("ZUGHOOK_E2E_URL", "")
	t.Setenv("ZUGHOOK_E2E_WEB_URL", "")
	t.Setenv("ZUGHOOK_E2E_MODE", "")
	t.Setenv("ZUGHOOK_E2E_PACE_MS", "")
	t.Setenv("ZUGHOOK_E2E_UPDATE_GOLDEN", "")
	t.Setenv("ZUGHOOK_E2E_FILTER", "")
	t.Setenv("ZUGHOOK_E2E_API_KEY", "")

	empty := ConfigFromEnv()
	if empty.BaseURL != "" || empty.Mode != "quick" {
		t.Fatalf("unexpected default config: %+v", empty)
	}

	t.Setenv("ZUGHOOK_E2E_URL", "https://api.zughook.dev/")
	prodQuick := ConfigFromEnv()
	if prodQuick.WebURL != "https://zughook.dev" || prodQuick.Mode != "quick" || prodQuick.PaceDiff != 0 {
		t.Fatalf("unexpected prod quick config: %+v", prodQuick)
	}

	t.Setenv("ZUGHOOK_E2E_MODE", "full")
	prodFull := ConfigFromEnv()
	if prodFull.Mode != "full" || prodFull.PaceDiff <= 0 || prodFull.PaceRender <= 0 {
		t.Fatalf("expected paced remote full mode: %+v", prodFull)
	}

	t.Setenv("ZUGHOOK_E2E_MODE", "")
	t.Setenv("ZUGHOOK_E2E_URL", "http://127.0.0.1:8080")
	t.Setenv("ZUGHOOK_E2E_PACE_MS", "5")
	t.Setenv("ZUGHOOK_E2E_UPDATE_GOLDEN", "1")
	t.Setenv("ZUGHOOK_E2E_FILTER", "01_")
	t.Setenv("ZUGHOOK_E2E_API_KEY", "zh_live_test")
	localCfg := ConfigFromEnv()
	if localCfg.WebURL != "http://127.0.0.1:8080" || localCfg.Mode != "full" || !localCfg.UpdateGolden || localCfg.Filter != "01_" || localCfg.APIKey != "zh_live_test" || localCfg.PaceDiff != 5*time.Millisecond {
		t.Fatalf("unexpected local config: %+v", localCfg)
	}
}

func TestInspectPDFA3Variants(t *testing.T) {
	// Valid zlib-compressed embedded XML + XMP
	compPDF := buildSyntheticPDFA3(t, true, true, true)
	rep, err := InspectPDFA3(compPDF)
	if err != nil || !rep.PDFAPart3 || rep.PDFAConformance != "B" || !rep.EmbeddedXMLValid {
		t.Fatalf("expected valid compressed PDF/A-3 report, got err=%v rep=%+v", err, rep)
	}

	// Valid uncompressed embedded XML
	rawPDF := buildSyntheticPDFA3(t, false, true, true)
	if rep2, err := InspectPDFA3(rawPDF); err != nil || !rep2.EmbeddedXMLValid {
		t.Fatalf("expected valid uncompressed PDF/A-3 report, got err=%v", err)
	}

	// Error cases
	if _, err := InspectPDFA3([]byte("NOT A PDF")); err == nil {
		t.Errorf("expected invalid header error")
	}
	if _, err := InspectPDFA3([]byte("%PDF-1.7\nno trailer")); err == nil {
		t.Errorf("expected missing %%EOF error")
	}
	if _, err := InspectPDFA3(buildSyntheticPDFA3(t, false, false, true)); err == nil {
		t.Errorf("expected missing XMP error")
	}
	if _, err := InspectPDFA3(buildSyntheticPDFA3(t, false, true, false)); err == nil {
		t.Errorf("expected missing embedded XML error")
	}
	confA := bytes.ReplaceAll(buildSyntheticPDFA3(t, false, true, true), []byte(`pdfaid:conformance="B"`), []byte(`pdfaid:conformance="A"`))
	if repA, err := InspectPDFA3(confA); err != nil || repA.PDFAConformance != "A" {
		t.Errorf("expected pdfaid:conformance=A to be valid, got err=%v rep=%+v", err, repA)
	}
	badConf := bytes.ReplaceAll(buildSyntheticPDFA3(t, false, true, true), []byte(`pdfaid:conformance="B"`), []byte(`pdfaid:conformance="X"`))
	if _, err := InspectPDFA3(badConf); err == nil {
		t.Errorf("expected invalid conformance error")
	}
	badPart := bytes.ReplaceAll(buildSyntheticPDFA3(t, false, true, true), []byte(`pdfaid:part="3"`), []byte(`pdfaid:part="2"`))
	if _, err := InspectPDFA3(badPart); err == nil {
		t.Errorf("expected non-3 pdfaid:part error")
	}
	badXML := bytes.ReplaceAll(buildSyntheticPDFA3(t, false, true, true), []byte("<rsm:ExchangedDocument/>"), []byte("<unclosed>"))
	if _, err := InspectPDFA3(badXML); err == nil {
		t.Errorf("expected malformed embedded XML error")
	}
}

func TestClientRetryErrorsAndAllMethods(t *testing.T) {
	var diffHits atomic.Int32
	pdfB64 := base64.StdEncoding.EncodeToString(buildSyntheticPDFA3(t, true, true, true))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/healthz":
			_, _ = w.Write([]byte(`{"ok":true,"kosit_ok":true,"kosit_bundle":"2026-08-31"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/profiles":
			_, _ = w.Write([]byte(`{"profiles":[{"id":"xr302","syntax":"ubl"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/statusz":
			w.WriteHeader(http.StatusForbidden)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/sandbox/diff":
			if diffHits.Add(1) == 1 {
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			_, _ = w.Write([]byte(`{"profile":"xr302","kosit_status":"ACCEPT","kosit_acceptable":true,"xml":"<Invoice/>","errors":[],"warnings":[]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/sandbox/render":
			_, _ = w.Write([]byte(fmt.Sprintf(`{"profile":"zf252","document_b64":%q,"xml":"<CII/>","watermarked":true,"pdf_valid":true,"kosit_status":"ACCEPT","kosit_acceptable":true}`, pdfB64)))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/render":
			if r.Header.Get("Authorization") != "Bearer zh_live_ok" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"profile":"xr302","document_b64":"PEludm9pY2UvPg==","kosit_status":"ACCEPT","kosit_acceptable":true}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/verify":
			_, _ = w.Write([]byte(`{"acceptable":true,"recommendation":"ACCEPT","errors":[],"warnings":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cfg := Config{
		BaseURL:    srv.URL,
		WebURL:     srv.URL,
		APIKey:     "zh_live_ok",
		RetryDelay: 5 * time.Millisecond,
	}
	c := NewClient(cfg)
	ctx := context.Background()

	if hz, code, err := c.Healthz(ctx); err != nil || code != 200 || !hz.OK {
		t.Fatalf("Healthz failed: code=%d err=%v", code, err)
	}
	if profs, code, err := c.Profiles(ctx); err != nil || code != 200 || len(profs) != 1 {
		t.Fatalf("Profiles failed: code=%d err=%v", code, err)
	}
	if code, err := c.CheckStatus(ctx, http.MethodGet, "/statusz"); err != nil || code != http.StatusForbidden {
		t.Fatalf("CheckStatus failed: code=%d err=%v", code, err)
	}
	diffStart := time.Now()
	if diff, err := c.SandboxDiff(ctx, "xrechnung-3.0", []byte(`{"id":"in_1"}`)); err != nil || !diff.KoSITAcceptable || diffHits.Load() != 2 {
		t.Fatalf("SandboxDiff with 429 retry failed: err=%v hits=%d", err, diffHits.Load())
	}
	if elapsed := time.Since(diffStart); elapsed < 900*time.Millisecond {
		t.Fatalf("expected Retry-After: 1 to be honored as floor (not clamped down to 5ms), waited %v", elapsed)
	}
	if rnd, err := c.SandboxRender(ctx, "zugferd-2.5", []byte(`{"id":"in_1"}`)); err != nil || !rnd.Watermarked {
		t.Fatalf("SandboxRender failed: err=%v", err)
	}
	if live, err := c.LiveRender(ctx, "xrechnung-3.0", []byte(`{"id":"in_1"}`)); err != nil || !live.KoSITAcceptable {
		t.Fatalf("LiveRender failed: err=%v", err)
	}
	if ver, err := c.VerifyXML(ctx, []byte("<Invoice/>")); err != nil || !ver.Acceptable {
		t.Fatalf("VerifyXML failed: err=%v", err)
	}

	// HTTP error paths
	cBad := NewClient(Config{BaseURL: srv.URL, APIKey: "bad", RetryDelay: time.Millisecond})
	if _, err := cBad.LiveRender(ctx, "xrechnung-3.0", []byte(`{}`)); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("expected 401 LiveRender error, got %v", err)
	}
	c404 := NewClient(Config{BaseURL: srv.URL + "/missing", WebURL: srv.URL + "/missing"})
	if _, _, err := c404.Healthz(ctx); err == nil {
		t.Errorf("expected 404 Healthz error")
	}
	if _, _, err := c404.Profiles(ctx); err == nil {
		t.Errorf("expected 404 Profiles error")
	}
	if _, err := c404.SandboxDiff(ctx, "xr302", []byte(`{}`)); err == nil {
		t.Errorf("expected 404 SandboxDiff error")
	}
	if _, err := c404.SandboxRender(ctx, "zf252", []byte(`{}`)); err == nil {
		t.Errorf("expected 404 SandboxRender error")
	}
	if _, err := c404.VerifyXML(ctx, []byte("<x/>")); err == nil {
		t.Errorf("expected 404 VerifyXML error")
	}
}

func TestManifestValidationAndDiffHelpers(t *testing.T) {
	if got := CanonicalizeXML("<a>1</a>\r\n"); got != "<a>1</a>\n" {
		t.Fatalf("unexpected canonical XML: %q", got)
	}
	if CanonicalizeXML("   ") != "" {
		t.Fatalf("expected empty canonical XML")
	}
	diff := DiffLines("a\nb\nc\n", "a\nx\nc\n")
	if !strings.Contains(diff, "line 2") || !strings.Contains(diff, "- expected: b") || !strings.Contains(diff, "+ actual:   x") {
		t.Fatalf("unexpected DiffLines output: %s", diff)
	}

	tmp := t.TempDir()
	_ = os.WriteFile(filepath.Join(tmp, "bad.json"), []byte(`{"cases":[]}`), 0o644)
	if _, err := LoadManifest(filepath.Join(tmp, "bad.json")); err == nil {
		t.Errorf("expected error for empty manifest cases")
	}
	if _, err := LoadManifest(filepath.Join(tmp, "missing.json")); err == nil {
		t.Errorf("expected error for missing manifest")
	}

	tc := TestCase{PrimaryProfile: "xrechnung-3.0", Profiles: []string{"xrechnung-3.0", "zugferd-2.5"}}
	if len(tc.ProfilesForMode("quick")) != 1 || len(tc.ProfilesForMode("full")) != 2 {
		t.Fatalf("unexpected ProfilesForMode results")
	}
	tcDef := TestCase{}
	if profs := tcDef.ProfilesForMode("quick"); len(profs) != 1 || profs[0] != "xrechnung-3.0" {
		t.Fatalf("unexpected fallback profile: %v", profs)
	}

	if err := ValidateManifest(tmp, &Manifest{Cases: []TestCase{{ID: ""}}}); err == nil {
		t.Errorf("expected empty id error")
	}
	if err := ValidateManifest(tmp, &Manifest{Cases: []TestCase{{ID: "a", InputFile: "missing.json"}}}); err == nil {
		t.Errorf("expected missing input error")
	}
	_ = os.MkdirAll(filepath.Join(tmp, "inputs"), 0o755)
	_ = os.WriteFile(filepath.Join(tmp, "inputs/ok.json"), []byte(`{"id":"1"}`), 0o644)
	_ = os.WriteFile(filepath.Join(tmp, "inputs/bad.json"), []byte(`{bad`), 0o644)
	if err := ValidateManifest(tmp, &Manifest{Cases: []TestCase{{ID: "dup", InputFile: "inputs/ok.json"}, {ID: "dup", InputFile: "inputs/ok.json"}}}); err == nil {
		t.Errorf("expected duplicate id error")
	}
	if err := ValidateManifest(tmp, &Manifest{Cases: []TestCase{{ID: "badjson", InputFile: "inputs/bad.json"}}}); err == nil {
		t.Errorf("expected invalid json error")
	}
	_ = os.MkdirAll(filepath.Join(tmp, "expected"), 0o755)
	if err := ValidateManifest(tmp, &Manifest{Cases: []TestCase{{ID: "missingxml", InputFile: "inputs/ok.json", ExpectedAcceptable: true, Profiles: []string{"xrechnung-3.0"}}}}); err == nil {
		t.Errorf("expected missing golden xml error")
	}
	_ = os.WriteFile(filepath.Join(tmp, "expected/badxml.xrechnung-3.0.xml"), []byte(`<bad`), 0o644)
	if err := ValidateManifest(tmp, &Manifest{Cases: []TestCase{{ID: "badxml", InputFile: "inputs/ok.json", ExpectedAcceptable: true, Profiles: []string{"xrechnung-3.0"}}}}); err == nil {
		t.Errorf("expected invalid golden xml error")
	}
	if diffOverflow := DiffLines(strings.Repeat("a\n", 15), strings.Repeat("b\n", 15)); !strings.Contains(diffOverflow, "total differing lines") {
		t.Errorf("expected truncated diff summary, got %s", diffOverflow)
	}
}
