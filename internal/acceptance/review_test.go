package acceptance

import (
	"fmt"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestReviewDataSourcesAndResponseMembers reads the views of ADR-0021, and the members added to existing data sources,
// from a local Ledger that has a connected (fake) bank with two transactions, a commitment with a manual payment, and
// organisation records. The fake bank's consent ends in five days, so Ledger raises a consent_expiring alert at the first
// refresh, which both alert data sources read. A suggestion needs a model, so suggestions are only listed here (their
// decoding is covered by the unit tests).
func TestReviewDataSourcesAndResponseMembers(t *testing.T) {
	s, c := userFixture(t)
	ends := time.Now().UTC().AddDate(0, 0, 5)
	current, _ := connectBank(t, s, c, &fakeBank{validUntil: ends.Format(time.RFC3339)})
	month := time.Now().UTC().Format("2006-01")
	cfg := fmt.Sprintf(`
resource "ledger_commitment" "rent" {
  name       = "Rent"
  kind       = "service"
  amount     = "850.10"
  currency   = "EUR"
  start_date = "%[1]s-01"
  schedule = {
    frequency = "monthly"
    interval  = 1
    day       = 28
  }
}

data "ledger_occurrences" "month" {
  month      = %[1]q
  depends_on = [ledger_commitment.rent]
}

resource "ledger_manual_payment" "part" {
  occurrence_id = data.ledger_occurrences.month.items[0].id
  amount        = "100.00"
  currency      = "EUR"
  paid_on       = "%[1]s-01"
}

resource "ledger_category" "home" {
  name = "Home"
}

resource "ledger_merchant" "shop" {
  display_name = "Corner Shop"
}

data "ledger_category" "home" {
  id         = ledger_category.home.id
  depends_on = [ledger_category.home]
}

data "ledger_merchant" "shop" {
  id = ledger_merchant.shop.id
}

data "ledger_merchants" "all" {
  depends_on = [ledger_merchant.shop]
}

data "ledger_users" "all" {}

data "ledger_commitments" "all" {
  depends_on = [ledger_manual_payment.part]
}

data "ledger_monthly_summary" "month" {
  month      = %[1]q
  depends_on = [ledger_manual_payment.part]
}

data "ledger_outlook" "next" {
  depends_on = [ledger_manual_payment.part]
}

data "ledger_bank_connections" "all" {}
data "ledger_me" "me" {}
data "ledger_attention" "now" {
  depends_on = [ledger_manual_payment.part]
}
data "ledger_cash_flow" "now" {}
data "ledger_payment_match_counts" "all" {}
data "ledger_alerts" "all" {
  state = ["open"]
  kind  = ["consent_expiring"]
}
data "ledger_alert" "consent" {
  id = data.ledger_alerts.all.items[0].id
}
data "ledger_suggestions" "all" {}
`, month)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		Steps: []resource.TestStep{{Config: cfg, Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttrSet("data.ledger_attention.now", "as_of"),
			resource.TestCheckResourceAttr("data.ledger_attention.now", "connections.needs_action", "0"),
			resource.TestCheckNoResourceAttr("data.ledger_cash_flow.now", "month"),
			resource.TestCheckResourceAttr("data.ledger_cash_flow.now", "currencies.0.currency", "EUR"),
			resource.TestCheckResourceAttr("data.ledger_cash_flow.now", "currencies.0.money_in.amount", "2000.00"),
			resource.TestCheckResourceAttr("data.ledger_cash_flow.now", "currencies.0.money_out.amount", "12.50"),
			resource.TestCheckResourceAttrSet("data.ledger_payment_match_counts.all", "to_review"),
			resource.TestCheckResourceAttr("data.ledger_attention.now", "connections.consent_expiring", "1"),
			resource.TestCheckResourceAttr("data.ledger_alerts.all", "items.#", "1"),
			resource.TestCheckResourceAttr("data.ledger_alerts.all", "items.0.kind", "consent_expiring"),
			resource.TestCheckResourceAttr("data.ledger_alerts.all", "items.0.object_type", "bank_connection"),
			resource.TestCheckResourceAttrPair("data.ledger_alerts.all", "items.0.object_id", "data.ledger_bank_connections.all", "items.0.id"),
			resource.TestCheckResourceAttr("data.ledger_alert.consent", "kind", "consent_expiring"),
			resource.TestCheckResourceAttr("data.ledger_alert.consent", "state", "open"),
			resource.TestCheckResourceAttr("data.ledger_alert.consent", "facts", fmt.Sprintf(`{"expires_on":"%s"}`, ends.Format(time.DateOnly))),
			resource.TestCheckResourceAttrPair("data.ledger_alert.consent", "message", "data.ledger_alerts.all", "items.0.message"),
			resource.TestCheckResourceAttrPair("data.ledger_alert.consent", "object_id", "data.ledger_alerts.all", "items.0.object_id"),
			resource.TestCheckNoResourceAttr("data.ledger_alert.consent", "closed_at"),
			resource.TestCheckResourceAttr("data.ledger_suggestions.all", "items.#", "0"),
			resource.TestCheckResourceAttrSet("data.ledger_me.me", "reporting.today"),
			resource.TestCheckResourceAttr("data.ledger_category.home", "used_by", "0"),
			resource.TestCheckResourceAttr("data.ledger_merchant.shop", "usage.transactions", "0"),
			resource.TestCheckResourceAttr("data.ledger_merchant.shop", "labels.#", "0"),
			resource.TestCheckResourceAttr("data.ledger_merchants.all", "items.0.organisation_redacted", "false"),
			resource.TestCheckResourceAttr("data.ledger_users.all", "items.0.two_factor_enabled", "false"),
			resource.TestCheckResourceAttr("data.ledger_commitments.all", "items.0.next_due.currency", "EUR"),
			resource.TestCheckResourceAttr("data.ledger_monthly_summary.month", "items.0.commitment_kind", "service"),
			resource.TestCheckResourceAttr("data.ledger_monthly_summary.month", "items.0.evidence.0.kind", "manual_payment"),
			resource.TestCheckResourceAttr("data.ledger_monthly_summary.month", "items.0.evidence.0.amount.amount", "100.00"),
			resource.TestCheckResourceAttrSet("data.ledger_monthly_summary.month", "totals.0.upcoming.amount"),
			resource.TestCheckResourceAttrSet("data.ledger_outlook.next", "currencies.0.by_purpose.#"),
			resource.TestCheckResourceAttrSet("data.ledger_outlook.next", "balances.counted_purposes.#"),
			resource.TestCheckTypeSetElemNestedAttrs("data.ledger_outlook.next", "accounts.*", map[string]string{"id": current, "purpose": "day_to_day", "purpose_source": "provider"}),
			resource.TestCheckTypeSetElemNestedAttrs("data.ledger_bank_connections.all", "items.0.accounts.*", map[string]string{"provider_account_type": "CACC", "purpose": "day_to_day"}),
		)}},
	})
}
