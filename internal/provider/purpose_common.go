package provider

import (
	"errors"
	"net/http"

	"github.com/aurimasniekis/terraform-provider-ledger/internal/client"
)

// stalePurposeWrite reports whether a write was refused because the version sent was not the current one: a conflict,
// a missing version (a choice appeared) or a version for a choice that is gone.
func stalePurposeWrite(err error) bool {
	return client.IsVersionConflict(err) || client.HasCode(err, client.CodePreconditionRequired) || client.IsNotFound(err)
}

// purposeErrDetail explains a refusal in the terms of the resource; grant is what a write needs.
func purposeErrDetail(err error, grant string) string {
	var ae *client.APIError
	switch {
	case client.IsVersionConflict(err):
		return versionConflictDetail(err)
	case errors.As(err, &ae) && ae.Status == http.StatusForbidden:
		return err.Error() + " The token needs the " + grant + " grant."
	}
	return err.Error()
}

func versionOf(v *int64) int64 {
	if v == nil {
		return 0
	}
	return *v
}
