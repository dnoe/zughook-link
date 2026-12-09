package e2e

import (
	"context"
	"encoding/base64"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dnoe/zughook-link/internal/lint"
	"github.com/dnoe/zughook-link/internal/scrub"
)

func goldenBaseDir() string {
	return "golden"
}

// TestGoldenManifestAndOfflineCLIParity always runs (even with ZUGHOOK_E2E_URL unset)
// to guarantee the golden manifest, inputs, committed XMLs, local linter, and local
// PII scrubber remain consistent in offline CI.
func TestGoldenManifestAndOfflineCLIParity(t *testing.T) {
	base := goldenBaseDir()
	m, err := LoadManifest(filepath.Join(base, "manifest.json"))
	if err != nil {
		t.Fatalf("LoadManifest failed: %v", err)
	}
	if err := ValidateManifest(base, m); err != nil {
		t.Fatalf("ValidateManifest failed: %v", err)
	}
	if len(m.Cases) < 20 {
		t.Fatalf("expected at least 20 golden cases, got %d", len(m.Cases))
	}

	for _, tc := range m.Cases {
		t.Run(tc.ID, func(t *testing.T) {
			inRaw, err := os.ReadFile(filepath.Join(base, tc.InputFile))
			if err != nil {
				t.Fatal(err)
			}

			rep, err := lint.CheckJSON(inRaw)
			if err != nil {
				t.Fatalf("lint.CheckJSON failed: %v", err)
			}
			gotExit := 0
			if !rep.Ready {
				gotExit = 2
			}
			if gotExit != tc.ExpectedCLIExit {
				t.Fatalf("case %s lint exit mismatch: got=%d want=%d findings=%+v", tc.ID, gotExit, tc.ExpectedCLIExit, rep.Findings)
			}
			if len(tc.ExpectedErrorRules) > 0 {
				var gotRules []string
				for _, f := range rep.Findings {
					if f.Severity == "error" {
						gotRules = append(gotRules, f.RuleID)
					}
				}
				for _, wantRule := range tc.ExpectedErrorRules {
					if !slices.Contains(gotRules, wantRule) {
						t.Fatalf("expected local lint error rule %s, got rules %v", wantRule, gotRules)
					}
				}
			}

			scrubbed, err := scrub.ScrubJSON(inRaw)
			if err != nil {
				t.Fatalf("scrub.ScrubJSON failed: %v", err)
			}
			if len(scrubbed) == 0 {
				t.Fatalf("scrub.ScrubJSON produced empty output")
			}
		})
	}
}

func requireLiveConfig(t *testing.T) Config {
	t.Helper()
	cfg := ConfigFromEnv()
	if cfg.BaseURL == "" {
		t.Skip("set ZUGHOOK_E2E_URL (e.g. https://api.zughook.dev or http://localhost:8080) to run live E2E protocol tests")
	}
	return cfg
}

func TestE2EHealthAndProfiles(t *testing.T) {
	cfg := requireLiveConfig(t)
	client := NewClient(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	hz, code, err := client.Healthz(ctx)
	if err != nil || code != http.StatusOK || !hz.OK || !hz.KoSITOK || hz.KoSITBundle == "" {
		t.Fatalf("/healthz unhealthy: code=%d err=%v body=%+v", code, err, hz)
	}

	profs, code, err := client.Profiles(ctx)
	if err != nil || code != http.StatusOK {
		t.Fatalf("/v1/profiles failed: code=%d err=%v", code, err)
	}
	byID := make(map[string]ProfileInfo, len(profs))
	for _, p := range profs {
		byID[p.ID] = p
	}
	for _, id := range []string{"zf252", "xr302", "xr302-cii", "fx109"} {
		if _, ok := byID[id]; !ok {
			t.Fatalf("/v1/profiles missing required profile %q (got keys=%v)", id, profs)
		}
	}
	if !strings.Contains(byID["xr302"].CustomizationID, "xrechnung_3.0") || byID["xr302"].Syntax != "ubl" {
		t.Fatalf("unexpected xr302 metadata: %+v", byID["xr302"])
	}
	if !byID["fx109"].FrenchSIRENMode || byID["zf252"].OutputType != "pdf" {
		t.Fatalf("unexpected PDF/Factur-X metadata: fx109=%+v zf252=%+v", byID["fx109"], byID["zf252"])
	}
}

func TestE2EAuthBoundaries(t *testing.T) {
	cfg := requireLiveConfig(t)
	client := NewClient(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	checks := []struct {
		method string
		path   string
		want   int
	}{
		{http.MethodGet, "/statusz", http.StatusForbidden},
		{http.MethodGet, "/varz", http.StatusForbidden},
		{http.MethodPost, "/v1/render", http.StatusUnauthorized},
		{http.MethodPost, "/v1/verify", http.StatusUnauthorized},
	}
	for _, chk := range checks {
		code, err := client.CheckStatus(ctx, chk.method, chk.path)
		if err != nil {
			t.Fatalf("%s %s error: %v", chk.method, chk.path, err)
		}
		if code != chk.want {
			t.Fatalf("unauthenticated %s %s returned HTTP %d, want %d", chk.method, chk.path, code, chk.want)
		}
	}
}

func TestE2EGoldenProtocolDiff(t *testing.T) {
	cfg := requireLiveConfig(t)
	client := NewClient(cfg)
	base := goldenBaseDir()
	m, err := LoadManifest(filepath.Join(base, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	for _, tc := range m.Cases {
		if cfg.Filter != "" && !strings.Contains(tc.ID, cfg.Filter) {
			continue
		}
		profilesToRun := tc.ProfilesForMode(cfg.Mode)
		// When updating golden outputs in full mode, generate every declared profile.
		if cfg.UpdateGolden && cfg.Mode == "full" {
			profilesToRun = tc.Profiles
		}
		inRaw, err := os.ReadFile(filepath.Join(base, tc.InputFile))
		if err != nil {
			t.Fatalf("%s read input: %v", tc.ID, err)
		}

		for _, prof := range profilesToRun {
			t.Run(tc.ID+"/"+prof, func(t *testing.T) {
				diff, err := client.SandboxDiff(ctx, prof, inRaw)
				if err != nil {
					t.Fatalf("SandboxDiff failed: %v", err)
				}
				if diff.KoSITAcceptable != tc.ExpectedAcceptable || diff.KoSITStatus != tc.ExpectedKoSITStatus {
					t.Fatalf("verdict mismatch: got status=%q acceptable=%v errors=%+v warnings=%+v (want status=%q acceptable=%v)",
						diff.KoSITStatus, diff.KoSITAcceptable, diff.Errors, diff.Warnings, tc.ExpectedKoSITStatus, tc.ExpectedAcceptable)
				}

				if tc.ExpectedAcceptable {
					if len(diff.Errors) != 0 || len(diff.Warnings) != 0 {
						t.Fatalf("expected 0 errors & 0 warnings on ACCEPT, got errors=%+v warnings=%+v", diff.Errors, diff.Warnings)
					}
					for _, sub := range tc.XMLContains {
						if !strings.Contains(diff.XML, sub) {
							t.Fatalf("XML missing expected substring %q", sub)
						}
					}
					for _, forbid := range tc.XMLNotContains {
						if strings.Contains(diff.XML, forbid) {
							t.Fatalf("XML leaked forbidden substring %q", forbid)
						}
					}

					if tc.DynamicGolden {
						return
					}
					canonActual := CanonicalizeXML(diff.XML)
					gp := GoldenPath(base, tc.ID, prof)
					if cfg.UpdateGolden {
						if err := os.WriteFile(gp, []byte(canonActual), 0o644); err != nil {
							t.Fatalf("write golden %s: %v", gp, err)
						}
						t.Logf("updated golden %s (%d bytes)", gp, len(canonActual))
						return
					}

					expBytes, err := os.ReadFile(gp)
					if err != nil {
						t.Fatalf("missing golden file %s (run with ZUGHOOK_E2E_UPDATE_GOLDEN=1 to generate): %v", gp, err)
					}
					canonExpected := CanonicalizeXML(string(expBytes))
					if canonActual != canonExpected {
						t.Fatalf("golden XML mismatch for %s (%s):\n%s", tc.ID, prof, DiffLines(canonExpected, canonActual))
					}
					return
				}

				// Negative case expectations.
				var gotRules []string
				for _, e := range diff.Errors {
					gotRules = append(gotRules, e.RuleID)
				}
				for _, wantRule := range tc.ExpectedErrorRules {
					if !slices.Contains(gotRules, wantRule) {
						t.Fatalf("expected REJECT rule %s, got %v (errors=%+v)", wantRule, gotRules, diff.Errors)
					}
				}
			})
		}
	}
}

func TestE2EGoldenZUGFeRDPDFA3Render(t *testing.T) {
	cfg := requireLiveConfig(t)
	client := NewClient(cfg)
	base := goldenBaseDir()
	m, err := LoadManifest(filepath.Join(base, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()

	ran := 0
	for _, tc := range m.Cases {
		if !tc.RenderPDF {
			continue
		}
		if cfg.Filter != "" && !strings.Contains(tc.ID, cfg.Filter) {
			continue
		}
		ran++
		inRaw, err := os.ReadFile(filepath.Join(base, tc.InputFile))
		if err != nil {
			t.Fatal(err)
		}
		t.Run(tc.ID+"/zugferd-2.5", func(t *testing.T) {
			rnd, err := client.SandboxRender(ctx, "zugferd-2.5", inRaw)
			if err != nil {
				t.Fatalf("SandboxRender failed: %v", err)
			}
			if !rnd.KoSITAcceptable || rnd.KoSITStatus != "ACCEPT" {
				t.Fatalf("expected ACCEPT, got status=%q acceptable=%v errors=%+v warnings=%+v", rnd.KoSITStatus, rnd.KoSITAcceptable, rnd.Errors, rnd.Warnings)
			}
			if !rnd.Watermarked {
				t.Fatalf("sandbox render MUST set watermarked=true")
			}
			if !rnd.PDFValid {
				t.Fatalf("sandbox ZUGFeRD render did not report pdf_valid=true")
			}

			pdfBytes, err := base64.StdEncoding.DecodeString(rnd.DocumentB64)
			if err != nil {
				t.Fatalf("decode document_b64: %v", err)
			}
			if len(pdfBytes) < 4096 {
				t.Fatalf("PDF unexpectedly small: %d bytes", len(pdfBytes))
			}

			rep, err := InspectPDFA3(pdfBytes)
			if err != nil {
				t.Fatalf("InspectPDFA3 failed: %v (report=%+v)", err, rep)
			}

			if CanonicalizeXML(rep.EmbeddedXML) != CanonicalizeXML(rnd.XML) {
				t.Fatalf("embedded factur-x.xml differs from response xml field:\n%s",
					DiffLines(CanonicalizeXML(rnd.XML), CanonicalizeXML(rep.EmbeddedXML)))
			}

			// Verify embedded XML matches committed zugferd-2.5 golden XML if present (or update in golden mode).
			gp := GoldenPath(base, tc.ID, "zugferd-2.5")
			if cfg.UpdateGolden {
				if err := os.WriteFile(gp, []byte(CanonicalizeXML(rep.EmbeddedXML)), 0o644); err != nil {
					t.Fatalf("write golden %s: %v", gp, err)
				}
			} else if expRaw, err := os.ReadFile(gp); err == nil {
				if CanonicalizeXML(rep.EmbeddedXML) != CanonicalizeXML(string(expRaw)) {
					t.Fatalf("embedded factur-x.xml differs from golden %s:\n%s",
						gp, DiffLines(CanonicalizeXML(string(expRaw)), CanonicalizeXML(rep.EmbeddedXML)))
				}
			}
		})
	}
	if ran == 0 && cfg.Filter == "" {
		t.Fatalf("expected at least 1 render_pdf case in manifest")
	}
}

func TestE2EAuthenticatedOptional(t *testing.T) {
	cfg := requireLiveConfig(t)
	if cfg.APIKey == "" {
		t.Skip("set ZUGHOOK_E2E_API_KEY to additionally run authenticated /v1/render and /v1/verify checks")
	}
	client := NewClient(cfg)
	base := goldenBaseDir()
	inRaw, err := os.ReadFile(filepath.Join(base, "inputs/01_standard_b2b_19_exclusive.json"))
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	rnd, err := client.LiveRender(ctx, "xrechnung-3.0", inRaw)
	if err != nil {
		t.Fatalf("LiveRender failed: %v", err)
	}
	if !rnd.KoSITAcceptable || rnd.KoSITStatus != "ACCEPT" {
		t.Fatalf("LiveRender failed KoSIT: status=%s errors=%+v", rnd.KoSITStatus, rnd.Errors)
	}

	xmlBytes, err := base64.StdEncoding.DecodeString(rnd.DocumentB64)
	if err != nil {
		t.Fatalf("decode LiveRender document_b64: %v", err)
	}
	ver, err := client.VerifyXML(ctx, xmlBytes)
	if err != nil {
		t.Fatalf("VerifyXML failed: %v", err)
	}
	if !ver.Acceptable || ver.Recommendation != "ACCEPT" || len(ver.Errors) != 0 || len(ver.Warnings) != 0 {
		t.Fatalf("VerifyXML mismatch: %+v", ver)
	}
}
