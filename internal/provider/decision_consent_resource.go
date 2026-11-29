package provider

import (
	"context"
	"errors"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/aurimasniekis/terraform-provider-ledger/internal/client"
)

// decisionPurposes are the purposes a consent is for (the task names of go-ledger ADR-0060).
var decisionPurposes = client.DecisionTaskNames

// decisionAttestations is the vocabulary of attestations (openrouter only so far).
var decisionAttestations = []string{"no_data_collection", "zdr_only"}

type decisionConsentModel struct {
	ID              types.String `tfsdk:"id"`
	Provider        types.String `tfsdk:"decision_provider"`
	Purpose         types.String `tfsdk:"purpose"`
	Terms           types.String `tfsdk:"terms"`
	Fields          types.Set    `tfsdk:"fields"`
	Attestations    types.Set    `tfsdk:"attestations"`
	State           types.String `tfsdk:"state"`
	GrantedByKind   types.String `tfsdk:"granted_by_kind"`
	GrantedByUserID types.String `tfsdk:"granted_by_user_id"`
	GrantedAt       types.String `tfsdk:"granted_at"`
	RevokedByKind   types.String `tfsdk:"revoked_by_kind"`
	RevokedByUserID types.String `tfsdk:"revoked_by_user_id"`
	RevokedAt       types.String `tfsdk:"revoked_at"`
	Version         types.Int64  `tfsdk:"version"`
}

func consentStringSet(in []string) types.Set {
	elems := make([]types.String, len(in))
	for i, s := range in {
		elems[i] = types.StringValue(s)
	}
	v, _ := types.SetValueFrom(context.Background(), types.StringType, elems)
	return v
}

func consentFromAPI(c client.DecisionConsent) decisionConsentModel {
	m := decisionConsentModel{
		ID: types.StringValue(c.ID), Provider: types.StringValue(c.Provider), Purpose: types.StringValue(c.Purpose),
		Terms: types.StringValue(c.Terms), Fields: consentStringSet(c.Fields), Attestations: consentStringSet(c.Attestations),
		State: types.StringValue(c.State), GrantedByKind: types.StringValue(c.GrantedBy.Kind),
		GrantedByUserID: strOrNull(c.GrantedBy.UserID), GrantedAt: types.StringValue(c.GrantedAt),
		RevokedByKind: types.StringNull(), RevokedByUserID: types.StringNull(), RevokedAt: strOrNull(c.RevokedAt),
		Version: types.Int64Value(c.Version),
	}
	if c.RevokedBy != nil {
		m.RevokedByKind = types.StringValue(c.RevokedBy.Kind)
		m.RevokedByUserID = strOrNull(c.RevokedBy.UserID)
	}
	return m
}

// consentAttributes are the attributes every consent view has; the resource and the data sources add their own.
func consentComputedDocs() map[string]string {
	return map[string]string{
		"state":              "`active` or `revoked`.",
		"granted_by_kind":    "Who granted it: `user` (a person, or a token acting as its owner) or another kind Ledger reports; never the system.",
		"granted_by_user_id": "The user that granted it, or null.",
		"granted_at":         "When it was granted (RFC 3339, UTC).",
		"revoked_by_kind":    "Who revoked it, or null while it is active.",
		"revoked_by_user_id": "The user that revoked it, or null.",
		"revoked_at":         "When it was revoked (RFC 3339, UTC), or null while it is active.",
		"version":            "The version of the consent record.",
	}
}

type decisionConsentResource struct{ client *client.Client }

var (
	_ resource.Resource                = (*decisionConsentResource)(nil)
	_ resource.ResourceWithConfigure   = (*decisionConsentResource)(nil)
	_ resource.ResourceWithImportState = (*decisionConsentResource)(nil)
)

// NewDecisionConsentResource is the constructor of ledger_decision_consent.
func NewDecisionConsentResource() resource.Resource { return &decisionConsentResource{} }

func (r *decisionConsentResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_decision_consent"
}

func (r *decisionConsentResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

func (r *decisionConsentResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replaceS := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	replaceSet := []planmodifier.Set{setplanmodifier.RequiresReplace()}
	computed := func(name string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, MarkdownDescription: consentComputedDocs()[name]}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "The recorded **consent** to send listed fields of your data to one decision provider for one purpose (go-ledger ADR-0060 and ADR-0066). " +
			"It is a statement by a person, not a setting: Ledger refuses to run a provider for a purpose without an active consent that covers every field sent, and a consent holds no secret.\n\n" +
			"**A consent is created and revoked, never changed**: every attribute replaces the resource, because widening what may be sent needs a new consent, and a replace revokes the old one and grants a new one. " +
			"**Destroying the resource revokes the consent** (the record stays in Ledger as history, with who revoked it and when). At most one consent is active per provider and purpose: granting another is refused (`consent_exists`) until the active one is revoked; import it to adopt it. For the same reason `create_before_destroy` always fails with `consent_exists`: the new consent is granted while the old one is still active, so use the default order (the old one is revoked, then the new one is granted).\n\n" +
			"`attestations` are the person's own statements about the provider's handling of the data (for openrouter: `no_data_collection`, `zdr_only`). **Ledger cannot verify them**; it records them with the consent and freezes them. Only write one that is true for your account.\n\n" +
			"Granting and revoking are sensitive writes: the provider must use **the root token of the root account**, and Ledger never allows them through MCP. " +
			"If the consent is revoked outside Terraform it stays in state as `revoked` with a warning (it is **not** granted again silently); replace it (`terraform apply -replace`) to record a new consent.\n\n" +
			"Needs an API token with the `integrations:read` and `integrations:write` grants. Import with the consent identifier: `terraform import ledger_decision_consent.example <consent_id>`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "The identifier of the consent (a ULID).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"decision_provider": schema.StringAttribute{Required: true, MarkdownDescription: "The decision provider the consent is for: " + codeList(client.DecisionProviderNames) + ". A change replaces the consent.",
				Validators: []validator.String{stringvalidator.OneOf(client.DecisionProviderNames...)}, PlanModifiers: replaceS},
			"purpose": schema.StringAttribute{Required: true, MarkdownDescription: "The purpose (the decision task) the consent is for: " + codeList(decisionPurposes) + ". A change replaces the consent.",
				Validators: []validator.String{stringvalidator.OneOf(decisionPurposes...)}, PlanModifiers: replaceS},
			"terms": schema.StringAttribute{Required: true, MarkdownDescription: "Names the consent text you accepted, for example its version (1 to 200 characters). Never a secret; Ledger does not write it to its audit log. A change replaces the consent.",
				Validators: []validator.String{stringvalidator.LengthBetween(1, 200)}, PlanModifiers: replaceS},
			"fields": schema.SetAttribute{Required: true, ElementType: types.StringType,
				MarkdownDescription: "The fields the consent covers, at least one, from description, amount, currency, booking_date, merchant_name and candidate_names. The always-excluded fields (iban, account_number, counterparty_name, balance) are refused by Ledger. A change replaces the consent.",
				Validators:          []validator.Set{setvalidator.SizeAtLeast(1), setvalidator.ValueStringsAre(stringvalidator.LengthAtLeast(1))}, PlanModifiers: replaceSet},
			"attestations": schema.SetAttribute{Optional: true, Computed: true, ElementType: types.StringType, Default: setdefault.StaticValue(types.SetValueMust(types.StringType, nil)),
				MarkdownDescription: "The statements you make about the provider's handling of what is sent, from " + codeList(decisionAttestations) + " (openrouter only; no other provider defines any). Recorded and frozen with the consent; **Ledger cannot verify them**. Omitting it attests nothing. A change replaces the consent.",
				Validators:          []validator.Set{setvalidator.ValueStringsAre(stringvalidator.OneOf(decisionAttestations...))}, PlanModifiers: replaceSet},
			"state":              computed("state"),
			"granted_by_kind":    computed("granted_by_kind"),
			"granted_by_user_id": computed("granted_by_user_id"),
			"granted_at":         computed("granted_at"),
			"revoked_by_kind":    computed("revoked_by_kind"),
			"revoked_by_user_id": computed("revoked_by_user_id"),
			"revoked_at":         computed("revoked_at"),
			"version":            schema.Int64Attribute{Computed: true, MarkdownDescription: consentComputedDocs()["version"]},
		},
	}
}

// consentErrDetail explains the refusals a consent write can meet.
func consentErrDetail(err error) string {
	detail := err.Error()
	var ae *client.APIError
	if !errors.As(err, &ae) {
		return detail
	}
	switch {
	case ae.Code == client.CodeConsentExists:
		return detail + " Another consent for this provider and purpose is active. Import it (terraform import ledger_decision_consent.<name> <consent_id>) to manage it, or revoke it first."
	case ae.Code == client.CodeRootTokenRequired:
		return detail + " Granting and revoking a consent needs the root token of the root account; configure the provider with that token."
	case ae.Code == client.CodeReauthenticationRequired:
		return detail + " A consent needs a recent sign-in when sent from a session; the provider uses an API token (the root token of the root account)."
	case ae.Status == http.StatusForbidden:
		return detail + " The token needs the integrations:read and integrations:write grants."
	}
	return detail
}

func (r *decisionConsentResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan decisionConsentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var fields, atts []string
	resp.Diagnostics.Append(plan.Fields.ElementsAs(ctx, &fields, false)...)
	resp.Diagnostics.Append(plan.Attestations.ElementsAs(ctx, &atts, false)...)
	if resp.Diagnostics.HasError() {
		return
	}
	c, err := r.client.GrantDecisionConsent(ctx, client.GrantConsent{
		Provider: plan.Provider.ValueString(), Purpose: plan.Purpose.ValueString(), Terms: plan.Terms.ValueString(),
		Fields: fields, Attestations: atts,
	})
	if err != nil {
		resp.Diagnostics.AddError("Granting the consent failed", consentErrDetail(err))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, consentFromAPI(c))...)
}

func (r *decisionConsentResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st decisionConsentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	c, err := r.client.GetDecisionConsent(ctx, st.ID.ValueString())
	if err != nil {
		if client.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Reading the consent failed", consentErrDetail(err))
		return
	}
	warnIfRevoked(c, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, consentFromAPI(c))...)
}

// warnIfRevoked warns whenever the consent is revoked (on every read and on import), not only when it becomes so: it
// stays in state as revoked and is never granted again silently.
func warnIfRevoked(c client.DecisionConsent, diags *diag.Diagnostics) {
	if c.State != "revoked" {
		return
	}
	diags.AddWarning("The consent is revoked",
		"The consent "+c.ID+" for "+c.Provider+" and "+c.Purpose+" is revoked. It stays in state as revoked and is not granted again silently; replace the resource (terraform apply -replace) to record a new consent.")
}

// Update is never reached: every writable attribute replaces the resource.
func (r *decisionConsentResource) Update(_ context.Context, _ resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.AddError("A consent cannot be changed", "Every attribute of a consent replaces it; this is a provider bug if you see it.")
}

// Delete revokes the consent. A consent that is already revoked, or gone, is what destroy wants.
func (r *decisionConsentResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	var st diag.Diagnostics
	st.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	resp.Diagnostics.Append(st...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.client.RevokeDecisionConsent(ctx, id.ValueString()); err != nil &&
		!client.IsNotFound(err) && !client.HasCode(err, client.CodeConsentRevoked) {
		resp.Diagnostics.AddError("Revoking the consent failed", consentErrDetail(err))
	}
}

func (r *decisionConsentResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !client.ValidID(req.ID) {
		resp.Diagnostics.AddError("Invalid import identifier", "The import identifier of ledger_decision_consent is the consent identifier (a ULID).")
		return
	}
	c, err := r.client.GetDecisionConsent(ctx, req.ID)
	if err != nil {
		resp.Diagnostics.AddError("Reading the consent failed", consentErrDetail(err))
		return
	}
	warnIfRevoked(c, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, consentFromAPI(c))...)
}
