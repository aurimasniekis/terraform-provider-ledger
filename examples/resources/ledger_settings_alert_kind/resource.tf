# One resource per kind of alert. Needs a Ledger newer than 0.1.7.
resource "ledger_settings_alert_kind" "low_balance" {
  name     = "low_balance"
  enabled  = true
  amount   = "100.00"
  currency = "EUR"
}

resource "ledger_settings_alert_kind" "budget_near" {
  name    = "budget_near"
  percent = 80
}
