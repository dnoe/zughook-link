# End-to-End Protocol Conformance Suite

This package is a standalone, **zero-credential** end-to-end compliance test suite for `zughook.dev` and compatible EN 16931 / XRechnung 3.0.2 / ZUGFeRD 2.5.2 / Factur-X 1.09 backends.

Anyone can run it directly against live production (`https://api.zughook.dev`) or a local/pending staging instance without an API key or Stripe account.

## Quick Start

Run against live production (quick mode: primary profile per golden case + PDF/A-3 ZUGFeRD binary checks, fits inside public rate limits):

```bash
ZUGHOOK_E2E_URL=https://api.zughook.dev go test -v -count=1 ./e2e/...
```

Run the full multi-profile matrix against a local or staging instance (defaults to `full` mode on `localhost`/`127.0.0.1`):

```bash
ZUGHOOK_E2E_URL=http://localhost:8080 go test -v -count=1 ./e2e/...
```

Run the full multi-profile matrix against remote production (automatically paces requests to respect sandbox rate limits):

```bash
ZUGHOOK_E2E_URL=https://api.zughook.dev ZUGHOOK_E2E_MODE=full go test -v -timeout 5m ./e2e/...
```

Offline CI (`go test ./...` with `ZUGHOOK_E2E_URL` unset) still executes `TestGoldenManifestAndOfflineCLIParity` plus all harness unit tests — validating every golden input JSON, committed expected XML well-formedness, local CLI pre-flight lint parity, and PII scrubber behavior in `<1s`.

## Environment Variables

| Variable | Default | Purpose |
| --- | --- | --- |
| `ZUGHOOK_E2E_URL` | *(unset -> live tests skip)* | Base API URL (`https://api.zughook.dev` or `http://localhost:8080`) |
| `ZUGHOOK_E2E_WEB_URL` | `https://zughook.dev` (for prod API) or `ZUGHOOK_E2E_URL` | Base URL for `/healthz` and `/statusz` |
| `ZUGHOOK_E2E_MODE` | `quick` (remote) / `full` (localhost) | `quick` tests primary profile + PDF renders; `full` tests every profile in `manifest.json` |
| `ZUGHOOK_E2E_FILTER` | *(empty)* | Run only test cases whose ID contains this substring (e.g. `15_real_basil`) |
| `ZUGHOOK_E2E_UPDATE_GOLDEN` | `0` | Set to `1` to regenerate `e2e/golden/expected/*.xml` (only writes after KoSIT `ACCEPT` 0/0) |
| `ZUGHOOK_E2E_API_KEY` | *(optional)* | Bearer key (`zh_live_...`) to also verify authenticated `POST /v1/render` + `POST /v1/verify` |
| `ZUGHOOK_E2E_PACE_MS` | auto (`0` quick/local, paced remote full) | Override inter-request delay (ms) |

## What It Verifies

1. **`TestGoldenManifestAndOfflineCLIParity`**: Checks all 20 fixtures in [`golden/manifest.json`](golden/manifest.json) against the local CLI pre-flight rules (`lint.CheckJSON`), local PII scrubber (`scrub.ScrubJSON`), and well-formedness of all committed golden XML outputs.
2. **`TestE2EHealthAndProfiles`**: Verifies `/healthz` reports `kosit_ok: true` with active bundle `2026-08-31` and `/v1/profiles` exposes `zf252`, `xr302`, `xr302-cii`, and `fx109`.
3. **`TestE2EAuthBoundaries`**: Confirms unauthenticated `/statusz` and `/varz` fail closed (`403`) and `/v1/render` + `/v1/verify` require bearer auth (`401`).
4. **`TestE2EGoldenProtocolDiff`**: Sends all 20 golden Stripe inputs (covering 19% B2B, `BR-CO-15` inclusive coupon drift, `BG-26` seat prorations, EU reverse charge `AE`, Kleinunternehmer `E`, mixed 19%/7% line discounts, card `48` & SEPA Direct Debit `59`, US export `G` & non-EU SaaS `O`, `BT-114` cent rounding, partial/credit-balance `BT-113`/`BT-115`, real `2025-03-31.basil` + legacy payloads, sandbox seller spoofing protection, foreign currency FX `BT-6`/`BT-111`, and negative `BR-DE-15`/`BG-26` rejections) to `/v1/sandbox/diff`, verifying KoSIT verdict, zero warnings/errors, security invariants, and byte-canonical XML match against [`golden/expected/`](golden/expected).
5. **`TestE2EGoldenZUGFeRDPDFA3Render`**: Renders real `zugferd-2.5` PDFs via `/v1/sandbox/render`, confirms `watermarked: true` and `pdf_valid: true`, and inspects the raw PDF binary in pure Go (XMP `pdfaid:part=3`, Factur-X declarations, zlib-decompressed `factur-x.xml` attachment byte-equal to the JSON `xml` and golden file).
6. **`TestE2EAuthenticatedOptional`**: Runs when `ZUGHOOK_E2E_API_KEY` is provided to validate live `/v1/render` and `/v1/verify`.
