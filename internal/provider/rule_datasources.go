package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/aurimasniekis/terraform-provider-ledger/internal/client"
)

var (
	_ datasource.DataSource              = (*ruleDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*ruleDataSource)(nil)
	_ datasource.DataSource              = (*rulesDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*rulesDataSource)(nil)
)

var ruleAttrTypes = map[string]attr.Type{
	"id": types.StringType, "name": types.StringType, "expression": types.StringType, "purpose": types.StringType,
	"confirming": types.BoolType, "priority": types.Int64Type, "enabled": types.BoolType, "archived": types.BoolType,
	"archived_at": types.StringType, "version": types.Int64Type, "created_at": types.StringType, "updated_at": types.StringType,
}

func ruleValue(m client.MatchingRule) (attr.Value, diag.Diagnostics) {
	return types.ObjectValue(ruleAttrTypes, map[string]attr.Value{
		"id": types.StringValue(m.ID), "name": types.StringValue(m.Name), "expression": types.StringValue(m.Expression), "purpose": types.StringValue(m.Purpose),
		"confirming": types.BoolValue(m.Confirming), "priority": types.Int64Value(m.Priority), "enabled": types.BoolValue(m.Enabled),
		"archived": types.BoolValue(m.Archived), "archived_at": strOrNull(m.ArchivedAt), "version": types.Int64Value(m.Version),
		"created_at": types.StringValue(m.CreatedAt), "updated_at": types.StringValue(m.UpdatedAt)})
}

func ruleItemSchema() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"id":          schema.StringAttribute{Computed: true, MarkdownDescription: "The Ledger identifier."},
		"name":        schema.StringAttribute{Computed: true, MarkdownDescription: "The rule's name."},
		"expression":  schema.StringAttribute{Computed: true, MarkdownDescription: "The expression, as Ledger stores it (trimmed)."},
		"purpose":     schema.StringAttribute{Computed: true, MarkdownDescription: "What the rule is for (`matching`)."},
		"confirming":  schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether Ledger may confirm the matches this rule made when every safeguard passes."},
		"priority":    schema.Int64Attribute{Computed: true, MarkdownDescription: "The evaluation order (0 to 1000, ascending)."},
		"enabled":     schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether the rule is evaluated."},
		"archived":    schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether it is archived."},
		"archived_at": schema.StringAttribute{Computed: true, MarkdownDescription: "When it was archived (RFC 3339, UTC), or null."},
		"version":     schema.Int64Attribute{Computed: true, MarkdownDescription: "The optimistic-concurrency version."},
		"created_at":  schema.StringAttribute{Computed: true, MarkdownDescription: "When it was created (RFC 3339, UTC)."},
		"updated_at":  schema.StringAttribute{Computed: true, MarkdownDescription: "When it last changed (RFC 3339, UTC)."},
	}
}

// ---- ledger_rule ----

type ruleDataSource struct{ client *client.Client }

// NewRuleDataSource is the data source constructor.
func NewRuleDataSource() datasource.DataSource { return &ruleDataSource{} }

func (d *ruleDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_rule"
}

func (d *ruleDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := ruleItemSchema()
	attrs["id"] = schema.StringAttribute{Optional: true, Computed: true,
		MarkdownDescription: "The Ledger identifier. Set `id` or `name`, not both.",
		Validators:          []validator.String{idValidator(), stringvalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("name"))}}
	attrs["name"] = schema.StringAttribute{Optional: true, Computed: true,
		MarkdownDescription: "The rule's name, matched ignoring case and repeated white space (as Ledger's uniqueness is); it is returned as written. Archived rules are found too. Set `id` or `name`, not both."}
	resp.Schema = schema.Schema{MarkdownDescription: "Reads one Ledger matching rule by identifier or by name. " + ruleGrantNote, Attributes: attrs}
}

func (d *ruleDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

func (d *ruleDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var id, name types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("id"), &id)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("name"), &name)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var found client.MatchingRule
	if !id.IsNull() {
		m, err := d.client.GetRule(ctx, id.ValueString())
		if err != nil {
			if client.IsNotFound(err) {
				resp.Diagnostics.AddAttributeError(path.Root("id"), "No such rule", "Ledger has no rule with that identifier.")
				return
			}
			resp.Diagnostics.AddError("Reading the rule failed", ruleDetail(err))
			return
		}
		found = m
	} else {
		items, err := d.client.ListRules(ctx, true)
		if err != nil {
			resp.Diagnostics.AddError("Looking up the rule failed", ruleDetail(err))
			return
		}
		var matches []client.MatchingRule
		for _, it := range items {
			if ruleNameKey(it.Name) == ruleNameKey(name.ValueString()) {
				matches = append(matches, it)
			}
		}
		switch len(matches) {
		case 0:
			resp.Diagnostics.AddAttributeError(path.Root("name"), "No such rule", "Ledger has no rule with that name.")
			return
		case 1:
			found = matches[0]
		default:
			resp.Diagnostics.AddAttributeError(path.Root("name"), "Ambiguous rule name",
				fmt.Sprintf("%d rules share that name; look one up by id.", len(matches)))
			return
		}
	}
	set := func(n string, v any) { resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(n), v)...) }
	set("id", found.ID)
	// A configured value must come back unchanged, so a name typed in another case is kept as written.
	if name.IsNull() {
		set("name", found.Name)
	} else {
		set("name", name)
	}
	set("expression", found.Expression)
	set("purpose", found.Purpose)
	set("confirming", found.Confirming)
	set("priority", found.Priority)
	set("enabled", found.Enabled)
	set("archived", found.Archived)
	set("archived_at", strOrNull(found.ArchivedAt))
	set("version", found.Version)
	set("created_at", found.CreatedAt)
	set("updated_at", found.UpdatedAt)
}

// ruleNameKey is Ledger's NameKey for a rule name: white space collapsed and trimmed, case folded. A name typed with
// repeated spaces or in another case finds the rule, as it does when Ledger enforces uniqueness.
func ruleNameKey(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

// ---- ledger_rules ----

type rulesDataSource struct{ client *client.Client }

// NewRulesDataSource is the data source constructor.
func NewRulesDataSource() datasource.DataSource { return &rulesDataSource{} }

func (d *rulesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_rules"
}

func (d *rulesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Lists Ledger matching rules: the active ones in identifier order, then the archived ones when asked. " + ruleGrantNote,
		Attributes: map[string]schema.Attribute{
			"include_archived": schema.BoolAttribute{Optional: true,
				MarkdownDescription: "List archived rules too (after the active ones). Only active rules are listed when unset or `false`."},
			"items": schema.ListNestedAttribute{Computed: true, MarkdownDescription: "The rules.",
				NestedObject: schema.NestedAttributeObject{Attributes: ruleItemSchema()}},
		},
	}
}

func (d *rulesDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

func (d *rulesDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var include types.Bool
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("include_archived"), &include)...)
	if resp.Diagnostics.HasError() {
		return
	}
	items, err := d.client.ListRules(ctx, include.ValueBool())
	if err != nil {
		resp.Diagnostics.AddError("Listing rules failed", ruleDetail(err))
		return
	}
	vals := make([]attr.Value, 0, len(items))
	for _, it := range items {
		v, diags := ruleValue(it)
		resp.Diagnostics.Append(diags...)
		vals = append(vals, v)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	list, diags := types.ListValue(types.ObjectType{AttrTypes: ruleAttrTypes}, vals)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("items"), list)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("include_archived"), include)...)
}
