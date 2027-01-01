package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/aurimasniekis/terraform-provider-ledger/internal/client"
)

// The data sources of expected income and split salaries. They leave the payer out: it is made of bank text.

type incomeItem struct {
	ID            types.String         `tfsdk:"id"`
	SplitID       types.String         `tfsdk:"split_id"`
	Name          types.String         `tfsdk:"name"`
	Amount        types.String         `tfsdk:"amount"`
	Currency      types.String         `tfsdk:"currency"`
	AmountKind    types.String         `tfsdk:"amount_kind"`
	AccountID     types.String         `tfsdk:"account_id"`
	Schedule      *incomeScheduleModel `tfsdk:"schedule"`
	StartDate     types.String         `tfsdk:"start_date"`
	EndDate       types.String         `tfsdk:"end_date"`
	StartsStretch types.Bool           `tfsdk:"starts_stretch"`
	Notes         types.String         `tfsdk:"notes"`
	Version       types.Int64          `tfsdk:"version"`
	CreatedAt     types.String         `tfsdk:"created_at"`
	UpdatedAt     types.String         `tfsdk:"updated_at"`
}

func incomeItemFrom(i client.Income) incomeItem {
	m := incomeModelFrom(i, incomeModel{})
	out := incomeItem{ID: m.ID, SplitID: types.StringNull(), Name: m.Name, Amount: m.Amount, Currency: m.Currency, AmountKind: m.AmountKind,
		AccountID: m.AccountID, Schedule: m.Schedule, StartDate: m.StartDate, EndDate: m.EndDate, StartsStretch: m.StartsStretch, Notes: m.Notes,
		Version: m.Version, CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt}
	if i.Split != nil {
		out.SplitID = types.StringValue(i.Split.ID)
	}
	return out
}

type incomeSplitItem struct {
	ID            types.String `tfsdk:"id"`
	Name          types.String `tfsdk:"name"`
	Amount        types.String `tfsdk:"amount"`
	Currency      types.String `tfsdk:"currency"`
	AmountKind    types.String `tfsdk:"amount_kind"`
	AccountID     types.String `tfsdk:"account_id"`
	StartDate     types.String `tfsdk:"start_date"`
	EndDate       types.String `tfsdk:"end_date"`
	StartsStretch types.Bool   `tfsdk:"starts_stretch"`
	Notes         types.String `tfsdk:"notes"`
	Parts         types.List   `tfsdk:"parts"`
	Version       types.Int64  `tfsdk:"version"`
	CreatedAt     types.String `tfsdk:"created_at"`
	UpdatedAt     types.String `tfsdk:"updated_at"`
}

func incomeSplitItemFrom(ctx context.Context, s client.IncomeSplit) (incomeSplitItem, diag.Diagnostics) {
	m, d := splitModelFrom(ctx, s, incomeSplitModel{Parts: types.ListNull(splitPartType)})
	return incomeSplitItem{ID: m.ID, Name: m.Name, Amount: m.Amount, Currency: m.Currency, AmountKind: m.AmountKind, AccountID: m.AccountID,
		StartDate: m.StartDate, EndDate: m.EndDate, StartsStretch: m.StartsStretch, Notes: m.Notes, Parts: m.Parts,
		Version: m.Version, CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt}, d
}

func incomeStr(d string) schema.StringAttribute {
	return schema.StringAttribute{Computed: true, MarkdownDescription: d}
}

func incomeTermsItemSchema() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"id": incomeStr("The identifier."), "name": incomeStr("The name."), "amount": incomeStr("The amount, an exact decimal string."),
		"currency": incomeStr("The ISO 4217 currency."), "amount_kind": incomeStr("`exact` or `about`."),
		"account_id": incomeStr("The bank account it comes into, or null."), "start_date": incomeStr("The first day it may come."),
		"end_date":       incomeStr("The last day it may come, or null."),
		"starts_stretch": schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether its days start a stretch of the outlook."},
		"notes":          incomeStr("Notes, or null."), "version": schema.Int64Attribute{Computed: true, MarkdownDescription: "The version."},
		"created_at": incomeStr("When it was created."), "updated_at": incomeStr("When it last changed."),
	}
}

func incomeScheduleItemAttributes(every bool) map[string]schema.Attribute {
	out := map[string]schema.Attribute{
		"kind": incomeStr("The kind of schedule."), "day": schema.Int64Attribute{Computed: true, MarkdownDescription: "The day of the month, or null."},
		"weekend": incomeStr("`same`, `before` or `after`."),
	}
	if every {
		out["every"] = schema.Int64Attribute{Computed: true, MarkdownDescription: "Every so many months or weeks."}
	}
	return out
}

func incomeItemSchema() map[string]schema.Attribute {
	out := incomeTermsItemSchema()
	out["split_id"] = incomeStr("The split salary this income is a part of, or null.")
	out["schedule"] = schema.SingleNestedAttribute{Computed: true, MarkdownDescription: "When it comes.", Attributes: incomeScheduleItemAttributes(true)}
	return out
}

func incomeSplitItemSchema() map[string]schema.Attribute {
	out := incomeTermsItemSchema()
	out["parts"] = schema.ListNestedAttribute{Computed: true, MarkdownDescription: "The parts, in the order they were entered; the last is the rest.",
		NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
			"income_id": incomeStr("The expected income this part is."), "share": incomeStr("`amount`, `percent` or `rest`."),
			"amount": incomeStr("What the part comes to."), "percent": incomeStr("The percentage, or null."),
			"schedule": schema.SingleNestedAttribute{Computed: true, MarkdownDescription: "When it comes.", Attributes: incomeScheduleItemAttributes(false)},
		}}}
	return out
}

// incomeSource is a data source of the income area: one object by id, or all of them as items.
type incomeSource struct {
	client *client.Client
	name   string
	desc   string
	what   string
	attrs  func() map[string]schema.Attribute
	list   bool
	one    func(context.Context, *client.Client, string) (any, diag.Diagnostics, error)
	all    func(context.Context, *client.Client) (any, diag.Diagnostics, error)
}

func (d *incomeSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + d.name
}

func (d *incomeSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := d.attrs()
	if d.list {
		attrs = map[string]schema.Attribute{"items": schema.ListNestedAttribute{Computed: true, MarkdownDescription: "Oldest first.",
			NestedObject: schema.NestedAttributeObject{Attributes: attrs}}}
	} else {
		attrs["id"] = schema.StringAttribute{Required: true, Validators: []validator.String{idValidator()}, MarkdownDescription: "The identifier."}
	}
	resp.Schema = schema.Schema{MarkdownDescription: d.desc + " The payer is left out: it is made of bank text. " + incomeNote + " Needs the `income:read` grant.", Attributes: attrs}
}

func (d *incomeSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

func (d *incomeSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var value any
	var diags diag.Diagnostics
	var err error
	if d.list {
		value, diags, err = d.all(ctx, d.client)
	} else {
		var id types.String
		if resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("id"), &id)...); resp.Diagnostics.HasError() {
			return
		}
		value, diags, err = d.one(ctx, d.client, id.ValueString())
	}
	if err != nil {
		failIncome(ctx, d.client, "Reading the "+d.what+" failed", err, &resp.Diagnostics)
		return
	}
	if resp.Diagnostics.Append(diags...); resp.Diagnostics.HasError() {
		return
	}
	if d.list {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("items"), value)...)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, value)...)
}

func incomeDataSources() []func() datasource.DataSource {
	income := incomeSource{name: "expected_income", what: "expected income", attrs: incomeItemSchema, desc: "Reads one expected income, or a part of a split salary.",
		one: func(ctx context.Context, c *client.Client, id string) (any, diag.Diagnostics, error) {
			i, err := c.GetIncome(ctx, id)
			return incomeItemFrom(i), nil, err
		}}
	incomes := incomeSource{name: "expected_incomes", what: "expected income", attrs: incomeItemSchema, list: true,
		desc: "Lists expected income, the parts of split salaries among them.",
		all: func(ctx context.Context, c *client.Client) (any, diag.Diagnostics, error) {
			list, err := c.ListIncomes(ctx)
			items := make([]incomeItem, len(list))
			for i, v := range list {
				items[i] = incomeItemFrom(v)
			}
			return items, nil, err
		}}
	split := incomeSource{name: "expected_income_split", what: "split salary", attrs: incomeSplitItemSchema, desc: "Reads one salary paid in parts.",
		one: func(ctx context.Context, c *client.Client, id string) (any, diag.Diagnostics, error) {
			s, err := c.GetIncomeSplit(ctx, id)
			if err != nil {
				return nil, nil, err
			}
			item, diags := incomeSplitItemFrom(ctx, s)
			return item, diags, nil
		}}
	splits := incomeSource{name: "expected_income_splits", what: "split salaries", attrs: incomeSplitItemSchema, list: true, desc: "Lists salaries paid in parts.",
		all: func(ctx context.Context, c *client.Client) (any, diag.Diagnostics, error) {
			list, err := c.ListIncomeSplits(ctx)
			if err != nil {
				return nil, nil, err
			}
			items := make([]incomeSplitItem, len(list))
			var diags diag.Diagnostics
			for i, v := range list {
				item, d := incomeSplitItemFrom(ctx, v)
				diags.Append(d...)
				items[i] = item
			}
			return items, diags, nil
		}}
	var out []func() datasource.DataSource
	for _, s := range []incomeSource{income, incomes, split, splits} {
		out = append(out, func() datasource.DataSource { d := s; return &d })
	}
	return out
}
