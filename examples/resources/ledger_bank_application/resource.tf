# An Enable Banking application stored by Ledger. Needs Terraform 1.11 or later (the key is write-only) and, with an
# API token, the root token of the root account: writing a bank application is a sensitive write.
variable "enable_banking_private_key" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "ledger_bank_application" "main" {
  name        = "main"
  mode        = "app"        # Enable Banking's own mode: "app" or "developer" (neither is the sandbox)
  environment = "production" # or "sandbox"
  app_id      = "00000000-0000-0000-0000-000000000000" # from the Enable Banking Control Panel

  # The RSA private key (PEM) is write-only: sent on create and when the version is raised, never stored.
  private_key_wo         = var.enable_banking_private_key
  private_key_wo_version = 1
}

# Compare with the Control Panel without the key leaving Ledger.
output "main_public_key_sha256" {
  value = ledger_bank_application.main.public_key_sha256
}
