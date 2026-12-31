# ADR-0005: Coverage inventory: every Management API object mapped to Terraform or an explicit exception

Status: Accepted (2026-11-22)

## Context

Operator decision D18 (option B) makes the provider cover **all** user-configurable settings and user-defined domain
objects of Ledger, with these inherent exceptions: bank-sourced facts (transactions, balances), anything that would bypass
bank consent, two-factor or single-sign-on interactive flows, and secrets, which are write-only (or, for the one value
Ledger generates itself, a documented state exception).

This inventory covers **every operation of the Management API as served by go-ledger `work` at commit
`eee1a716f08073f3f00137ca12ee150040f7f3ff`** (the build of Ledger 0.1.9 before its release, API 1.0.0, **272 operations on 193 paths**; the count is of the OpenAPI document,
`internal/httpapi/openapi.yaml`, which is the contract). The acceptance harness pin (`internal/ledgertest/ledger.pin`) is the same commit (Decision 12). Before that both were at `ae372cd` (Ledger 0.1.8, 246 operations, Decision 11), before that at `38eaf8c` (Decision 10), and before that at the Ledger v0.1.4 release (Decision 9). The pin and this inventory were at `b8a46dadfd96a3aae7db6ee322fc77d5cd877168` (Ledger v0.1.3, 190 operations, whose OpenAPI document is the one of `cfc2a2b358bdbb0818e904e817a8a4cf32221f85`, where they moved for provider release 0.1.1); before that the inventory was at `92a9c06e527db204945a5a5702a4101dbc70737c` (175 operations) and the pin at `a9ed8201f45389457167cfc7fb019bf98840b6ec`. The 15 operations added up to `cfc2a2b` (Decision 8) and the 4 added by Ledger v0.1.4 (Decision 9) are classified in the index; the history of earlier moves is in ADR-0016 to ADR-0019. The pin moves only by a reviewed
change to that file (ADR-0002). The inventory is re-derived against `work`,
not against the pin, so that it never lags what the API serves. Each object is mapped to a resource and data source, to a read-only data source, or to an exception with its
reason. Status values: **done** (in this repository), **follow-up** (a resource or data source still to build, sized for one
worker in the list at the end), **blocked** (needs an API that go-ledger does not serve yet), **exception** (not managed
declaratively, with the reason).

Re-derive this table whenever go-ledger's API changes: an operation absent from it is a gap in coverage, not a decision. The
**operation index** at the end lists every operation literally, one row each, and `make inventory-check` compares it with the
OpenAPI document of a go-ledger checkout at the commit named above (see Decision 6).

## Mapping

### Configuration and user-defined domain objects

| Object (API) | Mapping | Status |
| --- | --- | --- |
| Categories, labels, buckets (`/categories`, `/labels`, `/buckets`, archive and unarchive) | `ledger_category`, `ledger_label`, `ledger_bucket` and data sources (ADR-0004) | done |
| Bucket members, category and label assignments (`/buckets/{id}/members`, `/organisation/...`) | `ledger_bucket_member`, `ledger_category_assignment`, `ledger_label_assignment`, `ledger_object_organisation` (ADR-0004). Merchants as an assignment target: covered in the next row | done |
| Merchants (`/merchants`, `/merchants/{id}`, archive and unarchive, `/merchants/{id}/aliases`) and merchants as an assignment target | `ledger_merchant`, `ledger_merchant_alias`, `ledger_merchant` and `ledger_merchants` data sources, merchant as a target of the organisation resources (ADR-0007, PR #8). `POST /merchants/{id}/merge` is an **action exception** (see below). `GET /merchants/sources` is a read-only data source, `ledger_merchant_sources` (F5). | done in PR #8; sources: done (F5, ADR-0012) |
| Commitments (`/commitments`) with schedule, amount and currency, tolerance, leeway | `ledger_commitment`, `ledger_commitment` and `ledger_commitments` data sources (ADR-0006) | done |
| Users (`/users`: create, get, list, patch role, display name, disabled) | `ledger_user` and data sources. Ledger has **no delete**: destroy disables the user (documented). Creating or promoting an administrator and re-enabling one needs the root token (D32). | done (ADR-0014) |
| User passwords (`PUT /users/{id}/password`) | Write-only: `ledger_user_password` with `password_wo` and `password_wo_version` (Terraform 1.11 or later). Needs the root token (D32). The value is never in plan or state. | done (ADR-0014) |
| API tokens, create (`POST /auth/tokens`) and revoke (`DELETE /tokens/{id}`), list and get (`/tokens`, `tokens:read`) | `ledger_api_token` and the metadata-only data sources `ledger_api_token` and `ledger_api_tokens`. Tokens cannot be changed, so every change replaces. Creation by an API token needs the **root token of the root account** and creates tokens owned by that account (see the secrets section). | done (F2, ADR-0015) |
| Deferral plans and their adjustments (`/deferral-plans`, `/adjustments`, `/adjustments/{adjustment_id}/paid` and `/unpaid`, undo, history) | `ledger_deferral_plan` (create, revise, destroy = undo) and `ledger_deferral_plan_adjustment`, whose `paid` attribute calls the paid and unpaid operations (marking an adjustment paid is the person's own record, not a bank fact); history as a data source. They hang off an **occurrence**, which Ledger derives and may recreate, so a data source to find the occurrence is part of the task. (ADR-0010) | done |
| Manual payments (`/occurrences/{id}/manual-payments`) | `ledger_manual_payment`: a payment the person records by hand, user data and not a bank fact. Cannot be changed (replace). Data sources `ledger_manual_payment` and `ledger_manual_payments` (ADR-0011). | done (F4) |
| Manual status override (`PUT/DELETE /occurrences/{id}/status-override`) | `ledger_occurrence_status_override`, and a data source of the same name (ADR-0011) | done (F4) |
| Merchant review decisions (`PUT /transactions/{id}/merchant/review`, `DELETE /transactions/{id}/merchant/review`) | **Exception.** A user correction over a bank fact. **go-ledger lists bank transactions with `GET /transactions` since 92a9c06**, but these operations are a person's decisions in a review queue, not configuration to converge (see Decision 7). Revisit only if the operator decides otherwise. | exception |
| Rules (expr-lang matching rules, `/rules`, archive and unarchive) | `ledger_rule` (`archived`, `enabled` and `confirming` attributes; destroy deletes; compile errors with line and column at plan or apply; a confirming rule is a sensitive write that needs the root token) and the data sources `ledger_rule` and `ledger_rules` (ADR-0019). Only the `matching` purpose exists in the API: categorisation rules are not served. `POST /rules/evaluate` is a dry run used for plan-time checks, not a resource. | done (TS4, ADR-0019) |
| Expected income (`/expected-incomes`, `/expected-income-splits`) and the income a commitment is paid from (`/commitments/{id}/paid-from`) | `ledger_expected_income`, `ledger_expected_income_split`, their data sources, and `paid_from` of `ledger_commitment` (ADR-0023) | done (ADR-0023) |
| Budgets (`/budgets`), sorting rules (`/sorting-rules`), contracts (`/commitments/{id}/contract`) | `ledger_budget`, `ledger_sorting_rule`, `ledger_commitment_contract` and their data sources (ADR-0022) | done (ADR-0022) |
| Account purposes (`/bank-account-purposes`, `/bank-accounts/{id}/purpose`): which purposes count toward the outlook balance, and the person's choice of what a bank account is for | `ledger_bank_account_purpose_counting`, `ledger_bank_account_purpose` and the data source `ledger_bank_account_purposes` (ADR-0020). The account itself stays a bank fact and is never declared. | done (ADR-0020) |

The B1 group below (settings, rules, provider and model settings, authentication options, bank integration settings, Pulse and
operations) is **being designed in go-ledger, ADR-0066 (PR #163)**. It is a sequencing dependency on that API work and is **not
descoped**: when its endpoints land in the OpenAPI document, the provider resources follow and this inventory is re-derived.

| Provider and model settings (optional TypeSafe and LLM suggestion adapters, consent record) | Declarative resources wanted: `ledger_decision_provider`, `ledger_decision_task`, `ledger_decision_consent` (go-ledger ADR-0066: `/decision-providers`, `/decision-tasks`, `/decision-consents`, served since S8 and S9). `api_key` is write-only. Enabling the TypeSafe adapter needs the operator's recorded acceptance and the documented field list. `ledger_decision_task` and its data source also show go-ledger S8f's computed `effective_fields` and `effective_fields_by_route`. | done (TS3, ADR-0017) |
| Application and planning settings (reporting time zone, freshness thresholds, rate settings, merchant enrichment) | `ledger_settings_reporting` (with `reclassify`), `ledger_settings_banking`, `ledger_settings_rates`, `ledger_settings_merchant_enrichment` (`api_key_wo`), one resource per settings group (`/settings/{group}`, ADR-0016). The deployment settings (listeners, database, timeouts, secret-file keys, KEK) stay configuration-only with a read-only API view, and the tuning limits (matching windows, outbox, refresh budget) stay constants in code: both decisions of the operator, 2026-11-22. The view is the data source `ledger_deployment_settings`. | done (TS1, ADR-0016) |
| Authentication options (`auth.require_2fa`, sign-in limits, OIDC provider configuration) | `ledger_settings_auth` and `ledger_settings_oidc` (`client_secret_wo`, write-only) (ADR-0016). | done (TS1, ADR-0016) |
| Bank integration settings (provider applications, Enable Banking app and developer mode, credentials) | `ledger_bank_application` (name-addressed, `private_key_wo` with `private_key_wo_version`, `public_key_sha256` computed, import by name or identifier) and the extended `ledger_bank_applications` data source, which lists stored and host-configured applications (`source`), disabled ones included. Applications configured on the host are read-only (`setting_pinned`). The shared bank-data settings are in `ledger_settings_banking` (done). Never put banking credentials in Terraform: the key is write-only and never in state (ADR-0018). | done (TS2, ADR-0018) |
| Pulse event publishing, observability and other operational settings | `ledger_settings_pulse` (`creds_wo`, write-only), `ledger_settings_mcp`, `ledger_settings_logging`, `ledger_settings_alerts` (ADR-0016). | done (TS1, ADR-0016) |

### Derived views and reference data (read-only)

| Object (API) | Mapping | Status |
| --- | --- | --- |
| `GET /me`, `GET /grants` | Data sources `ledger_me` and `ledger_grants`: who the provider acts as, and the grant vocabulary (useful for token grants). | done (F5, ADR-0012) |
| `GET /rates`, `GET /rates/status` | Data sources `ledger_exchange_rates` and `ledger_rates_status` (provenance and freshness stay visible). `POST /rates/refreshes` is an action: exception. | done (F5, ADR-0012) |
| `GET /occurrences`, `/occurrences/{id}`, `/occurrences/summary`, `GET /outlook` | Data sources `ledger_occurrences`, `ledger_occurrence` (F3, ADR-0010), `ledger_monthly_summary`, `ledger_outlook`. These are derived reports, not configuration; they stay read-only. The outlook is never a guarantee of money that is safe to spend, and the data source documentation says so. | done (F5, ADR-0012; `ledger_occurrence`: F3, ADR-0010) |
| `GET /payment-matches`, `/payment-matches/{id}` | Data sources `ledger_payment_matches` and `ledger_payment_match`, read-only. | done (F5, ADR-0012) |
| `GET /audit` | Data source `ledger_audit_entries` (filters, paging). | done (F5, ADR-0012) |
| `GET /bank-applications`, `GET /bank-applications/{application}/institutions`, `GET /bank-connections`, `GET /bank-connections/{id}` | Data sources `ledger_bank_applications`, `ledger_bank_institutions`, `ledger_bank_connections` and `ledger_bank_connection`: status and freshness of what is connected, so a configuration can depend on it. Balances and account identifier hints are not read at all, and the docs say the rest are bank-sourced facts (ADR-0013). | done |
| `GET /auth/methods` (public) | `ledger_auth_methods` data source (public information). | done (F5, ADR-0012) |
| `GET /merchants/sources` | `ledger_merchant_sources` data source: the vocabulary of merchant sources. | done (F5, ADR-0012) |
| `GET /transactions/{id}/merchant` | **Exception.** The merchant annotation of one bank transaction: a bank fact, read-only and never declared (see Decision 7). Merchants themselves are read through `ledger_merchant` data sources. | exception |
| `GET /openapi.json`, `GET /openapi.yaml` | Used by the provider itself: `GET /openapi.json` is the compatibility check in `Configure` (D18, ADR-0008); `GET /openapi.yaml` is not read. Neither is a resource. | done (F7) for `/openapi.json`; exception for `/openapi.yaml` |

### Exceptions, with the reason

| Operations | Reason |
| --- | --- |
| Bank connections: `POST /bank-connections`, `/complete`, `/{id}/reconnect`, `/{id}/refresh`, `/{id}/disconnect` | **Consent flow.** Connecting a bank needs the person at the bank's own page, and the redirect returns a one-time code. Terraform must not bypass or script consent, and a plan cannot express a flow that completes outside it. Refresh is an imperative action. The connection (a bank-sourced fact) is read through data sources only. |
| `GET /bank-connections/{id}/purge-preview`, `POST /bank-connections/{id}/purge` | **Deletes bank data** (go-ledger ADR-0111). No operation that deletes imported bank data becomes a resource or data source, and the preview only serves that action. |
| Bank-sourced facts: accounts, balances, transactions (and their match annotations; `GET /transactions/{id}/merchant` is named above) | **Bank facts.** Provider-supplied, kept separate from user corrections by design; never declared. Includes the read endpoints `GET /bank-accounts`, `GET /bank-accounts/{id}`, `GET /bank-accounts/{id}/balances`, `GET /transactions` and `GET /transactions/{id}` (go-ledger 92a9c06, ADR-0081); see Decision 7. |
| `POST /payment-matches` and `/confirm`, `/reject`, `/unmatch`, `/correct`, `/reverse`, `/unconfirm`, `/confirm-replacing`, `/reject-group`, `/unreject-group`; `POST /payment-matching/runs` | **Review workflow and actions over bank facts.** The match decisions are user corrections, but they are a person's decisions in a review queue (and an imperative run), not configuration to converge, even though go-ledger lists transactions with `GET /transactions` since 92a9c06 (Decision 7). Reads are data sources (F5). Revisit only if the operator decides otherwise. |
| `POST /merchants/{id}/merge` | **Action.** Merging folds one merchant into another and rewrites what refers to it; it is an event, not state to converge. Declare the merchants that should exist; merge them through the UI or API. |
| `PUT /transactions/{id}/merchant/review`, `DELETE /transactions/{id}/merchant/review`, `GET /transactions/{id}/merchant` | Merchant review decisions and the merchant annotation of a bank transaction: see the rows above and Decision 7. |
| `POST /auth/sign-in`, `/sign-in/second-factor`, `/sign-out`, `/reauthenticate`, `PUT /auth/password`, `GET/POST /auth/recovery-sign-in` | **Interactive sign-in and a person's own credentials.** Sessions, cookies and CSRF tokens belong to a browser; a person's own password change is theirs to make. Terraform authenticates with an API token and never with a session. |
| `/auth/two-factor` (status, TOTP enrolment, confirm, recovery codes, disable) | **Two-factor.** The TOTP secret and the recovery codes are shown once to the person and must not pass through state; enrolment needs a code from the person's authenticator. |
| `/auth/oidc/authorize`, `/callback`, `/link`, `/reauthenticate` | **Single sign-on.** Browser redirects to an identity provider; the link is the person's own, made interactively. (The OIDC provider *configuration* is in the blocked list above.) |
| `GET /auth/session`, `GET /auth/sessions`, `DELETE /auth/sessions/{id}` | **Sessions.** Transient per-browser state, not configuration; ending a session is the person's own action. |
| `GET/DELETE /auth/tokens`, `GET /auth/tokens/{id}` (session-only routes) | The session-only twins of `/tokens`. The provider authenticates with a token and so cannot use them; `/tokens` is used instead (F2). |
| `POST /mcp` | Protocol endpoint of the Model Context Protocol server, not a configuration object. |
| `POST /rates/refreshes` | Imperative action (refresh now); rates are provider-sourced data. |

## Decision

1. The table above is the coverage inventory. Resources are added by object, in the follow-up items below, each with import,
   docs, examples, offline unit tests and acceptance tests against the pinned local Ledger.
2. **Settings the API does not serve are not invented.** They are listed as blocked (B1) and the provider must not write
   Ledger's configuration files or call undocumented routes. Control raises the API work in go-ledger; the resource task
   follows when the endpoint and its OpenAPI description exist. This is a sequencing dependency, not a descope: the objects
   stay in scope (D18).
3. **State and secrets guidance** (also in the provider documentation as it grows):
   - Secrets are write-only (`*_wo` with `*_wo_version`, Terraform 1.11 or later) wherever Ledger accepts a value from the
     client. They never appear in plan or state, and never in a set.
   - **The one exception** is the API token that Ledger generates (D21): it is returned once, held as a `Computed`,
     `Sensitive` attribute and **is stored in Terraform state**. Protect and encrypt state, restrict who can read it, and
     prefer short-lived tokens with `expires_at`. Replacing the resource creates a new token and revokes the old one.
   - The provider's own token comes from the environment or a token file, not from a configuration literal (ADR-0001).
   - Never place banking credentials, account numbers, bank payloads, TOTP secrets or recovery codes in Terraform
     configuration, variables or state.
4. **Interactive prerequisites.** These things need a person first and Terraform cannot do them:
   - Create the first user and its **root token** on the host with Ledger's own command (`ledger token create --create
     administrator --root`); the provider then uses a token.
   - Sign in with a password (and second factor) to use any session-only route; the provider cannot.
   - Complete bank consent in the browser; the connection then exists and can be read.
   - Enrol two-factor and link single sign-on, if wanted, in the Ledger UI.
   - Creating or promoting administrators, re-enabling a disabled administrator and setting any password with a token
     need the root token of the root account (D32); other tokens get `root_token_required`.
   - A token acts within its owner's current role and grants, so the provider's token must hold the grants for the objects
     it manages (`commitments:write`, `organisation:write`, `users:write`, `tokens:write`, ...).
5. Merchants are covered by ADR-0007 (merged in PR #8). The merchant rows in the mapping above name the resources that cover them.
6. **Operation index and validator.** The index at the end has one row per operation of the OpenAPI document. `make
   inventory-check` (set `LEDGER_INVENTORY_SOURCE` to a go-ledger checkout at the commit above) fails when an operation is
   missing from the index, when the index names one the document does not serve, or when the counts disagree. `make test` runs the
   offline half: the index is well formed, has no duplicates and matches the stated counts.

7. **Bank read endpoints and purge (go-ledger 92a9c06).** go-ledger serves `GET /bank-accounts`, `GET /bank-accounts/{id}`, `GET /bank-accounts/{id}/balances`, `GET /transactions` and `GET /transactions/{id}`. They are bank facts, read-only and never declared, so they are exceptions with the bank-fact reason, the same as the bank-sourced facts already in the table; no resource or data source is added for them. The purge (`ledger purge connection`, go-ledger ADR-0082) is host-only and adds no operation. The review decisions and merchant annotations that were exceptions because the API had no transaction list stay exceptions: `GET /transactions` now lists bank facts, but a person's review decision is an action on a queue, not state a configuration converges. That the review actions stay exceptions is the maintainers' decision, and it applies until the operator decides otherwise. Whether a configuration may reference a bank transaction is an operator decision and is not taken here.

8. **Operations added up to go-ledger `cfc2a2b`.** The release of provider 0.1.1 changes no resource or data source, so none of the new operations is covered by it. Three kinds:
   - **Exceptions under reasons already in this record:** `POST /payment-matches/{id}/unreject` (review action, Decision 7), `POST /auth/sessions/end-others` (session action), `GET`, `PUT` and `DELETE /transactions/{id}/transfer-mark` (a person's decision over one bank transaction, Decision 7) and `GET /transactions/counts` (a count of bank facts).
   - **User-configurable settings** (D18 asks for them): the account purpose counting settings (`/bank-account-purposes`) and the person's purpose choice for a bank account (`/bank-accounts/{id}/purpose`), covered since ADR-0020.
   - **Read-only views:** `GET /attention`, `GET /cash-flow` and `GET /payment-matches/counts`, with the alerts and suggestions that were also open, are data sources since ADR-0021.

   Existing operations gained no request member, so what the resources write is unchanged. Several responses also gained members (among them the sign-in security fields of users, merchant usage, `used_by` of categories, labels and buckets, `next_due` of commitments, the last run of rules and the account purpose of bank accounts and the outlook); the data sources expose them since ADR-0021, with two omissions: the members that depend on the caller (see Decision 9) and the bank's description text in the evidence of the monthly summary, which would reach existing users' state by an upgrade alone (`ledger_payment_matches` gives it).

9. **The move to Ledger v0.1.4** (go-ledger `3f89e8b`, API 1.0.0).
   - **Four new operations, all exceptions:** `POST /payment-matches/reject-group` and `/unreject-group` are review actions (Decision 7). `GET /bank-connections/{id}/purge-preview` and `POST /bank-connections/{id}/purge` (go-ledger ADR-0111) serve the deletion of imported bank data, which never becomes a resource or data source.
   - **New request members, none of which the provider sends:** `removed_version` on `PUT /bank-accounts/{id}/purpose` and `PUT /transactions/{id}/transfer-mark` (a person's undo of a removal), and `merchant_version` on `POST /merchants/{id}/merge` (an action exception). The `X-Ledger-User` header concerns cookie sessions only; the provider uses a token. A purpose choice made again after a reset now continues from the removed one's version.
   - **Bank reading of the monthly summary:** `freshness.bank` has `reading`, `banks`, `banks_affected`, `accounts`, `bank_date` and `oldest_success_at` (go-ledger ADR-0119). `ledger_monthly_summary` exposes all six since ADR-0021, and `TestMonthlySummaryBankReading` reads them from the pinned Ledger.
   - **Bank connections:** `last_success_at` is exposed by the bank connection data sources (ADR-0013). `session_not_ended` is only in the answer of a disconnect, which the provider never calls.
   - **Outlook:** `accounts[].not_counted_reason` can be `disconnected` (go-ledger ADR-0112). The provider passes the value through and its description names it.
   - **Not exposed:** the payment match members `undo` and `undo_matches`. They depend on the calling person and serve the review actions.

10. **The move to the Ledger release after 0.1.7** (go-ledger `38eaf8c`, API 1.0.0), ADR-0022. 52 new operations: 13 are
    covered (budgets, sorting rules, contracts) and 39 are exceptions, each with its reason in the index. The new
    settings groups, the alert kinds among them, use the settings routes already listed.

11. **The move to Ledger 0.1.8** (go-ledger `ae372cd`, API 1.0.0), ADR-0022. The operation set is the same 246 as at `38eaf8c` (compared by method and path), so no row changes its mapping. The responses and filters that changed are read-only, and the provider's schemas do not change: `GET /transactions` takes `transfer=left_out` and its counts carry `own_transfer_left_out`; the cash flow's `transfer_detection.automatic` is true and `own_transfers_excluded` gains `by_assistant`, with both sides of an own-transfer pair the pairing finds left out; alerts carry `subject`, a name for a person to read, which the provider does not decode, so it stays out of state (ADR-0022 Decision 7). The descriptions of the cash flow follow Ledger 0.1.8.
12. **The move to Ledger 0.1.9** (go-ledger `eee1a716`, API 1.0.0), ADR-0023. 26 operations are new: expected income, salaries paid in parts and "paid from" are managed; the single days, the offers, the calculation for a form, the estimate, the outlook's items and the choice for one occurrence are exceptions.

## Follow-up work (one worker each)

- **F1** `ledger_user` and `ledger_user_password` (write-only) with data sources; destroy disables. Done: ADR-0014.
- **F2** `ledger_api_token` (state exception, replace-on-change) and `ledger_api_token`/`ledger_api_tokens` data sources; root-token prerequisite tests. Done: ADR-0015.
- **F3** `ledger_deferral_plan`, `ledger_deferral_plan_adjustment`, history data source, and a way to find an occurrence. Done: ADR-0010.
- **F4** `ledger_manual_payment` and `ledger_occurrence_status_override`. **Done** (ADR-0011).
- **F5** (done, ADR-0012) Read-only data sources: `ledger_merchant_sources` (`GET /merchants/sources`), me, grants, auth methods, exchange rates and status, occurrences, monthly summary, outlook,
  payment matches, audit entries.
- **F6** Read-only bank data sources: applications, institutions, connections (freshness and status visible). Done: ADR-0013.
- **F7** Compatibility check in `Configure`: read `info.version` from the served OpenAPI document, fail on an unsupported
  major, warn on a newer minor. **Done** (ADR-0008); the harness checks the exact pin (ADR-0002).
- **F8** Client reliability: idempotent-read retries (D17, at most 3 with backoff) and timeouts, shared by all resources.
- **TS1** (done, ADR-0016) The settings group resources (`ledger_settings_reporting`, `_banking`, `_rates`, `_merchant_enrichment`, `_auth`, `_oidc`, `_pulse`, `_mcp`, `_logging`, `_alerts`) and the data source `ledger_deployment_settings`.
- **TS2** (done, ADR-0018) `ledger_bank_application` (imported by name or identifier) on go-ledger S7. **TS3** (done, ADR-0017) `ledger_decision_provider`, `ledger_decision_task`, `ledger_decision_consent` and their data sources. **TS4** (done, ADR-0019) `ledger_rule` and the data sources `ledger_rule` and `ledger_rules`.
- **B1** (remaining: none of the named groups) Settings, rules, provider and model settings, authentication options, bank integration settings, Pulse: settings groups, decision resources, bank applications and rules are done (TS1, TS3, TS2, TS4); the rest is **blocked on
  go-ledger API endpoints or follow-up tasks**. Control should ask for the API per group (provider/model settings; app and planning
  settings; authentication options; bank integration settings; Pulse and operations) before the matching resource tasks.

## Operation index

Derived against go-ledger `work` at `eee1a716f08073f3f00137ca12ee150040f7f3ff`: **272 operations on 193 paths**. One row per
operation; the status is the first word (`done`, `follow-up` or `exception`).

| Operation | Mapping | Status |
| --- | --- | --- |
| `GET /openapi.json` | read by the provider in `Configure` (compatibility check, ADR-0008), not a resource | done (F7) |
| `GET /openapi.yaml` | the same document in YAML; the provider reads only the JSON one, not a resource | exception (not read by the provider) |
| `GET /me` | data source `ledger_me` | done (F5, ADR-0012) |
| `GET /grants` | data source `ledger_grants` | done (F5, ADR-0012) |
| `GET /audit` | data source `ledger_audit_entries` | done (F5, ADR-0012) |
| `GET /users` | data sources `ledger_user`, `ledger_users` | done (ADR-0014) |
| `POST /users` | `ledger_user` (no delete: destroy disables) | done (ADR-0014) |
| `GET /users/{id}` | data sources `ledger_user`, `ledger_users` | done (ADR-0014) |
| `PATCH /users/{id}` | `ledger_user` (no delete: destroy disables) | done (ADR-0014) |
| `GET /commitments` | data source `ledger_commitments` (ADR-0006) | done |
| `POST /commitments` | `ledger_commitment` and its data source (ADR-0006) | done |
| `GET /commitments/{id}` | `ledger_commitment` and its data source (ADR-0006) | done |
| `PATCH /commitments/{id}` | `ledger_commitment` and its data source (ADR-0006) | done |
| `DELETE /commitments/{id}` | `ledger_commitment` and its data source (ADR-0006) | done |
| `PUT /users/{id}/password` | `ledger_user_password`, write-only | done (ADR-0014) |
| `POST /auth/sign-in` | interactive sign-in or the person's own credentials (password, recovery sign-in, reauthentication) | exception |
| `POST /auth/sign-in/second-factor` | interactive sign-in or the person's own credentials (password, recovery sign-in, reauthentication) | exception |
| `POST /auth/sign-out` | interactive sign-in or the person's own credentials (password, recovery sign-in, reauthentication) | exception |
| `GET /auth/session` | session: transient per-browser state, not configuration | exception |
| `GET /auth/sessions` | session: transient per-browser state, not configuration | exception |
| `DELETE /auth/sessions/{id}` | session: ends one of the signed-in person's own browser sessions; transient state, not configuration | exception |
| `POST /auth/reauthenticate` | interactive sign-in or the person's own credentials (password, recovery sign-in, reauthentication) | exception |
| `PUT /auth/password` | interactive sign-in or the person's own credentials (password, recovery sign-in, reauthentication) | exception |
| `GET /auth/methods` | data source `ledger_auth_methods` | done (F5, ADR-0012) |
| `GET /auth/oidc/authorize` | single sign-on: browser redirects to an identity provider, made interactively | exception |
| `GET /auth/oidc/callback` | single sign-on: browser redirects to an identity provider, made interactively | exception |
| `GET /auth/oidc/link` | single sign-on: browser redirects to an identity provider, made interactively | exception |
| `POST /auth/oidc/link` | single sign-on: browser redirects to an identity provider, made interactively | exception |
| `DELETE /auth/oidc/link` | single sign-on: browser redirects to an identity provider, made interactively | exception |
| `POST /auth/oidc/reauthenticate` | single sign-on: browser redirects to an identity provider, made interactively | exception |
| `GET /auth/recovery-sign-in` | interactive sign-in or the person's own credentials (password, recovery sign-in, reauthentication) | exception |
| `POST /auth/recovery-sign-in` | interactive sign-in or the person's own credentials (password, recovery sign-in, reauthentication) | exception |
| `GET /auth/two-factor` | two-factor: the TOTP secret and recovery codes are shown once to the person and must not pass through state | exception |
| `DELETE /auth/two-factor` | two-factor: the TOTP secret and recovery codes are shown once to the person and must not pass through state | exception |
| `POST /auth/two-factor/totp` | two-factor: the TOTP secret and recovery codes are shown once to the person and must not pass through state | exception |
| `POST /auth/two-factor/totp/confirm` | two-factor: the TOTP secret and recovery codes are shown once to the person and must not pass through state | exception |
| `POST /auth/two-factor/recovery-codes` | two-factor: the TOTP secret and recovery codes are shown once to the person and must not pass through state | exception |
| `GET /occurrences` | data source `ledger_occurrences` | done (F5, ADR-0012) |
| `GET /occurrences/summary` | data source `ledger_monthly_summary` | done (F5, ADR-0012) |
| `GET /occurrences/{id}` | data source `ledger_occurrence` (by id, or by commitment and month) | done (F3, ADR-0010) |
| `GET /outlook` | data source `ledger_outlook` | done (F5, ADR-0012) |
| `GET /auth/tokens` | session-only twin of `/tokens`; the provider authenticates with a token and uses `/tokens` | exception |
| `POST /auth/tokens` | `ledger_api_token` create (the one route a bearer token may use; needs the root token) | done (F2, ADR-0015) |
| `GET /auth/tokens/{id}` | session-only twin of `/tokens`; the provider authenticates with a token and uses `/tokens` | exception |
| `DELETE /auth/tokens/{id}` | session-only twin of `/tokens`; the provider authenticates with a token and uses `/tokens` | exception |
| `GET /tokens` | metadata-only data sources `ledger_api_token`, `ledger_api_tokens` | done (F2, ADR-0015) |
| `GET /tokens/{id}` | metadata-only data source `ledger_api_tokens` | done (F2, ADR-0015) |
| `DELETE /tokens/{id}` | `ledger_api_token` destroy (revoke) | done (F2, ADR-0015) |
| `GET /occurrences/{id}/manual-payments` | data source of recorded payments, with `ledger_manual_payment` | done (F4) |
| `POST /occurrences/{id}/manual-payments` | `ledger_manual_payment` (replace on change) | done (F4) |
| `GET /occurrences/{id}/manual-payments/{payment_id}` | data source of recorded payments, with `ledger_manual_payment` | done (F4) |
| `DELETE /occurrences/{id}/manual-payments/{payment_id}` | `ledger_manual_payment` (replace on change) | done (F4) |
| `PUT /occurrences/{id}/status-override` | `ledger_occurrence_status_override` | done (F4) |
| `DELETE /occurrences/{id}/status-override` | `ledger_occurrence_status_override` | done (F4) |
| `GET /payment-matches` | data source `ledger_payment_matches` | done (F5, ADR-0012) |
| `POST /payment-matches` | review workflow or run over bank transactions: a person's decision over a bank transaction (see Decision 7); decisions in a queue, not state to converge | exception |
| `GET /payment-matches/{id}` | data source `ledger_payment_match` | done (F5, ADR-0012) |
| `POST /payment-matches/{id}/confirm` | review workflow or run over bank transactions: a person's decision over a bank transaction (see Decision 7); decisions in a queue, not state to converge | exception |
| `POST /payment-matches/{id}/reject` | review workflow or run over bank transactions: a person's decision over a bank transaction (see Decision 7); decisions in a queue, not state to converge | exception |
| `POST /payment-matches/{id}/unmatch` | review workflow or run over bank transactions: a person's decision over a bank transaction (see Decision 7); decisions in a queue, not state to converge | exception |
| `POST /payment-matches/{id}/correct` | review workflow or run over bank transactions: a person's decision over a bank transaction (see Decision 7); decisions in a queue, not state to converge | exception |
| `POST /payment-matches/{id}/reverse` | review workflow or run over bank transactions: a person's decision over a bank transaction (see Decision 7); decisions in a queue, not state to converge | exception |
| `POST /payment-matches/{id}/unconfirm` | review workflow or run over bank transactions: a person's decision over a bank transaction (see Decision 7); decisions in a queue, not state to converge | exception |
| `POST /payment-matches/{id}/confirm-replacing` | review workflow or run over bank transactions: a person's decision over a bank transaction (see Decision 7); decisions in a queue, not state to converge | exception |
| `GET /bank-applications` | data source `ledger_bank_applications` (stored and configured applications, with source, enabled, key fingerprint and apply state) | done (list extended in TS2, ADR-0018) |
| `POST /bank-applications` | resource `ledger_bank_application` (create; the key is write-only) | done (TS2, ADR-0018) |
| `GET /bank-applications/{application}` | resource `ledger_bank_application` (read, import by name) | done (TS2, ADR-0018) |
| `PATCH /bank-applications/{application}` | resource `ledger_bank_application` (update, rename in place, key replacement by version) | done (TS2, ADR-0018) |
| `DELETE /bank-applications/{application}` | resource `ledger_bank_application` (destroy; refused while connections exist) | done (TS2, ADR-0018) |
| `GET /bank-applications/{application}/institutions` | data source `ledger_bank_institutions` | done |
| `GET /bank-connections` | data source `ledger_bank_connections` | done |
| `POST /bank-connections` | consent flow or imperative action on a bank connection; Terraform must not script consent | exception |
| `POST /bank-connections/complete` | consent flow or imperative action on a bank connection; Terraform must not script consent | exception |
| `GET /bank-connections/{id}` | data source `ledger_bank_connection` | done |
| `POST /bank-connections/{id}/reconnect` | consent flow or imperative action on a bank connection; Terraform must not script consent | exception |
| `POST /bank-connections/{id}/refresh` | consent flow or imperative action on a bank connection; Terraform must not script consent | exception |
| `POST /bank-connections/{id}/disconnect` | consent flow or imperative action on a bank connection; Terraform must not script consent | exception |
| `GET /bank-connections/{id}/purge-preview` | what deleting a bank and its stored data would do; it only serves that action (Decision 9) | exception |
| `POST /bank-connections/{id}/purge` | deletes imported bank data (go-ledger ADR-0111); no operation that deletes bank data is managed (Decision 9) | exception |
| `POST /mcp` | Model Context Protocol endpoint, not a configuration object | exception |
| `POST /payment-matching/runs` | review workflow or run over bank transactions: a person's decision over a bank transaction (see Decision 7); decisions in a queue, not state to converge | exception |
| `GET /payment-matching/runs/latest` | the outcome of the latest imperative matching run (see `POST /payment-matching/runs`): a changing record of an action, not configuration; no data source | exception |
| `GET /merchants/sources` | data source `ledger_merchant_sources` (provider vocabulary of merchant sources, read-only) | done (F5, ADR-0012) |
| `GET /bank-accounts` | bank fact: imported accounts with their balances and freshness; never declared (see Decision 7) | exception |
| `GET /bank-accounts/{id}` | bank fact: one imported account; never declared (see Decision 7) | exception |
| `GET /bank-accounts/{id}/balances` | bank fact: balance snapshots of an account; never declared (see Decision 7) | exception |
| `GET /transactions` | bank fact: imported bank transactions; never declared (see Decision 7) | exception |
| `GET /transactions/{id}` | bank fact: one imported bank transaction; never declared (see Decision 7) | exception |
| `GET /transactions/{id}/merchant` | bank fact: the merchant annotation of a bank transaction; read through the merchant data sources of ADR-0007 where it matters | exception |
| `PUT /transactions/{id}/merchant/review` | review decision over a bank transaction: a person's decision over a bank transaction (see Decision 7) | exception |
| `DELETE /transactions/{id}/merchant/review` | review decision over a bank transaction: a person's decision over a bank transaction (see Decision 7) | exception |
| `GET /merchants` | `ledger_merchant`, `ledger_merchant` and `ledger_merchants` data sources (ADR-0007, PR #8) | done |
| `POST /merchants` | `ledger_merchant`, `ledger_merchant` and `ledger_merchants` data sources (ADR-0007, PR #8) | done |
| `GET /merchants/{id}` | `ledger_merchant`, `ledger_merchant` and `ledger_merchants` data sources (ADR-0007, PR #8) | done |
| `PATCH /merchants/{id}` | `ledger_merchant`, `ledger_merchant` and `ledger_merchants` data sources (ADR-0007, PR #8) | done |
| `DELETE /merchants/{id}` | `ledger_merchant`, `ledger_merchant` and `ledger_merchants` data sources (ADR-0007, PR #8) | done |
| `POST /merchants/{id}/archive` | `archived` attribute of `ledger_merchant` (ADR-0007, PR #8) | done |
| `POST /merchants/{id}/unarchive` | `archived` attribute of `ledger_merchant` (ADR-0007, PR #8) | done |
| `POST /merchants/{id}/aliases` | `ledger_merchant_alias` (ADR-0007, PR #8) | done |
| `DELETE /merchants/{id}/aliases/{alias_id}` | `ledger_merchant_alias` (ADR-0007, PR #8) | done |
| `POST /merchants/{id}/merge` | action: merging destroys one merchant and rewrites references; it is not state to converge | exception |
| `GET /rates` | data source `ledger_exchange_rates` | done (F5, ADR-0012) |
| `GET /rates/status` | data source `ledger_rates_status` | done (F5, ADR-0012) |
| `POST /rates/refreshes` | imperative action (refresh now); rates are provider-sourced data | exception |
| `GET /deferral-plans` | data sources `ledger_deferral_plan`, `ledger_deferral_plans` (ADR-0010) | done |
| `POST /deferral-plans` | `ledger_deferral_plan` (create, revise) (ADR-0010) | done |
| `GET /deferral-plans/{id}` | data sources `ledger_deferral_plan`, `ledger_deferral_plans` (ADR-0010) | done |
| `PATCH /deferral-plans/{id}` | `ledger_deferral_plan` (create, revise) (ADR-0010) | done |
| `POST /deferral-plans/{id}/undo` | `ledger_deferral_plan` destroy (undo) (ADR-0010) | done |
| `GET /deferral-plans/{id}/history` | data source of a plan's history (ADR-0010) | done |
| `POST /deferral-plans/{id}/adjustments` | `ledger_deferral_plan_adjustment` (create, destroy) (ADR-0010) | done |
| `DELETE /deferral-plans/{id}/adjustments/{adjustment_id}` | `ledger_deferral_plan_adjustment` (create, destroy) (ADR-0010) | done |
| `POST /deferral-plans/{id}/adjustments/{adjustment_id}/paid` | `paid` attribute of `ledger_deferral_plan_adjustment` (true calls `/paid`, false calls `/unpaid`); user data, not a bank fact (ADR-0010) | done |
| `POST /deferral-plans/{id}/adjustments/{adjustment_id}/unpaid` | `paid` attribute of `ledger_deferral_plan_adjustment` (true calls `/paid`, false calls `/unpaid`); user data, not a bank fact (ADR-0010) | done |
| `GET /categories` | `ledger_category` and data sources (ADR-0004) | done |
| `POST /categories` | `ledger_category` (ADR-0004) | done |
| `GET /categories/{id}` | `ledger_category` and data sources (ADR-0004) | done |
| `PATCH /categories/{id}` | `ledger_category` (ADR-0004) | done |
| `DELETE /categories/{id}` | `ledger_category` (ADR-0004) | done |
| `POST /categories/{id}/archive` | `archived` attribute of `ledger_category` (ADR-0004) | done |
| `POST /categories/{id}/unarchive` | `archived` attribute of `ledger_category` (ADR-0004) | done |
| `GET /labels` | `ledger_label` and data sources (ADR-0004) | done |
| `POST /labels` | `ledger_label` (ADR-0004) | done |
| `GET /labels/{id}` | `ledger_label` and data sources (ADR-0004) | done |
| `PATCH /labels/{id}` | `ledger_label` (ADR-0004) | done |
| `DELETE /labels/{id}` | `ledger_label` (ADR-0004) | done |
| `POST /labels/{id}/archive` | `archived` attribute of `ledger_label` (ADR-0004) | done |
| `POST /labels/{id}/unarchive` | `archived` attribute of `ledger_label` (ADR-0004) | done |
| `GET /buckets` | `ledger_bucket` and data sources (ADR-0004) | done |
| `POST /buckets` | `ledger_bucket` (ADR-0004) | done |
| `GET /buckets/{id}` | `ledger_bucket` and data sources (ADR-0004) | done |
| `PATCH /buckets/{id}` | `ledger_bucket` (ADR-0004) | done |
| `DELETE /buckets/{id}` | `ledger_bucket` (ADR-0004) | done |
| `POST /buckets/{id}/archive` | `archived` attribute of `ledger_bucket` (ADR-0004) | done |
| `POST /buckets/{id}/unarchive` | `archived` attribute of `ledger_bucket` (ADR-0004) | done |
| `GET /buckets/{id}/members` | data source of members | done |
| `PUT /buckets/{id}/members/{object_type}/{object_id}` | `ledger_bucket_member` (ADR-0004) | done |
| `DELETE /buckets/{id}/members/{object_type}/{object_id}` | `ledger_bucket_member` (ADR-0004) | done |
| `GET /organisation/{object_type}/{object_id}` | `ledger_object_organisation`, `ledger_category_assignment`, `ledger_label_assignment` (ADR-0004) | done |
| `PUT /organisation/{object_type}/{object_id}/category` | `ledger_object_organisation`, `ledger_category_assignment`, `ledger_label_assignment` (ADR-0004) | done |
| `DELETE /organisation/{object_type}/{object_id}/category` | `ledger_object_organisation`, `ledger_category_assignment`, `ledger_label_assignment` (ADR-0004) | done |
| `PUT /organisation/{object_type}/{object_id}/labels/{label_id}` | `ledger_object_organisation`, `ledger_category_assignment`, `ledger_label_assignment` (ADR-0004) | done |
| `DELETE /organisation/{object_type}/{object_id}/labels/{label_id}` | `ledger_object_organisation`, `ledger_category_assignment`, `ledger_label_assignment` (ADR-0004) | done |
| `GET /settings` | a listing of the groups; each `ledger_settings_<group>` reads its own group by name, so no resource calls it | exception |
| `GET /settings/deployment` | data source `ledger_deployment_settings` (read-only; secrets only set or unset) | done (TS1, ADR-0016) |
| `GET /settings/{group}` | the ten `ledger_settings_<group>` resources (read, import) | done (TS1, ADR-0016) |
| `PATCH /settings/{group}` | the ten `ledger_settings_<group>` resources (create and update, write-only secrets, `reclassify` on reporting) | done (TS1, ADR-0016) |
| `DELETE /settings/{group}` | the ten `ledger_settings_<group>` resources (destroy resets the group) | done (TS1, ADR-0016) |
| `GET /rules` | data sources `ledger_rule` (by id or name) and `ledger_rules` (ADR-0019) | done (TS4, ADR-0019) |
| `POST /rules` | `ledger_rule` (create; a confirming rule is a sensitive write, root token) (ADR-0019) | done (TS4, ADR-0019) |
| `GET /rules/{id}` | `ledger_rule` (read, import) and the data source `ledger_rule` (ADR-0019) | done (TS4, ADR-0019) |
| `PATCH /rules/{id}` | `ledger_rule` (update; only changed members are sent) (ADR-0019) | done (TS4, ADR-0019) |
| `DELETE /rules/{id}` | `ledger_rule` (destroy deletes; archive to keep the rule) (ADR-0019) | done (TS4, ADR-0019) |
| `POST /rules/{id}/archive` | `archived` attribute of `ledger_rule` (ADR-0019) | done (TS4, ADR-0019) |
| `POST /rules/{id}/unarchive` | `archived` attribute of `ledger_rule` (a confirming rule: sensitive write) (ADR-0019) | done (TS4, ADR-0019) |
| `POST /rules/evaluate` | dry run, used by `ledger_rule` at plan time to report a compile error with its line and column; nothing is stored, so it is not a resource (ADR-0019) | done (TS4, ADR-0019; used, not a resource) |
| `GET /decision-providers` | the fixed set of providers is known to the provider (`name` is validated against it); each is read through its own route by `ledger_decision_provider` and its data source | done (TS3, ADR-0017) |
| `GET /decision-providers/{provider}` | `ledger_decision_provider` | done (TS3, ADR-0017) |
| `PATCH /decision-providers/{provider}` | `ledger_decision_provider` (`api_key` write-only) | done (TS3, ADR-0017) |
| `DELETE /decision-providers/{provider}` | `ledger_decision_provider` (destroy resets it) | done (TS3, ADR-0017) |
| `GET /decision-tasks` | the fixed set of tasks is known to the provider (`name` is validated against it); each is read through its own route by `ledger_decision_task` and its data source | done (TS3, ADR-0017) |
| `GET /decision-tasks/{task}` | `ledger_decision_task` (with the computed `effective_fields` and `effective_fields_by_route`) | done (TS3, ADR-0017) |
| `PATCH /decision-tasks/{task}` | `ledger_decision_task` | done (TS3, ADR-0017) |
| `DELETE /decision-tasks/{task}` | `ledger_decision_task` (destroy resets it) | done (TS3, ADR-0017) |
| `GET /decision-consents` | `ledger_decision_consent` (import by id), data sources `ledger_decision_consent` and `ledger_decision_consents` | done (TS3, ADR-0017) |
| `POST /decision-consents` | `ledger_decision_consent` (a consent is never edited) | done (TS3, ADR-0017) |
| `GET /decision-consents/{id}` | `ledger_decision_consent` | done (TS3, ADR-0017) |
| `POST /decision-consents/{id}/revoke` | `ledger_decision_consent` (destroy revokes) | done (TS3, ADR-0017) |
| `GET /suggestions` | data source `ledger_suggestions` (ADR-0021) | done |
| `GET /suggestions/{id}` | data source `ledger_suggestion` (ADR-0021) | done |
| `POST /suggestions/{id}/accept` | review workflow: a person's decision on a queued suggestion, an action rather than state to converge (like the payment-match decisions) | exception |
| `POST /suggestions/{id}/correct` | review workflow: a person's decision on a queued suggestion, an action rather than state to converge | exception |
| `POST /suggestions/{id}/reject` | review workflow: a person's decision on a queued suggestion, an action rather than state to converge | exception |
| `POST /suggestions/{id}/revert` | review workflow: a person's decision on a queued suggestion, an action rather than state to converge | exception |
| `GET /alerts` | data source `ledger_alerts` (ADR-0021) | done |
| `GET /alerts/{id}` | data source `ledger_alert` (ADR-0021) | done |
| `POST /alerts/{id}/dismiss` | a person's action on an alert, not state to converge | exception |
| `POST /auth/sessions/end-others` | session: ends the signed-in person's other browser sessions; an action on transient state, not configuration | exception |
| `POST /payment-matches/{id}/unreject` | review workflow: a person's decision over a bank transaction (see Decision 7); decisions in a queue, not state to converge | exception |
| `POST /payment-matches/reject-group` | review workflow: a person's decision over bank transactions (see Decision 7); decisions in a queue, not state to converge | exception |
| `POST /payment-matches/unreject-group` | review workflow: a person's decision over bank transactions (see Decision 7); decisions in a queue, not state to converge | exception |
| `GET /transactions/{id}/transfer-mark` | the person's own-transfer mark on one bank transaction: a decision over a bank transaction (see Decisions 7 and 8) | exception |
| `PUT /transactions/{id}/transfer-mark` | the person's own-transfer mark on one bank transaction: a decision over a bank transaction (see Decisions 7 and 8) | exception |
| `DELETE /transactions/{id}/transfer-mark` | the person's own-transfer mark on one bank transaction: a decision over a bank transaction (see Decisions 7 and 8) | exception |
| `GET /transactions/counts` | a count of imported bank transactions: bank facts, like `GET /transactions` (see Decision 7) | exception |
| `GET /bank-account-purposes` | data source `ledger_bank_account_purposes`; read by `ledger_bank_account_purpose_counting` (ADR-0020) | done (ADR-0020) |
| `PUT /bank-account-purposes/{purpose}` | `ledger_bank_account_purpose_counting` (ADR-0020) | done (ADR-0020) |
| `DELETE /bank-account-purposes/{purpose}` | `ledger_bank_account_purpose_counting` destroy (ADR-0020) | done (ADR-0020) |
| `GET /bank-accounts/{id}/purpose` | `ledger_bank_account_purpose` (read, import) (ADR-0020) | done (ADR-0020) |
| `PUT /bank-accounts/{id}/purpose` | `ledger_bank_account_purpose` (ADR-0020) | done (ADR-0020) |
| `DELETE /bank-accounts/{id}/purpose` | `ledger_bank_account_purpose` destroy (ADR-0020) | done (ADR-0020) |
| `GET /attention` | data source `ledger_attention` (ADR-0021) | done |
| `GET /cash-flow` | data source `ledger_cash_flow` (ADR-0021) | done |
| `GET /payment-matches/counts` | data source `ledger_payment_match_counts` (ADR-0021) | done |
| `GET /budgets` | `ledger_budget` and the data sources `ledger_budget` and `ledger_budgets` (ADR-0022) | done (ADR-0022) |
| `POST /budgets` | `ledger_budget` (ADR-0022) | done (ADR-0022) |
| `GET /budgets/{id}` | `ledger_budget` and the data sources `ledger_budget` and `ledger_budgets` (ADR-0022) | done (ADR-0022) |
| `PATCH /budgets/{id}` | `ledger_budget` (ADR-0022) | done (ADR-0022) |
| `DELETE /budgets/{id}` | `ledger_budget` (ADR-0022) | done (ADR-0022) |
| `GET /sorting-rules` | `ledger_sorting_rule` and the data sources `ledger_sorting_rule` and `ledger_sorting_rules` (ADR-0022) | done (ADR-0022) |
| `POST /sorting-rules` | `ledger_sorting_rule` (ADR-0022) | done (ADR-0022) |
| `GET /sorting-rules/{id}` | `ledger_sorting_rule` and the data sources `ledger_sorting_rule` and `ledger_sorting_rules` (ADR-0022) | done (ADR-0022) |
| `PATCH /sorting-rules/{id}` | `ledger_sorting_rule` (ADR-0022) | done (ADR-0022) |
| `DELETE /sorting-rules/{id}` | `ledger_sorting_rule` (ADR-0022) | done (ADR-0022) |
| `GET /commitments/{id}/contract` | `ledger_commitment_contract` (ADR-0022) | done (ADR-0022) |
| `PUT /commitments/{id}/contract` | `ledger_commitment_contract` (ADR-0022) | done (ADR-0022) |
| `DELETE /commitments/{id}/contract` | `ledger_commitment_contract` (ADR-0022) | done (ADR-0022) |
| `GET /expected-incomes` | data source `ledger_expected_incomes` | done (ADR-0023) |
| `POST /expected-incomes` | `ledger_expected_income` | done (ADR-0023) |
| `GET /expected-incomes/{id}` | `ledger_expected_income` and its data source | done (ADR-0023) |
| `PATCH /expected-incomes/{id}` | `ledger_expected_income` | done (ADR-0023) |
| `DELETE /expected-incomes/{id}` | `ledger_expected_income` | done (ADR-0023) |
| `GET /expected-income-splits` | data source `ledger_expected_income_splits` | done (ADR-0023) |
| `POST /expected-income-splits` | `ledger_expected_income_split` | done (ADR-0023) |
| `POST /expected-income-splits/amounts` | a calculation for a form; stores nothing. The resource reads the amounts of the saved salary | exception |
| `GET /expected-income-splits/{id}` | `ledger_expected_income_split` and its data source | done (ADR-0023) |
| `PATCH /expected-income-splits/{id}` | `ledger_expected_income_split` | done (ADR-0023) |
| `DELETE /expected-income-splits/{id}` | `ledger_expected_income_split` | done (ADR-0023) |
| `GET /expected-income-days` | the single days, their arrivals and answers are the person's daily use, not configuration (ADR-0023) | exception |
| `PUT /expected-incomes/{id}/days/{scheduled_date}/decision` | the single days, their arrivals and answers are the person's daily use, not configuration (ADR-0023) | exception |
| `DELETE /expected-incomes/{id}/days/{scheduled_date}/decision` | the single days, their arrivals and answers are the person's daily use, not configuration (ADR-0023) | exception |
| `PUT /expected-incomes/{id}/days/{scheduled_date}/arrivals/{transaction_id}` | the single days, their arrivals and answers are the person's daily use, not configuration (ADR-0023) | exception |
| `DELETE /expected-incomes/{id}/days/{scheduled_date}/arrivals/{transaction_id}` | the single days, their arrivals and answers are the person's daily use, not configuration (ADR-0023) | exception |
| `GET /expected-income-offers` | a review queue of regular income found in bank transactions (see Decision 7); declare the income with `ledger_expected_income` instead | exception |
| `PUT /expected-income-offers/{key}/dismissal` | a review queue of regular income found in bank transactions (see Decision 7); declare the income with `ledger_expected_income` instead | exception |
| `DELETE /expected-income-offers/{key}/dismissal` | a review queue of regular income found in bank transactions (see Decision 7); declare the income with `ledger_expected_income` instead | exception |
| `GET /estimate` | a view computed from balances, bank transactions and open payments that changes daily; no data source, so that it does not reach state (ADR-0023) | exception |
| `GET /outlook/items` | a view computed from balances, bank transactions and open payments that changes daily; no data source, so that it does not reach state (ADR-0023) | exception |
| `GET /commitments/{id}/paid-from` | `paid_from` of `ledger_commitment` | done (ADR-0023) |
| `PUT /commitments/{id}/paid-from` | `paid_from` of `ledger_commitment` | done (ADR-0023) |
| `DELETE /commitments/{id}/paid-from` | `paid_from` of `ledger_commitment` | done (ADR-0023) |
| `PUT /occurrences/{id}/paid-from` | the choice for one occurrence only is daily use (ADR-0023) | exception |
| `DELETE /occurrences/{id}/paid-from` | the choice for one occurrence only is daily use (ADR-0023) | exception |
| `POST /sorting-rules/preview` | a dry run over stored bank transactions for the person writing a rule; its answer quotes bank facts | exception |
| `GET /sorting-rules/proposals` | questions Ledger asks the person about a choice just made: a review queue (see Decision 7) | exception |
| `GET /sorting-runs` | a run of the rules over stored transactions: a one-time action a person starts, previews and undoes, not state to converge | exception |
| `POST /sorting-runs` | a run of the rules over stored transactions: a one-time action a person starts, previews and undoes, not state to converge | exception |
| `POST /sorting-runs/preview` | a run of the rules over stored transactions: a one-time action a person starts, previews and undoes, not state to converge | exception |
| `GET /sorting-runs/{id}` | a run of the rules over stored transactions: a one-time action a person starts, previews and undoes, not state to converge | exception |
| `GET /sorting-runs/{id}/changes` | a run of the rules over stored transactions: a one-time action a person starts, previews and undoes, not state to converge | exception |
| `POST /sorting-runs/{id}/stop` | a run of the rules over stored transactions: a one-time action a person starts, previews and undoes, not state to converge | exception |
| `POST /sorting-runs/{id}/undo` | a run of the rules over stored transactions: a one-time action a person starts, previews and undoes, not state to converge | exception |
| `GET /sorting-results` | what rules and the assistant gave single bank transactions: derived from bank facts (see Decision 7) | exception |
| `POST /suggestion-runs` | a model run the person starts, watches or stops: an action, not state to converge | exception |
| `GET /suggestion-runs/latest` | a model run the person starts, watches or stops: an action, not state to converge | exception |
| `GET /suggestion-runs/preview` | a model run the person starts, watches or stops: an action, not state to converge | exception |
| `POST /suggestion-runs/{id}/stop` | a model run the person starts, watches or stops: an action, not state to converge | exception |
| `PUT /transactions/{id}/details/{field}` | the person's correction of how one bank transaction reads: a decision over a bank fact (see Decision 7) | exception |
| `DELETE /transactions/{id}/details/{field}` | the person's correction of how one bank transaction reads: a decision over a bank fact (see Decision 7) | exception |
| `PUT /transactions/{id}/fee-of` | the person's correction of how one bank transaction reads: a decision over a bank fact (see Decision 7) | exception |
| `DELETE /transactions/{id}/fee-of` | the person's correction of how one bank transaction reads: a decision over a bank fact (see Decision 7) | exception |
| `POST /transactions/{id}/question/answer` | answering a question of the assistant about one bank transaction: a review action (see Decision 7) | exception |
| `GET /assistant` | the state of the assistant (availability, usage, cost): changes by itself and is not configuration. The configuration is `ledger_settings_assistant` (ADR-0022) | exception |
| `GET /assistant/questions` | a review queue about bank transactions (see Decision 7); `ledger_attention.assistant_questions` counts it | exception |
| `GET /assistant/consent` | the consent to send data to the assistant is given by the person in Ledger, which shows what would be sent first (ADR-0022, Decision 6) | exception |
| `POST /assistant/consent` | an interactive consent: the person reads what is sent and accepts it in Ledger (ADR-0022, Decision 6) | exception |
| `POST /assistant/consent/revoke` | the person's withdrawal of that consent, an action in Ledger (ADR-0022, Decision 6) | exception |
| `GET /merchants/{id}/logo` | a picture Ledger fetched, not configuration; `ledger_merchant.domain` and `ledger_settings_logos` decide what is fetched | exception |
| `DELETE /merchants/{id}/logo` | removing a stored picture: a person's action in Ledger | exception |
| `POST /merchants/{id}/logo/refresh` | fetching the picture again is an action | exception |
| `GET /spending` | a report computed from bank transactions; no data source, so that amounts from the bank do not reach state (ADR-0022, Decision 7) | exception |
| `GET /recurring-costs` | a report computed from payments; no data source, for the same reason (ADR-0022, Decision 7) | exception |
| `GET /commitment-proposals` | a review queue of commitments Ledger found in bank transactions (see Decision 7) | exception |
| `POST /commitment-proposals/{id}/accept` | review workflow: accepting a proposal is the person's decision; declare the commitment with `ledger_commitment` instead | exception |
| `POST /commitment-proposals/{id}/dismiss` | review workflow: a person's decision on a proposal | exception |
| `GET /alert-kinds` | the kinds of alert with the sentence saying when each is raised, for the settings page; each kind's settings are `ledger_settings_alert_kind` (ADR-0022) | exception |
| `GET /jobs` | the background jobs, their runs and log lines: operational state, not configuration. How long runs are kept is `ledger_settings_jobs` (ADR-0022) | exception |
| `GET /jobs/{job}` | the background jobs, their runs and log lines: operational state, not configuration. How long runs are kept is `ledger_settings_jobs` (ADR-0022) | exception |
| `GET /jobs/{job}/runs` | the background jobs, their runs and log lines: operational state, not configuration. How long runs are kept is `ledger_settings_jobs` (ADR-0022) | exception |
| `GET /job-runs/{id}` | the background jobs, their runs and log lines: operational state, not configuration. How long runs are kept is `ledger_settings_jobs` (ADR-0022) | exception |
| `GET /job-runs/{id}/lines` | the background jobs, their runs and log lines: operational state, not configuration. How long runs are kept is `ledger_settings_jobs` (ADR-0022) | exception |
| `POST /jobs/{job}/runs` | starting a job by hand is an action | exception |

## Consequences

- The coverage claim is checkable: every operation of the pinned OpenAPI document appears above. Moving the pin means
  re-checking this table.
- Settings groups (TS1, ADR-0016), decision resources (TS3, ADR-0017), bank applications (TS2, ADR-0018) and rules (TS4, ADR-0019) are done. The other B1 groups (provider/model settings, authentication options, bank integration settings, Pulse and operations) stay blocked on go-ledger endpoints. This is reported, not hidden.
- The API-token resource keeps a secret in state by design; the guidance above is the mitigation.
