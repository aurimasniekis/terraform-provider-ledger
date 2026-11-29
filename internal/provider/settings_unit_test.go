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
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/aurimasniekis/terraform-provider-ledger/internal/client"
)

// The secrets below are synthetic test values.
const (
	settingsSecretOne = "synthetic-secret-value-one"
	settingsSecretTwo = "synthetic-secret-value-two"
)

// fakeSettings is an in-memory stand-in for /settings/{group}: effective values, sources, pins, If-Match with
// version_conflict, merge-patch with null removal, write-only secrets with companions, the root-token rule for
// sensitive members and the reclassification rule of the reporting zone. It records every change request.
type fakeSettings struct {
	mu       sync.Mutex
	defaults map[string]map[string]any
	stored   map[string]map[string]any
	rows     map[string]bool
	version  map[string]int64
	pinned   map[string]string // "group/key" to the layer that sets it
	secrets  map[string]string // "group/name" to the stored secret
	sens     map[string]bool   // "group/key": a sensitive member
	root     bool
	captured string
	race     func()      // runs once at the start of the next change request
	getHook  func() bool // when set, called on every read of a group; true answers it with a server error
	patches  []string
	resets   []string
	resetRC  []bool
}

func newFakeSettings() *fakeSettings {
	f := &fakeSettings{
		defaults: map[string]map[string]any{
			"reporting": {"timezone": "UTC", "currency": "EUR"},
			"banking": {"consent_ttl": "2160h0m0s", "stale_after": "24h0m0s", "refresh.enabled": true, "refresh.interval": "6h0m0s",
				"redirect_url": "", "enable_banking.base_url": "https://eb.example.com"},
			"logging": {"level": "info"},
			"oidc": {"enabled": false, "issuer": "", "client_id": "", "scopes": []string{"openid", "profile"}, "provisioning.role": "read-only",
				"clock_skew": "1m0s"},
			"pulse": {"enabled": false, "url": "", "ca_pem": ""},
			"mcp":   {"enabled": false, "requests_per_minute": 60, "burst": 20},
		},
		stored: map[string]map[string]any{}, rows: map[string]bool{}, version: map[string]int64{},
		pinned: map[string]string{}, secrets: map[string]string{}, root: true, captured: "Europe/Vilnius",
		sens: map[string]bool{"banking/redirect_url": true, "banking/enable_banking.base_url": true, "oidc/enabled": true, "oidc/issuer": true,
			"oidc/client_id": true, "oidc/client_secret": true, "oidc/scopes": true, "oidc/provisioning.role": true, "oidc/clock_skew": true,
			"pulse/enabled": true, "pulse/url": true, "pulse/creds": true, "pulse/ca_pem": true},
	}
	for g := range f.defaults {
		f.stored[g] = map[string]any{}
		f.version[g] = 1
	}
	return f
}

var fakeSecretNames = map[string][]string{"oidc": {"client_secret"}, "pulse": {"creds"}}

func (f *fakeSettings) represent(g string) map[string]any {
	out := map[string]any{}
	sources := map[string]any{}
	pinned := []string{}
	for k, d := range f.defaults[g] {
		switch {
		case f.pinned[g+"/"+k] != "":
			out[k], sources[k] = d, f.pinned[g+"/"+k]
			pinned = append(pinned, k)
		case f.stored[g][k] != nil:
			out[k], sources[k] = f.stored[g][k], "api"
		case g == "reporting" && k == "timezone":
			out[k], sources[k] = f.captured, "captured"
		default:
			out[k], sources[k] = d, "default"
		}
	}
	for _, n := range fakeSecretNames[g] {
		if f.pinned[g+"/"+n] != "" {
			pinned = append(pinned, n)
		}
		_, has := f.secrets[g+"/"+n]
		out[n+"_set"] = has
		out[n+"_set_at"] = nil
		sources[n] = "default"
		if has {
			out[n+"_source"], out[n+"_state"], out[n+"_set_at"] = "api", "ok", "2026-11-29T00:00:00Z"
			sources[n] = "api"
		}
	}
	var updated any
	if f.rows[g] {
		updated = "2026-11-29T00:00:00Z"
	}
	out["version"], out["updated_at"], out["sources"], out["pinned"] = f.version[g], updated, sources, pinned
	out["apply_state"] = map[string]any{"state": "applied"}
	return out
}

func (f *fakeSettings) ServeHTTP(w http.ResponseWriter, r *http.Request) {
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
	g := strings.TrimPrefix(r.URL.Path, "/api/v1/settings/")
	if g == "deployment" {
		send(200, map[string]any{"items": []map[string]any{
			{"key": "database.path", "source": "yaml", "value": "/data/ledger.db"},
			{"key": "http.read_timeout", "source": "default", "value": "30s"},
			{"key": "http.max_body_bytes", "source": "default", "value": 1048576},
			{"key": "http.trusted_proxies", "source": "environment", "value": []string{"10.0.0.0/8"}},
			{"key": "kek.value", "source": "environment", "set": true},
			{"key": "events.pulse.creds_file", "source": "default", "set": false},
		}, "next_cursor": nil})
		return
	}
	if _, ok := f.defaults[g]; !ok {
		fail(404, "not_found")
		return
	}
	if r.Method == http.MethodGet {
		if f.getHook != nil && f.getHook() {
			fail(500, "internal")
			return
		}
		send(200, f.represent(g))
		return
	}
	if f.race != nil {
		race := f.race
		f.race = nil
		race()
	}
	if r.Header.Get("If-Match") != fmt.Sprintf("%q", fmt.Sprint(f.version[g])) {
		fail(409, client.CodeVersionConflict)
		return
	}
	var body map[string]json.RawMessage
	_ = json.NewDecoder(r.Body).Decode(&body)
	switch r.Method {
	case http.MethodPatch:
		b, _ := json.Marshal(body)
		f.patches = append(f.patches, g+" "+string(b))
		changed := false
		_, reclassify := body["reclassify"]
		for k, v := range body {
			if k == "reclassify" || k == "version" {
				continue
			}
			isSecret := false
			for _, n := range fakeSecretNames[g] {
				isSecret = isSecret || n == k
			}
			if _, ok := f.defaults[g][k]; !ok && !isSecret {
				fail(400, "validation_failed")
				return
			}
			if f.pinned[g+"/"+k] != "" {
				fail(409, client.CodeSettingPinned)
				return
			}
			if f.sens[g+"/"+k] && !f.root {
				fail(403, client.CodeRootTokenRequired)
				return
			}
			if g == "reporting" && k == "timezone" && !reclassify {
				fail(409, client.CodeReclassificationRequired)
				return
			}
			switch {
			case string(v) == "null" && isSecret:
				if _, ok := f.secrets[g+"/"+k]; ok {
					delete(f.secrets, g+"/"+k)
					changed = true
				}
			case string(v) == "null":
				if f.stored[g][k] != nil {
					delete(f.stored[g], k)
					changed = true
				}
			case isSecret:
				var s string
				_ = json.Unmarshal(v, &s)
				f.secrets[g+"/"+k] = s
				changed = true
			default:
				var val any
				_ = json.Unmarshal(v, &val)
				if fmt.Sprint(f.stored[g][k]) != fmt.Sprint(val) {
					f.stored[g][k] = val
					changed = true
				}
			}
		}
		if changed {
			f.version[g]++
			f.rows[g] = true
		}
		send(200, f.represent(g))
	case http.MethodDelete:
		_, rc := body["reclassify"]
		f.resets = append(f.resets, g)
		f.resetRC = append(f.resetRC, rc)
		if g == "reporting" && f.stored[g]["timezone"] != nil && f.pinned[g+"/timezone"] == "" && !rc {
			fail(409, client.CodeReclassificationRequired)
			return
		}
		for k := range f.stored[g] {
			if f.pinned[g+"/"+k] == "" {
				delete(f.stored[g], k)
			}
		}
		for _, n := range fakeSecretNames[g] {
			delete(f.secrets, g+"/"+n)
		}
		if f.rows[g] {
			f.version[g]++
		}
		send(200, f.represent(g))
	default:
		fail(405, "method_not_allowed")
	}
}

func newFakeSettingsProvider(t *testing.T) (*fakeSettings, map[string]func() (tfprotov6.ProviderServer, error)) {
	t.Helper()
	requireTerraform(t)
	f := newFakeSettings()
	srv := httptest.NewServer(withAPIDocument(f))
	t.Cleanup(srv.Close)
	t.Setenv("LEDGER_ENDPOINT", srv.URL)
	t.Setenv("LEDGER_TOKEN", "unit-token")
	return f, map[string]func() (tfprotov6.ProviderServer, error){"ledger": providerserver.NewProtocol6WithError(New("test")())}
}

func (f *fakeSettings) storedValue(g, k string) any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stored[g][k]
}

func (f *fakeSettings) secret(key string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.secrets[key]
}

// bump simulates a change by a person: it stores a value and raises the version.
func (f *fakeSettings) bump(g, k string, v any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stored[g][k] = v
	f.rows[g] = true
	f.version[g]++
}

// settingsNoSecret fails when any attribute of any resource in the state holds the secret.
func settingsNoSecret(secret string) tfresource.TestCheckFunc {
	return func(s *terraform.State) error {
		if strings.Contains(fmt.Sprintf("%#v", s), secret) {
			return fmt.Errorf("the state holds the secret")
		}
		return nil
	}
}

func TestSettingsReportingLifecycleAndReclassify(t *testing.T) {
	f, factories := newFakeSettingsProvider(t)
	cfg := func(tz string, reclassify bool) string {
		return fmt.Sprintf("resource \"ledger_settings_reporting\" \"r\" {\n  timezone   = %q\n  reclassify = %t\n}\n", tz, reclassify)
	}
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{
			// Changing the zone without confirmation is refused with the explanation.
			{Config: cfg("UTC", false), ExpectError: regexp.MustCompile(`(?s)reclassification_required.*reclassify = true`)},
			{Config: cfg("UTC", true), Check: tfresource.ComposeAggregateTestCheckFunc(
				tfresource.TestCheckResourceAttr("ledger_settings_reporting.r", "id", "reporting"),
				tfresource.TestCheckResourceAttr("ledger_settings_reporting.r", "timezone", "UTC"),
				tfresource.TestCheckNoResourceAttr("ledger_settings_reporting.r", "currency"),
				tfresource.TestCheckResourceAttr("ledger_settings_reporting.r", "version", "2"),
				tfresource.TestCheckResourceAttr("ledger_settings_reporting.r", "sources.timezone", "api"),
				tfresource.TestCheckResourceAttr("ledger_settings_reporting.r", "sources.currency", "default"),
				tfresource.TestCheckResourceAttr("ledger_settings_reporting.r", "apply_state", "applied"),
				func(*terraform.State) error {
					if got := f.patches; len(got) != 2 || !strings.Contains(got[1], "\"reclassify\":true") || !strings.Contains(got[1], "\"timezone\":\"UTC\"") || strings.Contains(got[1], "currency") || strings.Contains(got[0], "reclassify") {
						return fmt.Errorf("patches = %v", got)
					}
					return nil
				},
			)},
			// A member that was not written is left alone: a value stored for it elsewhere is no drift.
			{PreConfig: func() { f.bump("reporting", "currency", "USD") }, Config: cfg("UTC", true), PlanOnly: true},
			// A change to a managed member outside Terraform is drift and is put back.
			{PreConfig: func() { f.bump("reporting", "timezone", "Asia/Tokyo") }, Config: cfg("UTC", true), Check: func(*terraform.State) error {
				if v := f.storedValue("reporting", "timezone"); v != "UTC" {
					return fmt.Errorf("timezone = %v", v)
				}
				return nil
			}},
			// Removing a managed member removes its stored value; the zone needs the confirmation again.
			{Config: "resource \"ledger_settings_reporting\" \"r\" {\n  currency = \"GBP\"\n}\n", ExpectError: regexp.MustCompile(`reclassification_required`)},
			{Config: "resource \"ledger_settings_reporting\" \"r\" {\n  currency   = \"GBP\"\n  reclassify = true\n}\n", Check: func(*terraform.State) error {
				if f.storedValue("reporting", "timezone") != nil || f.storedValue("reporting", "currency") != "GBP" {
					return fmt.Errorf("stored = %v", f.stored["reporting"])
				}
				return nil
			}},
			{ResourceName: "ledger_settings_reporting.r", ImportState: true, ImportStateId: "reporting", ImportStateVerify: true, ImportStateVerifyIgnore: []string{"reclassify"}},
			{ResourceName: "ledger_settings_reporting.r", ImportState: true, ImportStateId: "banking", ExpectError: regexp.MustCompile(`(?s)import identifier of\s+ledger_settings_reporting is the group name`)},
		},
	})
	// The destroy reset the group.
	if len(f.resets) != 1 || f.resets[0] != "reporting" || !f.resetRC[0] {
		t.Errorf("resets = %v %v", f.resets, f.resetRC)
	}
	if f.storedValue("reporting", "currency") != nil {
		t.Errorf("destroy must reset the group: %v", f.stored["reporting"])
	}
}

func TestSettingsDurationsAreSemanticAndValidated(t *testing.T) {
	_, factories := newFakeSettingsProvider(t)
	cfg := func(extra string) string {
		return "resource \"ledger_settings_banking\" \"b\" {\n" + extra + "}\n"
	}
	good := cfg("  refresh_interval = \"6h\"\n  stale_after      = \"24h\"\n  refresh_enabled  = true\n")
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{
			{Config: cfg("  stale_after = \"soon\"\n"), ExpectError: regexp.MustCompile(`Invalid duration`)},
			// The server answers 6h0m0s and 24h0m0s: the written forms are kept, so there is no perpetual diff.
			{Config: good, Check: tfresource.ComposeAggregateTestCheckFunc(
				tfresource.TestCheckResourceAttr("ledger_settings_banking.b", "refresh_interval", "6h"),
				tfresource.TestCheckResourceAttr("ledger_settings_banking.b", "stale_after", "24h"),
				tfresource.TestCheckNoResourceAttr("ledger_settings_banking.b", "consent_ttl"),
			)},
			{Config: good, PlanOnly: true},
			// Import adopts the members stored through the API, as Ledger spells them.
			{Config: good, ResourceName: "ledger_settings_banking.b", ImportState: true, ImportStateId: "banking",
				ImportStateCheck: func(s []*terraform.InstanceState) error {
					if len(s) != 1 || s[0].Attributes["refresh_interval"] != "6h" || s[0].Attributes["consent_ttl"] != "" {
						return fmt.Errorf("imported %v", s[0].Attributes)
					}
					return nil
				}},
		},
	})
}

func TestSettingsSecretsAreWriteOnlyAndNeverInState(t *testing.T) {
	f, factories := newFakeSettingsProvider(t)
	cfg := func(secret string, version string) string {
		s := ""
		if secret != "" {
			s = fmt.Sprintf("  client_secret_wo = %q\n", secret)
		}
		return "resource \"ledger_settings_oidc\" \"o\" {\n  enabled   = true\n  issuer    = \"https://idp.example.com\"\n  client_id = \"ledger\"\n" + s + version + "}\n"
	}
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{
			{Config: cfg(settingsSecretOne, "  client_secret_wo_version = 1\n"), Check: tfresource.ComposeAggregateTestCheckFunc(
				settingsNoSecret(settingsSecretOne),
				tfresource.TestCheckResourceAttr("ledger_settings_oidc.o", "client_secret_set", "true"),
				tfresource.TestCheckResourceAttr("ledger_settings_oidc.o", "client_secret_source", "api"),
				tfresource.TestCheckResourceAttr("ledger_settings_oidc.o", "client_secret_state", "ok"),
				tfresource.TestCheckNoResourceAttr("ledger_settings_oidc.o", "client_secret_wo"),
				tfresource.TestCheckResourceAttr("ledger_settings_oidc.o", "client_secret_wo_version", "1"),
				func(*terraform.State) error {
					if f.secret("oidc/client_secret") != settingsSecretOne {
						return fmt.Errorf("the secret did not reach Ledger")
					}
					return nil
				},
			)},
			// A new value without a new version does nothing.
			{Config: cfg(settingsSecretTwo, "  client_secret_wo_version = 1\n"), PlanOnly: true},
			{Config: cfg(settingsSecretTwo, "  client_secret_wo_version = 2\n"), Check: tfresource.ComposeAggregateTestCheckFunc(
				settingsNoSecret(settingsSecretTwo), settingsNoSecret(settingsSecretOne),
				func(*terraform.State) error {
					if f.secret("oidc/client_secret") != settingsSecretTwo {
						return fmt.Errorf("the new secret did not reach Ledger")
					}
					return nil
				},
			)},
			// A raised version without a value clears the secret.
			{Config: cfg("", "  client_secret_wo_version = 3\n"), Check: tfresource.ComposeAggregateTestCheckFunc(
				tfresource.TestCheckResourceAttr("ledger_settings_oidc.o", "client_secret_set", "false"),
				tfresource.TestCheckNoResourceAttr("ledger_settings_oidc.o", "client_secret_source"),
				func(*terraform.State) error {
					if f.secret("oidc/client_secret") != "" {
						return fmt.Errorf("the secret should be cleared")
					}
					return nil
				},
			)},
		},
	})
}

func TestSettingsPulseCredsAndPEM(t *testing.T) {
	f, factories := newFakeSettingsProvider(t)
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{
			{Config: "resource \"ledger_settings_pulse\" \"p\" {\n  enabled = true\n  url = \"tls://pulse.example.com:4222\"\n  ca_pem = \"-----BEGIN CERTIFICATE-----\\nMIIB\\n-----END CERTIFICATE-----\"\n  creds_wo = \"" + settingsSecretOne + "\"\n  creds_wo_version = 1\n}\n",
				Check: tfresource.ComposeAggregateTestCheckFunc(
					settingsNoSecret(settingsSecretOne),
					tfresource.TestCheckResourceAttr("ledger_settings_pulse.p", "creds_set", "true"),
					func(*terraform.State) error {
						if f.secret("pulse/creds") != settingsSecretOne {
							return fmt.Errorf("creds did not reach Ledger")
						}
						return nil
					})},
		},
	})
}

func TestSettingsPinnedMemberFailsLoudly(t *testing.T) {
	f, factories := newFakeSettingsProvider(t)
	f.pinned["logging/level"] = "environment"
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{
			{Config: "resource \"ledger_settings_logging\" \"l\" {\n  level = \"verbose\"\n}\n", ExpectError: regexp.MustCompile(`(?s)value must be one of`)},
			{Config: "resource \"ledger_settings_logging\" \"l\" {\n  level = \"debug\"\n}\n", ExpectError: regexp.MustCompile(`(?s)setting_pinned.*configuration layer`)},
			{Config: "resource \"ledger_settings_logging\" \"l\" {}\n", Check: tfresource.ComposeAggregateTestCheckFunc(
				tfresource.TestCheckResourceAttr("ledger_settings_logging.l", "pinned.#", "1"),
				tfresource.TestCheckResourceAttr("ledger_settings_logging.l", "pinned.0", "level"),
				tfresource.TestCheckResourceAttr("ledger_settings_logging.l", "sources.level", "environment"),
			)},
		},
	})
}

// Creating with a pinned member set to a value other than the host's is refused by Ledger and nothing is stored.
func TestSettingsCreateWithPinnedMemberAtOtherValueStoresNothing(t *testing.T) {
	f, factories := newFakeSettingsProvider(t)
	f.pinned["logging/level"] = "environment" // the effective value is the default, info
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{
			{Config: "resource \"ledger_settings_logging\" \"l\" {\n  level = \"debug\"\n}\n", ExpectError: regexp.MustCompile(`(?s)setting_pinned.*configuration layer`)},
			{PreConfig: func() {
				if v := f.storedValue("logging", "level"); v != nil {
					t.Errorf("a pinned member was stored: %v", v)
				}
			}, Config: "resource \"ledger_settings_logging\" \"l\" {}\n", Check: tfresource.TestCheckResourceAttr("ledger_settings_logging.l", "sources.level", "environment")},
		},
	})
}

// Removing two managed members reads the group once, for the pinned set: when that read fails there is one error (the
// second member does not ask again) and nothing is written.
func TestSettingsUpdateWithTwoMembersRemovedReadsOnceAndWritesNothingWhenTheReadFails(t *testing.T) {
	f, factories := newFakeSettingsProvider(t)
	var reads, before int
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{
			{Config: "resource \"ledger_settings_mcp\" \"m\" {\n  burst = 11\n  requests_per_minute = 30\n}\n"},
			{PreConfig: func() {
				before = len(f.patches)
				// The refresh is the first read of the step, the read for the pinned set the second.
				f.getHook = func() bool { reads++; return reads == 2 }
			}, Config: "resource \"ledger_settings_mcp\" \"m\" {}\n", ExpectError: regexp.MustCompile(`(?s)Reading the .*failed`)},
			{PreConfig: func() {
				f.getHook = nil
				if reads != 2 || len(f.patches) != before {
					t.Errorf("reads = %d (want 2), patches = %v", reads, f.patches[before:])
				}
				if f.storedValue("mcp", "burst") != float64(11) || f.storedValue("mcp", "requests_per_minute") != float64(30) {
					t.Errorf("a member was written: %v", f.stored["mcp"])
				}
			}, Config: "resource \"ledger_settings_mcp\" \"m\" {}\n"},
		},
	})
}

func TestSettingsManagedThenPinnedThenRemovedSendsNoPatch(t *testing.T) {
	f, factories := newFakeSettingsProvider(t)
	var before int
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{
			{Config: "resource \"ledger_settings_logging\" \"l\" {\n  level = \"debug\"\n}\n"},
			// A configuration layer pins the member; it is then removed from the resource: no PATCH (it would be
			// refused with setting_pinned, null included), a warning, and the resource drops it from management.
			{PreConfig: func() { f.pinned["logging/level"] = "environment"; before = len(f.patches) },
				Config: "resource \"ledger_settings_logging\" \"l\" {}\n", Check: func(*terraform.State) error {
					if len(f.patches) != before {
						return fmt.Errorf("unexpected PATCH: %v", f.patches[before:])
					}
					return nil
				}},
		},
	})
}

func TestSettingsCreateSkipsPinnedMemberAlreadyAtPlan(t *testing.T) {
	f, factories := newFakeSettingsProvider(t)
	f.pinned["logging/level"] = "environment" // the effective value is the default, info
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{
			{Config: "resource \"ledger_settings_logging\" \"l\" {\n  level = \"info\"\n}\n", Check: func(*terraform.State) error {
				if len(f.patches) != 0 {
					return fmt.Errorf("unexpected PATCH: %v", f.patches)
				}
				return nil
			}},
		},
	})
}

func TestSettingsPinnedSecretRemovedFromConfigSendsNoPatch(t *testing.T) {
	f, factories := newFakeSettingsProvider(t)
	var before int
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{
			{Config: "resource \"ledger_settings_pulse\" \"p\" {\n  creds_wo         = \"c\"\n  creds_wo_version = 1\n}\n"},
			{PreConfig: func() { f.pinned["pulse/creds"] = "file"; before = len(f.patches) },
				Config: "resource \"ledger_settings_pulse\" \"p\" {}\n", Check: func(*terraform.State) error {
					if len(f.patches) != before {
						return fmt.Errorf("unexpected PATCH: %v", f.patches[before:])
					}
					return nil
				}},
		},
	})
}

func TestSettingsSensitiveWriteNeedsRootToken(t *testing.T) {
	f, factories := newFakeSettingsProvider(t)
	f.root = false
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{
			{Config: "resource \"ledger_settings_banking\" \"b\" {\n  redirect_url = \"https://ledger.example.com/callback\"\n}\n", ExpectError: regexp.MustCompile(`(?s)root_token_required.*root token of the root\s+account`)},
			// An ordinary member needs no root token.
			{Config: "resource \"ledger_settings_banking\" \"b\" {\n  stale_after = \"12h\"\n}\n"},
		},
	})
}

func TestSettingsVersionMovedByUnmanagedMemberIsRetried(t *testing.T) {
	f, factories := newFakeSettingsProvider(t)
	cfg := func(n string) string { return "resource \"ledger_settings_mcp\" \"m\" {\n  burst = " + n + "\n}\n" }
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{
			{Config: cfg("10")},
			// A person changes a member this resource does not manage between read and write: the write goes through.
			{PreConfig: func() { f.race = func() { f.stored["mcp"]["requests_per_minute"] = 5; f.version["mcp"]++ } },
				Config: cfg("11"), Check: func(*terraform.State) error {
					if f.storedValue("mcp", "burst") != float64(11) {
						return fmt.Errorf("burst = %v", f.storedValue("mcp", "burst"))
					}
					if f.storedValue("mcp", "requests_per_minute") != 5 {
						return fmt.Errorf("the person's change must stand")
					}
					return nil
				}},
			// A change to a managed member is a conflict and nothing is written.
			{PreConfig: func() { f.race = func() { f.stored["mcp"]["burst"] = 99; f.version["mcp"]++ } },
				Config: cfg("12"), ExpectError: regexp.MustCompile(`changed outside Terraform`)},
		},
	})
}

func TestSettingsListMembersAndEnums(t *testing.T) {
	_, factories := newFakeSettingsProvider(t)
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{
			{Config: "resource \"ledger_settings_oidc\" \"o\" {\n  provisioning_role = \"owner\"\n}\n", ExpectError: regexp.MustCompile(`(?s)value must be one of`)},
			{Config: "resource \"ledger_settings_oidc\" \"o\" {\n  scopes = [\"openid\", \"email\"]\n  provisioning_role = \"read-only\"\n}\n", Check: tfresource.ComposeAggregateTestCheckFunc(
				tfresource.TestCheckResourceAttr("ledger_settings_oidc.o", "scopes.#", "2"),
				tfresource.TestCheckResourceAttr("ledger_settings_oidc.o", "scopes.1", "email"),
			)},
		},
	})
}

func TestDeploymentSettingsDataSource(t *testing.T) {
	_, factories := newFakeSettingsProvider(t)
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []tfresource.TestStep{{
			Config: "data \"ledger_deployment_settings\" \"this\" {}\n",
			Check: tfresource.ComposeAggregateTestCheckFunc(
				tfresource.TestCheckResourceAttr("data.ledger_deployment_settings.this", "id", "deployment"),
				tfresource.TestCheckResourceAttr("data.ledger_deployment_settings.this", "settings.#", "6"),
				tfresource.TestCheckResourceAttr("data.ledger_deployment_settings.this", "values.database.path", "/data/ledger.db"),
				tfresource.TestCheckResourceAttr("data.ledger_deployment_settings.this", "values.http.max_body_bytes", "1048576"),
				tfresource.TestCheckResourceAttr("data.ledger_deployment_settings.this", "values.http.trusted_proxies", "[\"10.0.0.0/8\"]"),
				// A withheld secret has no value, only whether it is set.
				tfresource.TestCheckNoResourceAttr("data.ledger_deployment_settings.this", "values.kek.value"),
				tfresource.TestCheckResourceAttr("data.ledger_deployment_settings.this", "settings.4.key", "kek.value"),
				tfresource.TestCheckResourceAttr("data.ledger_deployment_settings.this", "settings.4.set", "true"),
				tfresource.TestCheckResourceAttr("data.ledger_deployment_settings.this", "settings.4.source", "environment"),
			),
		}},
	})
}

// No settings resource accepts a secret as an ordinary attribute: every secret is a write-only, sensitive pair.
func TestSettingsSchemasKeepSecretsWriteOnly(t *testing.T) {
	for _, spec := range settingsSpecs {
		r := newSettingsGroupResource(spec)()
		var resp resource.SchemaResponse
		r.Schema(context.Background(), resource.SchemaRequest{}, &resp)
		for _, s := range spec.secrets {
			if _, plain := resp.Schema.Attributes[s.name]; plain {
				t.Errorf("%s: secret %s must not be an attribute", spec.group, s.name)
			}
			wo, ok := resp.Schema.Attributes[s.name+"_wo"]
			if !ok || !wo.IsWriteOnly() || !wo.IsSensitive() {
				t.Errorf("%s: %s_wo must be write-only and sensitive", spec.group, s.name)
			}
		}
		for _, m := range spec.members {
			if a, ok := resp.Schema.Attributes[m.attr]; !ok || a.IsWriteOnly() || a.IsSensitive() {
				t.Errorf("%s: member %s must be a plain optional attribute", spec.group, m.attr)
			}
		}
		if diags := resp.Schema.ValidateImplementation(context.Background()); diags.HasError() {
			t.Errorf("%s: %v", spec.group, diags)
		}
	}
}

func TestSettingsClientSplitsTheRepresentation(t *testing.T) {
	var g client.SettingsGroup
	raw := `{"version":3,"updated_at":null,"sources":{"level":"api"},"pinned":["level"],"apply_state":{"state":"failed","code":"secret_unreadable"},"level":"debug","client_secret_set":true}`
	if err := json.Unmarshal([]byte(raw), &g); err != nil {
		t.Fatal(err)
	}
	var level string
	if ok, err := g.Member("level", &level); !ok || err != nil || level != "debug" {
		t.Fatalf("level = %q %v %v", level, ok, err)
	}
	if g.Version != 3 || g.UpdatedAt != nil || g.ApplyState.Code != "secret_unreadable" || g.Pinned[0] != "level" {
		t.Fatalf("group = %+v", g)
	}
	if _, has := g.Members["version"]; has {
		t.Fatal("version must not be a member")
	}
}
