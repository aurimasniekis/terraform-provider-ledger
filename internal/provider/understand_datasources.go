package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/aurimasniekis/terraform-provider-ledger/internal/client"
)

// The data sources of budgets, sorting rules and contracts. Their items are the resources' own models, so that the two
// cannot say different things.

// ---- budgets ----

type budgetItem struct {
	ID         types.String `tfsdk:"id"`
	CategoryID types.String `tfsdk:"category_id"`
	LabelID    types.String `tfsdk:"label_id"`
	Currency   types.String `tfsdk:"currency"`
	Amount     types.String `tfsdk:"amount"`
	Notify     types.Bool   `tfsdk:"notify"`
	Amounts    types.List   `tfsdk:"amounts"`
	Version    types.Int64  `tfsdk:"version"`
	CreatedAt  types.String `tfsdk:"created_at"`
	UpdatedAt  types.String `tfsdk:"updated_at"`
}

func budgetItemFrom(b client.Budget) (budgetItem, diag.Diagnostics) {
	m, d := budgetModelFrom(b, budgetModel{})
	return budgetItem{ID: m.ID, CategoryID: m.CategoryID, LabelID: m.LabelID, Currency: m.Currency, Amount: m.Amount, Notify: m.Notify,
		Amounts: m.Amounts, Version: m.Version, CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt}, d
}

func budgetItemSchema() map[string]schema.Attribute {
	str := func(d string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, MarkdownDescription: d}
	}
	return map[string]schema.Attribute{
		"id": str("The identifier."), "category_id": str("The category, or null."), "label_id": str("The label, or null."),
		"currency": str("The ISO 4217 currency."), "amount": str("The amount from the latest change on; null once ended."),
		"notify": schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether the budget alerts speak of it."},
		"amounts": schema.ListNestedAttribute{Computed: true, MarkdownDescription: "The history, in month order.",
			NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
				"from_month": str("The first month it applies to."), "amount": str("The amount, or null where the budget ended."),
			}}},
		"version":    schema.Int64Attribute{Computed: true, MarkdownDescription: "The version."},
		"created_at": str("When it was created."), "updated_at": str("When it last changed."),
	}
}

type budgetDataSource struct{ client *client.Client }
type budgetsDataSource struct{ client *client.Client }

// NewBudgetDataSource is the constructor of ledger_budget.
func NewBudgetDataSource() datasource.DataSource { return &budgetDataSource{} }

// NewBudgetsDataSource is the constructor of ledger_budgets.
func NewBudgetsDataSource() datasource.DataSource { return &budgetsDataSource{} }

func (d *budgetDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_budget"
}

func (d *budgetDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := budgetItemSchema()
	attrs["id"] = schema.StringAttribute{Required: true, Validators: []validator.String{idValidator()}, MarkdownDescription: "The budget's identifier."}
	resp.Schema = schema.Schema{MarkdownDescription: "Reads one budget. " + budgetNotMoneyDoc + " " + newerLedgerNote + " Needs the `organisation:read` grant.", Attributes: attrs}
}

func (d *budgetDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

func (d *budgetDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var id types.String
	if resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("id"), &id)...); resp.Diagnostics.HasError() {
		return
	}
	b, err := d.client.GetBudget(ctx, id.ValueString())
	if err != nil {
		if !lacksFeature(ctx, d.client, err, "/budgets", "budgets", &resp.Diagnostics) {
			resp.Diagnostics.AddError("Reading the budget failed", err.Error())
		}
		return
	}
	item, diags := budgetItemFrom(b)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, item)...)
}

func (d *budgetsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_budgets"
}

func (d *budgetsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{MarkdownDescription: "Lists every budget, oldest first. " + budgetNotMoneyDoc + " " + newerLedgerNote + " Needs the `organisation:read` grant.",
		Attributes: map[string]schema.Attribute{
			"items": schema.ListNestedAttribute{Computed: true, MarkdownDescription: "The budgets.", NestedObject: schema.NestedAttributeObject{Attributes: budgetItemSchema()}},
		}}
}

func (d *budgetsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

func (d *budgetsDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	list, err := d.client.ListBudgets(ctx)
	if err != nil {
		if !lacksFeature(ctx, d.client, err, "/budgets", "budgets", &resp.Diagnostics) {
			resp.Diagnostics.AddError("Listing budgets failed", err.Error())
		}
		return
	}
	items := make([]budgetItem, 0, len(list))
	for _, b := range list {
		item, diags := budgetItemFrom(b)
		resp.Diagnostics.Append(diags...)
		items = append(items, item)
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("items"), items)...)
}

// ---- sorting rules ----

func sortingItemSchema() map[string]schema.Attribute {
	str := func(d string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, MarkdownDescription: d}
	}
	return map[string]schema.Attribute{
		"id": str("The identifier."), "merchant_id": str("The merchant it matches, or null."), "words": str("The words of bank text it matches, or null."),
		"direction": str("`in`, `out` or null."), "amount_from": str("From this amount, or null."), "amount_below": str("Below this amount, or null."),
		"amount_currency": str("The currency of the two, or null."), "category_id": str("The category it gives, or null."),
		"label_ids":       schema.SetAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "The labels it gives, or null."},
		"title":           str("The title it gives, or null."),
		"set_merchant_id": str("The merchant it gives, or null."),
		"enabled":         schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether it applies."},
		"made_by":         str("`person` or `learned`."), "version": schema.Int64Attribute{Computed: true, MarkdownDescription: "The version."},
		"created_at": str("When it was created."), "updated_at": str("When it last changed."),
	}
}

type sortingRuleDataSource struct{ client *client.Client }
type sortingRulesDataSource struct{ client *client.Client }

// NewSortingRuleDataSource is the constructor of ledger_sorting_rule.
func NewSortingRuleDataSource() datasource.DataSource { return &sortingRuleDataSource{} }

// NewSortingRulesDataSource is the constructor of ledger_sorting_rules.
func NewSortingRulesDataSource() datasource.DataSource { return &sortingRulesDataSource{} }

func (d *sortingRuleDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_sorting_rule"
}

func (d *sortingRuleDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := sortingItemSchema()
	attrs["id"] = schema.StringAttribute{Required: true, Validators: []validator.String{idValidator()}, MarkdownDescription: "The rule's identifier."}
	resp.Schema = schema.Schema{MarkdownDescription: "Reads one sorting rule. Its words and title, which may be parts of bank text, are copied into the Terraform state. " +
		newerLedgerNote + " " + sortingGrantNote, Attributes: attrs}
}

func (d *sortingRuleDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

func (d *sortingRuleDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var id types.String
	if resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("id"), &id)...); resp.Diagnostics.HasError() {
		return
	}
	r, err := d.client.GetSortingRule(ctx, id.ValueString())
	if err != nil {
		if !lacksFeature(ctx, d.client, err, "/sorting-rules", "sorting rules", &resp.Diagnostics) {
			resp.Diagnostics.AddError("Reading the sorting rule failed", err.Error())
		}
		return
	}
	m, diags := sortingRuleModelFrom(r, sortingRuleModel{})
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (d *sortingRulesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_sorting_rules"
}

func (d *sortingRulesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	id := func(d string) schema.StringAttribute {
		return schema.StringAttribute{Optional: true, Validators: []validator.String{idValidator(), stringvalidator.LengthAtLeast(1)}, MarkdownDescription: d}
	}
	resp.Schema = schema.Schema{MarkdownDescription: "Lists sorting rules, oldest first. " + newerLedgerNote + " " + sortingGrantNote,
		Attributes: map[string]schema.Attribute{
			"merchant_id": id("Only rules for this merchant."), "category_id": id("Only rules that give this category."),
			"include_text": schema.BoolAttribute{Optional: true, MarkdownDescription: "Also read `words` and `title`, which may be parts of bank text (rules Ledger learned included), " +
				"into the Terraform state. They are null when unset or `false`."},
			"items": schema.ListNestedAttribute{Computed: true, MarkdownDescription: "The rules.", NestedObject: schema.NestedAttributeObject{Attributes: sortingItemSchema()}},
		}}
}

func (d *sortingRulesDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

func (d *sortingRulesDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var merchant, category types.String
	var text types.Bool
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("merchant_id"), &merchant)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("category_id"), &category)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("include_text"), &text)...)
	if resp.Diagnostics.HasError() {
		return
	}
	list, err := d.client.ListSortingRules(ctx, client.SortingRuleFilter{MerchantID: merchant.ValueString(), CategoryID: category.ValueString()})
	if err != nil {
		if !lacksFeature(ctx, d.client, err, "/sorting-rules", "sorting rules", &resp.Diagnostics) {
			resp.Diagnostics.AddError("Listing sorting rules failed", err.Error())
		}
		return
	}
	items := make([]sortingRuleModel, 0, len(list))
	for _, r := range list {
		m, diags := sortingRuleModelFrom(r, sortingRuleModel{})
		resp.Diagnostics.Append(diags...)
		if !text.ValueBool() {
			m.Words, m.Title = types.StringNull(), types.StringNull()
		}
		items = append(items, m)
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("items"), items)...)
}

// ---- contracts ----

type contractDataSource struct{ client *client.Client }

// NewContractDataSource is the constructor of ledger_commitment_contract.
func NewContractDataSource() datasource.DataSource { return &contractDataSource{} }

func (d *contractDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_commitment_contract"
}

func (d *contractDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	str := func(d string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, MarkdownDescription: d}
	}
	resp.Schema = schema.Schema{MarkdownDescription: "Reads the contract of a commitment. " + contractFiguresDoc + " " + newerLedgerNote + " Needs the `commitments:read` grant.",
		Attributes: map[string]schema.Attribute{
			"commitment_id": schema.StringAttribute{Required: true, Validators: []validator.String{idValidator()}, MarkdownDescription: "The commitment."},
			"id":            str("The same as `commitment_id`."), "kind": str(codeList(contractKinds) + "."), "signed_on": str("The day it was signed, or null."),
			"paid_before_count": schema.Int64Attribute{Computed: true, MarkdownDescription: "Payments made before Ledger, or null."},
			"currency":          str("The currency of the amounts, or null when there is none."),
			"total":             str("The total, or null."), "deposit": str("The deposit, or null."), "final": str("The final payment, or null."),
			"paid_before": str("What was paid before Ledger, as entered, or null."),
			"version":     schema.Int64Attribute{Computed: true, MarkdownDescription: "The version."},
			"created_at":  str("When it was created."), "updated_at": str("When it last changed."),
		}}
}

func (d *contractDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

func (d *contractDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var id types.String
	if resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("commitment_id"), &id)...); resp.Diagnostics.HasError() {
		return
	}
	k, err := d.client.GetContract(ctx, id.ValueString())
	if err != nil {
		if !lacksFeature(ctx, d.client, err, "/budgets", "contracts", &resp.Diagnostics) {
			resp.Diagnostics.AddError("Reading the contract failed", err.Error())
		}
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, contractModelFrom(k, contractModel{}))...)
}
