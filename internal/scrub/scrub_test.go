package scrub

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/dnoe/zughook-link/internal/lint"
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
			"zh_buyer_ref": "991-12345-73",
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
		"ceo@secret-corp.de", "991-12345-73", "fr 9988776655", "deal-9876",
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

func TestScrubURLIDsCapabilityURLsAndInvalidErrorClasses(t *testing.T) {
	input := `{
		"id": "in_liveSecret99",
		"number": "RE-2026-PRIVATE-77",
		"currency": "eur",
		"created": 1775001600,
		"period_end": 1777593600,
		"paid": true,
		"total": 11900,
		"tax": 1900,
		"footer": "Confidential wire instructions",
		"memo": "Internal VIP deal",
		"statement_descriptor": "ACME PRIVATE",
		"receipt_url": "https://pay.stripe.com/receipts/payments/ch_tok_secret99/rcpt_secret",
		"hosted_voucher_url": "https://payments.stripe.com/voucher/py_secret88",
		"payment_intent": "pi_secret1",
		"charge": {
			"id": "ch_secret2",
			"receipt_url": "https://pay.stripe.com/receipts/charges/ch_secret2/secret_token",
			"payment_method": "pm_secret3",
			"payment_method_details": {
				"sepa_debit": {"mandate": "mandate_secret4", "bank_code": "37040044"},
				"card": {"id": "card_secret5"}
			}
		},
		"payments": {"url": "/v1/invoices/in_liveSecret99/payments", "data": [{"id": "inpay_secret6", "payment": {"payment_intent": "pi_secret7"}}]},
		"customer": {
			"id": "cus_liveSecret88",
			"name": "Secret GmbH",
			"email": "a@secret.de, b@secret.de",
			"phone": "no-digits",
			"tax_ids": {
				"url": "/v1/customers/cus_liveSecret88/tax_ids",
				"data": [{"id": "txi_secret8", "type": "eu_vat", "value": "UK999888777"}]
			}
		},
		"customer_name": "Secret GmbH",
		"customer_email": "a@secret.de, b@secret.de",
		"customer_phone": "no-digits",
		"customer_address": {"line1": "Geheimweg 5", "city": "Berlin", "postal_code": "10115", "country": "DE"},
		"customer_tax_ids": [{"type": "eu_vat", "value": "UK999888777"}],
		"metadata": {"zh_buyer_ref": "04011000-1234512345-99"},
		"seller_profile": {
			"legal_name": "Secret Vendor GmbH",
			"trading_name": "Secret Vendor Brand",
			"street": "Str 1",
			"address_line2": "3. OG",
			"city": "Berlin",
			"postal_code": "10115",
			"country": "DE",
			"seller_vat_id": "ZZBAD99",
			"seller_iban": "DE99370400440532013000",
			"seller_bic": "BADBIC!",
			"seller_contact_name": "Max",
			"seller_phone": "n/a",
			"seller_email": "one@vendor.de, two@vendor.de",
			"registration_id": "HRB 999999",
			"creditor_id": "DE98ZZZ01234567890"
		},
		"total_tax_amounts": [{"amount": 1900, "inclusive": false, "tax_rate": {"id": "txr_secret9", "percentage": 19}}],
		"lines": {
			"url": "/v1/invoices/in_liveSecret99/lines",
			"data": [{
				"id": "il_secret10",
				"invoice_item": "ii_secret11",
				"amount": 10000,
				"quantity": 1,
				"period": {"start": 1775001600, "end": 1777593600}
			}]
		},
		"extras": {
			"py": "py_extra1",
			"cn": "cn_extra2",
			"acct": "acct_extra3",
			"ba": "ba_extra4",
			"src": "src_extra5",
			"account_holder_name": "Secret Holder GmbH",
			"mandate": "SEPA-MANDATE-SECRET-1"
		}
	}`

	origRep, err := lint.CheckJSON([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	scrubbed, err := ScrubJSON([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	s := string(scrubbed)

	leaks := []string{
		"in_liveSecret99", "cus_liveSecret88", "RE-2026-PRIVATE-77",
		"Confidential wire instructions", "Internal VIP deal", "ACME PRIVATE",
		"rcpt_secret", "py_secret88", "pi_secret1", "ch_secret2", "secret_token",
		"pm_secret3", "mandate_secret4", "card_secret5", "inpay_secret6", "pi_secret7",
		"txi_secret8", "UK999888777", "ZZBAD99", "DE99370400440532013000",
		"Secret Vendor Brand", "3. OG", "HRB 999999", "DE98ZZZ01234567890",
		"one@vendor.de", "two@vendor.de", "a@secret.de", "b@secret.de",
		"txr_secret9", "il_secret10", "ii_secret11",
		"py_extra1", "cn_extra2", "acct_extra3", "ba_extra4", "src_extra5",
		"Secret Holder GmbH", "SEPA-MANDATE-SECRET-1", "04011000-1234512345-99",
	}
	for _, leak := range leaks {
		if strings.Contains(s, leak) {
			t.Errorf("ScrubJSON leaked %q in:\n%s", leak, s)
		}
	}

	scrubRep, err := lint.CheckJSON(scrubbed)
	if err != nil {
		t.Fatal(err)
	}
	if scrubRep.Ready {
		t.Fatalf("ScrubJSON turned invalid invoice into READY")
	}
	origRules := map[string]bool{}
	for _, f := range origRep.Findings {
		if f.Severity == lint.SeverityError {
			origRules[f.RuleID] = true
		}
	}
	scrubRules := map[string]bool{}
	for _, f := range scrubRep.Findings {
		if f.Severity == lint.SeverityError {
			scrubRules[f.RuleID] = true
		}
	}
	for rule := range origRules {
		if !scrubRules[rule] {
			t.Errorf("error rule %s lost after ScrubJSON (orig=%v scrub=%v)", rule, origRules, scrubRules)
		}
	}
	for _, wantRule := range []string{"BR-DE-15", "BR-DE-19", "BR-DE-27", "BR-DE-28", "BT-31", "BT-48", "BT-86"} {
		if !scrubRules[wantRule] {
			t.Errorf("expected error rule %s preserved after ScrubJSON, got %v", wantRule, scrubRules)
		}
	}
}
