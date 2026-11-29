package client

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestBankApplicationRoutes(t *testing.T) {
	var seen []string
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		seen = append(seen, r.Method+" "+r.URL.EscapedPath()+" if-match="+r.Header.Get("If-Match")+" ct="+r.Header.Get("Content-Type")+" body="+strings.TrimSpace(string(raw)))
		switch r.Method {
		case http.MethodDelete:
			w.WriteHeader(204)
		case http.MethodPost:
			writeJSON(w, 201, map[string]any{"id": idA, "name": "main", "source": "api", "enabled": true, "version": 1, "apply_state": map[string]any{"state": "applied", "code": nil}})
		default:
			writeJSON(w, 200, map[string]any{"id": idA, "name": "my-app", "source": "api", "enabled": false, "base_url": nil, "private_key_set": true,
				"public_key_sha256": "ab", "version": 3, "apply_state": map[string]any{"state": "failed", "code": "secret_unreadable", "at": "2026-01-01T00:00:00Z"}})
		}
	})
	ctx := context.Background()
	yes := true
	if a, err := c.CreateBankApplication(ctx, BankApplicationCreate{Name: "main", Mode: "app", Environment: "production", AppID: "id", Enabled: &yes, PrivateKey: "PEM"}); err != nil || a.ID == nil || *a.ID != idA {
		t.Fatalf("create: %+v %v", a, err)
	}
	a, err := c.GetBankApplication(ctx, "my-app")
	if err != nil || a.Enabled || a.BaseURL != nil || a.Version == nil || *a.Version != 3 || a.ApplyState.Code != "secret_unreadable" {
		t.Fatalf("get: %+v %v", a, err)
	}
	name := "next"
	var none *string
	key := Secret("NEWPEM")
	if _, err := c.UpdateBankApplication(ctx, "my-app", 3, BankApplicationPatch{Name: &name, BaseURL: &none, PrivateKey: &key}); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteBankApplication(ctx, "next", 4); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"POST /api/v1/bank-applications if-match= ct=application/json body={\"app_id\":\"id\",\"enabled\":true,\"environment\":\"production\",\"mode\":\"app\",\"name\":\"main\",\"private_key\":\"PEM\"}",
		"GET /api/v1/bank-applications/my-app if-match= ct= body=",
		"PATCH /api/v1/bank-applications/my-app if-match=\"3\" ct=application/merge-patch+json body={\"base_url\":null,\"name\":\"next\",\"private_key\":\"NEWPEM\"}",
		"DELETE /api/v1/bank-applications/next if-match=\"4\" ct= body=",
	}
	for i, w := range want {
		if i >= len(seen) || seen[i] != w {
			t.Errorf("request %d = %q, want %q", i, seen[i], w)
		}
	}
}
