# The sign-in policy. Every member is a sensitive write (root token). Turning password sign-in off is accepted
# only while single sign-on is usable by the caller.
resource "ledger_settings_auth" "this" {
  password_min_length  = 14
  session_idle_timeout = "8h"
  require_2fa          = true
}
