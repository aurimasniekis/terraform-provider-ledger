variable "suggestion_id" {
  type = string
}

data "ledger_suggestion" "one" {
  id = var.suggestion_id
}
