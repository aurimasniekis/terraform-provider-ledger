package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/aurimasniekis/terraform-provider-ledger/internal/client"
)

// decisionObjectDataSource shows the effective settings of one decision provider or task (read-only). It reuses the
// resource's member table, so both always agree.
type decisionObjectDataSource struct {
	res settingsGroupResource
}

var (
	_ datasource.DataSource              = (*decisionObjectDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*decisionObjectDataSource)(nil)
)

func decisionObjectDataSources() []func() datasource.DataSource {
	out := make([]func() datasource.DataSource, 0, len(decisionSpecs))
	for _, s := range decisionSpecs {
		spec := s
		out = append(out, func() datasource.DataSource {
			return &decisionObjectDataSource{res: settingsGroupResource{spec: spec, forData: true}}
		})
	}
	return out
}

func (d *decisionObjectDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + d.res.spec.object
}

func (d *decisionObjectDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.res.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

func (d *decisionObjectDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	s := d.res.spec
	attrs := map[string]schema.Attribute{
		"id":               schema.StringAttribute{Computed: true, MarkdownDescription: "The name, the same as `name`."},
		"name":             schema.StringAttribute{Required: true, MarkdownDescription: "Which one: " + codeList(s.names) + ".", Validators: []validator.String{stringvalidator.OneOf(s.names...)}},
		"version":          schema.Int64Attribute{Computed: true, MarkdownDescription: "The version of the object."},
		"updated_at":       schema.StringAttribute{Computed: true, MarkdownDescription: "When it was last written, or null while nothing is stored."},
		"sources":          schema.MapAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "For every member, where its effective value comes from (`default`, `api`, or the configuration layer that pins it)."},
		"pinned":           schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "The members that a configuration layer sets."},
		"apply_state":      schema.StringAttribute{Computed: true, MarkdownDescription: "`applied`, `failed` or `restart_required`."},
		"apply_state_code": schema.StringAttribute{Computed: true, MarkdownDescription: "A stable error code when `apply_state` is `failed`, else null."},
		"apply_state_at":   schema.StringAttribute{Computed: true, MarkdownDescription: "When `apply_state` was last set, or null."},
	}
	for _, m := range s.members {
		attrs[m.attr] = dsMemberAttribute(m)
	}
	if s.effective {
		attrs["effective_fields"] = schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: effectiveFieldsDoc}
		attrs["effective_fields_by_route"] = schema.ListAttribute{Computed: true, ElementType: effectiveRouteType, MarkdownDescription: effectiveRoutesDoc}
	}
	for _, sec := range s.secrets {
		attrs[sec.name+"_set"] = schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether `" + sec.name + "` has a value, from any source. The value itself is never shown."}
		attrs[sec.name+"_set_at"] = schema.StringAttribute{Computed: true, MarkdownDescription: "When the value stored through the API was written, or null."}
		attrs[sec.name+"_source"] = schema.StringAttribute{Computed: true, MarkdownDescription: "Where the value comes from: `api`, `environment`, `dotenv` or `file`; null when none is set."}
		attrs[sec.name+"_state"] = schema.StringAttribute{Computed: true, MarkdownDescription: "`ok`, or `unreadable` when the stored value does not open with Ledger's key-encryption key; null when none is set."}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "The effective settings of one decision " + map[string]string{"decision_provider": "provider", "decision_task": "task"}[s.object] + " as Ledger uses them, read-only, with the source of every member. " +
			"Secrets are never shown, only whether they are set. Needs an API token with the `integrations:read` grant.",
		Attributes: attrs,
	}
}

func dsMemberAttribute(m settingsMember) schema.Attribute {
	desc := m.desc + " Configuration key `" + m.key + "`."
	switch m.kind {
	case skBool:
		return schema.BoolAttribute{Computed: true, MarkdownDescription: desc}
	case skInt:
		return schema.Int64Attribute{Computed: true, MarkdownDescription: desc}
	case skList:
		return schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: desc}
	}
	return schema.StringAttribute{Computed: true, MarkdownDescription: desc}
}

func (d *decisionObjectDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var name types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("name"), &name)...)
	if resp.Diagnostics.HasError() {
		return
	}
	g, err := d.res.get(ctx, name.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Reading the "+d.res.what(name.ValueString())+" failed", d.res.errDetail(err))
		return
	}
	resp.State.Raw = req.Config.Raw.Copy()
	managed := memberValues{}
	for _, m := range d.res.spec.members {
		if _, ok := g.Members[m.key]; !ok {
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
	d.res.applyGroup(ctx, &resp.State, name.ValueString(), g, managed, &resp.Diagnostics)
}

// ---- consents ----

var consentObjectType = map[string]attr.Type{
	"id": types.StringType, "decision_provider": types.StringType, "purpose": types.StringType, "terms": types.StringType,
	"fields": types.SetType{ElemType: types.StringType}, "attestations": types.SetType{ElemType: types.StringType},
	"state": types.StringType, "granted_by_kind": types.StringType, "granted_by_user_id": types.StringType, "granted_at": types.StringType,
	"revoked_by_kind": types.StringType, "revoked_by_user_id": types.StringType, "revoked_at": types.StringType, "version": types.Int64Type,
}

func consentObject(m decisionConsentModel) types.Object {
	return types.ObjectValueMust(consentObjectType, map[string]attr.Value{
		"id": m.ID, "decision_provider": m.Provider, "purpose": m.Purpose, "terms": m.Terms, "fields": m.Fields, "attestations": m.Attestations,
		"state": m.State, "granted_by_kind": m.GrantedByKind, "granted_by_user_id": m.GrantedByUserID, "granted_at": m.GrantedAt,
		"revoked_by_kind": m.RevokedByKind, "revoked_by_user_id": m.RevokedByUserID, "revoked_at": m.RevokedAt, "version": m.Version,
	})
}

func consentDataAttrs(idRequired bool) map[string]schema.Attribute {
	docs := consentComputedDocs()
	set := func(desc string) schema.Attribute {
		return schema.SetAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: desc}
	}
	str := func(desc string) schema.Attribute {
		return schema.StringAttribute{Computed: true, MarkdownDescription: desc}
	}
	a := map[string]schema.Attribute{
		"decision_provider": str("The decision provider."), "purpose": str("The purpose (decision task)."), "terms": str("The consent text named when it was granted."),
		"fields": set("The fields the consent covers."), "attestations": set("The recorded statements of the person; Ledger cannot verify them."),
		"state": str(docs["state"]), "granted_by_kind": str(docs["granted_by_kind"]), "granted_by_user_id": str(docs["granted_by_user_id"]),
		"granted_at": str(docs["granted_at"]), "revoked_by_kind": str(docs["revoked_by_kind"]), "revoked_by_user_id": str(docs["revoked_by_user_id"]),
		"revoked_at": str(docs["revoked_at"]), "version": schema.Int64Attribute{Computed: true, MarkdownDescription: docs["version"]},
	}
	if idRequired {
		a["id"] = schema.StringAttribute{Required: true, MarkdownDescription: "The consent identifier (a ULID).", Validators: []validator.String{idValidator()}}
	} else {
		a["id"] = str("The consent identifier (a ULID).")
	}
	return a
}

type decisionConsentDataSource struct{ client *client.Client }

// NewDecisionConsentDataSource is the constructor of the ledger_decision_consent data source.
func NewDecisionConsentDataSource() datasource.DataSource { return &decisionConsentDataSource{} }

func (d *decisionConsentDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_decision_consent"
}

func (d *decisionConsentDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

func (d *decisionConsentDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "One recorded decision consent, active or revoked, read-only. A consent holds no secret. Needs an API token with the `integrations:read` grant.",
		Attributes:          consentDataAttrs(true),
	}
}

func (d *decisionConsentDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	c, err := d.client.GetDecisionConsent(ctx, id.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Reading the consent failed", consentErrDetail(err))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, consentFromAPI(c))...)
}

type decisionConsentsDataSource struct{ client *client.Client }

// NewDecisionConsentsDataSource is the constructor of the ledger_decision_consents data source.
func NewDecisionConsentsDataSource() datasource.DataSource { return &decisionConsentsDataSource{} }

type decisionConsentsModel struct {
	ID       types.String `tfsdk:"id"`
	Provider types.String `tfsdk:"decision_provider"`
	Purpose  types.String `tfsdk:"purpose"`
	State    types.String `tfsdk:"state"`
	Consents types.List   `tfsdk:"consents"`
}

func (d *decisionConsentsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_decision_consents"
}

func (d *decisionConsentsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

func (d *decisionConsentsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The recorded decision consents, active and revoked, oldest first: the history of what was allowed to be sent. Read-only. Needs an API token with the `integrations:read` grant.",
		Attributes: map[string]schema.Attribute{
			"id":                schema.StringAttribute{Computed: true, MarkdownDescription: "A fixed identifier for the data source."},
			"decision_provider": schema.StringAttribute{Optional: true, MarkdownDescription: "Only consents for this provider.", Validators: []validator.String{stringvalidator.OneOf(client.DecisionProviderNames...)}},
			"purpose":           schema.StringAttribute{Optional: true, MarkdownDescription: "Only consents for this purpose.", Validators: []validator.String{stringvalidator.OneOf(decisionPurposes...)}},
			"state":             schema.StringAttribute{Optional: true, MarkdownDescription: "Only `active` or `revoked` consents.", Validators: []validator.String{stringvalidator.OneOf("active", "revoked")}},
			"consents":          schema.ListAttribute{Computed: true, ElementType: types.ObjectType{AttrTypes: consentObjectType}, MarkdownDescription: "The consents, oldest first."},
		},
	}
}

func (d *decisionConsentsDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m decisionConsentsModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	items, err := d.client.ListDecisionConsents(ctx, m.Provider.ValueString(), m.Purpose.ValueString(), m.State.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Listing the consents failed", consentErrDetail(err))
		return
	}
	objs := make([]attr.Value, len(items))
	for i, c := range items {
		objs[i] = consentObject(consentFromAPI(c))
	}
	m.ID = types.StringValue("decision_consents")
	m.Consents = types.ListValueMust(types.ObjectType{AttrTypes: consentObjectType}, objs)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}
