package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// Error codes of the runtime settings routes (ADR-0066 of go-ledger).
const (
	// CodeSettingPinned is the 409 for a member that a configuration layer (flag, environment, .env file or YAML)
	// sets: the API never overrides it.
	CodeSettingPinned = "setting_pinned"
	// CodeSecretUnreadable is the 409 for a stored secret that does not open with the configured key-encryption key.
	CodeSecretUnreadable = "secret_unreadable"
	// CodeReclassificationRequired is the 409 for a change of the effective reporting zone sent without reclassify.
	CodeReclassificationRequired = "reclassification_required"
	// CodePasswordsRequiredForCredentialChange is the 409 for a change of single sign-on client credentials while
	// password sign-in is off.
	CodePasswordsRequiredForCredentialChange = "passwords_required_for_credential_change"
	// CodeReauthenticationRequired is the 403 a session gets for a sensitive write without a recent sign-in.
	CodeReauthenticationRequired = "reauthentication_required"
)

// Settings group names (the path parameter of /settings/{group}).
const (
	SettingsReporting          = "reporting"
	SettingsBanking            = "banking"
	SettingsRates              = "rates"
	SettingsMerchantEnrichment = "merchant_enrichment"
	SettingsAuth               = "auth"
	SettingsOIDC               = "oidc"
	SettingsPulse              = "pulse"
	SettingsMCP                = "mcp"
	SettingsLogging            = "logging"
	SettingsAlerts             = "alerts"
	SettingsJobs               = "jobs"
	SettingsAssistant          = "assistant"
	SettingsLearning           = "learning"
	SettingsAppearance         = "appearance"
	SettingsLogos              = "logos"
)

// SettingsAlertKindPrefix names the group of one alert kind: alert_kinds.<kind>.
const SettingsAlertKindPrefix = "alert_kinds."

// AlertKindNames are the kinds of alert, each with a settings group (go-ledger ADR-0125).
var AlertKindNames = []string{
	"consent_expiring", "commitment_amount_changed", "unmatched_overdue", "commitment_due_soon", "bank_refresh_failing",
	"budget_near", "budget_over", "unusual_payment", "recurring_found", "contract_ending", "assistant_stopped",
	"low_balance", "charged_twice", "job_failing", "income_late", "income_different",
}

// SettingsApplyState says whether a group's values are in force: applied, failed (a component could not rebuild after
// the last write; Code is a stable error code, never a value) or restart_required.
type SettingsApplyState struct {
	State string  `json:"state"`
	Code  string  `json:"code"`
	At    *string `json:"at"`
}

// SettingsGroup is one runtime settings group. Members holds the group's own members exactly as the API names them
// (dotted names such as refresh.interval are flat keys) and the read-only companions of its secrets
// (<name>_set, <name>_set_at, <name>_source, <name>_state). A secret itself is never returned, so it is never here.
type SettingsGroup struct {
	Version    int64
	UpdatedAt  *string
	Sources    map[string]string
	Pinned     []string
	ApplyState SettingsApplyState
	Members    map[string]json.RawMessage
}

// UnmarshalJSON splits the flat representation into the common members and the group's own.
func (g *SettingsGroup) UnmarshalJSON(b []byte) error {
	var all map[string]json.RawMessage
	if err := json.Unmarshal(b, &all); err != nil {
		return err
	}
	*g = SettingsGroup{Members: map[string]json.RawMessage{}}
	take := func(name string, into any) error {
		raw, ok := all[name]
		if !ok {
			return nil
		}
		delete(all, name)
		if err := json.Unmarshal(raw, into); err != nil {
			return fmt.Errorf("settings member %s: %w", name, err)
		}
		return nil
	}
	for name, into := range map[string]any{
		"version": &g.Version, "updated_at": &g.UpdatedAt, "sources": &g.Sources, "pinned": &g.Pinned, "apply_state": &g.ApplyState,
	} {
		if err := take(name, into); err != nil {
			return err
		}
	}
	delete(all, "group") // present on some builds; the caller knows the group it asked for
	g.Members = all
	return nil
}

// Member decodes one of the group's own members into out. It reports false when the group does not carry it.
func (g SettingsGroup) Member(name string, out any) (bool, error) {
	raw, ok := g.Members[name]
	if !ok {
		return false, nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return true, fmt.Errorf("settings member %s is not the expected type", name)
	}
	return true, nil
}

func settingsPath(group string) (string, error) {
	switch group {
	case SettingsReporting, SettingsBanking, SettingsRates, SettingsMerchantEnrichment, SettingsAuth, SettingsOIDC,
		SettingsPulse, SettingsMCP, SettingsLogging, SettingsAlerts,
		SettingsJobs, SettingsAssistant, SettingsLearning, SettingsAppearance, SettingsLogos:
		return "/settings/" + group, nil
	}
	if kind, ok := strings.CutPrefix(group, SettingsAlertKindPrefix); ok && slices.Contains(AlertKindNames, kind) {
		return "/settings/" + group, nil
	}
	return "", fmt.Errorf("%q is not a settings group", group)
}

// GetSettingsGroup reads a group's effective values. A group always exists: until it is first written it is
// synthesised with version 1.
func (c *Client) GetSettingsGroup(ctx context.Context, group string) (SettingsGroup, error) {
	p, err := settingsPath(group)
	if err != nil {
		return SettingsGroup{}, err
	}
	var g SettingsGroup
	err = c.do(ctx, request{Method: http.MethodGet, Path: p, Out: &g})
	return g, err
}

// UpdateSettingsGroup sends a JSON Merge Patch based on version: a value sets the member, nil removes the stored value
// so the member falls back to configuration or the default. A secret member takes a non-empty string to set it or nil
// to clear it. The first write to a group that has no stored row names version 1.
func (c *Client) UpdateSettingsGroup(ctx context.Context, group string, version int64, patch map[string]any) (SettingsGroup, error) {
	p, err := settingsPath(group)
	if err != nil {
		return SettingsGroup{}, err
	}
	var g SettingsGroup
	err = c.do(ctx, request{Method: http.MethodPatch, Path: p, Version: version, Body: patch, Out: &g})
	return g, err
}

// ResetSettingsGroup removes every stored member that no configuration layer pins (and clears the stored secrets),
// based on version. reclassify confirms that a reset of the reporting group removes an API zone that differs from the
// captured one.
func (c *Client) ResetSettingsGroup(ctx context.Context, group string, version int64, reclassify bool) (SettingsGroup, error) {
	p, err := settingsPath(group)
	if err != nil {
		return SettingsGroup{}, err
	}
	var body any
	if reclassify {
		body = map[string]any{"reclassify": true}
	}
	var g SettingsGroup
	err = c.do(ctx, request{Method: http.MethodDelete, Path: p, Version: version, Body: body, Out: &g})
	return g, err
}

// DeploymentSetting is one configuration-only key with the layer its value comes from. Value is absent (nil) for
// secrets, secret-file paths and application identifiers, and Set then says whether the key has a value.
type DeploymentSetting struct {
	Key    string          `json:"key"`
	Source string          `json:"source"`
	Value  json.RawMessage `json:"value"`
	Set    *bool           `json:"set"`
}

// GetDeploymentSettings reads the read-only view of the deployment settings (grant settings:read). Every page is read.
func (c *Client) GetDeploymentSettings(ctx context.Context) ([]DeploymentSetting, error) {
	q := url.Values{}
	var all []DeploymentSetting
	for {
		var page struct {
			Items      []DeploymentSetting `json:"items"`
			NextCursor *string             `json:"next_cursor"`
		}
		if err := c.do(ctx, request{Method: http.MethodGet, Path: "/settings/deployment", Query: q, Out: &page}); err != nil {
			return nil, err
		}
		all = append(all, page.Items...)
		if page.NextCursor == nil || *page.NextCursor == "" || len(page.Items) == 0 {
			return all, nil
		}
		q.Set("cursor", *page.NextCursor)
	}
}
