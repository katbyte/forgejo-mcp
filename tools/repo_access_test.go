package tools

import (
	"strings"
	"testing"

	"github.com/katbyte/forgejo-mcp/sdk/forgejotest"
	"github.com/katbyte/go-kt/mcp/acctest"
)

const (
	devsJSON   = `{"id":4,"name":"devs","description":"the developers","permission":"none","units_map":{"repo.code":"write","repo.issues":"read"},"organization":{"name":"acme"},"can_create_org_repo":true}`
	ownersJSON = `{"id":1,"name":"Owners","permission":"owner","includes_all_repositories":true,"organization":{"name":"acme"}}`
	keyJSON    = `{"id":5,"key_id":9,"title":"ci","key":"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIJQllc0lXLQnqZ+EFqv9tXAHOrbj8xrzNZGo2MvPZnV6 ci@example.com","fingerprint":"SHA256:vFFUJ6HuBWJC7mA","read_only":true,"created_at":"2026-12-01T00:00:00Z"}`
)

func TestRepoCollaborators(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerList("GET /repos/acme/tools/collaborators", list(bobJSON), 1)
	fj.Answer("GET /repos/acme/tools/collaborators/bob/permission", `{"permission":"write","role_name":"write"}`)
	out := session(t, fj, Options{}).Call(t, "repo_collaborators", map[string]any{"repo": "acme/tools"})
	if rows := acctest.Rows(t, out["collaborators"], "collaborators"); len(rows) != 1 || rows[0]["login"] != "bob" || rows[0]["permission"] != "write" {
		t.Errorf("the collaborators, each with what it may do = %v", out)
	}
}

func TestRepoCollaboratorSet(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.NotFound("GET /repos/acme/tools/collaborators/bob", "")
	fj.AnswerNothing("PUT /repos/acme/tools/collaborators/bob")
	suite := session(t, fj, everything)

	if out := suite.Call(t, "repo_collaborator_set", map[string]any{"repo": "acme/tools", "user": "bob", "dry_run": true}); changesOf(t, out) != "would share it with bob, who may write" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "PUT /repos/acme/tools/collaborators/bob")

	fj.Then("PUT /repos/acme/tools/collaborators/bob", func(forgejotest.Request) {
		fj.AnswerNothing("GET /repos/acme/tools/collaborators/bob")
		fj.Answer("GET /repos/acme/tools/collaborators/bob/permission", `{"permission":"write"}`)
	})
	out := suite.Call(t, "repo_collaborator_set", map[string]any{"repo": "acme/tools", "user": "bob"})
	if changesOf(t, out) != "shared it with bob, who may write" || out["permission"] != "write" {
		t.Errorf("shared = %v", out)
	}
	if sent := body(t, fj.Last("PUT /repos/acme/tools/collaborators/bob")); sent["permission"] != "write" {
		t.Errorf("sent %v", sent)
	}

	// as it is already is not sent again; another level is a change of it
	if out := suite.Call(t, "repo_collaborator_set", map[string]any{"repo": "acme/tools", "user": "bob", "permission": "write"}); len(acctest.Strs(t, out["changes"], "changes")) != 0 {
		t.Errorf("as it is = %v", out)
	}
	if out := suite.Call(t, "repo_collaborator_set", map[string]any{"repo": "acme/tools", "user": "bob", "permission": "admin", "dry_run": true}); changesOf(t, out) != "would change what bob may do from write to admin" {
		t.Errorf("raised = %v", out)
	}
	holds(t, "an unknown level", suite.CallErr(t, "repo_collaborator_set", map[string]any{"repo": "acme/tools", "user": "bob", "permission": "owner"}), "read, write or admin")
}

func TestRepoCollaboratorRemove(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerNothing("GET /repos/acme/tools/collaborators/bob")
	fj.NotFound("GET /repos/acme/tools/collaborators/carol", "")
	fj.AnswerNothing("DELETE /repos/acme/tools/collaborators/bob")
	suite := session(t, fj, everything)

	if out := suite.Call(t, "repo_collaborator_remove", map[string]any{"repo": "acme/tools", "user": "bob"}); changesOf(t, out) != "would stop sharing acme/tools with bob" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /repos/acme/tools/collaborators/bob")
	if out := suite.Call(t, "repo_collaborator_remove", map[string]any{"repo": "acme/tools", "user": "bob", "confirm": true}); changesOf(t, out) != "stopped sharing acme/tools with bob" {
		t.Errorf("with confirm = %v", out)
	}
	holds(t, "one who is not", suite.CallErr(t, "repo_collaborator_remove", map[string]any{"repo": "acme/tools", "user": "carol", "confirm": true}), "carol is not a collaborator")
}

func TestRepoTeams(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/teams", list(ownersJSON, devsJSON))
	out := session(t, fj, Options{}).Call(t, "repo_teams", map[string]any{"repo": "acme/tools"})
	rows := acctest.Rows(t, out["teams"], "teams")
	if len(rows) != 2 || rows[0]["access"] != "owner" || !acctest.BoolOf(rows[0]["all_repos"]) {
		t.Fatalf("the teams = %v", rows)
	}
	if areas := acctest.Object(t, rows[1]["areas"], "areas"); areas["code"] != "write" || areas["issues"] != "read" {
		t.Errorf("a team given parts one by one = %v", rows[1])
	}
}

func TestRepoTeamAddAndRemove(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /orgs/acme/teams/search", `{"ok":true,"data":[`+devsJSON+`]}`)
	fj.Answer("GET /teams/4", devsJSON)
	fj.NotFound("GET /repos/acme/tools/teams/devs", "")
	fj.AnswerNothing("PUT /repos/acme/tools/teams/devs")
	fj.AnswerNothing("DELETE /repos/acme/tools/teams/devs")
	suite := session(t, fj, everything)

	if out := suite.Call(t, "repo_team_add", map[string]any{"repo": "acme/tools", "team": "Devs", "dry_run": true}); changesOf(t, out) != "would give the team devs acme/tools" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "PUT /repos/acme/tools/teams/devs")
	if out := suite.Call(t, "repo_team_add", map[string]any{"repo": "acme/tools", "team": 4}); changesOf(t, out) != "gave the team devs acme/tools" {
		t.Errorf("given = %v", out)
	}
	holds(t, "a team acme has not", suite.CallErr(t, "repo_team_add", map[string]any{"repo": "acme/tools", "team": "ops"}), "acme has no team named ops")
	holds(t, "taking what it has not", suite.CallErr(t, "repo_team_remove", map[string]any{"repo": "acme/tools", "team": "devs", "confirm": true}), "does not have acme/tools")

	fj.Answer("GET /repos/acme/tools/teams/devs", devsJSON)
	if out := suite.Call(t, "repo_team_add", map[string]any{"repo": "acme/tools", "team": "devs"}); out["note"] != "the team devs has it already" {
		t.Errorf("given again = %v", out)
	}
	if out := suite.Call(t, "repo_team_remove", map[string]any{"repo": "acme/tools", "team": "devs"}); changesOf(t, out) != "would take acme/tools from the team devs" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /repos/acme/tools/teams/devs")
	if out := suite.Call(t, "repo_team_remove", map[string]any{"repo": "acme/tools", "team": "devs", "confirm": true}); changesOf(t, out) != "took acme/tools from the team devs" {
		t.Errorf("with confirm = %v", out)
	}
}

func TestRepoKeys(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerList("GET /repos/acme/tools/keys", list(keyJSON), 1)
	fj.Answer("GET /repos/acme/tools/keys/5", keyJSON)
	suite := session(t, fj, Options{})

	out := suite.Call(t, "repo_keys", map[string]any{"repo": "acme/tools", "fingerprint": "SHA256:vFFUJ6HuBWJC7mA"})
	rows := acctest.Rows(t, out["keys"], "keys")
	if len(rows) != 1 || rows[0]["title"] != "ci" || !acctest.BoolOf(rows[0]["read_only"]) || rows[0]["key"] != nil {
		t.Errorf("the keys, without the key itself = %v", rows)
	}
	if q := fj.Last("GET /repos/acme/tools/keys").Query; q.Get("fingerprint") != "SHA256:vFFUJ6HuBWJC7mA" {
		t.Errorf("asked %v", q)
	}
	one := acctest.Rows(t, suite.Call(t, "repo_keys", map[string]any{"repo": "acme/tools", "id": 5, "read_key": true})["keys"], "keys")
	if len(one) != 1 || !strings.HasPrefix(acctest.Str(one[0]["key"]), "ssh-ed25519 ") {
		t.Errorf("one key, whole = %v", one)
	}
}

func TestRepoKeyAddAndDelete(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerMade("POST /repos/acme/tools/keys", keyJSON)
	fj.Answer("GET /repos/acme/tools/keys/5", keyJSON)
	fj.AnswerNothing("DELETE /repos/acme/tools/keys/5")
	suite := session(t, fj, everything)
	key := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIJQllc0lXLQnqZ+EFqv9tXAHOrbj8xrzNZGo2MvPZnV6 ci@example.com"

	if out := suite.Call(t, "repo_key_add", map[string]any{"repo": "acme/tools", "title": "ci", "key": key, "dry_run": true}); !strings.HasPrefix(changesOf(t, out), "would give acme/tools the") {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /repos/acme/tools/keys")
	out := suite.Call(t, "repo_key_add", map[string]any{"repo": "acme/tools", "title": "ci", "key": key})
	if acctest.Object(t, out["key"], "key")["fingerprint"] != "SHA256:vFFUJ6HuBWJC7mA" {
		t.Errorf("read back = %v", out)
	}
	if sent := body(t, fj.Last("POST /repos/acme/tools/keys")); !acctest.BoolOf(sent["read_only"]) || sent["title"] != "ci" {
		t.Errorf("a key is read-only unless asked, and sent %v", sent)
	}

	if out := suite.Call(t, "repo_key_delete", map[string]any{"repo": "acme/tools", "id": 5}); changesOf(t, out) != "would take the deploy key ci (SHA256:vFFUJ6HuBWJC7mA) off acme/tools" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /repos/acme/tools/keys/5")
	if out := suite.Call(t, "repo_key_delete", map[string]any{"repo": "acme/tools", "id": 5, "confirm": true}); !strings.HasPrefix(changesOf(t, out), "took the deploy key ci") {
		t.Errorf("with confirm = %v", out)
	}
}
