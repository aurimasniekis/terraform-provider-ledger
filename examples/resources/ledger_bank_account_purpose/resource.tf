data "ledger_bank_connections" "active" {
  status = "active"
}

# Select the account by its name: the order of connections and accounts is not something to rely on.
locals {
  savings_account_ids = flatten([
    for connection in data.ledger_bank_connections.active.items : [
      for account in connection.accounts : account.id if account.name == "Savings account"
    ]
  ])
}

# The account is imported from your bank; this only records what it is for.
resource "ledger_bank_account_purpose" "savings" {
  account_id = one(local.savings_account_ids) # fails when two accounts have this name
  purpose    = "savings"
}
