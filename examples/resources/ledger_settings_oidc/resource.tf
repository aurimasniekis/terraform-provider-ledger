# The single sign-on provider. The client secret is write-only (Terraform 1.11 or later).
variable "oidc_client_secret" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "ledger_settings_oidc" "this" {
  enabled      = true
  name         = "Company sign-in"
  issuer       = "https://idp.example.com"
  client_id    = "ledger"
  redirect_url = "https://ledger.example.com/api/v1/auth/oidc/callback"
  scopes       = ["openid", "profile", "email"]

  client_secret_wo         = var.oidc_client_secret
  client_secret_wo_version = 1
}
