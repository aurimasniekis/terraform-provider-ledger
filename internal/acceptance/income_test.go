package acceptance

import (
	"context"
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/aurimasniekis/terraform-provider-ledger/internal/client"
)

// Expected income, salaries in parts and "paid from" against the pinned Ledger. Every applied step is followed by the
// test framework's own empty-plan check.

type incomeCfg struct {
	amount, kind, extra string
	whole, parts        string
	paidFrom            string
}

const twoParts = `
    { share = "percent", percent = "40", schedule = { kind = "day_of_month", day = 15, weekend = "before" } },
    { share = "rest", schedule = { kind = "last_working_day" } },`

const threeParts = `
    { share = "amount", amount = "500", schedule = { kind = "day_of_month", day = 5 } },
    { share = "percent", percent = "33.33", schedule = { kind = "day_of_month", day = 15, weekend = "before" } },
    { share = "rest", schedule = { kind = "last_working_day" } },`

const firstPartChoice = `
  paid_from = {
    income_id = ledger_expected_income_split.main.parts[0].income_id
    pick      = "on_or_before"
  }`

const sideChoice = `
  paid_from = {
    income_id = ledger_expected_income.side.id
    pick      = "after"
  }`

func (c incomeCfg) String() string {
	return fmt.Sprintf(`
resource "ledger_expected_income" "side" {
  name        = "Side work"
  amount      = %[1]q
  currency    = "EUR"
  amount_kind = %[2]q
  schedule    = { kind = "day_of_month", day = 10 }
  start_date  = "2026-01-01"
%[3]s
}

resource "ledger_expected_income_split" "main" {
  name        = "Salary"
  amount      = %[4]q
  currency    = "EUR"
  amount_kind = "exact"
  start_date  = "2026-01-01"
  parts = [%[5]s
  ]
}

resource "ledger_commitment" "rent" {
  name       = "Rent"
  kind       = "service"
  amount     = "850.00"
  currency   = "EUR"
  start_date = "2026-01-01"
  schedule   = { frequency = "monthly", interval = 1, day = 1 }
%[6]s
}

resource "ledger_commitment_contract" "rent" {
  commitment_id = ledger_commitment.rent.id
  kind          = "lease"
}

data "ledger_expected_income" "side" {
  id         = ledger_expected_income.side.id
  depends_on = [ledger_expected_income.side]
}

data "ledger_expected_incomes" "all" {
  depends_on = [ledger_expected_income.side, ledger_expected_income_split.main]
}

data "ledger_expected_income_split" "main" {
  id         = ledger_expected_income_split.main.id
  depends_on = [ledger_expected_income_split.main]
}

data "ledger_expected_income_splits" "all" {
  depends_on = [ledger_expected_income_split.main]
}
`, c.amount, c.kind, c.extra, c.whole, c.parts, c.paidFrom)
}

func TestExpectedIncome(t *testing.T) {
	cl := merchantFixture(t)
	ctx := context.Background()

	side := func() client.Income {
		all, err := cl.ListIncomes(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, i := range all {
			if i.Split == nil {
				return i
			}
		}
		t.Fatal("no single income")
		return client.Income{}
	}
	rentChoice := func(want string) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			p, err := cl.GetPaidFrom(ctx, s.RootModule().Resources["ledger_commitment.rent"].Primary.ID)
			switch {
			case want == "" && client.IsNotFound(err):
				return nil
			case err != nil:
				return err
			case want == "" || *p.Pick != want:
				return fmt.Errorf("Ledger has a choice with pick %s, want %q", *p.Pick, want)
			}
			return nil
		}
	}

	first := incomeCfg{amount: "2000", kind: "exact", whole: "2500", parts: twoParts, paidFrom: firstPartChoice}
	second := incomeCfg{amount: "2100.50", kind: "about", extra: `
  end_date       = "2030-12-31"
  payer_key      = "example payer"
  starts_stretch = false
  notes          = "Invoices"`, whole: "3000.00", parts: threeParts, paidFrom: sideChoice}
	// The optional members are taken out again; the payer stays.
	third := incomeCfg{amount: "2100.50", kind: "about", whole: "3000.00", parts: threeParts}

	var partID, sideID string
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		Steps: []resource.TestStep{
			{Config: first.String(), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("ledger_expected_income.side", "amount", "2000"),
				resource.TestCheckResourceAttr("ledger_expected_income.side", "schedule.every", "1"),
				resource.TestCheckResourceAttr("ledger_expected_income.side", "schedule.weekend", "same"),
				resource.TestCheckResourceAttr("ledger_expected_income.side", "starts_stretch", "true"),
				resource.TestCheckNoResourceAttr("ledger_expected_income.side", "payer_key"),
				resource.TestCheckResourceAttr("ledger_expected_income_split.main", "amount", "2500"),
				resource.TestCheckResourceAttr("ledger_expected_income_split.main", "parts.0.amount", "1000.00"),
				resource.TestCheckResourceAttr("ledger_expected_income_split.main", "parts.1.amount", "1500.00"),
				resource.TestCheckResourceAttrPair("ledger_commitment.rent", "paid_from.income_id", "ledger_expected_income_split.main", "parts.0.income_id"),
				resource.TestCheckResourceAttr("data.ledger_expected_income.side", "name", "Side work"),
				resource.TestCheckNoResourceAttr("data.ledger_expected_income.side", "split_id"),
				resource.TestCheckResourceAttr("data.ledger_expected_incomes.all", "items.#", "3"),
				resource.TestCheckResourceAttr("data.ledger_expected_income_split.main", "parts.#", "2"),
				resource.TestCheckResourceAttr("data.ledger_expected_income_splits.all", "items.#", "1"),
				rentChoice("on_or_before"),
				func(s *terraform.State) error {
					partID = s.RootModule().Resources["ledger_expected_income_split.main"].Primary.Attributes["parts.0.income_id"]
					sideID = s.RootModule().Resources["ledger_expected_income.side"].Primary.ID
					return nil
				},
			)},
			{ResourceName: "ledger_expected_income.side", ImportState: true, ImportStateVerify: true},
			// Ledger writes the whole and an amount with the currency's decimals: the same numbers as written.
			{ResourceName: "ledger_expected_income_split.main", ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"amount"}},
			{ResourceName: "ledger_commitment.rent", ImportState: true, ImportStateVerify: true},
			{ResourceName: "ledger_commitment_contract.rent", ImportState: true, ImportStateVerify: true},
			// A part is not a single income.
			{Config: first.String(), ResourceName: "ledger_expected_income.side", ImportState: true,
				ImportStateIdFunc: func(*terraform.State) (string, error) { return partID, nil },
				ExpectError:       regexp.MustCompile("part of a split salary")},
			// "2000.00" in Ledger against "2000" written, and a payer Ledger has learned, are no differences.
			{
				PreConfig: func() {
					i := side()
					if _, err := cl.UpdateIncome(ctx, i.ID, i.Version, map[string]any{
						"amount": client.Money{Amount: "2000.00", Currency: "EUR"}, "payer_key": "learned payer"}); err != nil {
						t.Fatal(err)
					}
				},
				Config: first.String(), ConfigPlanChecks: emptyPlan,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ledger_expected_income.side", "amount", "2000"),
					resource.TestCheckResourceAttr("ledger_expected_income.side", "payer_key", "learned payer"),
				),
			},
			{Config: second.String(), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction("ledger_expected_income.side", plancheck.ResourceActionUpdate),
				plancheck.ExpectResourceAction("ledger_expected_income_split.main", plancheck.ResourceActionUpdate),
			}}, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("ledger_expected_income.side", "amount", "2100.50"),
				resource.TestCheckResourceAttr("ledger_expected_income.side", "payer_key", "example payer"),
				resource.TestCheckResourceAttr("ledger_expected_income_split.main", "parts.0.amount", "500"),
				resource.TestCheckResourceAttr("ledger_expected_income_split.main", "parts.1.amount", "999.90"),
				resource.TestCheckResourceAttr("ledger_expected_income_split.main", "parts.2.amount", "1500.10"),
				rentChoice("after"),
			)},
			{Config: third.String(), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckNoResourceAttr("ledger_expected_income.side", "end_date"),
				resource.TestCheckNoResourceAttr("ledger_expected_income.side", "notes"),
				resource.TestCheckResourceAttr("ledger_expected_income.side", "payer_key", "example payer"),
				resource.TestCheckResourceAttr("ledger_expected_income.side", "starts_stretch", "true"),
				resource.TestCheckNoResourceAttr("ledger_commitment.rent", "paid_from.pick"),
				rentChoice(""),
			)},
			// A choice made in Ledger is left alone while the configuration has no paid_from.
			{
				PreConfig: func() {
					all, err := cl.ListCommitments(ctx, client.CommitmentFilter{})
					if err != nil {
						t.Fatal(err)
					}
					if _, err := cl.SetPaidFrom(ctx, all[0].ID, side().ID, "after"); err != nil {
						t.Fatal(err)
					}
				},
				Config: third.String(), ConfigPlanChecks: emptyPlan,
			},
			{Config: second.String()},
			// The income goes in Ledger, and with it the choice: both are planned again.
			{
				PreConfig: func() {
					i := side()
					sideID = i.ID
					if err := cl.DeleteIncome(ctx, i.ID, i.Version); err != nil {
						t.Fatal(err)
					}
				},
				Config: second.String(),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("ledger_expected_income.side", plancheck.ResourceActionCreate),
					plancheck.ExpectResourceAction("ledger_commitment.rent", plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					rentChoice("after"),
					func(s *terraform.State) error {
						if s.RootModule().Resources["ledger_expected_income.side"].Primary.ID == sideID {
							return fmt.Errorf("the income was not created again")
						}
						return nil
					},
				),
			},
		},
		CheckDestroy: func(*terraform.State) error {
			all, err := cl.ListIncomes(ctx)
			if err == nil && len(all) != 0 {
				err = fmt.Errorf("%d incomes are left", len(all))
			}
			return err
		},
	})
}

func TestIncomeAlertKinds(t *testing.T) {
	merchantFixture(t)
	const cfg = `
resource "ledger_settings_alert_kind" "late" {
  name    = "income_late"
  enabled = true
  days    = 5
}

resource "ledger_settings_alert_kind" "different" {
  name    = "income_different"
  percent = 20
}
`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		Steps: []resource.TestStep{
			{Config: cfg, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("ledger_settings_alert_kind.late", "days", "5"),
				resource.TestCheckResourceAttr("ledger_settings_alert_kind.different", "percent", "20"),
			)},
			{ResourceName: "ledger_settings_alert_kind.late", ImportState: true, ImportStateId: "income_late", ImportStateVerify: true, ImportStateVerifyIdentifierAttribute: "name"},
		},
	})
}
