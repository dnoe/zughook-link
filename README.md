# `zughook-link`

[![CI](https://github.com/dnoe/zughook-link/actions/workflows/ci.yml/badge.svg)](https://github.com/dnoe/zughook-link/actions/workflows/ci.yml)

Official open-source (MIT) companion CLI for **[zughook.dev](https://zughook.dev)** — the hosted Stripe-to-EN 16931 webhook service that turns `invoice.finalized` events into KoSIT-verified ZUGFeRD 2.5.2 PDF/A-3b and XRechnung 3.0.2 XML without leaving Stripe Billing.

Performs offline pre-flight EN 16931 / `BR-DE-*` linting, deterministic client-side PII scrubbing, Stripe customer metadata tagging, and preview rendering with zero CGO dependencies in a single static binary.

**[zughook.dev](https://zughook.dev)** (Interactive 3-Preset Live Diff Inspector) · **[Webhook Automation & Pricing](https://zughook.dev/start)** · **[Tenant Portal](https://zughook.dev/app)** · **[LLMs.txt](https://zughook.dev/llms.txt)**

## Installation

**1. Prebuilt binaries (macOS / Linux / Windows):**

Download the archive for your OS/arch plus `checksums.txt` from [GitHub Releases](https://github.com/dnoe/zughook-link/releases).

**2. Homebrew (macOS / Linux) or Go toolchain:**

```bash
brew install dnoe/tap/zughook-link
# or
go install github.com/dnoe/zughook-link/cmd/zughook-link@latest
```

*(The `@dnoe/zughook-link` npm wrapper in `npm/` downloads release binaries and verifies SHA-256 checksums once published to `registry.npmjs.org`.)*

Or build from source:

```bash
go build -o zughook-link ./cmd/zughook-link
```

## Subcommands

### 1. `check` — Offline EN 16931 & BR-DE Readiness Linter

Runs 14 deterministic structural and arithmetic checks against a Stripe Invoice JSON file (or fetches an invoice directly from Stripe when given `in_...` with `STRIPE_API_KEY` set).

```bash
zughook-link check testdata/stripe_proration_broken.json
zughook-link check testdata/stripe_br_co_15_drift.json --json
STRIPE_API_KEY=sk_live_... zughook-link check in_1QExample123
```

Exits `0` if ready, `2` if schema-blocking fields are missing (printing exact `stripe customers update` fix commands).

### 2. `scrub` — Deterministic Client-Side PII Redactor

Replaces customer names, emails, street lines, tax IDs, Leitweg-IDs, and Stripe IDs with deterministic format-preserving placeholders while keeping every integer cent amount, tax rate, and Unix timestamp untouched.

```bash
zughook-link scrub testdata/stripe_proration_broken.json -o scrubbed.json
```

### 3. `tag` — Propagate `BT-10` & EU VAT ID onto a Stripe Customer

Validates `Leitweg-ID` (2-part or 3-part, ISO 7064 Mod 97-10 checksum) or PO reference and optional VAT ID, then updates `customer.invoice_settings.custom_fields` and creates an `eu_vat` Customer Tax ID (`POST /v1/customers/{id}/tax_ids`) via `STRIPE_API_KEY`. Unlike `customer.metadata`, Stripe automatically snapshots `invoice_settings.custom_fields` and `tax_ids` onto every future invoice webhook (`invoice.finalized` / `invoice.paid`). *Note: invoices already finalized prior to tagging are not retroactively modified.*

```bash
STRIPE_API_KEY=sk_live_... zughook-link tag \
  --customer cus_Example123 \
  --buyer-ref 04011000-1234512345-06 \
  --vat-id DE123456789
```

### 4. `preview` — Render Official KoSIT-Validated ZUGFeRD / XRechnung / EU Mandate Output

Scrubs PII locally when `--scrub` is set and sends the invoice (supporting `--provider stripe|paddle|chargebee|shopify|xero|quickbooks`) to `https://api.zughook.dev` (override with `--api-url` or `ZUGHOOK_API_URL`) to generate `out.pdf` (ZUGFeRD 2.5.2 / Factur-X 1.09 / `factur-x-pdp` PDF/A-3b) or `out.xml` (XRechnung 3.0.2, `peppol-be`, `ksef-fa3`, `fatturapa-1.2`) plus `kosit-report.html`.

```bash
zughook-link preview testdata/stripe_br_co_15_drift.json --scrub --profile zugferd-2.5
zughook-link preview testdata/stripe_br_co_15_drift.json --scrub --profile xrechnung-3.0
zughook-link preview paddle_txn.json --provider paddle --profile peppol-be
```

Without `--api-key`, `preview` hits the rate-limited `/v1/sandbox/render` endpoint (watermarked `"SANDBOX — ZUGHOOK.DEV — NOT VALID FOR TAX RETENTION"`).

### 5. `datev` — Export DATEV EXTF v700 CSV & XML-Schnittstelle Online v6.0

Generates zero-float `EXTF_Buchungsstapel_*.csv`, `document.xml`, and `ledger.xml` from either billing provider JSON or EN 16931 UBL/CII XML (`SKR03` or `SKR04`).

```bash
zughook-link datev testdata/stripe_br_co_15_drift.json --chart SKR04 -o ./datev-out
zughook-link datev supplier_invoice.xml --direction inbound --chart SKR03 -o ./datev-out
```

## Canonical Stripe Metadata Contract

| EN 16931 / German Rule | Meaning | Stripe Source Fallback Chain |
| --- | --- | --- |
| `BT-10` (`BR-DE-15`) | Buyer Reference / `Leitweg-ID` | `invoice.metadata.zh_buyer_ref` -> `invoice.custom_fields["Leitweg-ID"\|"PO"]` <- propagated from `customer.invoice_settings.custom_fields` |
| `BG-6` (`BR-DE-2`) | Seller Contact | Tenant profile defaults (`seller_contact_name`, `seller_phone`, `seller_email`) |
| `BG-17..BG-19` (`BR-DE-1`) | Payment Means | Real Stripe payment method (`48` card last4, `59` SEPA debit mandate, `58`/`30` transfer IBAN, `1` neutral) |
| `BT-48` | Buyer VAT ID | `invoice.customer_tax_ids[type=="eu_vat"]` <- propagated from Customer Tax ID (`eu_vat`) |
| `BG-26` (`BT-134`/`135`) | Line Billing Period | `lines.data[i].period.start` / `.end` (inclusive day-end formatted in tenant timezone) |
| `BG-14` / `BT-72` | Billing Period / Supply Date | Header `BG-14` from min/max line periods, or `BT-72` finalized date when no line periods exist |

## Testing & Quality

`zughook-link` maintains >95% statement coverage across all packages and runs continuously via [GitHub Actions CI](https://github.com/dnoe/zughook-link/actions/workflows/ci.yml) across Linux, macOS, and Windows:

- **12-Fixture Corpus Matrix (`testdata/`)**: Ready and blocking invoices covering B2B, B2G alphanumeric `Leitweg-ID`s, `BR-CO-15` tax-inclusive drift, `BG-26`/`BR-27` prorations, EU `§13b UStG` reverse charge, non-EU exports, paid card settlements, expanded Stripe customer objects, and mixed 19%/7% VAT.
- **Property-Based Tests**: ISO 7064 Mod 97-10 single-char mutation and adjacent-transposition verification across 200+ generated numeric/alphanumeric Leitweg-IDs, exhaustive 28-country EU reverse-charge matrix checks, and 500+ rounding drift sweeps.
- **Scrub → Lint Guarantee**: Every passing fixture remains valid after deterministic PII redaction (`scrub`), with Unicode/deep-nesting/250-line safety checks.
- **Native Go Fuzzers & Benchmarks**: `FuzzValidateLeitwegID`, `FuzzCheckJSON`, `FuzzScrubJSON`, and `FuzzReorderFlags`, plus `-race` concurrency stress tests and real-binary E2E CLI subprocess tests.

```bash
go test -count=1 -race -cover ./...
go test -run=^$ -fuzz=FuzzCheckJSON -fuzztime=5s ./internal/lint
```

### Protocol E2E Conformance Suite (`e2e/`)

Run the zero-credential golden conformance suite directly against live production (`https://api.zughook.dev`) or any local/pending instance under test ([full docs](e2e/README.md)):

```bash
ZUGHOOK_E2E_URL=https://api.zughook.dev go test -v -count=1 ./e2e/...
```

Verifies `/healthz`, `/v1/profiles`, unauthenticated `/statusz`/`/varz`/`/v1/render`/`/v1/verify` boundaries, 20 golden Stripe inputs against KoSIT `2026-08-31` & canonical expected XRechnung/ZUGFeRD/Factur-X XML outputs, and ZUGFeRD 2.5.2 PDF/A-3 XMP + embedded `factur-x.xml` byte equality.

## Hosted Webhook Service (`zughook.dev`)

`zughook-link` handles offline structural/arithmetic linting, local PII scrubbing, and Stripe customer metadata tagging, while **[zughook.dev](https://zughook.dev)** automates every production Stripe `invoice.finalized` webhook with official KoSIT (`2026-08-31`) validation, ZUGFeRD 2.5.2 / Factur-X 1.09 PDF/A-3b embedding, XRechnung 3.0.2 XML generation, and zero-PII ledger delivery.

| Capability | `zughook-link` (MIT CLI, `$0`) | `zughook.dev` Hosted Sidecar |
| --- | --- | --- |
| Best for | Offline EN 16931 CI checks (`check`), client-side PII scrubbing (`scrub`) & bulk Stripe `Leitweg-ID` tagging (`tag`) | Automated live Stripe `invoice.finalized` webhooks, PDF/A-3b + XML assembly & KoSIT `2026-08-31` certification |
| Stack Overhead | Zero JVM dependencies locally | Managed KoSIT worker, `BR-CO-15` 1-cent drift reconciliation & dead-letter replay |
| Pricing | `$0` (MIT open source) | `$0/mo` Sandbox (25 watermarked/mo); `$19/mo` (`$190/yr`) Starter (250 incl); `$49/mo` (`$490/yr`) Growth (2,500 incl); `$149/mo` (`$1,490/yr`) Scale (15,000 incl) |

- **Interactive Live Diff Inspector:** [https://zughook.dev/#inspector](https://zughook.dev/#inspector)
- **Hosted Webhook Plans (`$0 Sandbox`, `$19/mo Starter`, `$49/mo Growth`):** [https://zughook.dev/start](https://zughook.dev/start)
- **zughook vs. Merchant of Record & Self-Hosted KoSIT:** [https://zughook.dev/guides/zughook-vs-merchant-of-record-self-hosted-kosit](https://zughook.dev/guides/zughook-vs-merchant-of-record-self-hosted-kosit)
- **Tenant Portal (Seller Profile & API Keys):** [https://zughook.dev/app](https://zughook.dev/app)

### Engineering & Error-Code Guides

- [`BR-CO-15`: Fixing Stripe Tax-Inclusive 1-Cent Rounding Drift](https://zughook.dev/errors/br-co-15-stripe-tax-inclusive-rounding)
- [`BR-DE-15`: Mapping Stripe Custom Fields & Metadata to `Leitweg-ID` (`BT-10`)](https://zughook.dev/errors/br-de-15-stripe-leitweg-id-custom-fields)
- [`BG-26` & `BR-27`: Stripe Subscription Proration Periods & Negative Lines](https://zughook.dev/errors/bg-26-stripe-subscription-proration-dates)
- [ZUGFeRD 2.5.2 PDF/A-3 on Stripe Without Switching to a Merchant of Record](https://zughook.dev/guides/stripe-zugferd-pdf-a3-without-switching-to-merchant-of-record)
- [XRechnung 3.0.2 vs 4.0 (`EN 16931-1:2026`) SaaS Readiness Checklist](https://zughook.dev/guides/xrechnung-3-0-vs-4-0-en16931-2026-saas-checklist)

## Legal Notice

*ZUGFeRD® is a registered trademark of the Forum elektronische Rechnung Deutschland (FeRD). XRechnung and the KoSIT Validator are standards/tools maintained by KoSIT (Koordinierungsstelle für IT-Standards). zughook-link is an independent open-source utility and is not affiliated with Stripe, Inc., FeRD, or KoSIT.*

## MCP Server (stdio) & GitHub Action

Run `zughook-link` offline as a JSON-RPC 2.0 stdio MCP server (`zughook_check`, `zughook_scrub`, `zughook_datev`):

```json
{
  "mcpServers": {
    "zughook-link": {
      "command": "zughook-link",
      "args": ["mcp"]
    }
  }
}
```

Or validate Stripe invoice JSON fixtures in CI with the composite GitHub Action:

```yaml
- uses: dnoe/zughook-link@main
  with:
    files: "testdata/*.json"
```
