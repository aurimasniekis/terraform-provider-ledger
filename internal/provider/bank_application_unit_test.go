package provider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/aurimasniekis/terraform-provider-ledger/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// Synthetic values: the fake accepts any text that starts like a PEM block and derives a fingerprint from it.
const (
	bankKeyOne = "-----BEGIN PRIVATE KEY-----\nunit-test-key-one\n-----END PRIVATE KEY-----\n"
	bankKeyTwo = "-----BEGIN PRIVATE KEY-----\nunit-test-key-two\n-----END PRIVATE KEY-----\n"
	bankAppID  = "11111111-2222-3333-4444-555555555555"
)

type fakeBankApp struct {
	ID, Name, Mode, Environment, AppID string
	BaseURL                            *string
	Enabled                            bool
	Key                                string
	Version                            int64
}

// fakeBankApplications stands in for the bank application routes of go-ledger (ADR-0066 S7): name-addressed, If-Match,
// one configured slot that is read-only, connections that freeze the identity and make a name in use, and a root-token
// gate on writes.
type fakeBankApplications struct {
	mu          sync.Mutex
	apps        map[string]*fakeBankApp // by name
	seq         int
	connections map[string][2]string // application name -> mode, environment recorded by its connections
	connCount   map[string]int
	rootOnly    bool
	writes      int
	bodies      []string // every request body, to prove the key never leaks into anything but the write
}

func newFakeBankApplications() *fakeBankApplications {
	return &fakeBankApplications{apps: map[string]*fakeBankApp{}, connections: map[string][2]string{}, connCount: map[string]int{}}
}

func (f *fakeBankApplications) fingerprint(key string) string {
	h := sha256.Sum256([]byte(key))
	return hex.EncodeToString(h[:])
}

func (f *fakeBankApplications) view(a *fakeBankApp) map[string]any {
	access := "all"
	if a.Mode == "developer" {
		access = "linked_only"
	}
	return map[string]any{"id": a.ID, "provider": "enablebanking", "name": a.Name, "mode": a.Mode, "environment": a.Environment, "app_id": a.AppID,
		"base_url": a.BaseURL, "enabled": a.Enabled, "source": "api", "private_key_set": true, "private_key_set_at": "2026-01-01T00:00:00Z",
		"private_key_state": "ok", "public_key_sha256": f.fingerprint(a.Key), "account_access": access,
		"capabilities": map[string]any{"balance_types": []string{"booked"}, "pending_transactions": false, "max_consent_validity_days": 90, "max_history_days": 0, "background_fetches_per_day": 4},
		"apply_state":  map[string]any{"state": "applied", "code": nil, "at": "2026-01-01T00:00:00Z"},
		"version":      a.Version, "created_at": "2026-01-01T00:00:00Z", "updated_at": "2026-01-01T00:00:00Z"}
}

func (f *fakeBankApplications) configured() map[string]any {
	return map[string]any{"id": nil, "provider": "enablebanking", "name": "host-app", "mode": "app", "environment": "production", "app_id": nil, "base_url": nil,
		"enabled": true, "source": "config", "private_key_set": true, "private_key_set_at": nil, "private_key_state": "ok", "public_key_sha256": "ab",
		"account_access": "all", "capabilities": map[string]any{"balance_types": []string{"booked"}, "pending_transactions": true, "max_consent_validity_days": 180, "max_history_days": 0, "background_fetches_per_day": 4},
		"apply_state": map[string]any{"state": "applied", "code": nil, "at": nil}, "version": nil, "created_at": nil, "updated_at": nil}
}

func (f *fakeBankApplications) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	send := func(code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	fail := func(code int, apiCode, msg string) {
		send(code, map[string]any{"code": apiCode, "message": msg, "request_id": "R"})
	}
	raw, _ := io.ReadAll(r.Body)
	if len(raw) > 0 {
		f.bodies = append(f.bodies, string(raw))
	}
	p := strings.TrimPrefix(r.URL.Path, "/api/v1")
	if p == "/bank-connections" {
		items := []any{}
		for name, n := range f.connCount {
			for i := 0; i < n; i++ {
				items = append(items, map[string]any{"id": fmt.Sprintf("01JD3Y4C8V9M2Q7W5R6T0X%04d", i), "application": name})
			}
		}
		send(200, map[string]any{"items": items, "next_cursor": nil})
		return
	}
	if p != "/bank-applications" && !strings.HasPrefix(p, "/bank-applications/") {
		fail(404, "not_found", "no")
		return
	}
	if r.Method != http.MethodGet {
		f.writes++
		if f.rootOnly {
			fail(403, "root_token_required", "this operation needs the root token")
			return
		}
	}
	name := strings.TrimPrefix(strings.TrimPrefix(p, "/bank-applications"), "/")
	ifMatch := func(a *fakeBankApp) bool {
		v, err := strconv.ParseInt(strings.Trim(r.Header.Get("If-Match"), `"`), 10, 64)
		if err != nil || v != a.Version {
			send(409, map[string]any{"code": "version_conflict", "message": "the version changed", "request_id": "R", "reconciliation": map[string]any{"current_version": a.Version}})
			return false
		}
		return true
	}
	// nameCheck applies the rules of a create or a rename to a name.
	nameCheck := func(n, mode, env string) bool {
		if n == "host-app" {
			fail(409, "conflict", "an application configured on the host has this name")
			return false
		}
		if _, taken := f.apps[n]; taken {
			fail(409, "conflict", "an application with this name already exists")
			return false
		}
		if rec, ok := f.connections[n]; ok && (rec[0] != mode || rec[1] != env) {
			fail(409, "bank_application_name_in_use", "bank connections already record an application with this name and a different mode or environment: choose another name")
			return false
		}
		return true
	}
	switch {
	case r.Method == http.MethodGet && name == "":
		items := []any{f.configured()}
		for _, a := range f.apps {
			items = append(items, f.view(a))
		}
		send(200, map[string]any{"items": items})
	case r.Method == http.MethodGet:
		if name == "host-app" {
			send(200, f.configured())
			return
		}
		a, ok := f.apps[name]
		if !ok {
			fail(404, "not_found", "no such bank application")
			return
		}
		w.Header().Set("ETag", `"`+strconv.FormatInt(a.Version, 10)+`"`)
		send(200, f.view(a))
	case r.Method == http.MethodPost && name == "":
		var in map[string]any
		_ = json.Unmarshal(raw, &in)
		s := func(k string) string { v, _ := in[k].(string); return v }
		if !strings.HasPrefix(s("private_key"), "-----BEGIN") {
			fail(400, "validation_failed", "private_key must be a PEM-encoded RSA private key")
			return
		}
		env := s("environment")
		if env == "" {
			env = "production"
		}
		if !nameCheck(s("name"), s("mode"), env) {
			return
		}
		f.seq++
		a := &fakeBankApp{ID: fmt.Sprintf("01JD3Y4C8V9M2Q7W5R6T0XA%03d", f.seq), Name: s("name"), Mode: s("mode"), Environment: env, AppID: s("app_id"), Enabled: true, Key: s("private_key"), Version: 1}
		if v, ok := in["base_url"].(string); ok {
			a.BaseURL = &v
		}
		if v, ok := in["enabled"].(bool); ok {
			a.Enabled = v
		}
		f.apps[a.Name] = a
		send(201, f.view(a))
	case r.Method == http.MethodPatch:
		if name == "host-app" {
			fail(409, "setting_pinned", "bank application host-app is set by the configuration (yaml)")
			return
		}
		a, ok := f.apps[name]
		if !ok {
			fail(404, "not_found", "no such bank application")
			return
		}
		if !ifMatch(a) {
			return
		}
		var in map[string]any
		_ = json.Unmarshal(raw, &in)
		s := func(k string) (string, bool) { v, ok := in[k].(string); return v, ok }
		for _, k := range []string{"name", "mode", "environment", "app_id"} {
			if v, ok := s(k); ok && f.connCount[name] > 0 {
				cur := map[string]string{"name": a.Name, "mode": a.Mode, "environment": a.Environment, "app_id": a.AppID}[k]
				if v != cur {
					fail(409, "conflict", "bankapps: a bank connection was made with this application ("+k+")")
					return
				}
			}
		}
		if v, ok := s("name"); ok && v != a.Name {
			mode, env := a.Mode, a.Environment
			if m, ok := s("mode"); ok {
				mode = m
			}
			if e, ok := s("environment"); ok {
				env = e
			}
			if !nameCheck(v, mode, env) {
				return
			}
			delete(f.apps, a.Name)
			a.Name = v
			f.apps[v] = a
		}
		if v, ok := s("mode"); ok {
			a.Mode = v
		}
		if v, ok := s("environment"); ok {
			a.Environment = v
		}
		if v, ok := s("app_id"); ok {
			a.AppID = v
		}
		if v, ok := s("private_key"); ok {
			a.Key = v
		}
		if raw, ok := in["base_url"]; ok {
			if raw == nil {
				a.BaseURL = nil
			} else {
				v := raw.(string)
				a.BaseURL = &v
			}
		}
		if v, ok := in["enabled"].(bool); ok {
			a.Enabled = v
		}
		a.Version++
		send(200, f.view(a))
	case r.Method == http.MethodDelete:
		a, ok := f.apps[name]
		if !ok {
			fail(404, "not_found", "no such bank application")
			return
		}
		if !ifMatch(a) {
			return
		}
		if f.connCount[name] > 0 {
			fail(409, "conflict", "bankapps: a bank connection was made with this application")
			return
		}
		delete(f.apps, name)
		w.WriteHeader(204)
	default:
		fail(405, "method_not_allowed", "no")
	}
}

func newFakeBankApplicationProvider(t *testing.T) (*fakeBankApplications, map[string]func() (tfprotov6.ProviderServer, error)) {
	t.Helper()
	requireTerraform(t)
	f := newFakeBankApplications()
	srv := httptest.NewServer(withAPIDocument(f))
	t.Cleanup(srv.Close)
	t.Setenv("LEDGER_ENDPOINT", srv.URL)
	t.Setenv("LEDGER_TOKEN", "unit-token")
	return f, map[string]func() (tfprotov6.ProviderServer, error){"ledger": providerserver.NewProtocol6WithError(New("test")())}
}

func bankAppConfig(name, extra, key string, version int) string {
	return fmt.Sprintf(`
resource "ledger_bank_application" "main" {
  name                   = %q
  mode                   = "app"
  app_id                 = %q
  private_key_wo         = %q
  private_key_wo_version = %d
%s}
`, name, bankAppID, key, version, extra)
}

func bankNoSecret(secrets ...string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		dump := fmt.Sprintf("%#v", s)
		for _, secret := range secrets {
			if strings.Contains(dump, secret) || strings.Contains(dump, "unit-test-key") {
				return fmt.Errorf("the state holds the private key")
			}
		}
		return nil
	}
}

func TestBankApplicationLifecycleImportAndWriteOnlyKey(t *testing.T) {
	f, factories := newFakeBankApplicationProvider(t)
	fp1 := f.fingerprint(bankKeyOne)
	fp2 := f.fingerprint(bankKeyTwo)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: bankAppConfig("main", "", bankKeyOne, 1), Check: resource.ComposeAggregateTestCheckFunc(
				bankNoSecret(bankKeyOne),
				resource.TestCheckResourceAttr("ledger_bank_application.main", "name", "main"),
				resource.TestCheckResourceAttr("ledger_bank_application.main", "environment", "production"),
				resource.TestCheckResourceAttr("ledger_bank_application.main", "enabled", "true"),
				resource.TestCheckResourceAttr("ledger_bank_application.main", "source", "api"),
				resource.TestCheckResourceAttr("ledger_bank_application.main", "provider_name", "enablebanking"),
				resource.TestCheckResourceAttr("ledger_bank_application.main", "account_access", "all"),
				resource.TestCheckResourceAttr("ledger_bank_application.main", "private_key_set", "true"),
				resource.TestCheckResourceAttr("ledger_bank_application.main", "public_key_sha256", fp1),
				resource.TestCheckNoResourceAttr("ledger_bank_application.main", "private_key_wo"),
				resource.TestCheckNoResourceAttr("ledger_bank_application.main", "base_url"),
				resource.TestCheckResourceAttr("ledger_bank_application.main", "version", "1"),
			)},
			// A new key value without a new version does nothing.
			{Config: bankAppConfig("main", "", bankKeyTwo, 1), PlanOnly: true},
			// An in-place change keeps the fingerprint known: no write of the key.
			{Config: bankAppConfig("main", "  base_url = \"https://api.example.com\"\n  enabled  = false\n", bankKeyOne, 1), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("ledger_bank_application.main", "base_url", "https://api.example.com"),
				resource.TestCheckResourceAttr("ledger_bank_application.main", "enabled", "false"),
				resource.TestCheckResourceAttr("ledger_bank_application.main", "public_key_sha256", fp1),
				resource.TestCheckResourceAttr("ledger_bank_application.main", "version", "2"),
			)},
			// Removing base_url removes the application's own address.
			{Config: bankAppConfig("main", "", bankKeyOne, 1), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckNoResourceAttr("ledger_bank_application.main", "base_url"),
				resource.TestCheckResourceAttr("ledger_bank_application.main", "enabled", "true"),
			)},
			// Raising the version replaces the key; the fingerprint follows.
			{Config: bankAppConfig("main", "", bankKeyTwo, 2), Check: resource.ComposeAggregateTestCheckFunc(
				bankNoSecret(bankKeyOne, bankKeyTwo),
				resource.TestCheckResourceAttr("ledger_bank_application.main", "public_key_sha256", fp2),
				resource.TestCheckResourceAttr("ledger_bank_application.main", "private_key_wo_version", "2"),
				func(*terraform.State) error {
					if f.apps["main"].Key != bankKeyTwo {
						return fmt.Errorf("the new key did not reach Ledger")
					}
					return nil
				},
			)},
			// A rename is an in-place change addressed by the old name.
			{Config: bankAppConfig("renamed", "", bankKeyTwo, 2), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("ledger_bank_application.main", "name", "renamed"),
				func(*terraform.State) error {
					if _, ok := f.apps["renamed"]; !ok || len(f.apps) != 1 {
						return fmt.Errorf("the application was not renamed in place: %v", f.apps)
					}
					return nil
				},
			)},
			// Import by name and by identifier; the key and its version are not read back.
			{Config: bankAppConfig("renamed", "", bankKeyTwo, 2), ResourceName: "ledger_bank_application.main", ImportState: true, ImportStateId: "renamed",
				ImportStateVerify: true, ImportStateVerifyIgnore: []string{"private_key_wo_version"}},
			{Config: bankAppConfig("renamed", "", bankKeyTwo, 2), ResourceName: "ledger_bank_application.main", ImportState: true, ImportStateId: "01JD3Y4C8V9M2Q7W5R6T0XA001",
				ImportStateVerify: true, ImportStateVerifyIgnore: []string{"private_key_wo_version"}},
			{Config: bankAppConfig("renamed", "", bankKeyTwo, 2), ResourceName: "ledger_bank_application.main", ImportState: true, ImportStateId: "nope",
				ExpectError: regexp.MustCompile(`No such bank application`)},
		},
	})
	if len(f.apps) != 0 {
		t.Errorf("destroy left %d applications", len(f.apps))
	}
	// The key is only ever sent in the write that carries it: three bodies hold it (create, and the replacement is one body).
	n := 0
	for _, b := range f.bodies {
		if strings.Contains(b, "unit-test-key") {
			n++
		}
	}
	if n != 2 {
		t.Errorf("the key was sent %d times, want 2 (create and the one replacement)", n)
	}
}

func TestBankApplicationDriftRenamedAndDeletedOutside(t *testing.T) {
	f, factories := newFakeBankApplicationProvider(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: bankAppConfig("main", "", bankKeyOne, 1)},
			// Someone renames it in Ledger: the refresh finds it by identifier and the plan renames it back.
			{PreConfig: func() {
				f.mu.Lock()
				defer f.mu.Unlock()
				a := f.apps["main"]
				delete(f.apps, "main")
				a.Name = "elsewhere"
				f.apps["elsewhere"] = a
			}, Config: bankAppConfig("main", "", bankKeyOne, 1), Check: func(*terraform.State) error {
				if _, ok := f.apps["main"]; !ok || len(f.apps) != 1 {
					return fmt.Errorf("the application was not renamed back: %v", f.apps)
				}
				return nil
			}},
			// Someone deletes it: the plan creates it again.
			{PreConfig: func() { f.mu.Lock(); f.apps = map[string]*fakeBankApp{}; f.mu.Unlock() }, Config: bankAppConfig("main", "", bankKeyOne, 1),
				Check: resource.TestCheckResourceAttr("ledger_bank_application.main", "version", "1")},
		},
	})
}

func TestBankApplicationRefusalsAreExplained(t *testing.T) {
	f, factories := newFakeBankApplicationProvider(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			// A name of a configured application is refused.
			{Config: bankAppConfig("host-app", "", bankKeyOne, 1), ExpectError: regexp.MustCompile(`(?s)configured on the host.*configured application`)},
			// Connections record the name with another mode: the name is in use.
			{PreConfig: func() { f.connections["main"] = [2]string{"developer", "sandbox"} }, Config: bankAppConfig("main", "", bankKeyOne, 1),
				ExpectError: regexp.MustCompile(`(?s)bank_application_name_in_use.*Choose another name`)},
			// The same mode and environment adopt the connections.
			{PreConfig: func() { f.connections["main"] = [2]string{"app", "production"}; f.connCount["main"] = 2 }, Config: bankAppConfig("main", "", bankKeyOne, 1)},
			// Identity is frozen while connections record the application.
			{Config: strings.Replace(bankAppConfig("main", "", bankKeyOne, 1), `"app"`, `"developer"`, 1), ExpectError: regexp.MustCompile(`(?s)conflict.*Disable it \(enabled = false\)`)},
			// ... but a disable, an address and a key replacement are allowed.
			{Config: bankAppConfig("main", "  enabled = false\n", bankKeyTwo, 2), Check: resource.TestCheckResourceAttr("ledger_bank_application.main", "enabled", "false")},
			// Destroy is refused while connections exist.
			{Config: bankAppConfig("main", "  enabled = false\n", bankKeyTwo, 2), Destroy: true, ExpectError: regexp.MustCompile(`(?s)Deleting the bank application failed.*conflict`)},
			{PreConfig: func() { f.connCount["main"] = 0 }, Config: bankAppConfig("main", "  enabled = false\n", bankKeyTwo, 2), Destroy: true},
		},
	})
}

func TestBankApplicationNeedsRootTokenAndRejectsConfiguredImport(t *testing.T) {
	f, factories := newFakeBankApplicationProvider(t)
	f.rootOnly = true
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: bankAppConfig("main", "", bankKeyOne, 1), ExpectError: regexp.MustCompile(`(?s)root_token_required.*configure\s+the\s+provider`)},
			// A configured application is read-only: importing it is refused with the reason.
			{Config: bankAppConfig("host-app", "", bankKeyOne, 1), ResourceName: "ledger_bank_application.main", ImportState: true, ImportStateId: "host-app",
				ExpectError: regexp.MustCompile(`(?s)configured on the Ledger host.*read-only`)},
		},
	})
}

func TestBankApplicationPrivateKeyIsWriteOnlyInSchema(t *testing.T) {
	var sresp fwresource.SchemaResponse
	NewBankApplicationResource().Schema(context.Background(), fwresource.SchemaRequest{}, &sresp)
	for name, a := range sresp.Schema.Attributes {
		if a.IsSensitive() && !a.IsWriteOnly() {
			t.Errorf("%s is sensitive but not write-only: a secret must never be stored", name)
		}
	}
	wo, ok := sresp.Schema.Attributes["private_key_wo"]
	if !ok || !wo.IsWriteOnly() || !wo.IsSensitive() {
		t.Fatalf("private_key_wo must be write-only and sensitive")
	}
	if _, ok := sresp.Schema.Attributes["private_key"]; ok {
		t.Errorf("a stored private_key attribute must not exist")
	}
}

func TestBankApplicationsDataSourceListsStoredAndConfigured(t *testing.T) {
	f, factories := newFakeBankApplicationProvider(t)
	f.apps["main"] = &fakeBankApp{ID: "01JD3Y4C8V9M2Q7W5R6T0XA001", Name: "main", Mode: "developer", Environment: "sandbox", AppID: bankAppID, Enabled: false, Key: bankKeyOne, Version: 4}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{{
			Config: `data "ledger_bank_applications" "all" {}`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.ledger_bank_applications.all", "items.#", "2"),
				resource.TestCheckResourceAttr("data.ledger_bank_applications.all", "items.0.name", "host-app"),
				resource.TestCheckResourceAttr("data.ledger_bank_applications.all", "items.0.source", "config"),
				resource.TestCheckNoResourceAttr("data.ledger_bank_applications.all", "items.0.id"),
				resource.TestCheckNoResourceAttr("data.ledger_bank_applications.all", "items.0.version"),
				resource.TestCheckResourceAttr("data.ledger_bank_applications.all", "items.1.name", "main"),
				resource.TestCheckResourceAttr("data.ledger_bank_applications.all", "items.1.source", "api"),
				resource.TestCheckResourceAttr("data.ledger_bank_applications.all", "items.1.enabled", "false"),
				resource.TestCheckResourceAttr("data.ledger_bank_applications.all", "items.1.private_key_set", "true"),
				resource.TestCheckResourceAttr("data.ledger_bank_applications.all", "items.1.public_key_sha256", f.fingerprint(bankKeyOne)),
				resource.TestCheckResourceAttr("data.ledger_bank_applications.all", "items.1.version", "4"),
				func(s *terraform.State) error {
					for k, v := range s.RootModule().Resources["data.ledger_bank_applications.all"].Primary.Attributes {
						if strings.Contains(v, bankAppID) || strings.Contains(v, "unit-test-key") {
							return fmt.Errorf("%s holds the application id or the key", k)
						}
					}
					return nil
				},
			),
		}},
	})
}

// shadowBankApplications wraps the fake the way a host configuration that takes a stored application's name behaves:
// GET by name answers the configured view, the list has both, and a write answers setting_pinned.
type shadowBankApplications struct {
	inner *fakeBankApplications
	mu    sync.Mutex
	name  string
}

func (s *shadowBankApplications) shadow(name string) { s.mu.Lock(); s.name = name; s.mu.Unlock() }

func (s *shadowBankApplications) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	name := s.name
	s.mu.Unlock()
	p := strings.TrimPrefix(r.URL.Path, "/api/v1")
	reply := func(code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	cfgView := func() map[string]any {
		v := s.inner.configured()
		v["name"] = name
		return v
	}
	switch {
	case name == "":
	case p == "/bank-applications/"+name && r.Method == http.MethodGet:
		reply(200, cfgView())
		return
	case p == "/bank-applications/"+name:
		reply(409, map[string]any{"code": "setting_pinned", "message": "bank application " + name + " is set by the configuration (yaml)", "request_id": "R"})
		return
	case p == "/bank-applications" && r.Method == http.MethodGet:
		rec := httptest.NewRecorder()
		s.inner.ServeHTTP(rec, r)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		items, _ := out["items"].([]any)
		out["items"] = append(items, cfgView())
		reply(200, out)
		return
	}
	s.inner.ServeHTTP(w, r)
}

func TestBankApplicationShadowedByHostConfiguration(t *testing.T) {
	requireTerraform(t)
	f := newFakeBankApplications()
	sh := &shadowBankApplications{inner: f}
	srv := httptest.NewServer(withAPIDocument(sh))
	t.Cleanup(srv.Close)
	t.Setenv("LEDGER_ENDPOINT", srv.URL)
	t.Setenv("LEDGER_TOKEN", "unit-token")
	factories := map[string]func() (tfprotov6.ProviderServer, error){"ledger": providerserver.NewProtocol6WithError(New("test")())}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: bankAppConfig("main", "", bankKeyOne, 1)},
			// A host-configured slot takes the name: the refresh reports it (ADR-0018 point 5) instead of adopting the view.
			{PreConfig: func() { sh.shadow("main") }, Config: bankAppConfig("main", "", bankKeyOne, 1),
				ExpectError: regexp.MustCompile(`(?s)configured on the Ledger host.*shadows\s+the\s+stored\s+application.*terraform\s+state\s+rm`)},
			// The destroy reads first and is refused the same way, so nothing is written to the configured slot.
			{Config: bankAppConfig("main", "", bankKeyOne, 1), Destroy: true,
				ExpectError: regexp.MustCompile(`(?s)configured on the Ledger host.*shadows\s+(the|this)\s+stored\s+application`)},
			// Without the shadow the stored application is reachable again and destroy works.
			{PreConfig: func() { sh.shadow("") }, Config: bankAppConfig("main", "", bankKeyOne, 1), Destroy: true},
		},
	})
}

func TestWarnAdopted(t *testing.T) {
	f := newFakeBankApplications()
	f.connCount["main"] = 2
	f.connCount["other"] = 1
	srv := httptest.NewServer(withAPIDocument(f))
	defer srv.Close()
	c, err := client.New(client.Config{Endpoint: srv.URL, Token: "unit-token"})
	if err != nil {
		t.Fatal(err)
	}
	r := &bankApplicationResource{client: c}
	var d diag.Diagnostics
	r.warnAdopted(context.Background(), "main", &d)
	if d.HasError() || d.WarningsCount() != 1 || !strings.Contains(d[0].Detail(), "2 bank connection(s)") || !strings.Contains(d[0].Detail(), "bank_application.adopted") {
		t.Fatalf("diagnostics %v", d)
	}
	d = nil
	r.warnAdopted(context.Background(), "unused", &d)
	if len(d) != 0 {
		t.Fatalf("no connection, no warning: %v", d)
	}
	// A failure to read the connections is not a failure of the write.
	srv.Close()
	d = nil
	r.warnAdopted(context.Background(), "main", &d)
	if len(d) != 0 {
		t.Fatalf("unreachable: %v", d)
	}
}

func TestKeyAttrsUnlessReplacedNullVersionIsUnchanged(t *testing.T) {
	ctx := context.Background()
	var sch fwresource.SchemaResponse
	(&bankApplicationResource{}).Schema(ctx, fwresource.SchemaRequest{}, &sch)
	obj := sch.Schema.Type().TerraformType(ctx).(tftypes.Object)
	raw := func(version *int64) tftypes.Value {
		vals := map[string]tftypes.Value{}
		for name, typ := range obj.AttributeTypes {
			vals[name] = tftypes.NewValue(typ, nil)
		}
		if version != nil {
			vals["private_key_wo_version"] = tftypes.NewValue(tftypes.Number, *version)
		}
		return tftypes.NewValue(obj, vals)
	}
	one, two := int64(1), int64(2)
	run := func(state, plan *int64) string {
		req := planmodifier.StringRequest{
			State:      tfsdk.State{Schema: sch.Schema, Raw: raw(state)},
			Plan:       tfsdk.Plan{Schema: sch.Schema, Raw: raw(plan)},
			PlanValue:  types.StringUnknown(),
			StateValue: types.StringValue("fingerprint"),
		}
		resp := planmodifier.StringResponse{PlanValue: req.PlanValue}
		keyAttrsUnlessReplaced{}.PlanModifyString(ctx, req, &resp)
		if resp.Diagnostics.HasError() {
			t.Fatal(resp.Diagnostics)
		}
		if resp.PlanValue.IsUnknown() {
			return "unknown"
		}
		return resp.PlanValue.ValueString()
	}
	if got := run(&one, &one); got != "fingerprint" {
		t.Errorf("same version: %q", got)
	}
	if got := run(&one, nil); got != "fingerprint" {
		t.Errorf("a removed version is unchanged: %q", got)
	}
	if got := run(&one, &two); got != "unknown" {
		t.Errorf("a raised version replaces the key: %q", got)
	}
}
