package tools

import (
	"strconv"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
)

// reviewJSON is one review of acme/tools#4, with what else is given.
func reviewJSON(id int, state string, more ...string) string {
	extra := ""
	if len(more) > 0 {
		extra = "," + strings.Join(more, ",")
	}

	return `{"id":` + strconv.Itoa(id) + `,"user":{"login":"carol"},"state":"` + state + `","body":"","comments_count":1,"commit_id":"` + workSHA + `","submitted_at":"2026-12-03T00:00:00Z"` + extra + `}`
}

// lineJSON is a review's comment on a line of acme/tools#4's changes.
const lineJSON = `{"id":61,"pull_request_review_id":51,"user":{"login":"carol"},"path":"b.go","position":3,"body":"why\nthis?","diff_hunk":"@@ -1 +1 @@","created_at":"2026-12-03T00:00:00Z"}`

const reviewsCall = "/repos/acme/tools/pulls/4/reviews"

func TestPullReviews(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerList("GET "+reviewsCall, list(reviewJSON(51, "APPROVED", `"official":true`), `{"id":52,"team":{"name":"devs"},"state":"REQUEST_REVIEW"}`), 2)
	fj.Answer("GET "+reviewsCall+"/51", reviewJSON(51, "APPROVED"))
	fj.Answer("GET "+reviewsCall+"/51/comments", list(lineJSON))
	fj.Answer("GET "+reviewsCall+"/51/comments/61", lineJSON)
	fj.NotFound("GET "+reviewsCall+"/99", "")
	suite := session(t, fj, Options{})

	rows := acctest.Rows(t, suite.Call(t, "pull_reviews", map[string]any{"repo": "acme/tools", "number": 4})["reviews"], "reviews")
	if len(rows) != 2 || rows[0]["state"] != "approved" || !acctest.BoolOf(rows[0]["official"]) || rows[1]["by"] != "team devs" || rows[1]["state"] != "request_review" {
		t.Errorf("the reviews = %v", rows)
	}

	out := suite.Call(t, "pull_reviews", map[string]any{"repo": "acme/tools", "number": 4, "review": 51})
	if lines := acctest.Rows(t, out["comments"], "comments"); len(lines) != 1 || lines[0]["body"] != "why\nthis?" || acctest.Num(t, lines[0]["line"], "line") != 3 {
		t.Errorf("one review, with its comments = %v", out)
	}
	if lines := acctest.Rows(t, suite.Call(t, "pull_reviews", map[string]any{"repo": "acme/tools", "number": 4, "review": 51, "comment": 61})["comments"], "comments"); len(lines) != 1 || lines[0]["path"] != "b.go" {
		t.Errorf("one comment = %v", lines)
	}

	holds(t, "a comment with no review", suite.CallErr(t, "pull_reviews", map[string]any{"repo": "acme/tools", "number": 4, "comment": 61}), "comment needs review")
	holds(t, "no such review", suite.CallErr(t, "pull_reviews", map[string]any{"repo": "acme/tools", "number": 4, "review": 99}), "#4 of acme/tools has no review 99", "pull_reviews")
}

func TestPullReviewCreateAndSubmit(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	pullAt(fj, 4, "change")
	fj.Answer("POST "+reviewsCall, reviewJSON(53, "PENDING"))
	fj.Answer("GET "+reviewsCall+"/53", reviewJSON(53, "PENDING"))
	fj.Answer("GET "+reviewsCall+"/51", reviewJSON(51, "APPROVED"))
	fj.Answer("POST "+reviewsCall+"/53", reviewJSON(53, "REQUEST_CHANGES"))
	suite := session(t, fj, everything)

	comments := []map[string]any{{"path": "b.go", "line": 3, "body": "why?"}, {"path": "a.go", "old_line": 1, "body": "keep this"}}
	if out := suite.Call(t, "pull_review_create", map[string]any{"repo": "acme/tools", "number": 4, "verdict": "approve", "comments": comments, "dry_run": true}); changesOf(t, out) != "would review #4: approved, with 2 comments on lines" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST "+reviewsCall)

	out := suite.Call(t, "pull_review_create", map[string]any{"repo": "acme/tools", "number": 4, "verdict": "pending", "comments": comments})
	if changesOf(t, out) != "began a review of #4, to send later, with 2 comments on lines" || out["note"] != "it is review 53, which nobody else sees until pull_review_submit sends it" {
		t.Errorf("begun = %v", out)
	}
	sent := body(t, fj.Last("POST "+reviewsCall))
	lines := listOf(t, sent["comments"], "comments")
	if sent["event"] != "PENDING" || sent["commit_id"] != workSHA || acctest.Object(t, lines[0], "lines")["new_position"] != float64(3) || acctest.Object(t, lines[1], "lines")["old_position"] != float64(1) {
		t.Errorf("the commit reviewed is its branch's newest unless given; sent %v", sent)
	}

	holds(t, "changes asked for, not said", suite.CallErr(t, "pull_review_create", map[string]any{"repo": "acme/tools", "number": 4, "verdict": "request_changes"}), "body is required to ask for changes")
	holds(t, "a comment on both lines", suite.CallErr(t, "pull_review_create", map[string]any{"repo": "acme/tools", "number": 4, "verdict": "comment", "comments": []map[string]any{{"path": "b.go", "line": 3, "old_line": 1, "body": "x"}}}), "line or old_line")
	holds(t, "an unknown verdict", suite.CallErr(t, "pull_review_create", map[string]any{"repo": "acme/tools", "number": 4, "verdict": "lgtm"}), "approve, request_changes, comment, or pending")

	out = suite.Call(t, "pull_review_submit", map[string]any{"repo": "acme/tools", "number": 4, "review": 53, "verdict": "request_changes", "body": "see the comments"})
	if changesOf(t, out) != "sent review 53 of #4: request changes" || acctest.Object(t, out["review"], "review")["state"] != "request_changes" {
		t.Errorf("sent = %v", out)
	}
	if sent := body(t, fj.Last("POST "+reviewsCall+"/53")); sent["event"] != "REQUEST_CHANGES" || sent["body"] != "see the comments" {
		t.Errorf("sent %v", sent)
	}
	holds(t, "sent already", suite.CallErr(t, "pull_review_submit", map[string]any{"repo": "acme/tools", "number": 4, "review": 51, "verdict": "comment"}), "review 51 was sent already, as approved")
	holds(t, "pending is no verdict to send", suite.CallErr(t, "pull_review_submit", map[string]any{"repo": "acme/tools", "number": 4, "review": 53, "verdict": "pending"}), "approve, request_changes or comment")
}

func TestPullReviewComments(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET "+reviewsCall+"/53", reviewJSON(53, "PENDING"))
	fj.Answer("GET "+reviewsCall+"/51", reviewJSON(51, "APPROVED"))
	fj.Answer("POST "+reviewsCall+"/53/comments", lineJSON)
	fj.Answer("GET "+reviewsCall+"/51/comments/61", lineJSON)
	fj.AnswerNothing("DELETE " + reviewsCall + "/51/comments/61")
	suite := session(t, fj, everything)

	if out := suite.Call(t, "pull_review_comment_add", map[string]any{"repo": "acme/tools", "number": 4, "review": 53, "path": "a.go", "old_line": 2, "body": "gone?", "dry_run": true}); changesOf(t, out) != "would comment on a.go line 2 in review 53" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST "+reviewsCall+"/53/comments")
	if out := suite.Call(t, "pull_review_comment_add", map[string]any{"repo": "acme/tools", "number": 4, "review": 53, "path": "b.go", "line": 3, "body": "why\nthis?"}); acctest.Object(t, out["comment"], "comment")["body"] != "why\nthis?" {
		t.Errorf("added = %v", out)
	}
	holds(t, "a review sent already", suite.CallErr(t, "pull_review_comment_add", map[string]any{"repo": "acme/tools", "number": 4, "review": 51, "path": "b.go", "line": 3, "body": "x"}), "only a pending one takes more comments")
	holds(t, "no line", suite.CallErr(t, "pull_review_comment_add", map[string]any{"repo": "acme/tools", "number": 4, "review": 53, "path": "b.go", "body": "x"}), "line or old_line are required")

	if out := suite.Call(t, "pull_review_comment_delete", map[string]any{"repo": "acme/tools", "number": 4, "review": 51, "comment": 61}); changesOf(t, out) != "would delete the comment by carol on b.go line 3" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE "+reviewsCall+"/51/comments/61")
	if out := suite.Call(t, "pull_review_comment_delete", map[string]any{"repo": "acme/tools", "number": 4, "review": 51, "comment": 61, "confirm": true}); changesOf(t, out) != "deleted the comment by carol on b.go line 3" || out["comment"] != nil {
		t.Errorf("with confirm = %v", out)
	}
}

func TestPullReviewDismissAndDelete(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET "+reviewsCall+"/51", reviewJSON(51, "APPROVED"))
	fj.Answer("GET "+reviewsCall+"/52", reviewJSON(52, "COMMENT"))
	fj.Answer("GET "+reviewsCall+"/54", reviewJSON(54, "REQUEST_CHANGES", `"dismissed":true`))
	fj.Answer("POST "+reviewsCall+"/51/dismissals", reviewJSON(51, "APPROVED", `"dismissed":true`))
	fj.Answer("POST "+reviewsCall+"/54/undismissals", reviewJSON(54, "REQUEST_CHANGES"))
	fj.AnswerNothing("DELETE " + reviewsCall + "/51")
	suite := session(t, fj, everything)

	if out := suite.Call(t, "pull_review_dismiss", map[string]any{"repo": "acme/tools", "number": 4, "review": 51, "message": "stale", "dry_run": true}); changesOf(t, out) != "would set aside the review by carol" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST "+reviewsCall+"/51/dismissals")
	if out := suite.Call(t, "pull_review_dismiss", map[string]any{"repo": "acme/tools", "number": 4, "review": 51, "message": "stale", "priors": true}); !acctest.BoolOf(acctest.Object(t, out["review"], "review")["dismissed"]) {
		t.Errorf("set aside = %v", out)
	}
	if sent := body(t, fj.Last("POST "+reviewsCall+"/51/dismissals")); sent["message"] != "stale" || !acctest.BoolOf(sent["priors"]) {
		t.Errorf("sent %v", sent)
	}
	if out := suite.Call(t, "pull_review_dismiss", map[string]any{"repo": "acme/tools", "number": 4, "review": 54, "dismissed": false}); changesOf(t, out) != "let the review by carol count again" {
		t.Errorf("let count again = %v", out)
	}
	if out := suite.Call(t, "pull_review_dismiss", map[string]any{"repo": "acme/tools", "number": 4, "review": 54}); out["note"] != "nothing to do: it is that way already" {
		t.Errorf("as it is = %v", out)
	}
	holds(t, "a comment counts for nothing", suite.CallErr(t, "pull_review_dismiss", map[string]any{"repo": "acme/tools", "number": 4, "review": 52}), "review 52 is a comment", "nothing to set aside")

	if out := suite.Call(t, "pull_review_delete", map[string]any{"repo": "acme/tools", "number": 4, "review": 51}); changesOf(t, out) != "would delete the approved review by carol, with its 1 comment" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE "+reviewsCall+"/51")
	if out := suite.Call(t, "pull_review_delete", map[string]any{"repo": "acme/tools", "number": 4, "review": 51, "confirm": true}); !strings.HasPrefix(changesOf(t, out), "deleted the approved review") || out["review"] != nil {
		t.Errorf("with confirm = %v", out)
	}
}
