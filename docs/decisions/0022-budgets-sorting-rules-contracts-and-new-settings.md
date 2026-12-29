# ADR-0022: Budgets, sorting rules, contracts, colours and the new settings

Status: Accepted (2026-12-29)

## Context

The Ledger release after 0.1.7 adds budgets, sorting rules, contracts, colours and icons, a merchant website, several
settings groups and more kinds of alert. Existing configurations must plan nothing after the upgrade, the bank's text and
amounts must not reach state unasked, and a Ledger 0.1.7 must keep working.

## Decision

1. **New optional members are managed only when written.** `color`, `icon` and `domain` are optional and computed: a
   value set in Ledger (or by its assistant) is not a difference, and nothing new is sent unless written. `""` removes
   an icon or a website; a colour cannot be removed.
2. **A Ledger without a feature is told apart from a missing object.** Ledger 0.1.7 answers 404 both for an unknown
   route and for an unknown identifier, so on a 404 the provider asks for the collection. When that is missing too it
   reports the need for a newer Ledger and keeps the state. A settings group always exists, so a 404 for a new one is
   never read as removal.
3. **`ledger_budget` manages the latest change.** `amount` is what the budget is from its latest change on. `from_month`
   says from when a written amount applies and is not read back. No amount ends the budget; Ledger wants an amount with
   every change, so a change of `notify` alone sends the latest one back for its own month. What was used of a budget is
   never decoded.
4. **`ledger_sorting_rule` holds the whole rule** and keeps the written form of words and amounts that Ledger rewrites to
   an equal one. The words and title of a resource are what the operator wrote. `ledger_sorting_rules` also lists the
   rules Ledger learned from bank text, so it leaves `words` and `title` null unless `include_text` is true.
5. **`ledger_commitment_contract` holds the terms only.** The computed figures (paid, left, payments) are not decoded.
6. **Alert kinds are one resource with a `name`**, as decision providers and tasks are. A value of another kind is refused
   at plan time. **The assistant's consent is not managed:** Ledger shows what would be sent and the person accepts it
   there, so switching the assistant on through Terraform sends nothing by itself.
7. **Bank amounts stay out of state unless asked for.** `ledger_alerts` and `ledger_alert` null `facts`, `message` and
   `model_text` of `low_balance`, `unusual_payment`, `charged_twice`, `budget_near`, `budget_over` and
   `recurring_found` unless `include_bank_amounts` is true. The older kinds stay as ADR-0021 has them, so that existing
   state does not change. There is no data source for spending or recurring costs.

## Consequences

- With Ledger 0.1.7 the new resources and data sources fail with a message and change nothing, with one exception:
  creating a merchant with a `domain` creates the merchant and then fails on the website.
- `include_bank_amounts` is needed only for the new kinds; `commitment_amount_changed` still carries an amount.
- The budget alerts switch, the jobs settings and the alert-kind settings need a Ledger that has them; their acceptance
  tests are skipped, or their step is, against a pinned commit without them.
