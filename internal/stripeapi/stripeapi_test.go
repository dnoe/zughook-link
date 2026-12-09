package stripeapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFetchAndTagCustomer(t *testing.T) {
	var gotAuth, gotPath, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.RequestURI()
		if r.Method == http.MethodPost {
			buf := make([]byte, 4096)
			n, _ := r.Body.Read(buf)
			gotBody = string(buf[:n])
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":"cus_123"}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"in_123","total":4900}`))
	}))
	defer srv.Close()

	c := NewClient("sk_test_999")
	c.BaseURL = srv.URL

	inv, err := c.FetchInvoice(context.Background(), "in_123")
	if err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer sk_test_999" || !strings.Contains(gotPath, "/invoices/in_123?expand[]=customer") {
		t.Fatalf("unexpected request auth=%q path=%q", gotAuth, gotPath)
	}
	if !strings.Contains(string(inv), `"in_123"`) {
		t.Fatalf("unexpected body %s", inv)
	}

	if err := c.TagCustomer(context.Background(), "cus_123", "04011000-1234512345-06", "de 123456789"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gotBody, "metadata%5Bzh_buyer_ref%5D=04011000-1234512345-06") ||
		!strings.Contains(gotBody, "metadata%5Bzh_vat_id%5D=DE123456789") {
		t.Fatalf("unexpected form body: %s", gotBody)
	}
}
