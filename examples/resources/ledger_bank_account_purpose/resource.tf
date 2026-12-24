data "ledger_bank_connections" "active" {
  status = "active"
}

# The account is imported from your bank; this only records what it is for.
resource "ledger_bank_account_purpose" "savings" {
  account_id = data.ledger_bank_connections.active.items[0].accounts[0].id
  purpose    = "savings"
}
