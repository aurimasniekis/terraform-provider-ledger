# Needs a Ledger newer than 0.1.7.
resource "ledger_settings_jobs" "this" {
  retention = "720h"
}
