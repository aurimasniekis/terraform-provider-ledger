package client

import (
	"context"
	"fmt"
	"net/http"
	"slices"
)

// The account purposes (go-ledger ADR-0089), in Ledger's display order.
var AccountPurposes = []string{"day_to_day", "savings", "emergency_fund", "credit_card", "loan", "investment", "other"}

// OwedAccountPurpose reports whether accounts of the purpose hold money owed. Ledger never counts them toward the
// balance and refuses (400) a setting that says they do.
func OwedAccountPurpose(purpose string) bool { return purpose == "credit_card" || purpose == "loan" }

// PurposeSourceUser is the purpose_source of an account whose purpose the person chose (the others are provider and
// not_read, both meaning the default).
const PurposeSourceUser = "user"

// CodePreconditionRequired is the 428 for a change of a stored choice sent without its version.
const CodePreconditionRequired = "precondition_required"

// AccountPurposeSetting says whether accounts of a purpose count toward the outlook's balance (go-ledger ADR-0093).
// Version and SetAt are nil while the purpose has its default, which is not stored.
type AccountPurposeSetting struct {
	Purpose             string  `json:"purpose"`
	CountsTowardBalance bool    `json:"counts_toward_balance"`
	Owed                bool    `json:"owed"`
	Default             bool    `json:"default"`
	SetAt               *string `json:"set_at"`
	Version             *int64  `json:"version"`
}

// AccountPurpose is one bank account's effective purpose and where it comes from. Version and SetAt are the person's
// choice and nil without one. It carries no balance and no account number.
type AccountPurpose struct {
	AccountID           string
	Purpose             string
	Source              string
	Default             string
	ProviderAccountType *string
	Version             *int64
	SetAt               *string
}

// ListAccountPurposeSettings reads every purpose with its counting setting.
func (c *Client) ListAccountPurposeSettings(ctx context.Context) ([]AccountPurposeSetting, error) {
	var out struct {
		Items []AccountPurposeSetting `json:"items"`
	}
	err := c.do(ctx, request{Method: http.MethodGet, Path: "/bank-account-purposes", Out: &out})
	return out.Items, err
}

func purposeSettingPath(purpose string) (string, error) {
	if !slices.Contains(AccountPurposes, purpose) {
		return "", fmt.Errorf("%q is not an account purpose", purpose)
	}
	return "/bank-account-purposes/" + purpose, nil
}

// SetPurposeCounting writes whether a purpose counts toward the balance. version is the stored setting's, or 0 while
// the purpose has its default (the grant is settings:write).
func (c *Client) SetPurposeCounting(ctx context.Context, purpose string, version int64, counts bool) (AccountPurposeSetting, error) {
	p, err := purposeSettingPath(purpose)
	if err != nil {
		return AccountPurposeSetting{}, err
	}
	var out AccountPurposeSetting
	err = c.do(ctx, request{Method: http.MethodPut, Path: p, Version: version, Body: map[string]any{"counts_toward_balance": counts}, Out: &out})
	return out, err
}

// ResetPurposeCounting returns a purpose's setting to its default. It is 404 while the purpose has the default.
func (c *Client) ResetPurposeCounting(ctx context.Context, purpose string, version int64) error {
	p, err := purposeSettingPath(purpose)
	if err != nil {
		return err
	}
	return c.do(ctx, request{Method: http.MethodDelete, Path: p, Version: version})
}

// GetAccountPurpose reads a bank account's purpose (grant connections:read).
func (c *Client) GetAccountPurpose(ctx context.Context, accountID string) (AccountPurpose, error) {
	if err := checkID("account_id", accountID); err != nil {
		return AccountPurpose{}, err
	}
	var out struct {
		AccountID           string  `json:"account_id"`
		Purpose             string  `json:"purpose"`
		Source              string  `json:"purpose_source"`
		Default             string  `json:"default_purpose"`
		ProviderAccountType *string `json:"provider_account_type"`
		Version             *int64  `json:"version"`
		SetAt               *string `json:"set_at"`
	}
	err := c.do(ctx, request{Method: http.MethodGet, Path: "/bank-accounts/" + accountID + "/purpose", Out: &out})
	return AccountPurpose(out), err
}

// bankAccountPurposeAnswer is the part of the account entry that PUT and DELETE answer with which the provider reads;
// balances and identifier hints are deliberately not decoded (ADR-0013).
type bankAccountPurposeAnswer struct {
	AccountID           string  `json:"id"`
	Purpose             string  `json:"purpose"`
	Source              string  `json:"purpose_source"`
	Default             string  `json:"default_purpose"`
	ProviderAccountType *string `json:"provider_account_type"`
	Version             *int64  `json:"purpose_version"`
	SetAt               *string `json:"purpose_set_at"`
}

// SetAccountPurpose records the person's purpose for an account. version is the stored choice's, or 0 without one
// (grant connections:write).
func (c *Client) SetAccountPurpose(ctx context.Context, accountID string, version int64, purpose string) (AccountPurpose, error) {
	if err := checkID("account_id", accountID); err != nil {
		return AccountPurpose{}, err
	}
	var out bankAccountPurposeAnswer
	err := c.do(ctx, request{Method: http.MethodPut, Path: "/bank-accounts/" + accountID + "/purpose", Version: version,
		Body: map[string]any{"purpose": purpose}, Out: &out})
	return AccountPurpose(out), err
}

// ResetAccountPurpose removes the person's choice, so the default applies again. It is 404 without a choice.
func (c *Client) ResetAccountPurpose(ctx context.Context, accountID string, version int64) error {
	if err := checkID("account_id", accountID); err != nil {
		return err
	}
	return c.do(ctx, request{Method: http.MethodDelete, Path: "/bank-accounts/" + accountID + "/purpose", Version: version})
}
