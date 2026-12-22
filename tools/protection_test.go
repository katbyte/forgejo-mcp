package tools

import (
	"net/http"
	"strings"
	"testing"

	"github.com/katbyte/forgejo-mcp/sdk/forgejotest"
	"github.com/katbyte/go-kt/mcp/acctest"
)

const (
	mainRuleJSON = `{"rule_name":"main","enable_push":true,"enable_push_whitelist":true,"push_whitelist_usernames":["alice"],"required_approvals":1,"enable_status_check":true,"status_check_contexts":["ci/build"],"updated_at":"2026-12-01T00:00:00Z"}`
	vTagRuleJSON = `{"id":3,"name_pattern":"v*","whitelist_usernames":["alice"],"whitelist_teams":[],"updated_at":"2026-12-01T00:00:00Z"}`
)

func TestBranchProtections(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/branch_protections", list(mainRuleJSON))
	fj.Answer("GET /repos/acme/tools/branch_protections/main", mainRuleJSON)
	fj.NotFound("GET /repos/acme/tools/branch_protections/dev", "")
	suite := session(t, fj, Options{})

	rows := acctest.Rows(t, suite.Call(t, "branch_protections", map[string]any{"repo": "acme/tools"})["rules"], "rules")
	if len(rows) != 1 || rows[0]["rule"] != "main" || !acctest.BoolOf(rows[0]["push_only_listed"]) || strings.Join(acctest.Strs(t, rows[0]["status_checks"], "status_checks"), ",") != "ci/build" {
		t.Errorf("the rules = %v", rows)
	}
	if rows := acctest.Rows(t, suite.Call(t, "branch_protections", map[string]any{"repo": "acme/tools", "rule": "main"})["rules"], "rules"); len(rows) != 1 {
		t.Errorf("one rule = %v", rows)
	}
	holds(t, "no such rule", suite.CallErr(t, "branch_protections", map[string]any{"repo": "acme/tools", "rule": "dev"}), "has no branch protection rule dev")
}

func TestBranchProtectionSet(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.NotFound("GET /repos/acme/tools/branch_protections/release/*", "")
	fj.AnswerMade("POST /repos/acme/tools/branch_protections", `{"rule_name":"release/*"}`)
	fj.Answer("GET /repos/acme/tools/branch_protections/main", mainRuleJSON)
	fj.Answer("PATCH /repos/acme/tools/branch_protections/main", mainRuleJSON)
	suite := session(t, fj, everything)

	// a new rule, for a pattern with a slash in it
	if out := suite.Call(t, "branch_protection_set", map[string]any{"repo": "acme/tools", "rule": "release/*", "push": false, "dry_run": true}); changesOf(t, out) != "would protect release/*" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /repos/acme/tools/branch_protections")
	fj.Then("POST /repos/acme/tools/branch_protections", func(forgejotest.Request) {
		fj.Answer("GET /repos/acme/tools/branch_protections/release/*", `{"rule_name":"release/*","enable_push":false,"required_approvals":2}`)
	})
	out := suite.Call(t, "branch_protection_set", map[string]any{"repo": "acme/tools", "rule": "release/*", "push": false, "approvals": 2})
	if acctest.Object(t, out["rule"], "rule")["approvals"] != float64(2) {
		t.Errorf("made = %v", out)
	}
	if sent := body(t, fj.Last("POST /repos/acme/tools/branch_protections")); sent["rule_name"] != "release/*" || !acctest.IsBool(sent["enable_push"], false) || sent["required_approvals"] != float64(2) {
		t.Errorf("sent %v", sent)
	}

	// a rule there already is changed in what is given and nothing else; what is so already is not sent
	out = suite.Call(t, "branch_protection_set", map[string]any{"repo": "acme/tools", "rule": "main", "approvals": 2, "push": true, "status_checks": []string{"ci/build", "ci/test"}, "dry_run": true})
	if got := strings.Join(acctest.Strs(t, out["changes"], "changes"), "; "); !strings.Contains(got, "the approvals needed from 1 to 2") || !strings.Contains(got, "the statuses that have to pass") || strings.Contains(got, "pushing") {
		t.Errorf("the changes = %q", got)
	}
	none(t, fj, "PATCH /repos/acme/tools/branch_protections/main")
	suite.Call(t, "branch_protection_set", map[string]any{"repo": "acme/tools", "rule": "main", "approvals": 2, "push": true})
	sent := body(t, fj.Last("PATCH /repos/acme/tools/branch_protections/main"))
	if sent["required_approvals"] != float64(2) || sent["enable_push"] != nil || len(sent) != 1 {
		t.Errorf("only what changes is sent, and sent %v", sent)
	}

	if out := suite.Call(t, "branch_protection_set", map[string]any{"repo": "acme/tools", "rule": "main", "push": true}); out["note"] != "nothing to do: it is that way already" {
		t.Errorf("as it is = %v", out)
	}
	holds(t, "nothing given", suite.CallErr(t, "branch_protection_set", map[string]any{"repo": "acme/tools", "rule": "main"}), "nothing to change")
}

// Forgejo drops a user who cannot write to the repository from a rule without a word, so the answer says so.
func TestBranchProtectionSetLeftOut(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/branch_protections/main", mainRuleJSON)
	fj.Answer("PATCH /repos/acme/tools/branch_protections/main", mainRuleJSON)
	out := session(t, fj, everything).Call(t, "branch_protection_set", map[string]any{"repo": "acme/tools", "rule": "main", "push_users": []string{"alice", "carol"}, "merge_teams": []string{"readers"}})
	holds(t, "who was left out", acctest.Str(out["note"]), "Forgejo left out carol, readers", "can write to the repository")
}

func TestBranchProtectionDelete(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/branch_protections/main", mainRuleJSON)
	fj.AnswerNothing("DELETE /repos/acme/tools/branch_protections/main")
	fj.NotFound("GET /repos/acme/tools/branch_protections/dev", "")
	suite := session(t, fj, everything)

	if out := suite.Call(t, "branch_protection_delete", map[string]any{"repo": "acme/tools", "rule": "main"}); changesOf(t, out) != "would stop protecting main" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /repos/acme/tools/branch_protections/main")
	if out := suite.Call(t, "branch_protection_delete", map[string]any{"repo": "acme/tools", "rule": "main", "confirm": true}); changesOf(t, out) != "stopped protecting main" {
		t.Errorf("with confirm = %v", out)
	}
	holds(t, "no such rule", suite.CallErr(t, "branch_protection_delete", map[string]any{"repo": "acme/tools", "rule": "dev", "confirm": true}), "has no branch protection rule dev")
}

func TestTagProtections(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/tag_protections", list(vTagRuleJSON))
	fj.Answer("GET /repos/acme/tools/tag_protections/3", vTagRuleJSON)
	suite := session(t, fj, Options{})

	if rows := acctest.Rows(t, suite.Call(t, "tag_protections", map[string]any{"repo": "acme/tools"})["rules"], "rules"); len(rows) != 1 || rows[0]["pattern"] != "v*" {
		t.Errorf("the rules = %v", rows)
	}
	if rows := acctest.Rows(t, suite.Call(t, "tag_protections", map[string]any{"repo": "acme/tools", "id": 3})["rules"], "rules"); len(rows) != 1 || acctest.Num(t, rows[0]["id"], "id") != 3 {
		t.Errorf("one rule = %v", rows)
	}
}

func TestTagProtectionSet(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/tag_protections", list(vTagRuleJSON))
	fj.Answer("GET /repos/acme/tools/tag_protections/3", vTagRuleJSON)
	fj.AnswerMade("POST /repos/acme/tools/tag_protections", `{"id":4,"name_pattern":"release-*"}`)
	fj.Answer("GET /repos/acme/tools/tag_protections/4", `{"id":4,"name_pattern":"release-*","whitelist_usernames":["alice"]}`)
	fj.Answer("PATCH /repos/acme/tools/tag_protections/3", vTagRuleJSON)
	suite := session(t, fj, everything)

	// a pattern no rule has is a new rule
	if out := suite.Call(t, "tag_protection_set", map[string]any{"repo": "acme/tools", "pattern": "release-*", "dry_run": true}); changesOf(t, out) != "would protect the tags release-*" {
		t.Errorf("a dry run = %v", out)
	}
	out := suite.Call(t, "tag_protection_set", map[string]any{"repo": "acme/tools", "pattern": "release-*", "users": []string{"alice", "bob"}})
	if acctest.Object(t, out["rule"], "rule")["pattern"] != "release-*" || !strings.Contains(acctest.Str(out["note"]), "Forgejo left out bob") {
		t.Errorf("made = %v", out)
	}

	// a rule found by its pattern or its number is changed
	if out := suite.Call(t, "tag_protection_set", map[string]any{"repo": "acme/tools", "pattern": "v*", "users": []string{"alice"}}); out["note"] != "nothing to do: it is that way already" {
		t.Errorf("as it is = %v", out)
	}
	suite.Call(t, "tag_protection_set", map[string]any{"repo": "acme/tools", "id": 3, "pattern": "v[0-9]*"})
	if sent := body(t, fj.Last("PATCH /repos/acme/tools/tag_protections/3")); sent["name_pattern"] != "v[0-9]*" || len(sent) != 1 {
		t.Errorf("sent %v", sent)
	}
	holds(t, "neither pattern nor id", suite.CallErr(t, "tag_protection_set", map[string]any{"repo": "acme/tools", "users": []string{"alice"}}), "pattern is required, or id")

	// a number no rule has is said plainly, without the call that asked
	fj.AnswerStatus("GET /repos/acme/tools/tag_protections/9", http.StatusNotFound, `{"message":"The target couldn't be found.","url":"http://forgejo/api/swagger","errors":[]}`)
	said := suite.CallErr(t, "tag_protection_set", map[string]any{"repo": "acme/tools", "id": 9, "pattern": "x"})
	holds(t, "a rule that is not there", said, "tag protection rule 9 of acme/tools could not be read: it is not there, or the token's user cannot see it")
	if strings.Contains(said, "HTTP") || strings.Contains(said, "/api/") {
		t.Errorf("a rule that is not there = %q, which repeats the call", said)
	}
}

func TestTagProtectionDelete(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/tag_protections/3", vTagRuleJSON)
	fj.AnswerNothing("DELETE /repos/acme/tools/tag_protections/3")
	suite := session(t, fj, everything)

	if out := suite.Call(t, "tag_protection_delete", map[string]any{"repo": "acme/tools", "id": 3}); changesOf(t, out) != "would stop protecting the tags v*" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /repos/acme/tools/tag_protections/3")
	if out := suite.Call(t, "tag_protection_delete", map[string]any{"repo": "acme/tools", "id": 3, "confirm": true}); changesOf(t, out) != "stopped protecting the tags v*" {
		t.Errorf("with confirm = %v", out)
	}
}
