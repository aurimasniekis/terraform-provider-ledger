# Publishing events to a Pulse server. The credentials (the content of the .creds file) are write-only.
variable "pulse_creds" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "ledger_settings_pulse" "this" {
  enabled = true
  url     = "tls://pulse.example.com:4222"
  source  = "ledger"

  creds_wo         = var.pulse_creds
  creds_wo_version = 1
}
