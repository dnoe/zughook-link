package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"time"

	"github.com/dnoe/zughook-link/internal/client"
	"github.com/dnoe/zughook-link/internal/datev"
	"github.com/dnoe/zughook-link/internal/scrub"
)

const maxMCPLineBytes = 8 * 1024 * 1024

type mcpReq struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

func readMCPLine(br *bufio.Reader, maxLen int) ([]byte, bool, error) {
	var buf bytes.Buffer
	tooLong := false
	for {
		chunk, err := br.ReadSlice('\n')
		if !tooLong {
			if buf.Len()+len(chunk) > maxLen {
				tooLong = true
				buf.Reset()
			} else {
				buf.Write(chunk)
			}
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		return buf.Bytes(), tooLong, err
	}
}

func mcpToolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "zughook_check",
			"description": "Validate Stripe invoice JSON readiness for EN 16931 / XRechnung 3.0.2 / ZUGFeRD 2.5.2 offline.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"invoice_json"},
				"properties": map[string]any{
					"invoice_json": map[string]any{"type": "string", "description": "Raw Stripe invoice JSON."},
				},
			},
		},
		{
			"name":        "zughook_scrub",
			"description": "Scrub customer/seller PII from a Stripe invoice JSON payload offline before testing.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"invoice_json"},
				"properties": map[string]any{
					"invoice_json": map[string]any{"type": "string", "description": "Raw Stripe invoice JSON."},
				},
			},
		},
		{
			"name":        "zughook_datev",
			"description": "Generate DATEV EXTF v700 CSV and XML-Schnittstelle online v6.0 (document.xml + ledger.xml) locally offline in-memory with zero filesystem writes and zero network egress by default. Pass remote=true (with optional api_key; PII is scrubbed by default when api_key is omitted) to call the hosted Zughook API in-memory.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"invoice_json"},
				"properties": map[string]any{
					"invoice_json":   map[string]any{"type": "string", "description": "Raw Stripe invoice JSON."},
					"chart":          map[string]any{"type": "string", "enum": []string{"SKR03", "SKR04"}},
					"direction":      map[string]any{"type": "string", "enum": []string{"outbound", "inbound"}},
					"consultant_no":  map[string]any{"type": "string", "description": "DATEV Beraternummer (digits, default 10001)."},
					"client_no":      map[string]any{"type": "string", "description": "DATEV Mandantennummer (digits, default 20001)."},
					"debtor_account": map[string]any{"type": "string", "description": "DATEV counter account (digits)."},
					"remote":         map[string]any{"type": "boolean", "description": "Opt in to remote hosted API conversion instead of local offline export (default false)."},
					"scrub":          map[string]any{"type": "boolean", "description": "Scrub PII before remote upload (default true when api_key is not provided)."},
					"api_key":        map[string]any{"type": "string", "description": "Optional live Zughook API key when remote=true."},
					"api_url":        map[string]any{"type": "string", "description": "Optional Zughook API base URL when remote=true."},
				},
			},
		},
	}
}

func handleMCPDATEV(rawPayload, chart, direction, consultantNo, clientNo, debtorAccount string, remote bool, scrubOpt *bool, apiKey, apiURL string) map[string]any {
	if strings.TrimSpace(rawPayload) == "" {
		return mcpTextResult("invoice_json is required", true)
	}
	if !remote {
		res, err := datev.ExportStripeJSON([]byte(rawPayload), datev.Options{
			Chart:         chart,
			Direction:     direction,
			ConsultantNo:  consultantNo,
			ClientNo:      clientNo,
			DebtorAccount: debtorAccount,
		})
		if err != nil {
			return mcpTextResult("offline datev export failed: "+err.Error(), true)
		}
		b, _ := json.Marshal(res)
		return mcpTextResult(string(b), false)
	}

	key := strings.TrimSpace(apiKey)
	shouldScrub := key == ""
	if scrubOpt != nil {
		if !*scrubOpt && key == "" {
			return mcpTextResult("refusing to transmit unscrubbed PII to public sandbox without api_key; set scrub=true or provide api_key", true)
		}
		shouldScrub = *scrubOpt
	}
	payloadBytes := []byte(rawPayload)
	if shouldScrub {
		scrubbed, err := scrub.ScrubJSON(payloadBytes)
		if err != nil {
			return mcpTextResult("failed to scrub PII before remote datev export: "+err.Error(), true)
		}
		payloadBytes = scrubbed
	}
	baseURL := strings.TrimSpace(apiURL)
	if baseURL == "" {
		baseURL = strings.TrimSpace(os.Getenv("ZUGHOOK_API_URL"))
	}
	c := client.New(baseURL, key)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, err := c.ExportDATEV(ctx, client.DATEVRequest{
		Chart:         chart,
		Direction:     direction,
		ConsultantNo:  consultantNo,
		ClientNo:      clientNo,
		DebtorAccount: debtorAccount,
		Invoice:       json.RawMessage(payloadBytes),
	})
	if err != nil {
		return mcpTextResult("remote datev export failed: "+err.Error(), true)
	}
	b, _ := json.Marshal(resp)
	return mcpTextResult(string(b), false)
}

func handleMCPToolCall(rawParams json.RawMessage) map[string]any {
	var p struct {
		Name      string `json:"name"`
		Arguments struct {
			InvoiceJSON   string `json:"invoice_json"`
			Chart         string `json:"chart"`
			Direction     string `json:"direction"`
			ConsultantNo  string `json:"consultant_no"`
			ClientNo      string `json:"client_no"`
			DebtorAccount string `json:"debtor_account"`
			Remote        bool   `json:"remote"`
			Scrub         *bool  `json:"scrub"`
			APIKey        string `json:"api_key"`
			APIURL        string `json:"api_url"`
		} `json:"arguments"`
	}
	if err := json.Unmarshal(rawParams, &p); err != nil {
		return mcpTextResult("invalid arguments JSON: "+err.Error(), true)
	}
	var out, errBuf bytes.Buffer
	var rc int
	switch p.Name {
	case "zughook_check":
		rc = cmdCheck([]string{"-", "--json"}, strings.NewReader(p.Arguments.InvoiceJSON), &out, &errBuf)
	case "zughook_scrub":
		rc = cmdScrub([]string{"-"}, strings.NewReader(p.Arguments.InvoiceJSON), &out, &errBuf)
	case "zughook_datev":
		return handleMCPDATEV(
			p.Arguments.InvoiceJSON,
			p.Arguments.Chart,
			p.Arguments.Direction,
			p.Arguments.ConsultantNo,
			p.Arguments.ClientNo,
			p.Arguments.DebtorAccount,
			p.Arguments.Remote,
			p.Arguments.Scrub,
			p.Arguments.APIKey,
			p.Arguments.APIURL,
		)
	default:
		return mcpTextResult("unknown tool: "+p.Name, true)
	}
	text := strings.TrimSpace(out.String())
	if text == "" {
		text = strings.TrimSpace(errBuf.String())
	} else if errBuf.Len() > 0 && rc != 0 {
		text = text + "\n" + strings.TrimSpace(errBuf.String())
	}
	return mcpTextResult(text, rc != 0)
}

func mcpTextResult(text string, isErr bool) map[string]any {
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
		"isError": isErr,
	}
}

func cmdMCP(stdin io.Reader, stdout, _ io.Writer) int {
	br := bufio.NewReaderSize(stdin, 64*1024)
	enc := json.NewEncoder(stdout)
	for {
		rawLine, tooLong, err := readMCPLine(br, maxMCPLineBytes)
		if tooLong {
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": nil, "error": map[string]any{"code": -32600, "message": "request exceeds maximum line size"}})
			if err == nil {
				continue
			}
		}
		if len(rawLine) > 0 {
			line := bytes.TrimSpace(rawLine)
			if len(line) > 0 {
				var req mcpReq
				if uErr := json.Unmarshal(line, &req); uErr != nil {
					_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": nil, "error": map[string]any{"code": -32700, "message": "parse error"}})
				} else if req.JSONRPC != "2.0" {
					_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32600, "message": `jsonrpc must be "2.0"`}})
				} else if len(req.ID) > 0 && string(req.ID) != "null" {
					switch req.Method {
					case "initialize":
						_ = enc.Encode(map[string]any{
							"jsonrpc": "2.0",
							"id":      req.ID,
							"result": map[string]any{
								"protocolVersion": "2024-11-05",
								"serverInfo":      map[string]any{"name": "zughook-link", "version": strings.TrimPrefix(version, "v")},
								"capabilities":    map[string]any{"tools": map[string]any{}},
							},
						})
					case "ping":
						_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{}})
					case "tools/list":
						_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"tools": mcpToolDefinitions()}})
					case "tools/call":
						_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": handleMCPToolCall(req.Params)})
					default:
						_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32601, "message": "method not found"}})
					}
				}
			}
		}
		if err != nil {
			if err == io.EOF {
				break
			}
			return 1
		}
	}
	return 0
}
