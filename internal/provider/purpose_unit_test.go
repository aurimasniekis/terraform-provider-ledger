package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/aurimasniekis/terraform-provider-ledger/internal/client"
)

const purposeAccountID = "01JD3Y4C8V9M2Q7W5R6T0XZ920"

// fakeChoice is a stored value with its version; a nil pointer is the default.
type fakeChoice struct {
	value   string
	version int64
}

// fakePurposes holds one account's choice and the purposes' counting settings, with Ledger's version rules: a first write
// takes no version, replacing needs it (428), a stale one is 409 and a version without a stored value is 404.
type fakePurposes struct {
	mu       sync.Mutex
	choice   *fakeChoice
	counting map[string]*fakeChoice
	race     func() // runs once, before the next write is checked
	denied   bool
	writes   int
}

func (f *fakePurposes) detail() map[string]any {
	out := map[string]any{"account_id": purposeAccountID, "purpose": "day_to_day", "purpose_source": "provider", "default_purpose": "day_to_day",
		"provider_account_type": "CACC", "version": nil, "set_at": nil}
	if f.choice != nil {
		out["purpose"], out["purpose_source"], out["version"], out["set_at"] = f.choice.value, "user", f.choice.version, "2026-03-01T10:00:00Z"
	}
	return out
}

// entry is the account entry that PUT and DELETE answer with.
func (f *fakePurposes) entry() map[string]any {
	d := f.detail()
	d["id"], d["purpose_version"], d["purpose_set_at"] = d["account_id"], d["version"], d["set_at"]
	return d
}

func (f *fakePurposes) setting(purpose string) map[string]any {
	owed := client.OwedAccountPurpose(purpose)
	out := map[string]any{"purpose": purpose, "counts_toward_balance": purpose == "day_to_day", "owed": owed, "default": true, "set_at": nil, "version": nil}
	if c := f.counting[purpose]; c != nil {
		out["counts_toward_balance"], out["default"], out["version"], out["set_at"] = c.value == "true", false, c.version, "2026-03-01T10:00:00Z"
	}
	return out
}

func (f *fakePurposes) ServeHTTP(w http.ResponseWriter, r *http.Request) {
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
	p := strings.TrimPrefix(r.URL.Path, "/api/v1")
	if r.Method != http.MethodGet {
		f.writes++
		if f.race != nil {
			race := f.race
			f.race = nil
			race()
		}
		if f.denied {
			fail(403, "forbidden")
			return
		}
	}
	// check applies the version rules to a stored value; it answers the failure itself.
	check := func(cur *fakeChoice) bool {
		m := r.Header.Get("If-Match")
		switch {
		case cur == nil && (m != "" || r.Method == http.MethodDelete):
			fail(404, "not_found")
		case cur != nil && m == "":
			fail(428, "precondition_required")
		case cur != nil && m != "\""+strconv.FormatInt(cur.version, 10)+"\"":
			fail(409, client.CodeVersionConflict)
		default:
			return true
		}
		return false
	}
	switch {
	case p == "/bank-account-purposes":
		var items []any
		for _, n := range client.AccountPurposes {
			items = append(items, f.setting(n))
		}
		send(200, map[string]any{"items": items})
	case strings.HasPrefix(p, "/bank-account-purposes/"):
		name := strings.TrimPrefix(p, "/bank-account-purposes/")
		cur := f.counting[name]
		if !check(cur) {
			return
		}
		if r.Method == http.MethodDelete {
			delete(f.counting, name)
		} else {
			var body struct {
				Counts bool `json:"counts_toward_balance"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			v := strconv.FormatBool(body.Counts)
			switch {
			case cur == nil && body.Counts == (name == "day_to_day"):
			case cur == nil:
				f.counting[name] = &fakeChoice{v, 1}
			case cur.value != v:
				f.counting[name] = &fakeChoice{v, cur.version + 1}
			}
		}
		send(200, f.setting(name))
	case p == "/bank-accounts/"+purposeAccountID+"/purpose":
		if r.Method == http.MethodGet {
			send(200, f.detail())
			return
		}
		if !check(f.choice) {
			return
		}
		if r.Method == http.MethodDelete {
			f.choice = nil
		} else {
			var body struct{ Purpose string }
			_ = json.NewDecoder(r.Body).Decode(&body)
			switch {
			case f.choice == nil:
				f.choice = &fakeChoice{body.Purpose, 1}
			case f.choice.value != body.Purpose:
				f.choice = &fakeChoice{body.Purpose, f.choice.version + 1}
			}
		}
		send(200, f.entry())
	default:
		fail(404, "not_found")
	}
}

type purposeHarness struct {
	t      *testing.T
	f      *fakePurposes
	r      resource.Resource
	schema resource.SchemaResponse
}

func newPurposeHarness(t *testing.T, mk func(*client.Client) resource.Resource) *purposeHarness {
	t.Helper()
	f := &fakePurposes{counting: map[string]*fakeChoice{}}
	srv := httptest.NewServer(withAPIDocument(f))
	t.Cleanup(srv.Close)
	c, err := client.New(client.Config{Endpoint: srv.URL, Token: "unit-token"})
	if err != nil {
		t.Fatal(err)
	}
	h := &purposeHarness{t: t, f: f, r: mk(c)}
	h.r.Schema(context.Background(), resource.SchemaRequest{}, &h.schema)
	return h
}

func (h *purposeHarness) state(m any) tfsdk.State {
	st := tfsdk.State{Schema: h.schema.Schema, Raw: tftypes.NewValue(h.schema.Schema.Type().TerraformType(context.Background()), nil)}
	if m != nil {
		if diags := st.Set(context.Background(), m); diags.HasError() {
			h.t.Fatal(diags)
		}
	}
	return st
}

func (h *purposeHarness) plan(m any) tfsdk.Plan {
	return tfsdk.Plan{Schema: h.schema.Schema, Raw: h.state(m).Raw}
}

func (h *purposeHarness) create(m any) resource.CreateResponse {
	resp := resource.CreateResponse{State: h.state(nil)}
	h.r.Create(context.Background(), resource.CreateRequest{Plan: h.plan(m)}, &resp)
	return resp
}

func (h *purposeHarness) read(m any) resource.ReadResponse {
	resp := resource.ReadResponse{State: h.state(m)}
	h.r.Read(context.Background(), resource.ReadRequest{State: h.state(m)}, &resp)
	return resp
}

func (h *purposeHarness) update(old, m any) resource.UpdateResponse {
	resp := resource.UpdateResponse{State: h.state(old)}
	h.r.Update(context.Background(), resource.UpdateRequest{Plan: h.plan(m), State: h.state(old)}, &resp)
	return resp
}

func (h *purposeHarness) destroy(old any) resource.DeleteResponse {
	resp := resource.DeleteResponse{State: h.state(old)}
	h.r.Delete(context.Background(), resource.DeleteRequest{State: h.state(old)}, &resp)
	return resp
}

func (h *purposeHarness) importID(id string) resource.ImportStateResponse {
	resp := resource.ImportStateResponse{State: h.state(nil)}
	h.r.(resource.ResourceWithImportState).ImportState(context.Background(), resource.ImportStateRequest{ID: id}, &resp)
	return resp
}

func wantPurpose(purpose string) accountPurposeModel {
	return accountPurposeModel{ID: types.StringUnknown(), AccountID: types.StringValue(purposeAccountID), Purpose: types.StringValue(purpose),
		PurposeSource: types.StringUnknown(), DefaultPurpose: types.StringUnknown(), ProviderAccountType: types.StringUnknown(),
		Version: types.Int64Unknown(), SetAt: types.StringUnknown()}
}

func wantCounting(purpose string, counts bool) purposeCountingModel {
	return purposeCountingModel{ID: types.StringUnknown(), Purpose: types.StringValue(purpose), CountsTowardBalance: types.BoolValue(counts),
		Owed: types.BoolUnknown(), IsDefault: types.BoolUnknown(), Version: types.Int64Unknown(), SetAt: types.StringUnknown()}
}

func stateOf[T any](t *testing.T, st tfsdk.State) T {
	t.Helper()
	var m T
	if diags := st.Get(context.Background(), &m); diags.HasError() {
		t.Fatal(diags)
	}
	return m
}

func wantDiag(t *testing.T, got, want string) {
	t.Helper()
	if !strings.Contains(got, want) {
		t.Fatalf("want an error containing %q, got %q", want, got)
	}
}

func newAccountPurposeHarness(t *testing.T) *purposeHarness {
	return newPurposeHarness(t, func(c *client.Client) resource.Resource { return &accountPurposeResource{client: c} })
}

func newCountingHarness(t *testing.T) *purposeHarness {
	return newPurposeHarness(t, func(c *client.Client) resource.Resource { return &purposeCountingResource{client: c} })
}

func TestAccountPurposeLifecycle(t *testing.T) {
	h := newAccountPurposeHarness(t)
	// Creating takes over a choice made in the UI.
	h.f.choice = &fakeChoice{"other", 3}
	created := h.create(wantPurpose("savings"))
	if created.Diagnostics.HasError() {
		t.Fatal(created.Diagnostics)
	}
	st := stateOf[accountPurposeModel](t, created.State)
	if st.ID.ValueString() != purposeAccountID || st.Purpose.ValueString() != "savings" || st.PurposeSource.ValueString() != "user" ||
		st.DefaultPurpose.ValueString() != "day_to_day" || st.ProviderAccountType.ValueString() != "CACC" || st.Version.ValueInt64() != 4 {
		t.Fatalf("state = %+v", st)
	}
	updated := h.update(st, wantPurpose("loan"))
	if updated.Diagnostics.HasError() || h.f.choice.value != "loan" {
		t.Fatal(updated.Diagnostics, h.f.choice)
	}
	st = stateOf[accountPurposeModel](t, updated.State)
	// A choice changed elsewhere is drift.
	h.f.choice = &fakeChoice{"investment", 9}
	read := h.read(st)
	if got := stateOf[accountPurposeModel](t, read.State); got.Purpose.ValueString() != "investment" || got.Version.ValueInt64() != 9 {
		t.Fatalf("read = %+v", got)
	}
	// A choice removed elsewhere leaves nothing to manage.
	h.f.choice = nil
	if read = h.read(st); !read.State.Raw.IsNull() {
		t.Fatalf("a reset choice stayed in state: %v", read.State.Raw)
	}
	writes := h.f.writes
	if d := h.destroy(st).Diagnostics; d.HasError() || h.f.writes != writes {
		t.Fatal("destroying without a choice must write nothing", d)
	}
	h.f.choice = &fakeChoice{"loan", 5}
	if d := h.destroy(st).Diagnostics; d.HasError() || h.f.choice != nil {
		t.Fatal("destroy left the choice", d)
	}
}

func TestAccountPurposeUpdateDoesNotOverwriteAnOutOfBandChange(t *testing.T) {
	h := newAccountPurposeHarness(t)
	st := stateOf[accountPurposeModel](t, h.create(wantPurpose("savings")).State)
	h.f.race = func() { h.f.choice = &fakeChoice{"other", 2} }
	wantDiag(t, errText(h.update(st, wantPurpose("loan")).Diagnostics), "changed outside Terraform")
	if h.f.choice.value != "other" {
		t.Fatalf("choice = %+v", h.f.choice)
	}
	h.f.choice = &fakeChoice{"savings", 2}
	h.f.race = func() { h.f.choice = nil }
	wantDiag(t, errText(h.update(st, wantPurpose("loan")).Diagnostics), "changed outside Terraform")
	if h.f.choice != nil {
		t.Fatalf("choice = %+v", h.f.choice)
	}
	// The same purpose under a newer version is written over.
	h.f.choice = &fakeChoice{"savings", 7}
	if d := h.update(st, wantPurpose("loan")).Diagnostics; d.HasError() || h.f.choice.value != "loan" {
		t.Fatal(d, h.f.choice)
	}
}

func TestAccountPurposeImportAndRefusals(t *testing.T) {
	h := newAccountPurposeHarness(t)
	wantDiag(t, errText(h.importID(purposeAccountID).Diagnostics), "has no purpose choice")
	wantDiag(t, errText(h.importID("nonsense").Diagnostics), "26-character")
	wantDiag(t, errText(h.importID("01JD3Y4C8V9M2Q7W5R6T0XZ099").Diagnostics), "No such bank account")
	h.f.choice = &fakeChoice{"savings", 2}
	imp := h.importID(purposeAccountID)
	if got := stateOf[accountPurposeModel](t, imp.State); got.Purpose.ValueString() != "savings" || got.AccountID.ValueString() != purposeAccountID {
		t.Fatalf("imported %+v (%v)", got, imp.Diagnostics)
	}
	h.f.denied = true
	wantDiag(t, errText(h.create(wantPurpose("loan")).Diagnostics), "connections:write grant")
}

func TestPurposeCountingLifecycle(t *testing.T) {
	h := newCountingHarness(t)
	// The default value is not stored.
	st := stateOf[purposeCountingModel](t, h.create(wantCounting("savings", false)).State)
	if !st.IsDefault.ValueBool() || !st.Version.IsNull() || !st.SetAt.IsNull() || h.f.counting["savings"] != nil {
		t.Fatalf("state = %+v", st)
	}
	updated := h.update(st, wantCounting("savings", true))
	if updated.Diagnostics.HasError() {
		t.Fatal(updated.Diagnostics)
	}
	st = stateOf[purposeCountingModel](t, updated.State)
	if !st.CountsTowardBalance.ValueBool() || st.IsDefault.ValueBool() || st.Version.ValueInt64() != 1 || st.Owed.ValueBool() {
		t.Fatalf("state = %+v", st)
	}
	// A reset made elsewhere is drift, not a removal.
	delete(h.f.counting, "savings")
	if got := stateOf[purposeCountingModel](t, h.read(st).State); got.CountsTowardBalance.ValueBool() || !got.IsDefault.ValueBool() {
		t.Fatalf("read = %+v", got)
	}
	writes := h.f.writes
	if d := h.destroy(st).Diagnostics; d.HasError() || h.f.writes != writes {
		t.Fatal("destroying a default setting must write nothing", d)
	}
	h.f.counting["savings"] = &fakeChoice{"true", 4}
	if d := h.destroy(st).Diagnostics; d.HasError() || h.f.counting["savings"] != nil {
		t.Fatal("destroy left the setting", d)
	}
}

func TestPurposeCountingUpdateDoesNotOverwriteAnOutOfBandChange(t *testing.T) {
	h := newCountingHarness(t)
	st := stateOf[purposeCountingModel](t, h.create(wantCounting("savings", true)).State)
	h.f.race = func() { h.f.counting["savings"] = &fakeChoice{"false", 2} }
	wantDiag(t, errText(h.update(st, wantCounting("savings", true)).Diagnostics), "changed outside Terraform")
	// The same value under a newer version is written over.
	h.f.counting["savings"] = &fakeChoice{"true", 6}
	if d := h.update(st, wantCounting("savings", false)).Diagnostics; d.HasError() || h.f.counting["savings"].value != "false" {
		t.Fatal(d)
	}
	h.f.denied = true
	wantDiag(t, errText(h.create(wantCounting("other", true)).Diagnostics), "settings:write grant")
}

func TestPurposeCountingImportAndValidation(t *testing.T) {
	h := newCountingHarness(t)
	wantDiag(t, errText(h.importID("checking").Diagnostics), "day_to_day, savings")
	imp := h.importID("savings")
	if got := stateOf[purposeCountingModel](t, h.read(stateOf[purposeCountingModel](t, imp.State)).State); got.Purpose.ValueString() != "savings" || !got.IsDefault.ValueBool() {
		t.Fatalf("imported %+v (%v)", got, imp.Diagnostics)
	}
	for _, c := range []struct {
		purpose string
		counts  bool
		refused bool
	}{{"credit_card", true, true}, {"loan", true, true}, {"loan", false, false}, {"savings", true, false}} {
		m := wantCounting(c.purpose, c.counts)
		resp := resource.ValidateConfigResponse{}
		h.r.(resource.ResourceWithValidateConfig).ValidateConfig(context.Background(),
			resource.ValidateConfigRequest{Config: tfsdk.Config{Schema: h.schema.Schema, Raw: h.state(m).Raw}}, &resp)
		if resp.Diagnostics.HasError() != c.refused {
			t.Errorf("%s counts=%t: diagnostics %v", c.purpose, c.counts, resp.Diagnostics)
		}
	}
}

func TestAccountPurposesDataSource(t *testing.T) {
	f := &fakePurposes{counting: map[string]*fakeChoice{"savings": {"true", 2}}}
	srv := httptest.NewServer(withAPIDocument(f))
	t.Cleanup(srv.Close)
	c, err := client.New(client.Config{Endpoint: srv.URL, Token: "unit-token"})
	if err != nil {
		t.Fatal(err)
	}
	d := &accountPurposesDataSource{client: c}
	var s datasource.SchemaResponse
	d.Schema(context.Background(), datasource.SchemaRequest{}, &s)
	resp := datasource.ReadResponse{State: tfsdk.State{Schema: s.Schema, Raw: tftypes.NewValue(s.Schema.Type().TerraformType(context.Background()), nil)}}
	d.Read(context.Background(), datasource.ReadRequest{}, &resp)
	got := stateOf[accountPurposesModel](t, resp.State)
	if len(got.Items) != len(client.AccountPurposes) || got.Items[1].Purpose.ValueString() != "savings" || !got.Items[1].CountsTowardBalance.ValueBool() ||
		got.Items[1].Version.ValueInt64() != 2 || !got.Items[0].IsDefault.ValueBool() {
		t.Fatalf("items = %+v (%v)", got.Items, resp.Diagnostics)
	}
}
