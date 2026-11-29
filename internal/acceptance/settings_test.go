package acceptance

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/aurimasniekis/terraform-provider-ledger/internal/client"
)

// The secrets below are synthetic values for a throwaway local Ledger.
const (
	accSettingsSecret1 = "acceptance-settings-secret-one"
	accSettingsSecret2 = "acceptance-settings-secret-two"
)

func noAccSecret(secrets ...string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		dump := fmt.Sprintf("%#v", s)
		for _, secret := range secrets {
			if strings.Contains(dump, secret) {
				return fmt.Errorf("the state holds a secret")
			}
		}
		return nil
	}
}

// TestSettingsGroupResources runs the settings group resources against the pinned Ledger with its root token: ordinary
// groups, the reporting zone with its confirmation, a sensitive group with a write-only secret, import, and the
// deployment settings data source. A secret never reaches the state, and Ledger reports it as set.
func TestSettingsGroupResources(t *testing.T) {
	_, c := userFixture(t)
	const ordinary = `
resource "ledger_settings_logging" "this" {
  level = "debug"
}

resource "ledger_settings_mcp" "this" {
  burst = 7
}

resource "ledger_settings_banking" "this" {
  stale_after      = "12h"
  refresh_interval = "90m"
}

resource "ledger_settings_alerts" "this" {
  consent_horizon_days = 10
  interval             = "30m"
}
`
	const sensitive = `
resource "ledger_settings_merchant_enrichment" "this" {
  attribution = "Enriched by an acceptance test"

  api_key_wo         = "@@KEY@@"
  api_key_wo_version = @@VERSION@@
}

resource "ledger_settings_auth" "this" {
  password_min_length = 14
}
`
	withKey := func(key, version string) string {
		return strings.NewReplacer("@@KEY@@", key, "@@VERSION@@", version).Replace(sensitive)
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		Steps: []resource.TestStep{
			// Ordinary groups: durations are kept as written; unwritten members are not managed.
			{Config: ordinary, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("ledger_settings_logging.this", "level", "debug"),
				resource.TestCheckResourceAttr("ledger_settings_logging.this", "sources.level", "api"),
				resource.TestCheckResourceAttr("ledger_settings_logging.this", "version", "2"),
				resource.TestCheckResourceAttr("ledger_settings_mcp.this", "burst", "7"),
				resource.TestCheckNoResourceAttr("ledger_settings_mcp.this", "requests_per_minute"),
				resource.TestCheckResourceAttr("ledger_settings_banking.this", "stale_after", "12h"),
				resource.TestCheckResourceAttr("ledger_settings_banking.this", "refresh_interval", "90m"),
				resource.TestCheckNoResourceAttr("ledger_settings_banking.this", "redirect_url"),
				resource.TestCheckResourceAttr("ledger_settings_alerts.this", "consent_horizon_days", "10"),
				resource.TestCheckResourceAttrSet("ledger_settings_alerts.this", "apply_state"),
				func(*terraform.State) error {
					g, err := c.GetSettingsGroup(context.Background(), client.SettingsLogging)
					if err != nil {
						return err
					}
					var level string
					ok, err := g.Member("level", &level)
					if err != nil {
						return err
					}
					if !ok || level != "debug" {
						return fmt.Errorf("Ledger holds level %q (present: %v)", level, ok)
					}
					return nil
				},
			)},
			// Import adopts what is stored through the API; Ledger's spelling of a duration differs from the written one.
			{Config: ordinary, ResourceName: "ledger_settings_banking.this", ImportState: true, ImportStateId: "banking", ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"stale_after", "refresh_interval"}},
			// The reporting zone needs the confirmation; the captured zone is not a stored value.
			{Config: `
resource "ledger_settings_reporting" "this" {
  timezone = "Asia/Tokyo"
}
`, ExpectError: regexp.MustCompile("reclassification_required")},
			{Config: `
resource "ledger_settings_reporting" "this" {
  timezone   = "Asia/Tokyo"
  currency   = "USD"
  reclassify = true
}
`, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("ledger_settings_reporting.this", "timezone", "Asia/Tokyo"),
				resource.TestCheckResourceAttr("ledger_settings_reporting.this", "sources.timezone", "api"),
				resource.TestCheckResourceAttr("ledger_settings_reporting.this", "currency", "USD"),
			)},
			// A sensitive group with a write-only secret, written with the root token.
			{Config: withKey(accSettingsSecret1, "1"), Check: resource.ComposeAggregateTestCheckFunc(
				noAccSecret(accSettingsSecret1),
				resource.TestCheckResourceAttr("ledger_settings_merchant_enrichment.this", "api_key_set", "true"),
				resource.TestCheckResourceAttr("ledger_settings_merchant_enrichment.this", "api_key_source", "api"),
				resource.TestCheckResourceAttr("ledger_settings_merchant_enrichment.this", "api_key_state", "ok"),
				resource.TestCheckNoResourceAttr("ledger_settings_merchant_enrichment.this", "api_key_wo"),
				resource.TestCheckResourceAttr("ledger_settings_auth.this", "password_min_length", "14"),
			)},
			{Config: withKey(accSettingsSecret2, "2"), Check: resource.ComposeAggregateTestCheckFunc(
				noAccSecret(accSettingsSecret1, accSettingsSecret2),
				resource.TestCheckResourceAttr("ledger_settings_merchant_enrichment.this", "api_key_wo_version", "2"),
				resource.TestCheckResourceAttr("ledger_settings_merchant_enrichment.this", "api_key_set", "true"),
			)},
			// A raised version without a value clears the stored secret.
			{Config: `
resource "ledger_settings_merchant_enrichment" "this" {
  attribution        = "Enriched by an acceptance test"
  api_key_wo_version = 3
}

resource "ledger_settings_auth" "this" {
  password_min_length = 14
}
`, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("ledger_settings_merchant_enrichment.this", "api_key_set", "false"),
				resource.TestCheckNoResourceAttr("ledger_settings_merchant_enrichment.this", "api_key_source"),
			)},
			// The read-only deployment settings; a secret is only ever set or unset.
			{Config: "data \"ledger_deployment_settings\" \"this\" {}\n", Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttrSet("data.ledger_deployment_settings.this", "values.database.path"),
				resource.TestCheckNoResourceAttr("data.ledger_deployment_settings.this", "values.kek.value"),
				noAccSecret("acceptance-only-not-a-secret"),
			)},
		},
	})

	// Dropping the resources from the last step destroyed them: every group was reset, nothing stays stored.
	g, err := c.GetSettingsGroup(context.Background(), client.SettingsLogging)
	if err != nil {
		t.Fatal(err)
	}
	if g.Sources["level"] == "api" {
		t.Errorf("destroy did not reset the logging group: %v", g.Sources)
	}
}
