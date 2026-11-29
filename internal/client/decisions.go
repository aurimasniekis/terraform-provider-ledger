package client

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// Decision objects (go-ledger ADR-0060 and ADR-0066, tasks S8 and S9): the decision providers and tasks are
// settings-shaped objects (same members, version, sources, pinned and apply_state as a settings group, so they decode
// into SettingsGroup), one instance per name; consents are records that are granted and revoked.

// Decision object kinds, as the resource type names spell them.
const (
	DecisionProviderObject = "decision_provider"
	DecisionTaskObject     = "decision_task"
)

// Decision provider, task and purpose names fixed by go-ledger (ADR-0060).
var (
	DecisionProviderNames = []string{"openrouter", "openai", "anthropic", "typesafe"}
	DecisionTaskNames     = []string{"categorisation", "label_suggestion", "alerts", "payment_matching"}
)

// Error codes of the consent routes.
const (
	// CodeConsentExists is the 409 for a grant while another consent for the provider and purpose is active.
	CodeConsentExists = "consent_exists"
	// CodeConsentRevoked is the 409 for a second revocation.
	CodeConsentRevoked = "consent_revoked"
)

func decisionPath(object, name string) (string, error) {
	var set []string
	var base string
	switch object {
	case DecisionProviderObject:
		set, base = DecisionProviderNames, "/decision-providers/"
	case DecisionTaskObject:
		set, base = DecisionTaskNames, "/decision-tasks/"
	default:
		return "", fmt.Errorf("%q is not a decision object", object)
	}
	for _, n := range set {
		if n == name {
			return base + name, nil
		}
	}
	return "", fmt.Errorf("%q is not a %s name", name, strings.ReplaceAll(object, "_", " "))
}

// GetDecisionObject reads a decision provider or task. It always exists: until first written it is synthesised with
// version 1. The api_key of a provider is never returned.
func (c *Client) GetDecisionObject(ctx context.Context, object, name string) (SettingsGroup, error) {
	p, err := decisionPath(object, name)
	if err != nil {
		return SettingsGroup{}, err
	}
	var g SettingsGroup
	err = c.do(ctx, request{Method: http.MethodGet, Path: p, Out: &g})
	return g, err
}

// UpdateDecisionObject sends a JSON Merge Patch based on version (see UpdateSettingsGroup).
func (c *Client) UpdateDecisionObject(ctx context.Context, object, name string, version int64, patch map[string]any) (SettingsGroup, error) {
	p, err := decisionPath(object, name)
	if err != nil {
		return SettingsGroup{}, err
	}
	var g SettingsGroup
	err = c.do(ctx, request{Method: http.MethodPatch, Path: p, Version: version, Body: patch, Out: &g})
	return g, err
}

// ResetDecisionObject removes every stored member that no configuration layer pins, and the stored key.
func (c *Client) ResetDecisionObject(ctx context.Context, object, name string, version int64) (SettingsGroup, error) {
	p, err := decisionPath(object, name)
	if err != nil {
		return SettingsGroup{}, err
	}
	var g SettingsGroup
	err = c.do(ctx, request{Method: http.MethodDelete, Path: p, Version: version, Out: &g})
	return g, err
}

// DecisionConsent is the person's recorded consent to send the listed fields to one provider for one purpose. It holds
// no secret and is never edited: it is revoked, once.
type DecisionConsent struct {
	ID           string   `json:"id"`
	Provider     string   `json:"provider"`
	Purpose      string   `json:"purpose"`
	Terms        string   `json:"terms"`
	Fields       []string `json:"fields"`
	Attestations []string `json:"attestations"`
	State        string   `json:"state"`
	GrantedBy    Actor    `json:"granted_by"`
	GrantedAt    string   `json:"granted_at"`
	RevokedBy    *Actor   `json:"revoked_by"`
	RevokedAt    *string  `json:"revoked_at"`
	Version      int64    `json:"version"`
}

// GrantConsent is the body of a grant.
type GrantConsent struct {
	Provider     string   `json:"provider"`
	Purpose      string   `json:"purpose"`
	Terms        string   `json:"terms"`
	Fields       []string `json:"fields"`
	Attestations []string `json:"attestations,omitempty"`
}

// GrantDecisionConsent records a consent (201). It needs the root token of the root account (or a recent sign-in).
func (c *Client) GrantDecisionConsent(ctx context.Context, in GrantConsent) (DecisionConsent, error) {
	var out DecisionConsent
	err := c.do(ctx, request{Method: http.MethodPost, Path: "/decision-consents", Body: in, Out: &out})
	return out, err
}

// GetDecisionConsent reads one consent.
func (c *Client) GetDecisionConsent(ctx context.Context, id string) (DecisionConsent, error) {
	if err := checkID("consent identifier", id); err != nil {
		return DecisionConsent{}, err
	}
	var out DecisionConsent
	err := c.do(ctx, request{Method: http.MethodGet, Path: "/decision-consents/" + url.PathEscape(id), Out: &out})
	return out, err
}

// RevokeDecisionConsent ends a consent. A consent is revoked once: a second call is 409 consent_revoked.
func (c *Client) RevokeDecisionConsent(ctx context.Context, id string) (DecisionConsent, error) {
	if err := checkID("consent identifier", id); err != nil {
		return DecisionConsent{}, err
	}
	var out DecisionConsent
	err := c.do(ctx, request{Method: http.MethodPost, Path: "/decision-consents/" + url.PathEscape(id) + "/revoke", Out: &out})
	return out, err
}

// ListDecisionConsents reads every page, optionally filtered by provider, purpose and state (empty means any).
func (c *Client) ListDecisionConsents(ctx context.Context, provider, purpose, state string) ([]DecisionConsent, error) {
	q := url.Values{}
	for k, v := range map[string]string{"provider": provider, "purpose": purpose, "state": state} {
		if v != "" {
			q.Set(k, v)
		}
	}
	var all []DecisionConsent
	for {
		var page struct {
			Items      []DecisionConsent `json:"items"`
			NextCursor *string           `json:"next_cursor"`
		}
		if err := c.do(ctx, request{Method: http.MethodGet, Path: "/decision-consents", Query: q, Out: &page}); err != nil {
			return nil, err
		}
		all = append(all, page.Items...)
		if page.NextCursor == nil || *page.NextCursor == "" || len(page.Items) == 0 {
			return all, nil
		}
		q.Set("cursor", *page.NextCursor)
	}
}
