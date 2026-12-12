package scrub

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestScrubJSONPreservesAmountsAndRedactsPII(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/stripe_proration_broken.json")
	if err != nil {
		t.Fatal(err)
	}
	out, err := ScrubJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	outStr := string(out)

	forbidden := []string{
		"Nordwerk Logistics AG",
		"invoices@nordwerk-ag.de",
		"Am Sandtorkai 77",
		"Hamburg",
		"20457",
		"DE314159265",
		"cus_ProrationCorp88",
		"in_1QProrationBroken02",
	}
	for _, pii := range forbidden {
		if strings.Contains(outStr, pii) {
			t.Errorf("scrubbed output still contains PII %q", pii)
		}
	}

	var parsed map[string]any
	if err := json.Unmarshal(out, &parsed); err != nil {
		t.Fatal(err)
	}
	if got := parsed["total"]; got != float64(2916) {
		t.Errorf("total cent amount changed: got %v want 2916", got)
	}
	if got := parsed["subtotal"]; got != float64(2450) {
		t.Errorf("subtotal cent amount changed: got %v want 2450", got)
	}
	if got := parsed["tax"]; got != float64(466) {
		t.Errorf("tax cent amount changed: got %v want 466", got)
	}
	addr := parsed["customer_address"].(map[string]any)
	if addr["country"] != "DE" {
		t.Errorf("country should be preserved, got %v", addr["country"])
	}

	// Deterministic across runs.
	out2, err := ScrubJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != string(out2) {
		t.Errorf("scrubbing must be deterministic")
	}
}

func TestScrubAllFieldTypesAndHelpers(t *testing.T) {
	if _, err := ScrubJSON([]byte(`{bad json`)); err == nil {
		t.Fatalf("expected error on invalid JSON")
	}

	input := `{
		"id": "in_real_1",
		"customer": "cus_real_2",
		"subscription": "sub_real_3",
		"payment_intent": "pi_real_4",
		"charge": "ch_real_5",
		"customer_name": "Acme Real GmbH",
		"customer_email": "real@acme.de",
		"customer_phone": "+49 89 5551234",
		"account_name": "",
		"recipient_name": "Max Real",
		"invoice_pdf": "https://pay.stripe.com/secret-pdf",
		"hosted_invoice_url": "https://invoice.stripe.com/secret-url",
		"contact_note": "reach ceo@secret-corp.de today",
		"plain_label": "Monthly SaaS Seat",
		"paid": true,
		"total": 4900,
		"metadata": {
			"zh_buyer_ref": "991-12345-67",
			"zh_vat_id": "fr 9988776655",
			"internal_deal_id": "deal-9876",
			"empty_key": ""
		},
		"custom_fields": [
			{"name": "VAT", "value": "DE987654321"},
			{"name": "Leitweg", "value": "04011000-9999999999-12"},
			{"name": "PO", "value": "ORDER-42"}
		],
		"customer_address": {
			"line1": "Secret Street 9",
			"line2": "Suite 400",
			"city": "Munich",
			"postal_code": "80331",
			"state": "BY",
			"country": "DE"
		},
		"customer_tax_ids": [
			{"type": "eu_vat", "value": "AT987654321"},
			{"type": "other", "value": "123456"}
		],
		"seller_profile": {
			"seller_contact_name": "Anna Seller",
			"seller_email": "anna@vendor.de",
			"seller_phone": "+49 30 777777"
		},
		"lines": {
			"data": [
				{
					"id": "il_line1",
					"subscription_item": "si_item1",
					"price": {"id": "price_p1", "product": "prod_x1", "unit_amount": 4900},
					"tax_rates": [{"id": "txr_t1", "percentage": 19}],
					"discounts": [{"id": "di_d1"}]
				}
			]
		},
		"nested_matrix": [[{"customer": "cus_nested", "note": "keep-me"}]]
	}`

	out, err := ScrubJSON([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)

	mustNotContain := []string{
		"in_real_1", "cus_real_2", "sub_real_3", "pi_real_4", "ch_real_5",
		"il_line1", "si_item1", "price_p1", "prod_x1", "txr_t1", "di_d1",
		"cus_nested",
		"Acme Real GmbH", "real@acme.de", "+49 89 5551234", "Max Real",
		"https://pay.stripe.com/secret-pdf", "https://invoice.stripe.com/secret-url",
		"ceo@secret-corp.de", "991-12345-67", "fr 9988776655", "deal-9876",
		"DE987654321", "04011000-9999999999-12",
		"Secret Street 9", "Suite 400", "Munich", "80331", "BY",
		"AT987654321", "Anna Seller", "anna@vendor.de", "+49 30 777777",
	}
	for _, needle := range mustNotContain {
		if strings.Contains(s, needle) {
			t.Errorf("expected %q to be scrubbed, got:\n%s", needle, s)
		}
	}

	var doc map[string]any
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["plain_label"] != "Monthly SaaS Seat" {
		t.Errorf("unexpected plain_label: %v", doc["plain_label"])
	}
	cf := doc["custom_fields"].([]any)
	if cf[2].(map[string]any)["value"] != "PO-SCRUBBED-01" {
		t.Errorf("expected PO-SCRUBBED-01, got %v", cf[2])
	}
	meta := doc["metadata"].(map[string]any)
	if meta["zh_vat_id"] != "FR123456789" {
		t.Errorf("expected FR123456789, got %v", meta["zh_vat_id"])
	}
	if meta["zh_buyer_ref"] != "04011000-1234512345-06" {
		t.Errorf("expected deterministic Leitweg placeholder, got %v", meta["zh_buyer_ref"])
	}
	if !strings.HasPrefix(meta["internal_deal_id"].(string), "redacted_") {
		t.Errorf("expected redacted_* prefix, got %v", meta["internal_deal_id"])
	}
	if meta["empty_key"] != "" || doc["account_name"] != "" {
		t.Errorf("expected empty strings preserved")
	}

	tids := doc["customer_tax_ids"].([]any)
	if tids[0].(map[string]any)["value"] != "AT123456789" {
		t.Errorf("expected AT123456789 masked VAT, got %v", tids[0])
	}
	if tids[1].(map[string]any)["value"] != "REG-SCRUBBED-01" {
		t.Errorf("expected REG-SCRUBBED-01 for non-EU tax_id, got %v", tids[1])
	}
}

func TestScrubExpandedTaxIDsMetadataAndTwoPartLeitweg(t *testing.T) {
	input := `{
		"id": "in_real_meta",
		"metadata": {
			"zh_buyer_ref": "PO-SECRET-2026",
			"zh_fx_rate": "1.0850",
			"zh_fx_source": "ECB eurofxref",
			"zh_tax_category": "AE",
			"zh_exemption_reason": "Reverse charge",
			"zh_debited_iban": "DE44500105175407324931",
			"secret_note": "private-deal-99"
		},
		"custom_fields": [
			{"name": "Leitweg-ID", "value": "04011000-45"},
			{"name": "PO", "value": "INTERNAL-PO-77"}
		],
		"customer": {
			"id": "cus_exp_1",
			"name": "Wien GmbH",
			"tax_ids": {
				"object": "list",
				"data": [
					{"type": "eu_vat", "value": "ATU12345675"},
					{"type": "eu_vat", "value": "ESB12345674"},
					{"type": "ch_vat", "value": "CHE123456789MWST"},
					{"type": "eu_vat", "value": "FRK7123456789"},
					{"type": "us_ein", "value": "94-3321980"}
				]
			}
		}
	}`
	out, err := ScrubJSON([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, leak := range []string{"PO-SECRET-2026", "DE44500105175407324931", "private-deal-99", "04011000-45", "INTERNAL-PO-77", "ATU12345675", "ESB12345674", "CHE123456789MWST", "FRK7123456789", "94-3321980"} {
		if strings.Contains(s, leak) {
			t.Fatalf("leaked %q in scrubbed JSON:\n%s", leak, s)
		}
	}
	var doc map[string]any
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	meta := doc["metadata"].(map[string]any)
	if meta["zh_fx_rate"] != "1.0850" || meta["zh_fx_source"] != "ECB eurofxref" || meta["zh_tax_category"] != "AE" || meta["zh_exemption_reason"] != "Reverse charge" {
		t.Fatalf("protocol metadata corrupted: %+v", meta)
	}
	if meta["zh_buyer_ref"] != "PO-SCRUBBED-01" {
		t.Fatalf("expected PO-SCRUBBED-01 for non-Leitweg zh_buyer_ref, got %v", meta["zh_buyer_ref"])
	}
	tids := doc["customer"].(map[string]any)["tax_ids"].(map[string]any)["data"].([]any)
	want := []string{"AT123456789", "ES123456789", "CH123456789", "FR123456789", "REG-SCRUBBED-01"}
	for i, w := range want {
		if got := tids[i].(map[string]any)["value"]; got != w {
			t.Fatalf("tax_id[%d] = %v, want %q", i, got, w)
		}
	}
}
