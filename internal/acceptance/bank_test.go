package acceptance

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestBankConnectionLastSuccess reads last_success_at from the pinned Ledger: null on a connection nothing was fetched
// for, and the time of the fetch after a refresh, on both bank connection data sources.
func TestBankConnectionLastSuccess(t *testing.T) {
	s, c := userFixture(t)
	var id string
	cfg := `
data "ledger_bank_connections" "all" {}
data "ledger_bank_connection" "one" {
  id = data.ledger_bank_connections.all.items[0].id
}
`
	const one, all = "data.ledger_bank_connection.one", "data.ledger_bank_connections.all"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		Steps: []resource.TestStep{
			{PreConfig: func() { id = consentBank(t, s, c, &fakeBank{}) }, Config: cfg, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(one, "status", "active"),
				resource.TestCheckNoResourceAttr(one, "last_success_at"),
				resource.TestCheckNoResourceAttr(all, "items.0.last_success_at"),
			)},
			{PreConfig: func() { refreshBank(t, s, id) }, Config: cfg, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttrSet(one, "last_success_at"),
				resource.TestCheckResourceAttrPair(one, "last_success_at", all, "items.0.last_success_at"),
			)},
		},
	})
}

// TestBankDataSources reads the bank data sources of a local Ledger. A fresh Ledger has no provider application and no
// connection (connecting needs consent at a bank, which no test may do), so the lists are empty and the lookups of
// something that does not exist say so; the populated shapes are covered by the offline unit tests with a fake.
func TestBankDataSources(t *testing.T) {
	orgFixture(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		Steps: []resource.TestStep{
			{
				Config: `
data "ledger_bank_applications" "all" {}
data "ledger_bank_connections" "all" {}
data "ledger_bank_connections" "active" {
  status = "active"
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("data.ledger_bank_applications.all", "items.#", "0"),
					resource.TestCheckResourceAttr("data.ledger_bank_connections.all", "items.#", "0"),
					resource.TestCheckResourceAttr("data.ledger_bank_connections.active", "items.#", "0"),
				),
			},
			{
				Config: `
data "ledger_bank_connection" "none" {
  id = "01JD3Y4C8V9M2Q7W5R6T0XZ099"
}
`,
				ExpectError: regexp.MustCompile(`No such bank connection`),
			},
			{
				Config: `
data "ledger_bank_institutions" "none" {
  application = "not-configured"
  country     = "LT"
}
`,
				ExpectError: regexp.MustCompile(`No such bank application`),
			},
		},
	})
}
