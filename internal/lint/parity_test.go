package lint

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func TestLintParityWithZughookServer(t *testing.T) {
	localPath := filepath.Join("..", "..", "testdata", "rules_conformance.json")
	localRaw, err := os.ReadFile(localPath)
	if err != nil {
		t.Fatalf("read local rules_conformance.json: %v", err)
	}
	sum := sha256.Sum256(localRaw)
	if hex.EncodeToString(sum[:]) != expectedConformanceSHA256 {
		t.Fatalf("rules_conformance.json checksum mismatch: got %x want %s", sum, expectedConformanceSHA256)
	}

	// When sibling ../zughook repo is present locally, assert byte-for-byte conformance fixture parity.
	siblingPath := filepath.Join("..", "..", "..", "zughook", "internal", "lint", "testdata", "rules_conformance.json")
	if sibRaw, err := os.ReadFile(siblingPath); err == nil {
		if !bytes.Equal(localRaw, sibRaw) {
			t.Fatalf("zughook-link/testdata/rules_conformance.json drifted from zughook/internal/lint/testdata/rules_conformance.json")
		}
	}

	// Regression parity checks synced with zughook/internal/lint (d8b5286):
	// 1. Valid EU VAT ID preferred over preceding invalid eu_vat entry.
	rep, err := CheckJSON([]byte(`{
		"id":"in_vat_parity","number":"INV-PAR-1","currency":"eur","created":1775001600,
		"subtotal":10000,"tax":0,"total":10000,
		"customer_name":"Acme BV","customer_email":"ap@acme.nl",
		"customer_address":{"line1":"Dam 1","city":"Amsterdam","postal_code":"1012JS","country":"NL"},
		"customer_tax_ids":[{"type":"eu_vat","value":"BAD"},{"type":"eu_vat","value":"NL123456789B01"}],
		"seller_profile":{"legal_name":"Seller GmbH","street":"Str 1","city":"Berlin","postal_code":"10115","country":"DE","seller_vat_id":"DE123456789","contact_name":"Max","contact_email":"max@seller.de","contact_phone":"+49301234"},
		"metadata":{"zh_buyer_ref":"PO-1"},
		"lines":{"data":[{"id":"il_1","description":"SaaS","amount":10000,"quantity":1}]}
	}`))
	if err != nil {
		t.Fatalf("CheckJSON failed: %v", err)
	}
	for _, f := range rep.Findings {
		if f.RuleID == "BR-AE-02" || f.RuleID == "BT-48" {
			t.Fatalf("expected valid second EU VAT ID to satisfy BT-48/BR-AE-02, got finding: %+v", f)
		}
	}

	// 2. resolveInvoiceDefaultRateBps returns 0 when netBase == 0 (never hardcoded 1900).
	tax100 := int64(100)
	if r := resolveInvoiceDefaultRateBps(&StripeInvoice{Tax: &tax100}, standardVATRatesBps, nil); r != 0 {
		t.Fatalf("expected 0 default rate when netBase==0, got %d", r)
	}
}
