package provider

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// The read-only views of ADR-0021 against canned answers: what a local Ledger cannot produce (alerts, suggestions) and
// the rule that a part without its grant is null, not zero.
func TestReviewDataSources(t *testing.T) {
	requireTerraform(t)
	const alert = `{"id":"01JD3Y4C8V9M2Q7W5R6T0XZ020","kind":"unmatched_overdue","object_type":"occurrence","object_id":"01JD3Y4C8V9M2Q7W5R6T0XZ001",
"facts":{"amount":"850.10","currency":"EUR"},"message":"Rent is overdue.","model_text":null,"state":"open","created_at":"2026-03-06T00:00:00Z","closed_at":null,"version":1}`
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
			resource.TestCheckResourceAttr("data.ledger_alerts.all", "items.0.facts", `{"amount":"850.10","currency":"EUR"}`),
			resource.TestCheckResourceAttr("data.ledger_alert.one", "message", "Rent is overdue."),
			resource.TestCheckNoResourceAttr("data.ledger_alert.one", "model_text.text"),
			resource.TestCheckResourceAttr("data.ledger_suggestions.all", "items.0.decision.confidence", "0.80"),
			resource.TestCheckResourceAttr("data.ledger_suggestion.one", "suggested_by.label", "example/m1"),
		)}},
	})
}
