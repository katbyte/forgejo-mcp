package tools

import (
	"strings"
	"testing"

	"github.com/katbyte/forgejo-mcp/sdk/forgejotest"
	"github.com/katbyte/go-kt/mcp/acctest"
)

func TestIssueLabels(t *testing.T) {
	t.Parallel()

	fj := withLabels(t)
	fj.Answer("GET /repos/acme/tools/issues/3/labels", list(bugLabelJSON))
	fj.Answer("POST /repos/acme/tools/issues/3/labels", list(bugLabelJSON, orgLabelJSON))
	fj.AnswerNothing("DELETE /repos/acme/tools/issues/3/labels/bug")
	fj.Answer("PUT /repos/acme/tools/issues/3/labels", list(orgLabelJSON))
	fj.AnswerNothing("DELETE /repos/acme/tools/issues/3/labels")
	suite := session(t, fj, everything)

	// what it has already is neither added nor sent, and what it has not is not taken off
	out := suite.Call(t, "issue_labels", map[string]any{"repo": "acme/tools", "number": 3, "add": []string{"BUG", "triage"}, "remove": []string{"bug", "nope"}, "dry_run": true})
	if got := strings.Join(acctest.Strs(t, out["changes"], "changes"), "; "); got != "would add the label triage; would take off the label bug" {
		t.Errorf("a dry run = %q", got)
	}
	none(t, fj, "POST /repos/acme/tools/issues/3/labels", "DELETE /repos/acme/tools/issues/3/labels/bug")

	fj.Then("DELETE /repos/acme/tools/issues/3/labels/bug", func(forgejotest.Request) {
		fj.Answer("GET /repos/acme/tools/issues/3/labels", list(orgLabelJSON))
	})
	out = suite.Call(t, "issue_labels", map[string]any{"repo": "acme/tools", "number": 3, "add": []string{"triage"}, "remove": []string{"bug"}})
	if strings.Join(acctest.Strs(t, out["labels"], "labels"), ",") != "triage" {
		t.Errorf("read back = %v", out)
	}
	if sent := body(t, fj.Last("POST /repos/acme/tools/issues/3/labels")); listOf(t, sent["labels"], "labels")[0] != float64(21) {
		t.Errorf("labels go by number, and sent %v", sent)
	}

	// all at once, and none at all
	suite.Call(t, "issue_labels", map[string]any{"repo": "acme/tools", "number": 3, "labels": []string{"bug"}})
	if sent := body(t, fj.Last("PUT /repos/acme/tools/issues/3/labels")); listOf(t, sent["labels"], "labels")[0] != float64(11) {
		t.Errorf("sent %v", sent)
	}
	suite.Call(t, "issue_labels", map[string]any{"repo": "acme/tools", "number": 3, "labels": []string{}})
	if len(fj.Requests("DELETE /repos/acme/tools/issues/3/labels")) != 1 {
		t.Errorf("an empty list takes them all off, and the calls were %v", fj.Calls())
	}

	if out := suite.Call(t, "issue_labels", map[string]any{"repo": "acme/tools", "number": 3, "add": []string{"triage"}}); out["note"] != "nothing to do: it has those labels already" {
		t.Errorf("as it is = %v", out)
	}
	holds(t, "both ways at once", suite.CallErr(t, "issue_labels", map[string]any{"repo": "acme/tools", "number": 3, "labels": []string{}, "add": []string{"bug"}}), "not both")
	holds(t, "nothing given", suite.CallErr(t, "issue_labels", map[string]any{"repo": "acme/tools", "number": 3}), "nothing to change")
}

func TestIssueDependencies(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerList("GET /repos/acme/tools/issues/3/dependencies", list(issueJSON(2, "first")), 1)
	fj.AnswerList("GET /repos/acme/tools/issues/3/blocks", list(), 0)
	fj.AnswerMade("POST /repos/acme/tools/issues/3/blocks", issueJSON(3, "broken"))
	fj.AnswerMade("DELETE /repos/acme/tools/issues/3/dependencies", issueJSON(3, "broken"))
	suite := session(t, fj, everything)

	out := suite.Call(t, "issue_dependencies", map[string]any{"repo": "acme/tools", "number": 3})
	if by := acctest.Rows(t, out["blocked_by"], "blocked_by"); len(by) != 1 || by[0]["issue"] != "acme/tools#2" || len(acctest.Rows(t, out["blocks"], "blocks")) != 0 {
		t.Errorf("the links = %v", out)
	}

	out = suite.Call(t, "issue_dependency_set", map[string]any{"repo": "acme/tools", "number": 3, "add_blocked_by": []any{2}, "remove_blocked_by": []any{"#2"}, "add_blocks": []any{"bob/kit#7"}, "dry_run": true})
	if got := strings.Join(acctest.Strs(t, out["changes"], "changes"), "; "); got != "would stop it waiting on acme/tools#2; would make it hold up bob/kit#7" {
		t.Errorf("a dry run = %q", got)
	}
	none(t, fj, "POST /repos/acme/tools/issues/3/blocks", "DELETE /repos/acme/tools/issues/3/dependencies")

	suite.Call(t, "issue_dependency_set", map[string]any{"repo": "acme/tools", "number": 3, "remove_blocked_by": []any{2}, "add_blocks": []any{"bob/kit#7"}})
	if sent := body(t, fj.Last("POST /repos/acme/tools/issues/3/blocks")); sent["owner"] != "bob" || sent["repo"] != "kit" || sent["index"] != float64(7) {
		t.Errorf("sent %v", sent)
	}
	if sent := body(t, fj.Last("DELETE /repos/acme/tools/issues/3/dependencies")); sent["owner"] != "acme" || sent["index"] != float64(2) {
		t.Errorf("sent %v", sent)
	}

	if out := suite.Call(t, "issue_dependency_set", map[string]any{"repo": "acme/tools", "number": 3, "add_blocked_by": []any{2}}); out["note"] != "nothing to do: it is that way already" {
		t.Errorf("as it is = %v", out)
	}
	holds(t, "no issue", suite.CallErr(t, "issue_dependency_set", map[string]any{"repo": "acme/tools", "number": 3, "add_blocks": []any{"acme#x"}}), "is no issue")
	holds(t, "nothing given", suite.CallErr(t, "issue_dependency_set", map[string]any{"repo": "acme/tools", "number": 3}), "nothing to change")
}

func TestIssuePinned(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/new_pin_allowed", `{"issues":true,"pull_requests":false}`)
	fj.Answer("GET /repos/acme/tools/issues/pinned", list(issueJSON(3, "broken", `"pin_order":1`)))
	fj.Answer("GET /repos/acme/tools/pulls/pinned", `[{"number":4,"title":"change","state":"open","head":{"ref":"work"},"base":{"ref":"main"}}]`)
	suite := session(t, fj, Options{})

	out := suite.Call(t, "issue_pinned", map[string]any{"repo": "acme/tools"})
	if got := names(t, out, "issues", "title"); strings.Join(got, ",") != "broken" || !acctest.BoolOf(out["more_issues_can_be_pinned"]) || !acctest.IsBool(out["more_pulls_can_be_pinned"], false) {
		t.Errorf("the pinned issues = %v", out)
	}
	if got := names(t, suite.Call(t, "issue_pinned", map[string]any{"repo": "acme/tools", "pulls": true}), "pulls", "title"); strings.Join(got, ",") != "change" {
		t.Errorf("the pinned pull requests = %v", got)
	}
}

func TestIssuePin(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/new_pin_allowed", `{"issues":true,"pull_requests":false}`)
	fj.Answer("GET /repos/acme/tools/issues/3", issueJSON(3, "broken"))
	fj.Answer("GET /repos/acme/tools/issues/4", issueJSON(4, "change", `"pull_request":{"merged":false}`))
	fj.AnswerNothing("POST /repos/acme/tools/issues/3/pin")
	fj.AnswerNothing("PATCH /repos/acme/tools/issues/3/pin/2")
	suite := session(t, fj, everything)

	if out := suite.Call(t, "issue_pin", map[string]any{"repo": "acme/tools", "number": 3, "pinned": true, "position": 2, "dry_run": true}); strings.Join(acctest.Strs(t, out["changes"], "changes"), "; ") != "would pin #3; would move #3 to place 2 among the pinned" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /repos/acme/tools/issues/3/pin")
	fj.Then("PATCH /repos/acme/tools/issues/3/pin/2", func(forgejotest.Request) {
		fj.Answer("GET /repos/acme/tools/issues/3", issueJSON(3, "broken", `"pin_order":2`))
	})
	if out := suite.Call(t, "issue_pin", map[string]any{"repo": "acme/tools", "number": 3, "pinned": true, "position": 2}); !acctest.BoolOf(out["pinned"]) || acctest.Num(t, out["position"], "position") != 2 {
		t.Errorf("pinned = %v", out)
	}

	holds(t, "no room for another", suite.CallErr(t, "issue_pin", map[string]any{"repo": "acme/tools", "number": 4, "pinned": true}), "as many pinned as it can")
	holds(t, "a place for one not pinned", suite.CallErr(t, "issue_pin", map[string]any{"repo": "acme/tools", "number": 4, "position": 1}), "#4 is not pinned")
	holds(t, "a place while unpinning", suite.CallErr(t, "issue_pin", map[string]any{"repo": "acme/tools", "number": 3, "pinned": false, "position": 1}), "it is being unpinned")
	holds(t, "nothing given", suite.CallErr(t, "issue_pin", map[string]any{"repo": "acme/tools", "number": 3}), "nothing to change")
}

func TestIssueSubscribers(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/issues/3/subscriptions/check", `{"subscribed":false,"ignored":false}`)
	fj.AnswerList("GET /repos/acme/tools/issues/3/subscriptions", list(bobJSON), 1)
	fj.AnswerMade("PUT /repos/acme/tools/issues/3/subscriptions/alice", "")
	fj.AnswerMade("DELETE /repos/acme/tools/issues/3/subscriptions/bob", "")
	suite := session(t, fj, everything)

	out := suite.Call(t, "issue_subscribers", map[string]any{"repo": "acme/tools", "number": 3})
	if !acctest.IsBool(out["subscribed"], false) || strings.Join(names(t, out, "subscribers", "login"), ",") != "bob" {
		t.Errorf("who follows it = %v", out)
	}
	if out := suite.Call(t, "issue_subscribe", map[string]any{"repo": "acme/tools", "number": 3}); out["user"] != "alice" || !acctest.IsBool(out["subscribed"], false) {
		t.Errorf("only asking = %v", out)
	}
	if out := suite.Call(t, "issue_subscribe", map[string]any{"repo": "acme/tools", "number": 3, "on": true}); !acctest.BoolOf(out["subscribed"]) || changesOf(t, out) != "subscribed alice to #3" {
		t.Errorf("subscribed = %v", out)
	}
	if out := suite.Call(t, "issue_subscribe", map[string]any{"repo": "acme/tools", "number": 3, "user": "bob", "on": false}); !acctest.IsBool(out["subscribed"], false) || changesOf(t, out) != "unsubscribed bob from #3" {
		t.Errorf("bob unsubscribed = %v", out)
	}
}

func TestIssueTemplatesAndAssignable(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/issue_templates", `[{"name":"Bug","about":"something broke","file_name":"bug.md","title":"[bug] ","labels":["bug"],"content":"What happened?\n\nSteps:\n"},{"name":"Form","file_name":"form.yaml","body":[{"type":"input","attributes":{"label":"Version"}},{"type":"markdown","attributes":{"value":"hi"}}]}]`)
	fj.Answer("GET /repos/acme/tools/issue_config", `{"blank_issues_enabled":false,"contact_links":[{"name":"Chat","url":"https://chat.example.com","about":"ask here"}]}`)
	fj.Answer("GET /repos/acme/tools/issue_config/validate", `{"valid":true,"message":""}`)
	fj.Answer("GET /repos/acme/tools/assignees", list(aliceJSON, bobJSON))
	suite := session(t, fj, Options{})

	out := suite.Call(t, "issue_templates", map[string]any{"repo": "acme/tools"})
	rows := acctest.Rows(t, out["templates"], "templates")
	if len(rows) != 2 || rows[0]["body"] != "What happened?\n\nSteps:\n" || strings.Join(acctest.Strs(t, rows[1]["fields"], "fields"), ",") != "Version" {
		t.Errorf("the templates = %v", rows)
	}
	if !acctest.IsBool(out["blank_issues"], false) || !acctest.BoolOf(out["config_valid"]) || acctest.Rows(t, out["contacts"], "contacts")[0]["url"] != "https://chat.example.com" {
		t.Errorf("the config = %v", out)
	}
	if got := names(t, suite.Call(t, "issue_assignable", map[string]any{"repo": "acme/tools"}), "users", "login"); strings.Join(got, ",") != "alice,bob" {
		t.Errorf("who can be assigned = %v", got)
	}
}
