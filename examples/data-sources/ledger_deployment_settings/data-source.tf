# The configuration-only settings of Ledger, read-only, with the layer each value comes from.
data "ledger_deployment_settings" "this" {}

output "database_path" {
  value = data.ledger_deployment_settings.this.values["database.path"]
}
