# A decision task. Nothing is sent to the provider until a consent for this provider and purpose is recorded.
resource "ledger_decision_task" "categorisation" {
  name              = "categorisation"
  depends_on        = [ledger_decision_provider.openrouter]
  enabled           = true
  decision_provider = "openrouter"
  model             = "example/model-name"
  fields            = ["description", "amount", "merchant_name"]
  monthly_requests  = 2000
  auto_apply        = true

  # An exact decimal string above 0 and at most 1 (up to 6 decimals), never a number. Ledger default: "0.90".
  auto_apply_min_confidence = "0.90"
}
