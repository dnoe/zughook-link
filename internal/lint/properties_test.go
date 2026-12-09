package lint

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
)

func TestFixtureCorpusMatrix(t *testing.T) {
	expected := map[string]struct {
		ready bool
		rules []string
	}{
		"stripe_br_co_15_drift.json":                   {ready: true, rules: []string{"BR-CO-15", "BR-DE-2"}},
		"stripe_missing_leitweg_contact.json":          {ready: false, rules: []string{"BR-DE-15", "BR-DE-2", "BR-DE-21", "BR-10-POST"}},
		"stripe_proration_broken.json":                 {ready: false, rules: []string{"BG-26", "BR-27", "BR-DE-15", "BR-DE-2"}},
		"stripe_ready_b2b_de_19.json":                  {ready: true, rules: nil},
		"stripe_ready_b2g_leitweg_alnum.json":          {ready: true, rules: nil},
		"stripe_ready_eu_reverse_charge_fr.json":       {ready: true, rules: nil},
		"stripe_broken_eu_reverse_charge_no_vat.json":  {ready: false, rules: []string{"BR-AE-02"}},
		"stripe_ready_non_eu_export_us.json":           {ready: true, rules: nil},
		"stripe_ready_paid_card_settlement.json":       {ready: true, rules: nil},
		"stripe_ready_expanded_customer.json":          {ready: true, rules: nil},
		"stripe_ready_mixed_vat_19_and_7.json":         {ready: true, rules: nil},
		"stripe_broken_kitchen_sink.json":              {ready: false, rules: []string{"BR-01", "BR-02", "BR-05", "BR-DE-15", "BR-DE-1", "BR-DE-2", "BR-DE-21", "BR-08", "BR-10", "BR-10-POST", "BR-16", "BT-72", "BT-48"}},
		"stripe_real_legacy_unexpanded_taxrate.json":   {ready: true, rules: []string{"BR-DE-2"}},
		"stripe_real_basil_2025_03_31.json":            {ready: true, rules: []string{"BR-DE-2"}},
		"stripe_customer_metadata_only.json":           {ready: false, rules: []string{"BR-DE-15", "BR-DE-2"}},
	}

	rawFiles, err := filepath.Glob("../../testdata/*.json")
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	for _, f := range rawFiles {
		if filepath.Base(f) != "rules_conformance.json" {
			files = append(files, f)
		}
	}
	if len(files) != len(expected) {
		t.Fatalf("fixture corpus mismatch: found %d files on disk, want %d in matrix", len(files), len(expected))
	}

	for _, f := range files {
		base := filepath.Base(f)
		spec, ok := expected[base]
		if !ok {
			t.Fatalf("unexpected untracked fixture %s in testdata/", base)
		}
		t.Run(base, func(t *testing.T) {
			raw, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			rep, err := CheckJSON(raw)
			if err != nil {
				t.Fatal(err)
			}
			if rep.ChecksRun != 14 {
				t.Errorf("ChecksRun = %d, want 14", rep.ChecksRun)
			}
			if rep.Ready != spec.ready {
				t.Errorf("Ready = %v, want %v (findings=%+v)", rep.Ready, spec.ready, rep.Findings)
			}
			if rep.ErrorCount+rep.WarningCount != len(rep.Findings) {
				t.Errorf("ErrorCount(%d) + WarningCount(%d) != len(Findings)(%d)", rep.ErrorCount, rep.WarningCount, len(rep.Findings))
			}
			if rep.Ready != (rep.ErrorCount == 0) {
				t.Errorf("Ready=%v disagrees with ErrorCount=%d", rep.Ready, rep.ErrorCount)
			}

			gotRules := map[string]bool{}
			for _, fd := range rep.Findings {
				gotRules[fd.RuleID] = true
			}
			for _, wantRule := range spec.rules {
				if !gotRules[wantRule] {
					t.Errorf("missing expected rule %s; got rules=%v", wantRule, gotRules)
				}
			}
			if len(spec.rules) == 0 && len(rep.Findings) != 0 {
				t.Errorf("expected zero findings, got %+v", rep.Findings)
			}
		})
	}
}

func TestLeitwegMod97MathematicalProperties(t *testing.T) {
	const alnum = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	var generated []string

	// Generate 200 diverse valid numeric and alphanumeric Leitweg-IDs across bounds (2..12 grob, 1..30 fein).
	for i := 0; i < 200; i++ {
		grobLen := 2 + (i % 11) // 2..12
		feinLen := 1 + (i % 30) // 1..30
		var gb strings.Builder
		for j := 0; j < grobLen; j++ {
			gb.WriteByte(byte('0' + ((i + j) % 10)))
		}
		var fb strings.Builder
		for j := 0; j < feinLen; j++ {
			if i%3 == 0 && j%2 == 1 {
				fb.WriteByte(alnum[10+((i+j)%26)])
			} else {
				fb.WriteByte(alnum[(i*7+j)%len(alnum)])
			}
		}
		id := makeLeitweg(gb.String(), fb.String())
		generated = append(generated, id)
	}

	for _, id := range generated {
		if err := ValidateLeitwegID(id); err != nil {
			t.Fatalf("generated Leitweg-ID %q failed validation: %v", id, err)
		}
		if err := ValidateLeitwegID(strings.ToLower(id)); err != nil {
			t.Fatalf("lowercase Leitweg-ID %q failed validation: %v", id, err)
		}
	}

	// Property 1: single-character equal-width mutation (digit->digit or letter->letter) MUST be detected by Mod 97-10.
	sample := generated[:30]
	for _, id := range sample {
		buf := []byte(id)
		for pos := 0; pos < len(buf); pos++ {
			orig := buf[pos]
			if orig == '-' {
				continue
			}
			var cands []byte
			if orig >= '0' && orig <= '9' {
				cands = []byte{'0', '1', '5', '9'}
			} else {
				cands = []byte{'A', 'B', 'M', 'Z'}
			}
			for _, cand := range cands {
				if cand == orig {
					continue
				}
				buf[pos] = cand
				if err := ValidateLeitwegID(string(buf)); err == nil {
					t.Fatalf("Mod 97-10 collision on same-class single char edit of %q -> %q at pos %d", id, string(buf), pos)
				}
			}
			buf[pos] = orig
		}
	}

	// Property 2: adjacent transposition of distinct digits/chars is rejected by Mod 97-10.
	for _, id := range sample {
		clean := strings.ReplaceAll(id, "-", "")
		parts := strings.Split(id, "-")
		grobLen := len(parts[0])
		feinLen := len(parts[1])
		for pos := 0; pos+1 < len(clean); pos++ {
			// Adjacent digits/letters within Mod97 stream are weighted 10x vs 1x (except A->0 adjacency where decimal expansion differs; test digits reliably).
			a, b := clean[pos], clean[pos+1]
			if a == b || a < '0' || a > '9' || b < '0' || b > '9' {
				continue
			}
			mut := []byte(clean)
			mut[pos], mut[pos+1] = mut[pos+1], mut[pos]
			mutStr := string(mut)
			rebuilt := fmt.Sprintf("%s-%s-%s", mutStr[:grobLen], mutStr[grobLen:grobLen+feinLen], mutStr[grobLen+feinLen:])
			if err := ValidateLeitwegID(rebuilt); err == nil {
				t.Fatalf("adjacent transposition %q -> %q unexpectedly validated", id, rebuilt)
			}
		}
	}
}

func TestEUReverseChargeCountryMatrix(t *testing.T) {
	euList := make([]string, 0, len(euCountries))
	for cc := range euCountries {
		euList = append(euList, cc)
	}
	sort.Strings(euList)

	// Every EU country other than seller ("DE") with 0 tax, total > 0, no VAT ID MUST trigger BR-AE-02.
	for _, buyerCC := range euList {
		inv := cleanInvoice()
		inv.Tax = i64(0)
		inv.TotalTaxAmounts = nil
		inv.CustomerAddress.Country = buyerCC
		rep := CheckInvoice(inv)
		if buyerCC == "DE" {
			if hasRule(rep, "BR-AE-02") {
				t.Errorf("domestic DE zero-tax should not require cross-border reverse charge")
			}
		} else if !hasRule(rep, "BR-AE-02") {
			t.Errorf("expected BR-AE-02 for cross-border DE->%s 0-VAT without buyer VAT ID", buyerCC)
		}
	}

	// Non-EU destinations must NOT trigger BR-AE-02 even with 0 tax and no VAT ID.
	for _, nonEU := range []string{"US", "GB", "CH", "NO", "JP", "CA", "AU"} {
		inv := cleanInvoice()
		inv.Tax = i64(0)
		inv.TotalTaxAmounts = nil
		inv.CustomerAddress.Country = nonEU
		rep := CheckInvoice(inv)
		if hasRule(rep, "BR-AE-02") {
			t.Errorf("non-EU export %s should not trigger BR-AE-02", nonEU)
		}
	}
}

func TestDetectRoundingDriftSweep(t *testing.T) {
	rates := []int64{700, 1900, 2000}
	discounts := []int64{0, 10, 15}
	for _, rate := range rates {
		for seats := int64(1); seats <= 5; seats++ {
			for unit := int64(100); unit <= 9900; unit += 400 {
				for _, discPct := range discounts {
					gross := seats * unit
					disc := roundDivHalfUp(gross*discPct, 100)
					total := gross - disc
					stripeTax := roundDivHalfUp(total*rate, 10000+rate)

					lines := make([]InvoiceLine, seats)
					for i := range lines {
						lines[i] = InvoiceLine{
							ID:        fmt.Sprintf("l_%d", i),
							Amount:    unit,
							Quantity:  1,
							Price:     &Price{UnitAmount: unit, TaxBehavior: "inclusive"},
							TaxRates:  []TaxRate{{Percentage: float64(rate) / 100}},
						}
					}
					inv := &StripeInvoice{
						Total:           total,
						Tax:             &stripeTax,
						TotalTaxAmounts: []TaxAmount{{Amount: stripeTax, Inclusive: true, TaxRate: TaxRateRef{Expanded: &TaxRate{Percentage: float64(rate) / 100}}}},
						Lines:           LinesWrapper{Data: lines},
					}
					if disc > 0 {
						inv.TotalDiscountAmounts = []DiscountAmount{{Amount: disc}}
					}
					drift := detectRoundingDrift(inv)
					// Invariant: drift must always be bounded reasonably when line math matches gross +/- a few cents.
					if drift < -10 || drift > 10 {
						t.Fatalf("extreme drift %d for rate=%d seats=%d unit=%d disc=%d", drift, rate, seats, unit, disc)
					}
				}
			}
		}
	}
}

func TestCheckJSONConcurrentRace(t *testing.T) {
	files, err := filepath.Glob("../../testdata/*.json")
	if err != nil {
		t.Fatal(err)
	}
	payloads := make([][]byte, 0, len(files))
	for _, f := range files {
		if filepath.Base(f) == "rules_conformance.json" {
			continue
		}
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		payloads = append(payloads, raw)
	}

	var wg sync.WaitGroup
	for g := 0; g < 32; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				raw := payloads[(id+i)%len(payloads)]
				rep, err := CheckJSON(raw)
				if err != nil {
					t.Errorf("concurrent CheckJSON failed: %v", err)
					return
				}
				if rep.ChecksRun != 14 {
					t.Errorf("expected ChecksRun=14, got %d", rep.ChecksRun)
					return
				}
			}
		}(g)
	}
	wg.Wait()
}

func BenchmarkValidateLeitwegID(b *testing.B) {
	for i := 0; i < b.N; i++ {
		if err := ValidateLeitwegID("04011000-AB12-08"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCheckJSON_Small(b *testing.B) {
	raw, err := os.ReadFile("../../testdata/stripe_ready_b2b_de_19.json")
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := CheckJSON(raw); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCheckJSON_100Lines(b *testing.B) {
	var lb strings.Builder
	lb.WriteString(`{"id":"in_bench","number":"INV-B","currency":"eur","created":1775001600,"period_end":1777593600,"paid":true,"total":490000,"metadata":{"zh_buyer_ref":"04011000-1234512345-06"},"customer_name":"Bench GmbH","customer_email":"ap@bench.de","customer_address":{"line1":"Str 1","city":"Berlin","postal_code":"10115","country":"DE"},"lines":{"data":[`)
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
		if _, err := CheckJSON(raw); err != nil {
			b.Fatal(err)
		}
	}
}
