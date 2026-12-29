# The assistant sends data out and costs money. Switching it on here sends nothing until consent is recorded in Ledger.
# Needs a Ledger newer than 0.1.7; every write needs the root token.
variable "assistant_api_key" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "ledger_settings_assistant" "this" {
  enabled             = true
  credential          = "api_key"
  api_key_wo          = var.assistant_api_key
  api_key_wo_version  = 1
  send_counterparty   = false
  limits_daily        = 100
  limits_monthly_cost = "5.00"
}
