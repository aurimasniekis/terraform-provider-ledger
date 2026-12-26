# ADR-0021: Read-only review data sources and newer response members

Status: Accepted (2026-12-24)

## Context

Ledger 0.1.1 to 0.1.3 added read operations (attention, cash flow, payment match counts) and members on existing answers.
The alerts and suggestions reads were also still open in [ADR-0005](0005-coverage-inventory.md).

## Decision

1. **All of them become data sources; none is an exception.** `ledger_attention`, `ledger_cash_flow`,
   `ledger_payment_match_counts`, `ledger_alerts`, `ledger_alert`, `ledger_suggestions` and `ledger_suggestion`, declared
   in the report engine of [ADR-0012](0012-read-only-report-data-sources.md). Acting on an alert or a suggestion stays the
   person's action in Ledger.
2. **A part the token may not read is null**, never zero (`ledger_attention`).
3. **Money keeps the server's decimal text and its currency**, per currency, and nothing is summed or converted by the
   provider. `ledger_cash_flow` copies bank-derived figures into state and says so. Neither it nor any other view states
   money that is safe to spend.
4. **New members are added to data sources only**, not to resources: values such as usage counts, last sign-in or the next
   due date change without any change of configuration, and on a resource they would be noise in every plan.
5. **Caller-dependent members are not exposed** (see ADR-0005, "Waiting for the next Ledger release").
6. **An upgrade does not start writing the bank's raw text into existing state.** `ledger_monthly_summary` existed
   before and its users did not ask for transaction text, so `items[].evidence[].bank.description` is not exposed.
   `bank_text_redacted` is kept. Who wants the text reads `ledger_payment_matches`, which documents it.
7. **The alert data sources say what reaches state:** a `commitment_amount_changed` alert carries the amount of the
   matched bank payment in `facts` and `message`.

## Consequences

- The new operations need a Ledger release that serves them; the provider is tested against the Ledger release pinned in `internal/ledgertest/ledger.pin` only (ADR-0002).
- The acceptance suite raises a `consent_expiring` alert with its stand-in bank and reads it with both alert data
  sources. The other alert kinds, and suggestions, which need a model, are covered by unit tests with canned answers.
