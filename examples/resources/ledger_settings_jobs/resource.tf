# Needs Ledger 0.1.8 or newer.
resource "ledger_settings_jobs" "this" {
  retention = "720h"
}
