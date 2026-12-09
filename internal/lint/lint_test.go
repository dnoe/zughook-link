package lint

import (
	"os"
	"strings"
	"testing"
)

func TestValidateLeitwegID(t *testing.T) {
	valid := []string{
		"04011000-12345-03",
		"04011000-1234512345-06",
	}
	for _, id := range valid {
		if err := ValidateLeitwegID(id); err != nil {
			t.Errorf("expected %q to be valid, got %v", id, err)
		}
	}

	invalid := []string{
		"",
		"04011000-1234512345-10", // wrong check digit
		"1-123-00",               // too short grobadresse
		"04011000-12345",         // missing check digit
	}
	for _, id := range invalid {
		if err := ValidateLeitwegID(id); err == nil {
			t.Errorf("expected %q to fail validation", id)
		}
	}
}

func TestCheckFixtures(t *testing.T) {
	t.Run("proration_broken_blocks_with_bg26_and_brde15", func(t *testing.T) {
		raw, err := os.ReadFile("../../testdata/stripe_proration_broken.json")
		if err != nil {
			t.Fatal(err)
		}
		rep, err := CheckJSON(raw)
		if err != nil {
			t.Fatal(err)
		}
		if rep.Ready {
			t.Fatalf("expected Ready=false for broken proration fixture")
		}
		var sawBG26, sawBRDE15, sawBR27 bool
		for _, f := range rep.Findings {
			switch f.RuleID {
			case "BG-26":
				sawBG26 = true
			case "BR-DE-15":
				sawBRDE15 = true
				if !strings.Contains(f.FixCommand, "stripe customers update cus_ProrationCorp88") {
					t.Errorf("expected fix command with customer id, got %q", f.FixCommand)
				}
			case "BR-27":
				sawBR27 = true
			}
		}
		if !sawBG26 || !sawBRDE15 || !sawBR27 {
			t.Fatalf("expected BG-26=%v BR-DE-15=%v BR-27=%v; findings=%+v", sawBG26, sawBRDE15, sawBR27, rep.Findings)
		}
	})

	t.Run("missing_leitweg_contact_blocks_with_brde2_brde15_brde21", func(t *testing.T) {
		raw, err := os.ReadFile("../../testdata/stripe_missing_leitweg_contact.json")
		if err != nil {
			t.Fatal(err)
		}
		rep, err := CheckJSON(raw)
		if err != nil {
			t.Fatal(err)
		}
		if rep.Ready {
			t.Fatalf("expected Ready=false")
		}
		seen := map[string]bool{}
		for _, f := range rep.Findings {
			seen[f.RuleID] = true
		}
		for _, req := range []string{"BR-DE-15", "BR-DE-2", "BR-DE-21", "BR-10-POST"} {
			if !seen[req] {
				t.Errorf("missing expected rule %s in %+v", req, rep.Findings)
			}
		}
	})

	t.Run("br_co_15_drift_flags_warning_and_is_ready", func(t *testing.T) {
		raw, err := os.ReadFile("../../testdata/stripe_br_co_15_drift.json")
		if err != nil {
			t.Fatal(err)
		}
		rep, err := CheckJSON(raw)
		if err != nil {
			t.Fatal(err)
		}
		if !rep.Ready {
			t.Fatalf("expected Ready=true (only warnings), got errors: %+v", rep.Findings)
		}
		var sawDrift bool
		for _, f := range rep.Findings {
			if f.RuleID == "BR-CO-15" {
				sawDrift = true
			}
		}
		if !sawDrift {
			t.Fatalf("expected BR-CO-15 drift warning; findings=%+v", rep.Findings)
		}
	})
}

func TestReverseChargeRequiresVAT(t *testing.T) {
	raw := []byte(`{
		"id": "in_rc1",
		"number": "INV-RC-1",
		"currency": "eur",
		"created": 1775001600,
		"period_end": 1777593600,
		"total": 10000,
		"tax": 0,
		"customer": "cus_fr1",
		"customer_name": "Paris Tech SAS",
		"customer_email": "ap@paristech.fr",
		"customer_address": {"line1": "10 Rue de Rivoli", "city": "Paris", "postal_code": "75001", "country": "FR"},
		"metadata": {"zh_buyer_ref": "PO-FR-99"},
		"lines": {"data": [{"id": "il_1", "amount": 10000, "quantity": 1}]}
	}`)
	rep, err := CheckJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Ready {
		t.Fatalf("expected Ready=false for missing EU reverse-charge VAT ID")
	}
	var sawAE bool
	for _, f := range rep.Findings {
		if f.RuleID == "BR-AE-02" {
			sawAE = true
		}
	}
	if !sawAE {
		t.Fatalf("expected BR-AE-02 finding, got %+v", rep.Findings)
	}
}
