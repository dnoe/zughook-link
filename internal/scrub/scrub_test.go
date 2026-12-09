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
