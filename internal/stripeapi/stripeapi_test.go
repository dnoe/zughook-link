package stripeapi

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestFetchAndTagCustomer(t *testing.T) {
	var gotAuth, gotPath, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.RequestURI()
		if r.Method == http.MethodPost {
			raw, _ := io.ReadAll(r.Body)
			gotBody = string(raw)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":"cus_123"}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"in_123","total":4900}`))
	}))
	defer srv.Close()

	c := NewClient("sk_test_999")
	c.BaseURL = srv.URL

	inv, err := c.FetchInvoice(context.Background(), " in_123 ")
	if err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer sk_test_999" || !strings.Contains(gotPath, "/invoices/in_123?expand[]=customer") {
		t.Fatalf("unexpected request auth=%q path=%q", gotAuth, gotPath)
	}
	if !strings.Contains(string(inv), `"in_123"`) {
		t.Fatalf("unexpected body %s", inv)
	}

	if err := c.TagCustomer(context.Background(), " cus_123 ", "04011000-1234512345-06", "de 123456789"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gotBody, "metadata%5Bzh_buyer_ref%5D=04011000-1234512345-06") ||
		!strings.Contains(gotBody, "metadata%5Bzh_vat_id%5D=DE123456789") {
		t.Fatalf("unexpected form body: %s", gotBody)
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
		case "/customers/cus_ok":
			_, _ = w.Write([]byte(`{"id":"cus_ok"}`))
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

	// Context cancellation
	ctxCancel, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.FetchInvoice(ctxCancel, "in_ok"); err == nil {
		t.Errorf("expected error on cancelled context FetchInvoice")
	}
	if err := c.TagCustomer(ctxCancel, "cus_ok", "PO-1", ""); err == nil {
		t.Errorf("expected error on cancelled context TagCustomer")
	}

	// Concurrent FetchInvoice & TagCustomer calls under -race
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
