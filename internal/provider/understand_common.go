package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/aurimasniekis/terraform-provider-ledger/internal/client"
)

// What budgets, sorting rules and contracts share: they came together in Ledger 0.1.8.

// lacksFeature reports whether err is the 404 of a Ledger that has no such route at all, as against a missing object,
// and then says so in diags. Ledger 0.1.7 and older have none of budgets, sorting rules and contracts; all three came
// together, so the collection asked about tells for each.
func lacksFeature(ctx context.Context, c *client.Client, err error, collection, what string, diags *diag.Diagnostics) bool {
	return lacksSince(ctx, c, err, collection, what, "0.1.8", diags)
}

// lacksSince is lacksFeature for what came with the given Ledger release.
func lacksSince(ctx context.Context, c *client.Client, err error, collection, what, release string, diags *diag.Diagnostics) bool {
	if !client.IsNotFound(err) {
		return false
	}
	lacks, perr := c.Lacks(ctx, collection)
	switch {
	case perr != nil:
		diags.AddError("Cannot tell whether this Ledger has "+what, perr.Error()+" Nothing was changed.")
	case lacks:
		diags.AddError("This Ledger has no "+what, "It needs Ledger "+release+" or newer. Nothing was changed: upgrade Ledger, or remove this from the configuration "+
			"(terraform state rm for something already in state).")
	default:
		return false
	}
	return true
}

// decimalState is the state of a decimal string: what was written while Ledger's value is the same number, else
// Ledger's own.
func decimalState(server string, written types.String) types.String {
	if known(written) && sameDecimal(written.ValueString(), server) {
		return written
	}
	return types.StringValue(server)
}

// moneyState is decimalState for an optional amount.
func moneyState(server *client.Money, written types.String) types.String {
	if server == nil {
		return types.StringNull()
	}
	return decimalState(server.Amount, written)
}

// moneyOf is the amount to send, or nil when none is written.
func moneyOf(amount types.String, currency string) *client.Money {
	if !known(amount) {
		return nil
	}
	return &client.Money{Amount: amount.ValueString(), Currency: currency}
}
