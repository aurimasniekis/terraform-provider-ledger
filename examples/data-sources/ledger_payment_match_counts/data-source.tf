data "ledger_payment_match_counts" "all" {}

output "to_review" {
  value = data.ledger_payment_match_counts.all.to_review
}
