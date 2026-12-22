package tools

import (
	"net/http"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
)

// threadJSON is a notification of the token's user's, about issue 3 of acme/tools.
func threadJSON(id string, unread, pinned bool) string {
	flag := func(b bool) string {
		if b {
			return "true"
		}

		return "false"
	}

	return `{"id":` + id + `,"repository":{"full_name":"acme/tools"},"subject":{"type":"Issue","title":"broken","state":"open","html_url":"https://forgejo.example.com/acme/tools/issues/3",` +
		`"latest_comment_html_url":"https://forgejo.example.com/acme/tools/issues/3#issuecomment-51"},"unread":` + flag(unread) + `,"pinned":` + flag(pinned) + `,"updated_at":"2026-12-01T00:00:00Z"}`
}

func TestNotificationList(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerList("GET /notifications", list(threadJSON("601", true, false), threadJSON("602", false, true)), 2)
	fj.Answer("GET /notifications/new", `{"new":1}`)
	fj.AnswerList("GET /repos/acme/tools/notifications", list(threadJSON("601", true, false)), 1)
	fj.Answer("GET /notifications/threads/601", threadJSON("601", true, false))
	fj.NotFound("GET /notifications/threads/699", "")
	suite := session(t, fj, Options{})

	out := suite.Call(t, "notification_list", map[string]any{"status": []string{"Unread", "pinned"}, "kind": []string{"issue"}, "since": "2026-11-01"})
	rows := acctest.Rows(t, out["notifications"], "notifications")
	if len(rows) != 2 || rows[0]["kind"] != "issue" || rows[0]["url"] != "https://forgejo.example.com/acme/tools/issues/3#issuecomment-51" || !acctest.BoolOf(rows[1]["pinned"]) || acctest.Num(t, out["new"], "new") != 1 {
		t.Errorf("the latest comment is where it points; the notifications = %v", out)
	}
	q := fj.Last("GET /notifications").Query
	if strings.Join(q["status-types"], ",") != "unread,pinned" || q.Get("subject-type") != "issue" || q.Get("since") != "2026-11-01T00:00:00Z" {
		t.Errorf("asked %v", q)
	}

	if got := names(t, suite.Call(t, "notification_list", map[string]any{"repo": "acme/tools"}), "notifications", "title"); len(got) != 1 {
		t.Errorf("one repository's = %v", got)
	}
	if got := names(t, suite.Call(t, "notification_list", map[string]any{"id": 601}), "notifications", "title"); len(got) != 1 {
		t.Errorf("one = %v", got)
	}
	holds(t, "no such one", suite.CallErr(t, "notification_list", map[string]any{"id": 699}), "has no notification 699")
	holds(t, "an unknown status", suite.CallErr(t, "notification_list", map[string]any{"status": []string{"archived"}}), `status "archived" is not one`)
	holds(t, "an unknown kind", suite.CallErr(t, "notification_list", map[string]any{"kind": []string{"commit"}}), `kind "commit" is not one`)
}

func TestNotificationMark(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /notifications/threads/601", threadJSON("601", true, false))
	fj.Answer("GET /notifications/threads/602", threadJSON("602", false, true))
	fj.AnswerStatus("PATCH /notifications/threads/601", http.StatusResetContent, threadJSON("601", false, false))
	fj.AnswerList("GET /notifications", list(threadJSON("601", true, false)), 1)
	fj.AnswerStatus("PUT /notifications", http.StatusResetContent, list(threadJSON("601", false, false)))
	fj.AnswerListWhen("GET /repos/acme/tools/notifications", "status-types", "read", list(), 0)
	suite := session(t, fj, everything)

	if out := suite.Call(t, "notification_mark", map[string]any{"id": 601, "dry_run": true}); changesOf(t, out) != `would mark "broken" read` {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "PATCH /notifications/threads/601")
	out := suite.Call(t, "notification_mark", map[string]any{"id": 601})
	if changesOf(t, out) != `marked "broken" read` || acctest.Rows(t, out["notifications"], "notifications")[0]["unread"] != nil {
		t.Errorf("marked = %v", out)
	}
	if q := fj.Last("PATCH /notifications/threads/601").Query; q.Get("to-status") != "read" {
		t.Errorf("asked %v", q)
	}
	if got := suite.Call(t, "notification_mark", map[string]any{"id": 602, "to": "pinned"}); got["note"] != "nothing to do: it is pinned already" {
		t.Errorf("as it is = %v", got)
	}

	if got := suite.Call(t, "notification_mark", map[string]any{"dry_run": true}); changesOf(t, got) != "would mark 1 unread notification in every repository read" || len(acctest.Rows(t, got["notifications"], "notifications")) != 1 {
		t.Errorf("all unread, dry run = %v", got)
	}
	none(t, fj, "PUT /notifications")
	out = suite.Call(t, "notification_mark", map[string]any{"before": "2026-12-02"})
	if changesOf(t, out) != "marked 1 unread notification in every repository read" || len(acctest.Rows(t, out["notifications"], "notifications")) != 1 {
		t.Errorf("all unread = %v", out)
	}
	if q := fj.Last("PUT /notifications").Query; q.Get("status-types") != "unread" || q.Get("to-status") != "read" || q.Get("last_read_at") != "2026-12-02T00:00:00Z" {
		t.Errorf("only those that came before are marked; asked %v", q)
	}
	if out := suite.Call(t, "notification_mark", map[string]any{"repo": "acme/tools", "status": []string{"read"}, "to": "unread"}); out["note"] != "nothing to do: there is no read notification in acme/tools" {
		t.Errorf("none = %v", out)
	}

	holds(t, "id and more", suite.CallErr(t, "notification_mark", map[string]any{"id": 601, "repo": "acme/tools"}), "give id alone")
	holds(t, "an unknown state", suite.CallErr(t, "notification_mark", map[string]any{"to": "archived"}), "it is read, unread or pinned")
}
