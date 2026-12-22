package tools

import (
	"strings"
	"testing"

	"github.com/katbyte/forgejo-mcp/sdk/forgejotest"
	"github.com/katbyte/go-kt/mcp/acctest"
)

// commitJSON is one commit as Forgejo lists it.
func commitJSON(sha, message string, more ...string) string {
	extra := ""
	if len(more) > 0 {
		extra = "," + strings.Join(more, ",")
	}

	return `{"sha":"` + sha + `","created":"2026-12-01T00:00:00Z","commit":{"message":"` + message + `","author":{"name":"Alice","email":"alice@example.com"},"committer":{"name":"Alice","email":"alice@example.com"}},"author":{"login":"alice"}` + extra + `}`
}

func TestCommitList(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerList("GET /repos/acme/tools/commits", list(commitJSON(workSHA, `the second\n\nwhy`, `"stats":{"additions":4,"deletions":1}`), commitJSON(mainSHA, "the first")), 2)
	fj.Fail("GET /repos/acme/empty/commits", 409, "Git Repository is empty.")
	fj.Answer("GET /repos/acme/empty", repoJSON("acme/empty", 9, `"empty":true`))
	suite := session(t, fj, Options{})

	out := suite.Call(t, "commit_list", map[string]any{"repo": "acme/tools", "ref": "work", "path": "cmd", "not": "main", "stat": true})
	rows := acctest.Rows(t, out["commits"], "commits")
	if len(rows) != 2 || rows[0]["message"] != "the second" || rows[0]["author"] != "alice" || acctest.Num(t, rows[0]["additions"], "additions") != 4 {
		t.Errorf("the commits = %v", rows)
	}
	q := fj.Last("GET /repos/acme/tools/commits").Query
	if q.Get("sha") != "work" || q.Get("path") != "cmd" || q.Get("not") != "main" || q.Get("stat") != "true" || q.Get("files") != "false" {
		t.Errorf("asked %v", q)
	}

	// a repository with no commits yet is an empty list, not a failure
	if out := suite.Call(t, "commit_list", map[string]any{"repo": "acme/empty"}); len(acctest.Rows(t, out["commits"], "commits")) != 0 {
		t.Errorf("an empty repository = %v", out)
	}
}

func TestCommitGet(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/git/commits/work", `{"sha":"`+workSHA+`","created":"2026-12-01T00:00:00Z","commit":{"message":"the second\n\nwhy it was done\n","author":{"name":"Alice","email":"alice@example.com"},"committer":{"name":"Forgejo","email":"noreply@example.com"},"verification":{"verified":true,"reason":"","signer":{"username":"alice"}}},"parents":[{"sha":"`+mainSHA+`"}],"files":[{"filename":"cmd/main.go","status":"modified"}]}`)
	fj.Answer("GET /repos/acme/tools/commits/"+workSHA+"/pull", `{"number":4}`)
	fj.Answer("GET /repos/acme/tools/git/notes/"+workSHA, `{"message":"reviewed\n"}`)
	suite := session(t, fj, Options{})

	out := suite.Call(t, "commit_get", map[string]any{"repo": "acme/tools", "sha": "work"})
	if out["sha"] != workSHA || out["full_message"] != "the second\n\nwhy it was done" || out["committer"] != "Forgejo" || !acctest.BoolOf(out["verified"]) || out["signer"] != "alice" {
		t.Errorf("the commit = %v", out)
	}
	if acctest.Num(t, out["pull"], "pull") != 4 || out["note"] != "reviewed" || strings.Join(acctest.Strs(t, out["parents"], "parents"), ",") != mainSHA {
		t.Errorf("its pull request, note and parents = %v", out)
	}
	if files := acctest.Rows(t, out["files"], "files"); len(files) != 1 || files[0]["path"] != "cmd/main.go" || files[0]["status"] != "modified" {
		t.Errorf("its files = %v", files)
	}
	if q := fj.Last("GET /repos/acme/tools/git/commits/work").Query; q.Get("stat") != "true" || q.Get("verification") != "true" || q.Get("files") != "true" {
		t.Errorf("asked %v", q)
	}

	// none of either is no failure
	fj.NotFound("GET /repos/acme/tools/commits/"+workSHA+"/pull", "")
	fj.NotFound("GET /repos/acme/tools/git/notes/"+workSHA, "")
	if out := suite.Call(t, "commit_get", map[string]any{"repo": "acme/tools", "sha": "work"}); out["pull"] != nil || out["note"] != nil {
		t.Errorf("no pull request and no note = %v", out)
	}
}

func TestCommitDiff(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerText("GET /repos/acme/tools/git/commits/"+workSHA+".diff", "text/plain", "diff --git a/x b/x\n")
	fj.AnswerText("GET /repos/acme/tools/git/commits/"+mainSHA+".patch", "text/plain", strings.Repeat("x", diffMost+10))
	suite := session(t, fj, Options{})

	if out := suite.Call(t, "commit_diff", map[string]any{"repo": "acme/tools", "sha": workSHA}); out["diff"] != "diff --git a/x b/x\n" || out["kind"] != "diff" || out["truncated"] != nil {
		t.Errorf("a diff = %v", out)
	}
	if out := suite.Call(t, "commit_diff", map[string]any{"repo": "acme/tools", "sha": mainSHA, "patch": true}); len(acctest.Str(out["diff"])) != diffMost || !acctest.BoolOf(out["truncated"]) {
		t.Errorf("a patch too long to hold = %d bytes, %v", len(acctest.Str(out["diff"])), out["truncated"])
	}
}

func TestCommitCompare(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/compare/main...bob:work", `{"total_commits":1,"commits":[`+commitJSON(workSHA, "the second")+`],"files":[{"filename":"README.md","status":"added"}]}`)
	out := session(t, fj, Options{}).Call(t, "commit_compare", map[string]any{"repo": "acme/tools", "base": "main", "head": "bob:work"})
	if acctest.Num(t, out["ahead"], "ahead") != 1 || len(acctest.Rows(t, out["commits"], "commits")) != 1 || acctest.Rows(t, out["files"], "files")[0]["path"] != "README.md" {
		t.Errorf("the comparison = %v", out)
	}
}

func TestCommitNote(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.NotFound("GET /repos/acme/tools/git/notes/"+workSHA, "")
	fj.Answer("POST /repos/acme/tools/git/notes/"+workSHA, "")
	fj.AnswerNothing("DELETE /repos/acme/tools/git/notes/" + workSHA)
	suite := session(t, fj, everything)

	if out := suite.Call(t, "commit_note_set", map[string]any{"repo": "acme/tools", "sha": workSHA, "note": "reviewed", "dry_run": true}); changesOf(t, out) != `would set the note to "reviewed"` {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /repos/acme/tools/git/notes/"+workSHA)
	holds(t, "no note there to take off", suite.CallErr(t, "commit_note_delete", map[string]any{"repo": "acme/tools", "sha": workSHA, "confirm": true}), "has no note to take off")

	fj.Then("POST /repos/acme/tools/git/notes/"+workSHA, func(forgejotest.Request) {
		fj.Answer("GET /repos/acme/tools/git/notes/"+workSHA, `{"message":"reviewed\n"}`)
	})
	if out := suite.Call(t, "commit_note_set", map[string]any{"repo": "acme/tools", "sha": workSHA, "note": "reviewed"}); out["text"] != "reviewed" {
		t.Errorf("read back = %v", out)
	}
	if sent := body(t, fj.Last("POST /repos/acme/tools/git/notes/"+workSHA)); sent["message"] != "reviewed" {
		t.Errorf("sent %v", sent)
	}
	if out := suite.Call(t, "commit_note_set", map[string]any{"repo": "acme/tools", "sha": workSHA, "note": "reviewed"}); len(acctest.Strs(t, out["changes"], "changes")) != 0 || len(fj.Requests("POST /repos/acme/tools/git/notes/"+workSHA)) != 1 {
		t.Errorf("the same note again = %v", out)
	}

	if out := suite.Call(t, "commit_note_delete", map[string]any{"repo": "acme/tools", "sha": workSHA}); changesOf(t, out) != `would take the note "reviewed" off 2222222222` {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /repos/acme/tools/git/notes/"+workSHA)
	if out := suite.Call(t, "commit_note_delete", map[string]any{"repo": "acme/tools", "sha": workSHA, "confirm": true}); out["text"] != "" || !strings.HasPrefix(changesOf(t, out), "took the note") {
		t.Errorf("with confirm = %v", out)
	}
}

func TestCommitStatuses(t *testing.T) {
	t.Parallel()

	building := `{"context":"ci/build","status":"success","description":"built","target_url":"https://ci.example.com/1","creator":{"login":"bot"},"created_at":"2026-12-01T00:00:00Z","updated_at":"2026-12-01T00:01:00Z"}`
	tested := `{"context":"ci/test","status":"failure","created_at":"2026-12-01T00:00:00Z"}`
	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/commits/main/status", `{"sha":"`+mainSHA+`","state":"failure","statuses":[`+building+`,`+tested+`]}`)
	fj.AnswerList("GET /repos/acme/tools/statuses/"+mainSHA, list(building, tested, building), 3)
	suite := session(t, fj, Options{})

	out := suite.Call(t, "commit_statuses", map[string]any{"repo": "acme/tools", "ref": "main"})
	if out["sha"] != mainSHA || out["state"] != "failure" || len(acctest.Rows(t, out["statuses"], "statuses")) != 3 {
		t.Errorf("every status = %v", out)
	}
	if q := fj.Last("GET /repos/acme/tools/statuses/" + mainSHA).Query; q.Get("sort") != "newest" {
		t.Errorf("asked %v", q)
	}

	// latest is the combined answer's own list, filtered here
	rows := acctest.Rows(t, suite.Call(t, "commit_statuses", map[string]any{"repo": "acme/tools", "ref": "main", "latest": true, "state": "success"})["statuses"], "statuses")
	if len(rows) != 1 || rows[0]["context"] != "ci/build" || rows[0]["by"] != "bot" || rows[0]["link"] != "https://ci.example.com/1" || rows[0]["when"] != "2026-12-01T00:01:00Z" {
		t.Errorf("the latest that passed = %v", rows)
	}
}

func TestCommitStatusSet(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerMade("POST /repos/acme/tools/statuses/"+mainSHA, `{"context":"ci/build","status":"success","created_at":"2026-12-01T00:00:00Z"}`)
	fj.Answer("GET /repos/acme/tools/commits/"+mainSHA+"/status", `{"sha":"`+mainSHA+`","state":"success"}`)
	suite := session(t, fj, everything)

	if out := suite.Call(t, "commit_status_set", map[string]any{"repo": "acme/tools", "sha": mainSHA, "state": "Success", "dry_run": true}); changesOf(t, out) != "would say default found success on 1111111111" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /repos/acme/tools/statuses/"+mainSHA)
	out := suite.Call(t, "commit_status_set", map[string]any{"repo": "acme/tools", "sha": mainSHA, "state": "success", "context": "ci/build", "link": "https://ci.example.com/1"})
	if out["state"] != "success" || acctest.Object(t, out["status"], "status")["context"] != "ci/build" {
		t.Errorf("set = %v", out)
	}
	if sent := body(t, fj.Last("POST /repos/acme/tools/statuses/"+mainSHA)); sent["state"] != "success" || sent["context"] != "ci/build" || sent["target_url"] != "https://ci.example.com/1" {
		t.Errorf("sent %v", sent)
	}
	holds(t, "an unknown state", suite.CallErr(t, "commit_status_set", map[string]any{"repo": "acme/tools", "sha": mainSHA, "state": "great"}), "pending, success, error, failure or warning")
}
