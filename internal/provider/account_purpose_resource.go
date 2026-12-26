package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/aurimasniekis/terraform-provider-ledger/internal/client"
)

type accountPurposeResource struct{ client *client.Client }

type accountPurposeModel struct {
	ID                  types.String `tfsdk:"id"`
	AccountID           types.String `tfsdk:"account_id"`
	Purpose             types.String `tfsdk:"purpose"`
	PurposeSource       types.String `tfsdk:"purpose_source"`
	DefaultPurpose      types.String `tfsdk:"default_purpose"`
	ProviderAccountType types.String `tfsdk:"provider_account_type"`
	Version             types.Int64  `tfsdk:"version"`
	SetAt               types.String `tfsdk:"set_at"`
}

var (
	_ resource.Resource                = (*accountPurposeResource)(nil)
	_ resource.ResourceWithConfigure   = (*accountPurposeResource)(nil)
	_ resource.ResourceWithImportState = (*accountPurposeResource)(nil)
)

// NewAccountPurposeResource is the constructor of ledger_bank_account_purpose.
func NewAccountPurposeResource() resource.Resource { return &accountPurposeResource{} }

func accountPurposeFromAPI(accountID string, p client.AccountPurpose) accountPurposeModel {
	return accountPurposeModel{
		ID: types.StringValue(accountID), AccountID: types.StringValue(accountID), Purpose: types.StringValue(p.Purpose),
		PurposeSource: types.StringValue(p.Source), DefaultPurpose: types.StringValue(p.Default),
		ProviderAccountType: types.StringPointerValue(p.ProviderAccountType), Version: int64OrNull(p.Version), SetAt: types.StringPointerValue(p.SetAt),
	}
}

func (r *accountPurposeResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_bank_account_purpose"
}

func (r *accountPurposeResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Your choice of what one imported bank account is for. It is **your word, kept apart from the bank's facts**: " +
			"the bank's account type is never changed, an import never touches the choice, and it follows the account across a reconnect. " +
			"The purpose decides whether the account's balance is in the outlook's balance, as set by " +
			"`ledger_bank_account_purpose_counting`.\n\n" +
			"The account is imported from your bank, so Terraform neither creates nor deletes it: the identifier is in the " +
			"`accounts` of the `ledger_bank_connections` data source. **Creating takes over** the account's purpose, replacing a choice " +
			"made in the UI. Declare **one resource per account**: two for the same account overwrite each other " +
			"(the last one wins), and in one apply the second can fail with `precondition_required`. A choice changed outside Terraform shows as a difference and is put back; a choice removed outside " +
			"Terraform is created again. **Destroying removes the choice**, so the default for the bank's account type applies; use " +
			"`terraform state rm` to stop managing it without changing anything. Destroying can change the outlook's balance.\n\n" +
			"Writing needs the `connections:write` grant and reading `connections:read`. " +
			"Import with the account identifier, for an account that has a choice: " +
			"`terraform import ledger_bank_account_purpose.example <account_id>`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed: true, MarkdownDescription: "The account identifier.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"account_id": schema.StringAttribute{
				Required: true, MarkdownDescription: "The identifier of the imported bank account. Changing it replaces the resource.",
				Validators:    []validator.String{idValidator()},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"purpose": schema.StringAttribute{
				Required: true, MarkdownDescription: "What the account is for: " + purposeList() + ".",
				Validators: []validator.String{stringvalidator.OneOf(client.AccountPurposes...)},
			},
			"purpose_source":        schema.StringAttribute{Computed: true, MarkdownDescription: "Whose word the purpose is: `user` while this resource's choice stands."},
			"default_purpose":       schema.StringAttribute{Computed: true, MarkdownDescription: "The purpose the account has without a choice."},
			"provider_account_type": schema.StringAttribute{Computed: true, MarkdownDescription: "The bank's own account-type code, a bank fact; empty when the bank reported none."},
			"version":               schema.Int64Attribute{Computed: true, MarkdownDescription: "The version of the choice."},
			"set_at":                schema.StringAttribute{Computed: true, MarkdownDescription: "When the choice was made (RFC 3339, UTC)."},
		},
	}
}

func (r *accountPurposeResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

func (r *accountPurposeResource) current(ctx context.Context, id string, diags *diag.Diagnostics, summary string) (client.AccountPurpose, bool) {
	p, err := r.client.GetAccountPurpose(ctx, id)
	switch {
	case client.IsNotFound(err):
		diags.AddError("No such bank account", noSuchAccountDetail(id))
	case err != nil:
		diags.AddError(summary, purposeErrDetail(err, "connections:read"))
	default:
		return p, true
	}
	return p, false
}

func noSuchAccountDetail(id string) string {
	return fmt.Sprintf("Ledger has no imported bank account %s. The identifiers are in the accounts of the ledger_bank_connections data source.", id)
}

func (r *accountPurposeResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan accountPurposeModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	const summary = "Setting the account purpose failed"
	id := plan.AccountID.ValueString()
	cur, ok := r.current(ctx, id, &resp.Diagnostics, summary)
	if !ok {
		return
	}
	p, err := r.client.SetAccountPurpose(ctx, id, versionOf(cur.Version), plan.Purpose.ValueString())
	if err != nil {
		resp.Diagnostics.AddError(summary, purposeErrDetail(err, "connections:write"))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, accountPurposeFromAPI(id, p))...)
}

func (r *accountPurposeResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st accountPurposeModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := st.ID.ValueString()
	p, err := r.client.GetAccountPurpose(ctx, id)
	if err != nil {
		if client.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Reading the account purpose failed", purposeErrDetail(err, "connections:read"))
		return
	}
	// Without a choice there is nothing left of what this resource wrote, even when the default equals it.
	if p.Source != client.PurposeSourceUser {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, accountPurposeFromAPI(id, p))...)
}

// Update writes against the version of the last read, and once more with the current version only while the choice is
// still the one in state (D17).
func (r *accountPurposeResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, st accountPurposeModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	const summary = "Changing the account purpose failed"
	id, want := plan.AccountID.ValueString(), plan.Purpose.ValueString()
	p, err := r.client.SetAccountPurpose(ctx, id, st.Version.ValueInt64(), want)
	if err != nil && stalePurposeWrite(err) {
		cur, ok := r.current(ctx, id, &resp.Diagnostics, summary)
		if !ok {
			return
		}
		if cur.Source != client.PurposeSourceUser || cur.Purpose != st.Purpose.ValueString() {
			resp.Diagnostics.AddError(summary, "The purpose of account "+id+" was changed outside Terraform since it was last read. Run terraform plan (refresh) and apply again.")
			return
		}
		p, err = r.client.SetAccountPurpose(ctx, id, versionOf(cur.Version), want)
	}
	if err != nil {
		resp.Diagnostics.AddError(summary, purposeErrDetail(err, "connections:write"))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, accountPurposeFromAPI(id, p))...)
}

func (r *accountPurposeResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st accountPurposeModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := st.ID.ValueString()
	p, err := r.client.GetAccountPurpose(ctx, id)
	if err == nil {
		if p.Source != client.PurposeSourceUser {
			return
		}
		err = r.client.ResetAccountPurpose(ctx, id, versionOf(p.Version))
	}
	if err != nil && !client.IsNotFound(err) {
		resp.Diagnostics.AddError("Removing the account purpose failed", purposeErrDetail(err, "connections:write"))
	}
}

func (r *accountPurposeResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !client.ValidID(req.ID) {
		resp.Diagnostics.AddError("Invalid import identifier",
			fmt.Sprintf("Expected the Ledger identifier of the bank account (a 26-character upper-case ULID), got %q.", req.ID))
		return
	}
	p, ok := r.current(ctx, req.ID, &resp.Diagnostics, "Reading the account purpose failed")
	if !ok {
		return
	}
	if p.Source != client.PurposeSourceUser {
		resp.Diagnostics.AddError("The account has no purpose choice",
			"Account "+req.ID+" has its default purpose ("+p.Purpose+"), so there is nothing to import. Declare the resource and apply it to set a choice.")
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, accountPurposeFromAPI(req.ID, p))...)
}
