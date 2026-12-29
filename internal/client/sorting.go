package client

import (
	"context"
	"net/http"
	"net/url"
)

// Sorting rules (go-ledger ADR-0123): when a payment matches, give it a category, labels, a title or a merchant. The
// merchant names and the count of payments that the API also answers with are bank-derived and not decoded.

// CodeSortingRuleConflict is the 409 for a rule that contradicts another one.
const CodeSortingRuleConflict = "sorting_rule_conflict"

// CodeSortingRuleInUse is the 409 for deleting a merchant that sorting rules use.
const CodeSortingRuleInUse = "sorting_rule_in_use"

// SortingMatch is when a rule applies: a merchant or words of the bank's text, and all else that is set.
type SortingMatch struct {
	MerchantID  *string `json:"merchant_id,omitempty"`
	Words       *string `json:"words,omitempty"`
	Direction   *string `json:"direction,omitempty"`
	AmountFrom  *Money  `json:"amount_from,omitempty"`
	AmountBelow *Money  `json:"amount_below,omitempty"`
}

// SortingSet is what a rule gives. At least one member is set.
type SortingSet struct {
	CategoryID *string  `json:"category_id,omitempty"`
	LabelIDs   []string `json:"label_ids,omitempty"`
	Title      *string  `json:"title,omitempty"`
	MerchantID *string  `json:"merchant_id,omitempty"`
}

// SortingRule is a stored rule.
type SortingRule struct {
	ID        string       `json:"id"`
	Match     SortingMatch `json:"match"`
	Set       SortingSet   `json:"set"`
	Enabled   bool         `json:"enabled"`
	MadeBy    string       `json:"made_by"`
	Version   int64        `json:"version"`
	CreatedAt string       `json:"created_at"`
	UpdatedAt string       `json:"updated_at"`
}

// SortingRuleInput is the writable part of a rule. match and set replace the stored ones as a whole.
type SortingRuleInput struct {
	Match   SortingMatch `json:"match"`
	Set     SortingSet   `json:"set"`
	Enabled bool         `json:"enabled"`
}

// SortingRuleFilter narrows a list. Empty members are not sent.
type SortingRuleFilter struct{ MerchantID, CategoryID string }

// CreateSortingRule creates one rule.
func (c *Client) CreateSortingRule(ctx context.Context, in SortingRuleInput) (SortingRule, error) {
	var r SortingRule
	err := c.do(ctx, request{Method: http.MethodPost, Path: "/sorting-rules", Body: in, Out: &r})
	return r, err
}

// GetSortingRule reads one rule.
func (c *Client) GetSortingRule(ctx context.Context, id string) (SortingRule, error) {
	if err := checkID("id", id); err != nil {
		return SortingRule{}, err
	}
	var r SortingRule
	err := c.do(ctx, request{Method: http.MethodGet, Path: "/sorting-rules/" + id, Out: &r})
	return r, err
}

// ListSortingRules reads every rule that passes the filter, oldest first.
func (c *Client) ListSortingRules(ctx context.Context, f SortingRuleFilter) ([]SortingRule, error) {
	q := url.Values{}
	if f.MerchantID != "" {
		q.Set("merchant_id", f.MerchantID)
	}
	if f.CategoryID != "" {
		q.Set("category_id", f.CategoryID)
	}
	return listAll[SortingRule](ctx, c, "/sorting-rules", q)
}

// UpdateSortingRule replaces the writable part of a rule, based on version.
func (c *Client) UpdateSortingRule(ctx context.Context, id string, version int64, in SortingRuleInput) (SortingRule, error) {
	if err := checkID("id", id); err != nil {
		return SortingRule{}, err
	}
	var r SortingRule
	err := c.do(ctx, request{Method: http.MethodPatch, Path: "/sorting-rules/" + id, Version: version, Body: in, Out: &r})
	return r, err
}

// DeleteSortingRule deletes a rule, based on version. The values it gave to transactions stay.
func (c *Client) DeleteSortingRule(ctx context.Context, id string, version int64) error {
	if err := checkID("id", id); err != nil {
		return err
	}
	return c.do(ctx, request{Method: http.MethodDelete, Path: "/sorting-rules/" + id, Version: version})
}
