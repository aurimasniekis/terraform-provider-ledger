# Needs a Ledger newer than 0.1.7; every write needs the root token.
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
