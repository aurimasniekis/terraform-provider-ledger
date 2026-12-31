package provider

import (
	"context"
	"fmt"
	"regexp"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/aurimasniekis/terraform-provider-ledger/internal/client"
)

// What expected income, split salaries and "paid from" share: they came with Ledger 0.1.9.

const (
	incomeNote      = "Needs Ledger 0.1.9 or newer."
	incomeGrantNote = "Needs the `income:read` and `income:write` grants (administrator-only). Without `banking:read` Ledger hides the payer."
	incomeDaysNote  = "What the single days hold (arrivals, \"that is all of it\", skipped days, links) is your daily use of Ledger, not configuration: the provider neither reads nor changes it."
	payerDoc        = "Who pays, as an offer or a transaction names it (a merchant's ID, or the simplified name). Ledger **learns it by itself** from the first arrival you confirm, " +
		"so leave it out unless you want to set it: a learned payer is then not a difference. It is made of bank text and is kept in state. Removing it from the configuration keeps what Ledger has."
)

var (
	incomeAmountKinds = []string{"exact", "about"}
	incomeKinds       = []string{"day_of_month", "last_working_day", "every_weeks"}
	splitPartKinds    = []string{"day_of_month", "last_working_day"}
	incomeWeekends    = []string{"same", "before", "after"}
	splitShares       = []string{"amount", "percent", "rest"}
	// percentRegexp is the form of a percentage the API accepts.
	percentRegexp = regexp.MustCompile(`^(0|[1-9][0-9]?)(\.[0-9]{1,2})?$`)
)

func percentValidator() validator.String {
	return stringvalidator.RegexMatches(percentRegexp, "must be a decimal string such as \"40\" or \"33.33\", less than 100")
}

// lacksIncome reports whether err is the 404 of a Ledger without expected income, and then says so in diags.
func lacksIncome(ctx context.Context, c *client.Client, err error, diags *diag.Diagnostics) bool {
	return lacksSince(ctx, c, err, client.IncomePath, "expected income", "0.1.9", diags)
}

// failIncome reports a failed request about expected income.
func failIncome(ctx context.Context, c *client.Client, summary string, err error, diags *diag.Diagnostics) {
	if lacksIncome(ctx, c, err, diags) {
		return
	}
	detail := err.Error()
	switch {
	case client.IsVersionConflict(err):
		detail = versionConflictDetail(err)
	case client.IsForbidden(err):
		detail += " The token needs the income:read and income:write grants."
	}
	diags.AddError(summary, detail)
}

// payerState is the state of payer_key. Ledger answers null without banking:read although it has one; what is written
// or known then stays.
func payerState(ctx context.Context, c *client.Client, server *string, prior types.String, diags *diag.Diagnostics) types.String {
	if server != nil || !known(prior) {
		return strOrNull(server)
	}
	hidden, err := c.HidesBankText(ctx)
	if err != nil {
		diags.AddError("Cannot tell whether Ledger hides the payer", err.Error())
		return prior
	}
	if hidden {
		return prior
	}
	return types.StringNull()
}

// sameMoney reports whether two written decimals are the same number; null equals only null.
func sameMoney(a, b types.String) bool {
	if !known(a) || !known(b) {
		return a.Equal(b)
	}
	return sameDecimal(a.ValueString(), b.ValueString())
}

// validateScheduleDay checks that day is written exactly for a day of the month.
func validateScheduleDay(at path.Path, kind types.String, day types.Int64, diags *diag.Diagnostics) {
	if !known(kind) {
		return
	}
	switch {
	case kind.ValueString() == "day_of_month" && day.IsNull():
		diags.AddAttributeError(at.AtName("day"), "Missing day", "A schedule of kind day_of_month needs day (1 to 31; 31 is always the last).")
	case kind.ValueString() != "day_of_month" && known(day):
		diags.AddAttributeError(at.AtName("day"), "Day does not apply", fmt.Sprintf("day is only for kind day_of_month, not %s.", kind.ValueString()))
	}
}

// calendarDate reads a written date; ok is false when there is none to compare.
func calendarDate(name string, v types.String, diags *diag.Diagnostics) (time.Time, bool) {
	if !known(v) {
		return time.Time{}, false
	}
	t, err := time.Parse(dateLayout, v.ValueString())
	if err != nil {
		diags.AddAttributeError(path.Root(name), "Invalid date", name+" must be a real calendar date written YYYY-MM-DD.")
		return time.Time{}, false
	}
	return t, true
}

// validateIncomeDates reports a written date that is no calendar date, or an end before the start.
func validateIncomeDates(start, end types.String, diags *diag.Diagnostics) {
	from, okFrom := calendarDate("start_date", start, diags)
	to, okTo := calendarDate("end_date", end, diags)
	if okFrom && okTo && to.Before(from) {
		diags.AddAttributeError(path.Root("end_date"), "end_date is before start_date", "end_date is the last day it may come and must not be before start_date.")
	}
}
