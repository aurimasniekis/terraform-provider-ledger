package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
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
	_ resource.Resource                   = (*incomeResource)(nil)
	_ resource.ResourceWithConfigure      = (*incomeResource)(nil)
	_ resource.ResourceWithImportState    = (*incomeResource)(nil)
	_ resource.ResourceWithValidateConfig = (*incomeResource)(nil)
)

type incomeResource struct{ client *client.Client }

// NewIncomeResource is the constructor of ledger_expected_income.
func NewIncomeResource() resource.Resource { return &incomeResource{} }

type incomeScheduleModel struct {
	Kind    types.String `tfsdk:"kind"`
	Every   types.Int64  `tfsdk:"every"`
	Day     types.Int64  `tfsdk:"day"`
	Weekend types.String `tfsdk:"weekend"`
}

type incomeModel struct {
	ID            types.String         `tfsdk:"id"`
	Name          types.String         `tfsdk:"name"`
	Amount        types.String         `tfsdk:"amount"`
	Currency      types.String         `tfsdk:"currency"`
	AmountKind    types.String         `tfsdk:"amount_kind"`
	AccountID     types.String         `tfsdk:"account_id"`
	Schedule      *incomeScheduleModel `tfsdk:"schedule"`
	StartDate     types.String         `tfsdk:"start_date"`
	EndDate       types.String         `tfsdk:"end_date"`
	PayerKey      types.String         `tfsdk:"payer_key"`
	StartsStretch types.Bool           `tfsdk:"starts_stretch"`
	Notes         types.String         `tfsdk:"notes"`
	Version       types.Int64          `tfsdk:"version"`
	CreatedAt     types.String         `tfsdk:"created_at"`
	UpdatedAt     types.String         `tfsdk:"updated_at"`
}

// incomeModelFrom builds the state. written is what was planned or is in state: an amount that is the same number keeps
// its written form.
func incomeModelFrom(i client.Income, written incomeModel) incomeModel {
	return incomeModel{
		ID: types.StringValue(i.ID), Name: types.StringValue(i.Name), Amount: decimalState(i.Amount.Amount, written.Amount),
		Currency: types.StringValue(i.Amount.Currency), AmountKind: types.StringValue(i.AmountKind), AccountID: strOrNull(i.AccountID),
		Schedule: &incomeScheduleModel{Kind: types.StringValue(i.Schedule.Kind), Every: types.Int64Value(i.Schedule.Every),
			Day: int64OrNull(i.Schedule.Day), Weekend: types.StringValue(i.Schedule.Weekend)},
		StartDate: types.StringValue(i.StartDate), EndDate: strOrNull(i.EndDate), PayerKey: strOrNull(i.PayerKey),
		StartsStretch: types.BoolValue(i.StartsStretch), Notes: strOrNull(i.Notes),
		Version: types.Int64Value(i.Version), CreatedAt: types.StringValue(i.CreatedAt), UpdatedAt: types.StringValue(i.UpdatedAt),
	}
}

func (s incomeScheduleModel) input() client.IncomeSchedule {
	return client.IncomeSchedule{Kind: s.Kind.ValueString(), Every: s.Every.ValueInt64(), Day: nullableInt64(s.Day), Weekend: s.Weekend.ValueString()}
}

// incomeTermsSchema are the attributes an income and a split salary share.
func incomeTermsSchema(amount string) map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"id": schema.StringAttribute{Computed: true, MarkdownDescription: "The Ledger identifier (a ULID).",
			PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
		"name": schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.LengthBetween(1, 100)}, MarkdownDescription: "The name, 1 to 100 characters."},
		"amount": schema.StringAttribute{Required: true, Validators: []validator.String{positiveDecimalValidator()},
			MarkdownDescription: amount + " An exact decimal greater than zero written as a string, such as `\"2000.00\"`; never a number."},
		"currency": schema.StringAttribute{Required: true, Validators: []validator.String{currencyValidator()}, MarkdownDescription: "The ISO 4217 currency code."},
		"amount_kind": schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.OneOf(incomeAmountKinds...)},
			MarkdownDescription: "`exact`: always this much. `about`: it varies; within 10 % it is taken for the same one, and every estimate it is part of is marked about."},
		"account_id": schema.StringAttribute{Optional: true, Validators: []validator.String{idValidator()},
			MarkdownDescription: "The bank account it comes into (see `ledger_bank_connections`). Without one the income is listed and never counted."},
		"start_date": schema.StringAttribute{Required: true, Validators: []validator.String{dateValidator()},
			MarkdownDescription: "The first day it may come, `YYYY-MM-DD`. Ledger makes no day before the income was recorded."},
		"end_date": schema.StringAttribute{Optional: true, Validators: []validator.String{dateValidator()},
			MarkdownDescription: "The last day it may come, `YYYY-MM-DD`; omit when it goes on. Setting it ends the income and keeps its past, unlike destroying it."},
		"payer_key": schema.StringAttribute{Optional: true, Computed: true, Validators: []validator.String{stringvalidator.LengthBetween(1, 200)},
			PlanModifiers: []planmodifier.String{stringplanmodifier.UseNonNullStateForUnknown()}, MarkdownDescription: payerDoc},
		"starts_stretch": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true),
			MarkdownDescription: "Whether each of its days starts a new stretch of the outlook; `true` when unset. Switch it off for a small regular sum."},
		"notes": schema.StringAttribute{Optional: true, Validators: []validator.String{stringvalidator.LengthBetween(1, 2000)},
			MarkdownDescription: "Free-text notes, 1 to 2000 characters. Do not put secrets or account numbers here."},
		"version": schema.Int64Attribute{Computed: true, MarkdownDescription: "The optimistic-concurrency version."},
		"created_at": schema.StringAttribute{Computed: true, MarkdownDescription: "When it was created (RFC 3339, UTC).",
			PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
		"updated_at": schema.StringAttribute{Computed: true, MarkdownDescription: "When it last changed (RFC 3339, UTC)."},
	}
}

func incomeDayAttribute() schema.Int64Attribute {
	return schema.Int64Attribute{Optional: true, Validators: []validator.Int64{intBetween(1, 31)},
		MarkdownDescription: "The day of the month, only and always for `day_of_month`. A shorter month uses its last day, so 31 is always the last."}
}

func incomeWeekendAttribute() schema.StringAttribute {
	return schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("same"),
		Validators:          []validator.String{stringvalidator.OneOf(incomeWeekends...)},
		MarkdownDescription: "A day on a weekend stays (`same`, when unset), moves to the Friday `before` or to the Monday `after`. Public holidays are not known."}
}

func (r *incomeResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_expected_income"
}

func (r *incomeResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attrs := incomeTermsSchema("What is expected each time.")
	attrs["schedule"] = schema.SingleNestedAttribute{Required: true, MarkdownDescription: "When it comes.",
		Attributes: map[string]schema.Attribute{
			"kind": schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.OneOf(incomeKinds...)},
				MarkdownDescription: codeList(incomeKinds) + ". `every_weeks` counts from `start_date`."},
			"every": schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(1), Validators: []validator.Int64{intBetween(1, 52)},
				MarkdownDescription: "Every so many months (1 to 12), or weeks (1 to 52) for `every_weeks`; 1 when unset."},
			"day":     incomeDayAttribute(),
			"weekend": incomeWeekendAttribute(),
		}}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A salary or other regular income you expect (go-ledger ADR-0126). It is your own entry: never a commitment, never a bank fact. " + incomeDaysNote +
			"\n\nA salary paid in parts within a month is one `ledger_expected_income_split`; its parts cannot be managed here.\n\n" +
			"**Destroy** deletes the income with its days, its links and the \"paid from\" choices that name it, and nothing of the bank's. To keep the past, set `end_date` instead.\n\n" +
			incomeNote + " " + incomeGrantNote + "\n\nImport with the identifier: `terraform import ledger_expected_income.example <id>`.",
		Attributes: attrs,
	}
}

func (r *incomeResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

func (r *incomeResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m incomeModel
	// An unknown block cannot be read into the model: nothing to check yet.
	if d := req.Config.Get(ctx, &m); d.HasError() {
		return
	}
	validateIncomeDates(m.StartDate, m.EndDate, &resp.Diagnostics)
	if s := m.Schedule; s != nil && known(s.Kind) {
		at := path.Root("schedule")
		validateScheduleDay(at, s.Kind, s.Day, &resp.Diagnostics)
		if s.Kind.ValueString() != "every_weeks" && known(s.Every) && s.Every.ValueInt64() > 12 {
			resp.Diagnostics.AddAttributeError(at.AtName("every"), "Too many months", "every is 1 to 12 months; up to 52 only for every_weeks.")
		}
	}
}

// set writes the state from what Ledger answered.
func (r *incomeResource) set(ctx context.Context, state interface {
	Set(context.Context, any) diag.Diagnostics
}, i client.Income, written incomeModel, diags *diag.Diagnostics) {
	m := incomeModelFrom(i, written)
	m.PayerKey = payerState(ctx, r.client, i.PayerKey, written.PayerKey, diags)
	diags.Append(state.Set(ctx, m)...)
}

func (r *incomeResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan incomeModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := map[string]any{
		"name": plan.Name.ValueString(), "amount": moneyOf(plan.Amount, plan.Currency.ValueString()), "amount_kind": plan.AmountKind.ValueString(),
		"schedule": plan.Schedule.input(), "start_date": plan.StartDate.ValueString(), "starts_stretch": plan.StartsStretch.ValueBool(),
	}
	for name, v := range map[string]types.String{"account_id": plan.AccountID, "end_date": plan.EndDate, "payer_key": plan.PayerKey, "notes": plan.Notes} {
		if s := nullableString(v); s != nil {
			body[name] = *s
		}
	}
	i, err := r.client.CreateIncome(ctx, body)
	if err != nil {
		failIncome(ctx, r.client, "Creating the expected income failed", err, &resp.Diagnostics)
		return
	}
	r.set(ctx, &resp.State, i, plan, &resp.Diagnostics)
}

func (r *incomeResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	var st incomeModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	i, err := r.client.GetIncome(ctx, id.ValueString())
	if err != nil {
		if client.IsNotFound(err) && !lacksIncome(ctx, r.client, err, &resp.Diagnostics) {
			resp.State.RemoveResource(ctx)
			return
		}
		if !resp.Diagnostics.HasError() {
			failIncome(ctx, r.client, "Reading the expected income failed", err, &resp.Diagnostics)
		}
		return
	}
	if i.Split != nil {
		resp.Diagnostics.AddError("This income is a part of a split salary",
			fmt.Sprintf("Expected income %s is a part of the salary paid in parts %s, which is changed and deleted as one. "+
				"Manage it with ledger_expected_income_split (terraform import ledger_expected_income_split.<name> %s).", i.ID, i.Split.ID, i.Split.ID))
		return
	}
	r.set(ctx, &resp.State, i, st, &resp.Diagnostics)
}

// incomePatch holds the members of the merge patch: only what differs, so that nothing Ledger learned is written over.
func incomePatch(plan, st incomeModel) map[string]any {
	body := termsPatch(plan.terms(), st.terms())
	if *plan.Schedule != *st.Schedule {
		body["schedule"] = plan.Schedule.input()
	}
	return body
}

// incomeTerms are the members an income and a split salary share.
type incomeTerms struct {
	name, amount, currency, kind, account, start, end, payer, notes types.String
	stretch                                                         types.Bool
}

func (m incomeModel) terms() incomeTerms {
	return incomeTerms{m.Name, m.Amount, m.Currency, m.AmountKind, m.AccountID, m.StartDate, m.EndDate, m.PayerKey, m.Notes, m.StartsStretch}
}

func termsPatch(plan, st incomeTerms) map[string]any {
	body := map[string]any{}
	if !plan.name.Equal(st.name) {
		body["name"] = plan.name.ValueString()
	}
	if !sameMoney(plan.amount, st.amount) || !plan.currency.Equal(st.currency) {
		body["amount"] = moneyOf(plan.amount, plan.currency.ValueString())
	}
	if !plan.kind.Equal(st.kind) {
		body["amount_kind"] = plan.kind.ValueString()
	}
	if !plan.start.Equal(st.start) {
		body["start_date"] = plan.start.ValueString()
	}
	if !plan.stretch.Equal(st.stretch) {
		body["starts_stretch"] = plan.stretch.ValueBool()
	}
	// null clears these.
	for name, v := range map[string][2]types.String{"account_id": {plan.account, st.account}, "end_date": {plan.end, st.end}, "notes": {plan.notes, st.notes}} {
		if !v[0].Equal(v[1]) {
			body[name] = nullableString(v[0])
		}
	}
	// The payer is only ever written, never cleared: null means "not managed".
	if known(plan.payer) && !plan.payer.Equal(st.payer) {
		body["payer_key"] = plan.payer.ValueString()
	}
	return body
}

func (r *incomeResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, st incomeModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var i client.Income
	var err error
	if body := incomePatch(plan, st); len(body) == 0 {
		i, err = r.client.GetIncome(ctx, st.ID.ValueString())
	} else {
		i, err = r.client.UpdateIncome(ctx, st.ID.ValueString(), st.Version.ValueInt64(), body)
	}
	if err != nil {
		failIncome(ctx, r.client, "Updating the expected income failed", err, &resp.Diagnostics)
		return
	}
	r.set(ctx, &resp.State, i, plan, &resp.Diagnostics)
}

func (r *incomeResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st incomeModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.client.DeleteIncome(ctx, st.ID.ValueString(), st.Version.ValueInt64())
	if err == nil || (client.IsNotFound(err) && !lacksIncome(ctx, r.client, err, &resp.Diagnostics)) {
		return
	}
	if !resp.Diagnostics.HasError() {
		failIncome(ctx, r.client, "Deleting the expected income failed", err, &resp.Diagnostics)
	}
}

func (r *incomeResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !client.ValidID(req.ID) {
		resp.Diagnostics.AddError("Invalid import identifier",
			fmt.Sprintf("Expected the Ledger identifier of the expected income (a 26-character upper-case ULID), got %q.", req.ID))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
