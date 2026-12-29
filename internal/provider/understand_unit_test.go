package provider

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// unitFactories serves h as the Ledger API to the provider.
func unitFactories(t *testing.T, h http.HandlerFunc) map[string]func() (tfprotov6.ProviderServer, error) {
	t.Helper()
	requireTerraform(t)
	srv := httptest.NewServer(withAPIDocument(h))
	t.Cleanup(srv.Close)
	t.Setenv("LEDGER_ENDPOINT", srv.URL)
	t.Setenv("LEDGER_TOKEN", "unit-token")
	return map[string]func() (tfprotov6.ProviderServer, error){"ledger": providerserver.NewProtocol6WithError(New("test")())}
}

func sendJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// The names, amounts and words below are synthetic.
func TestAlertsLeaveBankAmountsOutUnlessAsked(t *testing.T) {
	alert := func(id, kind, balance string) map[string]any {
		return map[string]any{"id": id, "kind": kind, "object_type": "bank_account", "object_id": "01JD3Y4C8V9M2Q7W5R6T0XZBNA",
			"facts": map[string]any{"balance": balance}, "message": "balance " + balance, "model_text": nil, "state": "open",
			"created_at": "2026-12-01T00:00:00Z", "closed_at": nil, "version": 1}
	}
	factories := unitFactories(t, func(w http.ResponseWriter, r *http.Request) {
		sendJSON(w, 200, map[string]any{"items": []any{alert("A1", "low_balance", "12.34"), alert("A2", "unmatched_overdue", "56.78")}, "next_cursor": nil})
	})
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{
			{Config: `data "ledger_alerts" "a" {}`, Check: tfresource.ComposeAggregateTestCheckFunc(
				tfresource.TestCheckResourceAttr("data.ledger_alerts.a", "items.0.kind", "low_balance"),
				tfresource.TestCheckNoResourceAttr("data.ledger_alerts.a", "items.0.facts"),
				tfresource.TestCheckNoResourceAttr("data.ledger_alerts.a", "items.0.message"),
				tfresource.TestCheckResourceAttr("data.ledger_alerts.a", "items.1.message", "balance 56.78"),
				settingsNoSecret("12.34"),
			)},
			{Config: `data "ledger_alerts" "a" { include_bank_amounts = true }`, Check: tfresource.ComposeAggregateTestCheckFunc(
				tfresource.TestCheckResourceAttr("data.ledger_alerts.a", "items.0.message", "balance 12.34"),
				tfresource.TestCheckResourceAttrSet("data.ledger_alerts.a", "items.0.facts"),
			)},
		},
	})
}

// A Ledger without the routes answers 404 for them: reading something in state must say so, never drop it.
func TestOlderLedgerNeverDropsStateOrPretends(t *testing.T) {
	const id = "01JD3Y4C8V9M2Q7W5R6T0XZBNA"
	var mu sync.Mutex
	older := false
	rule := map[string]any{"id": id, "match": map[string]any{"words": "city transit"}, "set": map[string]any{"title": "Transit"},
		"enabled": true, "made_by": "person", "version": 1, "created_at": "2026-12-01T00:00:00Z", "updated_at": "2026-12-01T00:00:00Z"}
	factories := unitFactories(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case older:
			sendJSON(w, 404, map[string]any{"code": "not_found", "message": "no such route"})
		case r.Method == http.MethodDelete:
			w.WriteHeader(204)
		default:
			code := 200
			if r.Method == http.MethodPost {
				code = 201
			}
			sendJSON(w, code, rule)
		}
	})
	const cfg = `resource "ledger_sorting_rule" "r" {
  words = "City Transit"
  title = "Transit"
}`
	set := func(v bool) func() {
		return func() { mu.Lock(); older = v; mu.Unlock() }
	}
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{
			{Config: cfg, Check: tfresource.TestCheckResourceAttr("ledger_sorting_rule.r", "words", "City Transit")},
			{PreConfig: set(true), Config: cfg, ExpectError: regexp.MustCompile("This Ledger has no sorting rules")},
			{PreConfig: set(false), Config: cfg, PlanOnly: true},
		},
	})
}

// Changing only the alerts switch of a budget sends the latest amount back for its own month, so that the history is
// left as it is.
func TestBudgetNotifyAloneKeepsTheHistory(t *testing.T) {
	const id = "01JD3Y4C8V9M2Q7W5R6T0XZBNA"
	var mu sync.Mutex
	notify, version := true, 1
	var patches []string
	factories := unitFactories(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodDelete:
			w.WriteHeader(204)
			return
		case http.MethodPatch:
			raw, _ := io.ReadAll(r.Body)
			patches = append(patches, string(raw))
			notify, version = !strings.Contains(string(raw), `"notify":false`), version+1
		}
		code := 200
		if r.Method == http.MethodPost {
			code = 201
		}
		sendJSON(w, code, map[string]any{"id": id, "category": map[string]any{"id": id, "name": "Food"}, "label": nil, "currency": "EUR",
			"amounts": []any{map[string]any{"from_month": "2026-03", "amount": map[string]any{"amount": "400.00", "currency": "EUR"}}},
			"notify":  notify, "used": map[string]any{"amount": "123.45", "currency": "EUR"}, "version": version,
			"created_at": "2026-03-01T00:00:00Z", "updated_at": "2026-03-01T00:00:00Z"})
	})
	cfg := func(notify bool) string {
		return fmt.Sprintf("resource \"ledger_budget\" \"b\" {\n  category_id = %q\n  currency = \"EUR\"\n  amount = \"400\"\n  notify = %t\n}\n", id, notify)
	}
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{
			{Config: cfg(true), Check: tfresource.ComposeAggregateTestCheckFunc(
				tfresource.TestCheckResourceAttr("ledger_budget.b", "amount", "400"),
				settingsNoSecret("123.45"),
			)},
			{Config: cfg(false), Check: func(*terraform.State) error {
				mu.Lock()
				defer mu.Unlock()
				want := `{"amount":{"amount":"400.00","currency":"EUR"},"from_month":"2026-03","notify":false}`
				if len(patches) != 1 || strings.TrimSpace(patches[0]) != want {
					return fmt.Errorf("patches = %q", patches)
				}
				return nil
			}},
		},
	})
}

func TestAlertKindRefusesAnotherKindsValue(t *testing.T) {
	factories := unitFactories(t, func(w http.ResponseWriter, r *http.Request) {
		sendJSON(w, 404, map[string]any{"code": "not_found", "message": "unused"})
	})
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{{
			Config: `resource "ledger_settings_alert_kind" "a" {
  name = "budget_near"
  days = 3
}`,
			PlanOnly:    true,
			ExpectError: regexp.MustCompile("budget_near has no days"),
		}},
	})
}
