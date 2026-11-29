# Every application Ledger knows: those configured on the Ledger host (source "config", read-only) and those stored
# through the API (source "api", managed by ledger_bank_application), disabled ones included. Credentials are never shown.
data "ledger_bank_applications" "all" {}

output "bank_applications" {
  value = [for a in data.ledger_bank_applications.all.items : "${a.name} (${a.source}${a.enabled ? "" : ", disabled"}): mode ${a.mode}, ${a.environment}, access ${a.account_access}"]
}
