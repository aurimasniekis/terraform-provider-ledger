# Counts of what needs your attention. A part is null when the token lacks its grant, which is not zero.
data "ledger_attention" "now" {}

output "matches_to_review" {
  value = try(data.ledger_attention.now.matches.to_review, null)
}
