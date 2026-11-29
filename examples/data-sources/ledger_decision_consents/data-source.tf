# The history of what was allowed to be sent, oldest first
data "ledger_decision_consents" "active" {
  state = "active"
}
