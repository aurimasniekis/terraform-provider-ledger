# A decision provider (an optional model service). The API key is write-only: it never reaches the plan or the state.
variable "openrouter_key" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "ledger_decision_provider" "openrouter" {
  name              = "openrouter"
  allowed_upstreams = ["anthropic"]

  api_key_wo         = var.openrouter_key
  api_key_wo_version = 1
}
