package e2e

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Manifest lists the golden protocol conformance test cases and invariants.
type Manifest struct {
	Version     string     `json:"version"`
	Description string     `json:"description"`
	Cases       []TestCase `json:"cases"`
}

// TestCase defines a single golden input -> expected KoSIT verdict & XML case.
type TestCase struct {
	ID                  string   `json:"id"`
	Description         string   `json:"description"`
	InputFile           string   `json:"input_file"`
	PrimaryProfile      string   `json:"primary_profile"`
	Profiles            []string `json:"profiles"`
	RenderPDF           bool     `json:"render_pdf,omitempty"`
	DynamicGolden       bool     `json:"dynamic_golden,omitempty"`
	ExpectedKoSITStatus string   `json:"expected_kosit_status"`
	ExpectedAcceptable  bool     `json:"expected_acceptable"`
	ExpectedErrorRules  []string `json:"expected_error_rules,omitempty"`
	ExpectedCLIExit     int      `json:"expected_cli_exit"`
	XMLContains         []string `json:"xml_contains,omitempty"`
	XMLNotContains      []string `json:"xml_not_contains,omitempty"`
}

// ProfilesForMode returns the list of profiles to execute in "quick" or "full" mode.
func (tc TestCase) ProfilesForMode(mode string) []string {
	if strings.EqualFold(mode, "full") && len(tc.Profiles) > 0 {
		return tc.Profiles
	}
	if tc.PrimaryProfile != "" {
		return []string{tc.PrimaryProfile}
	}
	if len(tc.Profiles) > 0 {
		return []string{tc.Profiles[0]}
	}
	return []string{"xrechnung-3.0"}
}

// LoadManifest reads and parses a golden manifest JSON file.
func LoadManifest(path string) (*Manifest, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read manifest: %w", err)
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("parse manifest: %w", err)
	}
	if len(m.Cases) == 0 {
		return nil, fmt.Errorf("manifest contains 0 cases")
	}
	return &m, nil
}

// ValidateManifest checks uniqueness, input JSON validity, and committed golden XML well-formedness.
func ValidateManifest(baseDir string, m *Manifest) error {
	seen := make(map[string]bool, len(m.Cases))
	for _, tc := range m.Cases {
		if tc.ID == "" {
			return fmt.Errorf("case missing id")
		}
		if seen[tc.ID] {
			return fmt.Errorf("duplicate case id %q", tc.ID)
		}
		seen[tc.ID] = true
		if tc.InputFile == "" {
			return fmt.Errorf("case %s missing input_file", tc.ID)
		}
		inRaw, err := os.ReadFile(filepath.Join(baseDir, tc.InputFile))
		if err != nil {
			return fmt.Errorf("case %s input %s: %w", tc.ID, tc.InputFile, err)
		}
		var js any
		if err := json.Unmarshal(inRaw, &js); err != nil {
			return fmt.Errorf("case %s invalid input JSON: %w", tc.ID, err)
		}
		if tc.ExpectedAcceptable && !tc.DynamicGolden {
			for _, prof := range tc.Profiles {
				gp := GoldenPath(baseDir, tc.ID, prof)
				xmlRaw, err := os.ReadFile(gp)
				if err != nil {
					if os.IsNotExist(err) {
						continue
					}
					return fmt.Errorf("case %s golden %s: %w", tc.ID, gp, err)
				}
				var v any
				if err := xml.Unmarshal(xmlRaw, &v); err != nil {
					return fmt.Errorf("case %s invalid golden XML %s: %w", tc.ID, gp, err)
				}
			}
		}
	}
	return nil
}

// GoldenPath returns the committed expected XML path for a case ID and profile.
func GoldenPath(baseDir, caseID, profile string) string {
	return filepath.Join(baseDir, "expected", fmt.Sprintf("%s.%s.xml", caseID, profile))
}

// CanonicalizeXML normalizes line endings and trailing whitespace for deterministic golden comparisons.
func CanonicalizeXML(raw string) string {
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	norm = strings.TrimSpace(norm)
	if norm == "" {
		return ""
	}
	return norm + "\n"
}

// DiffLines produces a compact, bounded line-by-line diff for golden assertion failures.
func DiffLines(expected, actual string) string {
	expLines := strings.Split(strings.TrimSuffix(expected, "\n"), "\n")
	actLines := strings.Split(strings.TrimSuffix(actual, "\n"), "\n")
	maxLen := len(expLines)
	if len(actLines) > maxLen {
		maxLen = len(actLines)
	}
	var b strings.Builder
	diffs := 0
	for i := 0; i < maxLen; i++ {
		var el, al string
		if i < len(expLines) {
			el = expLines[i]
		}
		if i < len(actLines) {
			al = actLines[i]
		}
		if el != al {
			diffs++
			if diffs <= 12 {
				fmt.Fprintf(&b, "line %d:\n  - expected: %s\n  + actual:   %s\n", i+1, el, al)
			}
		}
	}
	if diffs > 12 {
		fmt.Fprintf(&b, "... (%d total differing lines)\n", diffs)
	}
	return b.String()
}
