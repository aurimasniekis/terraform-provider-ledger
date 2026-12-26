package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/aurimasniekis/terraform-provider-ledger/internal/client"
)

type accountPurposesDataSource struct{ client *client.Client }

type accountPurposeItemModel struct {
	Purpose             types.String `tfsdk:"purpose"`
	CountsTowardBalance types.Bool   `tfsdk:"counts_toward_balance"`
	Owed                types.Bool   `tfsdk:"owed"`
	IsDefault           types.Bool   `tfsdk:"is_default"`
	Version             types.Int64  `tfsdk:"version"`
	SetAt               types.String `tfsdk:"set_at"`
}

type accountPurposesModel struct {
	Items []accountPurposeItemModel `tfsdk:"items"`
}

var _ datasource.DataSourceWithConfigure = (*accountPurposesDataSource)(nil)

// NewAccountPurposesDataSource is the constructor of ledger_bank_account_purposes.
func NewAccountPurposesDataSource() datasource.DataSource { return &accountPurposesDataSource{} }

func (d *accountPurposesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_bank_account_purposes"
}

func (d *accountPurposesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Every account purpose, in Ledger's display order, with whether its accounts count toward the outlook's balance. " +
			"The outlook is never a guarantee of money that is safe to spend. Needs the `connections:read` grant.",
		Attributes: map[string]schema.Attribute{
			"items": schema.ListNestedAttribute{
				Computed: true, MarkdownDescription: "The purposes.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"purpose":               schema.StringAttribute{Computed: true, MarkdownDescription: "The purpose."},
					"counts_toward_balance": schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether its accounts count toward the balance."},
					"owed":                  schema.BoolAttribute{Computed: true, MarkdownDescription: "True for money owed, which never counts."},
					"is_default":            schema.BoolAttribute{Computed: true, MarkdownDescription: "True while no setting is stored."},
					"version":               schema.Int64Attribute{Computed: true, MarkdownDescription: "The stored setting's version; empty for a default."},
					"set_at":                schema.StringAttribute{Computed: true, MarkdownDescription: "When it was set (RFC 3339, UTC); empty for a default."},
				}},
			},
		},
	}
}

func (d *accountPurposesDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

func (d *accountPurposesDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	all, err := d.client.ListAccountPurposeSettings(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Reading the account purposes failed", purposeErrDetail(err, "connections:read"))
		return
	}
	m := accountPurposesModel{Items: []accountPurposeItemModel{}}
	for _, s := range all {
		m.Items = append(m.Items, accountPurposeItemModel{
			Purpose: types.StringValue(s.Purpose), CountsTowardBalance: types.BoolValue(s.CountsTowardBalance), Owed: types.BoolValue(s.Owed),
			IsDefault: types.BoolValue(s.Default), Version: int64OrNull(s.Version), SetAt: types.StringPointerValue(s.SetAt),
		})
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}
