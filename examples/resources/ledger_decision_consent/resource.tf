# The person's recorded consent to send the listed fields to one provider for one purpose.
# Destroying it revokes it; any change replaces it (revoke the old consent, grant a new one).
resource "ledger_decision_consent" "openrouter_categorisation" {
  decision_provider = "openrouter"
  purpose           = "categorisation"
  terms             = "consent-text-v1"
  fields            = ["description", "amount", "merchant_name"]

  # Your own statements about OpenRouter's handling of the data; Ledger cannot verify them.
  attestations = ["no_data_collection", "zdr_only"]
}
