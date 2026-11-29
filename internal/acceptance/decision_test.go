package acceptance

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/aurimasniekis/terraform-provider-ledger/internal/client"
)

// The key below is a synthetic value for a throwaway local Ledger; no provider is ever contacted (no transaction exists
// to decide on, and the key is only sealed and stored).
const accDecisionKey = "acceptance-decision-api-key"

// decisionHead is the provider and the categorisation task. The model and the fallback routes are the inputs the plan-check
// steps change; fallback is a complete HCL line (or empty, which leaves the attribute out, as the base configuration does).
func decisionHead(model, fallback string) string {
	return `
resource "ledger_decision_provider" "openai" {
  name               = "openai"
  api_key_wo         = "` + accDecisionKey + `"
  api_key_wo_version = 1
}

resource "ledger_decision_task" "categorisation" {
  name              = "categorisation"
  depends_on        = [ledger_decision_provider.openai]
  enabled           = true
  decision_provider = "openai"
  model             = "` + model + `"
  fields            = ["description", "amount", "candidate_names"]
  monthly_requests  = 500
  auto_apply        = true

  auto_apply_min_confidence = "0.85"
` + fallback + `}
`
}

// TestDecisionResources runs the decision provider, task and consent resources against the pinned Ledger with its root
// token: a write-only provider key (set, never in state), an enabled task validated by Ledger, a consent granted with an
// attestation-free statement, import of all three, the data sources, and destroy (reset, reset, revoke).
func TestDecisionResources(t *testing.T) {
	s, c := userFixture(t)
	head := decisionHead("acceptance-model", "")
	const consent = `
resource "ledger_decision_consent" "openai_categorisation" {
  depends_on        = [ledger_decision_task.categorisation]
  decision_provider = "openai"
  purpose           = "categorisation"
  terms             = "acceptance-terms-v1"
  fields            = ["description", "amount", "candidate_names"]
}
`
	base := head + consent
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		Steps: []resource.TestStep{
			// Ledger validates an enabled task: without the provider's key it is refused and the reason is shown.
			{Config: `
resource "ledger_decision_task" "categorisation" {
  name              = "categorisation"
  enabled           = true
  decision_provider = "openai"
  model             = "acceptance-model"
}
`, ExpectError: regexp.MustCompile("validation_failed")},
			{Config: base, Check: resource.ComposeAggregateTestCheckFunc(
				noAccSecret(accDecisionKey),
				resource.TestCheckResourceAttr("ledger_decision_provider.openai", "id", "openai"),
				resource.TestCheckResourceAttr("ledger_decision_provider.openai", "api_key_set", "true"),
				resource.TestCheckResourceAttr("ledger_decision_provider.openai", "api_key_source", "api"),
				resource.TestCheckResourceAttr("ledger_decision_provider.openai", "api_key_state", "ok"),
				resource.TestCheckNoResourceAttr("ledger_decision_provider.openai", "api_key_wo"),
				resource.TestCheckResourceAttr("ledger_decision_task.categorisation", "enabled", "true"),
				resource.TestCheckResourceAttr("ledger_decision_task.categorisation", "sources.model", "api"),
				resource.TestCheckResourceAttr("ledger_decision_task.categorisation", "monthly_requests", "500"),
				resource.TestCheckResourceAttr("ledger_decision_task.categorisation", "auto_apply_min_confidence", "0.85"),
				resource.TestCheckResourceAttr("ledger_decision_task.categorisation", "sources.auto_apply_min_confidence", "api"),
				resource.TestCheckResourceAttrSet("ledger_decision_task.categorisation", "apply_state"),
				resource.TestCheckResourceAttr("ledger_decision_task.categorisation", "effective_fields.#", "3"),
				resource.TestCheckResourceAttr("ledger_decision_task.categorisation", "effective_fields.0", "description"),
				resource.TestCheckResourceAttr("ledger_decision_task.categorisation", "effective_fields.1", "amount"),
				resource.TestCheckResourceAttr("ledger_decision_task.categorisation", "effective_fields.2", "candidate_names"),
				resource.TestCheckResourceAttr("ledger_decision_task.categorisation", "effective_fields_by_route.#", "1"),
				resource.TestCheckResourceAttr("ledger_decision_task.categorisation", "effective_fields_by_route.0.route", "openai:acceptance-model"),
				resource.TestCheckResourceAttr("ledger_decision_task.categorisation", "effective_fields_by_route.0.fields.#", "3"),
				resource.TestCheckResourceAttr("ledger_decision_task.categorisation", "effective_fields_by_route.0.fields.2", "candidate_names"),
				resource.TestCheckResourceAttr("ledger_decision_consent.openai_categorisation", "state", "active"),
				resource.TestCheckResourceAttr("ledger_decision_consent.openai_categorisation", "attestations.#", "0"),
				resource.TestCheckResourceAttr("ledger_decision_consent.openai_categorisation", "fields.#", "3"),
			)},
			// A change of the model or of the fallback routes makes effective_fields and effective_fields_by_route unknown in
			// the plan: Ledger decides what a provider receives from them, so the value of the last apply is not reused.
			// Each step changes one input only, so each check stands for that input. The last step restores the base.
			{Config: decisionHead("acceptance-model-2", "") + consent, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectUnknownValue("ledger_decision_task.categorisation", tfjsonpath.New("effective_fields")),
				plancheck.ExpectUnknownValue("ledger_decision_task.categorisation", tfjsonpath.New("effective_fields_by_route")),
			}}},
			{Config: decisionHead("acceptance-model-2", "  fallback          = [\"openai:acceptance-fallback\"]\n") + consent, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectUnknownValue("ledger_decision_task.categorisation", tfjsonpath.New("effective_fields")),
				plancheck.ExpectUnknownValue("ledger_decision_task.categorisation", tfjsonpath.New("effective_fields_by_route")),
			}}},
			{Config: base, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("ledger_decision_task.categorisation", "model", "acceptance-model"),
				resource.TestCheckNoResourceAttr("ledger_decision_task.categorisation", "fallback.#"),
				resource.TestCheckResourceAttr("ledger_decision_task.categorisation", "effective_fields.#", "3"),
				resource.TestCheckResourceAttr("ledger_decision_task.categorisation", "effective_fields_by_route.#", "1"),
			)},
			// A second consent for the same provider and purpose is refused while the first is active.
			{Config: base + `
resource "ledger_decision_consent" "again" {
  depends_on        = [ledger_decision_consent.openai_categorisation]
  decision_provider = "openai"
  purpose           = "categorisation"
  terms             = "acceptance-terms-v2"
  fields            = ["description"]
}
`, ExpectError: regexp.MustCompile("consent_exists")},
			{Config: base, ResourceName: "ledger_decision_provider.openai", ImportState: true, ImportStateId: "openai", ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"api_key_wo_version"}},
			{Config: base, ResourceName: "ledger_decision_task.categorisation", ImportState: true, ImportStateId: "categorisation", ImportStateVerify: true},
			{Config: base, ResourceName: "ledger_decision_consent.openai_categorisation", ImportState: true, ImportStateVerify: true,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					return s.RootModule().Resources["ledger_decision_consent.openai_categorisation"].Primary.ID, nil
				}},
			{Config: base + `
data "ledger_decision_provider" "openai" { name = "openai" }
data "ledger_decision_task" "categorisation" { name = "categorisation" }
data "ledger_decision_consents" "active" { state = "active" }
data "ledger_decision_consent" "one" { id = ledger_decision_consent.openai_categorisation.id }
`, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.ledger_decision_provider.openai", "api_key_set", "true"),
				resource.TestCheckResourceAttr("data.ledger_decision_task.categorisation", "model", "acceptance-model"),
				resource.TestCheckResourceAttr("data.ledger_decision_task.categorisation", "auto_apply_min_confidence", "0.85"),
				resource.TestCheckResourceAttr("data.ledger_decision_task.categorisation", "effective_fields.#", "3"),
				resource.TestCheckResourceAttr("data.ledger_decision_task.categorisation", "effective_fields.1", "amount"),
				resource.TestCheckResourceAttr("data.ledger_decision_task.categorisation", "effective_fields_by_route.0.route", "openai:acceptance-model"),
				resource.TestCheckResourceAttr("data.ledger_decision_task.categorisation", "effective_fields_by_route.0.fields.0", "description"),
				resource.TestCheckResourceAttr("data.ledger_decision_consents.active", "consents.#", "1"),
				resource.TestCheckResourceAttr("data.ledger_decision_consent.one", "state", "active"),
				noAccSecret(accDecisionKey),
			)},
			// Revoking a consent is a sensitive write: destroying it with a token that is not the root token fails with
			// root_token_required and the consent stays active. The root token is restored for the final destroy.
			{PreConfig: func() {
				code, body := postJSON(t, s, "/api/v1/auth/tokens", s.Token.Reveal(), map[string]any{"name": "integrations-only", "grants": []string{"integrations:read", "integrations:write"}})
				if code != http.StatusCreated {
					t.Fatalf("creating a limited token: HTTP %d", code)
				}
				var created struct {
					Secret string `json:"secret"`
				}
				if err := json.Unmarshal(body, &created); err != nil || created.Secret == "" {
					t.Fatal("the limited token answer carries no secret")
				}
				t.Setenv("LEDGER_TOKEN", created.Secret)
			}, Config: head, ExpectError: regexp.MustCompile(`(?s)Revoking the consent failed.*root_token_required`)},
			{PreConfig: func() {
				t.Setenv("LEDGER_TOKEN", s.Token.Reveal())
				consents, err := c.ListDecisionConsents(context.Background(), "openai", "categorisation", "active")
				if err != nil || len(consents) != 1 || consents[0].State != "active" {
					t.Fatalf("the consent must stay active after the refused destroy: %+v, %v", consents, err)
				}
			}, Config: base, PlanOnly: true},
		},
	})

	// Destroy revoked the consent (the record stays as history), reset the task and cleared the stored key.
	ctx := context.Background()
	consents, err := c.ListDecisionConsents(ctx, "openai", "categorisation", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(consents) != 1 || consents[0].State != "revoked" || consents[0].RevokedAt == nil {
		t.Errorf("the consent must stay as a revoked record: %+v", consents)
	}
	p, err := c.GetDecisionObject(ctx, client.DecisionProviderObject, "openai")
	if err != nil {
		t.Fatal(err)
	}
	var keySet bool
	if ok, err := p.Member("api_key_set", &keySet); err != nil || !ok || keySet {
		t.Errorf("destroy did not clear the stored key (present %v, set %v, err %v)", ok, keySet, err)
	}
	task, err := c.GetDecisionObject(ctx, client.DecisionTaskObject, "categorisation")
	if err != nil {
		t.Fatal(err)
	}
	if task.Sources["model"] == "api" {
		t.Error(fmt.Sprint("destroy did not reset the task: ", task.Sources))
	}
}
