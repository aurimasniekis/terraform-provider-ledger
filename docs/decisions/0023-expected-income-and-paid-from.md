# ADR-0023: Expected income, salaries in parts and "paid from"

Status: Accepted (2026-12-31)

## Context

Ledger 0.1.9 adds expected income (go-ledger ADR-0126), salaries paid in 2 to 4 parts of a month, the income a commitment
is paid from (go-ledger ADR-0127), contracts on commitments without an end, and the alert kinds `income_late` and
`income_different`. Existing configurations must plan nothing after the upgrade, and a Ledger 0.1.8 must keep working.

## Decision

1. **Terms only.** `ledger_expected_income` and `ledger_expected_income_split` hold what the person wrote. The single
   days (arrivals, decisions, links), offers, the estimate, the next day, and the names of the account and the payer are
   daily use or derived, and are not decoded.
2. **A split salary is one resource.** Its parts are expected incomes inside Ledger; `ledger_expected_income` refuses
   one, also on import. Each part's `income_id` is exposed for `paid_from`. Ledger tells which part is which by the rest
   and the days; the provider sends no part identifiers, so a part taken out and added again is a new one.
3. **Amounts keep the written form** while Ledger's value is the same number. A change sends only the members that
   differ, so that nothing Ledger worked out or learned is written over.
4. **The payer is optional and computed.** Ledger learns it from the first arrival the person confirms. It is never
   cleared through Terraform. Without `banking:read` Ledger answers none; the provider then keeps what it has, told apart
   from a real removal by asking a route that needs that grant. The data sources leave the payer out: it is bank text.
5. **`paid_from` is a block of `ledger_commitment`, managed only when written** (and filled by an import). It is a request
   of its own after the commitment's, without a version: the last write wins. Removing a managed block clears the
   choice. If the choice is refused while the commitment is created, the commitment stays in state, tainted. The choice
   for one occurrence only is daily use. The data sources of commitments do not show it.
6. **A Ledger without the routes is told apart from a missing object** as in ADR-0022 Decision 2, by asking for
   `/expected-incomes`.
7. **`income_late` and `income_different` alerts quote amounts**, the second what the bank booked: the alert data
   sources leave `facts`, `message` and `model_text` null unless `include_bank_amounts` is true (ADR-0022 Decision 7).

## Consequences

- With Ledger 0.1.8 the new resources and data sources fail with a message and change nothing.
- An import writes the amount of a split salary as Ledger does (`"2500.00"`); a configuration that writes `"2500"` plans
  one change, which sends nothing.
- A commitment imported with a choice shows the removal of `paid_from` in the plan until the configuration has it.
