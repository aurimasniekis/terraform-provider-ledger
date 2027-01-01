package client

import (
	"context"
	"net/http"
)

// Expected income (go-ledger ADR-0126) and the income a commitment is paid from (ADR-0127). What a single day holds
// (arrivals, decisions, links) is the person's daily use and is not decoded: neither is the next day of an income, the
// payer's name or the account's name.

// IncomePath and IncomeSplitPath are the collections of expected income and of salaries paid in parts.
const (
	IncomePath      = "/expected-incomes"
	IncomeSplitPath = "/expected-income-splits"
)

// IncomeSchedule says when an income comes. Day is null unless Kind is day_of_month.
type IncomeSchedule struct {
	Kind    string `json:"kind"`
	Every   int64  `json:"every"`
	Day     *int64 `json:"day"`
	Weekend string `json:"weekend"`
}

// IncomeSplitRef is the place of an income in a salary paid in parts.
type IncomeSplitRef struct {
	ID string `json:"id"`
}

// IncomeTerms are what an income and a split salary share.
type IncomeTerms struct {
	Name          string  `json:"name"`
	Amount        Money   `json:"amount"`
	AmountKind    string  `json:"amount_kind"`
	AccountID     *string `json:"account_id"`
	StartDate     string  `json:"start_date"`
	EndDate       *string `json:"end_date"`
	PayerKey      *string `json:"payer_key"`
	StartsStretch bool    `json:"starts_stretch"`
	Notes         *string `json:"notes"`
}

// Income is an expected income. Split is set on a part of a split salary.
type Income struct {
	ID string `json:"id"`
	IncomeTerms
	Schedule  IncomeSchedule  `json:"schedule"`
	Split     *IncomeSplitRef `json:"split"`
	Version   int64           `json:"version"`
	CreatedAt string          `json:"created_at"`
	UpdatedAt string          `json:"updated_at"`
}

// IncomeSplitPart is one part of a split salary; it is the expected income IncomeID. Percent is set with share percent.
type IncomeSplitPart struct {
	IncomeID string         `json:"income_id"`
	Share    string         `json:"share"`
	Amount   Money          `json:"amount"`
	Percent  *string        `json:"percent"`
	Schedule IncomeSchedule `json:"schedule"`
}

// IncomeSplit is a salary paid in parts. Amount is the whole.
type IncomeSplit struct {
	ID string `json:"id"`
	IncomeTerms
	Parts     []IncomeSplitPart `json:"parts"`
	Version   int64             `json:"version"`
	CreatedAt string            `json:"created_at"`
	UpdatedAt string            `json:"updated_at"`
}

// PaidFrom is the salary a commitment is paid from every time.
type PaidFrom struct {
	IncomeID *string `json:"income_id"`
	Pick     *string `json:"pick"`
}

// CreateIncome creates an expected income from the writable members.
func (c *Client) CreateIncome(ctx context.Context, body map[string]any) (Income, error) {
	var i Income
	err := c.do(ctx, request{Method: http.MethodPost, Path: IncomePath, Body: body, Out: &i})
	return i, err
}

// GetIncome reads one expected income, or a part of a split salary.
func (c *Client) GetIncome(ctx context.Context, id string) (Income, error) {
	if err := checkID("id", id); err != nil {
		return Income{}, err
	}
	var i Income
	err := c.do(ctx, request{Method: http.MethodGet, Path: IncomePath + "/" + id, Out: &i})
	return i, err
}

// ListIncomes reads every expected income, the parts of split salaries among them.
func (c *Client) ListIncomes(ctx context.Context) ([]Income, error) {
	return listAll[Income](ctx, c, IncomePath, nil)
}

// UpdateIncome sends a merge patch, based on version.
func (c *Client) UpdateIncome(ctx context.Context, id string, version int64, patch map[string]any) (Income, error) {
	if err := checkID("id", id); err != nil {
		return Income{}, err
	}
	var i Income
	err := c.do(ctx, request{Method: http.MethodPatch, Path: IncomePath + "/" + id, Version: version, Body: patch, Out: &i})
	return i, err
}

// DeleteIncome removes an expected income, based on version.
func (c *Client) DeleteIncome(ctx context.Context, id string, version int64) error {
	if err := checkID("id", id); err != nil {
		return err
	}
	return c.do(ctx, request{Method: http.MethodDelete, Path: IncomePath + "/" + id, Version: version})
}

// CreateIncomeSplit creates a salary paid in parts.
func (c *Client) CreateIncomeSplit(ctx context.Context, body map[string]any) (IncomeSplit, error) {
	var s IncomeSplit
	err := c.do(ctx, request{Method: http.MethodPost, Path: IncomeSplitPath, Body: body, Out: &s})
	return s, err
}

// GetIncomeSplit reads one salary paid in parts.
func (c *Client) GetIncomeSplit(ctx context.Context, id string) (IncomeSplit, error) {
	if err := checkID("id", id); err != nil {
		return IncomeSplit{}, err
	}
	var s IncomeSplit
	err := c.do(ctx, request{Method: http.MethodGet, Path: IncomeSplitPath + "/" + id, Out: &s})
	return s, err
}

// ListIncomeSplits reads every salary paid in parts.
func (c *Client) ListIncomeSplits(ctx context.Context) ([]IncomeSplit, error) {
	return listAll[IncomeSplit](ctx, c, IncomeSplitPath, nil)
}

// UpdateIncomeSplit sends a merge patch, based on version.
func (c *Client) UpdateIncomeSplit(ctx context.Context, id string, version int64, patch map[string]any) (IncomeSplit, error) {
	if err := checkID("id", id); err != nil {
		return IncomeSplit{}, err
	}
	var s IncomeSplit
	err := c.do(ctx, request{Method: http.MethodPatch, Path: IncomeSplitPath + "/" + id, Version: version, Body: patch, Out: &s})
	return s, err
}

// DeleteIncomeSplit removes a salary and all its parts, based on version.
func (c *Client) DeleteIncomeSplit(ctx context.Context, id string, version int64) error {
	if err := checkID("id", id); err != nil {
		return err
	}
	return c.do(ctx, request{Method: http.MethodDelete, Path: IncomeSplitPath + "/" + id, Version: version})
}

func paidFromPath(commitmentID string) (string, error) {
	if err := checkID("commitment_id", commitmentID); err != nil {
		return "", err
	}
	return "/commitments/" + commitmentID + "/paid-from", nil
}

// GetPaidFrom reads the salary a commitment is paid from every time; 404 when none is chosen.
func (c *Client) GetPaidFrom(ctx context.Context, commitmentID string) (PaidFrom, error) {
	p, err := paidFromPath(commitmentID)
	if err != nil {
		return PaidFrom{}, err
	}
	var out PaidFrom
	err = c.do(ctx, request{Method: http.MethodGet, Path: p, Out: &out})
	return out, err
}

// SetPaidFrom chooses the salary a commitment is paid from every time. The last write wins.
func (c *Client) SetPaidFrom(ctx context.Context, commitmentID, incomeID, pick string) (PaidFrom, error) {
	p, err := paidFromPath(commitmentID)
	if err != nil {
		return PaidFrom{}, err
	}
	var out PaidFrom
	err = c.do(ctx, request{Method: http.MethodPut, Path: p, Body: map[string]any{"income_id": incomeID, "pick": pick}, Out: &out})
	return out, err
}

// ClearPaidFrom groups a commitment by its date again; 404 when none is chosen.
func (c *Client) ClearPaidFrom(ctx context.Context, commitmentID string) error {
	p, err := paidFromPath(commitmentID)
	if err != nil {
		return err
	}
	return c.do(ctx, request{Method: http.MethodDelete, Path: p})
}

// HidesBankText reports whether this token lacks banking:read: Ledger then leaves out what is made of bank text, such
// as the payer of an income. The list of offers is the route of the income area that needs that grant.
func (c *Client) HidesBankText(ctx context.Context) (bool, error) {
	err := c.do(ctx, request{Method: http.MethodGet, Path: "/expected-income-offers"})
	if IsForbidden(err) {
		return true, nil
	}
	return false, err
}
