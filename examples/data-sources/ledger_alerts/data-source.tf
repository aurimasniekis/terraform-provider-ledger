data "ledger_alerts" "open" {
  state = ["open"]
}

output "alert_messages" {
  value = data.ledger_alerts.open.items[*].message
}
