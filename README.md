# terraform-provider-ledger

Terraform provider for [Ledger](https://github.com/aurimasniekis/go-ledger), a personal finance application. It manages
Ledger's configuration and the objects a person defines themselves, through Ledger's Management API.

Ledger's monthly view and outlook are records of commitments, never a guarantee of money that is safe to spend; the
read-only report data sources in this provider carry the same caveat.

## What it manages

Coverage is blanket: every user-configurable setting and user-defined object that the Management API serves has a
resource and/or data source, except the documented [exceptions](#exceptions) below. The authoritative mapping of every API
operation to a resource, a data source or an exception is [ADR-0005](docs/decisions/0005-coverage-inventory.md).

- **Organisation:** categories, labels, buckets, bucket members, category and label assignments, merchants and merchant aliases.
- **Budgets, sorting rules and contracts** (need Ledger 0.1.8 or newer), and colours, icons and merchant websites.
- **Expected income** (needs Ledger 0.1.9 or newer): regular income, salaries paid in parts, and the income a commitment is paid from. The single days of a salary are not configuration.
- **Commitments:** recurring commitments, deferral plans and their adjustments, manual payments and manual status overrides.
- **Matching rules** and the optional decision providers, tasks and consents.
- **Settings:** one resource per settings group (reporting, banking, rates, merchant enrichment, authentication, OIDC, Pulse, MCP, logging, alerts, jobs, assistant, learning, appearance, logos) and one per kind of alert.
- **Access:** users, user passwords and API tokens.
- **Bank applications:** stored Enable Banking applications (the private key is write-only).
- **Account purposes:** what an imported bank account is for, and which purposes count toward the outlook balance.
- **Read-only data sources:** the monthly summary, outlook, occurrences, payment matches, audit entries, exchange rates and
  rate status, bank applications, institutions and connections, the signed-in identity, grants and sign-in methods, and
  what needs attention, cash flow, payment match counts, alerts and model suggestions.

## Compatibility

- The provider speaks Ledger's Management API at `/api/v1`, major version **1** (the acceptance tests run against a Ledger serving API 1.0.0).
- On configuration the provider reads the API version from `GET /api/v1/openapi.json`. A different **major** version is an
  error and nothing is configured; a newer **minor** version is accepted with a warning; patch versions are not compared.
  A server whose version cannot be verified is refused too. See [ADR-0008](docs/decisions/0008-api-version-check.md).
- Terraform **1.11 or later** (first release with write-only attributes, which the provider uses for secrets). OpenTofu 1.11 is a
  functional floor only and its support was not verified; see [ADR-0001](docs/decisions/0001-provider-conventions.md) section 10.
- Plugin protocol 6.

## Installation

The provider's address is `registry.terraform.io/aurimasniekis/ledger`:

```hcl
terraform {
  required_providers {
    ledger = {
      source = "aurimasniekis/ledger"
    }
  }
}
```

Publishing on the Terraform Registry is a manual step after the first signed release (see [RELEASING.md](RELEASING.md)).
Until the provider is listed there, use a release build or a local build:

- **Release build:** download the zip for your platform from the
  [GitHub releases](https://github.com/aurimasniekis/terraform-provider-ledger/releases), together with
  `terraform-provider-ledger_X.Y.Z_SHA256SUMS` and its `.sig`. Verify them (see [Releases](#releases)) and unpack the binary.
- **Local build:** `make build` writes `bin/terraform-provider-ledger` (pure Go).

Then point Terraform at the directory holding the binary with a development override in your CLI configuration
(`~/.terraformrc`, or the file named by `TF_CLI_CONFIG_FILE`). Skip `terraform init` for the overridden provider:

```hcl
provider_installation {
  dev_overrides {
    "aurimasniekis/ledger" = "/path/to/directory/with/the/binary"
  }
  direct {}
}
```

A release binary keeps its versioned name (`terraform-provider-ledger_vX.Y.Z`); the development override finds it there, so renaming it is optional.

## Configuration

```hcl
provider "ledger" {
  endpoint = "https://ledger.example.com" # or LEDGER_ENDPOINT
  # The token is not set here: export LEDGER_TOKEN (or LEDGER_TOKEN_FILE) instead.
}
```

```sh
export LEDGER_ENDPOINT=https://ledger.example.com
export LEDGER_TOKEN_FILE=/run/secrets/ledger-token   # a file holding only the token; or export LEDGER_TOKEN
```

| Setting | Attribute | Environment |
| --- | --- | --- |
| Server base URL | `endpoint` | `LEDGER_ENDPOINT` |
| API token | `token` (sensitive), `token_file` | `LEDGER_TOKEN`, `LEDGER_TOKEN_FILE` |

- Precedence, first one set wins: endpoint = `endpoint`, then `LEDGER_ENDPOINT`; token = `token`, then `token_file`, then
  `LEDGER_TOKEN`, then `LEDGER_TOKEN_FILE`. `token` and `token_file` cannot both be set. Blank values count as unset.
- A source that is set but unusable (a missing, empty or multi-line token file) is an error and never falls through to a lower one.
- Prefer the environment or `token_file`. Never put a token literal in configuration you commit.
- The endpoint must be an http or https URL without credentials, query or fragment. A plain `http` endpoint to a
  non-loopback host produces a warning; use https for any non-local server.
- The provider sends the token only to the configured host and does not follow redirects.
- The token is an API token, which acts within its owner's current role and grants: it must hold the grants for the objects you
  manage (for example `commitments:write`, `organisation:write`). Creating the first user and its **root token** is done on
  the Ledger host with `ledger serve` stopped: `ledger token create --create administrator --root admin` (the last argument is the username). Some operations (creating or promoting
  administrators, setting passwords, creating API tokens) need the root token.

> **Debugging warning:** setting `TF_LOG_SDK_PROTO_DATA_DIR` makes terraform-plugin-go write the raw provider
> configuration to that directory, and that includes a `token` set in the provider block. Leave the variable unset
> unless you are debugging, do not share those files, and prefer `token_file` or the environment for the token.

Generated reference: [docs/index.md](docs/index.md).

## Example

```hcl
terraform {
  required_providers {
    ledger = { source = "aurimasniekis/ledger" }
  }
}

provider "ledger" {} # endpoint and token come from the environment

resource "ledger_category" "housing" {
  name = "Housing"
}
```

More examples, one per resource and data source, are in [examples/](examples/) and in the generated docs.
Commitments, settings and the other resources need more arguments; see their pages below.

## Resources and data sources

The generated reference is committed under [docs/](docs/) (and is what the Registry renders): one page per
[resource](docs/resources/) and [data source](docs/data-sources/). Resources include
[`ledger_category`](docs/resources/category.md), [`ledger_bucket`](docs/resources/bucket.md),
[`ledger_merchant`](docs/resources/merchant.md), [`ledger_commitment`](docs/resources/commitment.md),
[`ledger_deferral_plan`](docs/resources/deferral_plan.md), [`ledger_manual_payment`](docs/resources/manual_payment.md),
[`ledger_rule`](docs/resources/rule.md), [`ledger_user`](docs/resources/user.md),
[`ledger_api_token`](docs/resources/api_token.md), [`ledger_bank_application`](docs/resources/bank_application.md),
[`ledger_bank_account_purpose`](docs/resources/bank_account_purpose.md),
[`ledger_budget`](docs/resources/budget.md), [`ledger_sorting_rule`](docs/resources/sorting_rule.md),
[`ledger_commitment_contract`](docs/resources/commitment_contract.md),
[`ledger_expected_income`](docs/resources/expected_income.md), [`ledger_expected_income_split`](docs/resources/expected_income_split.md)
and the `ledger_settings_*` group resources (for example [`ledger_settings_reporting`](docs/resources/settings_reporting.md)).
Data sources include [`ledger_outlook`](docs/data-sources/outlook.md),
[`ledger_monthly_summary`](docs/data-sources/monthly_summary.md), [`ledger_occurrences`](docs/data-sources/occurrences.md),
[`ledger_payment_matches`](docs/data-sources/payment_matches.md), [`ledger_bank_connections`](docs/data-sources/bank_connections.md)
and [`ledger_me`](docs/data-sources/me.md).

## Exceptions

Some parts of Ledger are deliberately **not** managed declaratively (the full table with reasons is in
[ADR-0005](docs/decisions/0005-coverage-inventory.md)):

- **Bank facts:** accounts, balances and transactions (and their match annotations) are supplied by the bank provider and kept
  apart from your corrections. Never declared; balances, account numbers and identifier hints are not read at all.
- **Bank consent:** connecting, completing, reconnecting, refreshing and disconnecting a bank connection needs you at the
  bank's own page. Terraform must not script consent. Connections can be read through data sources.
- **Sessions and credentials:** sign-in, sign-out, sessions, your own password change, two-factor enrolment and recovery codes.
  Terraform authenticates with an API token, never a session.
- **Interactive flows:** OIDC sign-in and account linking are browser redirects. (The OIDC provider *configuration* is managed
  by `ledger_settings_oidc`.)
- **Actions and review decisions:** merging merchants, refreshing rates, running payment matching, and confirming, rejecting or
  correcting matches and merchant reviews are events or a person's review decisions, not state to converge.
- **The assistant's consent:** you read what would be sent and accept it in Ledger.
- **Spending and recurring costs:** reports computed from bank transactions; there is no data source, so those amounts
  stay out of state.
- **The daily use of expected income:** the single days of a salary, what arrived for them, your answers, the offers and
  the "paid from" choice for one occurrence. The estimate and the outlook's items have no data source.
- **Protocol endpoint:** the MCP endpoint is not a configuration object.

## State and secrets

- Secrets that Ledger accepts from the client are **write-only** (`*_wo` attributes with a `*_wo_version` trigger, Terraform
  1.11 or later): user passwords, bank application private keys, OIDC client secrets, merchant enrichment and decision
  provider API keys, the assistant's and logo.dev keys, Pulse credentials. They never appear in plan or state.
- **One exception:** an API token's value is generated by Ledger and returned once. `ledger_api_token` keeps it in a
  sensitive attribute, so it **is stored in Terraform state**. Protect and encrypt the state, restrict who can read it, prefer
  short-lived tokens (`expires_at`), and keep the provider's own token out of state by using the environment. Tokens cannot
  be changed: a change replaces the token and revokes the old one. See [ADR-0015](docs/decisions/0015-api-tokens.md).
- Never put banking credentials, account numbers, bank payloads, TOTP secrets or recovery codes in configuration,
  variables or state.

## Development

See [CONTRIBUTING.md](CONTRIBUTING.md) (Go as set in `go.mod`, `make`, golangci-lint v2.15.0). `make help` lists the targets.

| Command | Purpose |
| --- | --- |
| `make check` | gofmt, vet, golangci-lint, race tests, pure-Go build, docs drift check, workflow policy, notices check |
| `make test` | unit tests with the race detector; no network services needed |
| `make build` | build `bin/terraform-provider-ledger` (CGO-free) |
| `make docs` | regenerate `docs/` after a schema change and commit the result |
| `make acceptance` | acceptance tests against a real local Ledger |
| `make inventory-check` | compare ADR-0005's operation index with go-ledger |

**Acceptance tests** (`TF_ACC=1`, not part of `make check`) run against a Ledger built from a go-ledger checkout at the
commit pinned in [`internal/ledgertest/ledger.pin`](internal/ledgertest/ledger.pin). They need no bank and no external
service at runtime:

```sh
git clone https://github.com/aurimasniekis/go-ledger /path/to/go-ledger
git -C /path/to/go-ledger checkout "$(sed -n 's/^commit=//p' internal/ledgertest/ledger.pin)"
make acceptance LEDGER_ACC_SOURCE=/path/to/go-ledger
```

Design decisions are recorded in [docs/decisions/](docs/decisions/README.md).

## Releases

Releases are cut by pushing a `vX.Y.Z` tag; GoReleaser builds pure-Go zips for the usual platforms, a
`_SHA256SUMS` file with a detached GPG signature (`.sig`) and the registry manifest, and each archive includes
`LICENSE`, `README.md` and `THIRD_PARTY_NOTICES.txt`. To verify a download:

```sh
gpg --verify terraform-provider-ledger_X.Y.Z_SHA256SUMS.sig terraform-provider-ledger_X.Y.Z_SHA256SUMS
sha256sum -c --ignore-missing terraform-provider-ledger_X.Y.Z_SHA256SUMS
```

Process and details: [RELEASING.md](RELEASING.md), [ADR-0003](docs/decisions/0003-release-workflow.md).

## Licence

Apache-2.0, see [LICENSE](LICENSE). Third-party licence texts (including MPL-2.0 dependencies, used unmodified) are in
[THIRD_PARTY_NOTICES.txt](THIRD_PARTY_NOTICES.txt).
