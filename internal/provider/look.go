package provider

import (
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/aurimasniekis/terraform-provider-ledger/internal/client"
)

// paletteColors are the colour names of Ledger's palette (OpenAPI PaletteColor).
var paletteColors = []string{"slate", "red", "orange", "amber", "lime", "green", "teal", "cyan", "blue", "indigo", "violet", "pink"}

// newerLedgerNote marks what a Ledger up to 0.1.7 does not have.
const newerLedgerNote = "Needs a Ledger newer than 0.1.7."

var iconRegexp = regexp.MustCompile(`^([a-z0-9][a-z0-9-]*:[a-z0-9][a-z0-9-]*)?$`)

// iconValidator accepts an Iconify name, or "" for none.
func iconValidator() validator.String {
	return stringvalidator.All(stringvalidator.RegexMatches(iconRegexp, "must be an Iconify name written set:name, or \"\" for none"), stringvalidator.LengthAtMost(100))
}

var domainRegexp = regexp.MustCompile(`^(([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z][a-z0-9-]*[a-z0-9])?$`)

// domainValidator accepts a bare host name in the form Ledger stores it, or "" for none.
func domainValidator() validator.String {
	return stringvalidator.RegexMatches(domainRegexp, "must be a bare lower-case host name such as example.com, or \"\" for none")
}

// clearable is the state of an optional member that "" removes: what Ledger has, and "" where it has nothing and ""
// was written.
func clearable(server *string, written types.String) types.String {
	if server == nil && known(written) && written.ValueString() == "" {
		return written
	}
	return strOrNull(server)
}

// withLookHint adds, to the refusal of a write that carried members an older Ledger does not know, what that means.
func withLookHint(err error, sent map[string]any) string {
	var ae *client.APIError
	if !errors.As(err, &ae) || ae.Status != http.StatusBadRequest {
		return err.Error()
	}
	var names []string
	for _, n := range []string{"color", "icon", "domain"} {
		if _, ok := sent[n]; ok {
			names = append(names, n)
		}
	}
	if len(names) == 0 || (ae.Field != "" && !slices.Contains(names, ae.Field)) {
		return err.Error()
	}
	return err.Error() + " If this Ledger is 0.1.7 or older it has no " + strings.Join(names, " and ") + ": upgrade Ledger, or remove " +
		strings.Join(names, " and ") + " from the configuration."
}
