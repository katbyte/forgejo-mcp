package tools

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/forgejo-mcp/sdk/forgejotest"
	"github.com/katbyte/go-kt/mcp/acctest"
)

// What a Forgejo 15 server answers, cut to the fields the tools read, with invented names: alice is the token's user and an administrator, bob is
// another user, and acme is an organization with a repository called tools.

const (
	aliceJSON = `{"id":1,"login":"alice","full_name":"Alice","email":"alice@example.com","is_admin":true,"active":true,"created":"2025-01-02T03:04:05Z","last_login":"2026-12-01T00:00:00Z","visibility":"public"}`
	bobJSON   = `{"id":2,"login":"bob","full_name":"Bob","email":"bob@example.com","active":true,"created":"2025-02-03T04:05:06Z","last_login":"2026-11-01T00:00:00Z","visibility":"public"}`
	acmeJSON  = `{"id":3,"name":"acme","username":"acme","full_name":"Acme","description":"tools for everyone","visibility":"public","repo_admin_change_team_access":true}`

	whoami   = "GET /user"
	acmeCall = "GET /orgs/acme"
)

// repoJSON is a repository of acme's or alice's as Forgejo answers it, with any further fields given as raw JSON: "archived":true.
func repoJSON(full string, id int, more ...string) string {
	owner, name, _ := strings.Cut(full, "/")
	fields := []string{
		fmt.Sprintf(`"id":%d,"name":%q,"full_name":%q,"owner":{"id":3,"login":%q}`, id, name, full, owner),
		`"default_branch":"main","permissions":{"admin":true,"push":true,"pull":true},"has_issues":true,"has_pull_requests":true,"has_actions":true`,
		`"created_at":"2025-03-04T05:06:07Z","updated_at":"2026-12-01T00:00:00Z","mirror_interval":"","object_format_name":"sha1"`,
		fmt.Sprintf(`"html_url":"https://forgejo.example.com/%s","clone_url":"https://forgejo.example.com/%s.git"`, full, full),
	}

	return "{" + strings.Join(slices.Concat(fields, more), ",") + "}"
}

// list is JSON rows as a list.
func list(rows ...string) string { return "[" + strings.Join(rows, ",") + "]" }

// listOf reads a decoded list of anything, as a request sent it, failing the test when it is no list.
func listOf(t *testing.T, v any, field string) []any {
	t.Helper()

	got, ok := v.([]any)
	if !ok {
		t.Fatalf("%s is %T (%v), want a list", field, v, v)
	}

	return got
}

// withUser is a canned Forgejo that knows who the token's user is: alice, an administrator.
func withUser(t *testing.T) *forgejotest.Server {
	t.Helper()

	fj := forgejotest.New(t)
	fj.Answer(whoami, aliceJSON)

	return fj
}

// withRepo is withUser that also has acme's repository tools, numbered 7.
func withRepo(t *testing.T) *forgejotest.Server {
	t.Helper()

	fj := withUser(t)
	fj.Answer("GET /repos/acme/tools", repoJSON("acme/tools", 7))
	fj.Answer("GET /repositories/7", repoJSON("acme/tools", 7))

	return fj
}

// names is one field of every row of a list in an answer.
func names(t *testing.T, out map[string]any, list, field string) []string {
	t.Helper()

	rows := acctest.Rows(t, out[list], list)
	got := make([]string, 0, len(rows))
	for _, row := range rows {
		got = append(got, acctest.Str(row[field]))
	}

	return got
}

// changesOf is the changes a write answers, as one line.
func changesOf(t *testing.T, out map[string]any) string {
	t.Helper()

	return strings.Join(acctest.Strs(t, out["changes"], "changes"), "; ")
}

// holds fails the test when text does not hold every one of the parts.
func holds(t *testing.T, what, text string, parts ...string) {
	t.Helper()

	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Errorf("%s = %q, wants %q in it", what, text, part)
		}
	}
}

// none fails the test when the canned server was sent any call of the kinds given: a dry run that wrote, a delete made without confirm.
func none(t *testing.T, fj *forgejotest.Server, calls ...string) {
	t.Helper()

	for _, call := range calls {
		if got := fj.Requests(call); len(got) > 0 {
			t.Errorf("%s was sent %d times", call, len(got))
		}
	}
}
