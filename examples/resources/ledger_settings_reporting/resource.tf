# The reporting time zone and default currency. Changing the zone reclassifies due dates and monthly views,
# so Ledger asks for confirmation: reclassify = true goes with the apply that changes it (and with a destroy that removes it).
resource "ledger_settings_reporting" "this" {
  timezone   = "Europe/Vilnius"
  currency   = "EUR"
  reclassify = true
}
