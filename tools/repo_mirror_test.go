package tools

import (
	"strings"
	"testing"

	"github.com/katbyte/forgejo-mcp/sdk/forgejotest"
	"github.com/katbyte/go-kt/mcp/acctest"
)

const pushMirrorJSON = `{"remote_name":"remote_mirror_x1","remote_address":"https://backup.example.com/tools.git","interval":"8h0m0s","sync_on_commit":true,"last_update":"2026-12-20T00:00:00Z","last_error":"","created":"2026-12-01T00:00:00Z"}`

// withMirror is withUser with acme/up, a pull mirror, and acme/tools, which is not one.
func withMirror(t *testing.T) *forgejotest.Server {
	t.Helper()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/up", repoJSON("acme/up", 11, `"mirror":true,"original_url":"https://code.example.com/up.git"`))

	return fj
}

func TestRepoMirrorSync(t *testing.T) {
	t.Parallel()

	fj := withMirror(t)
	fj.Answer("POST /repos/acme/up/mirror-sync", "")
	suite := session(t, fj, everything)

	if out := suite.Call(t, "repo_mirror_sync", map[string]any{"repo": "acme/up", "dry_run": true}); changesOf(t, out) != "would bring acme/up up to date from https://code.example.com/up.git" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /repos/acme/up/mirror-sync")
	if out := suite.Call(t, "repo_mirror_sync", map[string]any{"repo": "acme/up"}); !strings.HasPrefix(changesOf(t, out), "started bringing acme/up up to date") {
		t.Errorf("synced = %v", out)
	}
	holds(t, "no mirror", suite.CallErr(t, "repo_mirror_sync", map[string]any{"repo": "acme/tools"}), "acme/tools is no pull mirror")
}

func TestRepoConvert(t *testing.T) {
	t.Parallel()

	fj := withMirror(t)
	fj.Answer("POST /repos/acme/up/convert", repoJSON("acme/up", 11))
	suite := session(t, fj, everything)

	out := suite.Call(t, "repo_convert", map[string]any{"repo": "acme/up"})
	if changesOf(t, out) != "would stop acme/up mirroring https://code.example.com/up.git and make it an ordinary repository" || !strings.Contains(acctest.Str(out["note"]), "cannot be made a mirror again") {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "POST /repos/acme/up/convert")
	if out := suite.Call(t, "repo_convert", map[string]any{"repo": "acme/up", "confirm": true}); !strings.HasPrefix(changesOf(t, out), "stopped acme/up mirroring") {
		t.Errorf("with confirm = %v", out)
	}
	holds(t, "no mirror", suite.CallErr(t, "repo_convert", map[string]any{"repo": "acme/tools", "confirm": true}), "is no pull mirror")
}

func TestRepoPushMirrors(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerList("GET /repos/acme/tools/push_mirrors", list(pushMirrorJSON), 1)
	fj.Answer("GET /repos/acme/tools/push_mirrors/remote_mirror_x1", pushMirrorJSON)
	suite := session(t, fj, Options{})

	rows := acctest.Rows(t, suite.Call(t, "repo_push_mirrors", map[string]any{"repo": "acme/tools"})["mirrors"], "mirrors")
	if len(rows) != 1 || rows[0]["name"] != "remote_mirror_x1" || rows[0]["to"] != "https://backup.example.com/tools.git" || !acctest.BoolOf(rows[0]["on_push"]) {
		t.Errorf("the push mirrors = %v", rows)
	}
	if rows := acctest.Rows(t, suite.Call(t, "repo_push_mirrors", map[string]any{"repo": "acme/tools", "name": "remote_mirror_x1"})["mirrors"], "mirrors"); len(rows) != 1 {
		t.Errorf("one by name = %v", rows)
	}
}

func TestRepoPushMirrorAdd(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("POST /repos/acme/tools/push_mirrors", pushMirrorJSON)
	fj.Answer("GET /repos/acme/tools/push_mirrors/remote_mirror_x1", pushMirrorJSON)
	suite := session(t, fj, everything)

	if out := suite.Call(t, "repo_push_mirror_add", map[string]any{"repo": "acme/tools", "to": "https://backup.example.com/tools.git", "dry_run": true}); changesOf(t, out) != "would push acme/tools to https://backup.example.com/tools.git" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /repos/acme/tools/push_mirrors")

	secret := "a-token-for-the-backup"
	out := suite.Call(t, "repo_push_mirror_add", map[string]any{"repo": "acme/tools", "to": "https://backup.example.com/tools.git", "username": "me", "password": secret, "interval": "8h0m0s", "on_push": true, "branches": "main"})
	if acctest.Object(t, out["mirror"], "mirror")["name"] != "remote_mirror_x1" || out["note"] != nil {
		t.Errorf("read back = %v", out)
	}
	sent := body(t, fj.Last("POST /repos/acme/tools/push_mirrors"))
	if sent["remote_password"] != secret || !acctest.BoolOf(sent["sync_on_commit"]) || !acctest.IsBool(sent["use_ssh"], false) || sent["branch_filter"] != "main" {
		t.Errorf("sent %v", sent)
	}

	// over SSH the other end has to be told the key
	fj.Answer("GET /repos/acme/tools/push_mirrors/remote_mirror_x1", strings.Replace(pushMirrorJSON, `"created"`, `"public_key":"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIJQllc0lXLQnqZ+EFqv9tXAHOrbj8xrzNZGo2MvPZnV6","created"`, 1))
	if out := suite.Call(t, "repo_push_mirror_add", map[string]any{"repo": "acme/tools", "to": "git@backup.example.com:acme/tools.git", "ssh": true}); !strings.Contains(acctest.Str(out["note"]), "has to let in public_key") {
		t.Errorf("over SSH = %v", out)
	}

	// Forgejo's word for an address it will not push to is said plainly
	fj.Fail("POST /repos/acme/tools/push_mirrors", 401, "Permission denied")
	holds(t, "an address refused", suite.CallErr(t, "repo_push_mirror_add", map[string]any{"repo": "acme/tools", "to": "https://nowhere.invalid/x.git"}), "Forgejo will not push to an address it cannot look up", "ALLOW_LOCALNETWORKS")
}

func TestRepoPushMirrorDeleteAndSync(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/push_mirrors/remote_mirror_x1", pushMirrorJSON)
	fj.AnswerNothing("DELETE /repos/acme/tools/push_mirrors/remote_mirror_x1")
	fj.AnswerList("GET /repos/acme/tools/push_mirrors", list(pushMirrorJSON), 1)
	fj.Answer("POST /repos/acme/tools/push_mirrors-sync", "")
	suite := session(t, fj, everything)

	if out := suite.Call(t, "repo_push_mirror_delete", map[string]any{"repo": "acme/tools", "name": "remote_mirror_x1"}); changesOf(t, out) != "would stop pushing acme/tools to https://backup.example.com/tools.git" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /repos/acme/tools/push_mirrors/remote_mirror_x1")
	if out := suite.Call(t, "repo_push_mirror_delete", map[string]any{"repo": "acme/tools", "name": "remote_mirror_x1", "confirm": true}); !strings.HasPrefix(changesOf(t, out), "stopped pushing") {
		t.Errorf("with confirm = %v", out)
	}

	if out := suite.Call(t, "repo_push_mirror_sync", map[string]any{"repo": "acme/tools"}); changesOf(t, out) != "pushed acme/tools to its 1 push mirror" {
		t.Errorf("synced = %v", out)
	}

	// Forgejo says only that a push failed: the mirror holds what the other end said, once for each try
	failing := strings.Replace(pushMirrorJSON, `"last_error":""`, `"last_error":"push failed: fatal: unable to access: Could not connect to server\n - fatal: unable to access: Could not connect to server"`, 1)
	fj.AnswerList("GET /repos/acme/tools/push_mirrors", list(failing), 1)
	fj.Fail("POST /repos/acme/tools/push_mirrors-sync", 500, "error occurred when syncing push mirror remote_mirror_x1")
	if msg := suite.CallErr(t, "repo_push_mirror_sync", map[string]any{"repo": "acme/tools"}); msg != "repo_push_mirror_sync: acme/tools was not pushed to all its mirrors: the push to https://backup.example.com/tools.git failed: push failed: fatal: unable to access: Could not connect to server" {
		t.Errorf("a push that failed = %q", msg)
	}
	fj.AnswerList("GET /repos/acme/tools/push_mirrors", list(), 0)
	holds(t, "none to push to", suite.CallErr(t, "repo_push_mirror_sync", map[string]any{"repo": "acme/tools"}), "has no push mirrors")
}

func TestRepoForkSync(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/bob/tools", repoJSON("bob/tools", 12, `"fork":true,"parent":{"full_name":"acme/tools"}`))
	fj.Answer("GET /repos/bob/tools/sync_fork", `{"allowed":true,"commits_behind":3,"fork_commit":"aaa","base_commit":"bbb"}`)
	fj.Answer("GET /repos/bob/tools/sync_fork/dev", `{"allowed":false,"commits_behind":2,"fork_commit":"ccc","base_commit":"ddd"}`)
	fj.AnswerNothing("POST /repos/bob/tools/sync_fork")
	suite := session(t, fj, everything)

	out := suite.Call(t, "repo_fork_status", map[string]any{"repo": "bob/tools"})
	if out["branch"] != "main" || out["parent"] != "acme/tools" || acctest.Num(t, out["behind"], "behind") != 3 || !acctest.BoolOf(out["can_sync"]) {
		t.Errorf("how far behind = %v", out)
	}
	holds(t, "no fork", suite.CallErr(t, "repo_fork_status", map[string]any{"repo": "acme/tools"}), "acme/tools is no fork")

	if out := suite.Call(t, "repo_fork_sync", map[string]any{"repo": "bob/tools", "dry_run": true}); changesOf(t, out) != "would bring main of bob/tools up to date with acme/tools, which is 3 commits ahead" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /repos/bob/tools/sync_fork")

	fj.Then("POST /repos/bob/tools/sync_fork", func(forgejotest.Request) {
		fj.Answer("GET /repos/bob/tools/sync_fork", `{"allowed":false,"commits_behind":0,"fork_commit":"bbb","base_commit":"bbb"}`)
	})
	if out := suite.Call(t, "repo_fork_sync", map[string]any{"repo": "bob/tools"}); acctest.Num(t, out["behind"], "behind") != 0 || out["fork_commit"] != "bbb" {
		t.Errorf("read back = %v", out)
	}
	if out := suite.Call(t, "repo_fork_sync", map[string]any{"repo": "bob/tools"}); out["note"] != "it is up to date" {
		t.Errorf("up to date = %v", out)
	}
	holds(t, "commits of its own", suite.CallErr(t, "repo_fork_sync", map[string]any{"repo": "bob/tools", "branch": "dev"}), "cannot be brought up to date by fast-forward")
}
