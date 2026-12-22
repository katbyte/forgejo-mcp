package tools

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/katbyte/forgejo-mcp/sdk/forgejotest"
	"github.com/katbyte/go-kt/mcp/acctest"
)

// body is the JSON a request was sent with.
func body(t *testing.T, req forgejotest.Request) map[string]any {
	t.Helper()

	var out map[string]any
	if err := json.Unmarshal([]byte(req.Body), &out); err != nil {
		t.Fatalf("%s %s was sent %q, which is no JSON object: %v", req.Method, req.Path, req.Body, err)
	}

	return out
}

func TestRepoCreate(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.Answer(acmeCall, acmeJSON)
	fj.NotFound("GET /orgs/bob", "")
	for _, full := range []string{"alice/notes", "acme/kit", "bob/kit"} {
		fj.Answer("GET /repos/"+full, repoJSON(full, 9))
	}
	fj.AnswerMade("POST /user/repos", repoJSON("alice/notes", 9))
	fj.AnswerMade("POST /orgs/acme/repos", repoJSON("acme/kit", 9))
	fj.AnswerMade("POST /admin/users/bob/repos", repoJSON("bob/kit", 9))
	suite := session(t, fj, everything)

	// a dry run says what it would make and makes nothing
	out := suite.Call(t, "repo_create", map[string]any{"name": "notes", "dry_run": true})
	if changesOf(t, out) != "would make alice/notes" || !acctest.BoolOf(out["dry_run"]) {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /user/repos")

	// the token's user's own, with a first commit, read back
	out = suite.Call(t, "repo_create", map[string]any{"name": "notes", "init": true, "license": "MIT", "gitignores": "Go", "private": true})
	if changesOf(t, out) != "made alice/notes" || acctest.Object(t, out["repo"], "repo")["repo"] != "alice/notes" {
		t.Errorf("made = %v", out)
	}
	sent := body(t, fj.Last("POST /user/repos"))
	if sent["name"] != "notes" || !acctest.BoolOf(sent["auto_init"]) || sent["license"] != "MIT" || sent["gitignores"] != "Go" || !acctest.BoolOf(sent["private"]) {
		t.Errorf("sent %v", sent)
	}

	// an organization's goes to it, and another user's through the administrator's call
	suite.Call(t, "repo_create", map[string]any{"name": "kit", "owner": "acme"})
	suite.Call(t, "repo_create", map[string]any{"name": "kit", "owner": "bob"})
	if len(fj.Requests("POST /orgs/acme/repos")) != 1 || len(fj.Requests("POST /admin/users/bob/repos")) != 1 {
		t.Errorf("the calls made = %v", fj.Calls())
	}

	holds(t, "no name", suite.CallErr(t, "repo_create", map[string]any{"name": " "}), "name is required")
	fj.Fail("POST /user/repos", 409, "The repository with the same name already exists.")
	holds(t, "a name in use", suite.CallErr(t, "repo_create", map[string]any{"name": "notes"}), "alice/notes was not made", "same name already exists")
}

func TestRepoGenerate(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerMade("POST /repos/acme/tools/generate", repoJSON("alice/copy", 10))
	fj.Answer("GET /repos/alice/copy", repoJSON("alice/copy", 10))
	suite := session(t, fj, everything)

	if out := suite.Call(t, "repo_generate", map[string]any{"template": "acme/tools", "name": "copy", "dry_run": true}); changesOf(t, out) != "would make alice/copy from acme/tools" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /repos/acme/tools/generate")

	out := suite.Call(t, "repo_generate", map[string]any{"template": 7, "name": "copy", "content": true, "labels": true})
	if changesOf(t, out) != "made alice/copy from acme/tools" {
		t.Errorf("made = %v", out)
	}
	sent := body(t, fj.Last("POST /repos/acme/tools/generate"))
	if sent["owner"] != "alice" || !acctest.BoolOf(sent["git_content"]) || !acctest.BoolOf(sent["labels"]) || !acctest.IsBool(sent["webhooks"], false) {
		t.Errorf("sent %v", sent)
	}
	holds(t, "no template", suite.CallErr(t, "repo_generate", map[string]any{"name": "copy"}), "template")
}

func TestRepoMigrate(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.AnswerMade("POST /repos/migrate", repoJSON("alice/up", 11, `"mirror":true`))
	fj.Answer("GET /repos/alice/up", repoJSON("alice/up", 11, `"mirror":true,"original_url":"https://code.example.com/up.git"`))
	suite := session(t, fj, everything)

	if out := suite.Call(t, "repo_migrate", map[string]any{"from": "https://code.example.com/up.git", "name": "up", "mirror": true, "dry_run": true}); !strings.HasPrefix(changesOf(t, out), "would make alice/up a") {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /repos/migrate")

	secret := "a-password-for-the-other-side"
	if raw, _ := json.Marshal(suite.Call(t, "repo_migrate", map[string]any{"from": "https://code.example.com/up.git", "name": "up", "mirror": true, "mirror_interval": "8h0m0s", "username": "me", "password": secret, "service": "gitea", "issues": true})); strings.Contains(string(raw), secret) {
		t.Errorf("the password was answered: %s", raw)
	}
	sent := body(t, fj.Last("POST /repos/migrate"))
	if sent["clone_addr"] != "https://code.example.com/up.git" || !acctest.BoolOf(sent["mirror"]) || sent["auth_password"] != secret || sent["service"] != "gitea" || !acctest.BoolOf(sent["issues"]) {
		t.Errorf("sent %v", sent)
	}
	holds(t, "no address", suite.CallErr(t, "repo_migrate", map[string]any{"from": " ", "name": "up"}), "from is required")
}

func TestRepoFork(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /orgs/acme", acmeJSON)
	fj.AnswerAccepted("POST /repos/acme/tools/forks", repoJSON("alice/tools-fork", 12, `"fork":true`))
	fj.Answer("GET /repos/alice/tools-fork", repoJSON("alice/tools-fork", 12, `"fork":true,"parent":{"full_name":"acme/tools"}`))
	suite := session(t, fj, everything)

	if out := suite.Call(t, "repo_fork", map[string]any{"repo": "acme/tools", "name": "tools-fork", "dry_run": true}); changesOf(t, out) != "would fork acme/tools as alice/tools-fork" {
		t.Errorf("a dry run = %v", out)
	}
	out := suite.Call(t, "repo_fork", map[string]any{"repo": "acme/tools", "name": "tools-fork"})
	if changesOf(t, out) != "forked acme/tools as alice/tools-fork" || acctest.Object(t, out["repo"], "repo")["parent"] != "acme/tools" {
		t.Errorf("forked = %v", out)
	}
	if sent := body(t, fj.Last("POST /repos/acme/tools/forks")); sent["name"] != "tools-fork" {
		t.Errorf("sent %v", sent)
	}
}

func TestRepoEdit(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.Answer("GET /repos/acme/tools", repoJSON("acme/tools", 7, `"private":true,"description":"old"`))
	fj.Answer("PATCH /repos/acme/tools", repoJSON("acme/tools", 7))
	suite := session(t, fj, everything)

	// what is that way already is said and not sent
	out := suite.Call(t, "repo_edit", map[string]any{"repo": "acme/tools", "description": "old"})
	if out["note"] != "nothing to do: it is that way already" {
		t.Errorf("no change = %v", out)
	}
	none(t, fj, "PATCH /repos/acme/tools")

	// going public waits for confirm, and says why
	out = suite.Call(t, "repo_edit", map[string]any{"repo": "acme/tools", "private": false, "description": "new"})
	holds(t, "going public without confirm", acctest.Str(out["note"]), "cannot be taken back", "confirm")
	none(t, fj, "PATCH /repos/acme/tools")

	fj.Then("PATCH /repos/acme/tools", func(forgejotest.Request) {
		fj.Answer("GET /repos/acme/tools", repoJSON("acme/tools", 7, `"private":false,"description":"new"`))
	})
	out = suite.Call(t, "repo_edit", map[string]any{"repo": "acme/tools", "private": false, "description": "new", "confirm": true})
	if acctest.Object(t, out["repo"], "repo")["description"] != "new" || len(acctest.Strs(t, out["changes"], "changes")) != 2 {
		t.Errorf("made public = %v", out)
	}
	if sent := body(t, fj.Last("PATCH /repos/acme/tools")); !acctest.IsBool(sent["private"], false) || sent["description"] != "new" {
		t.Errorf("sent %v", sent)
	}

	holds(t, "nothing given", suite.CallErr(t, "repo_edit", map[string]any{"repo": "acme/tools"}), "nothing to change")
}

func TestRepoDelete(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.Answer("GET /repos/acme/tools", repoJSON("acme/tools", 7, `"size":2048,"open_issues_count":3,"open_pr_counter":1,"release_counter":2,"has_wiki_contents":true,"forks_count":4`))
	fj.AnswerNothing("DELETE /repos/acme/tools")
	suite := session(t, fj, everything)

	out := suite.Call(t, "repo_delete", map[string]any{"repo": "acme/tools"})
	holds(t, "what would go", strings.Join(acctest.Strs(t, out["would_go"], "would_go"), "; "), "2048 KB", "3 issues and 1 pull request", "2 releases", "its wiki", "4 forks")
	if !acctest.IsBool(out["deleted"], false) || !strings.Contains(acctest.Str(out["note"]), "confirm") {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /repos/acme/tools")

	fj.Then("DELETE /repos/acme/tools", func(forgejotest.Request) { fj.NotFound("GET /repos/acme/tools", "") })
	if out := suite.Call(t, "repo_delete", map[string]any{"repo": "acme/tools", "confirm": true}); !acctest.BoolOf(out["deleted"]) {
		t.Errorf("with confirm = %v", out)
	}
}

func TestRepoTransfer(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerAccepted("POST /repos/acme/tools/transfer", repoJSON("acme/tools", 7))
	fj.NotFound("GET /repos/bob/tools", "")
	suite := session(t, fj, everything)

	out := suite.Call(t, "repo_transfer", map[string]any{"repo": "acme/tools", "to": "bob"})
	if changesOf(t, out) != "would give acme/tools to bob" || !acctest.BoolOf(out["dry_run"]) {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "POST /repos/acme/tools/transfer")

	// bob has to accept it, so it stays where it was with the transfer waiting
	fj.Then("POST /repos/acme/tools/transfer", func(forgejotest.Request) {
		fj.Answer("GET /repos/acme/tools", repoJSON("acme/tools", 7, `"repo_transfer":{"recipient":{"login":"bob"}}`))
	})
	out = suite.Call(t, "repo_transfer", map[string]any{"repo": "acme/tools", "to": "bob", "teams": []int{4}, "confirm": true})
	if changesOf(t, out) != "offered acme/tools to bob" || !strings.Contains(acctest.Str(out["note"]), "bob has to accept it") {
		t.Errorf("offered = %v", out)
	}
	if sent := body(t, fj.Last("POST /repos/acme/tools/transfer")); sent["new_owner"] != "bob" {
		t.Errorf("sent %v", sent)
	}
}

func TestRepoTransferAnswers(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.Answer("GET /repos/acme/tools", repoJSON("acme/tools", 7, `"repo_transfer":{"recipient":{"login":"bob"}}`))
	fj.Answer("GET /repos/bob/tools", repoJSON("bob/tools", 7))
	fj.AnswerAccepted("POST /repos/acme/tools/transfer/accept", repoJSON("bob/tools", 7))
	fj.Answer("POST /repos/acme/tools/transfer/reject", repoJSON("acme/tools", 7))
	fj.Answer("GET /repos/acme/alone", repoJSON("acme/alone", 8))
	suite := session(t, fj, everything)

	if out := suite.Call(t, "repo_transfer_accept", map[string]any{"repo": "acme/tools", "dry_run": true}); changesOf(t, out) != "would have accepted acme/tools for bob" {
		t.Errorf("a dry run = %v", out)
	}
	if out := suite.Call(t, "repo_transfer_accept", map[string]any{"repo": "acme/tools"}); changesOf(t, out) != "accepted acme/tools for bob" || acctest.Object(t, out["repo"], "repo")["repo"] != "bob/tools" {
		t.Errorf("accepted = %v", out)
	}
	if out := suite.Call(t, "repo_transfer_reject", map[string]any{"repo": "acme/tools"}); changesOf(t, out) != "turned down acme/tools for bob" {
		t.Errorf("turned down = %v", out)
	}
	holds(t, "no transfer", suite.CallErr(t, "repo_transfer_reject", map[string]any{"repo": "acme/alone"}), "not being given to anyone")
}

func TestRepoTopicsSet(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/topics", `{"topics":["go","cli"]}`)
	fj.AnswerNothing("PUT /repos/acme/tools/topics/mcp")
	fj.AnswerNothing("DELETE /repos/acme/tools/topics/cli")
	fj.AnswerNothing("PUT /repos/acme/tools/topics")
	suite := session(t, fj, everything)

	// one there already is not added again, and one not there is not taken away
	out := suite.Call(t, "repo_topics_set", map[string]any{"repo": "acme/tools", "add_topics": []string{"mcp", "Go"}, "remove_topics": []string{"cli", "rust"}, "dry_run": true})
	if changesOf(t, out) != "would add the topic mcp; would take away the topic cli" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "PUT /repos/acme/tools/topics/mcp", "DELETE /repos/acme/tools/topics/cli")

	fj.Then("DELETE /repos/acme/tools/topics/cli", func(forgejotest.Request) {
		fj.Answer("GET /repos/acme/tools/topics", `{"topics":["go","mcp"]}`)
	})
	out = suite.Call(t, "repo_topics_set", map[string]any{"repo": "acme/tools", "add_topics": []string{"mcp"}, "remove_topics": []string{"cli"}})
	if strings.Join(acctest.Strs(t, out["topics"], "topics"), ",") != "go,mcp" {
		t.Errorf("read back = %v", out)
	}

	// the whole list in place of what is there
	suite.Call(t, "repo_topics_set", map[string]any{"repo": "acme/tools", "topics": []string{"one"}})
	if sent := body(t, fj.Last("PUT /repos/acme/tools/topics")); strings.Join(acctest.Strs(t, sent["topics"], "topics"), ",") != "one" {
		t.Errorf("sent %v", sent)
	}
	holds(t, "nothing given", suite.CallErr(t, "repo_topics_set", map[string]any{"repo": "acme/tools"}), "nothing to change")
}

func TestRepoAvatar(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerNothing("POST /repos/acme/tools/avatar")
	fj.AnswerNothing("DELETE /repos/acme/tools/avatar")
	suite := session(t, fj, everything)
	logo := picture(t)

	if out := suite.Call(t, "repo_avatar_set", map[string]any{"repo": "acme/tools", "from": logo, "dry_run": true}); !strings.HasPrefix(changesOf(t, out), "would give acme/tools the picture") {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /repos/acme/tools/avatar")
	suite.Call(t, "repo_avatar_set", map[string]any{"repo": "acme/tools", "from": logo})
	if sent := body(t, fj.Last("POST /repos/acme/tools/avatar")); acctest.Str(sent["image"]) == "" {
		t.Errorf("sent %v", sent)
	}
	holds(t, "a relative path", suite.CallErr(t, "repo_avatar_set", map[string]any{"repo": "acme/tools", "from": "logo.png"}), "full path")
	holds(t, "not a picture", suite.CallErr(t, "repo_avatar_set", map[string]any{"repo": "acme/tools", "from": notPicture(t)}), "no PNG, JPEG, GIF or WebP")

	if out := suite.Call(t, "repo_avatar_delete", map[string]any{"repo": "acme/tools"}); !acctest.BoolOf(out["dry_run"]) {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /repos/acme/tools/avatar")
	if out := suite.Call(t, "repo_avatar_delete", map[string]any{"repo": "acme/tools", "confirm": true}); changesOf(t, out) != "took away the picture of acme/tools" {
		t.Errorf("with confirm = %v", out)
	}
}
