package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/aurimasniekis/terraform-provider-ledger/internal/client"
)

var (
	_ resource.Resource                   = (*contractResource)(nil)
	_ resource.ResourceWithConfigure      = (*contractResource)(nil)
	_ resource.ResourceWithImportState    = (*contractResource)(nil)
	_ resource.ResourceWithValidateConfig = (*contractResource)(nil)
)

var contractKinds = []string{"lease", "loan", "installments", "fixed_term"}

const contractFiguresDoc = "What has been paid and what is left come from payments; Ledger shows them, and this provider never reads them into Terraform state."

type contractResource struct{ client *client.Client }

// NewContractResource is the constructor of ledger_commitment_contract.
func NewContractResource() resource.Resource { return &contractResource{} }

type contractModel struct {
	ID              types.String `tfsdk:"id"`
	CommitmentID    types.String `tfsdk:"commitment_id"`
	Kind            types.String `tfsdk:"kind"`
	SignedOn        types.String `tfsdk:"signed_on"`
	PaidBeforeCount types.Int64  `tfsdk:"paid_before_count"`
	Currency        types.String `tfsdk:"currency"`
	Total           types.String `tfsdk:"total"`
	Deposit         types.String `tfsdk:"deposit"`
	Final           types.String `tfsdk:"final"`
	PaidBefore      types.String `tfsdk:"paid_before"`
	Version         types.Int64  `tfsdk:"version"`
	CreatedAt       types.String `tfsdk:"created_at"`
	UpdatedAt       types.String `tfsdk:"updated_at"`
}

func contractModelFrom(k client.Contract, written contractModel) contractModel {
	m := contractModel{
		ID: types.StringValue(k.CommitmentID), CommitmentID: types.StringValue(k.CommitmentID), Kind: types.StringValue(k.Kind),
		SignedOn: strOrNull(k.SignedOn), PaidBeforeCount: int64OrNull(k.PaidBeforeCount), Currency: types.StringNull(),
		Total: moneyState(k.Total, written.Total), Deposit: moneyState(k.Deposit, written.Deposit), Final: moneyState(k.Final, written.Final),
		PaidBefore: moneyState(k.PaidBefore, written.PaidBefore),
		Version:    types.Int64Value(k.Version), CreatedAt: types.StringValue(k.CreatedAt), UpdatedAt: types.StringValue(k.UpdatedAt),
	}
	for _, a := range []*client.Money{k.Total, k.Deposit, k.Final, k.PaidBefore} {
		if a != nil {
			m.Currency = types.StringValue(a.Currency)
		}
	}
	return m
}

func (m contractModel) input() client.ContractInput {
	cur := m.Currency.ValueString()
	return client.ContractInput{Kind: m.Kind.ValueString(), SignedOn: nullableString(m.SignedOn), PaidBeforeCount: nullableInt64(m.PaidBeforeCount),
		Total: moneyOf(m.Total, cur), Deposit: moneyOf(m.Deposit, cur), Final: moneyOf(m.Final, cur), PaidBefore: moneyOf(m.PaidBefore, cur)}
}

func (r *contractResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_commitment_contract"
}

func (r *contractResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	amount := func(d string) schema.StringAttribute {
		return schema.StringAttribute{Optional: true, Validators: []validator.String{nonNegDecimalValidator()},
			MarkdownDescription: d + " An exact decimal string in `currency`; unset when not known."}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "The contract behind a commitment: a lease, a loan, installments or a fixed term (go-ledger ADR-0124). One per commitment; every amount is in the commitment's currency. A contract never changes an occurrence or a payment. " +
			"A commitment without an `end_date` can have a contract from Ledger 0.1.9 on, except of kind `fixed_term`, which always needs one; Ledger 0.1.8 needs an `end_date` for every contract. " + contractFiguresDoc + "\n\n" +
			"The resource holds the whole contract: what is not written is unknown in Ledger too. Destroying it removes the contract and keeps the commitment and its payments. " +
			newerLedgerNote + " Needs the `commitments:read` and `commitments:write` grants.\n\nImport with the commitment's identifier: `terraform import ledger_commitment_contract.example <commitment_id>`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "The same as `commitment_id`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"commitment_id": schema.StringAttribute{Required: true, Validators: []validator.String{idValidator()},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}, MarkdownDescription: "The commitment. Changing it replaces the contract."},
			"kind": schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.OneOf(contractKinds...)},
				MarkdownDescription: codeList(contractKinds) + "."},
			"signed_on":         schema.StringAttribute{Optional: true, Validators: []validator.String{dateValidator()}, MarkdownDescription: "The day it was signed, YYYY-MM-DD."},
			"paid_before_count": schema.Int64Attribute{Optional: true, MarkdownDescription: "Payments made before Ledger knew the commitment, 1 to 10000."},
			"currency": schema.StringAttribute{Optional: true, Validators: []validator.String{currencyValidator()},
				MarkdownDescription: "The ISO 4217 currency of the amounts, the commitment's own; required with any of them."},
			"total":       amount("The total the contract says is to be paid."),
			"deposit":     amount("The deposit."),
			"final":       amount("The final payment."),
			"paid_before": amount("What was paid before Ledger knew the commitment."),
			"version":     schema.Int64Attribute{Computed: true, MarkdownDescription: "The optimistic-concurrency version."},
			"created_at": schema.StringAttribute{Computed: true, MarkdownDescription: "When it was created (RFC 3339, UTC).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"updated_at": schema.StringAttribute{Computed: true, MarkdownDescription: "When it last changed (RFC 3339, UTC)."},
		},
	}
}

func (r *contractResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m contractModel
	if resp.Diagnostics.Append(req.Config.Get(ctx, &m)...); resp.Diagnostics.HasError() {
		return
	}
	priced := !m.Total.IsNull() || !m.Deposit.IsNull() || !m.Final.IsNull() || !m.PaidBefore.IsNull()
	if priced && m.Currency.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("currency"), "Missing currency", "The amounts need their currency.")
	}
	if !priced && known(m.Currency) {
		resp.Diagnostics.AddAttributeError(path.Root("currency"), "currency without an amount", "Remove it, or set one of the amounts.")
	}
}

func (r *contractResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

// missing handles a 404: a Ledger without contracts says so, and anything else means there is no contract (or no
// commitment) any more.
func (r *contractResource) missing(ctx context.Context, err error, diags *diag.Diagnostics) bool {
	return client.IsNotFound(err) && !lacksFeature(ctx, r.client, err, "/budgets", "contracts", diags)
}

func (r *contractResource) fail(ctx context.Context, summary string, err error, diags *diag.Diagnostics) {
	if lacksFeature(ctx, r.client, err, "/budgets", "contracts", diags) {
		return
	}
	detail := err.Error()
	var ae *client.APIError
	switch {
	case client.IsVersionConflict(err):
		detail = versionConflictDetail(err)
	case errors.As(err, &ae) && ae.Status == http.StatusPreconditionRequired:
		detail += " The commitment has a contract already: import it."
	case errors.As(err, &ae) && ae.Status == http.StatusBadRequest:
		if lacks, perr := r.client.Lacks(ctx, client.IncomePath); perr == nil && lacks {
			detail += " Ledger 0.1.8 needs an end_date on the commitment for every contract; from 0.1.9 only a fixed_term does."
		}
	}
	diags.AddError(summary, detail)
}

func (r *contractResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan contractModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	k, err := r.client.SetContract(ctx, plan.CommitmentID.ValueString(), 0, plan.input())
	if err != nil {
		r.fail(ctx, "Setting the contract failed", err, &resp.Diagnostics)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, contractModelFrom(k, plan))...)
}

func (r *contractResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st contractModel
	// Import sets commitment_id through id only.
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	k, err := r.client.GetContract(ctx, id.ValueString())
	if err != nil {
		if r.missing(ctx, err, &resp.Diagnostics) {
			resp.State.RemoveResource(ctx)
			return
		}
		if !resp.Diagnostics.HasError() {
			resp.Diagnostics.AddError("Reading the contract failed", err.Error())
		}
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, contractModelFrom(k, st))...)
}

func (r *contractResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, st contractModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	k, err := r.client.SetContract(ctx, st.ID.ValueString(), st.Version.ValueInt64(), plan.input())
	if err != nil {
		r.fail(ctx, "Updating the contract failed", err, &resp.Diagnostics)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, contractModelFrom(k, plan))...)
}

func (r *contractResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st contractModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.client.DeleteContract(ctx, st.ID.ValueString(), st.Version.ValueInt64())
	if err == nil || r.missing(ctx, err, &resp.Diagnostics) {
		return
	}
	if !resp.Diagnostics.HasError() {
		r.fail(ctx, "Removing the contract failed", err, &resp.Diagnostics)
	}
}

func (r *contractResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !client.ValidID(req.ID) {
		resp.Diagnostics.AddError("Invalid import identifier",
			fmt.Sprintf("Expected the Ledger identifier of the commitment (a 26-character upper-case ULID), got %q.", req.ID))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
