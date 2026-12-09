package lint

import (
	"os"
	"path/filepath"
	"testing"
)

func FuzzValidateLeitwegID(f *testing.F) {
	seeds := []string{
		"04011000-1234512345-06",
		"04011000-12345-03",
		"04011000-AB12-08",
		"04011000-1234512345-10",
		"",
		"bad",
		"12-A-00",
		"999999999999-ZZZZ9999-99",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, id string) {
		if err := ValidateLeitwegID(id); err == nil {
			// Any accepted ID must strictly match structure and Mod 97-10 remainder == 1.
			if err2 := ValidateLeitwegID(" " + id + " "); err2 != nil {
				t.Fatalf("whitespace-wrapped accepted ID %q failed recheck: %v", id, err2)
			}
		}
	})
}

func FuzzCheckJSON(f *testing.F) {
	if files, err := filepath.Glob("../../testdata/*.json"); err == nil {
		for _, path := range files {
			if raw, err := os.ReadFile(path); err == nil {
				f.Add(raw)
			}
		}
	}
	f.Add([]byte(`{}`))
	f.Add([]byte(`{"id":"in_1","customer":{},"lines":{"data":[{}]}}`))
	f.Add([]byte(`{"lines":null}`))
	f.Add([]byte(`{"id":"in_unexp","currency":"eur","created":1775001600,"total":11900,"total_tax_amounts":[{"amount":1900,"taxable_amount":10000,"tax_rate":"txr_19"}],"lines":{"data":[{"id":"1","amount":10000,"tax_amounts":[{"amount":1900,"taxable_amount":10000,"tax_rate":"txr_19"}]}]}}`))
	f.Add([]byte(`{"id":"in_basil","currency":"eur","created":1775001600,"status":"paid","total":4900,"total_taxes":[{"amount":782,"tax_behavior":"inclusive","taxable_amount":4118,"tax_rate_details":{"tax_rate":"txr_19"}}],"lines":{"data":[{"id":"1","amount":4900,"pricing":{"unit_amount_decimal":"4900"},"parent":{"subscription_item_details":{"proration":true}},"taxes":[{"amount":782,"tax_behavior":"inclusive","taxable_amount":4118,"tax_rate_details":{"tax_rate":"txr_19"}}]}]}}`))

	f.Fuzz(func(t *testing.T, data []byte) {
		rep, err := CheckJSON(data)
		if err != nil {
			return
		}
		if rep.ChecksRun != 14 {
			t.Fatalf("ChecksRun=%d want 14", rep.ChecksRun)
		}
		if rep.Ready != (rep.ErrorCount == 0) {
			t.Fatalf("Ready=%v ErrorCount=%d invariant violated", rep.Ready, rep.ErrorCount)
		}
		if rep.ErrorCount+rep.WarningCount != len(rep.Findings) {
			t.Fatalf("counts mismatch: err=%d warn=%d len=%d", rep.ErrorCount, rep.WarningCount, len(rep.Findings))
		}
	})
}
