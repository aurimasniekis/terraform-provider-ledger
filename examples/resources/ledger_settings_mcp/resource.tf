# The Model Context Protocol endpoint and its limits.
resource "ledger_settings_mcp" "this" {
  enabled             = true
  requests_per_minute = 60
  burst               = 20
}
