package tools

import (
	"net/http"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
)

func TestRepoList(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.AnswerList("GET /user/repos", list(repoJSON("alice/notes", 5), repoJSON("acme/tools", 7, `"archived":true,"topics":["go"]`)), 2)
	fj.Answer(acmeCall, acmeJSON)
	fj.AnswerList("GET /orgs/acme/repos", list(repoJSON("acme/tools", 7)), 1)
	fj.NotFound("GET /orgs/bob", "")
	fj.AnswerList("GET /users/bob/repos", list(), 0)
	suite := session(t, fj, Options{})

	// with no owner, the token's user's own and those it reaches
	out := suite.Call(t, "repo_list", nil)
	if strings.Join(names(t, out, "repos", "repo"), " ") != "alice/notes acme/tools" || acctest.Num(t, out["total"], "total") != 2 {
		t.Fatalf("the token's user's repositories = %v", out)
	}
	if rows := acctest.Rows(t, out["repos"], "repos"); !acctest.BoolOf(rows[1]["archived"]) || rows[1]["updated"] != "2026-12-01T00:00:00Z" {
		t.Errorf("an archived repository's row = %v", rows[1])
	}

	// an organization's, and a user's, each by its own call
	if got := names(t, suite.Call(t, "repo_list", map[string]any{"owner": "acme"}), "repos", "repo"); strings.Join(got, " ") != "acme/tools" {
		t.Errorf("acme's = %v", got)
	}
	if got := suite.Call(t, "repo_list", map[string]any{"owner": "bob"}); acctest.Num(t, got["total"], "total") != 0 {
		t.Errorf("bob's = %v", got)
	}
	if q := fj.Last("GET /users/bob/repos").Query; q.Get("limit") != "100" || q.Get("page") != "1" {
		t.Errorf("a list is asked for the page the rows start on, by as many rows as are wanted, and was asked %v", q)
	}
}

func TestRepoSearch(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.Answer("GET /users/bob", bobJSON)
	fj.Answer("GET /repos/search", `{"ok":true,"data":`+list(repoJSON("bob/kit", 9))+`}`)
	suite := session(t, fj, Options{})

	if got := names(t, suite.Call(t, "repo_search", map[string]any{"query": " kit ", "owner": "bob", "owned_only": true, "topic": true, "kind": "source", "sort": "updated", "order": "desc", "private": false}), "repos", "repo"); strings.Join(got, " ") != "bob/kit" {
		t.Errorf("found = %v", got)
	}
	q := fj.Last("GET /repos/search").Query
	if q.Get("q") != "kit" || q.Get("uid") != "2" || q.Get("exclusive") != "true" || q.Get("topic") != "true" || q.Get("mode") != "source" || q.Get("is_private") != "false" || q.Get("sort") != "updated" {
		t.Errorf("the search sent %v", q)
	}

	// owned_only is about an owner, so it needs one
	holds(t, "owned_only alone", suite.CallErr(t, "repo_search", map[string]any{"owned_only": true}), "needs owner")
}

func TestRepoGet(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/mirror", repoJSON("acme/mirror", 8, `"mirror":true,"mirror_interval":"8h0m0s","mirror_updated":"2026-12-20T00:00:00Z","original_url":"https://code.example.com/up/stream.git","has_wiki":true,"allow_squash_merge":true,"allow_merge_commits":true,"internal_tracker":{"enable_time_tracker":true,"enable_issue_dependencies":true},"repo_transfer":{"recipient":{"login":"bob"}}`))
	suite := session(t, fj, Options{})

	out := suite.Call(t, "repo_get", map[string]any{"repo": "acme/mirror.git"})
	if out["repo"] != "acme/mirror" || out["owner"] != "acme" || out["mirror_interval"] != "8h0m0s" || out["original_url"] != "https://code.example.com/up/stream.git" || out["transfer_to"] != "bob" {
		t.Errorf("a mirror being given away = %v", out)
	}
	if strings.Join(acctest.Strs(t, out["units"], "units"), ",") != "issues,pulls,wiki,actions" || strings.Join(acctest.Strs(t, out["merge_styles"], "merge_styles"), ",") != "merge,squash" {
		t.Errorf("what it has on and how it merges = %v", out)
	}
	if !acctest.BoolOf(out["time_tracking"]) || !acctest.BoolOf(out["dependencies"]) || !acctest.BoolOf(out["can_admin"]) {
		t.Errorf("its tracker and what the token may do = %v", out)
	}

	// a number is looked up; a name that is not owner/name is refused before anything is asked
	if got := suite.Call(t, "repo_get", map[string]any{"repo": 7}); got["repo"] != "acme/tools" {
		t.Errorf("by number = %v", got)
	}
	holds(t, "a bare name", suite.CallErr(t, "repo_get", map[string]any{"repo": "tools"}), "owner/name")
	holds(t, "no repository", suite.CallErr(t, "repo_get", map[string]any{"repo": ""}), "repo is required")

	// one that is not there, or that the token's user cannot see, which Forgejo answers alike
	fj.AnswerStatus("GET /repos/acme/gone", http.StatusNotFound, `{"message":"The target couldn't be found.","url":"http://forgejo/api/swagger","errors":[]}`)
	holds(t, "one that is not there", suite.CallErr(t, "repo_get", map[string]any{"repo": "acme/gone"}), "there is no repository acme/gone, or the token's user cannot see it")
}
