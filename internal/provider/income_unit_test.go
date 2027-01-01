package provider

import (
	"net/http"
	"regexp"
	"sync"
	"testing"

	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// The names and amounts below are synthetic.

const incomeUnitID = "01JD3Y4C8V9M2Q7W5R6T0XZBNA"

const incomeUnitConfig = `resource "ledger_expected_income" "i" {
  name        = "Pay"
  amount      = "2000"
  currency    = "EUR"
  amount_kind = "exact"
  schedule    = { kind = "last_working_day" }
  start_date  = "2026-01-01"
  payer_key   = "example payer"
}
`

func incomeAnswer(payer any) map[string]any {
	return map[string]any{"id": incomeUnitID, "name": "Pay", "amount": map[string]any{"amount": "2000.00", "currency": "EUR"}, "amount_kind": "exact",
		"account_id": nil, "schedule": map[string]any{"kind": "last_working_day", "every": 1, "day": nil, "weekend": "same"}, "start_date": "2026-01-01",
		"end_date": nil, "payer_key": payer, "starts_stretch": true, "notes": nil, "version": 1, "created_at": "2026-01-01T00:00:00Z", "updated_at": "2026-01-01T00:00:00Z"}
}

// A Ledger before 0.1.9 has no such route: say so, on creating and on reading what is in state.
func TestOlderLedgerHasNoExpectedIncome(t *testing.T) {
	var mu sync.Mutex
	older := true
	factories := unitFactories(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case older:
			sendJSON(w, 404, map[string]any{"code": "not_found", "message": "no such route"})
		case r.Method == http.MethodDelete:
			w.WriteHeader(204)
		case r.Method == http.MethodPost:
			sendJSON(w, 201, incomeAnswer("example payer"))
		default:
			sendJSON(w, 200, incomeAnswer("example payer"))
		}
	})
	set := func(v bool) func() {
		return func() { mu.Lock(); older = v; mu.Unlock() }
	}
	message := regexp.MustCompile(`This Ledger has no expected income[\s\S]*0\.1\.9`)
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{
			{Config: incomeUnitConfig, ExpectError: message},
			{Config: `resource "ledger_commitment" "c" {
  name       = "Rent"
  kind       = "service"
  amount     = "1.00"
  currency   = "EUR"
  start_date = "2026-01-01"
  schedule   = { frequency = "monthly", interval = 1, day = 1 }
  paid_from  = { income_id = "01JD3Y4C8V9M2Q7W5R6T0XZBNA", pick = "after" }
}
`, ExpectError: regexp.MustCompile("paid_from needs Ledger 0.1.9")},
			{PreConfig: set(false), Config: incomeUnitConfig},
			{PreConfig: set(true), Config: incomeUnitConfig, ExpectError: message},
			{PreConfig: set(false), Config: incomeUnitConfig, PlanOnly: true},
		},
	})
}

// Without banking:read Ledger answers no payer although it has one: what is written stays, and is no difference.
func TestPayerHiddenWithoutBankingRead(t *testing.T) {
	factories := unitFactories(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/expected-income-offers":
			sendJSON(w, 403, map[string]any{"code": "forbidden", "message": "needs banking:read"})
		case r.Method == http.MethodDelete:
			w.WriteHeader(204)
		case r.Method == http.MethodPost:
			sendJSON(w, 201, incomeAnswer(nil))
		default:
			sendJSON(w, 200, incomeAnswer(nil))
		}
	})
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{
			{Config: incomeUnitConfig, Check: tfresource.ComposeAggregateTestCheckFunc(
				tfresource.TestCheckResourceAttr("ledger_expected_income.i", "payer_key", "example payer"),
				tfresource.TestCheckResourceAttr("ledger_expected_income.i", "amount", "2000"),
			)},
			{Config: incomeUnitConfig, PlanOnly: true},
		},
	})
}

// What the schema cannot express is refused at plan time.
func TestIncomeSplitValidation(t *testing.T) {
	factories := unitFactories(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) })
	cfg := func(parts string) string {
		return `resource "ledger_expected_income_split" "s" {
  name        = "Pay"
  amount      = "2000"
  currency    = "EUR"
  amount_kind = "exact"
  start_date  = "2026-01-01"
  parts       = [` + parts + `]
}
`
	}
	const rest = `{ share = "rest", schedule = { kind = "last_working_day" } }`
	var steps []tfresource.TestStep
	for parts, want := range map[string]string{
		rest: "2 to 4 parts",
		`{ share = "percent", schedule = { kind = "day_of_month", day = 1 } }, ` + rest:                               "needs percent",
		`{ share = "percent", percent = "40", amount = "1", schedule = { kind = "day_of_month", day = 1 } }, ` + rest: "Amount is calculated",
		rest + `, ` + rest: "last part",
		`{ share = "amount", amount = "1", schedule = { kind = "day_of_month", day = 31 } }, ` + rest: "same day",
		`{ share = "amount", amount = "1", schedule = { kind = "day_of_month" } }, ` + rest:           "needs day",
	} {
		steps = append(steps, tfresource.TestStep{Config: cfg(parts), PlanOnly: true, ExpectError: regexp.MustCompile(want)})
	}
	tfresource.UnitTest(t, tfresource.TestCase{ProtoV6ProviderFactories: factories, Steps: steps})
}
