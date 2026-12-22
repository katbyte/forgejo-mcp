package tools

import (
	"strconv"
	"strings"
	"testing"

	"github.com/katbyte/forgejo-mcp/sdk/forgejotest"
	"github.com/katbyte/go-kt/mcp/acctest"
)

const (
	bugLabelJSON  = `{"id":11,"name":"bug","color":"ee0701","description":"something is wrong"}`
	orgLabelJSON  = `{"id":21,"name":"triage","color":"00aabb"}`
	milestoneJSON = `{"id":31,"title":"v1.0","state":"open","open_issues":2,"closed_issues":1,"due_on":"2027-01-31T00:00:00Z"}`
)

// issueJSON is one issue of acme/tools, with what else is given.
func issueJSON(n int, title string, more ...string) string {
	extra := ""
	if len(more) > 0 {
		extra = "," + strings.Join(more, ",")
	}
	num := strconv.Itoa(n)

	return `{"id":` + num + `00,"number":` + num + `,"title":"` + title + `","state":"open","user":{"login":"bob"},"body":"","comments":2,"created_at":"2026-12-01T00:00:00Z","updated_at":"2026-12-02T00:00:00Z","html_url":"https://forgejo.example.com/acme/tools/issues/` + num + `","repository":{"full_name":"acme/tools"}` + extra + `}`
}

// withLabels is withRepo with acme's labels and milestones, which acme/tools's issues can have.
func withLabels(t *testing.T) *forgejotest.Server {
	t.Helper()

	fj := withRepo(t)
	fj.Answer(acmeCall, acmeJSON)
	fj.AnswerList("GET /repos/acme/tools/labels", list(bugLabelJSON), 1)
	fj.AnswerList("GET /orgs/acme/labels", list(orgLabelJSON), 1)
	fj.AnswerList("GET /repos/acme/tools/milestones", list(milestoneJSON), 1)
	fj.Answer("GET /repos/acme/tools/milestones/31", milestoneJSON)

	return fj
}

func TestIssueList(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerList("GET /repos/acme/tools/issues", list(issueJSON(3, "broken", `"labels":[`+bugLabelJSON+`],"assignees":[{"login":"alice"}],"milestone":`+milestoneJSON), issueJSON(4, "change", `"pull_request":{"merged":false}`)), 2)
	suite := session(t, fj, Options{})

	out := suite.Call(t, "issue_list", map[string]any{"repo": "acme/tools", "state": "all", "kind": "both", "labels": []string{"bug", " "}, "since": "2026-11-01", "sort": "updated", "author": "bob"})
	rows := acctest.Rows(t, out["issues"], "issues")
	if len(rows) != 2 || listOf(t, rows[0]["labels"], "labels")[0] != "bug" || rows[0]["milestone"] != "v1.0" || rows[0]["repo"] != nil || !acctest.BoolOf(rows[1]["pull"]) {
		t.Errorf("the issues = %v", rows)
	}
	q := fj.Last("GET /repos/acme/tools/issues").Query
	if q.Get("state") != "all" || q.Get("type") != "" || q.Get("labels") != "bug" || q.Get("sort") != "recentupdate" || q.Get("since") != "2026-11-01T00:00:00Z" || q.Get("created_by") != "bob" {
		t.Errorf("asked %v", q)
	}

	holds(t, "an unknown kind", suite.CallErr(t, "issue_list", map[string]any{"repo": "acme/tools", "kind": "epics"}), "issues, pulls or both")
	holds(t, "an unknown order", suite.CallErr(t, "issue_list", map[string]any{"repo": "acme/tools", "sort": "random"}), "newest, oldest")
	holds(t, "a time that is none", suite.CallErr(t, "issue_list", map[string]any{"repo": "acme/tools", "since": "last week"}), "is no time")
}

func TestIssueSearch(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.AnswerList("GET /repos/issues/search", list(issueJSON(4, "change", `"pull_request":{"merged":false}`)), 1)
	suite := session(t, fj, Options{})

	out := suite.Call(t, "issue_search", map[string]any{"review_requested": true, "owner": "acme", "team": "devs"})
	if rows := acctest.Rows(t, out["issues"], "issues"); len(rows) != 1 || rows[0]["repo"] != "acme/tools" {
		t.Errorf("found = %v", rows)
	}

	// asking for reviews is about pull requests, so it looks at them alone
	q := fj.Last("GET /repos/issues/search").Query
	if q.Get("review_requested") != "true" || q.Get("type") != "pulls" || q.Get("owner") != "acme" || q.Get("team") != "devs" || q.Has("assigned") {
		t.Errorf("asked %v", q)
	}
	holds(t, "a team with no owner", suite.CallErr(t, "issue_search", map[string]any{"team": "devs"}), "team needs owner")
}

func TestIssueGet(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/issues/3", issueJSON(3, "broken", `"body":"It breaks.\n\n- once\n- twice\n","is_locked":true,"pin_order":1,"assets":[{"name":"log.txt"}],"original_author":"carol"`))
	fj.NotFound("GET /repos/acme/tools/issues/99", "")
	suite := session(t, fj, Options{})

	out := suite.Call(t, "issue_get", map[string]any{"repo": "acme/tools", "number": 3})
	if out["body"] != "It breaks.\n\n- once\n- twice\n" {
		t.Errorf("its text keeps its lines = %q", out["body"])
	}
	if !acctest.BoolOf(out["locked"]) || !acctest.BoolOf(out["pinned"]) || !acctest.BoolOf(out["migrated"]) || out["author"] != "carol" || strings.Join(acctest.Strs(t, out["files"], "files"), ",") != "log.txt" || out["repo"] != nil {
		t.Errorf("the issue = %v", out)
	}
	holds(t, "no such issue", suite.CallErr(t, "issue_get", map[string]any{"repo": "acme/tools", "number": 99}), "acme/tools has no issue or pull request #99")
	holds(t, "no number", suite.CallErr(t, "issue_get", map[string]any{"repo": "acme/tools", "number": 0}), "number is required")
}

func TestIssueCreate(t *testing.T) {
	t.Parallel()

	fj := withLabels(t)
	fj.AnswerMade("POST /repos/acme/tools/issues", issueJSON(5, "new"))
	fj.Answer("GET /repos/acme/tools/issues/5", issueJSON(5, "new", `"labels":[`+bugLabelJSON+`,`+orgLabelJSON+`]`))
	suite := session(t, fj, everything)

	if out := suite.Call(t, "issue_create", map[string]any{"repo": "acme/tools", "title": "new", "dry_run": true}); changesOf(t, out) != `would open the issue "new" in acme/tools` {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /repos/acme/tools/issues")

	out := suite.Call(t, "issue_create", map[string]any{"repo": "acme/tools", "title": "new", "body": "a\nb", "labels": []string{"bug", "Triage"}, "milestone": "v1.0", "due": "2027-01-31", "assignees": []string{"bob"}})
	if changesOf(t, out) != `opened #5, "new", in acme/tools` || len(acctest.Strs(t, acctest.Object(t, out["issue"], "issue")["labels"], "labels")) != 2 {
		t.Errorf("opened = %v", out)
	}
	sent := body(t, fj.Last("POST /repos/acme/tools/issues"))
	if sent["body"] != "a\nb" || sent["milestone"] != float64(31) || sent["due_date"] != "2027-01-31T00:00:00Z" || len(listOf(t, sent["labels"], "labels")) != 2 || listOf(t, sent["labels"], "labels")[1] != float64(21) {
		t.Errorf("labels and the milestone go by number, and sent %v", sent)
	}

	holds(t, "a label there is not", suite.CallErr(t, "issue_create", map[string]any{"repo": "acme/tools", "title": "x", "labels": []string{"nope"}}), "acme/tools has no label nope", "label_create")
	holds(t, "a milestone there is not", suite.CallErr(t, "issue_create", map[string]any{"repo": "acme/tools", "title": "x", "milestone": "v9"}), "acme/tools has no milestone v9")
	holds(t, "no title", suite.CallErr(t, "issue_create", map[string]any{"repo": "acme/tools", "title": " "}), "title is required")
}

func TestIssueEdit(t *testing.T) {
	t.Parallel()

	fj := withLabels(t)
	fj.Answer("GET /repos/acme/tools/issues/3", issueJSON(3, "broken", `"body":"old","milestone":`+milestoneJSON))
	fj.AnswerMade("PATCH /repos/acme/tools/issues/3", issueJSON(3, "broken"))
	fj.AnswerMade("POST /repos/acme/tools/issues/3/deadline", `{"due_date":"2027-02-01T00:00:00Z"}`)
	suite := session(t, fj, everything)

	out := suite.Call(t, "issue_edit", map[string]any{"repo": "acme/tools", "number": 3, "title": "Broken", "body": "new", "closed": true, "milestone": 0, "due": "2027-02-01", "dry_run": true})
	want := "would change the title from \"broken\" to \"Broken\"; would change the text; would close it; would take it out of the milestone v1.0; would set the due date to \"2027-02-01\""
	if got := strings.Join(acctest.Strs(t, out["changes"], "changes"), "; "); got != want {
		t.Errorf("a dry run = %q", got)
	}
	none(t, fj, "PATCH /repos/acme/tools/issues/3", "POST /repos/acme/tools/issues/3/deadline")

	suite.Call(t, "issue_edit", map[string]any{"repo": "acme/tools", "number": 3, "closed": true, "milestone": "0", "due": "2027-02-01"})
	sent := body(t, fj.Last("PATCH /repos/acme/tools/issues/3"))
	if sent["state"] != "closed" || sent["milestone"] != float64(0) || sent["title"] != nil {
		t.Errorf("sent %v", sent)
	}
	if due := body(t, fj.Last("POST /repos/acme/tools/issues/3/deadline")); due["due_date"] != "2027-02-01T00:00:00Z" {
		t.Errorf("the due date is its own call, and sent %v", due)
	}

	if out := suite.Call(t, "issue_edit", map[string]any{"repo": "acme/tools", "number": 3, "title": "broken", "milestone": 31}); out["note"] != "nothing to do: it is that way already" {
		t.Errorf("as it is = %v", out)
	}
	holds(t, "an empty title", suite.CallErr(t, "issue_edit", map[string]any{"repo": "acme/tools", "number": 3, "title": ""}), "an issue has to have one")
	holds(t, "nothing given", suite.CallErr(t, "issue_edit", map[string]any{"repo": "acme/tools", "number": 3}), "nothing to change")
}

func TestIssueDelete(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/issues/3", issueJSON(3, "broken"))
	fj.AnswerNothing("DELETE /repos/acme/tools/issues/3")
	suite := session(t, fj, everything)

	if out := suite.Call(t, "issue_delete", map[string]any{"repo": "acme/tools", "number": 3}); changesOf(t, out) != `would delete #3, "broken", with its 2 comments` {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /repos/acme/tools/issues/3")
	if out := suite.Call(t, "issue_delete", map[string]any{"repo": "acme/tools", "number": 3, "confirm": true}); !strings.HasPrefix(changesOf(t, out), "deleted #3") {
		t.Errorf("with confirm = %v", out)
	}
}
