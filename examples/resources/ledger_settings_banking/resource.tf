# How long bank consent lasts, when bank data counts as stale and how the background refresh runs.
# Members left out are not managed. redirect_url and enable_banking_base_url are sensitive writes (root token).
resource "ledger_settings_banking" "this" {
  consent_ttl      = "2160h"
  stale_after      = "24h"
  refresh_enabled  = true
  refresh_interval = "6h"
}
