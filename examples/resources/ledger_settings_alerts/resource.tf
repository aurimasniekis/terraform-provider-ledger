# Where alerts go and how often they are evaluated. channels is a sensitive write (root token).
resource "ledger_settings_alerts" "this" {
  consent_horizon_days = 14
  interval             = "1h"
}
