package stripeapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

func TestFetchAndTagCustomer(t *testing.T) {
	var gotAuth, gotAPIVer, gotFetchPath, gotCustPostBody, gotTaxIDPostBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotAPIVer = r.Header.Get("Stripe-Version")
		switch {
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/invoices/"):
			gotFetchPath = r.URL.RequestURI()
			_, _ = w.Write([]byte(`{"id":"in_123","total":4900}`))
		case r.Method == http.MethodGet && r.URL.Path == "/customers/cus_123":
			_, _ = w.Write([]byte(`{"id":"cus_123","invoice_settings":{"custom_fields":[{"name":"Cost Center","value":"CC-42"}]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/customers/cus_123":
			raw, _ := io.ReadAll(r.Body)
			gotCustPostBody = string(raw)
			_, _ = w.Write([]byte(`{"id":"cus_123"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/customers/cus_123/tax_ids":
			if !strings.Contains(r.URL.RawQuery, "limit=100") {
				t.Errorf("expected limit=100 on tax_ids list query, got %q", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"data":[{"type":"us_ein","value":"94-1234567"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/customers/cus_123/tax_ids":
			if r.URL.RawQuery != "" {
				t.Errorf("unexpected query parameters on POST /tax_ids: %q", r.URL.RawQuery)
			}
			raw, _ := io.ReadAll(r.Body)
			gotTaxIDPostBody = string(raw)
			_, _ = w.Write([]byte(`{"id":"txi_1","type":"eu_vat","value":"DE123456789"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := NewClient("sk_test_999")
	c.BaseURL = srv.URL

	inv, err := c.FetchInvoice(context.Background(), " in_123 ")
	if err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer sk_test_999" || gotAPIVer != DefaultStripeAPIVersion || !strings.Contains(gotFetchPath, "/invoices/in_123?expand[]=customer&expand[]=customer.tax_ids") {
		t.Fatalf("unexpected request auth=%q ver=%q path=%q", gotAuth, gotAPIVer, gotFetchPath)
	}
	if !strings.Contains(string(inv), `"in_123"`) {
		t.Fatalf("unexpected body %s", inv)
	}

	if err := c.TagCustomer(context.Background(), " cus_123 ", "04011000-1234512345-06", "de 123456789"); err != nil {
		t.Fatal(err)
	}
	vals, _ := url.ParseQuery(gotCustPostBody)
	if vals.Get("invoice_settings[custom_fields][0][name]") != "Cost Center" ||
		vals.Get("invoice_settings[custom_fields][1][name]") != "Leitweg-ID" ||
		vals.Get("invoice_settings[custom_fields][1][value]") != "04011000-1234512345-06" ||
		vals.Get("metadata[zh_buyer_ref]") != "04011000-1234512345-06" {
		t.Fatalf("unexpected custom_fields merge: %v", vals)
	}
	taxVals, _ := url.ParseQuery(gotTaxIDPostBody)
	if taxVals.Get("type") != "eu_vat" || taxVals.Get("value") != "DE123456789" {
		t.Fatalf("unexpected tax_ids POST body: %v", taxVals)
	}
}

func TestTagCustomerLimitsAndEdgeCases(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/customers/cus_full4":
			_, _ = w.Write([]byte(`{"id":"cus_full4","invoice_settings":{"custom_fields":[{"name":"A","value":"1"},{"name":"B","value":"2"},{"name":"C","value":"3"},{"name":"D","value":"4"}]}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/customers/cus_has_po":
			_, _ = w.Write([]byte(`{"id":"cus_has_po","invoice_settings":{"custom_fields":[{"name":"PO","value":"OLD-1"}]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/customers/cus_has_po":
			raw, _ := io.ReadAll(r.Body)
			vals, _ := url.ParseQuery(string(raw))
			if vals.Get("invoice_settings[custom_fields][0][name]") != "PO" || vals.Get("invoice_settings[custom_fields][0][value]") != "2026-12-01" {
				t.Errorf("expected PO in-place replacement, got %v", vals)
			}
			_, _ = w.Write([]byte(`{"id":"cus_has_po"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/customers/cus_has_vat/tax_ids":
			_, _ = w.Write([]byte(`{"data":[{"type":"eu_vat","value":"DE123456789"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/customers/cus_has_vat/tax_ids":
			t.Errorf("should not POST duplicate eu_vat tax_id")
		case r.Method == http.MethodGet && r.URL.Path == "/customers/cus_cf_err":
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`bad gateway`))
		case r.Method == http.MethodPost && r.URL.Path == "/customers/cus_tax_exists/tax_ids":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"code":"tax_id_already_exists","message":"exists"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/customers/cus_tax_err/tax_ids":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"invalid eu_vat"}}`))
		default:
			_, _ = w.Write([]byte(`{"id":"ok"}`))
		}
	}))
	defer srv.Close()

	c := NewClient("sk_test")
	c.BaseURL = srv.URL

	if err := c.TagCustomer(context.Background(), "cus_full4", "PO-NEW", ""); err == nil || !strings.Contains(err.Error(), "maximum is 4") {
		t.Fatalf("expected >4 custom fields error, got %v", err)
	}
	if err := c.TagCustomer(context.Background(), "cus_1", strings.Repeat("X", 141), ""); err == nil || !strings.Contains(err.Error(), "140") {
		t.Fatalf("expected >140 char buyer-ref error, got %v", err)
	}
	if err := c.TagCustomer(context.Background(), "cus_cf_err", "PO-1", ""); err == nil || !strings.Contains(err.Error(), "stripe api 502") {
		t.Fatalf("expected fetchCustomerCustomFields 502 error, got %v", err)
	}
	if err := c.TagCustomer(context.Background(), "cus_tax_exists", "", "DE123456789"); err != nil {
		t.Fatalf("expected tax_id_already_exists to be treated gracefully: %v", err)
	}
	if err := c.TagCustomer(context.Background(), "cus_tax_err", "", "DE123456789"); err == nil || !strings.Contains(err.Error(), "invalid eu_vat") {
		t.Fatalf("expected tax_id error, got %v", err)
	}
	if err := c.TagCustomer(context.Background(), "cus_has_po", "2026-12-01", ""); err != nil {
		t.Fatalf("expected in-place PO update to succeed: %v", err)
	}
	if err := c.TagCustomer(context.Background(), "cus_has_vat", "", "DE123456789"); err != nil {
		t.Fatalf("expected existing VAT dedup to succeed: %v", err)
	}
	if err := c.TagCustomer(context.Background(), "cus_has_vat", "", "BAD!"); err == nil {
		t.Fatalf("expected invalid VAT error")
	}
}

func TestClientDefaultsErrorsCancelAndConcurrency(t *testing.T) {
	zero := &Client{APIKey: "sk_x"}
	if zero.base() != DefaultBaseURL {
		t.Errorf("expected default base %s, got %s", DefaultBaseURL, zero.base())
	}
	if zero.httpClient() == nil {
		t.Errorf("expected non-nil default httpClient")
	}

	noKey := NewClient("")
	if _, err := noKey.FetchInvoice(context.Background(), "in_1"); err == nil {
		t.Errorf("expected error when APIKey empty for FetchInvoice")
	}
	if err := noKey.TagCustomer(context.Background(), "cus_1", "PO-1", ""); err == nil {
		t.Errorf("expected error when APIKey empty for TagCustomer")
	}

	c := NewClient("sk_test")
	if err := c.TagCustomer(context.Background(), "bad_id", "PO-1", ""); err == nil {
		t.Errorf("expected error for non-cus_ customer ID")
	}
	if err := c.TagCustomer(context.Background(), "cus_1", " ", " "); err == nil {
		t.Errorf("expected error when both buyerRef and vatID empty")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/invoices/in_ok":
			_, _ = w.Write([]byte(`{"id":"in_ok"}`))
		case "/invoices/in_404":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("invoice missing"))
		case "/customers/cus_jsonerr":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"No such customer: cus_jsonerr"}}`))
		case "/customers/cus_rawerr":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("upstream exploded"))
		default:
			_, _ = w.Write([]byte(`{"id":"cus_ok","data":[]}`))
		}
	}))
	defer srv.Close()
	c.BaseURL = srv.URL

	if _, err := c.FetchInvoice(context.Background(), "in_404"); err == nil || !strings.Contains(err.Error(), "stripe api 404") {
		t.Errorf("expected 404 error, got %v", err)
	}
	if err := c.TagCustomer(context.Background(), "cus_jsonerr", "PO-1", ""); err == nil || !strings.Contains(err.Error(), "No such customer") {
		t.Errorf("expected parsed Stripe error message, got %v", err)
	}
	if err := c.TagCustomer(context.Background(), "cus_rawerr", "", "DE123456789"); err == nil || !strings.Contains(err.Error(), "upstream exploded") {
		t.Errorf("expected raw body error, got %v", err)
	}

	ctxCancel, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.FetchInvoice(ctxCancel, "in_ok"); err == nil {
		t.Errorf("expected error on cancelled context FetchInvoice")
	}
	if err := c.TagCustomer(ctxCancel, "cus_ok", "PO-1", ""); err == nil {
		t.Errorf("expected error on cancelled context TagCustomer")
	}

	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.FetchInvoice(context.Background(), "in_ok"); err != nil {
				t.Errorf("concurrent FetchInvoice failed: %v", err)
			}
			if err := c.TagCustomer(context.Background(), "cus_ok", "PO-1", ""); err != nil {
				t.Errorf("concurrent TagCustomer failed: %v", err)
			}
		}()
	}
	wg.Wait()
}

func TestFetchInvoicePaginatesHasMoreLines(t *testing.T) {
	makeLine := func(idx int) map[string]any {
		return map[string]any{"id": fmt.Sprintf("il_%02d", idx), "amount": 1000}
	}
	first10 := make([]map[string]any, 0, 10)
	for i := 1; i <= 10; i++ {
		first10 = append(first10, makeLine(i))
	}
	last5 := make([]map[string]any, 0, 5)
	for i := 11; i <= 15; i++ {
		last5 = append(last5, makeLine(i))
	}

	var sawLinesQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/invoices/in_15":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "in_15",
				"lines": map[string]any{
					"has_more": true,
					"data":     first10,
				},
			})
		case "/invoices/in_15/lines":
			sawLinesQuery = r.URL.RawQuery
			_ = json.NewEncoder(w).Encode(map[string]any{
				"has_more": false,
				"data":     last5,
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := NewClient("sk_test_pag")
	c.BaseURL = srv.URL
	raw, err := c.FetchInvoice(context.Background(), "in_15")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sawLinesQuery, "limit=100") || !strings.Contains(sawLinesQuery, "starting_after=il_10") {
		t.Fatalf("unexpected lines pagination query: %q", sawLinesQuery)
	}
	var out struct {
		Lines struct {
			HasMore bool              `json:"has_more"`
			Data    []json.RawMessage `json:"data"`
		} `json:"lines"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if out.Lines.HasMore || len(out.Lines.Data) != 15 {
		t.Fatalf("expected 15 paginated lines with has_more=false, got hasMore=%v len=%d", out.Lines.HasMore, len(out.Lines.Data))
	}
}

func TestTaxIDPaginationErrorsNonEUVATAndPreflight(t *testing.T) {
	var postedTypes []string
	var cusUnsupportedMutated bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/tax_ids") && r.URL.RawQuery != "" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"unknown parameter limit on POST"}}`))
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/customers/cus_paginated/tax_ids":
			if r.URL.Query().Get("starting_after") == "txi_page1" {
				_, _ = w.Write([]byte(`{"has_more":false,"data":[{"id":"txi_page2","type":"eu_vat","value":"DE298765432"}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"has_more":true,"data":[{"id":"txi_page1","type":"us_ein","value":"94-1234567"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/customers/cus_paginated/tax_ids":
			t.Errorf("should not POST tax_id already found on page 2")
		case r.Method == http.MethodGet && r.URL.Path == "/customers/cus_list_err/tax_ids":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":{"message":"tax_id list boom"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/customers/cus_list_err/tax_ids":
			t.Errorf("should not POST tax_id when GET list failed")
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/tax_ids"):
			_, _ = w.Write([]byte(`{"has_more":false,"data":[]}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/tax_ids"):
			raw, _ := io.ReadAll(r.Body)
			vals, _ := url.ParseQuery(string(raw))
			postedTypes = append(postedTypes, vals.Get("type")+"="+vals.Get("value"))
			_, _ = w.Write([]byte(`{"id":"txi_ok"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/customers/cus_unsupported":
			cusUnsupportedMutated = true
			_, _ = w.Write([]byte(`{"id":"cus_unsupported"}`))
		default:
			_, _ = w.Write([]byte(`{"id":"ok"}`))
		}
	}))
	defer srv.Close()

	c := NewClient("sk_test_tax")
	c.BaseURL = srv.URL

	// 1. Paginated GET dedup finds DE298765432 on page 2 and skips POST.
	if err := c.TagCustomer(context.Background(), "cus_paginated", "", "DE298765432"); err != nil {
		t.Fatalf("paginated tax_ids check failed: %v", err)
	}

	// 2. Non-2xx GET tax_ids must propagate error and skip POST.
	if err := c.TagCustomer(context.Background(), "cus_list_err", "", "DE123456789"); err == nil || !strings.Contains(err.Error(), "tax_id list boom") {
		t.Fatalf("expected GET tax_ids error propagation, got %v", err)
	}

	// 3. GB/CH/NO VAT prefixes map to gb_vat/ch_vat/no_vat cleanly without query string on POST.
	for _, tc := range []struct {
		vat  string
		want string
	}{
		{"GB123456789", "gb_vat=GB123456789"},
		{"CHE123456789MWST", "ch_vat=CHE123456789MWST"},
		{"NO987654321MVA", "no_vat=NO987654321MVA"},
	} {
		if err := c.TagCustomer(context.Background(), "cus_non_eu", "", tc.vat); err != nil {
			t.Fatalf("TagCustomer(%s) failed: %v", tc.vat, err)
		}
	}
	if len(postedTypes) != 3 || postedTypes[0] != "gb_vat=GB123456789" || postedTypes[1] != "ch_vat=CHE123456789MWST" || postedTypes[2] != "no_vat=NO987654321MVA" {
		t.Fatalf("unexpected non-EU VAT tax_id posts: %v", postedTypes)
	}

	// 4. Unsupported VAT prefix with --buyer-ref must fail upfront before POST /customers/{id}.
	if err := c.TagCustomer(context.Background(), "cus_unsupported", "PO-1", "US123456789"); err == nil || !strings.Contains(err.Error(), "unsupported Stripe VAT prefix") {
		t.Fatalf("expected unsupported prefix error, got %v", err)
	}
	if cusUnsupportedMutated {
		t.Fatalf("customer metadata was mutated before unsupported VAT check failed")
	}
}

func TestFetchInvoiceExpansionsAndErrorPropagation(t *testing.T) {
	var queries []string
	var sawChargeFetch bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.RawQuery)
		for _, exp := range r.URL.Query()["expand[]"] {
			if strings.Count(exp, ".") >= 4 {
				t.Errorf("Stripe expand[] %q exceeds 4-level max depth", exp)
			}
		}
		switch r.URL.Path {
		case "/invoices/in_basil":
			_, _ = w.Write([]byte(`{"id":"in_basil","payments":{"data":[{"payment":{"payment_intent":{"id":"pi_1","latest_charge":"ch_hydrated_1"}}}]},"total_taxes":[{"tax_rate_details":{"tax_rate":{"percentage":19.0}}}]}`))
		case "/charges/ch_hydrated_1":
			sawChargeFetch = true
			_, _ = w.Write([]byte(`{"id":"ch_hydrated_1","payment_method_details":{"type":"card"}}`))
		case "/invoices/in_legacy":
			_, _ = w.Write([]byte(`{"id":"in_legacy","charge":{"id":"ch_0"}}`))
		case "/invoices/in_badjson":
			_, _ = w.Write([]byte(`{not-valid-json`))
		case "/invoices/in_badlines":
			_, _ = w.Write([]byte(`{"id":"in_badlines","lines":"not-an-object"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := NewClient("sk_test_exp")
	c.BaseURL = srv.URL

	rawBasil, err := c.FetchInvoice(context.Background(), "in_basil")
	if err != nil {
		t.Fatalf("FetchInvoice basil failed: %v", err)
	}
	if len(queries) == 0 ||
		!strings.Contains(queries[0], "expand[]=payments.data.payment.payment_intent") ||
		!strings.Contains(queries[0], "expand[]=payments.data.payment.charge") ||
		!strings.Contains(queries[0], "expand[]=total_taxes.tax_rate_details.tax_rate") {
		t.Fatalf("expected 4-level basil expansions, got query: %v", queries)
	}
	if !sawChargeFetch || !strings.Contains(string(rawBasil), `"payment_method_details"`) {
		t.Fatalf("expected hydrated latest_charge ch_hydrated_1, sawChargeFetch=%v body=%s", sawChargeFetch, rawBasil)
	}

	c.APIVersion = "2024-06-20"
	if _, err := c.FetchInvoice(context.Background(), "in_legacy"); err != nil {
		t.Fatalf("FetchInvoice legacy failed: %v", err)
	}
	legacyQuery := ""
	for _, q := range queries {
		if strings.Contains(q, "total_tax_amounts.tax_rate") {
			legacyQuery = q
			break
		}
	}
	if legacyQuery == "" ||
		!strings.Contains(legacyQuery, "expand[]=charge") ||
		!strings.Contains(legacyQuery, "expand[]=payment_intent.latest_charge") ||
		!strings.Contains(legacyQuery, "expand[]=total_tax_amounts.tax_rate") {
		t.Fatalf("expected legacy expansions, got queries: %v", queries)
	}

	if _, err := c.FetchInvoice(context.Background(), "in_badjson"); err == nil || !strings.Contains(err.Error(), "parse stripe invoice") {
		t.Fatalf("expected invalid invoice JSON error propagation, got %v", err)
	}
	if _, err := c.FetchInvoice(context.Background(), "in_badlines"); err == nil || !strings.Contains(err.Error(), "parse stripe invoice lines") {
		t.Fatalf("expected invalid lines JSON error propagation, got %v", err)
	}
	if _, err := readBounded(strings.NewReader("1234"), 3); err == nil || !strings.Contains(err.Error(), "exceeds 3 byte limit") {
		t.Fatalf("expected bounded read limit error, got %v", err)
	}
}
