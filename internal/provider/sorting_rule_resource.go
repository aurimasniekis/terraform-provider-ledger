package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"golang.org/x/text/unicode/norm"

	"github.com/aurimasniekis/terraform-provider-ledger/internal/client"
)

var (
	_ resource.Resource                   = (*sortingRuleResource)(nil)
	_ resource.ResourceWithConfigure      = (*sortingRuleResource)(nil)
	_ resource.ResourceWithImportState    = (*sortingRuleResource)(nil)
	_ resource.ResourceWithValidateConfig = (*sortingRuleResource)(nil)
)

const sortingGrantNote = "Sorting rule routes need an API token with the administrator-only `sorting:read` and `sorting:write` grants (the words of a rule are parts of bank text)."

type sortingRuleResource struct{ client *client.Client }

// NewSortingRuleResource is the constructor of ledger_sorting_rule.
func NewSortingRuleResource() resource.Resource { return &sortingRuleResource{} }

type sortingRuleModel struct {
	ID             types.String `tfsdk:"id"`
	MerchantID     types.String `tfsdk:"merchant_id"`
	Words          types.String `tfsdk:"words"`
	Direction      types.String `tfsdk:"direction"`
	AmountFrom     types.String `tfsdk:"amount_from"`
	AmountBelow    types.String `tfsdk:"amount_below"`
	AmountCurrency types.String `tfsdk:"amount_currency"`
	CategoryID     types.String `tfsdk:"category_id"`
	LabelIDs       types.Set    `tfsdk:"label_ids"`
	Title          types.String `tfsdk:"title"`
	SetMerchantID  types.String `tfsdk:"set_merchant_id"`
	Enabled        types.Bool   `tfsdk:"enabled"`
	MadeBy         types.String `tfsdk:"made_by"`
	Version        types.Int64  `tfsdk:"version"`
	CreatedAt      types.String `tfsdk:"created_at"`
	UpdatedAt      types.String `tfsdk:"updated_at"`
}

// wordsKey is the form Ledger stores words in: NFC, lower case, single spaces (go-ledger WordsKey).
func wordsKey(s string) string {
	return norm.NFC.String(strings.Join(strings.Fields(strings.ToLower(norm.NFC.String(s))), " "))
}

// sortingRuleModelFrom builds the state; written is the plan or state before, for the forms Ledger rewrites.
func sortingRuleModelFrom(r client.SortingRule, written sortingRuleModel) (sortingRuleModel, diag.Diagnostics) {
	m := sortingRuleModel{
		ID: types.StringValue(r.ID), MerchantID: strOrNull(r.Match.MerchantID), Words: strOrNull(r.Match.Words), Direction: strOrNull(r.Match.Direction),
		AmountFrom: moneyState(r.Match.AmountFrom, written.AmountFrom), AmountBelow: moneyState(r.Match.AmountBelow, written.AmountBelow),
		AmountCurrency: types.StringNull(), CategoryID: strOrNull(r.Set.CategoryID), LabelIDs: types.SetNull(types.StringType),
		Title: strOrNull(r.Set.Title), SetMerchantID: strOrNull(r.Set.MerchantID), Enabled: types.BoolValue(r.Enabled), MadeBy: types.StringValue(r.MadeBy),
		Version: types.Int64Value(r.Version), CreatedAt: types.StringValue(r.CreatedAt), UpdatedAt: types.StringValue(r.UpdatedAt),
	}
	if known(written.Words) && r.Match.Words != nil && wordsKey(written.Words.ValueString()) == *r.Match.Words {
		m.Words = written.Words
	}
	for _, a := range []*client.Money{r.Match.AmountFrom, r.Match.AmountBelow} {
		if a != nil {
			m.AmountCurrency = types.StringValue(a.Currency)
		}
	}
	var diags diag.Diagnostics
	if len(r.Set.LabelIDs) > 0 {
		vals := make([]attr.Value, len(r.Set.LabelIDs))
		for i, id := range r.Set.LabelIDs {
			vals[i] = types.StringValue(id)
		}
		m.LabelIDs, diags = types.SetValue(types.StringType, vals)
	}
	return m, diags
}

func (m sortingRuleModel) input(ctx context.Context, diags *diag.Diagnostics) client.SortingRuleInput {
	cur := m.AmountCurrency.ValueString()
	in := client.SortingRuleInput{
		Match: client.SortingMatch{MerchantID: nullableString(m.MerchantID), Words: nullableString(m.Words), Direction: nullableString(m.Direction),
			AmountFrom: moneyOf(m.AmountFrom, cur), AmountBelow: moneyOf(m.AmountBelow, cur)},
		Set:     client.SortingSet{CategoryID: nullableString(m.CategoryID), Title: nullableString(m.Title), MerchantID: nullableString(m.SetMerchantID)},
		Enabled: m.Enabled.ValueBool(),
	}
	if known(m.LabelIDs) {
		diags.Append(m.LabelIDs.ElementsAs(ctx, &in.Set.LabelIDs, false)...)
		slices.Sort(in.Set.LabelIDs)
	}
	return in
}

func (r *sortingRuleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_sorting_rule"
}

func (r *sortingRuleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A sorting rule: when a payment matches, give it a category, labels, a title or a merchant (go-ledger ADR-0123). " +
			"It matches a merchant **or** words of the bank's text, with an optional direction and amount range. A rule never changes a bank fact, never replaces what a person set " +
			"and changes nothing by itself: it applies to payments that come later, and to stored ones only in a run started in Ledger. " +
			"A rule that is as specific as another, can match the same payment and sets something else is refused (`sorting_rule_conflict`).\n\n" +
			"Ledger also makes rules itself from a person's choices; one imported and changed here becomes a person's rule. Destroying the resource deletes the rule; the values it gave stay. " +
			newerLedgerNote + " " + sortingGrantNote + "\n\nImport with the identifier: `terraform import ledger_sorting_rule.example <id>`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "The Ledger identifier (a ULID).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"merchant_id": schema.StringAttribute{Optional: true,
				Validators:          []validator.String{idValidator(), stringvalidator.ExactlyOneOf(path.MatchRoot("merchant_id"), path.MatchRoot("words"))},
				MarkdownDescription: "Match payments of this merchant. Set this or `words`."},
			"words": schema.StringAttribute{Optional: true, Validators: []validator.String{stringvalidator.UTF8LengthBetween(3, 200)},
				MarkdownDescription: "Match these whole words of the bank's text, 3 to 200 characters, ignoring case (Ledger stores them in lower case with single spaces). " +
					"Set this or `merchant_id`. What you write here is kept in the Terraform state."},
			"direction": schema.StringAttribute{Optional: true, Validators: []validator.String{stringvalidator.OneOf("in", "out")},
				MarkdownDescription: "Only money `in` or only money `out`; both when unset."},
			"amount_from": schema.StringAttribute{Optional: true, Validators: []validator.String{nonNegDecimalValidator()},
				MarkdownDescription: "From this amount, included, compared without its sign. An exact decimal string in `amount_currency`."},
			"amount_below": schema.StringAttribute{Optional: true, Validators: []validator.String{positiveDecimalValidator()},
				MarkdownDescription: "Below this amount, not included. An exact decimal string in `amount_currency`."},
			"amount_currency": schema.StringAttribute{Optional: true, Validators: []validator.String{currencyValidator()},
				MarkdownDescription: "The ISO 4217 currency of `amount_from` and `amount_below`; required with either."},
			"category_id": schema.StringAttribute{Optional: true, Validators: []validator.String{idValidator()}, MarkdownDescription: "The category to give."},
			"label_ids": schema.SetAttribute{Optional: true, ElementType: types.StringType,
				Validators:          []validator.Set{setvalidator.SizeBetween(1, 20), setvalidator.ValueStringsAre(idValidator())},
				MarkdownDescription: "The labels to give, 1 to 20."},
			"title": schema.StringAttribute{Optional: true, Validators: []validator.String{normalisedNameValidator{max: 120}}, MarkdownDescription: "The title to give, at most 120 characters."},
			"set_merchant_id": schema.StringAttribute{Optional: true, Validators: []validator.String{idValidator()},
				MarkdownDescription: "The merchant to give. Only for a rule that matches `words`."},
			"enabled": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				MarkdownDescription: "Whether the rule applies. Defaults to `true`."},
			"made_by": schema.StringAttribute{Computed: true, MarkdownDescription: "`person`, or `learned` when Ledger made it from a choice."},
			"version": schema.Int64Attribute{Computed: true, MarkdownDescription: "The optimistic-concurrency version."},
			"created_at": schema.StringAttribute{Computed: true, MarkdownDescription: "When it was created (RFC 3339, UTC).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"updated_at": schema.StringAttribute{Computed: true, MarkdownDescription: "When it last changed (RFC 3339, UTC)."},
		},
	}
}

func (r *sortingRuleResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m sortingRuleModel
	if resp.Diagnostics.Append(req.Config.Get(ctx, &m)...); resp.Diagnostics.HasError() {
		return
	}
	// An unknown value counts as written: it is judged when it is known.
	ranged := !m.AmountFrom.IsNull() || !m.AmountBelow.IsNull()
	if ranged && m.AmountCurrency.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("amount_currency"), "Missing amount_currency", "amount_from and amount_below need their currency.")
	}
	if !ranged && known(m.AmountCurrency) {
		resp.Diagnostics.AddAttributeError(path.Root("amount_currency"), "amount_currency without an amount", "Remove it, or set amount_from or amount_below.")
	}
	if m.CategoryID.IsNull() && m.LabelIDs.IsNull() && m.Title.IsNull() && m.SetMerchantID.IsNull() {
		resp.Diagnostics.AddError("The rule gives nothing", "Set category_id, label_ids, title or set_merchant_id.")
	}
	if known(m.SetMerchantID) && m.Words.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("set_merchant_id"), "Only for a rule with words", "A rule that matches a merchant cannot give another one.")
	}
}

func (r *sortingRuleResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

func (r *sortingRuleResource) set(ctx context.Context, state interface {
	Set(context.Context, any) diag.Diagnostics
}, rule client.SortingRule, written sortingRuleModel, diags *diag.Diagnostics) {
	m, d := sortingRuleModelFrom(rule, written)
	diags.Append(d...)
	diags.Append(state.Set(ctx, m)...)
}

func (r *sortingRuleResource) fail(ctx context.Context, summary string, err error, diags *diag.Diagnostics) {
	if lacksFeature(ctx, r.client, err, "/sorting-rules", "sorting rules", diags) {
		return
	}
	detail := err.Error()
	switch {
	case client.IsVersionConflict(err):
		detail = versionConflictDetail(err)
	case client.HasCode(err, client.CodeSortingRuleConflict):
		detail += " Another rule is as specific, can match the same payment and sets something else: change one of the two."
	case client.IsForbidden(err):
		detail += " " + sortingGrantNote
	}
	diags.AddError(summary, detail)
}

func (r *sortingRuleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan sortingRuleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	in := plan.input(ctx, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	rule, err := r.client.CreateSortingRule(ctx, in)
	if err != nil {
		r.fail(ctx, "Creating the sorting rule failed", err, &resp.Diagnostics)
		return
	}
	r.set(ctx, &resp.State, rule, plan, &resp.Diagnostics)
}

func (r *sortingRuleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st sortingRuleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	rule, err := r.client.GetSortingRule(ctx, st.ID.ValueString())
	if err != nil {
		if client.IsNotFound(err) && !lacksFeature(ctx, r.client, err, "/sorting-rules", "sorting rules", &resp.Diagnostics) {
			resp.State.RemoveResource(ctx)
			return
		}
		if !resp.Diagnostics.HasError() {
			r.fail(ctx, "Reading the sorting rule failed", err, &resp.Diagnostics)
		}
		return
	}
	r.set(ctx, &resp.State, rule, st, &resp.Diagnostics)
}

func (r *sortingRuleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, st sortingRuleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	in := plan.input(ctx, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	rule, err := r.client.UpdateSortingRule(ctx, st.ID.ValueString(), st.Version.ValueInt64(), in)
	if err != nil {
		r.fail(ctx, "Updating the sorting rule failed", err, &resp.Diagnostics)
		return
	}
	r.set(ctx, &resp.State, rule, plan, &resp.Diagnostics)
}

func (r *sortingRuleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st sortingRuleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.client.DeleteSortingRule(ctx, st.ID.ValueString(), st.Version.ValueInt64())
	if err == nil {
		return
	}
	if client.IsNotFound(err) && !lacksFeature(ctx, r.client, err, "/sorting-rules", "sorting rules", &resp.Diagnostics) {
		return
	}
	if !resp.Diagnostics.HasError() {
		r.fail(ctx, "Deleting the sorting rule failed", err, &resp.Diagnostics)
	}
}

func (r *sortingRuleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !client.ValidID(req.ID) {
		resp.Diagnostics.AddError("Invalid import identifier",
			fmt.Sprintf("Expected the Ledger identifier of the sorting rule (a 26-character upper-case ULID), got %q.", req.ID))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
