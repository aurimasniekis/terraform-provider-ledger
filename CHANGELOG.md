# Changelog

All notable changes to the Ledger Terraform provider are recorded here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project follows [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.1.0] - 2026-11-29

First release: the initial build of the provider for [Ledger](https://github.com/aurimasniekis/go-ledger), released from its own repository.

### Added

- **Resources (31)** and **data sources (46)** covering Ledger's Management API: organisation (categories, labels, buckets, assignments), commitments, deferral plans, manual payments, occurrence status overrides, merchants and aliases, matching rules, decision providers, consents and tasks, bank applications (Enable Banking app and developer mode, private key write-only), users and passwords, API tokens, and the runtime settings groups. Read-only data sources cover bank applications, institutions and connections (status and per-account freshness, no balances or account numbers), occurrences, payment matches, the monthly summary, the outlook, exchange rates and rate status, so provenance and freshness stay visible. Documentation and examples are generated with tfplugindocs.
- Import support for the managed objects except `ledger_api_token` and `ledger_user_password` (there is no secret to read back), and write-only attributes for secrets.
- **Compatibility:** the provider requires Ledger Management API major version 1 and checks it when it configures itself (a different major version is an error, a newer minor version a warning; [ADR-0008](docs/decisions/0008-api-version-check.md)). Reads are retried under a bounded policy with per-attempt timeouts ([ADR-0009](docs/decisions/0009-client-retries-and-timeouts.md)).
- **Delivery:** CI (format, lint, tests, docs, acceptance tests against a locally built Ledger, release configuration), and a tag-triggered release workflow that builds, checksums and GPG-signs with GoReleaser; archives carry `THIRD_PARTY_NOTICES.txt`. The Registry manifest is published with each release.

### Known limitations

- **Bank connections, matches, merchant merges, sessions and two-factor set-up are not managed.** Connecting a bank needs the person at the bank's own consent page, and the other items are user decisions over bank facts or session-only routes. Each exception and its reason is in [ADR-0005](docs/decisions/0005-coverage-inventory.md). Read-only data sources cover bank connections (without balances or account numbers) and reports.
- **The generated API token is stored in Terraform state.** `ledger_api_token` returns the token once and holds it as a computed value, the one exception to write-only secrets. Protect and encrypt state.
- **Planning and applying need the Ledger server reachable**: the provider verifies the served API version when it configures itself and refuses an unverifiable server (`terraform validate` works offline).
- **Tested against one Ledger commit.** The acceptance suite runs against a locally built Ledger at the commit pinned in `internal/ledgertest/ledger.pin` (go-ledger `92a9c06`, API 1.0.0, the API that Ledger v0.1.0 serves); the pin moves only by a reviewed change. Behaviour against other Ledger builds is covered by the API version check only.
- **No live Ledger deployment, Terraform Registry listing or signed release has been exercised.** The first signed release and Registry publication are operator steps ([RELEASING.md](RELEASING.md)).
- No SBOM is published with the release archives yet ([ADR-0003](docs/decisions/0003-release-workflow.md)).

[Unreleased]: https://github.com/aurimasniekis/terraform-provider-ledger/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/aurimasniekis/terraform-provider-ledger/releases/tag/v0.1.0
