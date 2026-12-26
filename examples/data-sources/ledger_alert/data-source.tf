variable "alert_id" {
  type = string
}

data "ledger_alert" "one" {
  id = var.alert_id
}
