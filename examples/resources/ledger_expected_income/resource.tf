# Income you expect. Amounts are exact decimal strings with a currency, never numbers.
# Needs Ledger 0.1.9 or newer.
resource "ledger_expected_income" "salary" {
  name        = "Salary"
  amount      = "2000.00"
  currency    = "EUR"
  amount_kind = "about" # within 10 % is taken for the same one
  start_date  = "2027-01-01"

  # The 10th of each month, or the last working day before it. Add account_id to count it in the estimate.
  schedule = {
    kind    = "day_of_month"
    day     = 10
    weekend = "before"
  }
}

# Every two weeks, counted from start_date.
resource "ledger_expected_income" "side_work" {
  name           = "Side work"
  amount         = "150.00"
  currency       = "EUR"
  amount_kind    = "exact"
  start_date     = "2027-01-08"
  starts_stretch = false # a small regular sum starts no stretch of the outlook

  schedule = {
    kind  = "every_weeks"
    every = 2
  }
}
