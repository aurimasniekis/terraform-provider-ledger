# An optional matching rule: it tells Ledger which bank transactions probably pay which commitment.
# A rule only suggests; it never relaxes a safeguard and a description is never proof of a payment.
# Needs an API token with the administrator-only rules:read and rules:write grants.
resource "ledger_rule" "streaming" {
  name       = "Streaming service"
  expression = <<-EOT
    lowercase(tx.description) contains 'netflix'
    and occ.commitment == 'Streaming'
    and decimal_cmp(tx.amount, occ.amount) <= 0
  EOT
  priority   = 50
}

# Archive (or disable) instead of destroying to keep the rule: destroying deletes it.
resource "ledger_rule" "retired" {
  name       = "Old energy supplier"
  expression = "tx.description matches '^ENERGY CO [0-9]+$' and occ.commitment == 'Electricity'"
  archived   = true
}

# A confirming rule lets Ledger confirm the matches that rule made when every safeguard passes.
# That is a sensitive write: configure the provider with the root token of the root account.
resource "ledger_rule" "rent" {
  name       = "Monthly rent"
  expression = "tx.counterparty startsWith 'LANDLORD' and occ.commitment == 'Rent' and tx.currency == occ.currency"
  confirming = true
}
