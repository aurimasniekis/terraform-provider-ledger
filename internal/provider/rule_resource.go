package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/aurimasniekis/terraform-provider-ledger/internal/client"
)

var (
	_ resource.Resource                = (*ruleResource)(nil)
	_ resource.ResourceWithConfigure   = (*ruleResource)(nil)
	_ resource.ResourceWithImportState = (*ruleResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*ruleResource)(nil)
)

const ruleGrantNote = "Rule routes need an API token with the administrator-only `rules:read` and `rules:write` grants (an expression can hold bank-text fragments such as a payee name)."

const ruleSensitiveNote = "**Confirming is a sensitive write.** Creating a confirming rule, making a rule confirming, changing the expression, purpose or priority of a confirming rule, enabling one and unarchiving one let the rule act on payments without a person, so Ledger needs **the root token of the root account** (`root_token_required`) or, from a session, a recent sign-in (`reauthentication_required`). Configure the provider with the root token for those changes; every other change needs only the `rules:write` grant: a rule that is not confirming, archiving, deleting, and turning `confirming` off, even in the same apply as an unarchive or a change of expression, purpose or priority (the provider sends `confirming = false` first and alone, so the rest then meets a rule that is not confirming)."

// ruleExpressionLanguage is shared by the resource and the data sources' documentation.
const ruleExpressionLanguage = "The expression is plain text: a boolean over `tx` (`amount`, `currency`, `date`, `status`, `description`, `counterparty`) and `occ` (`commitment`, `amount`, `currency`, `due_date`, `planned_date`). " +
	"Amounts are strings compared with `decimal_cmp(a, b)`, never numbers. Allowed: `and or not`, comparisons, `contains startsWith endsWith in matches`, the conditional operator, and the functions `lowercase`, `decimal_cmp` and `days_between`; nothing else. At most 1000 bytes."

type ruleResource struct{ client *client.Client }

// NewRuleResource is the resource constructor.
func NewRuleResource() resource.Resource { return &ruleResource{} }

type ruleModel struct {
	ID         types.String `tfsdk:"id"`
	Name       types.String `tfsdk:"name"`
	Expression types.String `tfsdk:"expression"`
	Purpose    types.String `tfsdk:"purpose"`
	Confirming types.Bool   `tfsdk:"confirming"`
	Priority   types.Int64  `tfsdk:"priority"`
	Enabled    types.Bool   `tfsdk:"enabled"`
	Archived   types.Bool   `tfsdk:"archived"`
	Version    types.Int64  `tfsdk:"version"`
	ArchivedAt types.String `tfsdk:"archived_at"`
	CreatedAt  types.String `tfsdk:"created_at"`
	UpdatedAt  types.String `tfsdk:"updated_at"`
}

func (r *ruleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_rule"
}

func (r *ruleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An optional matching rule. A rule tells Ledger which bank transactions probably pay which commitment, beyond what the built-in matching sees. " +
			"**A rule only suggests**: it never relaxes a safeguard, and a description is never proof of a payment. A rule marked `confirming` only lets Ledger confirm the matches *that rule* made, through the same safeguards (currency, exact amount, booked transaction, date, exactly one candidate on each side); everything ambiguous stays in the review queue. " +
			ruleExpressionLanguage + " A compile error (an unknown function, a float literal, a pattern that is too large) is reported on `expression` with its line and column, at plan time when the provider can reach Ledger and always at apply.\n\n" +
			"Destroying the resource **deletes** the rule: the suggestions it made stay and become unattributed, so the built-in checks then decide them. To keep the rule (and its history) but stop it acting, set `archived = true` or `enabled = false` instead. " +
			ruleGrantNote + "\n\n" + ruleSensitiveNote + "\n\nImport with the identifier: `terraform import ledger_rule.example <id>`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "The Ledger identifier (a ULID).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"name": schema.StringAttribute{Required: true, Validators: []validator.String{normalisedNameValidator{max: 120}},
				MarkdownDescription: "The rule's name, 1 to 120 characters, unique ignoring case (archived rules count). It is what a suggestion's reason shows, never the expression. " +
					"Ledger trims it and collapses white space, so write it that way."},
			"expression": schema.StringAttribute{Required: true,
				MarkdownDescription: ruleExpressionLanguage + " Leading and trailing white space is ignored (Ledger trims it)."},
			"purpose": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("matching"),
				Validators:          []validator.String{stringvalidator.OneOf("matching")},
				MarkdownDescription: "What the rule is for. Only `matching` exists (nothing evaluates categorisation rules yet). Defaults to `matching`."},
			"confirming": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "Whether Ledger may confirm the matches this rule made when every safeguard passes. A sensitive write: see above. Defaults to `false`."},
			"priority": schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(100),
				Validators:          []validator.Int64{int64validator.Between(0, 1000)},
				MarkdownDescription: "Rules are evaluated in ascending priority (0 to 1000), then by identifier; for a rule-only match the first matching rule is named. Defaults to `100`."},
			"enabled": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				MarkdownDescription: "Whether the rule is evaluated. A disabled rule stays stored; the suggestions it made are dropped at the next matching run. Defaults to `true`."},
			"archived": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "Whether the rule is archived: kept, never evaluated, its name still taken. Archiving is an ordinary `rules:write` write; unarchiving a confirming rule is sensitive. Defaults to `false`."},
			"version":     schema.Int64Attribute{Computed: true, MarkdownDescription: "The optimistic-concurrency version. Changes are sent against the version Terraform last read; a stale one fails instead of overwriting."},
			"archived_at": schema.StringAttribute{Computed: true, MarkdownDescription: "When it was archived (RFC 3339, UTC), or null."},
			"created_at": schema.StringAttribute{Computed: true, MarkdownDescription: "When it was created (RFC 3339, UTC).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"updated_at": schema.StringAttribute{Computed: true, MarkdownDescription: "When it last changed (RFC 3339, UTC)."},
		},
	}
}

func (r *ruleResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

// ruleModelFrom builds the state from the API's rule. Ledger trims an expression, so a configured expression that only
// differs by surrounding white space (a heredoc ends in a newline) is kept as written: it is the same expression.
func ruleModelFrom(m client.MatchingRule, written types.String) ruleModel {
	expr := types.StringValue(m.Expression)
	if !written.IsNull() && !written.IsUnknown() && strings.TrimSpace(written.ValueString()) == m.Expression {
		expr = written
	}
	return ruleModel{ID: types.StringValue(m.ID), Name: types.StringValue(m.Name), Expression: expr, Purpose: types.StringValue(m.Purpose),
		Confirming: types.BoolValue(m.Confirming), Priority: types.Int64Value(m.Priority), Enabled: types.BoolValue(m.Enabled),
		Archived: types.BoolValue(m.Archived), Version: types.Int64Value(m.Version), ArchivedAt: strOrNull(m.ArchivedAt),
		CreatedAt: types.StringValue(m.CreatedAt), UpdatedAt: types.StringValue(m.UpdatedAt)}
}

// isRuleCompileError reports whether err is the API's refusal of an expression (400 validation_failed on expression).
func isRuleCompileError(err error) bool {
	var ae *client.APIError
	return errors.As(err, &ae) && ae.Status == http.StatusBadRequest && ae.Code == client.CodeValidationFailed && ae.FieldMessage("expression") != ""
}

// ruleDetail explains the refusals a rule write can meet, in the terms of this resource.
func ruleDetail(err error) string {
	detail := err.Error()
	var ae *client.APIError
	if !errors.As(err, &ae) {
		return detail
	}
	switch {
	case client.IsVersionConflict(err):
		return versionConflictDetail(err)
	case ae.Code == client.CodeRootTokenRequired:
		return detail + " Creating or changing a confirming rule lets it confirm payments without a person, so it is a sensitive write: configure the provider with the root token of the root account. " +
			"Changes to a rule that is not confirming, archiving, deleting and turning confirming off (the provider sends that first, so the rest of the same apply is not sensitive) do not need it."
	case ae.Code == client.CodeReauthenticationRequired:
		return detail + " A sensitive rule write needs a recent sign-in when sent from a session; the provider uses an API token, so use the root token of the root account."
	case ae.Code == client.CodeDuplicateName:
		return detail + " Rule names are unique ignoring case, and archived rules keep theirs. Rename the rule, or import the existing one."
	case ae.Status == http.StatusForbidden:
		return detail + " The token needs the rules:read and rules:write grants, which only administrators have."
	}
	return detail
}

func (r *ruleResource) addErr(diags interface {
	AddError(string, string)
	AddAttributeError(path.Path, string, string)
}, summary string, err error) {
	if isRuleCompileError(err) {
		var ae *client.APIError
		_ = errors.As(err, &ae)
		diags.AddAttributeError(path.Root("expression"), "The expression does not compile", ae.FieldMessage("expression"))
		return
	}
	diags.AddError(summary, ruleDetail(err))
}

// ModifyPlan compiles a new or changed expression through Ledger's dry-run route so that a mistake shows at plan time
// with its line and column. It is best effort: when the provider cannot reach Ledger, the token lacks rules:write or
// anything else goes wrong, the plan stays quiet and apply reports the same error. Nothing is stored.
func (r *ruleResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if r.client == nil || req.Plan.Raw.IsNull() {
		return
	}
	var plan ruleModel
	if resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...); resp.Diagnostics.HasError() {
		return
	}
	if plan.Expression.IsNull() || plan.Expression.IsUnknown() {
		return
	}
	if !req.State.Raw.IsNull() {
		var st ruleModel
		if d := req.State.Get(ctx, &st); !d.HasError() && st.Expression.ValueString() == plan.Expression.ValueString() {
			return
		}
	}
	if err := r.client.CheckRuleExpression(ctx, plan.Expression.ValueString()); err != nil && isRuleCompileError(err) {
		r.addErr(&resp.Diagnostics, "", err)
	}
}

func (r *ruleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan ruleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	m, err := r.client.CreateRule(ctx, client.NewMatchingRule{Name: plan.Name.ValueString(), Expression: plan.Expression.ValueString(),
		Purpose: plan.Purpose.ValueString(), Confirming: plan.Confirming.ValueBool(), Priority: plan.Priority.ValueInt64(), Enabled: plan.Enabled.ValueBool()})
	if err != nil {
		r.addErr(&resp.Diagnostics, "Creating the rule failed", err)
		return
	}
	// Track the created rule first so a failed archive step leaves it in state (Terraform then taints it).
	resp.Diagnostics.Append(resp.State.Set(ctx, ruleModelFrom(m, plan.Expression))...)
	if plan.Archived.ValueBool() {
		a, err := r.client.ArchiveRule(ctx, m.ID, m.Version)
		if err != nil {
			resp.Diagnostics.AddError("Archiving the new rule failed", "It was created but is not archived. "+ruleDetail(err))
			return
		}
		resp.Diagnostics.Append(resp.State.Set(ctx, ruleModelFrom(a, plan.Expression))...)
	}
}

func (r *ruleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st ruleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	m, err := r.client.GetRule(ctx, st.ID.ValueString())
	if err != nil {
		if client.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Reading the rule failed", ruleDetail(err))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, ruleModelFrom(m, st.Expression))...)
}

func (r *ruleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, st ruleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id, version := st.ID.ValueString(), st.Version.ValueInt64()
	var cur *client.MatchingRule
	step := func(m client.MatchingRule, err error, what string) bool {
		if err != nil {
			r.addErr(&resp.Diagnostics, what, err)
			return false
		}
		cur, version = &m, m.Version
		return true
	}
	wantArchived, haveArchived := plan.Archived.ValueBool(), st.Archived.ValueBool()
	// Turning confirming off goes first and alone: the end state is non-confirming, so nothing is widened, and the
	// steps after it (unarchive, a change of expression, priority or purpose) then meet a rule that is not confirming
	// and need no root token.
	confirmingOff := st.Confirming.ValueBool() && !plan.Confirming.ValueBool()
	if confirmingOff {
		m, err := r.client.UpdateRule(ctx, id, version, map[string]any{"confirming": false})
		if !step(m, err, "Turning confirming off failed") {
			return
		}
	}
	// Then unarchive, and archive last, so the other members are written to a rule in the state the plan wants.
	if haveArchived && !wantArchived {
		m, err := r.client.UnarchiveRule(ctx, id, version)
		if !step(m, err, "Unarchiving the rule failed") {
			return
		}
	}
	patch := map[string]any{}
	if plan.Name.ValueString() != st.Name.ValueString() {
		patch["name"] = plan.Name.ValueString()
	}
	if strings.TrimSpace(plan.Expression.ValueString()) != strings.TrimSpace(st.Expression.ValueString()) {
		patch["expression"] = plan.Expression.ValueString()
	}
	if plan.Purpose.ValueString() != st.Purpose.ValueString() {
		patch["purpose"] = plan.Purpose.ValueString()
	}
	if plan.Confirming.ValueBool() && !st.Confirming.ValueBool() { // turning it off was sent first
		patch["confirming"] = plan.Confirming.ValueBool()
	}
	if plan.Priority.ValueInt64() != st.Priority.ValueInt64() {
		patch["priority"] = plan.Priority.ValueInt64()
	}
	if plan.Enabled.ValueBool() != st.Enabled.ValueBool() {
		patch["enabled"] = plan.Enabled.ValueBool()
	}
	if len(patch) > 0 {
		m, err := r.client.UpdateRule(ctx, id, version, patch)
		if !step(m, err, "Updating the rule failed") {
			return
		}
	}
	if !haveArchived && wantArchived {
		m, err := r.client.ArchiveRule(ctx, id, version)
		if !step(m, err, "Archiving the rule failed") {
			return
		}
	}
	if cur == nil {
		m, err := r.client.GetRule(ctx, id)
		if !step(m, err, "Reading the rule failed") {
			return
		}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, ruleModelFrom(*cur, plan.Expression))...)
}

func (r *ruleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st ruleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.client.DeleteRule(ctx, st.ID.ValueString(), st.Version.ValueInt64())
	if err != nil && !client.IsNotFound(err) {
		resp.Diagnostics.AddError("Deleting the rule failed", ruleDetail(err))
	}
}

func (r *ruleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !client.ValidID(req.ID) {
		resp.Diagnostics.AddError("Invalid import identifier",
			fmt.Sprintf("Expected the Ledger identifier of the rule (a 26-character upper-case ULID), got %q.", req.ID))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
