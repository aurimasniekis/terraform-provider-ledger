# ADR-0020: Account purpose resources

Status: Accepted (2026-12-24)

## Context

Ledger 0.1.1 added two user-configurable things (go-ledger ADR-0089 and ADR-0093): what an imported bank account is for, and which purposes count toward the balance the outlook compares with the commitments still due. D18 asks the provider to cover them. The purposes are a fixed set of seven. A bank account is imported through bank consent and cannot be created or deleted by Terraform. Both values are stored only when the person sets them: without a value the default applies, there is no version, and a write takes none; replacing a stored value needs its version (428 without, 409 when stale, 404 when a version is given and nothing is stored).

## Decision

1. **Two resources and one data source.** `ledger_bank_account_purpose` (one per account, identifier: the account's), `ledger_bank_account_purpose_counting` (one per purpose, identifier: the purpose) and the data source `ledger_bank_account_purposes`. The account identifier comes from the `ledger_bank_connections` data source.
2. **Create adopts, destroy returns to the default**, as for the settings groups (ADR-0016): creating writes over what is stored, and destroying removes the stored value even if it was set before Terraform managed it. The documentation of each resource says so.
3. **Drift.** A value changed outside Terraform shows as a difference and is put back. An account choice that was removed outside Terraform takes the resource out of state, even when the default equals the configured purpose, because nothing this resource wrote is left and a later change of the default would otherwise move the account silently. A purpose's counting setting always exists as an effective value, so it stays in state and shows `is_default`.
4. **Concurrency (D17).** An update sends the version of the last read. When Ledger refuses it as stale, the provider reads again and writes once more only if the value is still the one in state; otherwise it reports the outside change and writes nothing. A destroy removes what is stored at that moment.
5. **Import.** The account by its identifier, only when it has a choice (there is nothing to import otherwise); the counting setting by purpose, default or not.
6. **Refused combinations.** Counting `credit_card` or `loan` is refused at plan time, as Ledger refuses it with 400.
7. **What is not read.** The account purpose answers carry balances and an identifier hint; the client does not decode them (ADR-0013).
8. **Tests.** Offline: a fake with Ledger's version rules. Acceptance: the pinned Ledger with a loopback stand-in for the bank provider with synthetic data, connected the way the consent callback does, so no live bank is involved.

## Consequences

- Two configurations that manage the same account or purpose fight each other; the last apply wins, and the next plan of the other shows the difference.
- The acceptance fake follows only the parts of the provider API that Ledger reads here; the adapter itself is tested in go-ledger.
