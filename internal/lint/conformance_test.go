package lint

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"reflect"
	"sort"
	"testing"
)

const expectedConformanceSHA256 = "fa02bf4870aaf9c235f8c630146c568135342d450f10b432d2ea83c366aa6923"

type conformanceCase struct {
	Name               string          `json:"name"`
	Invoice            json.RawMessage `json:"invoice"`
	ExpectedErrorRules []string        `json:"expected_error_rules"`
	ExpectedAllRules   []string        `json:"expected_all_rules"`
}

func TestRulesConformanceSuite(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/rules_conformance.json")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	if got := hex.EncodeToString(sum[:]); got != expectedConformanceSHA256 {
		t.Fatalf("rules_conformance.json sha256=%s, want %s (keep conformance file synced across repos)", got, expectedConformanceSHA256)
	}
	var cases []conformanceCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			rep, err := CheckJSON(tc.Invoice)
			if err != nil {
				t.Fatalf("CheckJSON failed: %v", err)
			}
			errSet := map[string]bool{}
			allSet := map[string]bool{}
			for _, f := range rep.Findings {
				if f.Severity == SeverityWarning && f.RuleID == "BR-DE-2" {
					// Nil seller_profile warning in lint is expected when no seller_profile is embedded.
					continue
				}
				allSet[f.RuleID] = true
				if f.Severity == SeverityError {
					errSet[f.RuleID] = true
				}
			}
			gotErrs := sortedKeys(errSet)
			gotAll := sortedKeys(allSet)
			sort.Strings(tc.ExpectedErrorRules)
			sort.Strings(tc.ExpectedAllRules)
			if !reflect.DeepEqual(gotErrs, emptyToNil(tc.ExpectedErrorRules)) {
				t.Errorf("error rules mismatch: got %v want %v (findings=%+v)", gotErrs, tc.ExpectedErrorRules, rep.Findings)
			}
			if !reflect.DeepEqual(gotAll, emptyToNil(tc.ExpectedAllRules)) {
				t.Errorf("all rules mismatch: got %v want %v (findings=%+v)", gotAll, tc.ExpectedAllRules, rep.Findings)
			}
		})
	}
}

func sortedKeys(m map[string]bool) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func emptyToNil(s []string) []string {
	if len(s) == 0 {
		return nil
	}
	return s
}
