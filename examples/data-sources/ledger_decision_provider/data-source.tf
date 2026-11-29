data "ledger_decision_provider" "openrouter" {
  name = "openrouter"
}

output "openrouter_key_is_set" {
  value = data.ledger_decision_provider.openrouter.api_key_set
}
