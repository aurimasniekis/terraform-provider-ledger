# By name (matched ignoring case; archived rules are found too) or by id.
data "ledger_rule" "streaming" {
  name = "Streaming service"
}

output "streaming_confirming" {
  value = data.ledger_rule.streaming.confirming
}
