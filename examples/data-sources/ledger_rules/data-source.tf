# The active rules, in identifier order; include_archived adds the archived ones after them.
data "ledger_rules" "all" {
  include_archived = true
}

output "rule_names" {
  value = [for r in data.ledger_rules.all.items : r.name]
}
