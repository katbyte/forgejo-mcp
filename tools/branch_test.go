package tools

import (
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
)

const (
	mainSHA = "1111111111aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	workSHA = "2222222222bbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// branchJSON is one branch at a commit, with what else is given.
func branchJSON(name, sha string, more ...string) string {
	extra := ""
	if len(more) > 0 {
		extra = "," + strings.Join(more, ",")
	}

	return `{"name":"` + name + `","commit":{"id":"` + sha + `","message":"the change\n\nmore about it","author":{"name":"Alice","username":"alice"},"timestamp":"2026-12-01T00:00:00Z"},"user_can_push":true,"user_can_merge":true` + extra + `}`
}

func TestBranchList(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerList("GET /repos/acme/tools/branches", list(branchJSON("main", mainSHA, `"protected":true`), branchJSON("work", workSHA)), 2)
	out := session(t, fj, Options{}).Call(t, "branch_list", map[string]any{"repo": "acme/tools"})
	rows := acctest.Rows(t, out["branches"], "branches")
	if len(rows) != 2 || rows[0]["branch"] != "main" || !acctest.BoolOf(rows[0]["protected"]) || rows[0]["message"] != "the change" || rows[0]["author"] != "alice" {
		t.Errorf("the branches = %v", rows)
	}
}

func TestBranchGet(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/branches/main", branchJSON("main", mainSHA, `"protected":true,"effective_branch_protection_name":"main","required_approvals":2,"enable_status_check":true,"status_check_contexts":["ci/build"]`))
	fj.Answer("GET /repos/acme/tools/branches/work", branchJSON("work", workSHA))
	fj.Answer("GET /repos/acme/tools/compare/main...work", `{"total_commits":3,"commits":[]}`)
	fj.NotFound("GET /repos/acme/tools/branches/gone", "")
	suite := session(t, fj, Options{})

	out := suite.Call(t, "branch_get", map[string]any{"repo": "acme/tools", "branch": "main"})
	if !acctest.BoolOf(out["default"]) || out["rule"] != "main" || acctest.Num(t, out["approvals"], "approvals") != 2 || strings.Join(acctest.Strs(t, out["status_checks"], "status_checks"), ",") != "ci/build" {
		t.Errorf("the default branch = %v", out)
	}
	if out := suite.Call(t, "branch_get", map[string]any{"repo": "acme/tools", "branch": "work"}); acctest.Num(t, out["ahead_of_default"], "ahead_of_default") != 3 {
		t.Errorf("a branch ahead = %v", out)
	}
	holds(t, "no such branch", suite.CallErr(t, "branch_get", map[string]any{"repo": "acme/tools", "branch": "gone"}), "acme/tools has no branch gone", "branch_list")
}

func TestBranchCreate(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerMade("POST /repos/acme/tools/branches", branchJSON("work", mainSHA))
	fj.Answer("GET /repos/acme/tools/branches/work", branchJSON("work", mainSHA))
	suite := session(t, fj, everything)

	if out := suite.Call(t, "branch_create", map[string]any{"repo": "acme/tools", "branch": "work", "dry_run": true}); changesOf(t, out) != "would make the branch work at main" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /repos/acme/tools/branches")
	out := suite.Call(t, "branch_create", map[string]any{"repo": "acme/tools", "branch": "work", "from": "v1.0"})
	if changesOf(t, out) != "made the branch work at v1.0" || acctest.Object(t, out["branch"], "branch")["commit"] != mainSHA {
		t.Errorf("made = %v", out)
	}
	if sent := body(t, fj.Last("POST /repos/acme/tools/branches")); sent["new_branch_name"] != "work" || sent["old_ref_name"] != "v1.0" {
		t.Errorf("sent %v", sent)
	}
	fj.Fail("POST /repos/acme/tools/branches", 409, "The branch already exists.")
	holds(t, "a name in use", suite.CallErr(t, "branch_create", map[string]any{"repo": "acme/tools", "branch": "work"}), "was not made", "already exists")
}

func TestBranchRename(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/branches/work", branchJSON("work", workSHA))
	fj.AnswerNothing("PATCH /repos/acme/tools/branches/work")
	fj.Answer("GET /repos/acme/tools/branches/next", branchJSON("next", workSHA))
	suite := session(t, fj, everything)

	if out := suite.Call(t, "branch_rename", map[string]any{"repo": "acme/tools", "branch": "work", "to": "work"}); out["note"] != "nothing to do: it has that name already" {
		t.Errorf("the same name = %v", out)
	}
	if out := suite.Call(t, "branch_rename", map[string]any{"repo": "acme/tools", "branch": "work", "to": "next", "dry_run": true}); changesOf(t, out) != "would rename the branch work to next" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "PATCH /repos/acme/tools/branches/work")
	out := suite.Call(t, "branch_rename", map[string]any{"repo": "acme/tools", "branch": "work", "to": "next"})
	if changesOf(t, out) != "renamed the branch work to next" || acctest.Object(t, out["branch"], "branch")["branch"] != "next" {
		t.Errorf("renamed = %v", out)
	}
	if sent := body(t, fj.Last("PATCH /repos/acme/tools/branches/work")); sent["name"] != "next" {
		t.Errorf("sent %v", sent)
	}
}

func TestBranchDelete(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/branches/main", branchJSON("main", mainSHA))
	fj.Answer("GET /repos/acme/tools/branches/work", branchJSON("work", workSHA))
	fj.Answer("GET /repos/acme/tools/compare/main...work", `{"total_commits":2,"commits":[]}`)
	fj.AnswerNothing("DELETE /repos/acme/tools/branches/work")
	suite := session(t, fj, everything)

	// the commits only it has are said before anything goes
	out := suite.Call(t, "branch_delete", map[string]any{"repo": "acme/tools", "branch": "work"})
	if changesOf(t, out) != "would delete the branch work at 2222222222, which has 2 commits the default branch main does not" || !acctest.BoolOf(out["dry_run"]) {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /repos/acme/tools/branches/work")
	if out := suite.Call(t, "branch_delete", map[string]any{"repo": "acme/tools", "branch": "work", "confirm": true}); !strings.HasPrefix(changesOf(t, out), "deleted the branch work at 2222222222") {
		t.Errorf("with confirm = %v", out)
	}
	holds(t, "the default branch", suite.CallErr(t, "branch_delete", map[string]any{"repo": "acme/tools", "branch": "main", "confirm": true}), "main is the default branch", "repo_edit")
}

const (
	bareTagJSON      = `{"name":"v1.0","id":"` + mainSHA + `","commit":{"sha":"` + mainSHA + `","created":"2026-12-01T00:00:00Z"}}`
	annotatedTagJSON = `{"name":"v2.0","id":"3333333333cccccccccccccccccccccccccccccc","message":"the second\n","commit":{"sha":"` + workSHA + `","created":"2026-12-02T00:00:00Z"}}`
)

func TestTagListAndGet(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerList("GET /repos/acme/tools/tags", list(bareTagJSON, annotatedTagJSON), 2)
	fj.Answer("GET /repos/acme/tools/tags/v1.0", bareTagJSON)
	fj.Answer("GET /repos/acme/tools/tags/v2.0", annotatedTagJSON)
	fj.Answer("GET /repos/acme/tools/git/tags/3333333333cccccccccccccccccccccccccccccc", `{"sha":"3333333333cccccccccccccccccccccccccccccc","tag":"v2.0","tagger":{"name":"Alice","date":"2026-12-02T01:00:00Z"},"verification":{"verified":false,"reason":"gpg.error.not_signed_commit"}}`)
	fj.NotFound("GET /repos/acme/tools/tags/v9", "")
	suite := session(t, fj, Options{})

	rows := acctest.Rows(t, suite.Call(t, "tag_list", map[string]any{"repo": "acme/tools"})["tags"], "tags")
	if len(rows) != 2 || rows[0]["annotated"] != nil || !acctest.BoolOf(rows[1]["annotated"]) || rows[1]["message"] != "the second" {
		t.Errorf("the tags = %v", rows)
	}

	// a bare tag is its commit, and needs no second read
	if out := suite.Call(t, "tag_get", map[string]any{"repo": "acme/tools", "tag": "v1.0"}); out["commit"] != mainSHA || out["object"] != nil {
		t.Errorf("a bare tag = %v", out)
	}
	out := suite.Call(t, "tag_get", map[string]any{"repo": "acme/tools", "tag": "v2.0"})
	if out["tagger"] != "Alice" || out["object"] != "3333333333cccccccccccccccccccccccccccccc" || out["reason"] != "not signed commit" {
		t.Errorf("an annotated tag = %v", out)
	}
	holds(t, "no such tag", suite.CallErr(t, "tag_get", map[string]any{"repo": "acme/tools", "tag": "v9"}), "has no tag v9")
}

func TestTagCreateAndDelete(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerMade("POST /repos/acme/tools/tags", annotatedTagJSON)
	fj.Answer("GET /repos/acme/tools/tags/v2.0", annotatedTagJSON)
	fj.AnswerNothing("DELETE /repos/acme/tools/tags/v2.0")
	suite := session(t, fj, everything)

	if out := suite.Call(t, "tag_create", map[string]any{"repo": "acme/tools", "tag": "v2.0", "dry_run": true}); changesOf(t, out) != "would make the tag v2.0 at main" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /repos/acme/tools/tags")
	out := suite.Call(t, "tag_create", map[string]any{"repo": "acme/tools", "tag": "v2.0", "target": "work", "message": "the second"})
	if changesOf(t, out) != "made the annotated tag v2.0 at work" || acctest.Object(t, out["tag"], "tag")["commit"] != workSHA {
		t.Errorf("made = %v", out)
	}
	if sent := body(t, fj.Last("POST /repos/acme/tools/tags")); sent["tag_name"] != "v2.0" || sent["target"] != "work" || sent["message"] != "the second" {
		t.Errorf("sent %v", sent)
	}

	if out := suite.Call(t, "tag_delete", map[string]any{"repo": "acme/tools", "tag": "v2.0"}); changesOf(t, out) != "would delete the tag v2.0, at 2222222222" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /repos/acme/tools/tags/v2.0")
	if out := suite.Call(t, "tag_delete", map[string]any{"repo": "acme/tools", "tag": "v2.0", "confirm": true}); changesOf(t, out) != "deleted the tag v2.0, at 2222222222" {
		t.Errorf("with confirm = %v", out)
	}
}
