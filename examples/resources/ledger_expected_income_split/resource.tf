# A salary paid in parts within a month: one resource, changed and deleted as one.
# Needs Ledger 0.1.9 or newer.
resource "ledger_expected_income_split" "salary" {
  name        = "Salary"
  amount      = "2500.00" # the whole
  currency    = "EUR"
  amount_kind = "exact"
  start_date  = "2027-01-01"

  parts = [
    {
      share    = "percent"
      percent  = "40"
      schedule = { kind = "day_of_month", day = 15, weekend = "before" }
    },
    {
      share    = "rest" # the last part is always the rest
      schedule = { kind = "last_working_day" }
    },
  ]
}

# Rent is grouped with the first part that comes after its due date.
resource "ledger_commitment" "rent" {
  name       = "Rent"
  kind       = "service"
  amount     = "850.00"
  currency   = "EUR"
  start_date = "2027-01-01"
  schedule   = { frequency = "monthly", interval = 1, day = 1 }

  paid_from = {
    income_id = ledger_expected_income_split.salary.parts[0].income_id
    pick      = "after"
  }
}
