# Money in and out of one month, per currency, from the booked bank transactions. It is a record, not money that is safe
# to spend.
data "ledger_cash_flow" "march" {
  month = "2026-03"
}

output "money_out" {
  value = [for c in data.ledger_cash_flow.march.currencies : "${c.money_out.amount} ${c.money_out.currency}"]
}
