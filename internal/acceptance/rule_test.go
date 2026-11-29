package acceptance

import (
	"context"
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const accRuleExpression = "lowercase(tx.description) contains 'netflix' and occ.commitment == 'Streaming' and decimal_cmp(tx.amount, occ.amount) <= 0"

func accRuleConfig(name, expression, attrs string) string {
	return fmt.Sprintf(`
resource "ledger_rule" "r" {
  name       = %q
  expression = %q
%s}

data "ledger_rule" "by_id" {
  id = ledger_rule.r.id
}

data "ledger_rules" "all" {
  include_archived = true
  depends_on       = [ledger_rule.r]
}
`, name, expression, attrs)
}

// TestRuleResource runs ledger_rule against the pinned Ledger with its root token: create, in-place update, archive and
// unarchive, a confirming rule (a sensitive write that the root token allows), compile errors with their line and
// column at plan and apply, import and the data sources.
func TestRuleResource(t *testing.T) {
	c := merchantFixture(t)
	ctx := context.Background()
	base := accRuleConfig("Netflix", accRuleExpression, "")
	bad := accRuleConfig("Netflix", "tx.currency == 'EUR' and\nlen(tx.description) > 3", "")
	compileErr := regexp.MustCompile(`(?s)The expression does not compile.*\(line 2, column 1\)`)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		Steps: []resource.TestStep{
			{Config: bad, PlanOnly: true, ExpectError: compileErr},
			{Config: bad, ExpectError: compileErr},
			{Config: base, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("ledger_rule.r", "purpose", "matching"),
				resource.TestCheckResourceAttr("ledger_rule.r", "confirming", "false"),
				resource.TestCheckResourceAttr("ledger_rule.r", "priority", "100"),
				resource.TestCheckResourceAttr("ledger_rule.r", "enabled", "true"),
				resource.TestCheckResourceAttr("ledger_rule.r", "archived", "false"),
				resource.TestCheckResourceAttr("ledger_rule.r", "version", "1"),
				resource.TestCheckResourceAttrPair("data.ledger_rule.by_id", "name", "ledger_rule.r", "name"),
				resource.TestCheckResourceAttr("data.ledger_rule.by_id", "expression", accRuleExpression),
				resource.TestCheckResourceAttr("data.ledger_rules.all", "items.#", "1"),
			)},
			{Config: base, PlanOnly: true},
			{ResourceName: "ledger_rule.r", ImportState: true, ImportStateVerify: true},
			{Config: accRuleConfig("Netflix", accRuleExpression+" and tx.currency == 'EUR'", "  priority = 10\n  enabled  = false\n"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("ledger_rule.r", "priority", "10"),
				resource.TestCheckResourceAttr("ledger_rule.r", "enabled", "false"),
				resource.TestCheckResourceAttr("ledger_rule.r", "version", "2"),
			)},
			// Archiving keeps the rule and its name.
			{Config: accRuleConfig("Netflix", accRuleExpression+" and tx.currency == 'EUR'", "  priority = 10\n  enabled  = false\n  archived = true\n"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("ledger_rule.r", "archived", "true"),
				resource.TestCheckResourceAttrSet("ledger_rule.r", "archived_at"),
				resource.TestCheckResourceAttr("data.ledger_rules.all", "items.#", "1"),
			)},
			{Config: accRuleConfig("Netflix", accRuleExpression+" and tx.currency == 'EUR'", "  priority = 10\n  enabled  = false\n  archived = true\n"), PlanOnly: true},
			// A confirming rule is a sensitive write; the root token of the root account may make it, and may unarchive it.
			{Config: accRuleConfig("Netflix", accRuleExpression, "  confirming = true\n  archived   = true\n"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("ledger_rule.r", "confirming", "true"),
				resource.TestCheckResourceAttr("ledger_rule.r", "enabled", "true"),
			)},
			{Config: accRuleConfig("Netflix", accRuleExpression, "  confirming = true\n"), Check: resource.TestCheckResourceAttr("ledger_rule.r", "archived", "false")},
			// Drift: a person disables it in Ledger; the plan shows it and apply puts it back.
			{
				PreConfig: func() {
					rs, err := c.ListRules(ctx, true)
					if err != nil || len(rs) != 1 {
						t.Fatalf("listing rules: %v (%d)", err, len(rs))
					}
					if _, err := c.UpdateRule(ctx, rs[0].ID, rs[0].Version, map[string]any{"priority": 900}); err != nil {
						t.Fatal(err)
					}
				},
				Config: accRuleConfig("Netflix", accRuleExpression, "  confirming = true\n"), PlanOnly: true, ExpectNonEmptyPlan: true,
			},
			{Config: accRuleConfig("Netflix", accRuleExpression, "  confirming = true\n"), Check: resource.TestCheckResourceAttr("ledger_rule.r", "priority", "100")},
		},
		CheckDestroy: func(*terraform.State) error {
			rs, err := c.ListRules(ctx, true)
			if err != nil {
				return err
			}
			if len(rs) != 0 {
				return fmt.Errorf("%d rules left after destroy", len(rs))
			}
			return nil
		},
	})
}
