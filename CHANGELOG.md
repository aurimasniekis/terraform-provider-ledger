# Changelog

All notable changes to the Ledger Terraform provider are recorded here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project follows [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.1.4] - 2027-01-01

Follows Ledger 0.1.9: expected income, salaries paid in parts, "paid from" and contracts without an end. Existing configurations and state keep working: nothing new is managed unless it is written.

### Added

- **Expected income:** the resource `ledger_expected_income` and the data sources `ledger_expected_income` and `ledger_expected_incomes`.
- **Salaries paid in parts:** the resource `ledger_expected_income_split` and the data sources `ledger_expected_income_split` and `ledger_expected_income_splits`.
- **Paid from:** the optional `paid_from` block of `ledger_commitment` (the choice for every time).
- **Alert kinds** `income_late` (`days`) and `income_different` (`percent`) in `ledger_settings_alert_kind`.

### Changed

- `ledger_commitment_contract` works on a commitment without an `end_date` (Ledger 0.1.9; not for `fixed_term`).
- `ledger_alerts` and `ledger_alert` leave `facts`, `message` and `model_text` null for `income_late` and `income_different` unless `include_bank_amounts` is true.
- An import of `ledger_commitment` also fills `paid_from` when a salary is chosen in Ledger. After an import, a configuration without the `paid_from` block clears that choice at the next apply, and the plan shows it; write the block to keep it.
- The acceptance suite runs against Ledger v0.1.9 (go-ledger `3d6efa3`, API 1.0.0).

### Known limitations

- Everything new needs Ledger 0.1.9 or newer; with an older Ledger the provider says so and changes nothing.
- The single days of a salary, the offers, the estimate and the choice for one occurrence are not managed or read.
- The other limitations of 0.1.3 still apply. The provider is not listed on the Terraform Registry yet.

## [0.1.3] - 2026-12-29

Follows Ledger 0.1.8: budgets, sorting rules, contracts, colours and icons, a merchant website, the new settings groups and alert kinds, and own transfers that Ledger leaves out when both sides show it. Existing configurations and state keep working: nothing new is managed unless it is written.

### Added

- **Colour and icon** of categories and labels, and a merchant's **website** (`domain`); colour and icon on the category and label data sources.
- **Budgets:** the resource `ledger_budget` (amount history, `from_month`, `notify`) and the data sources `ledger_budget` and `ledger_budgets`.
- **Sorting rules:** the resource and data sources `ledger_sorting_rule` and `ledger_sorting_rules`. The list leaves out `words` and `title` unless `include_text` is true.
- **Contracts:** the resource and data source `ledger_commitment_contract`.
- **Settings:** `ledger_settings_jobs`, `_assistant`, `_learning`, `_appearance`, `_logos` and `ledger_settings_alert_kind` (one per kind of alert). API keys are write-only.
- `ledger_attention.assistant_questions`; `paused` and `paused_until` in `ledger_merchant_sources`.

### Changed

- `ledger_alerts` and `ledger_alert` leave `facts`, `message` and `model_text` null for the new alert kinds that quote bank amounts, unless `include_bank_amounts` is true.
- The cash flow's `transfer_detection.automatic` is true with Ledger v0.1.8, which also leaves out both sides of a pair whose kind is own transfer and whose other side is found in another account. The figures of `ledger_cash_flow` can therefore differ from an older Ledger's for the same bank data; the descriptions of `own_transfers_excluded` and `possible_own_transfers` follow it.
- The acceptance suite runs against Ledger v0.1.8 (go-ledger `ae372cd`, API 1.0.0).

### Known limitations

- Everything new needs Ledger 0.1.8 or newer; with 0.1.7 or older the provider says so and changes nothing, except that a merchant written with a `domain` is created or renamed before its website is refused.
- The other limitations of 0.1.0 still apply, except that the tested Ledger commit is the one above and that signed GitHub releases exist since v0.1.0. The provider is not listed on the Terraform Registry yet.

## [0.1.2] - 2026-12-26

Follows Ledger 0.1.4: account purposes, more read-only data, and when each bank was last read successfully. Existing configurations and state keep working; updating the provider alone plans no change.

### Added

- **Last successful fetch of a bank connection:** `last_success_at` on the data sources `ledger_bank_connection` and `ledger_bank_connections`. It is null when nothing was ever fetched, and with a Ledger before 0.1.4, which does not send it.
- **Account purposes:** the resources `ledger_bank_account_purpose` (what an imported bank account is for) and `ledger_bank_account_purpose_counting` (whether a purpose counts toward the outlook balance), both with import and drift handling, and the data source `ledger_bank_account_purposes` ([ADR-0020](docs/decisions/0020-account-purpose-resources.md)). Ledger 0.1.1 or later is needed for them.
- **Read-only data sources** `ledger_attention`, `ledger_cash_flow`, `ledger_payment_match_counts`, `ledger_alerts`, `ledger_alert`, `ledger_suggestions` and `ledger_suggestion` ([ADR-0021](docs/decisions/0021-read-only-review-data-sources.md)). `ledger_cash_flow` copies bank-derived figures into state, and a `commitment_amount_changed` alert in `ledger_alerts` or `ledger_alert` copies the amount of a matched bank payment.
- **New attributes on existing data sources:** `ledger_me` (username, display name, password date, reporting context); users (two-factor, single sign-on, last sign-in, password date); `ledger_commitments` items (`next_due`); occurrences (`commitment_name`, `deferral`); monthly summary (commitment kind, evidence without the bank's description text, paid, more totals, and the bank reading in `freshness.bank`: `reading`, `banks`, `banks_affected`, `accounts`, `bank_date`, `oldest_success_at`, which read as null on a server that does not send them); outlook (`by_purpose`, `counted_purposes`, account purpose); bank connection accounts (purpose and the bank's account type); merchants (usage, category, labels); rules (`last_run`); categories, labels and buckets (`used_by`).

### Changed

- The acceptance suite runs against Ledger v0.1.4 (go-ledger `3f89e8b`, API 1.0.0).
- The description of `ledger_outlook`'s `accounts[].not_counted_reason` lists `purpose_not_counted`, `owed` and `disconnected`. `disconnected` is sent by Ledger 0.1.4 and later.
- Descriptions of the bank connection data sources and of `freshness.bank` of `ledger_monthly_summary` follow Ledger 0.1.4, among them the `no_accounts` reading.

### Known limitations

- Values that only Ledger 0.1.4 sends, among them `last_success_at` and the bank reading in `freshness.bank`, are null with an older Ledger.
- The other limitations of 0.1.0 still apply, except that the tested Ledger commit is the one above and that signed GitHub releases exist since v0.1.0. The provider is not listed on the Terraform Registry yet.

## [0.1.1] - 2026-12-23

A security release: the provider is rebuilt with a newer Go and updated dependencies. No resource, data source or attribute changes.

### Security

- **Go 1.27.5:** `go.mod` requires Go 1.27.5 and release builds use it. It fixes four standard-library vulnerabilities that `govulncheck` reported as reachable from the provider's code on Go 1.27.4: GO-2026-7052 (CPU use when `ReverseProxy` forwards many trailers; reported through the HTTP/2 code), GO-2026-7051 (CPU use in IDNA processing in `net/http`), GO-2026-7049 (an HTTPS proxy HTTP/2 connection pooled under the target's authority) and GO-2026-7038 (memory use from unused JSON errors in `encoding/json`).
- **Dependencies:** `golang.org/x/net` 0.64.0 (the module fixes for GO-2026-7052 and GO-2026-7051), `golang.org/x/text` 0.45.0 and the other `golang.org/x` updates they need. `THIRD_PARTY_NOTICES.txt` follows.
- The release workflow imports the signing key with `crazy-max/ghaction-import-gpg` 7.1.0.

### Changed

- The acceptance suite runs against go-ledger `cfc2a2b` (API 1.0.0), and its merchant destroy test is deterministic.

### Known limitations

- **Newer Ledger API operations are not covered** ([ADR-0005](docs/decisions/0005-coverage-inventory.md), Decision 8). Not yet managed: the account purpose of a bank account and whether a purpose counts toward the outlook balance. No data source yet for the attention counts, cash flow or payment match counts. Un-reject, own-transfer marks and ending other sessions stay outside Terraform as a person's actions.
- **New response fields are not exposed** by the data sources. The description of `ledger_outlook`'s `accounts[].not_counted_reason` does not list the newer values `purpose_not_counted` and `owed`; the value itself is passed through. Since Ledger 0.1.1, the outlook's `currencies[].balance` and `balance_less_still_due` count only accounts whose purpose counts toward the balance (day-to-day by default), and never credit cards or loans.
- The other limitations of 0.1.0 still apply, except that the tested Ledger commit is the one above and that v0.1.0 has since been published as a signed GitHub release. The provider is not listed on the Terraform Registry yet.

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
- **Tested against one Ledger commit.** The acceptance suite runs against a locally built Ledger at the commit pinned in `internal/ledgertest/ledger.pin` (go-ledger `a9ed820`, API 1.0.0, the API that Ledger v0.1.0 serves); the pin moves only by a reviewed change. Behaviour against other Ledger builds is covered by the API version check only.
- **No live Ledger deployment, Terraform Registry listing or signed release has been exercised.** The first signed release and Registry publication are operator steps ([RELEASING.md](RELEASING.md)).
- No SBOM is published with the release archives yet ([ADR-0003](docs/decisions/0003-release-workflow.md)).

[Unreleased]: https://github.com/aurimasniekis/terraform-provider-ledger/compare/v0.1.4...HEAD
[0.1.4]: https://github.com/aurimasniekis/terraform-provider-ledger/compare/v0.1.3...v0.1.4
[0.1.3]: https://github.com/aurimasniekis/terraform-provider-ledger/compare/v0.1.2...v0.1.3
[0.1.2]: https://github.com/aurimasniekis/terraform-provider-ledger/compare/v0.1.1...v0.1.2
[0.1.1]: https://github.com/aurimasniekis/terraform-provider-ledger/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/aurimasniekis/terraform-provider-ledger/releases/tag/v0.1.0
