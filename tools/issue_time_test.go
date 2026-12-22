package tools

import (
	"strings"
	"testing"

	"github.com/katbyte/forgejo-mcp/sdk/forgejotest"
	"github.com/katbyte/go-kt/mcp/acctest"
)

// timeJSON is a stretch of time tracked on acme/tools#3.
func timeJSON(id, user, seconds string) string {
	return `{"id":` + id + `,"user_name":"` + user + `","time":` + seconds + `,"created":"2026-12-01T00:00:00Z","issue":{"number":3,"title":"broken","repository":{"full_name":"acme/tools"}}}`
}

func TestSpent(t *testing.T) {
	t.Parallel()

	for seconds, want := range map[int64]string{0: "0s", 45: "45s", 90: "1m", 5400: "1h30m", 7200: "2h0m"} {
		if got := spent(seconds); got != want {
			t.Errorf("spent(%d) = %q, wants %q", seconds, got, want)
		}
	}
}

func TestIssueTimes(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerList("GET /repos/acme/tools/issues/3/times", list(timeJSON("71", "alice", "3600"), timeJSON("72", "bob", "1800")), 2)
	fj.AnswerList("GET /repos/acme/tools/times", list(timeJSON("71", "alice", "3600")), 1)
	fj.AnswerList("GET /user/times", list(), 0)
	suite := session(t, fj, Options{})

	out := suite.Call(t, "issue_times", map[string]any{"repo": "acme/tools", "number": 3, "since": "2026-11-01"})
	if rows := acctest.Rows(t, out["times"], "times"); len(rows) != 2 || rows[0]["spent"] != "1h0m" || rows[0]["repo"] != "acme/tools" || out["spent"] != "1h30m" || acctest.NumOr0(out["total"]) != 2 {
		t.Errorf("one issue's = %v", out)
	}
	suite.Call(t, "issue_times", map[string]any{"repo": "acme/tools", "user": "alice"})
	if q := fj.Last("GET /repos/acme/tools/times").Query; q.Get("user") != "alice" {
		t.Errorf("asked %v", q)
	}
	if out := suite.Call(t, "issue_times", nil); out["spent"] != "0s" || acctest.NumOr0(out["total"]) != 0 {
		t.Errorf("the token's user's own = %v", out)
	}
	holds(t, "a number with no repository", suite.CallErr(t, "issue_times", map[string]any{"number": 3}), "need repo")
}

func TestIssueTimeAddAndDelete(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/issues/3", issueJSON(3, "broken"))
	fj.Answer("POST /repos/acme/tools/issues/3/times", timeJSON("73", "alice", "5400"))
	fj.AnswerList("GET /repos/acme/tools/issues/3/times", list(timeJSON("71", "alice", "3600"), timeJSON("72", "bob", "1800"), timeJSON("73", "alice", "5400")), 3)
	fj.AnswerNothing("DELETE /repos/acme/tools/issues/3/times/72")
	fj.AnswerNothing("DELETE /repos/acme/tools/issues/3/times")
	suite := session(t, fj, everything)

	if out := suite.Call(t, "issue_time_add", map[string]any{"repo": "acme/tools", "number": 3, "spent": "1h 30m", "dry_run": true}); changesOf(t, out) != "would track 1h30m on #3" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /repos/acme/tools/issues/3/times")
	out := suite.Call(t, "issue_time_add", map[string]any{"repo": "acme/tools", "number": 3, "spent": "1h30m", "when": "2026-12-01", "user": "bob"})
	if changesOf(t, out) != "tracked 1h30m on #3 as bob" || acctest.Object(t, out["time"], "time")["spent"] != "1h30m" {
		t.Errorf("tracked = %v", out)
	}
	if sent := body(t, fj.Last("POST /repos/acme/tools/issues/3/times")); sent["time"] != float64(5400) || sent["user_name"] != "bob" || sent["created"] != "2026-12-01T00:00:00Z" {
		t.Errorf("sent %v", sent)
	}
	holds(t, "no length", suite.CallErr(t, "issue_time_add", map[string]any{"repo": "acme/tools", "number": 3, "spent": "a while"}), "give how long")

	if out := suite.Call(t, "issue_time_delete", map[string]any{"repo": "acme/tools", "number": 3, "id": 72}); changesOf(t, out) != "would delete 30m bob tracked on #3" {
		t.Errorf("one, without confirm = %v", out)
	}
	if out := suite.Call(t, "issue_time_delete", map[string]any{"repo": "acme/tools", "number": 3, "all": true}); changesOf(t, out) != "would delete all 2h30m alice tracked on #3" {
		t.Errorf("all of the token's user's, without confirm = %v", out)
	}
	none(t, fj, "DELETE /repos/acme/tools/issues/3/times/72", "DELETE /repos/acme/tools/issues/3/times")
	suite.Call(t, "issue_time_delete", map[string]any{"repo": "acme/tools", "number": 3, "id": 72, "confirm": true})
	suite.Call(t, "issue_time_delete", map[string]any{"repo": "acme/tools", "number": 3, "all": true, "confirm": true})
	if len(fj.Requests("DELETE /repos/acme/tools/issues/3/times/72")) != 1 || len(fj.Requests("DELETE /repos/acme/tools/issues/3/times")) != 1 {
		t.Errorf("the calls were %v", fj.Calls())
	}
	holds(t, "both id and all", suite.CallErr(t, "issue_time_delete", map[string]any{"repo": "acme/tools", "number": 3, "id": 72, "all": true}), "give id or all")
	holds(t, "no such stretch", suite.CallErr(t, "issue_time_delete", map[string]any{"repo": "acme/tools", "number": 3, "id": 99}), "has no tracked time 99")
}

func TestIssueStopwatch(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerList("GET /user/stopwatches", list(), 0)
	fj.AnswerMade("POST /repos/acme/tools/issues/3/stopwatch/start", "")
	fj.AnswerMade("POST /repos/acme/tools/issues/3/stopwatch/stop", "")
	fj.AnswerNothing("DELETE /repos/acme/tools/issues/3/stopwatch/delete")
	suite := session(t, fj, everything)
	running := `[{"repo_owner_name":"acme","repo_name":"tools","issue_index":3,"issue_title":"broken","created":"2026-12-01T00:00:00Z","seconds":600}]`

	if out := suite.Call(t, "issue_stopwatch", map[string]any{"repo": "acme/tools", "number": 3, "action": "stop"}); out["note"] != "nothing to do: no stopwatch runs on #3" {
		t.Errorf("stopping none = %v", out)
	}
	fj.Then("POST /repos/acme/tools/issues/3/stopwatch/start", func(forgejotest.Request) { fj.AnswerList("GET /user/stopwatches", running, 1) })
	if out := suite.Call(t, "issue_stopwatch", map[string]any{"repo": "acme/tools", "number": 3, "action": "Start"}); changesOf(t, out) != "started a stopwatch on #3" || acctest.Object(t, out["running"], "running")["running"] != "10m" {
		t.Errorf("started = %v", out)
	}

	rows := acctest.Rows(t, suite.Call(t, "issue_stopwatches", nil)["stopwatches"], "stopwatches")
	if len(rows) != 1 || rows[0]["repo"] != "acme/tools" || acctest.Num(t, rows[0]["issue"], "issue") != 3 {
		t.Errorf("the stopwatches = %v", rows)
	}

	if out := suite.Call(t, "issue_stopwatch", map[string]any{"repo": "acme/tools", "number": 3, "action": "start"}); !strings.HasPrefix(acctest.Str(out["note"]), "nothing to do: a stopwatch has run on #3") {
		t.Errorf("starting one running = %v", out)
	}
	if out := suite.Call(t, "issue_stopwatch", map[string]any{"repo": "acme/tools", "number": 3, "action": "stop", "dry_run": true}); changesOf(t, out) != "would stop the stopwatch on #3, tracking 10m" {
		t.Errorf("a dry run = %v", out)
	}
	if out := suite.Call(t, "issue_stopwatch", map[string]any{"repo": "acme/tools", "number": 3, "action": "cancel"}); changesOf(t, out) != "cancelled the stopwatch on #3, tracking none of its 10m" {
		t.Errorf("cancelled = %v", out)
	}
	holds(t, "an unknown action", suite.CallErr(t, "issue_stopwatch", map[string]any{"repo": "acme/tools", "number": 3, "action": "pause"}), "start, stop or cancel")
}
