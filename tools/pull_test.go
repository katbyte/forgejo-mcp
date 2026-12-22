package tools

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/katbyte/forgejo-mcp/sdk/forgejotest"
	"github.com/katbyte/go-kt/mcp/acctest"
)

// pullJSON is one pull request of acme/tools, from work into main, with what else is given; a field given again in more wins.
func pullJSON(n int, title string, more ...string) string {
	extra := ""
	if len(more) > 0 {
		extra = "," + strings.Join(more, ",")
	}
	num := strconv.Itoa(n)

	return `{"id":` + num + `00,"number":` + num + `,"title":"` + title + `","state":"open","user":{"login":"bob"},"body":"","comments":1,"created_at":"2026-12-01T00:00:00Z","updated_at":"2026-12-02T00:00:00Z",` +
		`"html_url":"https://forgejo.example.com/acme/tools/pulls/` + num + `","mergeable":true,"additions":3,"deletions":1,"changed_files":2,` +
		`"head":{"ref":"work","label":"work","sha":"` + workSHA + `","repo_id":7},"base":{"ref":"main","label":"main","sha":"` + mainSHA + `","repo_id":7}` + extra + `}`
}

// fromFork is the head of a pull request from bob's fork of acme/tools.
const fromFork = `"head":{"ref":"work","label":"bob:work","sha":"` + workSHA + `","repo_id":9,"repo":{"full_name":"bob/tools"}}`

// pullAt has the canned server hold pull request n, not merged.
func pullAt(fj *forgejotest.Server, n int, title string, more ...string) {
	fj.Answer("GET /repos/acme/tools/pulls/"+strconv.Itoa(n), pullJSON(n, title, more...))
	fj.NotFound("GET /repos/acme/tools/pulls/"+strconv.Itoa(n)+"/merge", "")
}

func TestPullList(t *testing.T) {
	t.Parallel()

	fj := withLabels(t)
	fj.AnswerList("GET /repos/acme/tools/pulls", list(pullJSON(4, "change", `"labels":[`+bugLabelJSON+`],"requested_reviewers":[{"login":"carol"}],"requested_reviewers_teams":[{"name":"devs"}],"milestone":`+milestoneJSON), pullJSON(6, "forked", fromFork)), 2)
	suite := session(t, fj, Options{})

	out := suite.Call(t, "pull_list", map[string]any{"repo": "acme/tools", "state": "all", "sort": "updated", "milestone": "v1.0", "labels": []string{"bug"}, "author": "bob"})
	rows := acctest.Rows(t, out["pulls"], "pulls")
	if len(rows) != 2 || strings.Join(acctest.Strs(t, rows[0]["reviewers"], "reviewers"), ",") != "carol,team devs" || rows[0]["milestone"] != "v1.0" || rows[1]["head"] != "bob:work" {
		t.Errorf("the pull requests = %v", rows)
	}
	q := fj.Last("GET /repos/acme/tools/pulls").Query
	if q.Get("state") != "all" || q.Get("sort") != "recentupdate" || q.Get("milestone") != "31" || q.Get("labels") != "11" || q.Get("poster") != "bob" {
		t.Errorf("asked %v", q)
	}
	holds(t, "an unknown order", suite.CallErr(t, "pull_list", map[string]any{"repo": "acme/tools", "sort": "random"}), "sort is", "least_comments")
}

func TestPullGet(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/pulls/4", pullJSON(4, "change", `"body":"one\n\ntwo\n","allow_maintainer_edit":true`))
	fj.Answer("GET /repos/acme/tools/pulls/6", pullJSON(6, "forked", fromFork, `"merged":true,"merged_by":{"login":"alice"},"merge_commit_sha":"`+mainSHA+`","state":"closed"`))
	fj.Answer("GET /repos/acme/tools/pulls/main/work", pullJSON(4, "change"))
	fj.NotFound("GET /repos/acme/tools/pulls/main/nope", "")
	fj.NotFound("GET /repos/acme/tools/pulls/99", "")
	suite := session(t, fj, Options{})

	out := suite.Call(t, "pull_get", map[string]any{"repo": "acme/tools", "number": 4})
	if out["body"] != "one\n\ntwo\n" || out["head_sha"] != workSHA || !acctest.BoolOf(out["mergeable"]) || !acctest.BoolOf(out["maintainer_edit"]) || out["head_repo"] != nil {
		t.Errorf("the pull request = %v", out)
	}
	out = suite.Call(t, "pull_get", map[string]any{"repo": "acme/tools", "number": 6})
	if out["head_repo"] != "bob/tools" || out["merged_by"] != "alice" || out["merge_commit"] != mainSHA {
		t.Errorf("one from a fork, merged = %v", out)
	}
	if out := suite.Call(t, "pull_get", map[string]any{"repo": "acme/tools", "head": "work", "base": "main"}); acctest.Num(t, out["number"], "number") != 4 {
		t.Errorf("by its branches = %v", out)
	}

	holds(t, "both ways", suite.CallErr(t, "pull_get", map[string]any{"repo": "acme/tools", "number": 4, "head": "work"}), "not both")
	holds(t, "neither way", suite.CallErr(t, "pull_get", map[string]any{"repo": "acme/tools", "head": "work"}), "number is required, or head and base")
	holds(t, "no such branches", suite.CallErr(t, "pull_get", map[string]any{"repo": "acme/tools", "head": "nope", "base": "main"}), "has no pull request from nope into main")
	holds(t, "no such number", suite.CallErr(t, "pull_get", map[string]any{"repo": "acme/tools", "number": 99}), "acme/tools has no pull request #99")
}

func TestPullCreate(t *testing.T) {
	t.Parallel()

	fj := withLabels(t)
	fj.NotFound("GET /repos/acme/tools/pulls/main/work", "")
	fj.Answer("GET /repos/acme/tools/pulls/main/feature", pullJSON(4, "change"))
	fj.AnswerMade("POST /repos/acme/tools/pulls", pullJSON(5, "new"))
	fj.AnswerMade("POST /repos/acme/tools/pulls/5/requested_reviewers", list())
	fj.Answer("GET /repos/acme/tools/pulls/5", pullJSON(5, "new", `"requested_reviewers":[{"login":"carol"}],"requested_reviewers_teams":[{"name":"devs"}]`))
	suite := session(t, fj, everything)

	out := suite.Call(t, "pull_create", map[string]any{"repo": "acme/tools", "head": "work", "title": "new", "reviewers": []string{"carol"}, "teams": []string{"devs"}, "dry_run": true})
	if got := strings.Join(acctest.Strs(t, out["changes"], "changes"), "; "); got != `would open a pull request from work into main, "new"; would ask carol, devs to review it` {
		t.Errorf("the base is the default branch unless given; a dry run = %q", got)
	}
	none(t, fj, "POST /repos/acme/tools/pulls")

	out = suite.Call(t, "pull_create", map[string]any{"repo": "acme/tools", "head": "work", "title": "new", "body": "a\nb", "labels": []string{"bug"}, "milestone": "v1.0", "due": "2027-01-31", "reviewers": []string{"carol"}, "teams": []string{"devs"}})
	if got := strings.Join(acctest.Strs(t, out["changes"], "changes"), "; "); got != `opened #5 from work into main, "new"; asked carol, devs to review it` {
		t.Errorf("opened = %q", got)
	}
	if reviewers := acctest.Strs(t, acctest.Object(t, out["pull"], "pull")["reviewers"], "reviewers"); len(reviewers) != 2 {
		t.Errorf("read back = %v", out)
	}
	sent := body(t, fj.Last("POST /repos/acme/tools/pulls"))
	if sent["base"] != "main" || sent["body"] != "a\nb" || sent["milestone"] != float64(31) || listOf(t, sent["labels"], "labels")[0] != float64(11) || sent["due_date"] != "2027-01-31T00:00:00Z" {
		t.Errorf("sent %v", sent)
	}
	if asked := body(t, fj.Last("POST /repos/acme/tools/pulls/5/requested_reviewers")); listOf(t, asked["team_reviewers"], "team_reviewers")[0] != "devs" {
		t.Errorf("asked %v", asked)
	}

	// opened, and the asking refused: what was done is said, and why the rest was not
	fj.Fail("POST /repos/acme/tools/pulls/5/requested_reviewers", http.StatusUnprocessableEntity, "carol cannot review")
	out = suite.Call(t, "pull_create", map[string]any{"repo": "acme/tools", "head": "work", "title": "new", "reviewers": []string{"carol"}})
	if changesOf(t, out) != `opened #5 from work into main, "new"` || !strings.HasPrefix(acctest.Str(out["note"]), "it was opened, and its reviewers were not asked: ") || !strings.HasSuffix(acctest.Str(out["note"]), "carol cannot review") {
		t.Errorf("reviewers refused = %v", out)
	}

	holds(t, "one open already", suite.CallErr(t, "pull_create", map[string]any{"repo": "acme/tools", "head": "feature", "title": "x"}), `#4, "change", is open from feature into main already`, "pull_edit")
	holds(t, "no head", suite.CallErr(t, "pull_create", map[string]any{"repo": "acme/tools", "head": " ", "title": "x"}), "head is required")
	holds(t, "no title", suite.CallErr(t, "pull_create", map[string]any{"repo": "acme/tools", "head": "work", "title": ""}), "title is required")
}

func TestPullEdit(t *testing.T) {
	t.Parallel()

	fj := withLabels(t)
	pullAt(fj, 4, "change", `"body":"old","labels":[`+bugLabelJSON+`],"assignees":[{"login":"bob"}],"milestone":`+milestoneJSON+`,"due_date":"2027-01-31T00:00:00Z"`)
	fj.AnswerMade("PATCH /repos/acme/tools/pulls/4", pullJSON(4, "change"))
	suite := session(t, fj, everything)

	out := suite.Call(t, "pull_edit", map[string]any{"repo": "acme/tools", "number": 4, "title": "Change", "body": "new", "base": "dev", "closed": true, "labels": []string{"triage"}, "assignees": []string{}, "milestone": 0, "due": "", "maintainer_edit": true, "dry_run": true})
	want := []string{
		`would change the title from "change" to "Change"`, "would change the text", `would change the branch it goes into from "main" to "dev"`, "would close it",
		"would set the labels to [triage], which was [bug]", "would set the assignees to [], which was [bob]", "would take it out of the milestone v1.0",
		`would clear the due date, which was "2027-01-31"`, "would let maintainers push to its branch",
	}
	if got := strings.Join(acctest.Strs(t, out["changes"], "changes"), "; "); got != strings.Join(want, "; ") {
		t.Errorf("a dry run = %q", got)
	}
	none(t, fj, "PATCH /repos/acme/tools/pulls/4")

	suite.Call(t, "pull_edit", map[string]any{"repo": "acme/tools", "number": 4, "labels": []string{"triage"}, "assignees": []string{}, "milestone": "0", "due": ""})
	sent := body(t, fj.Last("PATCH /repos/acme/tools/pulls/4"))
	if listOf(t, sent["labels"], "labels")[0] != float64(21) || len(listOf(t, sent["assignees"], "assignees")) != 0 || sent["milestone"] != float64(0) || !acctest.BoolOf(sent["unset_due_date"]) || sent["title"] != nil {
		t.Errorf("an empty list is sent as one, to clear it, and sent %v", sent)
	}

	if out := suite.Call(t, "pull_edit", map[string]any{"repo": "acme/tools", "number": 4, "labels": []string{"bug"}, "milestone": 31}); out["note"] != "nothing to do: it is that way already" {
		t.Errorf("as it is = %v", out)
	}
	holds(t, "an empty title", suite.CallErr(t, "pull_edit", map[string]any{"repo": "acme/tools", "number": 4, "title": " "}), "a pull request has to have one")
	holds(t, "nothing given", suite.CallErr(t, "pull_edit", map[string]any{"repo": "acme/tools", "number": 4}), "nothing to change")
}

func TestPullMerge(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools", repoJSON("acme/tools", 7, `"allow_merge_commits":true,"allow_squash_merge":true`))
	pullAt(fj, 4, "change")
	pullAt(fj, 6, "clash", `"mergeable":false`)
	pullAt(fj, 7, "moved")
	pullAt(fj, 8, "later")
	pullAt(fj, 10, "shut", `"state":"closed"`)
	fj.Answer("GET /repos/acme/tools/pulls/9", pullJSON(9, "done", `"merged":true,"state":"closed"`))
	fj.AnswerNothing("GET /repos/acme/tools/pulls/9/merge")
	fj.Fail("POST /repos/acme/tools/pulls/7/merge", http.StatusConflict, "head out of date")
	fj.Answer("POST /repos/acme/tools/pulls/8/merge", "")
	suite := session(t, fj, everything)

	out := suite.Call(t, "pull_merge", map[string]any{"repo": "acme/tools", "number": 4})
	if changesOf(t, out) != `would merge #4, "change", from work into main by merge` || out["note"] != "nothing was done: call again with confirm to do it" {
		t.Errorf("the repository's own style unless given; without confirm = %v", out)
	}
	if got := suite.Call(t, "pull_merge", map[string]any{"repo": "acme/tools", "number": 6}); !strings.HasSuffix(acctest.Str(got["note"]), "Forgejo says it cannot be merged without a conflict now") {
		t.Errorf("one with a conflict = %v", got)
	}

	// Forgejo says to try again later for a while after a push, and is asked again
	merge := "POST /repos/acme/tools/pulls/4/merge"
	fj.Fail(merge, http.StatusMethodNotAllowed, "Please try again later")
	tries := 0
	fj.Then(merge, func(forgejotest.Request) {
		tries++
		if tries == 2 {
			fj.Answer(merge, "")
			fj.Answer("GET /repos/acme/tools/pulls/4", pullJSON(4, "change", `"merged":true,"state":"closed"`))
		}
	})
	out = suite.Call(t, "pull_merge", map[string]any{"repo": "acme/tools", "number": 4, "style": "squash", "title": "Change (#4)", "delete_branch": true, "confirm": true})
	if changesOf(t, out) != `merged #4, "change", from work into main by squash` || !acctest.BoolOf(acctest.Object(t, out["pull"], "pull")["merged"]) || len(fj.Requests(merge)) != 2 {
		t.Errorf("merged = %v", out)
	}
	sent := body(t, fj.Last(merge))
	if sent["Do"] != "squash" || sent["MergeTitleField"] != "Change (#4)" || !acctest.BoolOf(sent["delete_branch_after_merge"]) || sent["head_commit_id"] != workSHA {
		t.Errorf("the commit it was read at goes too, so a branch that moved is not merged; sent %v", sent)
	}

	if out := suite.Call(t, "pull_merge", map[string]any{"repo": "acme/tools", "number": 8, "when_checks_pass": true, "confirm": true}); out["note"] != "it merges once its required checks pass; pull_automerge_cancel stops that" {
		t.Errorf("once checks pass = %v", out)
	}
	if out := suite.Call(t, "pull_merge", map[string]any{"repo": "acme/tools", "number": 9, "confirm": true}); out["note"] != "nothing to do: #9 is merged already" {
		t.Errorf("merged already = %v", out)
	}
	holds(t, "the branch moved", suite.CallErr(t, "pull_merge", map[string]any{"repo": "acme/tools", "number": 7, "confirm": true}), "its branch has moved on from 2222222222", "pull_get")
	holds(t, "closed", suite.CallErr(t, "pull_merge", map[string]any{"repo": "acme/tools", "number": 10}), "#10 is closed")
	holds(t, "an unknown style", suite.CallErr(t, "pull_merge", map[string]any{"repo": "acme/tools", "number": 7, "style": "octopus"}), "style is", "fast-forward-only")
	// one the repository has switched off is refused before a dry run says it would be done
	holds(t, "a style switched off", suite.CallErr(t, "pull_merge", map[string]any{"repo": "acme/tools", "number": 7, "style": "rebase"}), "acme/tools does not allow merging by rebase: it allows merge, squash")
	holds(t, "merged by hand with no commit", suite.CallErr(t, "pull_merge", map[string]any{"repo": "acme/tools", "number": 7, "style": "manually-merged"}), "commit is required")
}

func TestPullAutomergeCancel(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	pullAt(fj, 4, "change")
	pullAt(fj, 5, "other")
	fj.NotFound("DELETE /repos/acme/tools/pulls/5/merge", "")
	suite := session(t, fj, everything)

	if out := suite.Call(t, "pull_automerge_cancel", map[string]any{"repo": "acme/tools", "number": 4, "dry_run": true}); changesOf(t, out) != "would stop #4 merging by itself" {
		t.Errorf("a dry run = %v", out)
	}
	fj.AnswerNothing("DELETE /repos/acme/tools/pulls/4/merge")
	if out := suite.Call(t, "pull_automerge_cancel", map[string]any{"repo": "acme/tools", "number": 4}); changesOf(t, out) != "stopped #4 merging by itself" {
		t.Errorf("stopped = %v", out)
	}
	if out := suite.Call(t, "pull_automerge_cancel", map[string]any{"repo": "acme/tools", "number": 5}); out["note"] != "nothing to do: #5 was not set to merge by itself" {
		t.Errorf("none set = %v", out)
	}
}

func TestPullUpdate(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	pullAt(fj, 4, "change")
	pullAt(fj, 5, "level", `"head":{"ref":"level","label":"level","sha":"`+mainSHA+`","repo_id":7}`)
	pullAt(fj, 6, "forked", fromFork)
	fj.Answer("GET /repos/acme/tools/compare/"+workSHA+"...main", `{"total_commits":2,"commits":[]}`)
	fj.Answer("GET /repos/acme/tools/compare/"+mainSHA+"...main", `{"total_commits":0,"commits":[]}`)
	fj.Answer("POST /repos/acme/tools/pulls/4/update", "")
	fj.Answer("POST /repos/acme/tools/pulls/6/update", "")
	suite := session(t, fj, everything)

	if out := suite.Call(t, "pull_update", map[string]any{"repo": "acme/tools", "number": 4, "dry_run": true}); changesOf(t, out) != "would bring work up to date with main by merge, from 2 commits behind" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /repos/acme/tools/pulls/4/update")
	suite.Call(t, "pull_update", map[string]any{"repo": "acme/tools", "number": 4, "style": "Rebase"})
	if q := fj.Last("POST /repos/acme/tools/pulls/4/update").Query; q.Get("style") != "rebase" {
		t.Errorf("asked %v", q)
	}

	if out := suite.Call(t, "pull_update", map[string]any{"repo": "acme/tools", "number": 5}); out["note"] != "nothing to do: level has every commit of main" {
		t.Errorf("up to date = %v", out)
	}
	if out := suite.Call(t, "pull_update", map[string]any{"repo": "acme/tools", "number": 6}); changesOf(t, out) != "brought bob:work up to date with main by merge" {
		t.Errorf("a fork's branch is not counted here = %v", out)
	}
	holds(t, "an unknown style", suite.CallErr(t, "pull_update", map[string]any{"repo": "acme/tools", "number": 4, "style": "squash"}), "merge or rebase")
}

func TestPullCommitsFilesAndDiff(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerList("GET /repos/acme/tools/pulls/4/commits", list(commitJSON(workSHA, "change things")), 1)
	fj.AnswerList("GET /repos/acme/tools/pulls/4/files", `[{"filename":"b.go","status":"renamed","previous_filename":"a.go","additions":3,"deletions":1}]`, 1)
	fj.AnswerText("GET /repos/acme/tools/pulls/4.diff", "text/plain", "diff --git a/b.go b/b.go\n+\tadded\n")
	fj.AnswerText("GET /repos/acme/tools/pulls/4.patch", "text/plain", "From "+workSHA+"\nSubject: change\n")
	suite := session(t, fj, Options{})

	if rows := acctest.Rows(t, suite.Call(t, "pull_commits", map[string]any{"repo": "acme/tools", "number": 4})["commits"], "commits"); len(rows) != 1 || rows[0]["sha"] != workSHA {
		t.Errorf("the commits = %v", rows)
	}
	if q := fj.Last("GET /repos/acme/tools/pulls/4/commits").Query; q.Get("verification") != "false" || q.Get("files") != "false" {
		t.Errorf("what is not shown is not asked for; asked %v", q)
	}

	rows := acctest.Rows(t, suite.Call(t, "pull_files", map[string]any{"repo": "acme/tools", "number": 4, "whitespace": "ignore-all"})["files"], "files")
	if len(rows) != 1 || rows[0]["from"] != "a.go" || rows[0]["status"] != "renamed" {
		t.Errorf("the files = %v", rows)
	}
	if q := fj.Last("GET /repos/acme/tools/pulls/4/files").Query; q.Get("whitespace") != "ignore-all" {
		t.Errorf("asked %v", q)
	}
	holds(t, "an unknown whitespace", suite.CallErr(t, "pull_files", map[string]any{"repo": "acme/tools", "number": 4, "whitespace": "some"}), "show-all, ignore-all")

	out := suite.Call(t, "pull_diff", map[string]any{"repo": "acme/tools", "number": 4, "binary": true})
	if out["kind"] != "diff" || out["diff"] != "diff --git a/b.go b/b.go\n+\tadded\n" || out["truncated"] != nil {
		t.Errorf("the diff keeps its lines = %v", out)
	}
	if q := fj.Last("GET /repos/acme/tools/pulls/4.diff").Query; q.Get("binary") != "true" {
		t.Errorf("asked %v", q)
	}
	if out := suite.Call(t, "pull_diff", map[string]any{"repo": "acme/tools", "number": 4, "patch": true}); out["kind"] != "patch" || !strings.HasPrefix(acctest.Str(out["diff"]), "From "+workSHA) {
		t.Errorf("the patch = %v", out)
	}
}

func TestPullReviewRequest(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/reviewers", list(aliceJSON, bobJSON))
	pullAt(fj, 4, "change", `"requested_reviewers":[{"login":"carol"}],"requested_reviewers_teams":[{"name":"devs"}]`)
	fj.AnswerMade("POST /repos/acme/tools/pulls/4/requested_reviewers", list())
	fj.AnswerNothing("DELETE /repos/acme/tools/pulls/4/requested_reviewers")
	suite := session(t, fj, everything)

	if got := names(t, suite.Call(t, "pull_reviewers", map[string]any{"repo": "acme/tools"}), "users", "login"); strings.Join(got, ",") != "alice,bob" {
		t.Errorf("who can review = %v", got)
	}

	// who is asked already is not asked again, and who is not cannot be unasked
	if out := suite.Call(t, "pull_review_request", map[string]any{"repo": "acme/tools", "number": 4, "users": []string{"Carol", "dave"}, "teams": []string{"devs", "ops"}, "dry_run": true}); changesOf(t, out) != "would ask dave, ops to review #4" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /repos/acme/tools/pulls/4/requested_reviewers")
	suite.Call(t, "pull_review_request", map[string]any{"repo": "acme/tools", "number": 4, "users": []string{"carol", "dave"}, "teams": []string{"devs", "ops"}})
	if sent := body(t, fj.Last("POST /repos/acme/tools/pulls/4/requested_reviewers")); listOf(t, sent["reviewers"], "reviewers")[0] != "dave" || listOf(t, sent["team_reviewers"], "team_reviewers")[0] != "ops" || len(listOf(t, sent["reviewers"], "reviewers")) != 1 {
		t.Errorf("sent %v", sent)
	}
	if out := suite.Call(t, "pull_review_request", map[string]any{"repo": "acme/tools", "number": 4, "users": []string{"carol", "dave"}, "withdraw": true}); changesOf(t, out) != "stopped asking carol to review #4" {
		t.Errorf("withdrawn = %v", out)
	}

	if out := suite.Call(t, "pull_review_request", map[string]any{"repo": "acme/tools", "number": 4, "users": []string{"carol"}}); out["note"] != "nothing to do: it is that way already" {
		t.Errorf("as it is = %v", out)
	}
	holds(t, "no one given", suite.CallErr(t, "pull_review_request", map[string]any{"repo": "acme/tools", "number": 4}), "users or teams is required")
}
