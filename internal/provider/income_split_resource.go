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
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/aurimasniekis/terraform-provider-ledger/internal/client"
)

var (
	_ resource.Resource                   = (*incomeSplitResource)(nil)
	_ resource.ResourceWithConfigure      = (*incomeSplitResource)(nil)
	_ resource.ResourceWithImportState    = (*incomeSplitResource)(nil)
	_ resource.ResourceWithValidateConfig = (*incomeSplitResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*incomeSplitResource)(nil)
)

type incomeSplitResource struct{ client *client.Client }

// NewIncomeSplitResource is the constructor of ledger_expected_income_split.
func NewIncomeSplitResource() resource.Resource { return &incomeSplitResource{} }

type splitScheduleModel struct {
	Kind    types.String `tfsdk:"kind"`
	Day     types.Int64  `tfsdk:"day"`
	Weekend types.String `tfsdk:"weekend"`
}

type splitPartModel struct {
	IncomeID types.String        `tfsdk:"income_id"`
	Share    types.String        `tfsdk:"share"`
	Amount   types.String        `tfsdk:"amount"`
	Percent  types.String        `tfsdk:"percent"`
	Schedule *splitScheduleModel `tfsdk:"schedule"`
}

var splitPartType = types.ObjectType{AttrTypes: map[string]attr.Type{
	"income_id": types.StringType, "share": types.StringType, "amount": types.StringType, "percent": types.StringType,
	"schedule": types.ObjectType{AttrTypes: map[string]attr.Type{"kind": types.StringType, "day": types.Int64Type, "weekend": types.StringType}},
}}

type incomeSplitModel struct {
	ID            types.String `tfsdk:"id"`
	Name          types.String `tfsdk:"name"`
	Amount        types.String `tfsdk:"amount"`
	Currency      types.String `tfsdk:"currency"`
	AmountKind    types.String `tfsdk:"amount_kind"`
	AccountID     types.String `tfsdk:"account_id"`
	StartDate     types.String `tfsdk:"start_date"`
	EndDate       types.String `tfsdk:"end_date"`
	PayerKey      types.String `tfsdk:"payer_key"`
	StartsStretch types.Bool   `tfsdk:"starts_stretch"`
	Notes         types.String `tfsdk:"notes"`
	Parts         types.List   `tfsdk:"parts"`
	Version       types.Int64  `tfsdk:"version"`
	CreatedAt     types.String `tfsdk:"created_at"`
	UpdatedAt     types.String `tfsdk:"updated_at"`
}

func (m incomeSplitModel) terms() incomeTerms {
	return incomeTerms{m.Name, m.Amount, m.Currency, m.AmountKind, m.AccountID, m.StartDate, m.EndDate, m.PayerKey, m.Notes, m.StartsStretch}
}

// partsOf reads the parts of a model; ok is false while they are not all known.
func partsOf(ctx context.Context, l types.List) ([]splitPartModel, bool) {
	if !known(l) {
		return nil, false
	}
	var parts []splitPartModel
	if d := l.ElementsAs(ctx, &parts, false); d.HasError() {
		return nil, false
	}
	return parts, true
}

// splitModelFrom builds the state. written is what was planned or is in state: decimals that are the same numbers keep
// their written form.
func splitModelFrom(ctx context.Context, s client.IncomeSplit, written incomeSplitModel) (incomeSplitModel, diag.Diagnostics) {
	m := incomeSplitModel{
		ID: types.StringValue(s.ID), Name: types.StringValue(s.Name), Amount: decimalState(s.Amount.Amount, written.Amount),
		Currency: types.StringValue(s.Amount.Currency), AmountKind: types.StringValue(s.AmountKind), AccountID: strOrNull(s.AccountID),
		StartDate: types.StringValue(s.StartDate), EndDate: strOrNull(s.EndDate), PayerKey: strOrNull(s.PayerKey),
		StartsStretch: types.BoolValue(s.StartsStretch), Notes: strOrNull(s.Notes),
		Version: types.Int64Value(s.Version), CreatedAt: types.StringValue(s.CreatedAt), UpdatedAt: types.StringValue(s.UpdatedAt),
	}
	before, _ := partsOf(ctx, written.Parts)
	parts := make([]splitPartModel, len(s.Parts))
	for i, p := range s.Parts {
		var was splitPartModel
		if i < len(before) {
			was = before[i]
		}
		percent := types.StringNull()
		if p.Percent != nil {
			percent = decimalState(*p.Percent, was.Percent)
		}
		parts[i] = splitPartModel{IncomeID: types.StringValue(p.IncomeID), Share: types.StringValue(p.Share),
			Amount: decimalState(p.Amount.Amount, was.Amount), Percent: percent,
			Schedule: &splitScheduleModel{Kind: types.StringValue(p.Schedule.Kind), Day: int64OrNull(p.Schedule.Day), Weekend: types.StringValue(p.Schedule.Weekend)}}
	}
	var diags diag.Diagnostics
	m.Parts, diags = types.ListValueFrom(ctx, splitPartType, parts)
	return m, diags
}

// partInput is a part as the API takes it: amount only for share amount, the others are calculated by Ledger.
func partInput(p splitPartModel, currency string) map[string]any {
	out := map[string]any{"share": p.Share.ValueString(), "schedule": client.IncomeSchedule{Kind: p.Schedule.Kind.ValueString(), Every: 1,
		Day: nullableInt64(p.Schedule.Day), Weekend: p.Schedule.Weekend.ValueString()}}
	switch p.Share.ValueString() {
	case "amount":
		out["amount"] = moneyOf(p.Amount, currency)
	case "percent":
		out["percent"] = p.Percent.ValueString()
	}
	return out
}

func partsInput(parts []splitPartModel, currency string) []map[string]any {
	out := make([]map[string]any, len(parts))
	for i, p := range parts {
		out[i] = partInput(p, currency)
	}
	return out
}

// sameShare reports whether two parts are the same share of a salary.
func sameShare(a, b splitPartModel) bool {
	return a.Share.Equal(b.Share) && sameMoney(a.Percent, b.Percent) && (a.Share.ValueString() != "amount" || sameMoney(a.Amount, b.Amount))
}

func sameDay(a, b splitPartModel) bool {
	return a.Schedule != nil && b.Schedule != nil && *a.Schedule == *b.Schedule
}

func (r *incomeSplitResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_expected_income_split"
}

func (r *incomeSplitResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attrs := incomeTermsSchema("The **whole** salary of a month, in whole smallest units of its currency (cents).")
	attrs["parts"] = schema.ListNestedAttribute{Required: true,
		MarkdownDescription: "2 to 4 parts, each with its day of the month. Every part but the last gives an amount or a percentage of the whole; the last is always the rest. " +
			"Ledger calculates them in exact decimals, so they add up to the whole.",
		NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
			"income_id": schema.StringAttribute{Computed: true,
				MarkdownDescription: "The expected income this part is, for `paid_from` of a commitment. It is not a `ledger_expected_income`: the part is changed only here."},
			"share": schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.OneOf(splitShares...)},
				MarkdownDescription: "`amount`, `percent` or, for the last part only, `rest`."},
			"amount": schema.StringAttribute{Optional: true, Computed: true, Validators: []validator.String{positiveDecimalValidator()},
				MarkdownDescription: "What the part comes to, in `currency`. Write it only with share `amount`; for the others Ledger calculates it."},
			"percent": schema.StringAttribute{Optional: true, Validators: []validator.String{percentValidator()},
				MarkdownDescription: "With share `percent`: the percentage of the whole, with at most two decimals, rounded to the currency's smallest unit (ties to even)."},
			"schedule": schema.SingleNestedAttribute{Required: true, MarkdownDescription: "When the part comes, every month. Two parts cannot come on the same day.",
				Attributes: map[string]schema.Attribute{
					"kind": schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.OneOf(splitPartKinds...)},
						MarkdownDescription: codeList(splitPartKinds) + "."},
					"day":     incomeDayAttribute(),
					"weekend": incomeWeekendAttribute(),
				}},
		}}}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A salary paid in 2 to 4 parts of a month (go-ledger ADR-0126), changed and deleted as one. " + incomeDaysNote + "\n\n" +
			"A change reaches days after today that have no arrival and no answer; money a day already stands for is not expected again. When a part's day changes, an open day of today or up to 3 days back moves too. " +
			"A part taken out of `parts` ends and keeps its past.\n\n" +
			"**Destroy** deletes all parts with their days, links and the \"paid from\" choices that name them, and nothing of the bank's. To keep the past, set `end_date` instead.\n\n" +
			incomeNote + " " + incomeGrantNote + "\n\nImport with the identifier of the salary (not of a part): `terraform import ledger_expected_income_split.example <id>`.",
		Attributes: attrs,
	}
}

func (r *incomeSplitResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

func (r *incomeSplitResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m incomeSplitModel
	if d := req.Config.Get(ctx, &m); d.HasError() {
		return
	}
	validateIncomeDates(m.StartDate, m.EndDate, &resp.Diagnostics)
	parts, ok := partsOf(ctx, m.Parts)
	if !ok {
		return
	}
	if len(parts) < 2 || len(parts) > 4 {
		resp.Diagnostics.AddAttributeError(path.Root("parts"), "Wrong number of parts", "A salary has 2 to 4 parts.")
		return
	}
	days := map[string]bool{}
	for i, p := range parts {
		at := path.Root("parts").AtListIndex(i)
		add := func(name, summary, detail string) {
			resp.Diagnostics.AddAttributeError(at.AtName(name), summary, detail)
		}
		if known(p.Share) {
			share := p.Share.ValueString()
			if last := i == len(parts)-1; last != (share == "rest") {
				add("share", "The last part is the rest", "The last part, and only it, has share rest.")
			}
			switch {
			case share == "amount" && p.Amount.IsNull():
				add("amount", "Missing amount", "A part with share amount needs its amount.")
			case share != "amount" && known(p.Amount):
				add("amount", "Amount is calculated", "Ledger calculates the amount; write it only with share amount.")
			}
			switch {
			case share == "percent" && p.Percent.IsNull():
				add("percent", "Missing percent", "A part with share percent needs percent.")
			case share != "percent" && known(p.Percent):
				add("percent", "Percent does not apply", "percent is only for share percent.")
			}
		}
		if s := p.Schedule; s != nil && known(s.Kind) {
			validateScheduleDay(at.AtName("schedule"), s.Kind, s.Day, &resp.Diagnostics)
			day := s.Kind.ValueString()
			if s.Kind.ValueString() == "day_of_month" {
				if !known(s.Day) {
					continue
				}
				day = fmt.Sprint(s.Day.ValueInt64())
			}
			// The last working day counts as the 31st.
			if day == "last_working_day" {
				day = "31"
			}
			if days[day] {
				add("schedule", "Two parts on one day", "Two parts cannot come on the same day of the month.")
			}
			days[day] = true
		}
	}
}

// ModifyPlan keeps what Ledger calculated while its inputs stay: the parts' incomes while the days stay, and their
// amounts while the whole and the shares stay. Without it a change of the name would make them unknown, and everything
// fed from them would change for nothing.
func (r *incomeSplitResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var st, plan incomeSplitModel
	if d := req.State.Get(ctx, &st); d.HasError() {
		return
	}
	if d := req.Plan.Get(ctx, &plan); d.HasError() {
		return
	}
	was, ok := partsOf(ctx, st.Parts)
	parts, ok2 := partsOf(ctx, plan.Parts)
	if !ok || !ok2 || len(was) != len(parts) {
		return
	}
	ids, amounts := true, sameMoney(plan.Amount, st.Amount) && plan.Currency.Equal(st.Currency)
	for i := range parts {
		// The rest stays the rest whatever its day; another part is told by its day.
		ids = ids && (sameDay(parts[i], was[i]) || (i == len(parts)-1 && parts[i].Share.ValueString() == "rest"))
		amounts = amounts && sameShare(parts[i], was[i])
	}
	for i := range parts {
		if ids && parts[i].IncomeID.IsUnknown() {
			parts[i].IncomeID = was[i].IncomeID
		}
		if amounts && parts[i].Amount.IsUnknown() {
			parts[i].Amount = was[i].Amount
		}
	}
	list, diags := types.ListValueFrom(ctx, splitPartType, parts)
	if resp.Diagnostics.Append(diags...); !diags.HasError() {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("parts"), list)...)
	}
}

func (r *incomeSplitResource) set(ctx context.Context, state interface {
	Set(context.Context, any) diag.Diagnostics
}, s client.IncomeSplit, written incomeSplitModel, diags *diag.Diagnostics) {
	m, d := splitModelFrom(ctx, s, written)
	diags.Append(d...)
	m.PayerKey = payerState(ctx, r.client, s.PayerKey, written.PayerKey, diags)
	diags.Append(state.Set(ctx, m)...)
}

func (r *incomeSplitResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan incomeSplitModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	parts, ok := partsOf(ctx, plan.Parts)
	if !ok {
		resp.Diagnostics.AddAttributeError(path.Root("parts"), "Parts are not known", "Every part must be known at apply time.")
		return
	}
	cur := plan.Currency.ValueString()
	body := map[string]any{
		"name": plan.Name.ValueString(), "amount": moneyOf(plan.Amount, cur), "amount_kind": plan.AmountKind.ValueString(),
		"start_date": plan.StartDate.ValueString(), "starts_stretch": plan.StartsStretch.ValueBool(), "parts": partsInput(parts, cur),
	}
	for name, v := range map[string]types.String{"account_id": plan.AccountID, "end_date": plan.EndDate, "payer_key": plan.PayerKey, "notes": plan.Notes} {
		if s := nullableString(v); s != nil {
			body[name] = *s
		}
	}
	s, err := r.client.CreateIncomeSplit(ctx, body)
	if err != nil {
		failIncome(ctx, r.client, "Creating the split salary failed", err, &resp.Diagnostics)
		return
	}
	r.set(ctx, &resp.State, s, plan, &resp.Diagnostics)
}

func (r *incomeSplitResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	var st incomeSplitModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	s, err := r.client.GetIncomeSplit(ctx, id.ValueString())
	if err != nil {
		if client.IsNotFound(err) && !lacksIncome(ctx, r.client, err, &resp.Diagnostics) {
			resp.State.RemoveResource(ctx)
			return
		}
		if !resp.Diagnostics.HasError() {
			failIncome(ctx, r.client, "Reading the split salary failed", err, &resp.Diagnostics)
		}
		return
	}
	r.set(ctx, &resp.State, s, st, &resp.Diagnostics)
}

func (r *incomeSplitResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, st incomeSplitModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	parts, ok := partsOf(ctx, plan.Parts)
	was, ok2 := partsOf(ctx, st.Parts)
	if !ok || !ok2 {
		resp.Diagnostics.AddAttributeError(path.Root("parts"), "Parts are not known", "Every part must be known at apply time.")
		return
	}
	body := termsPatch(plan.terms(), st.terms())
	changed := len(parts) != len(was) || !plan.Currency.Equal(st.Currency)
	for i := 0; !changed && i < len(parts); i++ {
		changed = !sameShare(parts[i], was[i]) || !sameDay(parts[i], was[i])
	}
	if changed {
		body["parts"] = partsInput(parts, plan.Currency.ValueString())
	}
	var s client.IncomeSplit
	var err error
	if len(body) == 0 {
		s, err = r.client.GetIncomeSplit(ctx, st.ID.ValueString())
	} else {
		s, err = r.client.UpdateIncomeSplit(ctx, st.ID.ValueString(), st.Version.ValueInt64(), body)
	}
	if err != nil {
		failIncome(ctx, r.client, "Updating the split salary failed", err, &resp.Diagnostics)
		return
	}
	r.set(ctx, &resp.State, s, plan, &resp.Diagnostics)
}

func (r *incomeSplitResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st incomeSplitModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.client.DeleteIncomeSplit(ctx, st.ID.ValueString(), st.Version.ValueInt64())
	if err == nil || (client.IsNotFound(err) && !lacksIncome(ctx, r.client, err, &resp.Diagnostics)) {
		return
	}
	if !resp.Diagnostics.HasError() {
		failIncome(ctx, r.client, "Deleting the split salary failed", err, &resp.Diagnostics)
	}
}

func (r *incomeSplitResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !client.ValidID(req.ID) {
		resp.Diagnostics.AddError("Invalid import identifier",
			fmt.Sprintf("Expected the Ledger identifier of the split salary (a 26-character upper-case ULID), got %q.", req.ID))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
