# Count the emergency fund toward the balance the outlook compares with what is still due.
resource "ledger_bank_account_purpose_counting" "emergency_fund" {
  purpose               = "emergency_fund"
  counts_toward_balance = true
}
