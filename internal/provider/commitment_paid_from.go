package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/aurimasniekis/terraform-provider-ledger/internal/client"
)

// "Paid from": the expected income a commitment is paid from every time (go-ledger ADR-0127). The choice for one
// occurrence only is daily use and is not managed. It is its own request beside the commitment, so it is read and
// written only while the configuration or the state has it.

var paidFromPicks = []string{"on_or_before", "after"}

type paidFromModel struct {
	IncomeID types.String `tfsdk:"income_id"`
	Pick     types.String `tfsdk:"pick"`
}

// commitmentResourceModel is a commitment with what only the resource has.
type commitmentResourceModel struct {
	commitmentModel
	PaidFrom *paidFromModel `tfsdk:"paid_from"`
}

func paidFromAttribute() schema.SingleNestedAttribute {
	return schema.SingleNestedAttribute{
		Optional: true,
		MarkdownDescription: "The expected income this commitment is paid from **every time**. It only groups the commitment in the stretches of the estimate: " +
			"it changes no due date, status or day, and it is no payment. A choice made in Ledger for one occurrence only wins over it and is not managed. " +
			"Omit it to leave Ledger's choice alone; removing a block that was managed clears the choice. An import takes over the choice Ledger has: write the block in the configuration, or the next apply clears it, and the plan shows that. If Ledger refuses the choice while the commitment is created, Terraform marks the commitment as tainted; `terraform untaint` keeps it. " + incomeNote + " Needs the `income:read` grant as well.",
		Attributes: map[string]schema.Attribute{
			"income_id": schema.StringAttribute{Required: true, Validators: []validator.String{idValidator()},
				MarkdownDescription: "The income, in the commitment's currency: the `id` of a `ledger_expected_income`, or the `income_id` of a part of a `ledger_expected_income_split`."},
			"pick": schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.OneOf(paidFromPicks...)},
				MarkdownDescription: "`on_or_before`: the income's last day on or before the due date. `after`: its first day after it."},
		},
	}
}

// readPaidFrom is the choice Ledger has for the commitment, nil for none. imported tells that the state says nothing
// yet: then a token or a Ledger without income just leaves it out.
func readPaidFrom(ctx context.Context, c *client.Client, id string, imported bool, diags *diag.Diagnostics) *paidFromModel {
	p, err := c.GetPaidFrom(ctx, id)
	switch {
	case err == nil:
		return &paidFromModel{IncomeID: strOrNull(p.IncomeID), Pick: strOrNull(p.Pick)}
	case imported && (client.IsNotFound(err) || client.IsForbidden(err)):
		return nil
	case client.IsNotFound(err):
		lacksIncome(ctx, c, err, diags)
		return nil
	}
	failIncome(ctx, c, "Reading what the commitment is paid from failed", err, diags)
	return nil
}

// requireIncome fails before anything is written when the Ledger has no expected income.
func requireIncome(ctx context.Context, c *client.Client, diags *diag.Diagnostics) bool {
	lacks, err := c.Lacks(ctx, client.IncomePath)
	switch {
	case err != nil:
		diags.AddError("Cannot tell whether this Ledger has expected income", err.Error()+" Nothing was changed.")
	case lacks:
		diags.AddError("This Ledger has no expected income", "paid_from needs Ledger 0.1.9 or newer. Nothing was changed: upgrade Ledger, or remove paid_from from the configuration.")
	default:
		return true
	}
	return false
}

// writePaidFrom makes Ledger's choice what is planned; nil clears it.
func writePaidFrom(ctx context.Context, c *client.Client, id string, p *paidFromModel, diags *diag.Diagnostics) bool {
	if p == nil {
		err := c.ClearPaidFrom(ctx, id)
		// None chosen already, for instance because the income was deleted.
		if err != nil && !client.IsNotFound(err) {
			failIncome(ctx, c, "Clearing what the commitment is paid from failed", err, diags)
			return false
		}
		return true
	}
	if _, err := c.SetPaidFrom(ctx, id, p.IncomeID.ValueString(), p.Pick.ValueString()); err != nil {
		failIncome(ctx, c, "Choosing what the commitment is paid from failed", err, diags)
		return false
	}
	return true
}
