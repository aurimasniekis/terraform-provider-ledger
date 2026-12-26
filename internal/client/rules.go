package client

import (
	"context"
	"net/http"
	"net/url"
	"strings"
)

// Error codes of the matching rule routes (ADR-0072 of go-ledger). A rule's expression that does not compile is a
// plain 400 validation_failed whose message carries the line and column.
const (
	// CodeValidationFailed is the 400 for a member the API refuses, such as an expression that does not compile.
	CodeValidationFailed = "validation_failed"
)

// MatchingRule is an optional matching rule as the Management API returns it. The routes need the administrator-only
// rules:read and rules:write grants.
type MatchingRule struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	Expression string  `json:"expression"`
	Purpose    string  `json:"purpose"`
	Confirming bool    `json:"confirming"`
	Priority   int64   `json:"priority"`
	Enabled    bool    `json:"enabled"`
	Archived   bool    `json:"archived"`
	ArchivedAt *string `json:"archived_at"`
	Version    int64   `json:"version"`
	CreatedAt  string  `json:"created_at"`
	UpdatedAt  string  `json:"updated_at"`
	// LastRun is the outcome of the latest matching run that evaluated the rule, or nil.
	LastRun *RuleLastRun `json:"last_run"`
}

// RuleLastRun is one rule's outcome in a matching run. The counts are nil when the run failed.
type RuleLastRun struct {
	At          string   `json:"at"`
	RuleVersion int64    `json:"rule_version"`
	Outcome     string   `json:"outcome"`
	Evaluated   *int64   `json:"evaluated"`
	Matched     *int64   `json:"matched"`
	Errors      *int64   `json:"errors"`
	Reasons     []string `json:"reasons"`
}

// NewMatchingRule is the body of a create. Every member is sent, so the server's defaults never decide. Creating a
// confirming rule is a sensitive write (root token or a recent sign-in).
type NewMatchingRule struct {
	Name       string `json:"name"`
	Expression string `json:"expression"`
	Purpose    string `json:"purpose"`
	Confirming bool   `json:"confirming"`
	Priority   int64  `json:"priority"`
	Enabled    bool   `json:"enabled"`
}

// CreateRule creates a rule.
func (c *Client) CreateRule(ctx context.Context, in NewMatchingRule) (MatchingRule, error) {
	var r MatchingRule
	err := c.do(ctx, request{Method: http.MethodPost, Path: "/rules", Body: in, Out: &r})
	return r, err
}

// GetRule reads one rule.
func (c *Client) GetRule(ctx context.Context, id string) (MatchingRule, error) {
	if err := checkID("id", id); err != nil {
		return MatchingRule{}, err
	}
	var r MatchingRule
	err := c.do(ctx, request{Method: http.MethodGet, Path: "/rules/" + id, Out: &r})
	return r, err
}

// ListRules reads every page of the rule list. The API lists active rules only, unless includeArchived is set (its
// archived=true filter lists archived ones only, so the list is read twice and merged), in identifier order per page.
func (c *Client) ListRules(ctx context.Context, includeArchived bool) ([]MatchingRule, error) {
	active, err := c.listRules(ctx, "false")
	if err != nil || !includeArchived {
		return active, err
	}
	archived, err := c.listRules(ctx, "true")
	if err != nil {
		return nil, err
	}
	return append(active, archived...), nil
}

func (c *Client) listRules(ctx context.Context, archived string) ([]MatchingRule, error) {
	q := url.Values{"limit": {"200"}, "archived": {archived}}
	var all []MatchingRule
	for {
		var page struct {
			Items      []MatchingRule `json:"items"`
			NextCursor *string        `json:"next_cursor"`
		}
		if err := c.do(ctx, request{Method: http.MethodGet, Path: "/rules", Query: q, Out: &page}); err != nil {
			return nil, err
		}
		all = append(all, page.Items...)
		if page.NextCursor == nil || *page.NextCursor == "" || len(page.Items) == 0 {
			return all, nil
		}
		q.Set("cursor", *page.NextCursor)
	}
}

// UpdateRule sends a JSON Merge Patch (name, expression, purpose, confirming, priority, enabled) based on version.
func (c *Client) UpdateRule(ctx context.Context, id string, version int64, patch map[string]any) (MatchingRule, error) {
	if err := checkID("id", id); err != nil {
		return MatchingRule{}, err
	}
	var r MatchingRule
	err := c.do(ctx, request{Method: http.MethodPatch, Path: "/rules/" + id, Version: version, Body: patch, Out: &r})
	return r, err
}

// ArchiveRule archives a rule: it is kept and no longer evaluated.
func (c *Client) ArchiveRule(ctx context.Context, id string, version int64) (MatchingRule, error) {
	return c.ruleTransition(ctx, id, version, "archive")
}

// UnarchiveRule makes an archived rule usable again (a sensitive write for a confirming rule).
func (c *Client) UnarchiveRule(ctx context.Context, id string, version int64) (MatchingRule, error) {
	return c.ruleTransition(ctx, id, version, "unarchive")
}

func (c *Client) ruleTransition(ctx context.Context, id string, version int64, verb string) (MatchingRule, error) {
	if err := checkID("id", id); err != nil {
		return MatchingRule{}, err
	}
	var r MatchingRule
	err := c.do(ctx, request{Method: http.MethodPost, Path: "/rules/" + id + "/" + verb, Version: version, Out: &r})
	return r, err
}

// DeleteRule deletes a rule based on version. Suggestions the rule made stay, unattributed.
func (c *Client) DeleteRule(ctx context.Context, id string, version int64) error {
	if err := checkID("id", id); err != nil {
		return err
	}
	return c.do(ctx, request{Method: http.MethodDelete, Path: "/rules/" + id, Version: version})
}

// CheckRuleExpression compiles an expression through the dry-run route (POST /rules/evaluate) with an empty sample and
// stores nothing. It returns nil when the expression compiles; a compile problem is the API's 400 validation_failed
// (see IsRuleCompileError). An evaluation problem of the empty sample is not a compile problem and is ignored.
func (c *Client) CheckRuleExpression(ctx context.Context, expression string) error {
	// Ledger trims an expression on write and counts the 1000-byte limit and the line numbers after trimming, so the
	// dry run gets the trimmed text: a heredoc's trailing newline must not fail at plan what passes at apply.
	body := map[string]any{"expression": strings.TrimSpace(expression), "transaction": map[string]string{}, "occurrence": map[string]string{}}
	return c.do(ctx, request{Method: http.MethodPost, Path: "/rules/evaluate", Body: body, Out: &struct{}{}})
}
