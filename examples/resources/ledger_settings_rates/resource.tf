# The currency-rate provider and how fresh rates must be. base_url is a sensitive write (root token).
resource "ledger_settings_rates" "this" {
  enabled          = true
  refresh_interval = "12h"
  stale_after      = "48h"
}
