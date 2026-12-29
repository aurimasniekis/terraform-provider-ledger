# The contract behind a commitment with an end date. Every amount is in the commitment's currency.
# Needs a Ledger newer than 0.1.7.
resource "ledger_commitment" "car" {
  name       = "Car lease"
  kind       = "service"
  amount     = "250.00"
  currency   = "EUR"
  start_date = "2027-01-15"
  end_date   = "2029-12-15"

  schedule = {
    frequency = "monthly"
    interval  = 1
    day       = 15
  }
}

resource "ledger_commitment_contract" "car" {
  commitment_id = ledger_commitment.car.id
  kind          = "lease"
  signed_on     = "2026-12-20"
  currency      = "EUR"
  total         = "9500.00"
  deposit       = "500.00"
}
