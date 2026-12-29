# Needs Ledger 0.1.8 or newer; every write needs the root token.
variable "logo_dev_secret_key" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "ledger_settings_logos" "this" {
  enabled            = true
  api_key_wo         = var.logo_dev_secret_key
  api_key_wo_version = 1
}
