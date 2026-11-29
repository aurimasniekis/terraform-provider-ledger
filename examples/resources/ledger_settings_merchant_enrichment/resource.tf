# The optional remote merchant-enrichment source. Every member is a sensitive write (root token).
# The API key is write-only: it is read from the configuration, never stored in the plan or the state (Terraform 1.11 or later).
variable "merchant_api_key" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "ledger_settings_merchant_enrichment" "this" {
  enabled = true
  url     = "https://merchants.example.com"
  country = "LT"

  api_key_wo = var.merchant_api_key
  # Raise this number to send the key again; omit api_key_wo with it set to clear the stored key.
  api_key_wo_version = 1
}
