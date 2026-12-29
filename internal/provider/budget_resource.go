package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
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

var (
	_ resource.Resource                = (*budgetResource)(nil)
	_ resource.ResourceWithConfigure   = (*budgetResource)(nil)
	_ resource.ResourceWithImportState = (*budgetResource)(nil)
)

const budgetHistoryDoc = "A budget keeps a history: an amount applies from a month on until the next one, and there is no carry-over. " +
	"Writing an amount applies it from `from_month` (the current month when unset), **replacing every change from that month on** and keeping the earlier months. " +
	"Removing `amount` ends the budget from that month; destroying the resource removes the budget with its history."

const budgetNotMoneyDoc = "A budget is a limit, never money set aside or safe to spend. What has been used of it comes from bank transactions and is never read into Terraform state."

type budgetResource struct{ client *client.Client }

// NewBudgetResource is the constructor of ledger_budget.
func NewBudgetResource() resource.Resource { return &budgetResource{} }

type budgetModel struct {
	ID         types.String `tfsdk:"id"`
	CategoryID types.String `tfsdk:"category_id"`
	LabelID    types.String `tfsdk:"label_id"`
	Currency   types.String `tfsdk:"currency"`
	Amount     types.String `tfsdk:"amount"`
	FromMonth  types.String `tfsdk:"from_month"`
	Notify     types.Bool   `tfsdk:"notify"`
	Amounts    types.List   `tfsdk:"amounts"`
	Version    types.Int64  `tfsdk:"version"`
	CreatedAt  types.String `tfsdk:"created_at"`
	UpdatedAt  types.String `tfsdk:"updated_at"`
}

var budgetAmountType = types.ObjectType{AttrTypes: map[string]attr.Type{"from_month": types.StringType, "amount": types.StringType}}

func budgetAmounts(in []client.BudgetAmount) (types.List, diag.Diagnostics) {
	var diags diag.Diagnostics
	vals := make([]attr.Value, 0, len(in))
	for _, a := range in {
		amount := types.StringNull()
		if a.Amount != nil {
			amount = types.StringValue(a.Amount.Amount)
		}
		v, d := types.ObjectValue(budgetAmountType.AttrTypes, map[string]attr.Value{"from_month": types.StringValue(a.FromMonth), "amount": amount})
		diags.Append(d...)
		vals = append(vals, v)
	}
	l, d := types.ListValue(budgetAmountType, vals)
	diags.Append(d...)
	return l, diags
}

// budgetModelFrom builds the state. written carries the amount and from_month planned or in state: the amount is what
// the budget is from its latest change on (null once ended), and from_month is never read back.
func budgetModelFrom(b client.Budget, written budgetModel) (budgetModel, diag.Diagnostics) {
	amounts, diags := budgetAmounts(b.Amounts)
	latest, _ := b.Latest()
	m := budgetModel{
		ID: types.StringValue(b.ID), CategoryID: types.StringNull(), LabelID: types.StringNull(), Currency: types.StringValue(b.Currency),
		Amount: moneyState(latest.Amount, written.Amount), FromMonth: written.FromMonth, Notify: types.BoolPointerValue(b.Notify), Amounts: amounts,
		Version: types.Int64Value(b.Version), CreatedAt: types.StringValue(b.CreatedAt), UpdatedAt: types.StringValue(b.UpdatedAt),
	}
	if b.Category != nil {
		m.CategoryID = types.StringValue(b.Category.ID)
	}
	if b.Label != nil {
		m.LabelID = types.StringValue(b.Label.ID)
	}
	return m, diags
}

func (r *budgetResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_budget"
}

func (r *budgetResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A monthly budget in one currency for a category (its subcategories included) or a label. " + budgetNotMoneyDoc + "\n\n" + budgetHistoryDoc + "\n\n" +
			"There is one budget per category or label and currency. " + newerLedgerNote + " Needs the `organisation:read` and `organisation:write` grants.\n\n" +
			"Import with the identifier: `terraform import ledger_budget.example <id>`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "The Ledger identifier (a ULID).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"category_id": schema.StringAttribute{Optional: true, PlanModifiers: replace,
				Validators:          []validator.String{idValidator(), stringvalidator.ExactlyOneOf(path.MatchRoot("category_id"), path.MatchRoot("label_id"))},
				MarkdownDescription: "The category the budget is for. Set this or `label_id`. Changing it replaces the budget and its history."},
			"label_id": schema.StringAttribute{Optional: true, PlanModifiers: replace, Validators: []validator.String{idValidator()},
				MarkdownDescription: "The label the budget is for. Set this or `category_id`. Changing it replaces the budget and its history."},
			"currency": schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{currencyValidator()},
				MarkdownDescription: "The ISO 4217 currency. A budget keeps its currency, so changing it replaces the budget."},
			"amount": schema.StringAttribute{Optional: true, Validators: []validator.String{positiveDecimalValidator()},
				MarkdownDescription: "The monthly amount, an exact decimal string. Required to create the budget. It shows what the budget is from its latest change on. " + budgetHistoryDoc},
			"from_month": schema.StringAttribute{Optional: true, Validators: []validator.String{yearMonthValidator()},
				MarkdownDescription: "The month (`YYYY-MM`) the written amount applies from; the month of the apply when unset. Changing it sends the amount again from the new month. " +
					"It is not read back from Ledger, so it is empty after an import. A changed `amount` is written from this month too: move `from_month` along with " +
					"`amount` to keep what earlier months had."},
			"notify": schema.BoolAttribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseNonNullStateForUnknown()},
				MarkdownDescription: "Whether the budget alerts speak of this budget. Ledger's default is `true`."},
			"amounts": schema.ListNestedAttribute{Computed: true, MarkdownDescription: "The history, in month order.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"from_month": schema.StringAttribute{Computed: true, MarkdownDescription: "The first month it applies to."},
					"amount":     schema.StringAttribute{Computed: true, MarkdownDescription: "The amount, or null where the budget ended."},
				}}},
			"version": schema.Int64Attribute{Computed: true, MarkdownDescription: "The optimistic-concurrency version."},
			"created_at": schema.StringAttribute{Computed: true, MarkdownDescription: "When it was created (RFC 3339, UTC).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"updated_at": schema.StringAttribute{Computed: true, MarkdownDescription: "When it last changed (RFC 3339, UTC)."},
		},
	}
}

func (r *budgetResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

func (r *budgetResource) set(ctx context.Context, state interface {
	Set(context.Context, any) diag.Diagnostics
}, b client.Budget, written budgetModel, diags *diag.Diagnostics) {
	m, d := budgetModelFrom(b, written)
	diags.Append(d...)
	diags.Append(state.Set(ctx, m)...)
}

func (r *budgetResource) fail(ctx context.Context, summary string, err error, diags *diag.Diagnostics) {
	if lacksFeature(ctx, r.client, err, "/budgets", "budgets", diags) {
		return
	}
	detail := err.Error()
	switch {
	case client.IsVersionConflict(err):
		detail = versionConflictDetail(err)
	case client.HasCode(err, client.CodeConflict):
		detail += " Import the existing budget instead of creating it."
	}
	diags.AddError(summary, detail)
}

func (r *budgetResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan budgetModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	amount := moneyOf(plan.Amount, plan.Currency.ValueString())
	if amount == nil {
		resp.Diagnostics.AddAttributeError(path.Root("amount"), "A new budget needs an amount", "Leaving amount out ends a budget that exists; it cannot create one.")
		return
	}
	body := map[string]any{"amount": amount}
	if v := nullableString(plan.CategoryID); v != nil {
		body["category_id"] = *v
	}
	if v := nullableString(plan.LabelID); v != nil {
		body["label_id"] = *v
	}
	if v := nullableString(plan.FromMonth); v != nil {
		body["from_month"] = *v
	}
	if known(plan.Notify) {
		body["notify"] = plan.Notify.ValueBool()
	}
	b, err := r.client.CreateBudget(ctx, body)
	if err != nil {
		r.fail(ctx, "Creating the budget failed", err, &resp.Diagnostics)
		return
	}
	r.set(ctx, &resp.State, b, plan, &resp.Diagnostics)
}

func (r *budgetResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st budgetModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	b, err := r.client.GetBudget(ctx, st.ID.ValueString())
	if err != nil {
		if client.IsNotFound(err) && !lacksFeature(ctx, r.client, err, "/budgets", "budgets", &resp.Diagnostics) {
			resp.State.RemoveResource(ctx)
			return
		}
		if !resp.Diagnostics.HasError() {
			resp.Diagnostics.AddError("Reading the budget failed", err.Error())
		}
		return
	}
	r.set(ctx, &resp.State, b, st, &resp.Diagnostics)
}

func (r *budgetResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, st budgetModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := st.ID.ValueString()
	amountChanged := plan.Amount.IsNull() != st.Amount.IsNull() || (known(plan.Amount) && !sameDecimal(plan.Amount.ValueString(), st.Amount.ValueString()))
	monthChanged := known(plan.FromMonth) && !plan.FromMonth.Equal(st.FromMonth)
	notifyChanged := known(plan.Notify) && !plan.Notify.Equal(st.Notify)
	if !amountChanged && !monthChanged && !notifyChanged {
		b, err := r.client.GetBudget(ctx, id)
		if err != nil {
			r.fail(ctx, "Reading the budget failed", err, &resp.Diagnostics)
			return
		}
		r.set(ctx, &resp.State, b, plan, &resp.Diagnostics)
		return
	}
	body := map[string]any{}
	if amountChanged || monthChanged {
		body["amount"] = moneyOf(plan.Amount, plan.Currency.ValueString())
		if v := nullableString(plan.FromMonth); v != nil {
			body["from_month"] = *v
		}
	} else {
		// Only the alerts switch changes, and Ledger wants an amount with every change: the latest one is sent back for
		// its own month, which leaves the history as it is.
		b, err := r.client.GetBudget(ctx, id)
		if err != nil {
			r.fail(ctx, "Reading the budget failed", err, &resp.Diagnostics)
			return
		}
		latest, ok := b.Latest()
		if !ok {
			resp.Diagnostics.AddError("Updating the budget failed", fmt.Sprintf("Ledger reports no amounts for budget %s.", id))
			return
		}
		body["amount"], body["from_month"] = latest.Amount, latest.FromMonth
	}
	if notifyChanged {
		body["notify"] = plan.Notify.ValueBool()
	}
	b, err := r.client.UpdateBudget(ctx, id, st.Version.ValueInt64(), body)
	if err != nil {
		r.fail(ctx, "Updating the budget failed", err, &resp.Diagnostics)
		return
	}
	r.set(ctx, &resp.State, b, plan, &resp.Diagnostics)
}

func (r *budgetResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st budgetModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.client.DeleteBudget(ctx, st.ID.ValueString(), st.Version.ValueInt64())
	if err == nil {
		return
	}
	if client.IsNotFound(err) && !lacksFeature(ctx, r.client, err, "/budgets", "budgets", &resp.Diagnostics) {
		return
	}
	if !resp.Diagnostics.HasError() {
		r.fail(ctx, "Deleting the budget failed", err, &resp.Diagnostics)
	}
}

func (r *budgetResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !client.ValidID(req.ID) {
		resp.Diagnostics.AddError("Invalid import identifier",
			fmt.Sprintf("Expected the Ledger identifier of the budget (a 26-character upper-case ULID), got %q.", req.ID))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
