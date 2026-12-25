package main

import (
	"bytes"
	"encoding/json"
	"strings"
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
