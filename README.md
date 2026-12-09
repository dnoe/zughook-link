# `zughook-link`

Open-source (MIT) pre-flight EN 16931 / XRechnung 3.0.2 / ZUGFeRD 2.5.2 readiness linter, client-side PII scrubber, Stripe customer metadata tagger, and preview CLI for Stripe Billing invoices.

Zero CGO dependencies. Single static binary.

## Installation

```bash
go install github.com/dnoe/zughook-link/cmd/zughook-link@latest
```

Or build locally:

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

### 3. `tag` — Write `zh_*` Metadata onto a Stripe Customer

Validates `Leitweg-ID` (ISO 7064 Mod 97-10 checksum) or PO reference and optional VAT ID, then updates the Stripe Customer via `STRIPE_API_KEY`.

```bash
STRIPE_API_KEY=sk_live_... zughook-link tag \
  --customer cus_Example123 \
  --buyer-ref 04011000-1234512345-06 \
  --vat-id DE123456789
```

### 4. `preview` — Render Official KoSIT-Validated ZUGFeRD / XRechnung Output

Scrubs PII locally when `--scrub` is set and sends the invoice to `https://api.zughook.dev` (override with `--api-url` or `ZUGHOOK_API_URL`) to generate `out.pdf` (ZUGFeRD 2.5.2 PDF/A-3b) or `out.xml` (XRechnung 3.0.2) plus `kosit-report.html`.

```bash
zughook-link preview testdata/stripe_br_co_15_drift.json --scrub --profile zugferd-2.5
zughook-link preview testdata/stripe_br_co_15_drift.json --scrub --profile xrechnung-3.0
```

Without `--api-key`, `preview` hits the rate-limited `/v1/sandbox/render` endpoint (watermarked `"SANDBOX — ZUGHOOK.DEV — NOT VALID FOR TAX RETENTION"`).

## Canonical Stripe Metadata Contract

| EN 16931 / German Rule | Meaning | Stripe Source Fallback Chain |
| --- | --- | --- |
| `BT-10` (`BR-DE-15`) | Buyer Reference / `Leitweg-ID` | `invoice.metadata.zh_buyer_ref` -> `invoice.custom_fields["Leitweg-ID"\|"PO"]` -> `customer.metadata.zh_buyer_ref` |
| `BG-6` (`BR-DE-2`) | Seller Contact | Tenant profile defaults (`seller_contact_name`, `seller_phone`, `seller_email`) |
| `BG-17` (`BR-DE-1`) | Payment Means | UNTDID 4461 `58` (SEPA + IBAN) or `48` (Card settled when `paid == true`) |
| `BT-48` | Buyer VAT ID | `invoice.customer_tax_ids[0]` -> `customer.metadata.zh_vat_id` |
| `BG-26` (`BT-134`/`135`) | Line Billing Period | `lines.data[i].period.start` / `.end` (Unix UTC) |
| `BT-72` | Delivery / Supply Date | `invoice.period_end` -> `invoice.status_transitions.finalized_at` |

## Legal Notice

*ZUGFeRD® is a registered trademark of the Forum elektronische Rechnung Deutschland (FeRD). XRechnung and the KoSIT Validator are standards/tools maintained by KoSIT (Koordinierungsstelle für IT-Standards). zughook-link is an independent open-source utility and is not affiliated with Stripe, Inc., FeRD, or KoSIT.*
