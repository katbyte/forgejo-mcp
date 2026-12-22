package tools

import (
	"strings"
	"testing"

	"github.com/katbyte/forgejo-mcp/sdk/forgejotest"
	"github.com/katbyte/go-kt/mcp/acctest"
)

// withOrg is withUser with the organization acme, which bob is a member of and alice an owner of.
func withOrg(t *testing.T) *forgejotest.Server {
	t.Helper()

	fj := withUser(t)
	fj.Answer(acmeCall, acmeJSON)
	fj.NotFound("GET /orgs/nope", "")
	fj.AnswerNothing("GET /orgs/acme/members/bob")
	fj.NotFound("GET /orgs/acme/members/carol", "")
	fj.AnswerNothing("GET /orgs/acme/members/alice")

	return fj
}

func TestOrgListAndGet(t *testing.T) {
	t.Parallel()

	fj := withOrg(t)
	fj.AnswerList("GET /user/orgs", list(acmeJSON), 1)
	fj.AnswerList("GET /users/bob/orgs", list(acmeJSON), 1)
	fj.NotFound("GET /users/nobody/orgs", "")
	fj.AnswerList("GET /orgs", list(acmeJSON, `{"id":4,"name":"other","visibility":"private"}`), 2)
	fj.Answer("GET /users/bob/orgs/acme/permissions", `{"is_owner":false,"is_admin":false,"can_write":true,"can_read":true,"can_create_repository":false}`)
	suite := session(t, fj, Options{})

	rows := acctest.Rows(t, suite.Call(t, "org_list", nil)["orgs"], "orgs")
	if len(rows) != 1 || rows[0]["name"] != "acme" || !acctest.BoolOf(rows[0]["team_access"]) || rows[0]["full_name"] != "Acme" {
		t.Errorf("the token's user's = %v", rows)
	}
	if got := names(t, suite.Call(t, "org_list", map[string]any{"user": "bob"}), "orgs", "name"); len(got) != 1 {
		t.Errorf("bob's = %v", got)
	}
	if got := names(t, suite.Call(t, "org_list", map[string]any{"all": true}), "orgs", "visibility"); strings.Join(got, ",") != "public,private" {
		t.Errorf("all = %v", got)
	}
	holds(t, "no such user", suite.CallErr(t, "org_list", map[string]any{"user": "nobody"}), "there is no user nobody")
	holds(t, "both ways", suite.CallErr(t, "org_list", map[string]any{"user": "bob", "all": true}), "not both")

	out := suite.Call(t, "org_get", map[string]any{"org": "acme", "user": "bob"})
	if perms := acctest.Object(t, out["permissions"], "permissions"); out["description"] != "tools for everyone" || !acctest.BoolOf(perms["write"]) || !acctest.IsBool(perms["owner"], false) {
		t.Errorf("the organization, and what bob may do = %v", out)
	}
	holds(t, "no such organization", suite.CallErr(t, "org_get", map[string]any{"org": "nope"}), "there is no organization nope")
	holds(t, "no name", suite.CallErr(t, "org_get", map[string]any{"org": " "}), "org is required")
}

func TestOrgCreate(t *testing.T) {
	t.Parallel()

	fj := withOrg(t)
	fj.NotFound("GET /users/newco", "")
	fj.Answer("GET /users/acme", `{"id":3,"login":"acme"}`)
	fj.Answer("GET /users/bob", bobJSON)
	fj.AnswerMade("POST /orgs", `{"id":5,"name":"newco","visibility":"private"}`)
	fj.AnswerMade("POST /admin/users/bob/orgs", `{"id":6,"name":"newco","visibility":"public"}`)
	suite := session(t, fj, everything)

	if out := suite.Call(t, "org_create", map[string]any{"name": "newco", "visibility": "Private", "dry_run": true}); changesOf(t, out) != "would make the organization newco, private" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /orgs")
	out := suite.Call(t, "org_create", map[string]any{"name": "newco", "visibility": "private", "full_name": " New Co ", "team_access": true})
	if acctest.Object(t, out["org"], "org")["visibility"] != "private" {
		t.Errorf("made = %v", out)
	}
	if sent := body(t, fj.Last("POST /orgs")); sent["username"] != "newco" || sent["full_name"] != "New Co" || sent["visibility"] != "private" || !acctest.BoolOf(sent["repo_admin_change_team_access"]) {
		t.Errorf("sent %v", sent)
	}
	if out := suite.Call(t, "org_create", map[string]any{"name": "newco", "owner": "bob"}); changesOf(t, out) != "made the organization newco, owned by bob" {
		t.Errorf("for another user = %v", out)
	}

	holds(t, "a name taken", suite.CallErr(t, "org_create", map[string]any{"name": "acme"}), "the name acme is taken")
	holds(t, "an unknown visibility", suite.CallErr(t, "org_create", map[string]any{"name": "newco", "visibility": "secret"}), "public, limited or private")
}

func TestOrgEdit(t *testing.T) {
	t.Parallel()

	fj := withOrg(t)
	fj.Answer("PATCH /orgs/acme", acmeJSON)
	fj.AnswerNothing("POST /orgs/acme/rename")
	fj.Answer("GET /orgs/acme2", strings.Replace(acmeJSON, `"name":"acme"`, `"name":"acme2"`, 1))
	suite := session(t, fj, everything)

	out := suite.Call(t, "org_edit", map[string]any{"org": "acme", "description": "", "website": "https://acme.example.com", "visibility": "limited", "team_access": false, "new_name": "acme2", "dry_run": true})
	want := []string{
		`would clear the description, which was "tools for everyone"`, `would set the website to "https://acme.example.com"`, `would change who may see it from "public" to "limited"`,
		"would switch off letting repository administrators change team access", "would rename it from acme to acme2",
	}
	if got := strings.Join(acctest.Strs(t, out["changes"], "changes"), "; "); got != strings.Join(want, "; ") {
		t.Errorf("a dry run = %q", got)
	}
	none(t, fj, "PATCH /orgs/acme", "POST /orgs/acme/rename")

	out = suite.Call(t, "org_edit", map[string]any{"org": "acme", "visibility": "limited", "new_name": "acme2"})
	if acctest.Object(t, out["org"], "org")["name"] != "acme2" {
		t.Errorf("read back by its new name = %v", out)
	}
	if sent := body(t, fj.Last("PATCH /orgs/acme")); sent["visibility"] != "limited" || sent["description"] != nil {
		t.Errorf("sent %v", sent)
	}
	if sent := body(t, fj.Last("POST /orgs/acme/rename")); sent["new_name"] != "acme2" {
		t.Errorf("sent %v", sent)
	}

	// a rename alone sends no edit
	suite.Call(t, "org_edit", map[string]any{"org": "acme", "new_name": "acme2"})
	if len(fj.Requests("PATCH /orgs/acme")) != 1 || len(fj.Requests("POST /orgs/acme/rename")) != 2 {
		t.Errorf("the calls were %v", fj.Calls())
	}

	if out := suite.Call(t, "org_edit", map[string]any{"org": "acme", "full_name": "Acme", "new_name": "acme"}); out["note"] != "nothing to do: it is that way already" {
		t.Errorf("as it is = %v", out)
	}
	holds(t, "nothing given", suite.CallErr(t, "org_edit", map[string]any{"org": "acme"}), "nothing to change")
	holds(t, "an empty name", suite.CallErr(t, "org_edit", map[string]any{"org": "acme", "new_name": " "}), "an organization has to have a name")
}

func TestOrgDeleteAndAvatar(t *testing.T) {
	t.Parallel()

	fj := withOrg(t)
	fj.Answer("GET /orgs/empty", `{"id":8,"name":"empty","visibility":"public"}`)
	fj.Answer("GET /orgs/empty/repos", list())
	fj.Answer("GET /orgs/acme/repos", list(repoJSON("acme/tools", 7)))
	fj.AnswerNothing("DELETE /orgs/empty")
	fj.AnswerNothing("POST /orgs/acme/avatar")
	fj.AnswerNothing("DELETE /orgs/acme/avatar")
	suite := session(t, fj, everything)

	if out := suite.Call(t, "org_delete", map[string]any{"org": "empty"}); changesOf(t, out) != "would delete the organization empty" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /orgs/empty")
	if out := suite.Call(t, "org_delete", map[string]any{"org": "empty", "confirm": true}); changesOf(t, out) != "deleted the organization empty" || out["org"] != nil {
		t.Errorf("with confirm = %v", out)
	}
	holds(t, "one that owns repositories", suite.CallErr(t, "org_delete", map[string]any{"org": "acme", "confirm": true}), "acme still owns repositories")

	logo := picture(t)
	if out := suite.Call(t, "org_avatar_set", map[string]any{"org": "acme", "from": logo, "dry_run": true}); !strings.HasPrefix(changesOf(t, out), "would give acme the picture "+logo) {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /orgs/acme/avatar")
	suite.Call(t, "org_avatar_set", map[string]any{"org": "acme", "from": logo})
	if sent := body(t, fj.Last("POST /orgs/acme/avatar")); sent["image"] == "" || sent["image"] == nil {
		t.Errorf("the picture goes as base64; sent %v", sent)
	}
	holds(t, "not a picture", suite.CallErr(t, "org_avatar_set", map[string]any{"org": "acme", "from": notPicture(t)}), "no PNG, JPEG, GIF or WebP")

	if out := suite.Call(t, "org_avatar_delete", map[string]any{"org": "acme"}); changesOf(t, out) != "would take away the picture of acme" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /orgs/acme/avatar")
	suite.Call(t, "org_avatar_delete", map[string]any{"org": "acme", "confirm": true})
}

func TestOrgMembers(t *testing.T) {
	t.Parallel()

	fj := withOrg(t)
	fj.AnswerList("GET /orgs/acme/members", list(aliceJSON, bobJSON), 2)
	// Forgejo lists every member to one of them, bob who hides it too
	fj.AnswerList("GET /orgs/acme/public_members", list(aliceJSON, bobJSON), 2)
	fj.AnswerNothing("GET /orgs/acme/public_members/alice")
	fj.NotFound("GET /orgs/acme/public_members/bob", "")
	fj.NotFound("GET /orgs/acme/public_members/carol", "")
	fj.AnswerNothing("DELETE /orgs/acme/members/bob")
	fj.AnswerNothing("PUT /orgs/acme/public_members/bob")
	fj.AnswerNothing("DELETE /orgs/acme/public_members/alice")
	suite := session(t, fj, everything)

	if got := names(t, suite.Call(t, "org_members", map[string]any{"org": "acme"}), "members", "login"); strings.Join(got, ",") != "alice,bob" {
		t.Errorf("the members = %v", got)
	}
	if out := suite.Call(t, "org_members", map[string]any{"org": "acme", "public": true}); strings.Join(names(t, out, "members", "login"), ",") != "alice" || acctest.NumOr0(out["total"]) != 1 {
		t.Errorf("those shown = %v", out)
	}
	if out := suite.Call(t, "org_members", map[string]any{"org": "acme", "user": "bob"}); !acctest.BoolOf(out["member"]) || !acctest.IsBool(out["public"], false) {
		t.Errorf("whether bob is one = %v", out)
	}
	if out := suite.Call(t, "org_members", map[string]any{"org": "acme", "user": "carol"}); !acctest.IsBool(out["member"], false) {
		t.Errorf("whether carol is one = %v", out)
	}

	if out := suite.Call(t, "org_member_remove", map[string]any{"org": "acme", "user": "bob"}); changesOf(t, out) != "would take bob out of acme and its teams" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /orgs/acme/members/bob")
	suite.Call(t, "org_member_remove", map[string]any{"org": "acme", "user": "bob", "confirm": true})
	holds(t, "not a member", suite.CallErr(t, "org_member_remove", map[string]any{"org": "acme", "user": "carol", "confirm": true}), "carol is not a member of acme")

	if out := suite.Call(t, "org_member_show", map[string]any{"org": "acme", "user": "bob", "public": true}); changesOf(t, out) != "showed bob's membership of acme to everyone" {
		t.Errorf("shown = %v", out)
	}
	if out := suite.Call(t, "org_member_show", map[string]any{"org": "acme", "public": false, "dry_run": true}); changesOf(t, out) != "would hide alice's membership of acme" {
		t.Errorf("the token's user's, unless given; a dry run = %v", out)
	}
	none(t, fj, "DELETE /orgs/acme/public_members/alice")
	if out := suite.Call(t, "org_member_show", map[string]any{"org": "acme", "public": true}); out["note"] != "nothing to do: it is that way already" {
		t.Errorf("as it is = %v", out)
	}
	holds(t, "not a member", suite.CallErr(t, "org_member_show", map[string]any{"org": "acme", "user": "carol", "public": true}), "carol is not a member of acme")
}

func TestOrgBlocks(t *testing.T) {
	t.Parallel()

	fj := withOrg(t)
	fj.AnswerList("GET /orgs/acme/list_blocked", `[{"block_id":2,"created_at":"2026-12-01T00:00:00Z"}]`, 1)
	fj.Answer("GET /users/search", `{"ok":true,"data":[`+bobJSON+`]}`)
	fj.Answer("GET /users/bob", bobJSON)
	fj.Answer("GET /users/carol", `{"id":9,"login":"carol"}`)
	fj.AnswerNothing("PUT /orgs/acme/block/carol")
	fj.AnswerNothing("PUT /orgs/acme/unblock/bob")
	suite := session(t, fj, everything)

	rows := acctest.Rows(t, suite.Call(t, "org_blocks", map[string]any{"org": "acme"})["blocked"], "blocked")
	if len(rows) != 1 || rows[0]["user"] != "bob" || acctest.Num(t, rows[0]["id"], "id") != 2 {
		t.Errorf("who is blocked is named, not just numbered = %v", rows)
	}
	if q := fj.Last("GET /users/search").Query; q.Get("uid") != "2" {
		t.Errorf("asked %v", q)
	}

	if out := suite.Call(t, "org_block", map[string]any{"org": "acme", "user": "carol", "dry_run": true}); changesOf(t, out) != "would block carol from acme" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "PUT /orgs/acme/block/carol")
	suite.Call(t, "org_block", map[string]any{"org": "acme", "user": "carol"})
	if out := suite.Call(t, "org_block", map[string]any{"org": "acme", "user": "bob", "blocked": false}); changesOf(t, out) != "unblocked bob in acme" {
		t.Errorf("unblocked = %v", out)
	}
	if out := suite.Call(t, "org_block", map[string]any{"org": "acme", "user": "bob"}); out["note"] != "nothing to do: it is that way already" {
		t.Errorf("as it is = %v", out)
	}
	if len(fj.Requests("PUT /orgs/acme/block/carol")) != 1 {
		t.Errorf("the calls were %v", fj.Calls())
	}
}

func TestOrgActivity(t *testing.T) {
	t.Parallel()

	fj := withOrg(t)
	feed := `[{"id":1,"op_type":"commit_repo","act_user":{"login":"alice"},"repo":{"full_name":"acme/tools"},"ref_name":"refs/heads/main","content":"3 commits","created":"2026-12-01T00:00:00Z"}]`
	fj.AnswerList("GET /orgs/acme/activities/feeds", feed, 1)
	fj.Answer("GET /orgs/acme/teams/search", `{"ok":true,"data":[{"id":12,"name":"devs"}]}`)
	fj.AnswerList("GET /teams/12/activities/feeds", feed, 1)
	suite := session(t, fj, Options{})

	if rows := acctest.Rows(t, suite.Call(t, "org_activity", map[string]any{"org": "acme", "date": "2026-12-01"})["activity"], "activity"); len(rows) != 1 {
		t.Errorf("the activity = %v", rows)
	}
	if q := fj.Last("GET /orgs/acme/activities/feeds").Query; q.Get("date") != "2026-12-01" {
		t.Errorf("asked %v", q)
	}
	if rows := acctest.Rows(t, suite.Call(t, "org_activity", map[string]any{"org": "acme", "team": "Devs"})["activity"], "activity"); len(rows) != 1 {
		t.Errorf("a team's = %v", rows)
	}
	holds(t, "no such team", suite.CallErr(t, "org_activity", map[string]any{"org": "acme", "team": "ops"}), "acme has no team named ops")
}
