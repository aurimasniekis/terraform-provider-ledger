package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/aurimasniekis/terraform-provider-ledger/internal/client"
)

var (
	_ datasource.DataSource              = (*deploymentSettingsDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*deploymentSettingsDataSource)(nil)
)

// deploymentSettingsDataSource is the read-only view of the configuration-only settings (go-ledger ADR-0066 point 2).
type deploymentSettingsDataSource struct{ client *client.Client }

// NewDeploymentSettingsDataSource is the data source constructor.
func NewDeploymentSettingsDataSource() datasource.DataSource { return &deploymentSettingsDataSource{} }

type deploymentSettingModel struct {
	Key    types.String `tfsdk:"key"`
	Source types.String `tfsdk:"source"`
	Value  types.String `tfsdk:"value"`
	Set    types.Bool   `tfsdk:"set"`
}

var deploymentSettingType = map[string]attr.Type{"key": types.StringType, "source": types.StringType, "value": types.StringType, "set": types.BoolType}

type deploymentSettingsModel struct {
	ID       types.String `tfsdk:"id"`
	Settings types.List   `tfsdk:"settings"`
	Values   types.Map    `tfsdk:"values"`
}

func (d *deploymentSettingsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_deployment_settings"
}

func (d *deploymentSettingsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The **deployment settings** of Ledger, read-only: the keys that only Ledger's own configuration (flags, environment, `.env`, YAML) can set, such as the database path, the listeners and timeouts, trusted proxies, the log format and the keys that name a secret file. " +
			"They are not writable through the Management API and Terraform does not manage them; this data source shows what is in force and which configuration layer set it, so a configuration can depend on or check them. " +
			"Secrets, secret-file paths and application identifiers are shown only as set or unset, never as a value. The matching windows and other fixed policy are code constants and are not listed.\n\n" +
			"Needs an API token with the `settings:read` grant.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "Always `deployment`."},
			"settings": schema.ListAttribute{Computed: true, ElementType: types.ObjectType{AttrTypes: deploymentSettingType},
				MarkdownDescription: "Every deployment setting, in the order Ledger lists them. `key` is the configuration key; `source` is `default`, `yaml`, `environment`, `dotenv`, `flag` or `file`; " +
					"`value` is the effective value (text for a string, number or boolean, JSON for anything else), null when Ledger withholds it; `set` says whether a withheld value exists, and is null when the value is shown."},
			"values": schema.MapAttribute{Computed: true, ElementType: types.StringType,
				MarkdownDescription: "The shown values by configuration key, for direct lookup: `data.ledger_deployment_settings.this.values[\"http.listen\"]`."},
		},
	}
}

func (d *deploymentSettingsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

// renderDeploymentValue shows a string, number or boolean as text and anything else as compact JSON.
func renderDeploymentValue(raw json.RawMessage) types.String {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return types.StringNull()
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return types.StringValue(s)
	}
	var buf bytes.Buffer
	if json.Compact(&buf, raw) != nil {
		return types.StringValue(string(raw))
	}
	return types.StringValue(buf.String())
}

func (d *deploymentSettingsDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	items, err := d.client.GetDeploymentSettings(ctx)
	if err != nil {
		detail := err.Error()
		if client.IsForbidden(err) {
			detail += " The token needs the settings:read grant."
		}
		resp.Diagnostics.AddError("Reading the deployment settings failed", detail)
		return
	}
	objs := make([]attr.Value, 0, len(items))
	values := map[string]attr.Value{}
	keys := make([]string, 0, len(items))
	for _, it := range items {
		v := renderDeploymentValue(it.Value)
		set := types.BoolNull()
		if it.Set != nil {
			set = types.BoolValue(*it.Set)
		}
		objs = append(objs, types.ObjectValueMust(deploymentSettingType, map[string]attr.Value{
			"key": types.StringValue(it.Key), "source": types.StringValue(it.Source), "value": v, "set": set}))
		if !v.IsNull() {
			values[it.Key] = v
			keys = append(keys, it.Key)
		}
	}
	sort.Strings(keys)
	resp.Diagnostics.Append(resp.State.Set(ctx, deploymentSettingsModel{
		ID:       types.StringValue("deployment"),
		Settings: types.ListValueMust(types.ObjectType{AttrTypes: deploymentSettingType}, objs),
		Values:   types.MapValueMust(types.StringType, values),
	})...)
}
