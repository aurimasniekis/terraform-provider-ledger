# When a payment matches, give it a category, labels, a title or a merchant. A rule applies to payments that come later.
# Needs a Ledger newer than 0.1.7 and an API token with the administrator-only sorting:read and sorting:write grants.
resource "ledger_category" "transport" {
  name = "Transport"
}

resource "ledger_sorting_rule" "transit" {
  words       = "city transit"
  direction   = "out"
  category_id = ledger_category.transport.id
  title       = "Public transport"
}

resource "ledger_merchant" "grocer" {
  display_name = "Grocer"
  domain       = "example.com"
}

resource "ledger_sorting_rule" "large_grocer" {
  merchant_id     = ledger_merchant.grocer.id
  amount_from     = "100.00"
  amount_currency = "EUR"
  category_id     = ledger_category.transport.id
}
