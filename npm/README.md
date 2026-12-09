# `@dnoe/zughook-link`

Zero-dependency npm wrapper (`npx @dnoe/zughook-link`) for the [`zughook-link`](https://github.com/dnoe/zughook-link) Go binary — pre-flight EN 16931 / XRechnung 3.0.2 / ZUGFeRD 2.5.2 linter, client-side PII scrubber, and Stripe metadata tagger for [zughook.dev](https://zughook.dev).

On first run, it downloads the matching GitHub Release binary for macOS, Linux, or Windows, verifies its SHA-256 checksum against `checksums.txt`, caches it locally under `~/.cache/zughook-link`, and forwards all CLI arguments and exit codes (`0`, `1`, `2`).

```bash
npx @dnoe/zughook-link check invoice.json
npx @dnoe/zughook-link scrub invoice.json -o scrubbed.json
npx @dnoe/zughook-link preview scrubbed.json --profile zugferd-2.5
```
