package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/katbyte/forgejo-mcp/sdk/forgejotest"
	"github.com/katbyte/go-kt/mcp/acctest"
)

func TestRepoForks(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerList("GET /repos/acme/tools/forks", list(repoJSON("bob/tools", 12, `"fork":true`)), 1)
	out := session(t, fj, Options{}).Call(t, "repo_forks", map[string]any{"repo": "acme/tools"})
	if rows := acctest.Rows(t, out["repos"], "repos"); len(rows) != 1 || rows[0]["repo"] != "bob/tools" || !acctest.BoolOf(rows[0]["fork"]) {
		t.Errorf("the forks = %v", out)
	}
}

func TestRepoLanguages(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/languages", `{"Go":750,"Shell":250}`)
	out := session(t, fj, Options{}).Call(t, "repo_languages", map[string]any{"repo": "acme/tools"})
	rows := acctest.Rows(t, out["languages"], "languages")
	if len(rows) != 2 || rows[0]["language"] != "Go" || acctest.Decimal(t, rows[0]["share"], "share") != 75 || acctest.Num(t, rows[1]["bytes"], "bytes") != 250 {
		t.Errorf("the languages, most first = %v", rows)
	}
}

func TestRepoActivity(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerList("GET /repos/acme/tools/activities/feeds", `[{"id":1,"op_type":"commit_repo","act_user":{"login":"alice"},"repo":{"full_name":"acme/tools"},"ref_name":"refs/heads/main","content":"3 commits","created":"2026-12-01T00:00:00Z"}]`, 1)
	out := session(t, fj, Options{}).Call(t, "repo_activity", map[string]any{"repo": "acme/tools", "date": "2026-12-01"})
	rows := acctest.Rows(t, out["activity"], "activity")
	if len(rows) != 1 || rows[0]["what"] != "commit_repo" || rows[0]["who"] != "alice" || rows[0]["repo"] != "acme/tools" {
		t.Errorf("what happened = %v", rows)
	}
	if q := fj.Last("GET /repos/acme/tools/activities/feeds").Query; q.Get("date") != "2026-12-01" {
		t.Errorf("asked %v", q)
	}
}

func TestTopicSearch(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.AnswerList("GET /topics/search", `{"topics":[{"id":1,"topic_name":"golang","repo_count":4}]}`, 1)
	out := session(t, fj, Options{}).Call(t, "topic_search", map[string]any{"query": "go"})
	if rows := acctest.Rows(t, out["topics"], "topics"); len(rows) != 1 || rows[0]["topic"] != "golang" || acctest.Num(t, rows[0]["repos"], "repos") != 4 {
		t.Errorf("the topics = %v", out)
	}
	if q := fj.Last("GET /topics/search").Query; q.Get("q") != "go" {
		t.Errorf("asked %v", q)
	}
}

func TestRepoFollowers(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerList("GET /repos/acme/tools/stargazers", list(bobJSON), 1)
	fj.AnswerList("GET /repos/acme/tools/subscribers", list(aliceJSON, bobJSON), 2)
	fj.AnswerList("GET /user/starred", list(repoJSON("acme/tools", 7)), 1)
	fj.AnswerList("GET /users/bob/starred", list(), 0)
	fj.AnswerList("GET /user/subscriptions", list(repoJSON("acme/tools", 7)), 1)
	fj.AnswerList("GET /users/bob/subscriptions", list(repoJSON("bob/kit", 9)), 1)
	suite := session(t, fj, Options{})

	if got := names(t, suite.Call(t, "repo_stargazers", map[string]any{"repo": "acme/tools"}), "users", "login"); strings.Join(got, " ") != "bob" {
		t.Errorf("who starred = %v", got)
	}
	if got := names(t, suite.Call(t, "repo_watchers", map[string]any{"repo": "acme/tools"}), "users", "login"); strings.Join(got, " ") != "alice bob" {
		t.Errorf("who watches = %v", got)
	}
	if got := names(t, suite.Call(t, "repo_starred", nil), "repos", "repo"); strings.Join(got, " ") != "acme/tools" {
		t.Errorf("the token's user's stars = %v", got)
	}
	if out := suite.Call(t, "repo_starred", map[string]any{"user": "bob"}); acctest.Num(t, out["total"], "total") != 0 {
		t.Errorf("bob's stars = %v", out)
	}
	if got := names(t, suite.Call(t, "repo_watched", nil), "repos", "repo"); strings.Join(got, " ") != "acme/tools" {
		t.Errorf("what the token's user watches = %v", got)
	}
	if got := names(t, suite.Call(t, "repo_watched", map[string]any{"user": "bob"}), "repos", "repo"); strings.Join(got, " ") != "bob/kit" {
		t.Errorf("what bob watches = %v", got)
	}
}

func TestRepoStar(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.NotFound("GET /user/starred/acme/tools", "")
	fj.AnswerNothing("PUT /user/starred/acme/tools")
	fj.AnswerNothing("DELETE /user/starred/acme/tools")
	suite := session(t, fj, everything)

	// with on left out it only says
	if out := suite.Call(t, "repo_star", map[string]any{"repo": "acme/tools"}); !acctest.IsBool(out["on"], false) || len(acctest.Strs(t, out["changes"], "changes")) != 0 {
		t.Errorf("only asking = %v", out)
	}
	if out := suite.Call(t, "repo_star", map[string]any{"repo": "acme/tools", "on": true, "dry_run": true}); changesOf(t, out) != "would star it" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "PUT /user/starred/acme/tools")

	fj.Then("PUT /user/starred/acme/tools", func(forgejotest.Request) { fj.AnswerNothing("GET /user/starred/acme/tools") })
	if out := suite.Call(t, "repo_star", map[string]any{"repo": "acme/tools", "on": true}); changesOf(t, out) != "starred it" || !acctest.BoolOf(out["on"]) {
		t.Errorf("starred = %v", out)
	}
	// starring what is starred is said and not sent again
	if out := suite.Call(t, "repo_star", map[string]any{"repo": "acme/tools", "on": true}); len(acctest.Strs(t, out["changes"], "changes")) != 0 || len(fj.Requests("PUT /user/starred/acme/tools")) != 1 {
		t.Errorf("starred again = %v", out)
	}
	fj.Then("DELETE /user/starred/acme/tools", func(forgejotest.Request) { fj.NotFound("GET /user/starred/acme/tools", "") })
	if out := suite.Call(t, "repo_star", map[string]any{"repo": "acme/tools", "on": false}); changesOf(t, out) != "unstarred it" || !acctest.IsBool(out["on"], false) {
		t.Errorf("unstarred = %v", out)
	}
}

func TestRepoWatch(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/subscription", `{"subscribed":true,"ignored":false}`)
	fj.AnswerNothing("DELETE /repos/acme/tools/subscription")
	fj.Answer("PUT /repos/acme/tools/subscription", `{"subscribed":true,"ignored":false}`)
	suite := session(t, fj, everything)

	fj.Then("DELETE /repos/acme/tools/subscription", func(forgejotest.Request) {
		fj.NotFound("GET /repos/acme/tools/subscription", "")
	})
	out := suite.Call(t, "repo_watch", map[string]any{"repo": "acme/tools", "on": false})
	if !strings.Contains(changesOf(t, out), "it") || !acctest.IsBool(out["on"], false) {
		t.Errorf("stopped watching = %v", out)
	}
	fj.Then("PUT /repos/acme/tools/subscription", func(forgejotest.Request) {
		fj.Answer("GET /repos/acme/tools/subscription", `{"subscribed":true,"ignored":false}`)
	})
	if out := suite.Call(t, "repo_watch", map[string]any{"repo": "acme/tools", "on": true}); !acctest.BoolOf(out["on"]) {
		t.Errorf("watching = %v", out)
	}
}

func TestRepoEditorconfig(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/editorconfig/cmd/main.go", `{"indent_style":"tab","indent_size":"4"}`)
	fj.Answer("GET /repos/acme/tools/editorconfig/README.md", `{}`)
	suite := session(t, fj, Options{})

	out := suite.Call(t, "repo_editorconfig", map[string]any{"repo": "acme/tools", "path": "cmd/main.go", "ref": "main"})
	if settings := acctest.Object(t, out["settings"], "settings"); settings["indent_style"] != "tab" || settings["indent_size"] != "4" {
		t.Errorf("the settings = %v", out)
	}
	if q := fj.Last("GET /repos/acme/tools/editorconfig/cmd/main.go").Query; q.Get("ref") != "main" {
		t.Errorf("asked %v", q)
	}
	if out := suite.Call(t, "repo_editorconfig", map[string]any{"repo": "acme/tools", "path": "README.md"}); len(acctest.Object(t, out["settings"], "settings")) != 0 {
		t.Errorf("a repository with no .editorconfig = %v", out)
	}
}

func TestRepoPermission(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/collaborators/alice/permission", `{"permission":"owner","role_name":"owner","user":{"login":"alice"}}`)
	fj.Answer("GET /repos/acme/tools/collaborators/bob/permission", `{"permission":"write","role_name":"write","user":{"login":"bob"}}`)
	suite := session(t, fj, Options{})

	if out := suite.Call(t, "repo_permission", map[string]any{"repo": "acme/tools"}); out["user"] != "alice" || out["permission"] != "owner" {
		t.Errorf("the token's user = %v", out)
	}
	if out := suite.Call(t, "repo_permission", map[string]any{"repo": "acme/tools", "user": "bob"}); out["permission"] != "write" || out["role"] != nil {
		t.Errorf("bob = %v", out)
	}
}

func TestRepoArchive(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerText("GET /repos/acme/tools/archive/main.zip", "application/zip", "PK-not-really-a-zip")
	suite := session(t, fj, Options{})
	dir := t.TempDir()

	out := suite.Call(t, "repo_archive", map[string]any{"repo": "acme/tools", "to": dir})
	saved := acctest.Str(out["saved"])
	if filepath.Dir(saved) != dir || acctest.Num(t, out["bytes"], "bytes") != 19 {
		t.Errorf("saved = %v", out)
	}
	if got, err := os.ReadFile(saved); err != nil || string(got) != "PK-not-really-a-zip" { //nolint:gosec // G304: a file the test made
		t.Errorf("the file = %q, %v", got, err)
	}

	// a file already there is not written over, and a format there is none of is refused before anything is asked
	holds(t, "a file there already", suite.CallErr(t, "repo_archive", map[string]any{"repo": "acme/tools", "to": saved}), "is there already")
	holds(t, "an unknown format", suite.CallErr(t, "repo_archive", map[string]any{"repo": "acme/tools", "to": dir, "format": "rar"}), "zip, tar.gz or bundle")
	holds(t, "a relative path", suite.CallErr(t, "repo_archive", map[string]any{"repo": "acme/tools", "to": "out"}), "full path")
}
