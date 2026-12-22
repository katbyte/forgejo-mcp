package tools

import (
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
)

func TestUserGetAndSearch(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.Answer("GET /users/bob", strings.Replace(bobJSON, `"visibility":"public"`, `"visibility":"public","description":"builds things","pronouns":"they/them","followers_count":3,"html_url":"https://forgejo.example.com/bob"`, 1))
	fj.NotFound("GET /users/nobody", "")
	fj.Answer("GET /users/search", `{"ok":true,"data":[`+bobJSON+`]}`)
	suite := session(t, fj, Options{})

	if out := suite.Call(t, "user_get", nil); out["login"] != "alice" || out["last_login"] != "2026-12-01T00:00:00Z" {
		t.Errorf("the token's own user = %v", out)
	}
	out := suite.Call(t, "user_get", map[string]any{"user": "bob"})
	if out["description"] != "builds things" || out["pronouns"] != "they/them" || acctest.Num(t, out["followers"], "followers") != 3 {
		t.Errorf("bob = %v", out)
	}
	holds(t, "no such user", suite.CallErr(t, "user_get", map[string]any{"user": "nobody"}), "there is no user nobody")

	if got := names(t, suite.Call(t, "user_search", map[string]any{"query": "bo", "sort": "newest"}), "users", "login"); strings.Join(got, ",") != "bob" {
		t.Errorf("found = %v", got)
	}
	if q := fj.Last("GET /users/search").Query; q.Get("q") != "bo" || q.Get("sort") != "newest" {
		t.Errorf("asked %v", q)
	}
	holds(t, "nothing to look for", suite.CallErr(t, "user_search", map[string]any{"query": " "}), "query is required")
}

func TestUserActivityAndHeatmap(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.AnswerList("GET /users/bob/activities/feeds", `[{"id":1,"op_type":"create_issue","act_user":{"login":"bob"},"repo":{"full_name":"acme/tools"},"content":"3|broken","created":"2026-12-01T00:00:00Z"}]`, 1)
	fj.NotFound("GET /users/nobody/activities/feeds", "")
	// two counts on one day are added up; Forgejo counts in stretches of the day
	fj.Answer("GET /users/bob/heatmap", `[{"timestamp":1764547200,"contributions":2},{"timestamp":1764561600,"contributions":1},{"timestamp":1764720000,"contributions":4}]`)
	fj.NotFound("GET /users/nobody/heatmap", "")
	suite := session(t, fj, Options{})

	if rows := acctest.Rows(t, suite.Call(t, "user_activity", map[string]any{"user": "bob", "theirs": true, "date": "2026-12-01"})["activity"], "activity"); len(rows) != 1 {
		t.Errorf("the activity = %v", rows)
	}
	if q := fj.Last("GET /users/bob/activities/feeds").Query; q.Get("only-performed-by") != "true" || q.Get("date") != "2026-12-01" {
		t.Errorf("asked %v", q)
	}
	holds(t, "no such user", suite.CallErr(t, "user_activity", map[string]any{"user": "nobody"}), "there is no user nobody")

	out := suite.Call(t, "user_heatmap", map[string]any{"user": "bob"})
	days := acctest.Rows(t, out["days"], "days")
	if len(days) != 2 || days[0]["day"] != "2025-12-01" || acctest.Num(t, days[0]["contributions"], "contributions") != 3 || acctest.Num(t, out["total"], "total") != 7 {
		t.Errorf("the days = %v", out)
	}
	holds(t, "no such user", suite.CallErr(t, "user_heatmap", map[string]any{"user": "nobody"}), "there is no user nobody")
}

func TestUserFollows(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.Answer("GET /users/bob", bobJSON)
	fj.Answer("GET /users/carol", `{"id":9,"login":"carol"}`)
	fj.AnswerList("GET /user/followers", list(bobJSON), 1)
	fj.AnswerList("GET /user/following", list(), 0)
	fj.AnswerList("GET /users/bob/followers", list(), 0)
	fj.AnswerList("GET /users/bob/following", list(aliceJSON), 1)
	fj.NotFound("GET /users/nobody/followers", "")
	fj.AnswerNothing("GET /user/following/bob")
	fj.NotFound("GET /user/following/carol", "")
	fj.AnswerNothing("GET /users/bob/following/alice")
	fj.AnswerNothing("PUT /user/following/carol")
	fj.AnswerNothing("DELETE /user/following/bob")
	suite := session(t, fj, everything)

	if got := names(t, suite.Call(t, "user_follows", nil), "users", "login"); strings.Join(got, ",") != "bob" {
		t.Errorf("who follows the token's user = %v", got)
	}
	suite.Call(t, "user_follows", map[string]any{"following": true})
	suite.Call(t, "user_follows", map[string]any{"user": "bob"})
	if got := names(t, suite.Call(t, "user_follows", map[string]any{"user": "bob", "following": true}), "users", "login"); strings.Join(got, ",") != "alice" {
		t.Errorf("who bob follows = %v", got)
	}
	if out := suite.Call(t, "user_follows", map[string]any{"target": "carol"}); !acctest.IsBool(out["follows"], false) {
		t.Errorf("whether the token's user follows carol = %v", out)
	}
	if out := suite.Call(t, "user_follows", map[string]any{"user": "bob", "target": "alice"}); !acctest.BoolOf(out["follows"]) {
		t.Errorf("whether bob follows alice = %v", out)
	}
	holds(t, "no such user", suite.CallErr(t, "user_follows", map[string]any{"user": "nobody"}), "there is no user nobody")

	if out := suite.Call(t, "user_follow", map[string]any{"user": "carol", "dry_run": true}); changesOf(t, out) != "would follow carol" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "PUT /user/following/carol")
	if out := suite.Call(t, "user_follow", map[string]any{"user": "carol"}); changesOf(t, out) != "followed carol" {
		t.Errorf("followed = %v", out)
	}
	if out := suite.Call(t, "user_follow", map[string]any{"user": "bob", "following": false}); changesOf(t, out) != "stopped following bob" {
		t.Errorf("stopped = %v", out)
	}
	if out := suite.Call(t, "user_follow", map[string]any{"user": "bob"}); out["note"] != "nothing to do: it is that way already" {
		t.Errorf("as it is = %v", out)
	}
}

func TestUserBlocks(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.Answer("GET /users/bob", bobJSON)
	fj.Answer("GET /users/carol", `{"id":9,"login":"carol"}`)
	fj.AnswerList("GET /user/list_blocked", `[{"block_id":2,"created_at":"2026-12-01T00:00:00Z"}]`, 1)
	fj.Answer("GET /users/search", `{"ok":true,"data":[`+bobJSON+`]}`)
	fj.AnswerNothing("PUT /user/block/carol")
	fj.AnswerNothing("PUT /user/unblock/bob")
	suite := session(t, fj, everything)

	if rows := acctest.Rows(t, suite.Call(t, "user_blocks", nil)["blocked"], "blocked"); len(rows) != 1 || rows[0]["user"] != "bob" {
		t.Errorf("who is blocked = %v", rows)
	}

	if out := suite.Call(t, "user_block", map[string]any{"user": "carol", "dry_run": true}); changesOf(t, out) != "would block carol" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "PUT /user/block/carol")
	suite.Call(t, "user_block", map[string]any{"user": "carol"})
	if out := suite.Call(t, "user_block", map[string]any{"user": "bob", "blocked": false}); changesOf(t, out) != "unblocked bob" {
		t.Errorf("unblocked = %v", out)
	}
	if out := suite.Call(t, "user_block", map[string]any{"user": "bob"}); out["note"] != "nothing to do: it is that way already" {
		t.Errorf("as it is = %v", out)
	}
	if len(fj.Requests("PUT /user/block/carol")) != 1 {
		t.Errorf("the calls were %v", fj.Calls())
	}
}
