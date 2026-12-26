package acceptance

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/aurimasniekis/terraform-provider-ledger/internal/client"
	"github.com/aurimasniekis/terraform-provider-ledger/internal/ledgertest"
)

// fakeBank is a loopback stand-in for the Enable Banking API with synthetic data: enough of it for Ledger to connect two
// accounts (a current and a savings account). The application's base_url points at it, so nothing leaves the machine.
type fakeBank struct {
	mu    sync.Mutex
	state string // the consent state Ledger sent with POST /auth
	// validUntil is when the consent ends (RFC 3339); far in the future when empty.
	validUntil string
	// referenceDate is the bank's own date of the balances (YYYY-MM-DD); absent when empty.
	referenceDate string
}

func (f *fakeBank) consentEnd() string {
	if f.validUntil == "" {
		return "2099-01-01T00:00:00Z"
	}
	return f.validUntil
}

func (f *fakeBank) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	send := func(v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	account := func(uid string) map[string]any {
		kind, product := "CACC", "Current account"
		if uid == "uid-savings" {
			kind, product = "SVGS", "Savings account"
		}
		return map[string]any{"uid": uid, "identification_hash": "synthetic-hash-" + uid, "currency": "EUR",
			"cash_account_type": kind, "product": product, "details": product}
	}
	p := r.URL.Path
	switch {
	case p == "/aspsps":
		send(map[string]any{"aspsps": []any{map[string]any{"name": "Example Bank", "country": "FI", "maximum_consent_validity": 7776000, "psu_types": []string{"personal"}}}})
	case r.Method == http.MethodPost && p == "/auth":
		var body struct{ State string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.state = body.State
		f.mu.Unlock()
		send(map[string]any{"url": "https://auth.bank.example/start", "authorization_id": "synthetic-authorization"})
	case r.Method == http.MethodPost && p == "/sessions":
		send(map[string]any{"session_id": "synthetic-session", "accounts": []any{account("uid-current"), account("uid-savings")},
			"access": map[string]any{"valid_until": f.consentEnd()}})
	case strings.HasPrefix(p, "/sessions/"):
		send(map[string]any{"status": "AUTHORIZED", "accounts": []string{"uid-current", "uid-savings"},
			"access": map[string]any{"valid_until": f.consentEnd()}})
	case strings.HasSuffix(p, "/details"):
		send(account(strings.Split(p, "/")[2]))
	case strings.HasSuffix(p, "/balances"):
		balance := map[string]any{"balance_amount": map[string]any{"currency": "EUR", "amount": "100.00"}, "balance_type": "CLBD"}
		if f.referenceDate != "" {
			balance["reference_date"] = f.referenceDate
		}
		send(map[string]any{"balances": []any{balance}})
	case strings.HasSuffix(p, "/transactions"):
		send(map[string]any{"transactions": bankTransactions(strings.Split(p, "/")[2]), "continuation_key": nil})
	default:
		http.NotFound(w, r)
	}
}

// bankTransactions are two synthetic booked transactions of the current account, dated today: one in and one out.
func bankTransactions(uid string) []any {
	if uid != "uid-current" {
		return []any{}
	}
	today := time.Now().UTC().Format(time.DateOnly)
	tx := func(ref, direction, amount string) map[string]any {
		return map[string]any{"entry_reference": ref, "transaction_amount": map[string]any{"currency": "EUR", "amount": amount},
			"credit_debit_indicator": direction, "status": "BOOK", "booking_date": today, "remittance_information": []string{"synthetic " + ref}}
	}
	return []any{tx("in-1", "CRDT", "2000.00"), tx("out-1", "DBIT", "12.50")}
}

// connectFakeBank stores an application that points at a fake bank and connects it, the way the consent callback page
// does, and returns the identifiers of the current and the savings account. No provider resource can do this: consent is
// the person's (ADR-0005).
func connectFakeBank(t *testing.T, s *ledgertest.Server, c *client.Client) (current, savings string) {
	t.Helper()
	return connectBank(t, s, c, &fakeBank{})
}

// consentBank connects a fake bank the test has set up, without fetching anything, and returns the connection's
// identifier. Background refresh is switched off, so nothing is fetched until the test asks for it.
func consentBank(t *testing.T, s *ledgertest.Server, c *client.Client, bank *fakeBank) string {
	t.Helper()
	ctx := context.Background()
	srv := httptest.NewServer(bank)
	t.Cleanup(srv.Close)
	if _, err := c.UpdateSettingsGroup(ctx, client.SettingsBanking, 1, map[string]any{"redirect_url": "http://127.0.0.1:1/connections/callback", "refresh.enabled": false}); err != nil {
		t.Fatal(err)
	}
	key, _ := throwawayKey(t)
	if _, err := c.CreateBankApplication(ctx, client.BankApplicationCreate{Name: "acc-fake", Mode: "developer", Environment: "sandbox",
		AppID: "11111111-2222-3333-4444-555555555555", BaseURL: &srv.URL, PrivateKey: client.Secret(key)}); err != nil {
		t.Fatal(err)
	}
	post := func(path string, body any, want int) []byte {
		status, raw := postJSON(t, s, path, s.Token.Reveal(), body)
		if status != want {
			t.Fatalf("POST %s: HTTP %d %s", path, status, raw)
		}
		return raw
	}
	post("/api/v1/bank-connections", map[string]any{"application": "acc-fake", "institution_id": "Example Bank", "country": "FI"}, http.StatusCreated)
	bank.mu.Lock()
	state := bank.state
	bank.mu.Unlock()
	var conn client.BankConnection
	raw := post("/api/v1/bank-connections/complete", map[string]any{"state": state, "code": "synthetic-code"}, http.StatusOK)
	if err := json.Unmarshal(raw, &conn); err != nil {
		t.Fatal(err)
	}
	return conn.ID
}

// refreshBank fetches a connection's data.
func refreshBank(t *testing.T, s *ledgertest.Server, id string) {
	t.Helper()
	if status, raw := postJSON(t, s, "/api/v1/bank-connections/"+id+"/refresh", s.Token.Reveal(), map[string]any{}); status != http.StatusOK {
		t.Fatalf("refreshing the bank: HTTP %d %s", status, raw)
	}
}

// connectBank is connectFakeBank with a fake bank the test has set up.
func connectBank(t *testing.T, s *ledgertest.Server, c *client.Client, bank *fakeBank) (current, savings string) {
	t.Helper()
	id := consentBank(t, s, c, bank)
	// Accounts are imported by the first refresh.
	refreshBank(t, s, id)
	conn, err := c.GetBankConnection(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range conn.Accounts {
		switch a.Product {
		case "Current account":
			current = a.ID
		case "Savings account":
			savings = a.ID
		}
	}
	if current == "" || savings == "" {
		t.Fatalf("the fake bank's accounts were not imported: %+v", conn.Accounts)
	}
	return current, savings
}

// TestBankAccountPurposeResources runs ledger_bank_account_purpose and ledger_bank_account_purpose_counting against the
// pinned Ledger: adopt, change, drift and a reset made outside Terraform, import, and destroy.
func TestBankAccountPurposeResources(t *testing.T) {
	s, c := userFixture(t)
	current, savings := connectFakeBank(t, s, c)
	ctx := context.Background()
	cfg := func(purpose string, counts bool) string {
		return fmt.Sprintf(`
resource "ledger_bank_account_purpose" "a" {
  account_id = %q
  purpose    = %q
}
resource "ledger_bank_account_purpose_counting" "emergency" {
  purpose               = "emergency_fund"
  counts_toward_balance = %t
}
resource "ledger_bank_account_purpose_counting" "savings" {
  purpose               = "savings"
  counts_toward_balance = false
}
data "ledger_bank_account_purposes" "all" {
  depends_on = [ledger_bank_account_purpose_counting.emergency, ledger_bank_account_purpose_counting.savings]
}
`, current, purpose, counts)
	}
	const a, e = "ledger_bank_account_purpose.a", "ledger_bank_account_purpose_counting.emergency"
	// outOfBand changes, in Ledger, what the resources manage.
	choose := func(purpose string) {
		p, err := c.GetAccountPurpose(ctx, current)
		if err == nil {
			_, err = c.SetAccountPurpose(ctx, current, *p.Version, purpose)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	reset := func() {
		p, err := c.GetAccountPurpose(ctx, current)
		if err == nil {
			err = c.ResetAccountPurpose(ctx, current, *p.Version)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	resetCounting := func() {
		all, err := c.ListAccountPurposeSettings(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range all {
			if x.Purpose == "emergency_fund" && x.Version != nil {
				if err := c.ResetPurposeCounting(ctx, x.Purpose, *x.Version); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		Steps: []resource.TestStep{
			{Config: `resource "ledger_bank_account_purpose_counting" "card" {
  purpose               = "credit_card"
  counts_toward_balance = true
}`, ExpectError: regexp.MustCompile(`never counts`)},
			{Config: `resource "ledger_bank_account_purpose" "none" {
  account_id = "01JD3Y4C8V9M2Q7W5R6T0XZ099"
  purpose    = "savings"
}`, ExpectError: regexp.MustCompile(`No such bank account`)},
			{Config: cfg("savings", true), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(a, "id", current),
				resource.TestCheckResourceAttr(a, "purpose", "savings"),
				resource.TestCheckResourceAttr(a, "purpose_source", "user"),
				resource.TestCheckResourceAttr(a, "default_purpose", "day_to_day"),
				resource.TestCheckResourceAttr(a, "provider_account_type", "CACC"),
				resource.TestCheckResourceAttr(a, "version", "1"),
				resource.TestCheckResourceAttrSet(a, "set_at"),
				resource.TestCheckResourceAttr(e, "counts_toward_balance", "true"),
				resource.TestCheckResourceAttr(e, "is_default", "false"),
				resource.TestCheckResourceAttr(e, "version", "1"),
				// The default value is not stored.
				resource.TestCheckResourceAttr("ledger_bank_account_purpose_counting.savings", "is_default", "true"),
				resource.TestCheckNoResourceAttr("ledger_bank_account_purpose_counting.savings", "version"),
				resource.TestCheckResourceAttr("data.ledger_bank_account_purposes.all", "items.#", "7"),
				resource.TestCheckResourceAttr("data.ledger_bank_account_purposes.all", "items.2.purpose", "emergency_fund"),
				resource.TestCheckResourceAttr("data.ledger_bank_account_purposes.all", "items.2.counts_toward_balance", "true"),
			)},
			{Config: cfg("emergency_fund", false), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(a, "purpose", "emergency_fund"),
				resource.TestCheckResourceAttr(a, "version", "2"),
				resource.TestCheckResourceAttr(e, "counts_toward_balance", "false"),
				resource.TestCheckResourceAttr(e, "version", "2"),
			)},
			{Config: cfg("emergency_fund", true)},
			// Changes made in Ledger are drift, and applying puts them back.
			{PreConfig: func() { choose("other") }, Config: cfg("emergency_fund", true), PlanOnly: true, ExpectNonEmptyPlan: true},
			{Config: cfg("emergency_fund", true), Check: resource.TestCheckResourceAttr(a, "purpose", "emergency_fund")},
			{PreConfig: func() { reset(); resetCounting() }, Config: cfg("emergency_fund", true), PlanOnly: true, ExpectNonEmptyPlan: true},
			{Config: cfg("emergency_fund", true), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(a, "purpose_source", "user"),
				// The new choice continues from the removed one's version (go-ledger migration 0046).
				resource.TestCheckResourceAttr(a, "version", "5"),
				resource.TestCheckResourceAttr(e, "counts_toward_balance", "true"),
				resource.TestCheckResourceAttr(e, "is_default", "false"),
			)},
			{Config: cfg("emergency_fund", true), ResourceName: a, ImportState: true, ImportStateId: current, ImportStateVerify: true},
			{Config: cfg("emergency_fund", true), ResourceName: e, ImportState: true, ImportStateId: "emergency_fund", ImportStateVerify: true},
			{Config: cfg("emergency_fund", true), ResourceName: a, ImportState: true, ImportStateId: savings,
				ExpectError: regexp.MustCompile(`has no purpose choice`)},
		},
		// Destroy removes the choice and returns the purposes to their defaults.
		CheckDestroy: func(*terraform.State) error {
			p, err := c.GetAccountPurpose(ctx, current)
			if err != nil {
				return err
			}
			if p.Source == client.PurposeSourceUser {
				return fmt.Errorf("destroy left the choice: %+v", p)
			}
			all, err := c.ListAccountPurposeSettings(ctx)
			if err != nil {
				return err
			}
			for _, x := range all {
				if !x.Default {
					return fmt.Errorf("destroy left the setting of %s", x.Purpose)
				}
			}
			return nil
		},
	})
}
