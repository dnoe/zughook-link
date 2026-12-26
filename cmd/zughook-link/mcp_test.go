package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

func TestCLI_MCP(t *testing.T) {
	reqs := []map[string]any{
		{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{}},
		{"jsonrpc": "2.0", "method": "notifications/initialized"},
		{"jsonrpc": "2.0", "id": 2, "method": "ping"},
		{"jsonrpc": "2.0", "id": 3, "method": "tools/list"},
		{"jsonrpc": "2.0", "id": 4, "method": "tools/call", "params": map[string]any{
			"name":      "zughook_check",
			"arguments": map[string]any{"invoice_json": validInvoiceJSON},
		}},
		{"jsonrpc": "2.0", "id": 5, "method": "tools/call", "params": map[string]any{
			"name":      "zughook_scrub",
			"arguments": map[string]any{"invoice_json": validInvoiceJSON},
		}},
		{"jsonrpc": "2.0", "id": 6, "method": "tools/call", "params": map[string]any{
			"name":      "zughook_unknown",
			"arguments": map[string]any{},
		}},
	}
	var inBuf bytes.Buffer
	for _, r := range reqs {
		b, _ := json.Marshal(r)
		inBuf.Write(b)
		inBuf.WriteByte('\n')
	}

	var out, errBuf bytes.Buffer
	if rc := run([]string{"mcp"}, &inBuf, &out, &errBuf); rc != 0 {
		t.Fatalf("mcp exit=%d stderr=%s", rc, errBuf.String())
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 6 {
		t.Fatalf("expected 6 responses (notification ignored), got %d:\n%s", len(lines), out.String())
	}
	if !strings.Contains(lines[0], `"name":"zughook-link"`) {
		t.Fatalf("unexpected initialize result: %s", lines[0])
	}
	if !strings.Contains(lines[2], "zughook_check") || !strings.Contains(lines[2], "zughook_scrub") || !strings.Contains(lines[2], "zughook_datev") {
		t.Fatalf("tools/list missing expected tools: %s", lines[2])
	}
	if !strings.Contains(lines[3], `"isError":false`) {
		t.Fatalf("zughook_check failed: %s", lines[3])
	}
	if !strings.Contains(lines[4], `"isError":false`) || strings.Contains(lines[4], "ap@kunde.de") {
		t.Fatalf("zughook_scrub failed or leaked email: %s", lines[4])
	}
	if !strings.Contains(lines[5], `"isError":true`) {
		t.Fatalf("expected unknown tool error, got: %s", lines[5])
	}
}

func TestCLI_MCP_DATEVOfflineNoCWDWritesAndRemoteScrubGuard(t *testing.T) {
	// Run inside an empty temp CWD to guarantee zero files are created or modified.
	origDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	tmpCWD := t.TempDir()
	if err := os.Chdir(tmpCWD); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origDir) })

	// Point ZUGHOOK_API_URL at a local trap server that fails the test if default offline mode makes any HTTP request.
	var unexpectedHits atomic.Int64
	trapSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		unexpectedHits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer trapSrv.Close()
	t.Setenv("ZUGHOOK_API_URL", trapSrv.URL)

	// 1. Default MCP zughook_datev MUST run 100% offline in-memory with zero CWD writes and zero HTTP calls.
	reqOffline, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      10,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "zughook_datev",
			"arguments": map[string]any{
				"invoice_json": validInvoiceJSON,
				"chart":        "SKR04",
			},
		},
	})
	var out, errBuf bytes.Buffer
	if rc := run([]string{"mcp"}, bytes.NewReader(append(reqOffline, '\n')), &out, &errBuf); rc != 0 {
		t.Fatalf("mcp exit=%d stderr=%s", rc, errBuf.String())
	}
	if unexpectedHits.Load() != 0 {
		t.Fatalf("default MCP zughook_datev unexpectedly contacted remote API (%d hits)", unexpectedHits.Load())
	}
	var rpcResp struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &rpcResp); err != nil {
		t.Fatalf("unmarshal mcp response: %v (raw=%s)", err, out.String())
	}
	if rpcResp.Result.IsError || len(rpcResp.Result.Content) != 1 {
		t.Fatalf("unexpected offline datev result: %+v", rpcResp)
	}
	txt := rpcResp.Result.Content[0].Text
	if !strings.Contains(txt, `"mode":"offline"`) || !strings.Contains(txt, "EXTF") || !strings.Contains(txt, "LedgerImport") || !strings.Contains(txt, "document_xml") {
		t.Fatalf("expected in-memory EXTF CSV + XML payload, got: %s", txt)
	}

	// Verify ZERO files created in CWD.
	entries, err := os.ReadDir(tmpCWD)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("MCP zughook_datev created files in CWD: %v", entries)
	}

	// 2. Remote opt-in with scrub=false and no api_key MUST be refused (no unscrubbed PII egress).
	resRefused := handleMCPDATEV(validInvoiceJSON, "SKR03", "outbound", "", "", "", true, boolPtr(false), "", trapSrv.URL)
	if isErr, _ := resRefused["isError"].(bool); !isErr {
		t.Fatalf("expected error refusing unscrubbed remote upload without api_key, got %+v", resRefused)
	}
	if unexpectedHits.Load() != 0 {
		t.Fatalf("refused remote call still hit server")
	}

	// 3. Remote opt-in without api_key scrubs PII automatically before transmission and writes zero files to CWD.
	var receivedBody string
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		receivedBody = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"chart":"SKR03","direction":"outbound","csv_filename":"EXTF_test.csv","csv":"\"EXTF\";700","document_xml":"<archive/>","ledger_xml":"<LedgerImport/>","row_count":1,"invoice_number":"INV-1","currency":"EUR","grand_total":"119.00"}`))
	}))
	defer okSrv.Close()

	resRemote := handleMCPDATEV(validInvoiceJSON, "SKR03", "outbound", "", "", "", true, nil, "", okSrv.URL)
	if isErr, _ := resRemote["isError"].(bool); isErr {
		t.Fatalf("expected scrubbed remote datev to succeed, got %+v", resRemote)
	}
	if strings.Contains(receivedBody, "ap@kunde.de") {
		t.Fatalf("remote datev leaked unscrubbed PII email over the wire: %s", receivedBody)
	}
	entries2, _ := os.ReadDir(tmpCWD)
	if len(entries2) != 0 {
		t.Fatalf("remote MCP zughook_datev wrote files to CWD: %v", entries2)
	}

	// 4. CLI datev --scrub --json also writes zero files to CWD and scrubs PII.
	var cliOut, cliErr bytes.Buffer
	rc := cmdDATEV([]string{"-", "--scrub", "--json", "--api-url", okSrv.URL}, strings.NewReader(validInvoiceJSON), &cliOut, &cliErr)
	if rc != 0 || !strings.Contains(cliOut.String(), "EXTF_test.csv") {
		t.Fatalf("cmdDATEV --scrub --json failed: rc=%d out=%s err=%s", rc, cliOut.String(), cliErr.String())
	}
	entries3, _ := os.ReadDir(tmpCWD)
	if len(entries3) != 0 {
		t.Fatalf("cmdDATEV --json wrote files to CWD: %v", entries3)
	}
}

func boolPtr(b bool) *bool { return &b }
