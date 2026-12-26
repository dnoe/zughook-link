package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dnoe/zughook-link/internal/client"
	"github.com/dnoe/zughook-link/internal/lint"
	"github.com/dnoe/zughook-link/internal/scrub"
	"github.com/dnoe/zughook-link/internal/stripeapi"
)

const maxInputBytes = 4 << 20 // 4 MiB

var (
	version = "0.2.2"
	commit  = "dev"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stderr)
		return 1
	}

	switch args[0] {
	case "check":
		return cmdCheck(args[1:], stdin, stdout, stderr)
	case "scrub":
		return cmdScrub(args[1:], stdin, stdout, stderr)
	case "tag":
		return cmdTag(args[1:], stdout, stderr)
	case "preview":
		return cmdPreview(args[1:], stdin, stdout, stderr)
	case "datev":
		return cmdDATEV(args[1:], stdin, stdout, stderr)
	case "mcp":
		return cmdMCP(stdin, stdout, stderr)
	case "version", "--version", "-v":
		fmt.Fprintf(stdout, "zughook-link %s (%s)\n", version, commit)
		return 0
	case "help", "-h", "--help":
		printUsage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "unknown subcommand %q\n\n", args[0])
		printUsage(stderr)
		return 1
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, `zughook-link — Stripe to EN 16931 / XRechnung 3.0.2 / ZUGFeRD 2.5.2 readiness CLI

Usage:
  zughook-link check <invoice.json | in_xxx | -> [--json]
  zughook-link scrub <invoice.json | -> [-o <scrubbed.json>]
  zughook-link tag --customer <cus_xxx> [--buyer-ref <leitweg_or_po>] [--vat-id <DE...>]
  zughook-link preview <invoice.json | in_xxx | -> [--profile zugferd-2.5|xrechnung-3.0|xrechnung-3.0-cii|factur-x-1.09|peppol-be|factur-x-pdp|ksef-fa3|fatturapa-1.2] [--provider stripe|paddle|chargebee|shopify|xero|quickbooks] [--scrub] [--api-key <zh_live_...>] [--api-url <url>] [-o <dir>]
  zughook-link datev <invoice.json | invoice.xml | -> [--provider stripe] [--chart SKR03|SKR04] [--direction outbound|inbound] [--consultant-no 10001] [--client-no 20001] [--debtor-account 10000] [--api-key <zh_live_...>] [--api-url <url>] [-o <dir>]
  zughook-link mcp
  zughook-link version`)
}

func looksLikeStripeInvoiceID(target string) bool {
	return strings.HasPrefix(target, "in_") &&
		!strings.HasSuffix(strings.ToLower(target), ".json") &&
		!strings.ContainsAny(target, `/\`)
}

func readInvoiceInput(target, stripeAPIURL, stripeVersion string, stdin io.Reader) ([]byte, error) {
	if target != "-" {
		if _, err := os.Stat(target); err != nil && looksLikeStripeInvoiceID(target) {
			apiKey := strings.TrimSpace(os.Getenv("STRIPE_API_KEY"))
			if apiKey == "" {
				return nil, fmt.Errorf("STRIPE_API_KEY must be set in env when using a live Stripe invoice ID (in_...)")
			}
			sc := stripeapi.NewClient(apiKey)
			if stripeAPIURL != "" {
				sc.BaseURL = stripeAPIURL
			}
			if stripeVersion != "" {
				sc.APIVersion = stripeVersion
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			return sc.FetchInvoice(ctx, target)
		}
	}
	return readInput(target, stdin)
}

func sanitizeOutputFilename(rawName, contentType string) string {
	cleaned := strings.TrimSpace(strings.ReplaceAll(rawName, "\\", "/"))
	if cleaned != "" {
		base := filepath.Base(cleaned)
		if base != "" && base != "." && base != ".." && base != "/" {
			return base
		}
	}
	if strings.HasSuffix(strings.ToLower(cleaned), ".xml") || strings.Contains(strings.ToLower(contentType), "xml") {
		return "out.xml"
	}
	return "out.pdf"
}

func readBounded(r io.Reader, maxBytes int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > maxBytes {
		return nil, fmt.Errorf("input exceeds %d byte limit", maxBytes)
	}
	return b, nil
}

func readInput(target string, stdin io.Reader) ([]byte, error) {
	if target == "-" {
		return readBounded(stdin, maxInputBytes)
	}
	f, err := os.Open(target)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info, err := f.Stat(); err == nil && info.Size() > maxInputBytes {
		return nil, fmt.Errorf("input file %s exceeds %d byte limit", target, maxInputBytes)
	}
	return readBounded(f, maxInputBytes)
}

func cmdCheck(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	jsonOut := fs.Bool("json", false, "output JSON report")
	stripeAPIURL := fs.String("stripe-api-url", "", "Override Stripe API base URL")
	stripeVersion := fs.String("stripe-version", stripeapi.DefaultStripeAPIVersion, "Stripe-Version API header for in_xxx lookups")
	if err := fs.Parse(reorderFlags(args)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(stdout)
			fs.Usage()
			return 0
		}
		return 1
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "usage: zughook-link check <invoice.json | in_xxx | -> [--json]")
		return 1
	}
	target := fs.Arg(0)

	raw, err := readInvoiceInput(target, *stripeAPIURL, *stripeVersion, stdin)
	if err != nil {
		fmt.Fprintf(stderr, "error reading invoice: %v\n", err)
		return 1
	}

	rep, err := lint.CheckJSON(raw)
	if err != nil {
		fmt.Fprintf(stderr, "error checking invoice: %v\n", err)
		return 1
	}

	if *jsonOut {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rep)
	} else {
		printHumanReport(stdout, rep)
	}

	if !rep.Ready {
		return 2
	}
	return 0
}

func printHumanReport(w io.Writer, rep *lint.Report) {
	status := "READY"
	if !rep.Ready {
		status = "BLOCKED"
	}
	fmt.Fprintf(w, "Invoice %s (%s) — %s (%d checks, %d errors, %d warnings)\n",
		nonEmpty(rep.InvoiceNumber, rep.InvoiceID),
		nonEmpty(rep.CustomerID, "cus_unknown"),
		status,
		rep.ChecksRun,
		rep.ErrorCount,
		rep.WarningCount,
	)
	if rep.BuyerRef != "" {
		fmt.Fprintf(w, "  BT-10 BuyerRef: %s (from %s)\n", rep.BuyerRef, rep.BuyerRefSource)
	}
	for _, f := range rep.Findings {
		fmt.Fprintf(w, "  [%s] %s (%s) %s: %s\n", strings.ToUpper(string(f.Severity)), f.RuleID, f.Term, f.Field, f.Message)
		if f.FixCommand != "" {
			fmt.Fprintf(w, "        Fix: %s\n", f.FixCommand)
		}
	}
}

func cmdScrub(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("scrub", flag.ContinueOnError)
	fs.SetOutput(stderr)
	outPath := fs.String("o", "", "output file path (defaults to stdout)")
	if err := fs.Parse(reorderFlags(args)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(stdout)
			fs.Usage()
			return 0
		}
		return 1
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "usage: zughook-link scrub <invoice.json | -> [-o <scrubbed.json>]")
		return 1
	}
	raw, err := readInput(fs.Arg(0), stdin)
	if err != nil {
		fmt.Fprintf(stderr, "error reading input: %v\n", err)
		return 1
	}
	scrubbed, err := scrub.ScrubJSON(raw)
	if err != nil {
		fmt.Fprintf(stderr, "error scrubbing JSON: %v\n", err)
		return 1
	}
	if *outPath != "" {
		if err := os.WriteFile(*outPath, scrubbed, 0600); err != nil {
			fmt.Fprintf(stderr, "error writing %s: %v\n", *outPath, err)
			return 1
		}
		fmt.Fprintf(stderr, "Wrote scrubbed invoice JSON to %s\n", *outPath)
		return 0
	}
	_, _ = stdout.Write(scrubbed)
	return 0
}

func cmdTag(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("tag", flag.ContinueOnError)
	fs.SetOutput(stderr)
	customerID := fs.String("customer", "", "Stripe customer ID (cus_...)")
	buyerRef := fs.String("buyer-ref", "", "BT-10 Buyer Reference (Leitweg-ID or PO #)")
	vatID := fs.String("vat-id", "", "Optional buyer VAT ID (BT-48)")
	baseURL := fs.String("stripe-api-url", "", "Override Stripe API base URL")
	stripeVersion := fs.String("stripe-version", stripeapi.DefaultStripeAPIVersion, "Stripe-Version API header")
	if err := fs.Parse(reorderFlags(args)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(stdout)
			fs.Usage()
			return 0
		}
		return 1
	}
	if strings.TrimSpace(*customerID) == "" || (strings.TrimSpace(*buyerRef) == "" && strings.TrimSpace(*vatID) == "") {
		fmt.Fprintln(stderr, "usage: zughook-link tag --customer <cus_xxx> [--buyer-ref <leitweg_or_po>] [--vat-id <DE...>]")
		return 1
	}
	if strings.TrimSpace(*buyerRef) != "" && lint.IsLeitwegID(*buyerRef) {
		if err := lint.ValidateLeitwegID(*buyerRef); err != nil {
			fmt.Fprintf(stderr, "invalid Leitweg-ID: %v\n", err)
			return 2
		}
	}
	apiKey := strings.TrimSpace(os.Getenv("STRIPE_API_KEY"))
	sc := stripeapi.NewClient(apiKey)
	if *baseURL != "" {
		sc.BaseURL = *baseURL
	}
	if *stripeVersion != "" {
		sc.APIVersion = *stripeVersion
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := sc.TagCustomer(ctx, *customerID, *buyerRef, *vatID); err != nil {
		fmt.Fprintf(stderr, "error tagging Stripe customer: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "Tagged Stripe customer %s (invoice_settings.custom_fields / tax_ids updated; applies to new invoices created after tagging: buyer_ref=%q, vat_id=%q)\n", *customerID, *buyerRef, *vatID)
	return 0
}

func cmdPreview(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("preview", flag.ContinueOnError)
	fs.SetOutput(stderr)
	profile := fs.String("profile", "zugferd-2.5", "output profile: zugferd-2.5 | xrechnung-3.0 | xrechnung-3.0-cii | factur-x-1.09 | peppol-be | factur-x-pdp | ksef-fa3 | fatturapa-1.2")
	provider := fs.String("provider", "stripe", "billing provider: stripe | paddle | chargebee | shopify | xero | quickbooks")
	doScrub := fs.Bool("scrub", false, "scrub customer PII locally before sending to API")
	apiKey := fs.String("api-key", strings.TrimSpace(os.Getenv("ZUGHOOK_API_KEY")), "zughook API key (zh_live_...)")
	apiURL := fs.String("api-url", strings.TrimSpace(os.Getenv("ZUGHOOK_API_URL")), "zughook API base URL")
	outDir := fs.String("o", ".", "output directory for rendered artifacts")
	stripeAPIURL := fs.String("stripe-api-url", "", "Override Stripe API base URL")
	stripeVersion := fs.String("stripe-version", stripeapi.DefaultStripeAPIVersion, "Stripe-Version API header for in_xxx lookups")
	if err := fs.Parse(reorderFlags(args)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(stdout)
			fs.Usage()
			return 0
		}
		return 1
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "usage: zughook-link preview <invoice.json | in_xxx | -> [--profile zugferd-2.5|xrechnung-3.0|xrechnung-3.0-cii|factur-x-1.09|peppol-be|factur-x-pdp|ksef-fa3|fatturapa-1.2] [--provider stripe|paddle|chargebee|shopify|xero|quickbooks] [--scrub] [--api-key <zh_live_...>]")
		return 1
	}

	raw, err := readInvoiceInput(fs.Arg(0), *stripeAPIURL, *stripeVersion, stdin)
	if err != nil {
		fmt.Fprintf(stderr, "error reading invoice: %v\n", err)
		return 1
	}
	if *doScrub {
		raw, err = scrub.ScrubJSON(raw)
		if err != nil {
			fmt.Fprintf(stderr, "error scrubbing invoice: %v\n", err)
			return 1
		}
	}

	c := client.New(*apiURL, *apiKey)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, err := c.RenderWithProvider(ctx, *profile, *provider, raw)
	if err != nil {
		var valErr *client.ValidationError
		if errors.As(err, &valErr) {
			fmt.Fprintf(stderr, "preview preflight rejected (%s):\n", nonEmpty(valErr.Message, fmt.Sprintf("HTTP %d", valErr.StatusCode)))
			for _, iss := range valErr.Issues {
				location := nonEmpty(iss.Field, iss.Term)
				if location != "" {
					fmt.Fprintf(stderr, "  [%s] %s: %s\n", nonEmpty(iss.RuleID, "PREFLIGHT"), location, iss.Message)
				} else {
					fmt.Fprintf(stderr, "  [%s] %s\n", nonEmpty(iss.RuleID, "PREFLIGHT"), iss.Message)
				}
				if iss.FixCommand != "" {
					fmt.Fprintf(stderr, "        Fix: %s\n", iss.FixCommand)
				}
			}
			return 2
		}
		fmt.Fprintf(stderr, "preview render failed: %v\n", err)
		return 1
	}

	docBytes, err := base64.StdEncoding.DecodeString(resp.DocumentB64)
	if err != nil {
		fmt.Fprintf(stderr, "invalid base64 document in response: %v\n", err)
		return 1
	}

	if err := os.MkdirAll(*outDir, 0700); err != nil {
		fmt.Fprintf(stderr, "error creating output directory: %v\n", err)
		return 1
	}

	outName := sanitizeOutputFilename(resp.Filename, resp.ContentType)
	docPath := filepath.Join(*outDir, outName)
	if err := os.WriteFile(docPath, docBytes, 0600); err != nil {
		fmt.Fprintf(stderr, "error writing %s: %v\n", docPath, err)
		return 1
	}

	reportPath := filepath.Join(*outDir, "kosit-report.html")
	if err := os.WriteFile(reportPath, []byte(resp.KoSITReportHTML), 0600); err != nil {
		fmt.Fprintf(stderr, "error writing %s: %v\n", reportPath, err)
		return 1
	}

	fmt.Fprintf(stdout, "KoSIT Verdict: %s | Profile: %s | Saved: %s, %s (%dms)\n",
		resp.KoSITStatus, resp.Profile, docPath, reportPath, resp.DurationMs)
	if *apiKey == "" {
		fmt.Fprintln(stdout, "Automate every Stripe invoice.finalized webhook in production ($29/mo): https://zughook.dev/start")
	}
	if !resp.KoSITAcceptable {
		return 2
	}
	return 0
}

func cmdDATEV(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("datev", flag.ContinueOnError)
	fs.SetOutput(stderr)
	provider := fs.String("provider", "stripe", "billing provider for JSON input: stripe | paddle | chargebee | shopify | xero | quickbooks")
	chart := fs.String("chart", "SKR03", "DATEV chart of accounts: SKR03 | SKR04")
	direction := fs.String("direction", "outbound", "ledger direction: outbound | inbound")
	consultantNo := fs.String("consultant-no", "10001", "DATEV Beraternummer")
	clientNo := fs.String("client-no", "20001", "DATEV Mandantennummer")
	debtorAccount := fs.String("debtor-account", "", "DATEV counter account (default 10000 outbound / 70000 inbound)")
	apiKey := fs.String("api-key", strings.TrimSpace(os.Getenv("ZUGHOOK_API_KEY")), "zughook API key (zh_live_...)")
	apiURL := fs.String("api-url", strings.TrimSpace(os.Getenv("ZUGHOOK_API_URL")), "zughook API base URL")
	scrubPII := fs.Bool("scrub", false, "scrub customer/seller PII before transmitting JSON to the API")
	jsonOut := fs.Bool("json", false, "print DATEV EXTF CSV and XML outputs as JSON to stdout without writing files")
	outDir := fs.String("o", ".", "output directory for DATEV artifacts")
	if err := fs.Parse(reorderFlags(args)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(stdout)
			fs.Usage()
			return 0
		}
		return 1
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "usage: zughook-link datev <invoice.json | invoice.xml | -> [--provider stripe] [--chart SKR03|SKR04] [--direction outbound|inbound] [--scrub] [--json] [-o <dir>]")
		return 1
	}
	raw, err := readInput(fs.Arg(0), stdin)
	if err != nil {
		fmt.Fprintf(stderr, "error reading input: %v\n", err)
		return 1
	}
	trimmed := strings.TrimSpace(string(raw))
	req := client.DATEVRequest{
		Chart:         *chart,
		ConsultantNo:  *consultantNo,
		ClientNo:      *clientNo,
		DebtorAccount: *debtorAccount,
		Direction:     *direction,
	}
	if strings.HasPrefix(trimmed, "<") {
		req.XML = trimmed
		if fs.Arg(0) != "-" {
			req.Filename = filepath.Base(fs.Arg(0))
		}
	} else {
		if *scrubPII {
			scrubbed, sErr := scrub.ScrubJSON(raw)
			if sErr != nil {
				fmt.Fprintf(stderr, "error scrubbing PII: %v\n", sErr)
				return 1
			}
			raw = scrubbed
		}
		prov := strings.ToLower(strings.TrimSpace(*provider))
		if prov != "" && prov != "stripe" {
			req.Provider = prov
		}
		req.Invoice = json.RawMessage(raw)
	}

	c := client.New(*apiURL, *apiKey)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, err := c.ExportDATEV(ctx, req)
	if err != nil {
		fmt.Fprintf(stderr, "datev export failed: %v\n", err)
		return 1
	}
	if *jsonOut {
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(resp); err != nil {
			fmt.Fprintf(stderr, "error encoding datev JSON: %v\n", err)
			return 1
		}
		return 0
	}
	if err := os.MkdirAll(*outDir, 0700); err != nil {
		fmt.Fprintf(stderr, "error creating output directory: %v\n", err)
		return 1
	}
	csvName := sanitizeOutputFilename(resp.CSVFilename, "text/csv")
	csvPath := filepath.Join(*outDir, csvName)
	docPath := filepath.Join(*outDir, "document.xml")
	ledPath := filepath.Join(*outDir, "ledger.xml")
	if err := os.WriteFile(csvPath, []byte(resp.CSV), 0600); err != nil {
		fmt.Fprintf(stderr, "error writing %s: %v\n", csvPath, err)
		return 1
	}
	if err := os.WriteFile(docPath, []byte(resp.DocumentXML), 0600); err != nil {
		fmt.Fprintf(stderr, "error writing %s: %v\n", docPath, err)
		return 1
	}
	if err := os.WriteFile(ledPath, []byte(resp.LedgerXML), 0600); err != nil {
		fmt.Fprintf(stderr, "error writing %s: %v\n", ledPath, err)
		return 1
	}
	fmt.Fprintf(stdout, "DATEV Export: %s (%s, %d rows, %s %s) | Saved: %s, %s, %s\n",
		resp.InvoiceNumber, resp.Chart, resp.RowCount, resp.GrandTotal, resp.Currency, csvPath, docPath, ledPath)
	return 0
}

// reorderFlags lets flags appear after positional args (e.g., "check file.json --json"), stopping at "--".
func reorderFlags(args []string) []string {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i:]...)
			break
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			flags = append(flags, a)
			isBool := strings.Contains(a, "=") || a == "--json" || a == "-json" || a == "--scrub" || a == "-scrub" || a == "-h" || a == "--help" || a == "-help"
			if !isBool && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
		} else {
			pos = append(pos, a)
		}
	}
	return append(flags, pos...)
}

func nonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}
