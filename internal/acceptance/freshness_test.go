package acceptance

import (
	"fmt"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestMonthlySummaryBankReading reads the bank reading members of ledger_monthly_summary from the pinned Ledger: with no
// bank, and with a bank whose own balance date is ten days old, which Ledger reads as stale data.
func TestMonthlySummaryBankReading(t *testing.T) {
	s, c := userFixture(t)
	now := time.Now().UTC()
	bankDate := now.AddDate(0, 0, -10).Format(time.DateOnly)
	cfg := fmt.Sprintf(`
data "ledger_monthly_summary" "month" {
  month = %q
}
`, now.Format("2006-01"))
	const d = "data.ledger_monthly_summary.month"
	attr := func(name, value string) resource.TestCheckFunc {
		return resource.TestCheckResourceAttr(d, "freshness.bank."+name, value)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		Steps: []resource.TestStep{
			{Config: cfg, Check: resource.ComposeAggregateTestCheckFunc(
				attr("reading", "none"),
				attr("banks", "0"),
				attr("banks_affected", "0"),
				attr("accounts", "0"),
				resource.TestCheckNoResourceAttr(d, "freshness.bank.bank_date"),
				resource.TestCheckNoResourceAttr(d, "freshness.bank.oldest_success_at"),
			)},
			{PreConfig: func() { connectBank(t, s, c, &fakeBank{referenceDate: bankDate}) }, Config: cfg, Check: resource.ComposeAggregateTestCheckFunc(
				attr("state", "stale"),
				attr("reading", "old_bank_date"),
				attr("banks", "1"),
				attr("banks_affected", "1"),
				attr("accounts", "2"),
				attr("bank_date", bankDate),
				resource.TestCheckResourceAttrSet(d, "freshness.bank.oldest_success_at"),
			)},
		},
	})
}
