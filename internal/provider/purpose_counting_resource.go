package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/aurimasniekis/terraform-provider-ledger/internal/client"
)

type purposeCountingResource struct{ client *client.Client }

type purposeCountingModel struct {
	ID                  types.String `tfsdk:"id"`
	Purpose             types.String `tfsdk:"purpose"`
	CountsTowardBalance types.Bool   `tfsdk:"counts_toward_balance"`
	Owed                types.Bool   `tfsdk:"owed"`
	IsDefault           types.Bool   `tfsdk:"is_default"`
	Version             types.Int64  `tfsdk:"version"`
	SetAt               types.String `tfsdk:"set_at"`
}

var (
	_ resource.Resource                   = (*purposeCountingResource)(nil)
	_ resource.ResourceWithConfigure      = (*purposeCountingResource)(nil)
	_ resource.ResourceWithImportState    = (*purposeCountingResource)(nil)
	_ resource.ResourceWithValidateConfig = (*purposeCountingResource)(nil)
)

// NewPurposeCountingResource is the constructor of ledger_bank_account_purpose_counting.
func NewPurposeCountingResource() resource.Resource { return &purposeCountingResource{} }

func purposeList() string { return "`" + strings.Join(client.AccountPurposes, "`, `") + "`" }

func purposeCountingFromAPI(s client.AccountPurposeSetting) purposeCountingModel {
	return purposeCountingModel{
		ID: types.StringValue(s.Purpose), Purpose: types.StringValue(s.Purpose), CountsTowardBalance: types.BoolValue(s.CountsTowardBalance),
		Owed: types.BoolValue(s.Owed), IsDefault: types.BoolValue(s.Default), Version: int64OrNull(s.Version), SetAt: types.StringPointerValue(s.SetAt),
	}
}

func (r *purposeCountingResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_bank_account_purpose_counting"
}

func (r *purposeCountingResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Whether bank accounts of one purpose count toward the balance that Ledger's outlook compares with the commitments " +
			"still due. Only `day_to_day` counts until you say otherwise, and `credit_card` and `loan` (money owed) never count. " +
			"The outlook is a comparison of recorded commitments with bank balances, **never a guarantee of money that is safe to spend**.\n\n" +
			"**One resource per purpose, one per Ledger.** The purposes are a fixed set, so creating the resource takes over the purpose's " +
			"setting, replacing a value set in the UI. A setting changed outside Terraform shows as a difference and is put back. " +
			"**Destroying returns the purpose to its default**, also when the value was set before Terraform managed it; use " +
			"`terraform state rm` to stop managing it without changing anything. Destroying can therefore change the outlook's balance. " +
			"While nothing is stored, setting the default value stores nothing (`is_default` stays true and `version` empty).\n\n" +
			"Writing needs the `settings:write` grant and reading `connections:read`. " +
			"Import with the purpose: `terraform import ledger_bank_account_purpose_counting.savings savings`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed: true, MarkdownDescription: "The purpose.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"purpose": schema.StringAttribute{
				Required: true, MarkdownDescription: "The account purpose: " + purposeList() + ". Changing it replaces the resource.",
				Validators:    []validator.String{stringvalidator.OneOf(client.AccountPurposes...)},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"counts_toward_balance": schema.BoolAttribute{
				Required: true, MarkdownDescription: "Whether accounts of this purpose count toward the outlook's balance. `true` is refused for `credit_card` and `loan`.",
			},
			"owed": schema.BoolAttribute{
				Computed: true, MarkdownDescription: "True for `credit_card` and `loan`.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"is_default": schema.BoolAttribute{Computed: true, MarkdownDescription: "True while Ledger stores no setting for the purpose."},
			"version":    schema.Int64Attribute{Computed: true, MarkdownDescription: "The version of the stored setting; empty while the purpose has its default."},
			"set_at":     schema.StringAttribute{Computed: true, MarkdownDescription: "When the setting was stored (RFC 3339, UTC); empty while the purpose has its default."},
		},
	}
}

func (r *purposeCountingResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

func (r *purposeCountingResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m purposeCountingModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !m.Purpose.IsUnknown() && client.OwedAccountPurpose(m.Purpose.ValueString()) && m.CountsTowardBalance.ValueBool() {
		resp.Diagnostics.AddAttributeError(path.Root("counts_toward_balance"), "Owed money never counts toward the balance",
			"Ledger refuses counts_toward_balance = true for "+m.Purpose.ValueString()+".")
	}
}

// find reads the purpose's setting.
func (r *purposeCountingResource) find(ctx context.Context, purpose string) (client.AccountPurposeSetting, bool, error) {
	all, err := r.client.ListAccountPurposeSettings(ctx)
	if err != nil {
		return client.AccountPurposeSetting{}, false, err
	}
	i := slices.IndexFunc(all, func(s client.AccountPurposeSetting) bool { return s.Purpose == purpose })
	if i < 0 {
		return client.AccountPurposeSetting{}, false, nil
	}
	return all[i], true, nil
}

func (r *purposeCountingResource) current(ctx context.Context, purpose string, diags *diag.Diagnostics, summary string) (client.AccountPurposeSetting, bool) {
	s, ok, err := r.find(ctx, purpose)
	switch {
	case err != nil:
		diags.AddError(summary, purposeErrDetail(err, "connections:read"))
	case !ok:
		diags.AddError(summary, fmt.Sprintf("Ledger does not list the account purpose %s.", purpose))
	default:
		return s, true
	}
	return s, false
}

func (r *purposeCountingResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan purposeCountingModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	const summary = "Writing the purpose setting failed"
	cur, ok := r.current(ctx, plan.Purpose.ValueString(), &resp.Diagnostics, summary)
	if !ok {
		return
	}
	s, err := r.client.SetPurposeCounting(ctx, cur.Purpose, versionOf(cur.Version), plan.CountsTowardBalance.ValueBool())
	if err != nil {
		resp.Diagnostics.AddError(summary, purposeErrDetail(err, "settings:write"))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, purposeCountingFromAPI(s))...)
}

func (r *purposeCountingResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st purposeCountingModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	s, ok, err := r.find(ctx, st.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Reading the purpose setting failed", purposeErrDetail(err, "connections:read"))
		return
	}
	if !ok {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, purposeCountingFromAPI(s))...)
}

// Update writes against the version of the last read. When that version is stale but the value is still what state
// says, the write is sent once more with the current version; a changed value is never overwritten unseen (D17).
func (r *purposeCountingResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, st purposeCountingModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	const summary = "Writing the purpose setting failed"
	purpose, want := plan.Purpose.ValueString(), plan.CountsTowardBalance.ValueBool()
	s, err := r.client.SetPurposeCounting(ctx, purpose, st.Version.ValueInt64(), want)
	if err != nil && stalePurposeWrite(err) {
		cur, ok := r.current(ctx, purpose, &resp.Diagnostics, summary)
		if !ok {
			return
		}
		if cur.CountsTowardBalance != st.CountsTowardBalance.ValueBool() {
			resp.Diagnostics.AddError(summary, "The setting of "+purpose+" was changed outside Terraform since it was last read. Run terraform plan (refresh) and apply again.")
			return
		}
		s, err = r.client.SetPurposeCounting(ctx, purpose, versionOf(cur.Version), want)
	}
	if err != nil {
		resp.Diagnostics.AddError(summary, purposeErrDetail(err, "settings:write"))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, purposeCountingFromAPI(s))...)
}

func (r *purposeCountingResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st purposeCountingModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	const summary = "Resetting the purpose setting failed"
	cur, ok := r.current(ctx, st.ID.ValueString(), &resp.Diagnostics, summary)
	if !ok || cur.Default {
		return
	}
	if err := r.client.ResetPurposeCounting(ctx, cur.Purpose, versionOf(cur.Version)); err != nil && !client.IsNotFound(err) {
		resp.Diagnostics.AddError(summary, purposeErrDetail(err, "settings:write"))
	}
}

func (r *purposeCountingResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !slices.Contains(client.AccountPurposes, req.ID) {
		resp.Diagnostics.AddError("Invalid import identifier",
			"The import identifier of ledger_bank_account_purpose_counting is the purpose, one of "+strings.Join(client.AccountPurposes, ", ")+".")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("purpose"), req.ID)...)
}
