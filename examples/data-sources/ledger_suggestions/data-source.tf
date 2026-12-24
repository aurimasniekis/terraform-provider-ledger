# Model suggestions waiting for your decision in Ledger.
data "ledger_suggestions" "pending" {
  state = ["pending"]
}

output "pending_suggestions" {
  value = length(data.ledger_suggestions.pending.items)
}
