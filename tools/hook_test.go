package tools

import (
	"net/http"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
)

// hookJSON is a webhook, with what else is given; a field given again in more wins.
func hookJSON(id, kind, address string, more ...string) string {
	extra := ""
	if len(more) > 0 {
		extra = "," + strings.Join(more, ",")
	}

	return `{"id":` + id + `,"type":"` + kind + `","url":"` + address + `","content_type":"json","events":["push"],"active":true,"updated_at":"2026-12-01T00:00:00Z"` + extra + `}`
}

var (
	ciHook    = hookJSON("91", "forgejo", "https://ci.example.com/hook?token=abc")
	slackHook = hookJSON("92", "slack", "https://hooks.slack.com/services/T0/B0/secret", `"metadata":{"channel":"#ci","username":"bot"}`)
)

func TestHookEventsAndAddress(t *testing.T) {
	t.Parallel()

	send, reported, err := hookEventsOf([]string{" Issues", "push"})
	if err != nil || strings.Join(send, ",") != "issues,push" || strings.Join(reported, ",") != "issue_assign,issue_comment,issue_label,issue_milestone,issues,push" {
		t.Errorf("issues takes in all that happens to one: sent %v, reported %v, %v", send, reported, err)
	}
	if _, _, err := hookEventsOf([]string{"merge"}); err == nil || !strings.Contains(err.Error(), `no hook is set off by "merge"`) {
		t.Errorf("an unknown event = %v", err)
	}

	for raw, want := range map[string]string{ //nolint:gosec // G101: made-up keys, to see they are not shown
		"https://ci.example.com/hook?token=abc":         "https://ci.example.com/hook?…",
		"https://ci.example.com/hook":                   "https://ci.example.com/hook",
		"https://hooks.slack.com/services/T0/B0/secret": "https://hooks.slack.com/…",
		"not an address":                                "(not shown: not an address)",
	} {
		kind := "forgejo"
		if strings.Contains(raw, "slack") {
			kind = "slack"
		}
		if got := hookURL(kind, raw); got != want {
			t.Errorf("hookURL(%q) = %q, wants %q", raw, got, want)
		}
	}
}

func TestHookList(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerList("GET /repos/acme/tools/hooks", list(hookJSON("91", "forgejo", "https://ci.example.com/hook?token=abc", `"events":["push","create"],"authorization_header":"Bearer x"`), slackHook), 2)
	fj.Answer("GET /repos/acme/tools/hooks/91", ciHook)
	fj.NotFound("GET /repos/acme/tools/hooks/99", "")
	fj.AnswerList("GET /orgs/acme/hooks", list(), 0)
	fj.AnswerList("GET /user/hooks", list(ciHook), 1)
	fj.AnswerList("GET /admin/hooks", list(), 0)
	suite := session(t, fj, Options{})

	rows := acctest.Rows(t, suite.Call(t, "hook_list", map[string]any{"repo": "acme/tools"})["hooks"], "hooks")
	if len(rows) != 2 || rows[0]["url"] != "https://ci.example.com/hook?…" || strings.Join(acctest.Strs(t, rows[0]["events"], "events"), ",") != "create,push" || !acctest.BoolOf(rows[0]["authorization"]) {
		t.Errorf("keys are not shown; the hooks = %v", rows)
	}
	if rows[1]["url"] != "https://hooks.slack.com/…" || acctest.Object(t, rows[1]["settings"], "settings")["channel"] != "#ci" {
		t.Errorf("a slack hook's address is its key = %v", rows[1])
	}

	if got := names(t, suite.Call(t, "hook_list", map[string]any{"repo": "acme/tools", "id": 91}), "hooks", "type"); strings.Join(got, ",") != "forgejo" {
		t.Errorf("one = %v", got)
	}
	if got := names(t, suite.Call(t, "hook_list", map[string]any{"mine": true}), "hooks", "type"); len(got) != 1 {
		t.Errorf("the token's user's = %v", got)
	}
	suite.Call(t, "hook_list", map[string]any{"org": "acme"})
	if out := suite.Call(t, "hook_list", map[string]any{"instance": true}); !strings.HasPrefix(acctest.Str(out["note"]), "only system hooks are listed") {
		t.Errorf("the instance's = %v", out)
	}

	holds(t, "no such hook", suite.CallErr(t, "hook_list", map[string]any{"repo": "acme/tools", "id": 99}), "there is no hook 99 among the hooks of acme/tools", "hook_list")
	holds(t, "two places", suite.CallErr(t, "hook_list", map[string]any{"org": "acme", "mine": true}), "give one of repo, org, mine or instance")
	holds(t, "no place", suite.CallErr(t, "hook_list", nil), "give one of repo, org, mine or instance")
}

func TestHookCreate(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerMade("POST /repos/acme/tools/hooks", hookJSON("93", "forgejo", "https://ci.example.com/hook?token=abc", `"events":["issues","issue_assign","issue_comment","issue_label","issue_milestone","push"],"branch_filter":"main"`))
	fj.AnswerMade("POST /orgs/acme/hooks", hookJSON("94", "forgejo", "https://ci.example.com/hook"))
	fj.AnswerMade("POST /admin/hooks", hookJSON("95", "forgejo", "https://ci.example.com/hook"))
	suite := session(t, fj, everything)

	if out := suite.Call(t, "hook_create", map[string]any{"repo": "acme/tools", "url": "https://ci.example.com/hook?token=abc", "events": []string{"push", "issues"}, "branches": "main", "active": false, "dry_run": true}); changesOf(t, out) != "would make a forgejo hook posting to https://ci.example.com/hook?… on push, issues, for pushes to main, turned off" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /repos/acme/tools/hooks")

	out := suite.Call(t, "hook_create", map[string]any{"repo": "acme/tools", "url": "https://ci.example.com/hook?token=abc", "events": []string{"push", "issues"}, "branches": "main", "secret": "s3", "authorization": "Bearer t"})
	if !acctest.BoolOf(acctest.Object(t, out["hook"], "hook")["active"]) || out["note"] != nil {
		t.Errorf("made = %v", out)
	}
	sent := body(t, fj.Last("POST /repos/acme/tools/hooks"))
	config := acctest.Object(t, sent["config"], "config")
	if sent["type"] != "forgejo" || config["url"] != "https://ci.example.com/hook?token=abc" || config["content_type"] != "json" || config["secret"] != "s3" || !acctest.BoolOf(sent["active"]) || sent["authorization_header"] != "Bearer t" || sent["branch_filter"] != "main" {
		t.Errorf("sent %v", sent)
	}

	if out := suite.Call(t, "hook_create", map[string]any{"org": "acme", "url": "https://ci.example.com/hook", "events": []string{"push", "release"}}); out["note"] != "Forgejo keeps it for push, not all that was asked" {
		t.Errorf("what Forgejo kept is said = %v", out)
	}
	if out := suite.Call(t, "hook_create", map[string]any{"instance": true, "url": "https://ci.example.com/hook"}); !strings.HasPrefix(acctest.Str(out["note"]), "it is a default hook") || !strings.HasSuffix(acctest.Str(out["note"]), "its id, 95") {
		t.Errorf("an instance's = %v", out)
	}

	holds(t, "no web address", suite.CallErr(t, "hook_create", map[string]any{"repo": "acme/tools", "url": "ftp://example.com"}), "it is an http or https address")
	holds(t, "an unknown content type", suite.CallErr(t, "hook_create", map[string]any{"repo": "acme/tools", "url": "https://example.com", "content_type": "xml"}), "json or form")
	holds(t, "an unknown method", suite.CallErr(t, "hook_create", map[string]any{"repo": "acme/tools", "url": "https://example.com", "method": "put"}), "post or get")
	holds(t, "a setting with a field of its own", suite.CallErr(t, "hook_create", map[string]any{"repo": "acme/tools", "url": "https://example.com", "settings": map[string]string{"secret": "x"}}), "settings holds secret")
	holds(t, "an unknown event", suite.CallErr(t, "hook_create", map[string]any{"repo": "acme/tools", "url": "https://example.com", "events": []string{"merge"}}), "no hook is set off by")
}

func TestHookEdit(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/hooks/91", ciHook)
	fj.Answer("GET /repos/acme/tools/hooks/92", slackHook)
	fj.Answer("PATCH /repos/acme/tools/hooks/91", hookJSON("91", "forgejo", "https://ci2.example.com/hook", `"active":false`))
	fj.Answer("PATCH /repos/acme/tools/hooks/92", slackHook)
	suite := session(t, fj, everything)

	out := suite.Call(t, "hook_edit", map[string]any{"repo": "acme/tools", "id": 91, "url": "https://ci2.example.com/hook", "content_type": "form", "secret": "s", "events": []string{"push", "release"}, "branches": "main", "authorization": "Bearer t", "active": false, "dry_run": true})
	want := []string{
		"would point it at https://ci2.example.com/hook", `would change the content type from "json" to "form"`, "would replace the secret", "would set it off on push, release, which was push",
		`would set the branch pattern to "main"`, "would replace the Authorization header", "would turn it off",
	}
	if got := strings.Join(acctest.Strs(t, out["changes"], "changes"), "; "); got != strings.Join(want, "; ") {
		t.Errorf("a dry run = %q", got)
	}
	none(t, fj, "PATCH /repos/acme/tools/hooks/91")

	out = suite.Call(t, "hook_edit", map[string]any{"repo": "acme/tools", "id": 91, "url": "https://ci2.example.com/hook", "active": false})
	if !acctest.IsBool(acctest.Object(t, out["hook"], "hook")["active"], false) {
		t.Errorf("changed = %v", out)
	}
	if sent := body(t, fj.Last("PATCH /repos/acme/tools/hooks/91")); acctest.Object(t, sent["config"], "config")["url"] != "https://ci2.example.com/hook" || !acctest.IsBool(sent["active"], false) || sent["events"] != nil {
		t.Errorf("sent %v", sent)
	}

	// a chat setting given is merged with those it has, as Forgejo takes the settings sent as all of them
	if out := suite.Call(t, "hook_edit", map[string]any{"repo": "acme/tools", "id": 92, "settings": map[string]string{"channel": "#ops", "username": "bot"}}); changesOf(t, out) != `set channel to "#ops"` {
		t.Errorf("a setting = %v", out)
	}
	if config := acctest.Object(t, body(t, fj.Last("PATCH /repos/acme/tools/hooks/92"))["config"], "config"); config["channel"] != "#ops" || config["username"] != "bot" {
		t.Errorf("sent %v", config)
	}

	if out := suite.Call(t, "hook_edit", map[string]any{"repo": "acme/tools", "id": 91, "content_type": "JSON", "events": []string{"push"}}); out["note"] != "nothing to do: it is that way already" {
		t.Errorf("as it is = %v", out)
	}
	holds(t, "an empty header", suite.CallErr(t, "hook_edit", map[string]any{"repo": "acme/tools", "id": 91, "authorization": ""}), "can be replaced but not taken away")
	holds(t, "no events", suite.CallErr(t, "hook_edit", map[string]any{"repo": "acme/tools", "id": 91, "events": []string{}}), "events is empty")
	holds(t, "nothing given", suite.CallErr(t, "hook_edit", map[string]any{"repo": "acme/tools", "id": 91}), "nothing to change")
}

func TestHookDeleteAndTest(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/hooks/91", hookJSON("91", "forgejo", "https://ci.example.com/hook"))
	fj.AnswerNothing("DELETE /repos/acme/tools/hooks/91")
	fj.AnswerNothing("POST /repos/acme/tools/hooks/91/tests")
	fj.FailWhen("POST /repos/acme/tools/hooks/91/tests", "ref", "nope", http.StatusNotFound, "")
	suite := session(t, fj, everything)

	if out := suite.Call(t, "hook_delete", map[string]any{"repo": "acme/tools", "id": 91}); changesOf(t, out) != "would delete the forgejo hook posting to https://ci.example.com/hook" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /repos/acme/tools/hooks/91")
	if out := suite.Call(t, "hook_delete", map[string]any{"repo": "acme/tools", "id": 91, "confirm": true}); !strings.HasPrefix(changesOf(t, out), "deleted the forgejo hook") || out["hook"] != nil {
		t.Errorf("with confirm = %v", out)
	}

	if out := suite.Call(t, "hook_test", map[string]any{"repo": "acme/tools", "id": 91, "dry_run": true}); changesOf(t, out) != "would send the forgejo hook a test push of the default branch, to https://ci.example.com/hook" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /repos/acme/tools/hooks/91/tests")
	if out := suite.Call(t, "hook_test", map[string]any{"repo": "acme/tools", "id": 91, "ref": "v1.0"}); !strings.Contains(acctest.Str(out["note"]), "recent deliveries") {
		t.Errorf("sent = %v", out)
	}
	if q := fj.Last("POST /repos/acme/tools/hooks/91/tests").Query; q.Get("ref") != "v1.0" {
		t.Errorf("asked %v", q)
	}
	holds(t, "no such ref", suite.CallErr(t, "hook_test", map[string]any{"repo": "acme/tools", "id": 91, "ref": "nope"}), "acme/tools has no branch, tag or commit nope")
}

func TestGitHooks(t *testing.T) {
	t.Parallel()

	script := "#!/bin/sh\necho hi\n"
	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/hooks/git", `[{"name":"pre-receive","is_active":false},{"name":"update","is_active":false},{"name":"post-receive","is_active":true,"content":"#!/bin/sh\necho hi\n"}]`)
	fj.Answer("GET /repos/acme/tools/hooks/git/pre-receive", `{"name":"pre-receive","is_active":false,"content":""}`)
	fj.Answer("GET /repos/acme/tools/hooks/git/post-receive", `{"name":"post-receive","is_active":true,"content":"#!/bin/sh\necho hi\n"}`)
	fj.Fail("GET /repos/acme/tools/hooks/git/update", http.StatusForbidden, "must be allowed to edit Git hooks")
	fj.Answer("PATCH /repos/acme/tools/hooks/git/pre-receive", `{"name":"pre-receive","is_active":true}`)
	fj.AnswerNothing("DELETE /repos/acme/tools/hooks/git/post-receive")
	suite := session(t, fj, everything)

	rows := acctest.Rows(t, suite.Call(t, "hook_git_list", map[string]any{"repo": "acme/tools"})["hooks"], "hooks")
	if len(rows) != 3 || !acctest.BoolOf(rows[2]["active"]) || rows[2]["content"] != nil {
		t.Errorf("the scripts = %v", rows)
	}
	if rows := acctest.Rows(t, suite.Call(t, "hook_git_list", map[string]any{"repo": "acme/tools", "hook": "Post-Receive"})["hooks"], "hooks"); rows[0]["content"] != script {
		t.Errorf("one keeps its lines = %v", rows)
	}

	if out := suite.Call(t, "hook_git_set", map[string]any{"repo": "acme/tools", "hook": "pre-receive", "content": script, "dry_run": true}); changesOf(t, out) != "would set the pre-receive script of acme/tools, 18 bytes" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "PATCH /repos/acme/tools/hooks/git/pre-receive")
	if out := suite.Call(t, "hook_git_set", map[string]any{"repo": "acme/tools", "hook": "pre-receive", "content": script}); !acctest.BoolOf(acctest.Object(t, out["hook"], "hook")["active"]) {
		t.Errorf("set = %v", out)
	}
	if sent := body(t, fj.Last("PATCH /repos/acme/tools/hooks/git/pre-receive")); sent["content"] != script {
		t.Errorf("sent %v", sent)
	}
	if out := suite.Call(t, "hook_git_set", map[string]any{"repo": "acme/tools", "hook": "post-receive", "content": script}); out["note"] != "nothing to do: it is that way already" {
		t.Errorf("as it is = %v", out)
	}

	if out := suite.Call(t, "hook_git_delete", map[string]any{"repo": "acme/tools", "hook": "pre-receive"}); out["note"] != "nothing to do: it has no script" {
		t.Errorf("none to take away = %v", out)
	}
	if out := suite.Call(t, "hook_git_delete", map[string]any{"repo": "acme/tools", "hook": "post-receive"}); changesOf(t, out) != "would take away the post-receive script of acme/tools" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /repos/acme/tools/hooks/git/post-receive")
	if out := suite.Call(t, "hook_git_delete", map[string]any{"repo": "acme/tools", "hook": "post-receive", "confirm": true}); !strings.HasPrefix(changesOf(t, out), "took away the post-receive script") {
		t.Errorf("with confirm = %v", out)
	}

	holds(t, "not allowed", suite.CallErr(t, "hook_git_list", map[string]any{"repo": "acme/tools", "hook": "update"}), "does not let the token's user change git hooks")
	holds(t, "an unknown hook", suite.CallErr(t, "hook_git_set", map[string]any{"repo": "acme/tools", "hook": "post-commit", "content": script}), "pre-receive, update, post-receive")
	holds(t, "no script", suite.CallErr(t, "hook_git_set", map[string]any{"repo": "acme/tools", "hook": "update", "content": " "}), "hook_git_delete takes a script away")
}
