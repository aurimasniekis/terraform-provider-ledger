package client

import (
	"context"
	"net/http"
)

// Contracts (go-ledger ADR-0124): the lease, loan or fixed term behind a commitment. The figures Ledger works out from
// payments are not decoded, so they can never reach Terraform state.

// Contract is a commitment's contract. Every amount is in the commitment's currency.
type Contract struct {
	CommitmentID    string  `json:"commitment_id"`
	Kind            string  `json:"kind"`
	SignedOn        *string `json:"signed_on"`
	PaidBeforeCount *int64  `json:"paid_before_count"`
	Total           *Money  `json:"total"`
	Deposit         *Money  `json:"deposit"`
	Final           *Money  `json:"final"`
	PaidBefore      *Money  `json:"paid_before"`
	Version         int64   `json:"version"`
	CreatedAt       string  `json:"created_at"`
	UpdatedAt       string  `json:"updated_at"`
}

// ContractInput is the whole writable contract: what is null is not known.
type ContractInput struct {
	Kind            string  `json:"kind"`
	SignedOn        *string `json:"signed_on"`
	PaidBeforeCount *int64  `json:"paid_before_count"`
	Total           *Money  `json:"total"`
	Deposit         *Money  `json:"deposit"`
	Final           *Money  `json:"final"`
	PaidBefore      *Money  `json:"paid_before"`
}

func contractPath(commitmentID string) (string, error) {
	if err := checkID("commitment_id", commitmentID); err != nil {
		return "", err
	}
	return "/commitments/" + commitmentID + "/contract", nil
}

// GetContract reads a commitment's contract; 404 when it has none.
func (c *Client) GetContract(ctx context.Context, commitmentID string) (Contract, error) {
	p, err := contractPath(commitmentID)
	if err != nil {
		return Contract{}, err
	}
	var k Contract
	err = c.do(ctx, request{Method: http.MethodGet, Path: p, Out: &k})
	return k, err
}

// SetContract replaces a commitment's contract. version is 0 to make one where there is none.
func (c *Client) SetContract(ctx context.Context, commitmentID string, version int64, in ContractInput) (Contract, error) {
	p, err := contractPath(commitmentID)
	if err != nil {
		return Contract{}, err
	}
	var k Contract
	err = c.do(ctx, request{Method: http.MethodPut, Path: p, Version: version, Body: in, Out: &k})
	return k, err
}

// DeleteContract removes a commitment's contract, based on version.
func (c *Client) DeleteContract(ctx context.Context, commitmentID string, version int64) error {
	p, err := contractPath(commitmentID)
	if err != nil {
		return err
	}
	return c.do(ctx, request{Method: http.MethodDelete, Path: p, Version: version})
}
