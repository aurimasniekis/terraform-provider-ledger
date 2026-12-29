# A monthly limit for a category, subcategories included. It is never money set aside or safe to spend.
# Needs a Ledger newer than 0.1.7.
resource "ledger_category" "food" {
  name  = "Food"
  color = "green"
  icon  = "mdi:basket"
}

resource "ledger_budget" "food" {
  category_id = ledger_category.food.id
  currency    = "EUR"
  amount      = "400.00"
}

# A new amount from a month on; the months before it keep what they had.
resource "ledger_label" "travel" {
  name = "Travel"
}

resource "ledger_budget" "travel" {
  label_id   = ledger_label.travel.id
  currency   = "EUR"
  amount     = "150.00"
  from_month = "2027-01"
  notify     = false
}
