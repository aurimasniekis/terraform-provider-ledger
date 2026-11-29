package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestRuleRoutes(t *testing.T) {
	var seen []string
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.RequestURI()+" if-match="+r.Header.Get("If-Match"))
		raw, _ := io.ReadAll(r.Body)
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/rules":
			if !strings.Contains(string(raw), `"confirming":false`) || !strings.Contains(string(raw), `"priority":100`) {
				t.Errorf("create must send every member: %s", raw)
			}
			writeJSON(w, 201, MatchingRule{ID: idA, Name: "N", Version: 1})
		case r.Method == http.MethodPatch:
			if r.Header.Get("Content-Type") != "application/merge-patch+json" || strings.TrimSpace(string(raw)) != `{"priority":5}` {
				t.Errorf("patch: %s %s", r.Header.Get("Content-Type"), raw)
			}
			writeJSON(w, 200, MatchingRule{ID: idA, Priority: 5, Version: 2})
		case r.Method == http.MethodDelete:
			w.WriteHeader(204)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/rules":
			arch := r.URL.Query().Get("archived")
			if arch == "false" && r.URL.Query().Get("cursor") == "" {
				writeJSON(w, 200, map[string]any{"items": []MatchingRule{{ID: idA}}, "next_cursor": "c1"})
				return
			}
			id := idB
			if arch == "true" {
				id = "01JD3Y4C8V9M2Q7W5R6T0XZBNC"
			}
			writeJSON(w, 200, map[string]any{"items": []MatchingRule{{ID: id, Archived: arch == "true"}}, "next_cursor": nil})
		case r.URL.Path == "/api/v1/rules/evaluate":
			writeJSON(w, 400, map[string]any{"code": "validation_failed", "message": "bad (line 1, column 2)", "field": "expression",
				"errors": []map[string]string{{"field": "expression", "message": "bad (line 1, column 2)"}, {"field": "name", "message": "name is required"}}})
		default:
			writeJSON(w, 200, MatchingRule{ID: idA, Version: 3})
		}
	})
	ctx := context.Background()
	if r, err := c.CreateRule(ctx, NewMatchingRule{Name: "N", Expression: "true", Purpose: "matching", Priority: 100, Enabled: true}); err != nil || r.ID != idA {
		t.Fatalf("create: %+v %v", r, err)
	}
	if _, err := c.UpdateRule(ctx, idA, 1, map[string]any{"priority": 5}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ArchiveRule(ctx, idA, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := c.UnarchiveRule(ctx, idA, 3); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteRule(ctx, idA, 4); err != nil {
		t.Fatal(err)
	}
	all, err := c.ListRules(ctx, true)
	if err != nil || len(all) != 3 || !all[2].Archived {
		t.Fatalf("list with archived must page the active rules then add the archived ones: %v %+v", err, all)
	}
	active, err := c.ListRules(ctx, false)
	if err != nil || len(active) != 2 {
		t.Fatalf("active only: %v %+v", err, active)
	}
	err = c.CheckRuleExpression(ctx, "bad")
	var ae *APIError
	if !errors.As(err, &ae) || ae.FieldMessage("expression") != "bad (line 1, column 2)" || ae.FieldMessage("name") != "name is required" {
		t.Fatalf("field errors not decoded: %v %+v", err, ae)
	}
	want := []string{"/archive if-match=\"2\"", "/unarchive if-match=\"3\"", "DELETE /api/v1/rules/" + idA + " if-match=\"4\""}
	joined := strings.Join(seen, "\n")
	for _, w := range want {
		if !strings.Contains(joined, w) {
			t.Errorf("no request with %q in:\n%s", w, joined)
		}
	}
	if _, err := c.GetRule(ctx, "bad"); err == nil {
		t.Error("an invalid identifier must be refused before a request")
	}
}

func TestCheckRuleExpressionSendsTheTrimmedExpression(t *testing.T) {
	exactly1000 := "tx.description contains '" + strings.Repeat("a", 1000-len("tx.description contains ''")) + "'"
	if len(exactly1000) != 1000 {
		t.Fatalf("test setup: %d bytes", len(exactly1000))
	}
	for name, tc := range map[string]struct{ in, want string }{
		"heredoc of 1000 bytes plus a trailing newline": {exactly1000 + "\n", exactly1000},
		"leading blank lines":                           {"\n\n  tx.currency == 'EUR'\n", "tx.currency == 'EUR'"},
	} {
		t.Run(name, func(t *testing.T) {
			var got string
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				var b struct {
					Expression string `json:"expression"`
				}
				raw, _ := io.ReadAll(r.Body)
				_ = json.Unmarshal(raw, &b)
				got = b.Expression
				writeJSON(w, 200, map[string]any{"matched": false})
			})
			if err := c.CheckRuleExpression(context.Background(), tc.in); err != nil {
				t.Fatal(err)
			}
			if got != tc.want || len(got) > 1000 {
				t.Errorf("sent %q (%d bytes), want %q", got, len(got), tc.want)
			}
		})
	}
}
