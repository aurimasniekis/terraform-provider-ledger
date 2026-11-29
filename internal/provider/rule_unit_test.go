package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/aurimasniekis/terraform-provider-ledger/internal/client"
)

// fakeRules is an in-memory stand-in for the rules endpoints of go-ledger (ADR-0072). It enforces If-Match, trims
// names and expressions, keeps names unique ignoring case, refuses an expression that uses "len(" with a line and
// column (the real compiler's allowlist is not reproduced), and, when rootOnly is set, answers 403 root_token_required
// for the sensitive writes of ADR-0072 point 8.
type fakeRules struct {
	mu        sync.Mutex
	m         map[string]*client.MatchingRule
	next      int
	rootOnly  bool
	race      func(*client.MatchingRule) // runs once at the start of the next version-checked change
	writes    int                        // creates and version-checked changes that were applied
	evaluates int                        // dry-run calls
	lastBody  map[string]json.RawMessage
	// evaluateFault makes the dry run fail: a status code, or -1 to drop the connection without an answer.
	evaluateFault int
}

func (f *fakeRules) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	send := func(code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	fail := func(status int, code, msg string) {
		send(status, map[string]any{"code": code, "message": msg, "request_id": "R"})
	}
	invalid := func(field, msg string) {
		send(400, map[string]any{"code": "validation_failed", "message": msg, "field": field, "request_id": "R"})
	}
	sensitive := func(what string) bool {
		if f.rootOnly {
			fail(403, client.CodeRootTokenRequired, what+" needs the root token")
			return true
		}
		return false
	}
	compile := func(expr string) string {
		if i := strings.Index(expr, "len("); i >= 0 {
			return fmt.Sprintf("function len is not allowed (line %d, column %d)", 1+strings.Count(expr[:i], "\n"), i-strings.LastIndex(expr[:i], "\n"))
		}
		return ""
	}
	if r.Header.Get("Authorization") != "Bearer unit-token" {
		http.Error(w, "no", http.StatusUnauthorized)
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	p := strings.TrimPrefix(r.URL.Path, "/api/v1")
	parts := strings.Split(strings.Trim(p, "/"), "/")
	if parts[0] != "rules" {
		fail(404, "not_found", "no")
		return
	}
	unique := func(name, except string) bool {
		for id, o := range f.m {
			if id != except && strings.EqualFold(o.Name, name) {
				return false
			}
		}
		return true
	}
	switch {
	case p == "/rules/evaluate" && r.Method == http.MethodPost:
		f.evaluates++
		if f.evaluateFault == -1 {
			panic(http.ErrAbortHandler)
		} else if f.evaluateFault != 0 {
			fail(f.evaluateFault, "dry_run_failed", "the dry run failed")
			return
		}
		var b struct {
			Expression string `json:"expression"`
		}
		_ = json.NewDecoder(r.Body).Decode(&b)
		if msg := compile(b.Expression); msg != "" {
			invalid("expression", msg)
			return
		}
		send(200, map[string]any{"matched": false, "error": nil})
		return
	case p == "/rules" && r.Method == http.MethodPost:
		var b struct {
			Name       string `json:"name"`
			Expression string `json:"expression"`
			Purpose    string `json:"purpose"`
			Confirming bool   `json:"confirming"`
			Priority   int64  `json:"priority"`
			Enabled    bool   `json:"enabled"`
		}
		_ = json.NewDecoder(r.Body).Decode(&b)
		b.Name, b.Expression = strings.Join(strings.Fields(b.Name), " "), strings.TrimSpace(b.Expression)
		if msg := compile(b.Expression); msg != "" {
			invalid("expression", msg)
			return
		}
		if !unique(b.Name, "") {
			fail(409, client.CodeDuplicateName, "a rule with that name exists")
			return
		}
		if b.Confirming && sensitive("creating a confirming rule") {
			return
		}
		f.next++
		rule := &client.MatchingRule{ID: fmt.Sprintf("01JD3Y4C8V9M2Q7W5R6T0XR%03d", f.next), Name: b.Name, Expression: b.Expression, Purpose: b.Purpose,
			Confirming: b.Confirming, Priority: b.Priority, Enabled: b.Enabled, Version: 1, CreatedAt: now, UpdatedAt: now}
		f.m[rule.ID] = rule
		f.writes++
		send(201, rule)
		return
	case p == "/rules" && r.Method == http.MethodGet:
		items := []*client.MatchingRule{}
		for _, o := range f.m {
			if r.URL.Query().Get("archived") == fmt.Sprint(o.Archived) {
				items = append(items, o)
			}
		}
		send(200, map[string]any{"items": items, "next_cursor": nil})
		return
	case len(parts) >= 2:
	default:
		fail(404, "not_found", "no")
		return
	}
	rule := f.m[parts[1]]
	if rule == nil {
		fail(404, "not_found", "no such rule")
		return
	}
	if r.Method == http.MethodGet {
		send(200, rule)
		return
	}
	if f.race != nil { // a person acts between the provider's read and this write
		race := f.race
		f.race = nil
		race(rule)
	}
	if r.Header.Get("If-Match") != fmt.Sprintf("\"%d\"", rule.Version) {
		fail(409, client.CodeVersionConflict, "stale version")
		return
	}
	bump := func() { rule.Version++; rule.UpdatedAt = now; f.writes++ }
	switch {
	case r.Method == http.MethodPatch:
		var doc map[string]json.RawMessage
		_ = json.NewDecoder(r.Body).Decode(&doc)
		f.lastBody = doc
		next := *rule
		get := func(k string, dst any) {
			if raw, ok := doc[k]; ok {
				_ = json.Unmarshal(raw, dst)
			}
		}
		get("name", &next.Name)
		get("expression", &next.Expression)
		get("purpose", &next.Purpose)
		get("confirming", &next.Confirming)
		get("priority", &next.Priority)
		get("enabled", &next.Enabled)
		next.Name, next.Expression = strings.Join(strings.Fields(next.Name), " "), strings.TrimSpace(next.Expression)
		if msg := compile(next.Expression); msg != "" {
			invalid("expression", msg)
			return
		}
		if !unique(next.Name, rule.ID) {
			fail(409, client.CodeDuplicateName, "a rule with that name exists")
			return
		}
		becomes := next.Confirming && !rule.Confirming
		changes := rule.Confirming && (next.Expression != rule.Expression || next.Purpose != rule.Purpose || next.Priority != rule.Priority || (next.Enabled && !rule.Enabled))
		if (becomes || changes) && sensitive("this change to a confirming rule") {
			return
		}
		next.Version, next.UpdatedAt, next.ArchivedAt, next.Archived = rule.Version, rule.UpdatedAt, rule.ArchivedAt, rule.Archived
		*rule = next
		bump()
		send(200, rule)
	case len(parts) == 3 && parts[2] == "archive":
		ts := now
		rule.Archived, rule.ArchivedAt = true, &ts
		bump()
		send(200, rule)
	case len(parts) == 3 && parts[2] == "unarchive":
		if rule.Confirming && sensitive("unarchiving a confirming rule") {
			return
		}
		rule.Archived, rule.ArchivedAt = false, nil
		bump()
		send(200, rule)
	case r.Method == http.MethodDelete:
		f.writes++
		delete(f.m, rule.ID)
		w.WriteHeader(204)
	default:
		fail(404, "not_found", "no")
	}
}

func (f *fakeRules) only() *client.MatchingRule {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, m := range f.m {
		return m
	}
	return nil
}

func newFakeRules(t *testing.T, rootOnly bool) (*fakeRules, map[string]func() (tfprotov6.ProviderServer, error)) {
	t.Helper()
	requireTerraform(t)
	f := &fakeRules{m: map[string]*client.MatchingRule{}, rootOnly: rootOnly}
	srv := httptest.NewServer(withAPIDocument(f))
	t.Cleanup(srv.Close)
	t.Setenv("LEDGER_ENDPOINT", srv.URL)
	t.Setenv("LEDGER_TOKEN", "unit-token")
	return f, map[string]func() (tfprotov6.ProviderServer, error){"ledger": providerserver.NewProtocol6WithError(New("test")())}
}

func ruleCfg(name, expr string, attrs string) string {
	return fmt.Sprintf("resource \"ledger_rule\" \"r\" {\n  name       = %q\n  expression = %q\n%s}\n", name, expr, attrs)
}

const netflix = "lowercase(tx.description) contains 'netflix' and occ.commitment == 'Streaming'"

func TestRuleLifecycleImportAndDataSources(t *testing.T) {
	f, factories := newFakeRules(t, false)
	heredoc := "resource \"ledger_rule\" \"r\" {\n  name       = \"Netflix\"\n  expression = <<-EOT\n    " + netflix + "\n  EOT\n}\n"
	data := "\ndata \"ledger_rule\" \"by_name\" {\n  name       = \"netflix\"\n  depends_on = [ledger_rule.r]\n}\ndata \"ledger_rules\" \"all\" {\n  include_archived = true\n  depends_on       = [ledger_rule.r]\n}\n"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			// A heredoc ends in a newline that Ledger trims: the configured text must stay, with no difference after apply.
			{Config: heredoc + data, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("ledger_rule.r", "purpose", "matching"),
				resource.TestCheckResourceAttr("ledger_rule.r", "confirming", "false"),
				resource.TestCheckResourceAttr("ledger_rule.r", "priority", "100"),
				resource.TestCheckResourceAttr("ledger_rule.r", "enabled", "true"),
				resource.TestCheckResourceAttr("ledger_rule.r", "archived", "false"),
				resource.TestCheckResourceAttr("ledger_rule.r", "version", "1"),
				resource.TestCheckResourceAttrPair("data.ledger_rule.by_name", "id", "ledger_rule.r", "id"),
				resource.TestCheckResourceAttr("data.ledger_rule.by_name", "name", "netflix"),
				resource.TestCheckResourceAttr("data.ledger_rule.by_name", "expression", netflix),
				resource.TestCheckResourceAttr("data.ledger_rules.all", "items.#", "1"),
			)},
			{Config: heredoc + data, PlanOnly: true},
			{ResourceName: "ledger_rule.r", ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"expression"}},
			// Only the changed members are sent, and the rule keeps its identifier.
			{Config: ruleCfg("Netflix", netflix, "  priority   = 50\n  enabled    = false\n"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("ledger_rule.r", "priority", "50"),
				resource.TestCheckResourceAttr("ledger_rule.r", "enabled", "false"),
				func(_ *terraform.State) error {
					f.mu.Lock()
					defer f.mu.Unlock()
					if len(f.lastBody) != 2 {
						return fmt.Errorf("the merge patch must hold only priority and enabled, got %v", f.lastBody)
					}
					return nil
				},
			)},
			{Config: ruleCfg("Netflix (streaming)", netflix+" and tx.currency == 'EUR'", "  priority   = 50\n  enabled    = false\n  archived   = true\n"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ledger_rule.r", "archived", "true"),
					resource.TestCheckResourceAttrSet("ledger_rule.r", "archived_at"),
					resource.TestCheckResourceAttr("ledger_rule.r", "name", "Netflix (streaming)"),
				)},
			{Config: ruleCfg("Netflix (streaming)", netflix+" and tx.currency == 'EUR'", "  priority   = 50\n  enabled    = false\n"),
				Check: resource.TestCheckResourceAttr("ledger_rule.r", "archived", "false")},
		},
	})
	if f.only() != nil {
		t.Error("destroy must delete the rule")
	}
}

func TestRuleCompileErrorShownAtPlanAndApply(t *testing.T) {
	f, factories := newFakeRules(t, false)
	bad := ruleCfg("Bad", "tx.currency == 'EUR' and\nlen(tx.description) > 3", "")
	re := regexp.MustCompile(`(?s)The expression does not compile.*function len is not allowed \(line 2, column 1\)`)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			// plan only: the dry run reports it before anything is applied
			{Config: bad, PlanOnly: true, ExpectError: re},
			{Config: bad, ExpectError: re},
			{PreConfig: func() {
				f.mu.Lock()
				defer f.mu.Unlock()
				if len(f.m) != 0 || f.writes != 0 || f.evaluates == 0 {
					t.Errorf("nothing may be stored (rules=%d writes=%d) and the dry run must have been used (%d)", len(f.m), f.writes, f.evaluates)
				}
			}, Config: ruleCfg("Good", "tx.currency == 'EUR'", "")},
			// an edit to an invalid expression is refused at plan time too
			{Config: bad, PlanOnly: true, ExpectError: re},
		},
	})
}

func TestRuleConfirmingNeedsRootToken(t *testing.T) {
	f, factories := newFakeRules(t, true)
	hint := regexp.MustCompile(`(?s)root_token_required.*sensitive write.*root\s+token of the root account`)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: ruleCfg("Pay", netflix, "  confirming = true\n"), ExpectError: hint},
			// a rule that is not confirming is an ordinary write
			{Config: ruleCfg("Pay", netflix, "")},
			// making it confirming is sensitive; nothing changes
			{Config: ruleCfg("Pay", netflix, "  confirming = true\n"), ExpectError: hint},
			{PreConfig: func() {
				if m := f.only(); m == nil || m.Confirming {
					t.Errorf("the refused write must leave the rule not confirming: %+v", m)
				}
			}, Config: ruleCfg("Pay", netflix, "  archived = true\n")}, // archiving needs no root token
		},
	})
}

func TestRuleConfirmingWithRootToken(t *testing.T) {
	f, factories := newFakeRules(t, false)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: ruleCfg("Pay", netflix, "  confirming = true\n  archived   = true\n"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("ledger_rule.r", "confirming", "true"),
				resource.TestCheckResourceAttr("ledger_rule.r", "archived", "true"))},
			{Config: ruleCfg("Pay", netflix, "  confirming = true\n"), Check: resource.TestCheckResourceAttr("ledger_rule.r", "archived", "false")},
			{Config: ruleCfg("Pay", netflix, ""), Check: func(_ *terraform.State) error {
				if m := f.only(); m.Confirming {
					return fmt.Errorf("confirming should be off: %+v", m)
				}
				return nil
			}},
		},
	})
}

func (f *fakeRules) setRootOnly(v bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rootOnly = v
}

// Turning confirming off is never a sensitive write, and the provider sends it first and alone: the rest of the same
// apply (an unarchive, a change of expression, priority or purpose) then meets a rule that is not confirming, so a
// token with only the rules:write grant is enough.
func TestRuleTurningConfirmingOffWithOtherChangesNeedsNoRootToken(t *testing.T) {
	f, factories := newFakeRules(t, false)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: ruleCfg("Pay", netflix, "  confirming = true\n  priority   = 10\n")},
			{PreConfig: func() { f.setRootOnly(true) },
				Config: ruleCfg("Pay", netflix+" and tx.currency == 'EUR'", "  confirming = false\n  priority   = 20\n"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ledger_rule.r", "confirming", "false"),
					resource.TestCheckResourceAttr("ledger_rule.r", "priority", "20"),
					func(_ *terraform.State) error {
						if m := f.only(); m.Confirming || m.Priority != 20 || !strings.HasSuffix(m.Expression, "'EUR'") {
							return fmt.Errorf("the change must be applied in full: %+v", m)
						}
						return nil
					})},
		},
	})
}

func TestRuleUnarchiveWithConfirmingOffNeedsNoRootToken(t *testing.T) {
	f, factories := newFakeRules(t, false)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: ruleCfg("Pay", netflix, "  confirming = true\n  archived   = true\n")},
			// unarchiving a confirming rule alone is sensitive; together with confirming = false it is not
			{PreConfig: func() { f.setRootOnly(true) }, Config: ruleCfg("Pay", netflix, "  confirming = false\n  archived   = false\n"),
				Check: func(_ *terraform.State) error {
					if m := f.only(); m.Confirming || m.Archived {
						return fmt.Errorf("the rule must be unarchived and not confirming: %+v", m)
					}
					return nil
				}},
			// and turning it off while archiving needs no root token either
			{Config: ruleCfg("Pay", netflix, "  confirming = false\n  archived   = true\n")},
		},
	})
}

// The plan-time check is best effort: whatever goes wrong with the dry run, the plan stays quiet.
func TestRuleModifyPlanStaysSilentWhenTheDryRunFails(t *testing.T) {
	for name, fault := range map[string]int{"forbidden": 403, "server error": 500, "unavailable": 503, "connection dropped": -1} {
		t.Run(name, func(t *testing.T) {
			f, factories := newFakeRules(t, false)
			f.evaluateFault = fault
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: factories,
				Steps: []resource.TestStep{
					{Config: ruleCfg("Pay", netflix, ""), PlanOnly: true, ExpectNonEmptyPlan: true},
					{PreConfig: func() {
						f.mu.Lock()
						defer f.mu.Unlock()
						if f.evaluates == 0 || f.writes != 0 {
							t.Errorf("the dry run must have been tried (%d) and nothing stored (%d writes)", f.evaluates, f.writes)
						}
					}, Config: ruleCfg("Pay", netflix, "")},
					// a changed expression is checked again at plan time, and stays quiet
					{Config: ruleCfg("Pay", netflix+" and tx.currency == 'EUR'", ""), PlanOnly: true, ExpectNonEmptyPlan: true},
					{Config: ruleCfg("Pay", netflix+" and tx.currency == 'EUR'", "")},
				},
			})
			// The framework test driver does not show diagnostics of a successful plan, so call ModifyPlan directly: the
			// dry run fails and the plan must carry neither an error nor a warning.
			c, err := client.New(client.Config{Endpoint: os.Getenv("LEDGER_ENDPOINT"), Token: "unit-token"})
			if err != nil {
				t.Fatal(err)
			}
			r := &ruleResource{client: c}
			var sch fwresource.SchemaResponse
			r.Schema(context.Background(), fwresource.SchemaRequest{}, &sch)
			objType := sch.Schema.Type().TerraformType(context.Background())
			attrTypes := objType.(tftypes.Object).AttributeTypes
			vals := map[string]tftypes.Value{}
			for k, typ := range attrTypes {
				vals[k] = tftypes.NewValue(typ, nil)
			}
			vals["name"], vals["expression"] = tftypes.NewValue(tftypes.String, "Pay2"), tftypes.NewValue(tftypes.String, netflix+" and tx.currency == 'USD'")
			plan := tfsdk.Plan{Schema: sch.Schema, Raw: tftypes.NewValue(objType, vals)}
			before := f.evaluateCount()
			resp := &fwresource.ModifyPlanResponse{Plan: plan}
			r.ModifyPlan(context.Background(), fwresource.ModifyPlanRequest{Plan: plan, State: tfsdk.State{Schema: sch.Schema, Raw: tftypes.NewValue(objType, nil)}}, resp)
			if f.evaluateCount() == before {
				t.Error("ModifyPlan did not try the dry run")
			}
			if len(resp.Diagnostics) != 0 {
				t.Errorf("a failed dry run must leave no diagnostics, got %v", resp.Diagnostics)
			}
		})
	}
}

func (f *fakeRules) evaluateCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.evaluates
}

func TestRuleDataSourceNameIgnoresCaseAndWhiteSpace(t *testing.T) {
	_, factories := newFakeRules(t, false)
	data := "\ndata \"ledger_rule\" \"by_name\" {\n  name       = \"  NETFLIX \\t streaming  \"\n  depends_on = [ledger_rule.r]\n}\n"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: ruleCfg("Netflix streaming", netflix, "") + data, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttrPair("data.ledger_rule.by_name", "id", "ledger_rule.r", "id"),
				resource.TestCheckResourceAttr("data.ledger_rule.by_name", "expression", netflix),
			)},
		},
	})
}

func TestRuleDuplicateNameHintAndValidation(t *testing.T) {
	_, factories := newFakeRules(t, false)
	other := "resource \"ledger_rule\" \"other\" {\n  name       = \"NETFLIX\"\n  expression = \"tx.currency == 'EUR'\"\n  depends_on = [ledger_rule.r]\n}\n"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: ruleCfg("Netflix", netflix, "") + other, ExpectError: regexp.MustCompile(`(?s)duplicate_name.*unique ignoring case`)},
			{Config: ruleCfg("Netflix ", netflix, ""), ExpectError: regexp.MustCompile(`not normalised`)},
			{Config: ruleCfg("Netflix", netflix, "  priority = 1001\n"), ExpectError: regexp.MustCompile(`(?s)priority.*between 0 and 1000`)},
			{Config: ruleCfg("Netflix", netflix, "  purpose = \"categorisation\"\n"), ExpectError: regexp.MustCompile(`matching`)},
			{Config: ruleCfg("Netflix", netflix, "")},
		},
	})
}

// A change made by a person between the provider's read and its write is a conflict: nothing is overwritten.
func TestRuleVersionConflictAndDelete(t *testing.T) {
	f, factories := newFakeRules(t, false)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: ruleCfg("Pay", netflix, "")},
			{PreConfig: func() {
				f.mu.Lock()
				f.race = func(m *client.MatchingRule) { m.Priority, m.Version = 7, m.Version+1 }
				f.mu.Unlock()
			}, Config: ruleCfg("Pay", netflix, "  priority = 20\n"), ExpectError: regexp.MustCompile(`changed outside\s+Terraform`)},
			{PreConfig: func() {
				if m := f.only(); m.Priority != 7 {
					t.Errorf("the person's change must stand: %+v", m)
				}
			}, Config: ruleCfg("Pay", netflix, "  priority = 7\n")},
			// gone outside Terraform: refresh removes it and the plan recreates it
			{PreConfig: func() { f.mu.Lock(); f.m = map[string]*client.MatchingRule{}; f.mu.Unlock() }, Config: ruleCfg("Pay", netflix, "  priority = 7\n")},
		},
	})
}

func TestRuleImportRejectsBadIdentifier(t *testing.T) {
	_, factories := newFakeRules(t, false)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: ruleCfg("Pay", netflix, "")},
			{ResourceName: "ledger_rule.r", ImportState: true, ImportStateId: "not-an-id", ExpectError: regexp.MustCompile(`Invalid import identifier`)},
		},
	})
}
