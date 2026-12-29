package client

import (
	"context"
	"net/http"
	"net/url"
)

// Budgets (go-ledger ADR-0124): a monthly limit in one currency for a category or a label, with its history of amounts.
// What has been used of a budget is worked out from bank transactions; the provider does not decode it, so it can never
// reach Terraform state.

// BudgetAmount is the amount from a month on, until the next one. A nil amount ends the budget from that month.
type BudgetAmount struct {
	FromMonth string `json:"from_month"`
	Amount    *Money `json:"amount"`
}

// BudgetTarget names the category or the label a budget is for. Only the identifier is read.
type BudgetTarget struct {
	ID string `json:"id"`
}

// Budget is a budget as the Management API returns it, without the standing and the average.
type Budget struct {
	ID       string         `json:"id"`
	Category *BudgetTarget  `json:"category"`
	Label    *BudgetTarget  `json:"label"`
	Currency string         `json:"currency"`
	Amounts  []BudgetAmount `json:"amounts"`
	// Notify is whether the budget alerts speak of the budget; absent from a Ledger without the switch.
	Notify    *bool  `json:"notify"`
	Version   int64  `json:"version"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// Latest is the last entry of the history: what the budget is from its month on. ok is false for an empty history.
func (b Budget) Latest() (BudgetAmount, bool) {
	var last BudgetAmount
	for _, a := range b.Amounts {
		if a.FromMonth >= last.FromMonth {
			last = a
		}
	}
	return last, len(b.Amounts) > 0
}

// CreateBudget creates a budget from the writable members (category_id or label_id, from_month, amount, notify).
func (c *Client) CreateBudget(ctx context.Context, body map[string]any) (Budget, error) {
	var b Budget
	err := c.do(ctx, request{Method: http.MethodPost, Path: "/budgets", Body: body, Out: &b})
	return b, err
}

// GetBudget reads one budget.
func (c *Client) GetBudget(ctx context.Context, id string) (Budget, error) {
	if err := checkID("id", id); err != nil {
		return Budget{}, err
	}
	var b Budget
	err := c.do(ctx, request{Method: http.MethodGet, Path: "/budgets/" + id, Out: &b})
	return b, err
}

// ListBudgets reads every budget, oldest first.
func (c *Client) ListBudgets(ctx context.Context) ([]Budget, error) {
	return listAll[Budget](ctx, c, "/budgets", nil)
}

// UpdateBudget sets the amount from a month on (nil ends the budget), based on version.
func (c *Client) UpdateBudget(ctx context.Context, id string, version int64, body map[string]any) (Budget, error) {
	if err := checkID("id", id); err != nil {
		return Budget{}, err
	}
	var b Budget
	err := c.do(ctx, request{Method: http.MethodPatch, Path: "/budgets/" + id, Version: version, Body: body, Out: &b})
	return b, err
}

// DeleteBudget removes a budget and its history, based on version.
func (c *Client) DeleteBudget(ctx context.Context, id string, version int64) error {
	if err := checkID("id", id); err != nil {
		return err
	}
	return c.do(ctx, request{Method: http.MethodDelete, Path: "/budgets/" + id, Version: version})
}

// listAll reads every page of a cursor-paged list.
func listAll[T any](ctx context.Context, c *Client, path string, filter url.Values) ([]T, error) {
	q := url.Values{"limit": {"200"}}
	for k, v := range filter {
		q[k] = v
	}
	var all []T
	for {
		var page struct {
			Items      []T     `json:"items"`
			NextCursor *string `json:"next_cursor"`
		}
		if err := c.do(ctx, request{Method: http.MethodGet, Path: path, Query: q, Out: &page}); err != nil {
			return nil, err
		}
		all = append(all, page.Items...)
		if page.NextCursor == nil || *page.NextCursor == "" || len(page.Items) == 0 {
			return all, nil
		}
		q.Set("cursor", *page.NextCursor)
	}
}

// Lacks reports whether the server has no route for the collection at path: a Ledger older than the feature answers
// 404 where one that has it answers the list or refuses it (403). Any other failure is returned.
func (c *Client) Lacks(ctx context.Context, path string) (bool, error) {
	err := c.do(ctx, request{Method: http.MethodGet, Path: path, Query: url.Values{"limit": {"1"}}})
	switch {
	case IsNotFound(err):
		return true, nil
	case IsForbidden(err):
		return false, nil
	}
	return false, err
}
