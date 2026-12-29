package acceptance

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/aurimasniekis/terraform-provider-ledger/internal/client"
)

// Colours, budgets, sorting rules, contracts and the newer settings against the pinned Ledger. Every applied step is
// followed by the test framework's own empty-plan check.

var emptyPlan = resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}

const lookBare = `
resource "ledger_category" "food" {
  name = "Food"
}

resource "ledger_label" "travel" {
  name = "Travel"
}

resource "ledger_merchant" "grocer" {
  display_name = "Grocer"
}
`

func lookConfig(color, icon, domain string) string {
	return fmt.Sprintf(`
resource "ledger_category" "food" {
  name  = "Food"
  color = %[1]q
  icon  = %[2]q
}

resource "ledger_label" "travel" {
  name = "Travel"
}

resource "ledger_merchant" "grocer" {
  display_name = "Grocer"
  domain       = %[3]q
}

data "ledger_category" "food" {
  id         = ledger_category.food.id
  depends_on = [ledger_category.food]
}

data "ledger_labels" "all" {
  depends_on = [ledger_label.travel]
}

data "ledger_merchant" "grocer" {
  id         = ledger_merchant.grocer.id
  depends_on = [ledger_merchant.grocer]
}
`, color, icon, domain)
}

func TestColourIconAndMerchantDomain(t *testing.T) {
	c := merchantFixture(t)
	ctx := context.Background()
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		Steps: []resource.TestStep{
			{Config: lookBare, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttrSet("ledger_category.food", "color"),
				resource.TestCheckNoResourceAttr("ledger_category.food", "icon"),
				resource.TestCheckNoResourceAttr("ledger_merchant.grocer", "domain"),
			)},
			{Config: lookConfig("green", "mdi:basket", "example.com"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("ledger_category.food", "color", "green"),
				resource.TestCheckResourceAttr("ledger_category.food", "icon", "mdi:basket"),
				resource.TestCheckResourceAttr("ledger_merchant.grocer", "domain", "example.com"),
				resource.TestCheckResourceAttr("data.ledger_category.food", "color", "green"),
				resource.TestCheckResourceAttr("data.ledger_category.food", "icon", "mdi:basket"),
				resource.TestCheckResourceAttrSet("data.ledger_labels.all", "items.0.color"),
				resource.TestCheckResourceAttr("data.ledger_merchant.grocer", "domain", "example.com"),
			)},
			{ResourceName: "ledger_category.food", ImportState: true, ImportStateVerify: true},
			{ResourceName: "ledger_merchant.grocer", ImportState: true, ImportStateVerify: true},
			// "" takes the icon and the website away and stays in state.
			{Config: lookConfig("teal", "", ""), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("ledger_category.food", "color", "teal"),
				resource.TestCheckResourceAttr("ledger_category.food", "icon", ""),
				resource.TestCheckResourceAttr("ledger_merchant.grocer", "domain", ""),
				resource.TestCheckNoResourceAttr("data.ledger_category.food", "icon"),
			)},
			// A colour and a website chosen in Ledger are no difference for a configuration that does not write them.
			{Config: lookBare},
			{
				PreConfig: func() {
					cats, err := c.ListDefinitions(ctx, client.Categories, client.DefinitionFilter{})
					if err != nil {
						t.Fatal(err)
					}
					if _, err := c.UpdateDefinition(ctx, client.Categories, cats[0].ID, cats[0].Version, map[string]any{"color": "pink", "icon": "mdi:food"}); err != nil {
						t.Fatal(err)
					}
					ms, err := c.ListMerchants(ctx, false)
					if err != nil {
						t.Fatal(err)
					}
					domain := "example.org"
					if _, err := c.SetMerchantDomain(ctx, ms[0].ID, ms[0].Version, &domain); err != nil {
						t.Fatal(err)
					}
				},
				Config: lookBare, ConfigPlanChecks: emptyPlan,
			},
		},
	})
}

const budgetBase = `
resource "ledger_category" "food" {
  name = "Food"
}

resource "ledger_label" "travel" {
  name = "Travel"
}
`

func budgetConfig(food, travel string) string {
	return budgetBase + fmt.Sprintf(`
resource "ledger_budget" "food" {
  category_id = ledger_category.food.id
  currency    = "EUR"
%s
}

resource "ledger_budget" "travel" {
  label_id = ledger_label.travel.id
  currency = "EUR"
%s
}

data "ledger_budget" "food" {
  id         = ledger_budget.food.id
  depends_on = [ledger_budget.food]
}

data "ledger_budgets" "all" {
  depends_on = [ledger_budget.food, ledger_budget.travel]
}
`, food, travel)
}

func TestBudgets(t *testing.T) {
	c := merchantFixture(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		Steps: []resource.TestStep{
			{Config: budgetConfig(`  amount     = "400.00"
  from_month = "2026-01"`, `  amount = "150"`), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("ledger_budget.food", "amount", "400.00"),
				resource.TestCheckResourceAttr("ledger_budget.food", "amounts.#", "1"),
				resource.TestCheckResourceAttr("ledger_budget.food", "amounts.0.from_month", "2026-01"),
				resource.TestCheckResourceAttr("ledger_budget.travel", "amount", "150"),
				resource.TestCheckResourceAttr("data.ledger_budget.food", "amount", "400.00"),
				resource.TestCheckResourceAttr("data.ledger_budgets.all", "items.#", "2"),
			)},
			{ResourceName: "ledger_budget.food", ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"from_month"}},
			// A new amount from a later month keeps the earlier one.
			{Config: budgetConfig(`  amount     = "450.00"
  from_month = "2026-06"`, `  amount = "150"`), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("ledger_budget.food", "amounts.#", "2"),
				resource.TestCheckResourceAttr("ledger_budget.food", "amounts.0.amount", "400.00"),
				resource.TestCheckResourceAttr("ledger_budget.food", "amounts.1.from_month", "2026-06"),
				resource.TestCheckResourceAttr("ledger_budget.food", "amount", "450.00"),
			)},
			// Leaving the amount out ends the budget from the month.
			{Config: budgetConfig(`  from_month = "2026-09"`, `  amount = "150"`), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckNoResourceAttr("ledger_budget.food", "amount"),
				resource.TestCheckResourceAttr("ledger_budget.food", "amounts.#", "3"),
				resource.TestCheckNoResourceAttr("ledger_budget.food", "amounts.2.amount"),
			)},
			// One budget per target and currency.
			{Config: budgetConfig(`  from_month = "2026-09"`, `  amount = "150"`) + `
resource "ledger_budget" "again" {
  label_id = ledger_label.travel.id
  currency = "EUR"
  amount   = "1"
}
`, ExpectError: regexp.MustCompile(`Import\s+the\s+existing`)},
			{
				// The alerts switch: only where the Ledger under test has it.
				SkipFunc: func() (bool, error) {
					all, err := c.ListBudgets(context.Background())
					return err == nil && len(all) > 0 && all[0].Notify == nil, err
				},
				Config: budgetConfig(`  from_month = "2026-09"`, `  amount = "150"
  notify = false`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ledger_budget.travel", "notify", "false"),
					resource.TestCheckResourceAttr("ledger_budget.travel", "amounts.#", "1"),
				),
			},
		},
	})
}

func sortingConfig(words, extra string) string {
	return fmt.Sprintf(`
resource "ledger_category" "transport" {
  name = "Transport"
}

resource "ledger_label" "city" {
  name = "City"
}

resource "ledger_merchant" "grocer" {
  display_name = "Grocer"
}

resource "ledger_sorting_rule" "words" {
  words       = %q
  direction   = "out"
  category_id = ledger_category.transport.id
%s
}

resource "ledger_sorting_rule" "merchant" {
  merchant_id     = ledger_merchant.grocer.id
  amount_from     = "100.0"
  amount_below    = "500"
  amount_currency = "EUR"
  label_ids       = [ledger_label.city.id]
}

data "ledger_sorting_rule" "one" {
  id         = ledger_sorting_rule.words.id
  depends_on = [ledger_sorting_rule.words]
}

data "ledger_sorting_rules" "all" {
  depends_on = [ledger_sorting_rule.words, ledger_sorting_rule.merchant]
}

data "ledger_sorting_rules" "text" {
  category_id  = ledger_category.transport.id
  include_text = true
  depends_on   = [ledger_sorting_rule.words]
}
`, words, extra)
}

func TestSortingRules(t *testing.T) {
	merchantFixture(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		Steps: []resource.TestStep{
			{Config: sortingConfig("City  Transit", `  title = "Public transport"`), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("ledger_sorting_rule.words", "words", "City  Transit"),
				resource.TestCheckResourceAttr("ledger_sorting_rule.words", "made_by", "person"),
				resource.TestCheckResourceAttr("ledger_sorting_rule.words", "enabled", "true"),
				resource.TestCheckResourceAttr("ledger_sorting_rule.merchant", "amount_from", "100.0"),
				resource.TestCheckResourceAttr("data.ledger_sorting_rule.one", "words", "city transit"),
				resource.TestCheckResourceAttr("data.ledger_sorting_rules.all", "items.#", "2"),
				resource.TestCheckNoResourceAttr("data.ledger_sorting_rules.all", "items.0.words"),
				resource.TestCheckResourceAttr("data.ledger_sorting_rules.text", "items.#", "1"),
				resource.TestCheckResourceAttr("data.ledger_sorting_rules.text", "items.0.words", "city transit"),
			)},
			{ResourceName: "ledger_sorting_rule.merchant", ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"amount_from"}},
			{Config: sortingConfig("city tram", `  enabled = false`), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("ledger_sorting_rule.words", "words", "city tram"),
				resource.TestCheckResourceAttr("ledger_sorting_rule.words", "enabled", "false"),
				resource.TestCheckNoResourceAttr("ledger_sorting_rule.words", "title"),
			)},
			{Config: sortingConfig("city tram", "") + `
resource "ledger_category" "other" {
  name = "Other"
}

resource "ledger_sorting_rule" "clash" {
  words       = "city tram"
  direction   = "out"
  category_id = ledger_category.other.id
}
`, ExpectError: regexp.MustCompile("sorting_rule_conflict")},
		},
	})
}

func contractConfig(contract string) string {
	return `
resource "ledger_commitment" "car" {
  name       = "Car lease"
  kind       = "service"
  amount     = "250.00"
  currency   = "EUR"
  start_date = "2026-01-15"
  end_date   = "2028-12-15"

  schedule = {
    frequency = "monthly"
    interval  = 1
    day       = 15
  }
}
` + contract
}

const contractData = `
data "ledger_commitment_contract" "car" {
  commitment_id = ledger_commitment.car.id
  depends_on    = [ledger_commitment_contract.car]
}
`

func TestCommitmentContract(t *testing.T) {
	c := merchantFixture(t)
	var commitment string
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		Steps: []resource.TestStep{
			{Config: contractConfig(`
resource "ledger_commitment_contract" "car" {
  commitment_id = ledger_commitment.car.id
  kind          = "lease"
  signed_on     = "2025-12-20"
  currency      = "EUR"
  total         = "9500.00"
  deposit       = "500"
}
` + contractData), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("ledger_commitment_contract.car", "total", "9500.00"),
				resource.TestCheckResourceAttr("ledger_commitment_contract.car", "deposit", "500"),
				resource.TestCheckNoResourceAttr("ledger_commitment_contract.car", "final"),
				resource.TestCheckResourceAttr("data.ledger_commitment_contract.car", "kind", "lease"),
				resource.TestCheckResourceAttr("data.ledger_commitment_contract.car", "currency", "EUR"),
				func(s *terraform.State) error {
					commitment = s.RootModule().Resources["ledger_commitment.car"].Primary.ID
					return nil
				},
			)},
			{ResourceName: "ledger_commitment_contract.car", ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"deposit", "total"}},
			{Config: contractConfig(`
resource "ledger_commitment_contract" "car" {
  commitment_id     = ledger_commitment.car.id
  kind              = "fixed_term"
  paid_before_count = 2
}
` + contractData), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("ledger_commitment_contract.car", "paid_before_count", "2"),
				resource.TestCheckNoResourceAttr("ledger_commitment_contract.car", "total"),
				resource.TestCheckNoResourceAttr("ledger_commitment_contract.car", "currency"),
			)},
			{Config: contractConfig(""), Check: func(*terraform.State) error {
				if _, err := c.GetContract(context.Background(), commitment); !client.IsNotFound(err) {
					return fmt.Errorf("the contract should be gone, got error %w", err)
				}
				return nil
			}},
		},
	})
}

const understandSettings = `
resource "ledger_settings_learning" "this" {
  mode = "ask"
}

resource "ledger_settings_appearance" "this" {
  icons = false
}

resource "ledger_settings_logos" "this" {
  enabled            = false
  api_key_wo         = "@@KEY@@"
  api_key_wo_version = 1
}

resource "ledger_settings_assistant" "this" {
  api_key_wo          = "@@KEY@@"
  api_key_wo_version  = 1
  send_counterparty   = false
  limits_daily        = 50
  limits_session_time = "5m"
  limits_monthly_cost = "5.0"
}
`

func TestNewerSettingsGroups(t *testing.T) {
	userFixture(t)
	config := strings.ReplaceAll(understandSettings, "@@KEY@@", accSettingsSecret1)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		Steps: []resource.TestStep{
			{Config: config, Check: resource.ComposeAggregateTestCheckFunc(
				noAccSecret(accSettingsSecret1),
				resource.TestCheckResourceAttr("ledger_settings_learning.this", "mode", "ask"),
				resource.TestCheckResourceAttr("ledger_settings_appearance.this", "icons", "false"),
				resource.TestCheckResourceAttr("ledger_settings_logos.this", "api_key_set", "true"),
				resource.TestCheckResourceAttr("ledger_settings_assistant.this", "api_key_set", "true"),
				resource.TestCheckResourceAttr("ledger_settings_assistant.this", "limits_monthly_cost", "5.0"),
				resource.TestCheckResourceAttr("ledger_settings_assistant.this", "limits_session_time", "5m"),
			)},
			{ResourceName: "ledger_settings_learning.this", ImportState: true, ImportStateId: "learning", ImportStateVerify: true},
		},
	})
}

// TestJobsAndAlertKindSettings runs where the Ledger under test has these groups.
func TestJobsAndAlertKindSettings(t *testing.T) {
	_, c := userFixture(t)
	if _, err := c.GetSettingsGroup(context.Background(), client.SettingsJobs); client.IsNotFound(err) {
		t.Skip("the pinned Ledger has no jobs and alert-kind settings yet")
	}
	const config = `
resource "ledger_settings_jobs" "this" {
  retention = "720h"
}

resource "ledger_settings_alert_kind" "low_balance" {
  name     = "low_balance"
  enabled  = true
  amount   = "100.00"
  currency = "EUR"
}

resource "ledger_settings_alert_kind" "budget_near" {
  name    = "budget_near"
  pulse   = "off"
  percent = 70
}
`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		Steps: []resource.TestStep{
			{Config: config, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("ledger_settings_jobs.this", "retention", "720h"),
				resource.TestCheckResourceAttr("ledger_settings_alert_kind.low_balance", "amount", "100.00"),
				resource.TestCheckResourceAttr("ledger_settings_alert_kind.budget_near", "percent", "70"),
				resource.TestCheckResourceAttr("ledger_settings_alert_kind.budget_near", "pulse", "off"),
			)},
			{ResourceName: "ledger_settings_alert_kind.budget_near", ImportState: true, ImportStateId: "budget_near", ImportStateVerify: true},
		},
	})
}
