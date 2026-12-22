package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
)

// commentJSON is one comment on acme/tools#3.
func commentJSON(id, body string, more ...string) string {
	extra := ""
	if len(more) > 0 {
		extra = "," + strings.Join(more, ",")
	}

	return `{"id":` + id + `,"body":"` + body + `","user":{"login":"bob"},"issue_url":"https://forgejo.example.com/api/v1/repos/acme/tools/issues/3","created_at":"2026-12-01T00:00:00Z","updated_at":"2026-12-01T00:00:00Z"` + extra + `}`
}

const fileJSON = `{"id":41,"name":"log.txt","size":120,"download_count":2,"created_at":"2026-12-01T00:00:00Z","browser_download_url":"https://forgejo.example.com/attachments/abc","type":"attachment"}`

func TestIssueComments(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/issues/3/comments", list(commentJSON("51", `first\nsecond`), commentJSON("52", "later", `"updated_at":"2026-12-03T00:00:00Z","assets":[`+fileJSON+`]`)))
	fj.AnswerList("GET /repos/acme/tools/issues/comments", list(commentJSON("52", "later")), 1)
	fj.Answer("GET /repos/acme/tools/issues/comments/52", commentJSON("52", "later"))
	fj.AnswerList("GET /repos/acme/tools/issues/3/timeline", `[{"id":61,"type":"label","body":"1","label":`+bugLabelJSON+`,"user":{"login":"alice"},"created_at":"2026-12-01T00:00:00Z"},{"id":62,"type":"milestone","milestone":`+milestoneJSON+`,"user":{"login":"alice"},"created_at":"2026-12-01T00:00:00Z"},{"id":63,"type":"change_title","old_title":"a","new_title":"b","created_at":"2026-12-01T00:00:00Z"},{"id":64,"type":"comment","body":"said","created_at":"2026-12-01T00:00:00Z"}]`, 4)
	suite := session(t, fj, Options{})

	// one issue's, paged here since Forgejo answers them all
	out := suite.Call(t, "issue_comments", map[string]any{"repo": "acme/tools", "number": 3, "limit": 1, "offset": 1})
	rows := acctest.Rows(t, out["comments"], "comments")
	if len(rows) != 1 || rows[0]["body"] != "later" || rows[0]["edited"] != "2026-12-03T00:00:00Z" || rows[0]["issue"] != nil || acctest.Num(t, out["total"], "total") != 2 {
		t.Errorf("a page of one issue's = %v", out)
	}
	if first := acctest.Rows(t, suite.Call(t, "issue_comments", map[string]any{"repo": "acme/tools", "number": 3})["comments"], "comments")[0]; first["body"] != "first\nsecond" {
		t.Errorf("a comment keeps its lines = %q", first["body"])
	}

	// across the repository each says what it is on; one by its id
	if rows := acctest.Rows(t, suite.Call(t, "issue_comments", map[string]any{"repo": "acme/tools"})["comments"], "comments"); acctest.Num(t, rows[0]["issue"], "issue") != 3 {
		t.Errorf("across the repository = %v", rows)
	}
	if rows := acctest.Rows(t, suite.Call(t, "issue_comments", map[string]any{"repo": "acme/tools", "comment": 52})["comments"], "comments"); len(rows) != 1 {
		t.Errorf("one = %v", rows)
	}

	events := acctest.Rows(t, suite.Call(t, "issue_comments", map[string]any{"repo": "acme/tools", "number": 3, "timeline": true})["events"], "events")
	whats := []string{acctest.Str(events[0]["what"]), acctest.Str(events[1]["what"]), acctest.Str(events[2]["what"]), acctest.Str(events[3]["body"])}
	if strings.Join(whats, "|") != `added the label bug|put it in the milestone v1.0|renamed it from "a" to "b"|said` {
		t.Errorf("the timeline, in words = %q", whats)
	}
	holds(t, "a timeline with no number", suite.CallErr(t, "issue_comments", map[string]any{"repo": "acme/tools", "timeline": true}), "timeline needs number")
}

func TestIssueCommentAddEditDelete(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/issues/3", issueJSON(3, "broken"))
	fj.AnswerMade("POST /repos/acme/tools/issues/3/comments", commentJSON("53", "new"))
	fj.Answer("GET /repos/acme/tools/issues/comments/53", commentJSON("53", "new"))
	fj.Answer("PATCH /repos/acme/tools/issues/comments/53", commentJSON("53", "newer"))
	fj.AnswerNothing("DELETE /repos/acme/tools/issues/comments/53")
	suite := session(t, fj, everything)

	if out := suite.Call(t, "issue_comment_add", map[string]any{"repo": "acme/tools", "number": 3, "body": "new", "dry_run": true}); changesOf(t, out) != `would comment on #3, "broken"` {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /repos/acme/tools/issues/3/comments")
	if out := suite.Call(t, "issue_comment_add", map[string]any{"repo": "acme/tools", "number": 3, "body": "new"}); acctest.Object(t, out["comment"], "comment")["body"] != "new" || changesOf(t, out) != `commented on #3, "broken"` {
		t.Errorf("commented = %v", out)
	}
	holds(t, "nothing to say", suite.CallErr(t, "issue_comment_add", map[string]any{"repo": "acme/tools", "number": 3, "body": " "}), "body is required")

	if out := suite.Call(t, "issue_comment_edit", map[string]any{"repo": "acme/tools", "comment": 53, "body": "new"}); out["note"] != "nothing to do: it says that already" {
		t.Errorf("the same words = %v", out)
	}
	if out := suite.Call(t, "issue_comment_edit", map[string]any{"repo": "acme/tools", "comment": 53, "body": "newer"}); acctest.Object(t, out["comment"], "comment")["body"] != "newer" || changesOf(t, out) != "changed what comment 53 says" {
		t.Errorf("changed = %v", out)
	}

	if out := suite.Call(t, "issue_comment_delete", map[string]any{"repo": "acme/tools", "comment": 53}); changesOf(t, out) != "would delete comment 53 by bob on #3" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /repos/acme/tools/issues/comments/53")
	if out := suite.Call(t, "issue_comment_delete", map[string]any{"repo": "acme/tools", "comment": 53, "confirm": true}); out["comment"] != nil || changesOf(t, out) != "deleted comment 53 by bob on #3" {
		t.Errorf("with confirm = %v", out)
	}
	fj.NotFound("GET /repos/acme/tools/issues/comments/99", "")
	holds(t, "no such comment", suite.CallErr(t, "issue_comment_edit", map[string]any{"repo": "acme/tools", "comment": 99, "body": "x"}), "acme/tools has no comment 99")
}

func TestIssueReactions(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerList("GET /repos/acme/tools/issues/3/reactions", `[{"content":"+1","user":{"id":1,"login":"alice"}},{"content":"+1","user":{"id":2,"login":"bob"}},{"content":"heart","user":{"id":2,"login":"bob"}}]`, 3)
	fj.Answer("GET /repos/acme/tools/issues/comments/52/reactions", `[]`)
	fj.Answer("POST /repos/acme/tools/issues/comments/52/reactions", `{"content":"rocket"}`)
	fj.Answer("DELETE /repos/acme/tools/issues/3/reactions", "")
	suite := session(t, fj, everything)

	out := suite.Call(t, "issue_reactions", map[string]any{"repo": "acme/tools", "number": 3})
	rows := acctest.Rows(t, out["reactions"], "reactions")
	if out["on"] != "#3" || len(rows) != 2 || acctest.Num(t, rows[0]["count"], "count") != 2 || strings.Join(acctest.Strs(t, rows[0]["users"], "users"), ",") != "alice,bob" {
		t.Errorf("the reactions, counted = %v", out)
	}
	holds(t, "both an issue and a comment", suite.CallErr(t, "issue_reactions", map[string]any{"repo": "acme/tools", "number": 3, "comment": 52}), "not both")
	holds(t, "neither", suite.CallErr(t, "issue_reactions", map[string]any{"repo": "acme/tools"}), "number is required, or comment")

	// the token's user (alice) has given +1 on #3 and nothing on the comment
	if out := suite.Call(t, "issue_react", map[string]any{"repo": "acme/tools", "number": 3, "reaction": "+1"}); !acctest.BoolOf(out["given"]) || len(acctest.Strs(t, out["changes"], "changes")) != 0 {
		t.Errorf("only asking = %v", out)
	}
	if out := suite.Call(t, "issue_react", map[string]any{"repo": "acme/tools", "comment": 52, "reaction": "rocket", "on": true}); !acctest.BoolOf(out["given"]) || changesOf(t, out) != "gave rocket on comment 52" {
		t.Errorf("given = %v", out)
	}
	if out := suite.Call(t, "issue_react", map[string]any{"repo": "acme/tools", "number": 3, "reaction": "+1", "on": false}); !acctest.IsBool(out["given"], false) || changesOf(t, out) != "took back +1 on #3" {
		t.Errorf("taken back = %v", out)
	}
	if sent := body(t, fj.Last("DELETE /repos/acme/tools/issues/3/reactions")); sent["content"] != "+1" {
		t.Errorf("sent %v", sent)
	}
}

func TestIssueAttachments(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/issues/3/assets", list(fileJSON))
	fj.Answer("GET /repos/acme/tools/issues/3/assets/41", fileJSON)
	fj.Answer("GET /repos/acme/tools/issues/comments/52/assets", list())
	fj.AnswerMade("POST /repos/acme/tools/issues/3/assets", fileJSON)
	fj.AnswerMade("PATCH /repos/acme/tools/issues/3/assets/41", strings.Replace(fileJSON, "log.txt", "build.log", 1))
	fj.AnswerNothing("DELETE /repos/acme/tools/issues/3/assets/41")
	suite := session(t, fj, everything)

	files := acctest.Rows(t, suite.Call(t, "issue_attachments", map[string]any{"repo": "acme/tools", "number": 3})["files"], "files")
	if len(files) != 1 || files[0]["name"] != "log.txt" || files[0]["url"] != "https://forgejo.example.com/attachments/abc" {
		t.Errorf("the files = %v", files)
	}
	if files := acctest.Rows(t, suite.Call(t, "issue_attachments", map[string]any{"repo": "acme/tools", "comment": 52})["files"], "files"); len(files) != 0 {
		t.Errorf("a comment's = %v", files)
	}

	log := filepath.Join(t.TempDir(), "log.txt")
	if err := os.WriteFile(log, []byte("it broke here\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := suite.Call(t, "issue_attachment_add", map[string]any{"repo": "acme/tools", "number": 3, "from": log, "dry_run": true}); changesOf(t, out) != "would attach log.txt, 14 bytes, to #3" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /repos/acme/tools/issues/3/assets")
	suite.Call(t, "issue_attachment_add", map[string]any{"repo": "acme/tools", "number": 3, "from": log, "name": "build.log"})
	sent := fj.Last("POST /repos/acme/tools/issues/3/assets")
	if !strings.Contains(sent.Body, "it broke here") || !strings.Contains(sent.Body, `name="attachment"; filename="log.txt"`) || sent.Query.Get("name") != "build.log" {
		t.Errorf("sent %q, asked %v", sent.Body, sent.Query)
	}
	holds(t, "a relative path", suite.CallErr(t, "issue_attachment_add", map[string]any{"repo": "acme/tools", "number": 3, "from": "log.txt"}), "full path")

	if out := suite.Call(t, "issue_attachment_edit", map[string]any{"repo": "acme/tools", "number": 3, "id": 41, "name": "build.log"}); acctest.Object(t, out["file"], "file")["name"] != "build.log" {
		t.Errorf("renamed = %v", out)
	}
	if out := suite.Call(t, "issue_attachment_delete", map[string]any{"repo": "acme/tools", "number": 3, "id": 41}); changesOf(t, out) != "would delete the file log.txt, 120 bytes, from #3" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /repos/acme/tools/issues/3/assets/41")
	if out := suite.Call(t, "issue_attachment_delete", map[string]any{"repo": "acme/tools", "number": 3, "id": 41, "confirm": true}); !strings.HasPrefix(changesOf(t, out), "deleted the file log.txt") {
		t.Errorf("with confirm = %v", out)
	}
}
