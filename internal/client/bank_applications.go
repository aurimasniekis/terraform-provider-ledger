package client

import (
	"context"
	"net/http"
	"net/url"
)

// CodeBankApplicationNameInUse is the 409 for a create or rename to a name that bank connections already record with
// a different mode or environment (C-S7-name-adoption of go-ledger ADR-0066). When the mode and environment match,
// the write is allowed and the application adopts those connections.
const CodeBankApplicationNameInUse = "bank_application_name_in_use"

// BankApplicationCreate is the body of a new bank application. BaseURL and Enabled are left out when nil (Ledger then
// uses the shared address and enables the application).
type BankApplicationCreate struct {
	Name        string
	Mode        string
	Environment string
	AppID       string
	BaseURL     *string
	Enabled     *bool
	PrivateKey  Secret
}

// BankApplicationPatch is a JSON Merge Patch of a bank application: only the members set are sent. BaseURL points at
// nil to remove the application's own address (it then uses the shared one). The private key can be replaced, never
// removed.
type BankApplicationPatch struct {
	Name        *string
	Mode        *string
	Environment *string
	AppID       *string
	BaseURL     **string
	Enabled     *bool
	PrivateKey  *Secret
}

func (p BankApplicationPatch) body() map[string]any {
	b := map[string]any{}
	if p.Name != nil {
		b["name"] = *p.Name
	}
	if p.Mode != nil {
		b["mode"] = *p.Mode
	}
	if p.Environment != nil {
		b["environment"] = *p.Environment
	}
	if p.AppID != nil {
		b["app_id"] = *p.AppID
	}
	if p.BaseURL != nil {
		if *p.BaseURL == nil {
			b["base_url"] = nil
		} else {
			b["base_url"] = **p.BaseURL
		}
	}
	if p.Enabled != nil {
		b["enabled"] = *p.Enabled
	}
	if p.PrivateKey != nil {
		b["private_key"] = p.PrivateKey.Reveal()
	}
	return b
}

func bankApplicationPath(name string) string { return "/bank-applications/" + url.PathEscape(name) }

// GetBankApplication reads one application by name (a configured one included: Source says which).
func (c *Client) GetBankApplication(ctx context.Context, name string) (BankApplication, error) {
	var a BankApplication
	err := c.do(ctx, request{Method: http.MethodGet, Path: bankApplicationPath(name), Out: &a})
	return a, err
}

// CreateBankApplication writes an application. Every write needs integrations:write and, with an API token, the root
// token of the root account. The private key is sent once and is never part of an error.
func (c *Client) CreateBankApplication(ctx context.Context, in BankApplicationCreate) (BankApplication, error) {
	body := map[string]any{"name": in.Name, "mode": in.Mode, "environment": in.Environment, "app_id": in.AppID,
		"private_key": in.PrivateKey.Reveal()}
	if in.BaseURL != nil {
		body["base_url"] = *in.BaseURL
	}
	if in.Enabled != nil {
		body["enabled"] = *in.Enabled
	}
	var a BankApplication
	err := c.do(ctx, request{Method: http.MethodPost, Path: "/bank-applications", Body: body, Out: &a})
	return a, err
}

// UpdateBankApplication changes an application, addressed by its current name, based on version.
func (c *Client) UpdateBankApplication(ctx context.Context, name string, version int64, p BankApplicationPatch) (BankApplication, error) {
	var a BankApplication
	err := c.do(ctx, request{Method: http.MethodPatch, Path: bankApplicationPath(name), Version: version, Body: p.body(), Out: &a})
	return a, err
}

// DeleteBankApplication removes an application and its stored key, based on version. Ledger refuses (409 conflict)
// when a bank connection records the application.
func (c *Client) DeleteBankApplication(ctx context.Context, name string, version int64) error {
	return c.do(ctx, request{Method: http.MethodDelete, Path: bankApplicationPath(name), Version: version})
}
