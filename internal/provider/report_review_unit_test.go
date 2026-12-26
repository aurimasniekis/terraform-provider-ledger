package provider

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// The read-only views of ADR-0021 against canned answers: what a local Ledger cannot produce (alerts, suggestions) and
// the rule that a part without its grant is null, not zero.
func TestReviewDataSources(t *testing.T) {
	requireTerraform(t)
	const alert = `{"id":"01JD3Y4C8V9M2Q7W5R6T0XZ020","kind":"unmatched_overdue","object_type":"occurrence","object_id":"01JD3Y4C8V9M2Q7W5R6T0XZ001",
"facts":{"due_date":"2026-03-01","outstanding":"850.10","currency":"EUR"},"message":"Rent is overdue.","model_text":null,"state":"open","created_at":"2026-03-06T00:00:00Z","closed_at":null,"version":1}`
	const suggestion = `{"id":"01JD3Y4C8V9M2Q7W5R6T0XZ030","task":"categorisation","object_type":"transaction","object_id":"01JD3Y4C8V9M2Q7W5R6T0XZ031","state":"pending",
"suggested_by":{"provider":"example","model":"m1","label":"example/m1"},"provenance":"suggested by example/m1","response_id":null,
"decision":{"choice":"01JD3Y4C8V9M2Q7W5R6T0XZ032","choices":[],"confidence":"0.80"},"auto_apply":false,"auto_apply_floor":null,"auto_apply_blocked":false,
"reversal":null,"created_at":"2026-03-06T00:00:00Z","decided_at":null,"version":1}`
	srv := httptest.NewServer(withAPIDocument(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var body string
		switch r.URL.Path {
		case "/api/v1/attention":
			body = `{"as_of":"2026-03-10","matches":{"suggested":2,"needs_review":1,"to_review":2},"suggestions_pending":null,"alerts_open":null,"connections":null,"unmatched_outgoing":null,
"overdue":[{"currency":"EUR","count":1,"amount":{"amount":"850.10","currency":"EUR"}}]}`
		case "/api/v1/payment-matches/counts":
			body = `{"to_review":2,"confirmed":7,"closed":0}`
		case "/api/v1/alerts":
			body = `{"items":[` + alert + `],"next_cursor":null}`
		case "/api/v1/alerts/01JD3Y4C8V9M2Q7W5R6T0XZ020":
			body = alert
		case "/api/v1/suggestions":
			body = `{"items":[` + suggestion + `],"next_cursor":null}`
		case "/api/v1/suggestions/01JD3Y4C8V9M2Q7W5R6T0XZ030":
			body = suggestion
		default:
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(body))
	})))
	t.Cleanup(srv.Close)
	t.Setenv("LEDGER_ENDPOINT", srv.URL)
	t.Setenv("LEDGER_TOKEN", "unit-token")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: map[string]func() (tfprotov6.ProviderServer, error){"ledger": providerserver.NewProtocol6WithError(New("test")())},
		Steps: []resource.TestStep{{Config: `
data "ledger_attention" "a" {}
data "ledger_payment_match_counts" "c" {}
data "ledger_alerts" "all" { state = ["open"] }
data "ledger_alert" "one" { id = "01JD3Y4C8V9M2Q7W5R6T0XZ020" }
data "ledger_suggestions" "all" {}
data "ledger_suggestion" "one" { id = "01JD3Y4C8V9M2Q7W5R6T0XZ030" }
`, Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr("data.ledger_attention.a", "matches.to_review", "2"),
			resource.TestCheckNoResourceAttr("data.ledger_attention.a", "suggestions_pending"),
			resource.TestCheckNoResourceAttr("data.ledger_attention.a", "connections.needs_action"),
			resource.TestCheckResourceAttr("data.ledger_attention.a", "overdue.0.amount.amount", "850.10"),
			resource.TestCheckResourceAttr("data.ledger_payment_match_counts.c", "confirmed", "7"),
			resource.TestCheckResourceAttr("data.ledger_alerts.all", "items.0.facts", `{"currency":"EUR","due_date":"2026-03-01","outstanding":"850.10"}`),
			resource.TestCheckResourceAttr("data.ledger_alert.one", "message", "Rent is overdue."),
			resource.TestCheckNoResourceAttr("data.ledger_alert.one", "model_text.text"),
			resource.TestCheckResourceAttr("data.ledger_suggestions.all", "items.0.decision.confidence", "0.80"),
			resource.TestCheckResourceAttr("data.ledger_suggestion.one", "suggested_by.label", "example/m1"),
		)}},
	})
}

// The bank's description of a matched payment stays out of the monthly summary, so an upgrade does not start writing it
// into the state of existing users (ADR-0021).
func TestMonthlySummaryLeavesBankTextOut(t *testing.T) {
	requireTerraform(t)
	const text = "SYNTHETIC BANK TEXT"
	srv := httptest.NewServer(withAPIDocument(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/occurrences/summary" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"month":"2026-03","as_of":"2026-03-10","filter":null,"carried_in":[],"totals":[],"freshness":null,"items":[{
"id":"01JD3Y4C8V9M2Q7W5R6T0XZ001","evidence":[{"kind":"bank_transaction","id":"01JD3Y4C8V9M2Q7W5R6T0XZ040","amount":{"amount":"850.10","currency":"EUR"},
"date":"2026-03-02","counted":true,"bank":{"source":"bank","transaction_id":"01JD3Y4C8V9M2Q7W5R6T0XZ041","booking_date":"2026-03-02",
"description":"` + text + `","bank_text_redacted":false,"purged_at":null}}]}]}`))
	})))
	t.Cleanup(srv.Close)
	t.Setenv("LEDGER_ENDPOINT", srv.URL)
	t.Setenv("LEDGER_TOKEN", "unit-token")
	const name = "data.ledger_monthly_summary.m"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: map[string]func() (tfprotov6.ProviderServer, error){"ledger": providerserver.NewProtocol6WithError(New("test")())},
		Steps: []resource.TestStep{{Config: `data "ledger_monthly_summary" "m" { month = "2026-03" }`, Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(name, "items.0.evidence.0.bank.transaction_id", "01JD3Y4C8V9M2Q7W5R6T0XZ041"),
			resource.TestCheckNoResourceAttr(name, "items.0.evidence.0.bank.description"),
			func(s *terraform.State) error {
				for key, value := range s.RootModule().Resources[name].Primary.Attributes {
					if strings.Contains(value, text) {
						return fmt.Errorf("the bank's text reached the state in %s", key)
					}
				}
				return nil
			},
		)}},
	})
}

// The bank reading of the monthly summary (go-ledger ADR-0119) is shown as the server sends it. An older server does not
// send the members: they must read as null, not fail the read.
func TestMonthlySummaryShowsBankReading(t *testing.T) {
	const name = "data.ledger_monthly_summary.m"
	t.Run("current server", func(t *testing.T) {
		checkMonthlySummaryBank(t, `{"available":true,"connections":2,"state":"stale","last_success_at":"2026-03-01T08:00:00Z","note":"Bank data is stale.",
"reading":"stale","banks":2,"banks_affected":1,"accounts":3,"bank_date":"2026-02-27","oldest_success_at":"2026-02-28T08:00:00Z"}`,
			resource.TestCheckResourceAttr(name, "freshness.bank.state", "stale"),
			resource.TestCheckResourceAttr(name, "freshness.bank.reading", "stale"),
			resource.TestCheckResourceAttr(name, "freshness.bank.banks", "2"),
			resource.TestCheckResourceAttr(name, "freshness.bank.banks_affected", "1"),
			resource.TestCheckResourceAttr(name, "freshness.bank.accounts", "3"),
			resource.TestCheckResourceAttr(name, "freshness.bank.bank_date", "2026-02-27"),
			resource.TestCheckResourceAttr(name, "freshness.bank.oldest_success_at", "2026-02-28T08:00:00Z"),
		)
	})
	t.Run("older server", func(t *testing.T) {
		checkMonthlySummaryBank(t, `{"available":true,"connections":1,"state":"fresh","last_success_at":"2026-03-01T08:00:00Z","note":"Bank data is current."}`,
			resource.TestCheckResourceAttr(name, "freshness.bank.state", "fresh"),
			resource.TestCheckNoResourceAttr(name, "freshness.bank.reading"),
			resource.TestCheckNoResourceAttr(name, "freshness.bank.banks"),
			resource.TestCheckNoResourceAttr(name, "freshness.bank.banks_affected"),
			resource.TestCheckNoResourceAttr(name, "freshness.bank.accounts"),
			resource.TestCheckNoResourceAttr(name, "freshness.bank.bank_date"),
			resource.TestCheckNoResourceAttr(name, "freshness.bank.oldest_success_at"),
		)
	})
}

// checkMonthlySummaryBank reads the month summary from a canned server whose freshness.bank is bankJSON.
func checkMonthlySummaryBank(t *testing.T, bankJSON string, checks ...resource.TestCheckFunc) {
	t.Helper()
	requireTerraform(t)
	srv := httptest.NewServer(withAPIDocument(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/occurrences/summary" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"as_of":"2026-03-10","filter":null,"carried_in":[],"totals":[],"items":[],"freshness":{"computed_at":"2026-03-10T08:00:00Z","occurrences_changed_at":null,"bank":` + bankJSON + `}}`))
	})))
	t.Cleanup(srv.Close)
	t.Setenv("LEDGER_ENDPOINT", srv.URL)
	t.Setenv("LEDGER_TOKEN", "unit-token")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: map[string]func() (tfprotov6.ProviderServer, error){"ledger": providerserver.NewProtocol6WithError(New("test")())},
		Steps:                    []resource.TestStep{{Config: `data "ledger_monthly_summary" "m" { month = "2026-03" }`, Check: resource.ComposeAggregateTestCheckFunc(checks...)}},
	})
}
