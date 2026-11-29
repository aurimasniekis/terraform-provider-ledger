package provider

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

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/aurimasniekis/terraform-provider-ledger/internal/client"
)

const decisionSecret = "synthetic-decision-api-key"

// fakeDecisions is an in-memory stand-in for /decision-providers, /decision-tasks and /decision-consents: settings-shaped
// objects with version, If-Match, merge patch, a write-only api_key with companions, pins, the ADR-0060 validation rules
// the provider relies on, the root-token rule, and consents that are granted once per provider and purpose and revoked once.
type fakeDecisions struct {
	mu       sync.Mutex
	defaults map[string]map[string]any // "decision-providers/openrouter" -> defaults
	stored   map[string]map[string]any
	rows     map[string]bool
	version  map[string]int64
	pinned   map[string]bool // "object/key"
	keys     map[string]string
	root     bool
	consents []map[string]any
	patches  []string
	resets   []string
	nextID   int
}

func newFakeDecisions() *fakeDecisions {
	f := &fakeDecisions{
		defaults: map[string]map[string]any{}, stored: map[string]map[string]any{}, rows: map[string]bool{},
		version: map[string]int64{}, pinned: map[string]bool{}, keys: map[string]string{}, root: true,
	}
	for _, p := range client.DecisionProviderNames {
		d := map[string]any{}
		if p == "openrouter" {
			d["allowed_upstreams"] = []string{}
		}
		f.defaults["decision-providers/"+p] = d
	}
	for _, task := range client.DecisionTaskNames {
		f.defaults["decision-tasks/"+task] = map[string]any{"enabled": false, "provider": "", "model": "", "capability": "", "timeout": "30s",
			"monthly_requests": 1000, "retries": 1, "auto_apply": false, "auto_apply_min_confidence": "0.90", "fields": []string{}, "fallback": []string{}}
	}
	for k := range f.defaults {
		f.stored[k] = map[string]any{}
		f.version[k] = 1
	}
	return f
}

func (f *fakeDecisions) represent(o string) map[string]any {
	out := map[string]any{}
	sources := map[string]any{}
	pinned := []string{}
	for k, d := range f.defaults[o] {
		switch {
		case f.pinned[o+"/"+k]:
			out[k], sources[k] = d, "environment"
			pinned = append(pinned, k)
		case f.stored[o][k] != nil:
			out[k], sources[k] = f.stored[o][k], "api"
		default:
			out[k], sources[k] = d, "default"
		}
	}
	if strings.HasPrefix(o, "decision-providers/") {
		_, has := f.keys[o]
		out["api_key_set"], out["api_key_set_at"] = has, nil
		sources["api_key"] = "default"
		if has {
			out["api_key_source"], out["api_key_state"], out["api_key_set_at"] = "api", "ok", "2026-11-29T00:00:00Z"
			sources["api_key"] = "api"
		}
	}
	if strings.HasPrefix(o, "decision-tasks/") {
		// Like go-ledger S8f: the explicit fields or the provider's defaults, for the main route and then each fallback.
		prov, _ := out["provider"].(string)
		fields, _ := out["fields"].([]string)
		if fl, ok := out["fields"].([]any); ok {
			for _, v := range fl {
				fields = append(fields, fmt.Sprint(v))
			}
		}
		if len(fields) == 0 {
			fields = []string{"description", "amount", "currency"}
		}
		eff, routes := []string{}, []any{}
		if prov != "" {
			eff = fields
			routes = append(routes, map[string]any{"route": prov + ":" + fmt.Sprint(out["model"]), "fields": fields})
			var fb []any
			switch v := out["fallback"].(type) {
			case []any:
				fb = v
			case []string:
				for _, s := range v {
					fb = append(fb, s)
				}
			}
			for _, s := range fb {
				routes = append(routes, map[string]any{"route": s, "fields": []string{"description", "amount", "currency"}})
			}
		}
		out["effective_fields"], out["effective_fields_by_route"] = eff, routes
	}
	var updated any
	if f.rows[o] {
		updated = "2026-11-29T00:00:00Z"
	}
	out["version"], out["updated_at"], out["sources"], out["pinned"] = f.version[o], updated, sources, pinned
	out["apply_state"] = map[string]any{"state": "applied"}
	return out
}

func (f *fakeDecisions) valid(o string, merged map[string]any) string {
	if !strings.HasPrefix(o, "decision-tasks/") {
		return ""
	}
	if merged["enabled"] == true {
		prov, _ := merged["provider"].(string)
		if prov == "" || merged["model"] == "" {
			return "an enabled task needs a provider and a model"
		}
		if _, ok := f.keys["decision-providers/"+prov]; !ok {
			return "the provider has no key"
		}
	}
	if s, _ := merged["auto_apply_min_confidence"].(string); !regexp.MustCompile(`^(0\.([1-9][0-9]{0,5}|0[1-9][0-9]{0,4}|00[1-9][0-9]{0,3}|0{3}[1-9][0-9]{0,2}|0{4}[1-9][0-9]?|0{5}[1-9])|1(\.0{1,6})?)$`).MatchString(s) {
		return "validation_failed: decisions.tasks.<task>.auto_apply_min_confidence"
	}
	if merged["auto_apply"] == true && o != "decision-tasks/categorisation" {
		return "auto_apply is for categorisation only"
	}
	return ""
}

func (f *fakeDecisions) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	send := func(code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	fail := func(status int, code string) {
		send(status, map[string]any{"code": code, "message": code + " by the fake", "request_id": "R"})
	}
	if r.Header.Get("Authorization") != "Bearer unit-token" {
		http.Error(w, "no", http.StatusUnauthorized)
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/api/v1/")
	if strings.HasPrefix(rest, "decision-consents") {
		f.serveConsents(r, strings.TrimPrefix(strings.TrimPrefix(rest, "decision-consents"), "/"), send, fail)
		return
	}
	o := rest
	if _, ok := f.defaults[o]; !ok {
		fail(404, "not_found")
		return
	}
	if r.Method == http.MethodGet {
		send(200, f.represent(o))
		return
	}
	if r.Header.Get("If-Match") != fmt.Sprintf("%q", fmt.Sprint(f.version[o])) {
		fail(409, client.CodeVersionConflict)
		return
	}
	if !f.root {
		fail(403, client.CodeRootTokenRequired)
		return
	}
	switch r.Method {
	case http.MethodPatch:
		var body map[string]json.RawMessage
		_ = json.NewDecoder(r.Body).Decode(&body)
		b, _ := json.Marshal(body)
		f.patches = append(f.patches, o+" "+string(b))
		merged := map[string]any{}
		for k, v := range f.represent(o) {
			merged[k] = v
		}
		changed := false
		newStored := map[string]any{}
		for k, v := range f.stored[o] {
			newStored[k] = v
		}
		newKey, clearKey, keyTouched := "", false, false
		for k, v := range body {
			if k == "version" {
				continue
			}
			if k == "api_key" && strings.HasPrefix(o, "decision-providers/") {
				keyTouched = true
				if f.pinned[o+"/api_key"] {
					fail(409, client.CodeSettingPinned)
					return
				}
				if string(v) == "null" {
					clearKey = true
				} else {
					_ = json.Unmarshal(v, &newKey)
				}
				continue
			}
			if _, ok := f.defaults[o][k]; !ok {
				fail(400, "validation_failed")
				return
			}
			if f.pinned[o+"/"+k] {
				fail(409, client.CodeSettingPinned)
				return
			}
			if string(v) == "null" {
				delete(newStored, k)
				merged[k] = f.defaults[o][k]
				continue
			}
			var val any
			_ = json.Unmarshal(v, &val)
			newStored[k], merged[k] = val, val
		}
		if msg := f.valid(o, merged); msg != "" {
			send(400, map[string]any{"code": "validation_failed", "message": msg, "request_id": "R"})
			return
		}
		if fmt.Sprint(newStored) != fmt.Sprint(f.stored[o]) {
			f.stored[o], changed = newStored, true
		}
		if keyTouched {
			if clearKey {
				if _, ok := f.keys[o]; ok {
					delete(f.keys, o)
					changed = true
				}
			} else {
				f.keys[o], changed = newKey, true
			}
		}
		if changed {
			f.version[o]++
			f.rows[o] = true
		}
		send(200, f.represent(o))
	case http.MethodDelete:
		f.resets = append(f.resets, o)
		for k := range f.stored[o] {
			if !f.pinned[o+"/"+k] {
				delete(f.stored[o], k)
			}
		}
		delete(f.keys, o)
		if f.rows[o] {
			f.version[o]++
		}
		send(200, f.represent(o))
	default:
		fail(405, "method_not_allowed")
	}
}

func (f *fakeDecisions) serveConsents(r *http.Request, rest string, send func(int, any), fail func(int, string)) {
	find := func(id string) map[string]any {
		for _, c := range f.consents {
			if c["id"] == id {
				return c
			}
		}
		return nil
	}
	switch {
	case rest == "" && r.Method == http.MethodGet:
		items := []map[string]any{}
		for _, c := range f.consents {
			q := r.URL.Query()
			if (q.Get("provider") == "" || q.Get("provider") == c["provider"]) && (q.Get("purpose") == "" || q.Get("purpose") == c["purpose"]) &&
				(q.Get("state") == "" || q.Get("state") == c["state"]) {
				items = append(items, c)
			}
		}
		send(200, map[string]any{"items": items, "next_cursor": nil})
	case rest == "" && r.Method == http.MethodPost:
		if !f.root {
			fail(403, client.CodeRootTokenRequired)
			return
		}
		var raw map[string]any
		_ = json.NewDecoder(r.Body).Decode(&raw)
		b, _ := json.Marshal(raw)
		f.patches = append(f.patches, "consent "+string(b))
		for _, c := range f.consents {
			if c["provider"] == raw["provider"] && c["purpose"] == raw["purpose"] && c["state"] == "active" {
				fail(409, client.CodeConsentExists)
				return
			}
		}
		f.nextID++
		atts, _ := raw["attestations"].([]any)
		if atts == nil {
			atts = []any{}
		}
		c := map[string]any{"id": fmt.Sprintf("01J0000000000000000000%04d", f.nextID), "provider": raw["provider"], "purpose": raw["purpose"], "terms": raw["terms"],
			"fields": raw["fields"], "attestations": atts, "state": "active", "granted_by": map[string]any{"kind": "user", "user_id": "01J0000000000000000000USER", "via": "token"},
			"granted_at": "2026-11-29T00:00:00Z", "revoked_by": nil, "revoked_at": nil, "version": 1}
		f.consents = append(f.consents, c)
		send(201, c)
	case strings.HasSuffix(rest, "/revoke") && r.Method == http.MethodPost:
		c := find(strings.TrimSuffix(rest, "/revoke"))
		if c == nil {
			fail(404, "not_found")
			return
		}
		if !f.root {
			fail(403, client.CodeRootTokenRequired)
			return
		}
		if c["state"] == "revoked" {
			fail(409, client.CodeConsentRevoked)
			return
		}
		f.patches = append(f.patches, "revoke "+rest)
		c["state"], c["revoked_at"], c["version"] = "revoked", "2026-11-29T01:00:00Z", 2
		c["revoked_by"] = map[string]any{"kind": "user", "user_id": "01J0000000000000000000USER", "via": "token"}
		send(200, c)
	case r.Method == http.MethodGet:
		if c := find(rest); c != nil {
			send(200, c)
			return
		}
		fail(404, "not_found")
	default:
		fail(405, "method_not_allowed")
	}
}

func newFakeDecisionsProvider(t *testing.T) (*fakeDecisions, map[string]func() (tfprotov6.ProviderServer, error)) {
	t.Helper()
	requireTerraform(t)
	f := newFakeDecisions()
	srv := httptest.NewServer(withAPIDocument(f))
	t.Cleanup(srv.Close)
	t.Setenv("LEDGER_ENDPOINT", srv.URL)
	t.Setenv("LEDGER_TOKEN", "unit-token")
	return f, map[string]func() (tfprotov6.ProviderServer, error){"ledger": providerserver.NewProtocol6WithError(New("test")())}
}

func (f *fakeDecisions) set(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn()
}

func (f *fakeDecisions) key(o string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.keys[o]
}

func decisionNoSecret(secret string) tfresource.TestCheckFunc {
	return func(s *terraform.State) error {
		if strings.Contains(fmt.Sprintf("%#v", s), secret) {
			return fmt.Errorf("the state holds the secret")
		}
		return nil
	}
}

func TestDecisionProviderKeyIsWriteOnly(t *testing.T) {
	f, factories := newFakeDecisionsProvider(t)
	cfg := func(key, version string) string {
		k := ""
		if key != "" {
			k = fmt.Sprintf("  api_key_wo = %q\n", key)
		}
		return "resource \"ledger_decision_provider\" \"p\" {\n  name = \"openrouter\"\n  allowed_upstreams = [\"anthropic\"]\n" + k + version + "}\n"
	}
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{
			{Config: cfg(decisionSecret, "  api_key_wo_version = 1\n"), Check: tfresource.ComposeAggregateTestCheckFunc(
				decisionNoSecret(decisionSecret),
				tfresource.TestCheckResourceAttr("ledger_decision_provider.p", "id", "openrouter"),
				tfresource.TestCheckResourceAttr("ledger_decision_provider.p", "api_key_set", "true"),
				tfresource.TestCheckResourceAttr("ledger_decision_provider.p", "api_key_source", "api"),
				tfresource.TestCheckResourceAttr("ledger_decision_provider.p", "allowed_upstreams.0", "anthropic"),
				tfresource.TestCheckNoResourceAttr("ledger_decision_provider.p", "api_key_wo"),
				func(*terraform.State) error {
					if f.key("decision-providers/openrouter") != decisionSecret {
						return fmt.Errorf("the key did not reach Ledger")
					}
					return nil
				},
			)},
			// A new value with the same version does nothing.
			{Config: cfg("another-synthetic-key", "  api_key_wo_version = 1\n"), PlanOnly: true},
			// A raised version without a value clears the key.
			{Config: cfg("", "  api_key_wo_version = 2\n"), Check: tfresource.ComposeAggregateTestCheckFunc(
				tfresource.TestCheckResourceAttr("ledger_decision_provider.p", "api_key_set", "false"),
				func(*terraform.State) error {
					if f.key("decision-providers/openrouter") != "" {
						return fmt.Errorf("the key should be cleared")
					}
					return nil
				},
			)},
			{Config: cfg(decisionSecret, "  api_key_wo_version = 3\n")},
			{ResourceName: "ledger_decision_provider.p", ImportState: true, ImportStateId: "openrouter", ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"api_key_wo_version"}},
			{ResourceName: "ledger_decision_provider.p", ImportState: true, ImportStateId: "nope", ExpectError: regexp.MustCompile("Invalid import identifier")},
		},
	})
	// Destroy reset the object: the stored key and member are gone.
	f.set(func() {
		if _, has := f.keys["decision-providers/openrouter"]; has || len(f.resets) != 1 {
			t.Errorf("destroy must reset the provider once, resets=%v key=%v", f.resets, has)
		}
	})
}

func TestDecisionTaskLifecycleAndValidation(t *testing.T) {
	f, factories := newFakeDecisionsProvider(t)
	prov := "resource \"ledger_decision_provider\" \"p\" {\n  name = \"openai\"\n  api_key_wo = \"" + decisionSecret + "\"\n  api_key_wo_version = 1\n}\n"
	task := func(extra string) string {
		return prov + "resource \"ledger_decision_task\" \"c\" {\n  name = \"categorisation\"\n  depends_on = [ledger_decision_provider.p]\n" + extra + "}\n"
	}
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{
			// An enabled task without a model is refused by Ledger and the explanation reaches the person.
			{Config: task("  enabled = true\n  decision_provider = \"openai\"\n"), ExpectError: regexp.MustCompile(`(?s)validation_failed.*provider\s+and\s+a\s+model`)},
			{Config: task("  enabled = true\n  decision_provider = \"openai\"\n  model = \"m-1\"\n  timeout = \"45s\"\n  fields = [\"description\", \"amount\"]\n"), Check: tfresource.ComposeAggregateTestCheckFunc(
				decisionNoSecret(decisionSecret),
				tfresource.TestCheckResourceAttr("ledger_decision_task.c", "id", "categorisation"),
				tfresource.TestCheckResourceAttr("ledger_decision_task.c", "enabled", "true"),
				tfresource.TestCheckResourceAttr("ledger_decision_task.c", "fields.1", "amount"),
				tfresource.TestCheckResourceAttr("ledger_decision_task.c", "effective_fields.#", "2"),
				tfresource.TestCheckResourceAttr("ledger_decision_task.c", "effective_fields.0", "description"),
				tfresource.TestCheckResourceAttr("ledger_decision_task.c", "effective_fields_by_route.#", "1"),
				tfresource.TestCheckResourceAttr("ledger_decision_task.c", "effective_fields_by_route.0.route", "openai:m-1"),
				tfresource.TestCheckResourceAttr("ledger_decision_task.c", "effective_fields_by_route.0.fields.1", "amount"),
				tfresource.TestCheckResourceAttr("ledger_decision_task.c", "sources.model", "api"),
				tfresource.TestCheckNoResourceAttr("ledger_decision_task.c", "retries"),
			)},
			// Dropping a member removes the stored value, other members stay; the effective fields follow the provider's defaults.
			{Config: task("  enabled = true\n  decision_provider = \"openai\"\n  model = \"m-2\"\n"), Check: func(*terraform.State) error {
				f.mu.Lock()
				defer f.mu.Unlock()
				st := f.stored["decision-tasks/categorisation"]
				if st["model"] != "m-2" || st["fields"] != nil || st["timeout"] != nil {
					return fmt.Errorf("stored = %v", st)
				}
				return nil
			}},
			{Config: task("  enabled = true\n  decision_provider = \"openai\"\n  model = \"m-2\"\n"), Check: tfresource.ComposeAggregateTestCheckFunc(
				tfresource.TestCheckResourceAttr("ledger_decision_task.c", "effective_fields.#", "3"),
				tfresource.TestCheckResourceAttr("ledger_decision_task.c", "effective_fields_by_route.0.route", "openai:m-2"),
			)},
			{ResourceName: "ledger_decision_task.c", ImportState: true, ImportStateId: "categorisation", ImportStateVerify: true},
		},
	})
}

// effective_fields stays known while no input of it changes, so a consent fed from it is not replaced when only another
// member of the task changes; changing the fields leaves them unknown (the consent then follows them).
func TestDecisionTaskEffectiveFieldsKeepTheirValueUntilAnInputChanges(t *testing.T) {
	_, factories := newFakeDecisionsProvider(t)
	cfg := func(monthly, fields string) string {
		return "resource \"ledger_decision_provider\" \"p\" {\n  name = \"openai\"\n  api_key_wo = \"" + decisionSecret + "\"\n  api_key_wo_version = 1\n}\n" +
			"resource \"ledger_decision_task\" \"x\" {\n  name = \"categorisation\"\n  enabled = true\n  decision_provider = ledger_decision_provider.p.name\n  model = \"m-1\"\n  monthly_requests = " + monthly + "\n  fields = " + fields + "\n}\n" +
			"resource \"ledger_decision_consent\" \"c\" {\n  decision_provider = \"openai\"\n  purpose = \"categorisation\"\n  terms = \"terms-v1\"\n  fields = toset(ledger_decision_task.x.effective_fields)\n}\n"
	}
	two := `["description", "amount"]`
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{
			{Config: cfg("100", two)},
			{Config: cfg("200", two), ConfigPlanChecks: tfresource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction("ledger_decision_task.x", plancheck.ResourceActionUpdate),
				plancheck.ExpectKnownValue("ledger_decision_task.x", tfjsonpath.New("effective_fields"), knownvalue.ListSizeExact(2)),
				plancheck.ExpectKnownValue("ledger_decision_task.x", tfjsonpath.New("effective_fields_by_route"), knownvalue.ListSizeExact(1)),
				plancheck.ExpectResourceAction("ledger_decision_consent.c", plancheck.ResourceActionNoop),
			}}},
			{Config: cfg("200", `["description", "amount", "currency"]`), ConfigPlanChecks: tfresource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction("ledger_decision_task.x", plancheck.ResourceActionUpdate),
				plancheck.ExpectUnknownValue("ledger_decision_task.x", tfjsonpath.New("effective_fields")),
				plancheck.ExpectUnknownValue("ledger_decision_task.x", tfjsonpath.New("effective_fields_by_route")),
				plancheck.ExpectResourceAction("ledger_decision_consent.c", plancheck.ResourceActionDestroyBeforeCreate),
			}}},
		},
	})
}

func TestDecisionTaskRulesFromLedgerSurface(t *testing.T) {
	_, factories := newFakeDecisionsProvider(t)
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{
			{Config: "resource \"ledger_decision_task\" \"a\" {\n  name = \"nope\"\n}\n", ExpectError: regexp.MustCompile(`(?s)name.*must be one of`)},
			{Config: "resource \"ledger_decision_task\" \"a\" {\n  name = \"alerts\"\n  timeout = \"soon\"\n}\n", ExpectError: regexp.MustCompile(`Invalid duration`)},
			{Config: "resource \"ledger_decision_task\" \"a\" {\n  name = \"alerts\"\n  auto_apply = true\n}\n", ExpectError: regexp.MustCompile(`categorisation only`)},
			// Ledger refuses a fields entry with leading or trailing whitespace; so does the provider, before any request.
			// The floor is an exact decimal string in (0, 1] with up to 6 decimals; 0, 1.5, an empty, long or padded string are refused at plan time.
			{Config: "resource \"ledger_decision_task\" \"a\" {\n  name = \"alerts\"\n  auto_apply_min_confidence = \"0\"\n}\n", ExpectError: regexp.MustCompile(`(?s)exact\s+decimal`)},
			{Config: "resource \"ledger_decision_task\" \"a\" {\n  name = \"alerts\"\n  auto_apply_min_confidence = \"0.0\"\n}\n", ExpectError: regexp.MustCompile(`(?s)exact\s+decimal`)},
			{Config: "resource \"ledger_decision_task\" \"a\" {\n  name = \"alerts\"\n  auto_apply_min_confidence = \"0.000000\"\n}\n", ExpectError: regexp.MustCompile(`(?s)exact\s+decimal`)},
			{Config: "resource \"ledger_decision_task\" \"a\" {\n  name = \"alerts\"\n  auto_apply_min_confidence = \"1.5\"\n}\n", ExpectError: regexp.MustCompile(`(?s)exact\s+decimal`)},
			{Config: "resource \"ledger_decision_task\" \"a\" {\n  name = \"alerts\"\n  auto_apply_min_confidence = \"\"\n}\n", ExpectError: regexp.MustCompile(`(?s)exact\s+decimal`)},
			{Config: "resource \"ledger_decision_task\" \"a\" {\n  name = \"alerts\"\n  auto_apply_min_confidence = \"0.1234567\"\n}\n", ExpectError: regexp.MustCompile(`(?s)exact\s+decimal`)},
			{Config: "resource \"ledger_decision_task\" \"a\" {\n  name = \"alerts\"\n  auto_apply_min_confidence = \" 0.9\"\n}\n", ExpectError: regexp.MustCompile(`(?s)exact\s+decimal`)},
			{Config: "resource \"ledger_decision_task\" \"a\" {\n  name = \"alerts\"\n  fields = [\"amount\", \" description\"]\n}\n", ExpectError: regexp.MustCompile(`(?s)must\s+not\s+have\s+leading\s+or\s+trailing\s+whitespace`)},
			{Config: "resource \"ledger_decision_task\" \"a\" {\n  name = \"alerts\"\n  fields = [\"amount \"]\n}\n", ExpectError: regexp.MustCompile(`(?s)must\s+not\s+have\s+leading\s+or\s+trailing\s+whitespace`)},
		},
	})
}

func TestDecisionPinnedAndRootToken(t *testing.T) {
	f, factories := newFakeDecisionsProvider(t)
	f.set(func() { f.pinned["decision-tasks/alerts/model"] = true })
	cfg := "resource \"ledger_decision_task\" \"a\" {\n  name = \"alerts\"\n  model = \"m\"\n}\n"
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{
			{Config: cfg, ExpectError: regexp.MustCompile(`(?s)setting_pinned.*sets\s+that\s+member`)},
			{PreConfig: func() { f.set(func() { f.pinned = map[string]bool{}; f.root = false }) }, Config: cfg, ExpectError: regexp.MustCompile(`(?s)root_token_required.*root\s+token\s+of\s+the\s+root\s+account`)},
		},
	})
}

func consentCfg(provider, purpose, fields, extra string) string {
	return fmt.Sprintf("resource \"ledger_decision_consent\" \"c\" {\n  decision_provider = %q\n  purpose = %q\n  terms = \"terms-v1\"\n  fields = %s\n%s}\n", provider, purpose, fields, extra)
}

func TestDecisionConsentGrantReplaceAndRevoke(t *testing.T) {
	f, factories := newFakeDecisionsProvider(t)
	var firstID string
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{
			{Config: consentCfg("openrouter", "categorisation", `["description", "amount"]`, "  attestations = [\"no_data_collection\"]\n"), Check: tfresource.ComposeAggregateTestCheckFunc(
				tfresource.TestCheckResourceAttr("ledger_decision_consent.c", "state", "active"),
				tfresource.TestCheckResourceAttr("ledger_decision_consent.c", "attestations.#", "1"),
				tfresource.TestCheckResourceAttr("ledger_decision_consent.c", "granted_by_kind", "user"),
				tfresource.TestCheckNoResourceAttr("ledger_decision_consent.c", "revoked_at"),
				func(s *terraform.State) error {
					firstID = s.RootModule().Resources["ledger_decision_consent.c"].Primary.ID
					return nil
				},
			)},
			// Widening the fields is a new consent: the old one is revoked, a new one granted, and the history keeps both.
			{Config: consentCfg("openrouter", "categorisation", `["description", "amount", "merchant_name"]`, "  attestations = [\"no_data_collection\"]\n"), Check: func(s *terraform.State) error {
				f.mu.Lock()
				defer f.mu.Unlock()
				if len(f.consents) != 2 || f.consents[0]["state"] != "revoked" || f.consents[1]["state"] != "active" || f.consents[0]["id"] != firstID {
					return fmt.Errorf("consents = %v", f.consents)
				}
				return nil
			}},
			// No attestations: nothing is attested, and the empty set is stable.
			{Config: consentCfg("openai", "alerts", `["description"]`, ""), Check: tfresource.TestCheckResourceAttr("ledger_decision_consent.c", "attestations.#", "0")},
			{Config: consentCfg("openai", "alerts", `["description"]`, ""), PlanOnly: true},
			{ResourceName: "ledger_decision_consent.c", ImportState: true, ImportStateVerify: true,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					return s.RootModule().Resources["ledger_decision_consent.c"].Primary.ID, nil
				}},
		},
	})
	f.set(func() {
		for _, c := range f.consents {
			if c["state"] != "revoked" {
				t.Errorf("destroy must revoke every consent, got %v", c)
			}
		}
	})
}

func TestDecisionConsentExistsRevokedAndRootToken(t *testing.T) {
	f, factories := newFakeDecisionsProvider(t)
	f.set(func() {
		f.consents = append(f.consents, map[string]any{"id": "01J0000000000000000000EXIST", "provider": "openrouter", "purpose": "alerts", "state": "active"})
	})
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{
			{Config: consentCfg("openrouter", "alerts", `["description"]`, ""), ExpectError: regexp.MustCompile(`(?s)consent_exists.*Import\s+it`)},
			{PreConfig: func() { f.set(func() { f.consents = nil; f.root = false }) }, Config: consentCfg("openrouter", "alerts", `["description"]`, ""),
				ExpectError: regexp.MustCompile(`(?s)root_token_required.*root\s+token\s+of\s+the\s+root\s+account`)},
			{PreConfig: func() { f.set(func() { f.root = true }) }, Config: consentCfg("openrouter", "alerts", `["description"]`, "")},
			// Revoked outside Terraform: it stays revoked (no silent re-grant) until it is replaced on purpose.
			{PreConfig: func() { f.set(func() { f.consents[0]["state"] = "revoked" }) }, Config: consentCfg("openrouter", "alerts", `["description"]`, ""), Check: func(*terraform.State) error {
				f.mu.Lock()
				defer f.mu.Unlock()
				if len(f.consents) != 1 {
					return fmt.Errorf("a consent was granted again silently: %v", f.consents)
				}
				return nil
			}},
		},
	})
}

func TestDecisionConsentValidation(t *testing.T) {
	_, factories := newFakeDecisionsProvider(t)
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{
			{Config: consentCfg("openrouter", "alerts", "[]", ""), ExpectError: regexp.MustCompile(`(?s)fields.*at least`)},
			{Config: consentCfg("nobody", "alerts", `["amount"]`, ""), ExpectError: regexp.MustCompile(`(?s)decision_provider.*must be one of`)},
			{Config: consentCfg("openrouter", "alerts", `["amount"]`, "  attestations = [\"trust_me\"]\n"), ExpectError: regexp.MustCompile(`(?s)attestations.*must be one of`)},
		},
	})
}

func TestDecisionDataSources(t *testing.T) {
	f, factories := newFakeDecisionsProvider(t)
	f.set(func() {
		f.stored["decision-tasks/alerts"]["model"] = "m-9"
		f.consents = append(f.consents,
			map[string]any{"id": "01J0000000000000000000AAAA", "provider": "openai", "purpose": "alerts", "terms": "t", "fields": []string{"amount"}, "attestations": []string{}, "state": "revoked",
				"granted_by": map[string]any{"kind": "user", "user_id": "01J0000000000000000000USER"}, "granted_at": "2026-11-28T00:00:00Z",
				"revoked_by": map[string]any{"kind": "user"}, "revoked_at": "2026-11-28T05:00:00Z", "version": 2},
			map[string]any{"id": "01J0000000000000000000BBBB", "provider": "openai", "purpose": "alerts", "terms": "t2", "fields": []string{"amount", "currency"}, "attestations": []string{}, "state": "active",
				"granted_by": map[string]any{"kind": "user"}, "granted_at": "2026-11-29T00:00:00Z", "revoked_by": nil, "revoked_at": nil, "version": 1})
	})
	cfg := "data \"ledger_decision_provider\" \"p\" { name = \"openrouter\" }\n" +
		"data \"ledger_decision_task\" \"t\" { name = \"alerts\" }\n" +
		"data \"ledger_decision_consent\" \"c\" { id = \"01J0000000000000000000BBBB\" }\n" +
		"data \"ledger_decision_consents\" \"all\" {}\n" +
		"data \"ledger_decision_consents\" \"active\" { state = \"active\" }\n"
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{{Config: cfg, Check: tfresource.ComposeAggregateTestCheckFunc(
			tfresource.TestCheckResourceAttr("data.ledger_decision_provider.p", "api_key_set", "false"),
			tfresource.TestCheckResourceAttr("data.ledger_decision_provider.p", "version", "1"),
			tfresource.TestCheckResourceAttr("data.ledger_decision_task.t", "model", "m-9"),
			tfresource.TestCheckResourceAttr("data.ledger_decision_task.t", "sources.model", "api"),
			tfresource.TestCheckResourceAttr("data.ledger_decision_task.t", "effective_fields.#", "0"),
			tfresource.TestCheckResourceAttr("data.ledger_decision_task.t", "effective_fields_by_route.#", "0"),
			tfresource.TestCheckResourceAttr("data.ledger_decision_consent.c", "fields.#", "2"),
			tfresource.TestCheckResourceAttr("data.ledger_decision_consents.all", "consents.#", "2"),
			tfresource.TestCheckResourceAttr("data.ledger_decision_consents.active", "consents.#", "1"),
			tfresource.TestCheckResourceAttr("data.ledger_decision_consents.active", "consents.0.id", "01J0000000000000000000BBBB"),
		)}},
	})
}

func TestDecisionSchemasKeepKeyWriteOnly(t *testing.T) {
	for _, spec := range decisionSpecs {
		r := newSettingsGroupResource(spec)()
		var resp resource.SchemaResponse
		r.Schema(context.Background(), resource.SchemaRequest{}, &resp)
		for _, s := range spec.secrets {
			if _, plain := resp.Schema.Attributes[s.name]; plain {
				t.Errorf("%s: secret %s must not be an attribute", spec.object, s.name)
			}
			wo, ok := resp.Schema.Attributes[s.name+"_wo"]
			if !ok || !wo.IsWriteOnly() || !wo.IsSensitive() {
				t.Errorf("%s: %s_wo must be write-only and sensitive", spec.object, s.name)
			}
		}
		if diags := resp.Schema.ValidateImplementation(context.Background()); diags.HasError() {
			t.Errorf("%s: %v", spec.object, diags)
		}
	}
}

func TestDecisionClientPaths(t *testing.T) {
	c := &client.Client{}
	if _, err := c.GetDecisionObject(context.Background(), client.DecisionTaskObject, "../x"); err == nil {
		t.Fatal("a name outside the fixed set must be refused before any request")
	}
	if _, err := c.GetDecisionConsent(context.Background(), "not-an-id"); err == nil {
		t.Fatal("an invalid consent identifier must be refused before any request")
	}
}

// A revoked consent warns on every read and on import, not only when it becomes revoked.
func TestDecisionConsentWarnsWhileRevoked(t *testing.T) {
	f := newFakeDecisions()
	const id = "01J0000000000000000000AAAA"
	f.consents = append(f.consents, map[string]any{"id": id, "provider": "openai", "purpose": "alerts", "terms": "t", "fields": []string{"amount"}, "attestations": []string{}, "state": "revoked",
		"granted_by": map[string]any{"kind": "user"}, "granted_at": "2026-11-28T00:00:00Z", "revoked_by": map[string]any{"kind": "user"}, "revoked_at": "2026-11-28T05:00:00Z", "version": 2})
	srv := httptest.NewServer(withAPIDocument(f))
	defer srv.Close()
	c, err := client.New(client.Config{Endpoint: srv.URL, Token: "unit-token"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	r := &decisionConsentResource{client: c}
	var sch resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &sch)
	nullState := func() tfsdk.State {
		return tfsdk.State{Schema: sch.Schema, Raw: tftypes.NewValue(sch.Schema.Type().TerraformType(ctx), nil)}
	}
	// The state already says revoked: the second and every later refresh still warns.
	st := nullState()
	if d := st.Set(ctx, consentFromAPI(client.DecisionConsent{ID: id, Provider: "openai", Purpose: "alerts", State: "revoked"})); d.HasError() {
		t.Fatal(d)
	}
	for i := 0; i < 2; i++ {
		resp := &resource.ReadResponse{State: st}
		r.Read(ctx, resource.ReadRequest{State: st}, resp)
		if resp.Diagnostics.HasError() || resp.Diagnostics.WarningsCount() != 1 {
			t.Fatalf("read %d: want one warning, got %v", i+1, resp.Diagnostics)
		}
		st = resp.State
	}
	imp := &resource.ImportStateResponse{State: nullState()}
	r.ImportState(ctx, resource.ImportStateRequest{ID: id}, imp)
	if imp.Diagnostics.HasError() || imp.Diagnostics.WarningsCount() != 1 {
		t.Fatalf("import: want one warning, got %v", imp.Diagnostics)
	}
	// An active consent is silent.
	f.consents[0]["state"] = "active"
	resp := &resource.ReadResponse{State: st}
	r.Read(ctx, resource.ReadRequest{State: st}, resp)
	if len(resp.Diagnostics) != 0 {
		t.Fatalf("an active consent must not warn: %v", resp.Diagnostics)
	}
}

// auto_apply_min_confidence is an exact decimal string. Writing it sends the string as written (never a number), a
// value written another way is not rewritten, leaving it out sends nothing and the data source shows Ledger's default.
func TestDecisionTaskAutoApplyMinConfidence(t *testing.T) {
	f, factories := newFakeDecisionsProvider(t)
	cfg := func(extra string) string {
		return "resource \"ledger_decision_task\" \"c\" {\n  name = \"categorisation\"\n" + extra + "}\n" +
			"data \"ledger_decision_task\" \"c\" {\n  name = \"categorisation\"\n  depends_on = [ledger_decision_task.c]\n}\n"
	}
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{
			{Config: cfg("  auto_apply = true\n"), Check: tfresource.ComposeAggregateTestCheckFunc(
				tfresource.TestCheckNoResourceAttr("ledger_decision_task.c", "auto_apply_min_confidence"),
				tfresource.TestCheckResourceAttr("data.ledger_decision_task.c", "auto_apply_min_confidence", "0.90"),
			)},
			{Config: cfg("  auto_apply = true\n  auto_apply_min_confidence = \"0.85\"\n"), Check: tfresource.ComposeAggregateTestCheckFunc(
				tfresource.TestCheckResourceAttr("ledger_decision_task.c", "auto_apply_min_confidence", "0.85"),
				tfresource.TestCheckResourceAttr("ledger_decision_task.c", "sources.auto_apply_min_confidence", "api"),
				tfresource.TestCheckResourceAttr("data.ledger_decision_task.c", "auto_apply_min_confidence", "0.85"),
				func(*terraform.State) error {
					f.mu.Lock()
					defer f.mu.Unlock()
					for _, p := range f.patches {
						if strings.Contains(p, "\"auto_apply_min_confidence\":\"0.85\"") {
							return nil
						}
					}
					return fmt.Errorf("no patch sent the floor as the string 0.85: %v", f.patches)
				},
			)},
			{Config: cfg("  auto_apply = true\n  auto_apply_min_confidence = \"1\"\n"), Check: tfresource.TestCheckResourceAttr("ledger_decision_task.c", "auto_apply_min_confidence", "1")},
			{ResourceName: "ledger_decision_task.c", ImportState: true, ImportStateId: "categorisation", ImportStateVerify: true},
		},
	})
}

// Removing the floor after it was set resets it: null is sent, the resource no longer holds it, the data source shows
// Ledger's default and the next plan is empty.
func TestDecisionTaskAutoApplyMinConfidenceRemoval(t *testing.T) {
	_, factories := newFakeDecisionsProvider(t)
	cfg := func(extra string) string {
		return "resource \"ledger_decision_task\" \"c\" {\n  name = \"categorisation\"\n  auto_apply = true\n" + extra + "}\n" +
			"data \"ledger_decision_task\" \"c\" {\n  name = \"categorisation\"\n  depends_on = [ledger_decision_task.c]\n}\n"
	}
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{
			{Config: cfg("  auto_apply_min_confidence = \"0.85\"\n"), Check: tfresource.TestCheckResourceAttr("data.ledger_decision_task.c", "auto_apply_min_confidence", "0.85")},
			{Config: cfg(""), Check: tfresource.ComposeAggregateTestCheckFunc(
				tfresource.TestCheckNoResourceAttr("ledger_decision_task.c", "auto_apply_min_confidence"),
				tfresource.TestCheckResourceAttr("data.ledger_decision_task.c", "auto_apply_min_confidence", "0.90"),
			)},
			{Config: cfg(""), PlanOnly: true},
		},
	})
}
