# A decision task. Nothing is sent to the provider until a consent for this provider and purpose is recorded.
resource "ledger_decision_task" "categorisation" {
  name              = "categorisation"
  depends_on        = [ledger_decision_provider.openrouter]
  enabled           = true
  decision_provider = "openrouter"
  model             = "example/model-name"
  fields            = ["description", "amount", "merchant_name"]
  monthly_requests  = 2000
}
