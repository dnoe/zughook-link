package scrub

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/dnoe/zughook-link/internal/lint"
)

func TestScrubCorpusLeakProofAndLintCompatible(t *testing.T) {
	files, err := filepath.Glob("../../testdata/*.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 10 {
		t.Fatalf("expected >= 10 testdata fixtures, found %d", len(files))
	}

	for _, f := range files {
		base := filepath.Base(f)
		if base == "rules_conformance.json" {
			continue
		}
		t.Run(base, func(t *testing.T) {
			raw, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			var orig lint.StripeInvoice
			if err := json.Unmarshal(raw, &orig); err != nil {
				t.Fatal(err)
			}
			origReport, err := lint.CheckJSON(raw)
			if err != nil {
				t.Fatal(err)
			}

			scrubbed, err := ScrubJSON(raw)
			if err != nil {
				t.Fatal(err)
			}
			scrubbed2, err := ScrubJSON(raw)
			if err != nil || string(scrubbed) != string(scrubbed2) {
				t.Fatalf("scrub must be deterministic: err=%v", err)
			}

			var out lint.StripeInvoice
			if err := json.Unmarshal(scrubbed, &out); err != nil {
				t.Fatalf("scrubbed output is not valid JSON: %v", err)
			}

			// Every numeric monetary amount and timestamp must match byte-for-byte semantically.
			if out.Total != orig.Total || (orig.Subtotal == nil) != (out.Subtotal == nil) || (orig.Subtotal != nil && *orig.Subtotal != *out.Subtotal) || out.Created != orig.Created || out.PeriodEnd != orig.PeriodEnd {
				var origSub, outSub int64
				if orig.Subtotal != nil {
					origSub = *orig.Subtotal
				}
				if out.Subtotal != nil {
					outSub = *out.Subtotal
				}
				t.Fatalf("monetary/timestamp drift after scrub: orig=(%d,%d,%d,%d) out=(%d,%d,%d,%d)",
					orig.Total, origSub, orig.Created, orig.PeriodEnd,
					out.Total, outSub, out.Created, out.PeriodEnd)
			}
			if (orig.Tax == nil) != (out.Tax == nil) || (orig.Tax != nil && *orig.Tax != *out.Tax) {
				t.Fatalf("tax field altered during scrub")
			}
			if len(out.Lines.Data) != len(orig.Lines.Data) {
				t.Fatalf("line count changed after scrub")
			}
			for i := range orig.Lines.Data {
				if out.Lines.Data[i].Amount != orig.Lines.Data[i].Amount || out.Lines.Data[i].Quantity != orig.Lines.Data[i].Quantity {
					t.Fatalf("line %d amount/qty changed after scrub", i)
				}
			}

			// Zero original PII strings should remain in the scrubbed JSON payload.
			outStr := string(scrubbed)
			var piiCanaries []string
			for _, v := range []string{orig.ID, orig.CustomerName, orig.CustomerEmail, orig.CustomerPhone} {
				if len(v) >= 3 {
					piiCanaries = append(piiCanaries, v)
				}
			}
			if orig.CustomerAddress != nil {
				for _, v := range []string{orig.CustomerAddress.Line1, orig.CustomerAddress.Line2, orig.CustomerAddress.City, orig.CustomerAddress.PostalCode} {
					if len(v) >= 3 && v != "Berlin" && v != "10115" {
						piiCanaries = append(piiCanaries, v)
					}
				}
			}
			if orig.SellerProfile != nil {
				for _, v := range []string{orig.SellerProfile.LegalName, orig.SellerProfile.ContactName, orig.SellerProfile.Email, orig.SellerProfile.IBAN} {
					if len(v) >= 3 && v != "DE89370400440532013000" {
						piiCanaries = append(piiCanaries, v)
					}
				}
			}
			for _, tid := range orig.CustomerTaxIDs {
				if len(tid.Value) >= 4 {
					piiCanaries = append(piiCanaries, tid.Value)
				}
			}
			for _, needle := range piiCanaries {
				if strings.Contains(outStr, needle) {
					t.Errorf("PII canary %q leaked in scrubbed %s", needle, base)
				}
			}

			// Scrub -> Lint Compatibility: ready invoices stay ready after scrubbing!
			if origReport.Ready {
				scrubReport, err := lint.CheckJSON(scrubbed)
				if err != nil {
					t.Fatal(err)
				}
				if !scrubReport.Ready {
					t.Errorf("ready fixture %s became blocked after ScrubJSON: findings=%+v", base, scrubReport.Findings)
				}
			}
		})
	}
}

func TestScrubAdversarialUnicodeDeepNestingAndLargeInvoice(t *testing.T) {
	// Nested maps (12 levels), Unicode names/cities, and string slices containing Stripe IDs/emails.
	raw := []byte(`{
		"id": "in_unicode_1",
		"customer_name": "Müller & Söhne Vermögensverwaltung GmbH",
		"customer_email": "büro@müller-söhne.de",
		"customer_address": {"line1": "Königsallee 42", "city": "München", "postal_code": "80331", "country": "DE"},
		"seller_profile": {
			"legal_name": "Bäckerei Süd GmbH",
			"street": "Marienplatz 8",
			"seller_contact_name": "Jürgen Weiß",
			"seller_email": "kontakt@baeckerei-sued.de",
			"seller_iban": "DE44500105175407324931",
			"seller_vat_id": "DE999888777",
			"seller_tax_number": "143/123/45678"
		},
		"related_ids": ["cus_ArrayLeak1", "sub_ArrayLeak2", "audit@secret-array.de"],
		"deep": {"a":{"b":{"c":{"d":{"e":{"f":{"g":{"h":{"i":{"j":{"customer_email":"deep@secret.de","token":"pi_DeepToken"}}}}}}}}}}}
	}`)

	out, err := ScrubJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	canaries := []string{
		"in_unicode_1", "Müller & Söhne", "büro@müller-söhne.de", "Königsallee 42", "München",
		"Bäckerei Süd", "Marienplatz 8", "Jürgen Weiß", "kontakt@baeckerei-sued.de",
		"DE44500105175407324931", "DE999888777", "143/123/45678",
		"cus_ArrayLeak1", "sub_ArrayLeak2", "audit@secret-array.de",
		"deep@secret.de", "pi_DeepToken",
	}
	for _, c := range canaries {
		if strings.Contains(s, c) {
			t.Errorf("canary %q survived scrub:\n%s", c, s)
		}
	}

	// Large 250-line invoice preserves all 250 cent amounts.
	var lb strings.Builder
	lb.WriteString(`{"id":"in_large","total":1250000,"lines":{"data":[`)
	for i := 0; i < 250; i++ {
		if i > 0 {
			lb.WriteByte(',')
		}
		fmt.Fprintf(&lb, `{"id":"il_secret_%d","amount":%d,"quantity":1}`, i, 5000+i)
	}
	lb.WriteString(`]}}`)
	largeOut, err := ScrubJSON([]byte(lb.String()))
	if err != nil {
		t.Fatal(err)
	}
	var parsed lint.StripeInvoice
	if err := json.Unmarshal(largeOut, &parsed); err != nil {
		t.Fatal(err)
	}
	if len(parsed.Lines.Data) != 250 || parsed.Lines.Data[249].Amount != 5249 {
		t.Fatalf("250-line preservation failed")
	}
	if strings.Contains(string(largeOut), "il_secret_") {
		t.Fatalf("line IDs leaked in 250-line scrub")
	}
}

func TestScrubConcurrentRace(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/stripe_ready_b2b_de_19.json")
	if err != nil {
		t.Fatal(err)
	}
	expected, err := ScrubJSON(raw)
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for g := 0; g < 32; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				got, err := ScrubJSON(raw)
				if err != nil {
					t.Errorf("concurrent ScrubJSON error: %v", err)
					return
				}
				if string(got) != string(expected) {
					t.Errorf("concurrent non-deterministic ScrubJSON output")
					return
				}
			}
		}()
	}
	wg.Wait()
}

func BenchmarkScrubJSON_Small(b *testing.B) {
	raw, err := os.ReadFile("../../testdata/stripe_ready_b2b_de_19.json")
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ScrubJSON(raw); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkScrubJSON_100Lines(b *testing.B) {
	var lb strings.Builder
	lb.WriteString(`{"id":"in_b","customer":"cus_b","customer_name":"Bench AG","lines":{"data":[`)
	for i := 0; i < 100; i++ {
		if i > 0 {
			lb.WriteByte(',')
		}
		fmt.Fprintf(&lb, `{"id":"il_%d","amount":4900,"quantity":1}`, i)
	}
	lb.WriteString(`]}}`)
	raw := []byte(lb.String())

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ScrubJSON(raw); err != nil {
			b.Fatal(err)
		}
	}
}
