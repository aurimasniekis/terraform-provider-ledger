package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/aurimasniekis/terraform-provider-ledger/internal/client"
)

// The settings group resources (ADR-0016) share one implementation: a group is a table of members (settings_specs.go)
// and the resource is generic over it. A resource manages only the members written in its configuration: a member that
// is not written is left alone (to configuration or the default) and its effective value is not stored in state.

type settingsKind int

const (
	skString   settingsKind = iota
	skText                  // multi-line text compared without leading and trailing white space (PEM)
	skDuration              // a duration with a unit; "6h" and "6h0m0s" are the same value
	skBool
	skInt
	skList // a list of strings; order is kept
	// skDecimal is a string that holds an exact decimal; "0.5" and "0.50" are the same value.
	skDecimal
)

// settingsMember is one setting of a group. attr is the Terraform attribute name, key the member's name in the API.
type settingsMember struct {
	attr      string
	key       string
	kind      settingsKind
	oneOf     []string
	desc      string
	sensitive bool // a write needs the root token (API token) or a recent sign-in (session): ADR-0066 point 19
	// noPadding refuses a list entry with leading or trailing white space, as Ledger does (ADR-0017 point 9).
	noPadding bool
	// pattern, when set, is a plan-time check of a string member that mirrors Ledger's own validation; patternMsg says
	// what is expected.
	pattern    *regexp.Regexp
	patternMsg string
}

// settingsSecret is a write-only secret member. Terraform gets <name>_wo, <name>_wo_version and the read-only
// <name>_set, <name>_set_at, <name>_source and <name>_state. The value is never in plan or state.
type settingsSecret struct {
	name string
	desc string
}

type settingsSpec struct {
	group      string
	desc       string
	grant      string // settings or integrations
	members    []settingsMember
	secrets    []settingsSecret
	reclassify bool // the reporting group: reclassify confirms a change of the reporting zone
	// object is set for the decision providers and tasks (ADR-0017): decision_provider or decision_task. They are
	// settings-shaped objects with one instance per name, so the resource has a required name and the type name is
	// ledger_<object>. group is then the object's name for messages.
	object string
	names  []string // the fixed set of instance names of an object
	// groupPrefix is set for an object that is a settings group per name, at /settings/<prefix><name> (the alert
	// kinds): its members are not all sensitive and it is documented as a settings group.
	groupPrefix string
	// validate, when set, refuses at plan time a member that does not go with the name.
	validate func(name string, written map[string]bool, diags *diag.Diagnostics)
	// newer marks a group that a Ledger up to 0.1.7 does not have.
	newer bool
	// effective adds the read-only effective_fields and effective_fields_by_route that Ledger computes for a decision
	// task on every read (go-ledger S8f, ADR-0017 point 9).
	effective bool
}

// effectiveRoute is one entry of effective_fields_by_route.
var effectiveRouteType = types.ObjectType{AttrTypes: map[string]attr.Type{"route": types.StringType, "fields": types.ListType{ElemType: types.StringType}}}

const (
	effectiveFieldsDoc = "Read-only. The exact fields that would be sent on the task's main route, which is what Ledger sends: the explicit `fields` or the provider's defaults for the task, without duplicates. Computed by Ledger on every read, never stored; empty when no fields are set and no provider is chosen."
	effectiveRoutesDoc = "Read-only. The fields each route would send, as Ledger shapes it: the main route first, then each fallback in order (a fallback sends its provider's defaults for the task). Each entry has `route` (`provider:model`) and `fields`. Empty when no provider is chosen."
)

// noPaddingValidator mirrors Ledger's refusal of a fields entry with leading or trailing white space.
type noPaddingValidator struct{}

func (noPaddingValidator) Description(context.Context) string {
	return "must not have leading or trailing whitespace"
}
func (v noPaddingValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}
func (noPaddingValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if s := req.ConfigValue.ValueString(); strings.TrimSpace(s) != s {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid entry", fmt.Sprintf("The entry %q must not have leading or trailing whitespace.", s))
	}
}

// setEffective writes effective_fields and effective_fields_by_route of a decision task from Ledger's answer. A Ledger
// that does not serve them (older than go-ledger S8f) leaves them null.
func setEffective(g client.SettingsGroup, set func(string, attr.Value)) {
	fields, routes := types.ListNull(types.StringType), types.ListNull(effectiveRouteType)
	var f []string
	if ok, err := g.Member("effective_fields", &f); ok && err == nil {
		fields = stringList(f)
	}
	var br []struct {
		Route  string   `json:"route"`
		Fields []string `json:"fields"`
	}
	if ok, err := g.Member("effective_fields_by_route", &br); ok && err == nil {
		vals := make([]attr.Value, len(br))
		for i, e := range br {
			vals[i] = types.ObjectValueMust(effectiveRouteType.AttrTypes, map[string]attr.Value{"route": types.StringValue(e.Route), "fields": stringList(e.Fields)})
		}
		routes = types.ListValueMust(effectiveRouteType, vals)
	}
	set("effective_fields", fields)
	set("effective_fields_by_route", routes)
}

func stringList(in []string) types.List {
	vals := make([]attr.Value, len(in))
	for i, s := range in {
		vals[i] = types.StringValue(s)
	}
	return types.ListValueMust(types.StringType, vals)
}

// instance names the group or object the resource manages: the group itself, or the name written in the plan.
func (r *settingsGroupResource) instance(ctx context.Context, g settingsGetter, diags *diag.Diagnostics) string {
	if r.spec.object == "" {
		return r.spec.group
	}
	var n types.String
	diags.Append(g.GetAttribute(ctx, path.Root("name"), &n)...)
	return n.ValueString()
}

func (r *settingsGroupResource) what(name string) string {
	if r.spec.object == "" {
		return name + " settings"
	}
	return strings.ReplaceAll(r.spec.object, "_", " ") + " " + name
}

func (r *settingsGroupResource) get(ctx context.Context, name string) (client.SettingsGroup, error) {
	if r.spec.groupPrefix != "" {
		return r.client.GetSettingsGroup(ctx, r.spec.groupPrefix+name)
	}
	if r.spec.object != "" {
		return r.client.GetDecisionObject(ctx, r.spec.object, name)
	}
	return r.client.GetSettingsGroup(ctx, name)
}

func (r *settingsGroupResource) update(ctx context.Context, name string, version int64, patch map[string]any) (client.SettingsGroup, error) {
	if r.spec.groupPrefix != "" {
		return r.client.UpdateSettingsGroup(ctx, r.spec.groupPrefix+name, version, patch)
	}
	if r.spec.object != "" {
		return r.client.UpdateDecisionObject(ctx, r.spec.object, name, version, patch)
	}
	return r.client.UpdateSettingsGroup(ctx, name, version, patch)
}

func (r *settingsGroupResource) reset(ctx context.Context, name string, version int64, reclassify bool) (client.SettingsGroup, error) {
	if r.spec.groupPrefix != "" {
		return r.client.ResetSettingsGroup(ctx, r.spec.groupPrefix+name, version, reclassify)
	}
	if r.spec.object != "" {
		return r.client.ResetDecisionObject(ctx, r.spec.object, name, version)
	}
	return r.client.ResetSettingsGroup(ctx, name, version, reclassify)
}

type settingsGroupResource struct {
	spec   settingsSpec
	client *client.Client
	// forData is set when the value is used to fill a data source: the write-only attributes do not exist there.
	forData bool
}

var (
	_ resource.Resource                = (*settingsGroupResource)(nil)
	_ resource.ResourceWithConfigure   = (*settingsGroupResource)(nil)
	_ resource.ResourceWithImportState = (*settingsGroupResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*settingsGroupResource)(nil)

	_ resource.ResourceWithValidateConfig = (*settingsGroupResource)(nil)
)

// ValidateConfig runs the spec's own check of which members go with which name.
func (r *settingsGroupResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	if r.spec.validate == nil {
		return
	}
	var name types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("name"), &name)...)
	if !known(name) {
		return
	}
	written := map[string]bool{}
	for _, m := range r.spec.members {
		v, diags := getMember(ctx, req.Config, m)
		resp.Diagnostics.Append(diags...)
		written[m.attr] = v != nil && !v.IsNull()
	}
	r.spec.validate(name.ValueString(), written, &resp.Diagnostics)
}

func newSettingsGroupResource(spec settingsSpec) func() resource.Resource {
	return func() resource.Resource { return &settingsGroupResource{spec: spec} }
}

func (r *settingsGroupResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	if r.spec.object != "" {
		resp.TypeName = req.ProviderTypeName + "_" + r.spec.object
		return
	}
	resp.TypeName = req.ProviderTypeName + "_settings_" + r.spec.group
}

func (r *settingsGroupResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

// durationValidator accepts what Ledger accepts for a duration: a number with a unit, such as 30s or 6h.
type durationValidator struct{}

func (durationValidator) Description(context.Context) string {
	return "a duration with a unit, such as 30s or 6h"
}
func (v durationValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}
func (durationValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if _, err := time.ParseDuration(req.ConfigValue.ValueString()); err != nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid duration", "Write a duration with a unit, such as 30s, 15m or 6h.")
	}
}

func (r *settingsGroupResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attrs := map[string]schema.Attribute{
		"id": schema.StringAttribute{Computed: true, MarkdownDescription: "The group name, `" + r.spec.group + "`.",
			PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
		"version":          schema.Int64Attribute{Computed: true, MarkdownDescription: "The version of the group. Every stored change raises it; a change is sent against the version Terraform last read."},
		"updated_at":       schema.StringAttribute{Computed: true, MarkdownDescription: "When the group was last written (RFC 3339, UTC), or null while nothing is stored."},
		"sources":          schema.MapAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "For every member, where its effective value comes from: `default`, `api` (stored through the Management API, as this resource does), `captured` (the reporting zone captured at the first start), or the configuration layer that pins it (`flag`, `environment`, `dotenv`, `yaml`, `file`)."},
		"pinned":           schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "The members that a configuration layer sets. Ledger refuses to write them (`setting_pinned`)."},
		"apply_state":      schema.StringAttribute{Computed: true, MarkdownDescription: "Whether Ledger's component for this group runs with the stored values: `applied`, `failed` (the write is stored but the component could not be rebuilt; see `apply_state_code`) or `restart_required` (stored and valid, but applied only at the next start of Ledger)."},
		"apply_state_code": schema.StringAttribute{Computed: true, MarkdownDescription: "A stable error code when `apply_state` is `failed` (for example `secret_unreadable`), else null. Never a value."},
		"apply_state_at":   schema.StringAttribute{Computed: true, MarkdownDescription: "When `apply_state` was last set, or null."},
	}
	if r.spec.object != "" {
		attrs["id"] = schema.StringAttribute{Computed: true, MarkdownDescription: "The name of the object, the same as `name`.",
			PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}}
		attrs["name"] = schema.StringAttribute{Required: true,
			MarkdownDescription: "Which one: " + codeList(r.spec.names) + ". The set is fixed by Ledger; a change replaces the resource.",
			Validators:          []validator.String{stringvalidator.OneOf(r.spec.names...)},
			PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()}}
	}
	for _, m := range r.spec.members {
		attrs[m.attr] = memberAttribute(m)
	}
	if r.spec.effective {
		attrs["effective_fields"] = schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: effectiveFieldsDoc}
		attrs["effective_fields_by_route"] = schema.ListAttribute{Computed: true, ElementType: effectiveRouteType, MarkdownDescription: effectiveRoutesDoc}
	}
	for _, s := range r.spec.secrets {
		attrs[s.name+"_wo"] = schema.StringAttribute{Optional: true, WriteOnly: true, Sensitive: true,
			MarkdownDescription: s.desc + " **Write-only**: read from the configuration when it is sent, never stored in the plan or the state (needs Terraform 1.11 or later), and never returned by Ledger. " +
				"Supply it from an ephemeral source, not a literal checked into version control. A change to this value alone does nothing: raise `" + s.name + "_wo_version`. " +
				"When `" + s.name + "_wo_version` is set and this value is not, the stored secret is **cleared**."}
		attrs[s.name+"_wo_version"] = schema.Int64Attribute{Optional: true,
			MarkdownDescription: "A number you raise to send `" + s.name + "_wo` again (or to clear the secret, by omitting the value). Terraform stores it (it is not secret). " +
				"Without it the secret is sent when the resource is created and never again. Removing both `" + s.name + "_wo` and this attribute **clears** the stored secret (unless a configuration layer of Ledger pins it: then it is only dropped from management)."}
		attrs[s.name+"_set"] = schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether `" + s.name + "` has a value, from any source. The value itself is never shown."}
		attrs[s.name+"_set_at"] = schema.StringAttribute{Computed: true, MarkdownDescription: "When the value stored through the API was written; null for a configured value or none."}
		attrs[s.name+"_source"] = schema.StringAttribute{Computed: true, MarkdownDescription: "Where the value comes from: `api`, `environment`, `dotenv` or `file`; null when none is set. A configured value (not `api`) pins the secret and Ledger refuses to write it."}
		attrs[s.name+"_state"] = schema.StringAttribute{Computed: true, MarkdownDescription: "`ok`, or `unreadable` when the stored value does not open with Ledger's key-encryption key (write it again by raising `" + s.name + "_wo_version`); null when none is set."}
	}
	if r.spec.reclassify {
		attrs["reclassify"] = schema.BoolAttribute{Optional: true,
			MarkdownDescription: "Confirms that changing or removing `timezone` reclassifies due dates and monthly views (without it Ledger refuses with `reclassification_required`). " +
				"Stored in the state, so that destroying the resource can confirm the reset too. Set it to `true` in the same apply that changes `timezone` and when destroying a resource whose stored zone differs from the captured one."}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: r.spec.desc + "\n\n" + settingsCommonDoc(r.spec),
		Attributes:          attrs,
	}
}

func codeList(names []string) string {
	q := make([]string, len(names))
	for i, n := range names {
		q[i] = "`" + n + "`"
	}
	return strings.Join(q, ", ")
}

func settingsCommonDoc(s settingsSpec) string {
	if s.object != "" && s.groupPrefix == "" {
		return decisionCommonDoc(s)
	}
	var b strings.Builder
	if s.groupPrefix != "" {
		b.WriteString("**One resource per name, one per Ledger.** The set of names is fixed by Ledger and each group always exists, so creating this resource adopts it: it reads it and writes only the members written here. ")
	} else {
		b.WriteString("**One resource per group, one per Ledger.** Ledger's settings groups always exist, so creating this resource adopts the group: it reads it and writes only the members written here. ")
	}
	b.WriteString("A member that is not written is not managed: it keeps whatever Ledger's configuration or default gives it, and a value stored for it outside Terraform is left alone. ")
	b.WriteString("**Destroying the resource resets the whole group** (every stored member that no configuration layer pins, and the stored secrets) to configuration or the defaults, including members this resource did not manage.\n\n")
	b.WriteString("A member that Ledger's configuration (flags, environment, `.env` or YAML) sets is *pinned*: it takes precedence over the API, Ledger refuses to write it (`setting_pinned`), and the plan shows the difference until the member is removed here or from the configuration. See `sources` and `pinned`.\n\n")
	needs := "`settings:read` and `settings:write`"
	if s.grant == "integrations" {
		needs = "`integrations:read` and `integrations:write` (administrator-only)"
	}
	b.WriteString("Needs an API token with the " + needs + " grants. Members marked *sensitive* (those that send data out, change sign-in or are secrets) need **the root token of the root account**; any other token is refused with `root_token_required`.\n\n")
	if s.newer {
		b.WriteString(newerLedgerNote + "\n\n")
	}
	if s.groupPrefix != "" {
		b.WriteString("Import with the name: `terraform import ledger_" + s.object + ".example " + s.names[0] + "`. Import adopts every member stored through the API (source `api`).")
		return b.String()
	}
	b.WriteString("Import with the group name: `terraform import ledger_settings_" + s.group + ".example " + s.group + "`. Import adopts every member stored through the API (source `api`).")
	return b.String()
}

func memberAttribute(m settingsMember) schema.Attribute {
	desc := m.desc + " Configuration key `" + m.key + "` of the group."
	if m.sensitive {
		desc += " *Sensitive write*: needs the root token of the root account (API token)."
	}
	if m.kind == skDuration {
		desc += " A duration with a unit, such as `30s` or `6h`."
	}
	switch m.kind {
	case skBool:
		return schema.BoolAttribute{Optional: true, MarkdownDescription: desc}
	case skInt:
		return schema.Int64Attribute{Optional: true, MarkdownDescription: desc}
	case skList:
		l := schema.ListAttribute{Optional: true, ElementType: types.StringType, MarkdownDescription: desc}
		if m.noPadding {
			l.Validators = []validator.List{listvalidator.ValueStringsAre(noPaddingValidator{})}
		}
		return l
	}
	a := schema.StringAttribute{Optional: true, MarkdownDescription: desc}
	if len(m.oneOf) > 0 {
		a.Validators = []validator.String{stringvalidator.OneOf(m.oneOf...)}
	}
	if m.kind == skDuration {
		a.Validators = []validator.String{durationValidator{}}
	}
	if m.pattern != nil {
		a.Validators = append(a.Validators, stringvalidator.RegexMatches(m.pattern, m.patternMsg))
	}
	return a
}

// ---- values ----

type settingsGetter interface {
	GetAttribute(ctx context.Context, p path.Path, target any) diag.Diagnostics
}

func settingsNull(m settingsMember) attr.Value {
	switch m.kind {
	case skBool:
		return types.BoolNull()
	case skInt:
		return types.Int64Null()
	case skList:
		return types.ListNull(types.StringType)
	}
	return types.StringNull()
}

func getMember(ctx context.Context, g settingsGetter, m settingsMember) (attr.Value, diag.Diagnostics) {
	var diags diag.Diagnostics
	p := path.Root(m.attr)
	switch m.kind {
	case skBool:
		var v types.Bool
		diags.Append(g.GetAttribute(ctx, p, &v)...)
		return v, diags
	case skInt:
		var v types.Int64
		diags.Append(g.GetAttribute(ctx, p, &v)...)
		return v, diags
	case skList:
		var v types.List
		diags.Append(g.GetAttribute(ctx, p, &v)...)
		return v, diags
	}
	var v types.String
	diags.Append(g.GetAttribute(ctx, p, &v)...)
	return v, diags
}

// toAPI is the JSON value of a configured member.
func toAPI(v attr.Value) any {
	switch x := v.(type) {
	case types.String:
		return x.ValueString()
	case types.Bool:
		return x.ValueBool()
	case types.Int64:
		return x.ValueInt64()
	case types.List:
		out := []string{}
		for _, e := range x.Elements() {
			if s, ok := e.(types.String); ok {
				out = append(out, s.ValueString())
			}
		}
		return out
	}
	return nil
}

// fromAPI converts the member Ledger returned into the attribute's value. When prior holds a value that means the same
// thing (a duration written another way, a PEM with other trailing white space), prior is kept so the state matches
// the configuration.
func fromAPI(raw json.RawMessage, m settingsMember, prior attr.Value) (attr.Value, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return settingsNull(m), nil
	}
	bad := fmt.Errorf("the answer for %s is in a form this provider does not expect", m.key)
	switch m.kind {
	case skBool:
		var b bool
		if json.Unmarshal(raw, &b) != nil {
			return nil, bad
		}
		return types.BoolValue(b), nil
	case skInt:
		var n int64
		if json.Unmarshal(raw, &n) != nil {
			return nil, bad
		}
		return types.Int64Value(n), nil
	case skList:
		var l []string
		if json.Unmarshal(raw, &l) != nil {
			return nil, bad
		}
		elems := make([]attr.Value, len(l))
		for i, s := range l {
			elems[i] = types.StringValue(s)
		}
		return types.ListValueMust(types.StringType, elems), nil
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return nil, bad
	}
	if p, ok := prior.(types.String); ok && !p.IsNull() && !p.IsUnknown() && sameText(m.kind, p.ValueString(), s) {
		return p, nil
	}
	return types.StringValue(s), nil
}

func sameText(kind settingsKind, a, b string) bool {
	switch kind {
	case skDuration:
		da, ea := time.ParseDuration(a)
		db, eb := time.ParseDuration(b)
		return ea == nil && eb == nil && da == db
	case skText:
		return strings.TrimSpace(a) == strings.TrimSpace(b)
	case skDecimal:
		return sameDecimal(a, b)
	}
	return a == b
}

// sameDecimal compares two exact decimal strings as numbers, without a float.
func sameDecimal(a, b string) bool {
	x, okx := new(big.Rat).SetString(a)
	y, oky := new(big.Rat).SetString(b)
	return a == b || (okx && oky && x.Cmp(y) == 0)
}

func presentValue(v attr.Value) bool { return v != nil && !v.IsNull() && !v.IsUnknown() }

func equalValues(m settingsMember, a, b attr.Value) bool {
	if !presentValue(a) || !presentValue(b) {
		return !presentValue(a) && !presentValue(b)
	}
	if as, ok := a.(types.String); ok {
		if bs, ok := b.(types.String); ok {
			return sameText(m.kind, as.ValueString(), bs.ValueString())
		}
	}
	return a.Equal(b)
}

// ---- state ----

// memberValues holds the managed members by attribute name; a member that is not managed is absent or null.
type memberValues map[string]attr.Value

// applyGroup writes the group's read-only members, the secret companions and the managed members into st.
func (r *settingsGroupResource) applyGroup(ctx context.Context, st *tfsdk.State, name string, g client.SettingsGroup, managed memberValues, diags *diag.Diagnostics) {
	set := func(name string, v attr.Value) {
		diags.Append(st.SetAttribute(ctx, path.Root(name), v)...)
	}
	known := map[string]string{}
	for _, m := range r.spec.members {
		known[m.key] = m.attr
	}
	for _, s := range r.spec.secrets {
		known[s.name] = s.name
	}
	attrName := func(k string) string {
		if a, ok := known[k]; ok {
			return a
		}
		return k
	}
	set("id", types.StringValue(name))
	if r.spec.object != "" {
		set("name", types.StringValue(name))
	}
	set("version", types.Int64Value(g.Version))
	set("updated_at", strOrNull(g.UpdatedAt))
	sources := map[string]attr.Value{}
	for k, v := range g.Sources {
		sources[attrName(k)] = types.StringValue(v)
	}
	set("sources", types.MapValueMust(types.StringType, sources))
	pinned := make([]string, 0, len(g.Pinned))
	for _, k := range g.Pinned {
		pinned = append(pinned, attrName(k))
	}
	sort.Strings(pinned)
	pv := make([]attr.Value, len(pinned))
	for i, s := range pinned {
		pv[i] = types.StringValue(s)
	}
	set("pinned", types.ListValueMust(types.StringType, pv))
	set("apply_state", types.StringValue(g.ApplyState.State))
	code := types.StringNull()
	if g.ApplyState.Code != "" {
		code = types.StringValue(g.ApplyState.Code)
	}
	set("apply_state_code", code)
	set("apply_state_at", strOrNull(g.ApplyState.At))
	if r.spec.effective {
		setEffective(g, set)
	}
	for _, m := range r.spec.members {
		v, ok := managed[m.attr]
		if !ok || v == nil {
			v = settingsNull(m)
		}
		set(m.attr, v)
	}
	for _, s := range r.spec.secrets {
		var isSet bool
		var setAt, source, state *string
		_, _ = g.Member(s.name+"_set", &isSet)
		_, _ = g.Member(s.name+"_set_at", &setAt)
		_, _ = g.Member(s.name+"_source", &source)
		_, _ = g.Member(s.name+"_state", &state)
		set(s.name+"_set", types.BoolValue(isSet))
		set(s.name+"_set_at", strOrNull(setAt))
		set(s.name+"_source", strOrNull(source))
		set(s.name+"_state", strOrNull(state))
		if !r.forData {
			set(s.name+"_wo", types.StringNull())
		}
	}
}

// managedFrom reads the members that a plan or state manages (the non-null ones).
func (r *settingsGroupResource) managedFrom(ctx context.Context, g settingsGetter, diags *diag.Diagnostics) memberValues {
	out := memberValues{}
	for _, m := range r.spec.members {
		v, d := getMember(ctx, g, m)
		diags.Append(d...)
		if presentValue(v) {
			out[m.attr] = v
		}
	}
	return out
}

// refreshed converts the members Ledger reports into values for the members in want (the managed ones), keeping the
// written form where it means the same.
func (r *settingsGroupResource) refreshed(g client.SettingsGroup, want memberValues, diags *diag.Diagnostics) memberValues {
	out := memberValues{}
	for _, m := range r.spec.members {
		prior, ok := want[m.attr]
		if !ok {
			continue
		}
		v, err := fromAPI(g.Members[m.key], m, prior)
		if err != nil {
			diags.AddAttributeError(path.Root(m.attr), "Unexpected answer from Ledger", err.Error())
			continue
		}
		out[m.attr] = v
	}
	return out
}

// ---- operations ----

// secretPatch adds the secrets to patch. A secret is sent when its version is new (or on create when it has a value),
// and cleared when its version is set and the value is not. The value is read from the configuration only.
func (r *settingsGroupResource) secretPatch(ctx context.Context, cfg tfsdk.Config, plan, state settingsGetter, patch map[string]any, pinned func() map[string]bool, diags *diag.Diagnostics) {
	// clear removes a stored secret, unless a configuration layer pins it: Ledger refuses any write of a pinned
	// member, null included, so it is only dropped from management.
	clear := func(name string) {
		if pinned != nil && pinned()[name] {
			diags.AddAttributeWarning(path.Root(name+"_wo_version"), "The secret is set by Ledger's configuration", "The secret "+name+" is pinned by a configuration layer of Ledger, so it cannot be cleared through the API; it is no longer managed here.")
			return
		}
		patch[name] = nil
	}
	for _, s := range r.spec.secrets {
		var wo types.String
		diags.Append(cfg.GetAttribute(ctx, path.Root(s.name+"_wo"), &wo)...)
		var pv, sv types.Int64
		diags.Append(plan.GetAttribute(ctx, path.Root(s.name+"_wo_version"), &pv)...)
		if state != nil {
			diags.Append(state.GetAttribute(ctx, path.Root(s.name+"_wo_version"), &sv)...)
		}
		if diags.HasError() {
			return
		}
		hasValue := presentValue(wo) && wo.ValueString() != ""
		if presentValue(wo) && wo.ValueString() == "" {
			diags.AddAttributeError(path.Root(s.name+"_wo"), "A secret must not be empty", s.name+"_wo must be a non-empty value; omit it (with "+s.name+"_wo_version set) to clear the secret.")
			return
		}
		switch {
		case state == nil && hasValue:
			patch[s.name] = wo.ValueString()
		case state == nil && presentValue(pv):
			clear(s.name)
		case state != nil && !pv.Equal(sv) && hasValue:
			patch[s.name] = wo.ValueString()
		case state != nil && !pv.Equal(sv):
			clear(s.name)
		}
	}
}

func (r *settingsGroupResource) reclassifyWanted(ctx context.Context, g settingsGetter) bool {
	if !r.spec.reclassify {
		return false
	}
	var v types.Bool
	if g.GetAttribute(ctx, path.Root("reclassify"), &v).HasError() {
		return false
	}
	return v.ValueBool()
}

// hint explains the refusals a settings write can meet, in the terms of this resource.
func (r *settingsGroupResource) errDetail(err error) string {
	detail := err.Error()
	var ae *client.APIError
	if !errors.As(err, &ae) {
		return detail
	}
	switch {
	case client.IsVersionConflict(err):
		return versionConflictDetail(err)
	case ae.Code == client.CodeSettingPinned:
		return detail + " A configuration layer of Ledger (a flag, the environment, a .env file or YAML) sets that member, so the API cannot change it. Remove it from this resource, or from Ledger's configuration."
	case r.spec.newer && ae.Status == http.StatusNotFound:
		return detail + " This Ledger has no such settings group: it needs Ledger 0.1.8 or newer, and 0.1.9 for the alert kinds income_late and income_different."
	case ae.Code == client.CodeSecretUnreadable:
		return detail + " A stored secret does not open with Ledger's key-encryption key. Write it again by raising its *_wo_version, or run 'ledger settings reseal' on the host."
	case ae.Code == client.CodeReclassificationRequired:
		return detail + " Changing the reporting zone reclassifies due dates and monthly views. Set reclassify = true to confirm it."
	case ae.Code == client.CodePasswordsRequiredForCredentialChange:
		return detail + " Enable password sign-in first (ledger_settings_auth with password_enabled = true, in its own apply), change the credentials, check them with a single sign-on sign-in, then turn password sign-in off."
	case ae.Code == client.CodeRootTokenRequired:
		return detail + " Sensitive settings need the root token of the root account; configure the provider with that token."
	case ae.Code == client.CodeReauthenticationRequired:
		return detail + " Sensitive settings need a recent sign-in when sent from a session; the provider uses an API token (the root token of the root account)."
	case ae.Status == http.StatusForbidden:
		return detail + " The token needs the " + r.spec.grant + ":read and " + r.spec.grant + ":write grants."
	}
	return detail
}

func (r *settingsGroupResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	name := r.instance(ctx, req.Plan, &resp.Diagnostics)
	managed := r.managedFrom(ctx, req.Plan, &resp.Diagnostics)
	g, err := r.get(ctx, name)
	if err != nil {
		resp.Diagnostics.AddError("Reading the "+r.what(name)+" failed", r.errDetail(err))
		return
	}
	patch := map[string]any{}
	r.secretPatch(ctx, req.Config, req.Plan, nil, patch, func() map[string]bool { return pinnedSet(g) }, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	cur := r.refreshed(g, managed, &resp.Diagnostics)
	for _, m := range r.spec.members {
		if v, ok := managed[m.attr]; ok {
			// A pinned member that already has the planned value needs no write (Ledger refuses it).
			if pinnedSet(g)[m.key] {
				if c, has := cur[m.attr]; has && equalValues(m, v, c) {
					continue
				}
			}
			patch[m.key] = toAPI(v)
		}
	}
	if len(patch) > 0 {
		if _, ok := patch["timezone"]; ok && r.reclassifyWanted(ctx, req.Plan) {
			patch["reclassify"] = true
		}
		g, err = r.update(ctx, name, g.Version, patch)
		if err != nil {
			resp.Diagnostics.AddError("Writing the "+r.what(name)+" failed", r.errDetail(err))
			return
		}
	}
	resp.State.Raw = req.Plan.Raw.Copy()
	r.applyGroup(ctx, &resp.State, name, g, r.refreshed(g, managed, &resp.Diagnostics), &resp.Diagnostics)
}

func (r *settingsGroupResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	name := r.instance(ctx, req.State, &resp.Diagnostics)
	managed := r.managedFrom(ctx, req.State, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	g, err := r.get(ctx, name)
	if err != nil {
		// A group always exists, so a 404 for a newer one is a Ledger without it, not a removed object.
		if client.IsNotFound(err) && !r.spec.newer {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Reading the "+r.what(name)+" failed", r.errDetail(err))
		return
	}
	// A managed member shows what Ledger is using: a value changed or pinned elsewhere is a difference to the plan.
	r.applyGroup(ctx, &resp.State, name, g, r.refreshed(g, managed, &resp.Diagnostics), &resp.Diagnostics)
}

// effectiveInputs are the members that decide effective_fields and effective_fields_by_route (go-ledger S8f): the
// task, its provider and model, the explicit fields and the fallback routes.
var effectiveInputs = []string{"name", "decision_provider", "model", "fields", "fallback"}

// ModifyPlan keeps effective_fields and effective_fields_by_route at their state value while none of their inputs
// changes. Without it any change of the task (monthly_requests, say) would make them unknown, and a resource fed from
// them (a consent) would be replaced for nothing. When an input changes, or is itself unknown, they stay unknown.
func (r *settingsGroupResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if !r.spec.effective || req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	for _, a := range effectiveInputs {
		var p, s attr.Value
		if req.Plan.GetAttribute(ctx, path.Root(a), &p).HasError() || req.State.GetAttribute(ctx, path.Root(a), &s).HasError() || !p.Equal(s) {
			return
		}
	}
	for _, a := range []string{"effective_fields", "effective_fields_by_route"} {
		var s attr.Value
		if req.State.GetAttribute(ctx, path.Root(a), &s).HasError() {
			return
		}
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root(a), s)...)
	}
}

func (r *settingsGroupResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	name := r.instance(ctx, req.Plan, &resp.Diagnostics)
	plan := r.managedFrom(ctx, req.Plan, &resp.Diagnostics)
	prev := r.managedFrom(ctx, req.State, &resp.Diagnostics)
	var version types.Int64
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("version"), &version)...)
	patch := map[string]any{}
	var curGroup client.SettingsGroup
	fetched := false
	pinned := func() map[string]bool {
		// Fetch once: a failed read is reported once and the later calls reuse its (empty) answer instead of asking again.
		if !fetched {
			fetched = true
			cg, gerr := r.get(ctx, name)
			if gerr != nil {
				resp.Diagnostics.AddError("Reading the "+r.what(name)+" failed", r.errDetail(gerr))
			} else {
				curGroup = cg
			}
		}
		return pinnedSet(curGroup)
	}
	r.secretPatch(ctx, req.Config, req.Plan, req.State, patch, pinned, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	for _, m := range r.spec.members {
		p, hasPlan := plan[m.attr]
		s, hasPrev := prev[m.attr]
		switch {
		case hasPlan && (!hasPrev || !equalValues(m, p, s)):
			patch[m.key] = toAPI(p)
		case !hasPlan && hasPrev:
			// No longer written here: remove the stored value, unless a configuration layer pins it (Ledger refuses
			// any write of a pinned member, null included): then it is only dropped from management.
			if pinned()[m.key] {
				resp.Diagnostics.AddAttributeWarning(path.Root(m.attr), "The setting is set by Ledger's configuration", "The member "+m.attr+" is pinned by a configuration layer of Ledger, so its stored value cannot be removed through the API; it is no longer managed here.")
			} else {
				patch[m.key] = nil
			}
		}
	}
	if resp.Diagnostics.HasError() {
		return
	}
	var g client.SettingsGroup
	var err error
	if len(patch) == 0 {
		g, err = r.get(ctx, name)
	} else {
		if _, ok := patch["timezone"]; ok && r.reclassifyWanted(ctx, req.Plan) {
			patch["reclassify"] = true
		}
		g, err = r.update(ctx, name, version.ValueInt64(), patch)
		if err != nil && client.IsVersionConflict(err) {
			// The version also moves when a member this resource does not manage changes. Retry with the current
			// version, but only when every member it does manage is still what state says: a change to those made
			// outside Terraform is a conflict, never an overwrite.
			if cur, gerr := r.get(ctx, name); gerr == nil && cur.Version != version.ValueInt64() && r.unchanged(cur, prev) {
				g, err = r.update(ctx, name, cur.Version, patch)
			}
		}
	}
	if err != nil {
		resp.Diagnostics.AddError("Writing the "+r.what(name)+" failed", r.errDetail(err))
		return
	}
	resp.State.Raw = req.Plan.Raw.Copy()
	r.applyGroup(ctx, &resp.State, name, g, r.refreshed(g, plan, &resp.Diagnostics), &resp.Diagnostics)
}

// pinnedSet is the set of keys that a configuration layer pins.
func pinnedSet(g client.SettingsGroup) map[string]bool {
	out := make(map[string]bool, len(g.Pinned))
	for _, k := range g.Pinned {
		out[k] = true
	}
	return out
}

// unchanged reports whether every managed member of prev still has the value in cur.
func (r *settingsGroupResource) unchanged(cur client.SettingsGroup, prev memberValues) bool {
	var d diag.Diagnostics
	now := r.refreshed(cur, prev, &d)
	if d.HasError() {
		return false
	}
	for _, m := range r.spec.members {
		if p, ok := prev[m.attr]; ok && !equalValues(m, p, now[m.attr]) {
			return false
		}
	}
	return true
}

// Delete resets the group (ADR-0066): every stored member that no configuration layer pins, and the stored secrets.
func (r *settingsGroupResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	name := r.instance(ctx, req.State, &resp.Diagnostics)
	g, err := r.get(ctx, name)
	if err == nil {
		_, err = r.reset(ctx, name, g.Version, r.reclassifyWanted(ctx, req.State))
	}
	if err != nil && !client.IsNotFound(err) {
		resp.Diagnostics.AddError("Resetting the "+r.what(name)+" failed", r.errDetail(err))
	}
}

// ImportState adopts the group: every member stored through the API (source api) becomes managed.
func (r *settingsGroupResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	name := r.spec.group
	if r.spec.object != "" {
		name = req.ID
		if !slices.Contains(r.spec.names, name) {
			resp.Diagnostics.AddError("Invalid import identifier", "The import identifier of ledger_"+r.spec.object+" is the name, one of "+strings.Join(r.spec.names, ", ")+".")
			return
		}
	} else if req.ID != r.spec.group {
		resp.Diagnostics.AddError("Invalid import identifier", "The import identifier of ledger_settings_"+r.spec.group+" is the group name, `"+r.spec.group+"`.")
		return
	}
	g, err := r.get(ctx, name)
	if err != nil {
		resp.Diagnostics.AddError("Reading the "+r.what(name)+" failed", r.errDetail(err))
		return
	}
	managed := memberValues{}
	for _, m := range r.spec.members {
		if g.Sources[m.key] != "api" {
			continue
		}
		v, ferr := fromAPI(g.Members[m.key], m, nil)
		if ferr != nil {
			resp.Diagnostics.AddAttributeError(path.Root(m.attr), "Unexpected answer from Ledger", ferr.Error())
			continue
		}
		managed[m.attr] = v
	}
	if resp.Diagnostics.HasError() {
		return
	}
	r.applyGroup(ctx, &resp.State, name, g, managed, &resp.Diagnostics)
}

// decisionCommonDoc is the shared text of the decision provider and task resources.
func decisionCommonDoc(s settingsSpec) string {
	var b strings.Builder
	b.WriteString("**One resource per name, one per Ledger.** The set of providers and tasks is fixed by Ledger and each always exists, so creating this resource adopts the object: it reads it and writes only the members written here. ")
	b.WriteString("A member that is not written is not managed: it keeps whatever Ledger's configuration or default gives it. ")
	b.WriteString("**Destroying the resource resets the whole object** (every stored member that no configuration layer pins" + map[bool]string{true: ", and the stored key", false: ""}[len(s.secrets) > 0] + ") to configuration or the defaults, and the object stays. ")
	b.WriteString("Ledger refuses a reset or a change that would leave an enabled task without its provider's key (`400 validation_failed`), so destroy or disable the task first.\n\n")
	b.WriteString("A member that Ledger's configuration (flags, environment, `.env` or YAML) sets is *pinned*: Ledger refuses to write it (`setting_pinned`) and the plan shows the difference until the member is removed here or from the configuration. See `sources` and `pinned`.\n\n")
	b.WriteString("Needs an API token with the `integrations:read` and `integrations:write` (administrator-only) grants. **Every member is a sensitive write**: the provider must use the root token of the root account; any other token is refused with `root_token_required`. ")
	b.WriteString("Ledger rebuilds its decision service after each write; `apply_state` reports whether that worked.\n\n")
	b.WriteString("Import with the name: `terraform import ledger_" + s.object + ".example " + s.names[0] + "`. Import adopts every member stored through the API (source `api`).")
	return b.String()
}
