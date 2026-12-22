package tools

import (
	"net/http"
	"strings"
	"testing"

	"github.com/katbyte/forgejo-mcp/sdk/forgejotest"
	"github.com/katbyte/go-kt/mcp/acctest"
)

const (
	devsTeam     = `{"id":12,"name":"devs","description":"the developers","organization":{"name":"acme"},"permission":"write","units_map":{"repo.code":"write","repo.issues":"read"}}`
	ownersTeam   = `{"id":11,"name":"Owners","organization":{"name":"acme"},"permission":"owner","includes_all_repositories":true,"can_create_org_repo":true}`
	everyoneTeam = `{"id":13,"name":"everyone","organization":{"name":"acme"},"permission":"read","includes_all_repositories":true,"units_map":{"repo.code":"read"}}`
)

// withTeams is withOrg with acme's teams: Owners, devs and everyone, which reaches every repository.
func withTeams(t *testing.T) *forgejotest.Server {
	t.Helper()

	fj := withOrg(t)
	fj.Answer("GET /orgs/acme/teams/search", `{"ok":true,"data":[`+ownersTeam+`,`+devsTeam+`,`+everyoneTeam+`]}`)
	fj.Answer("GET /teams/12", devsTeam)

	return fj
}

func TestTeamList(t *testing.T) {
	t.Parallel()

	fj := withTeams(t)
	fj.AnswerList("GET /orgs/acme/teams", list(ownersTeam, devsTeam), 2)
	fj.AnswerList("GET /user/teams", list(devsTeam), 1)
	suite := session(t, fj, Options{})

	rows := acctest.Rows(t, suite.Call(t, "team_list", map[string]any{"org": "acme"})["teams"], "teams")
	if len(rows) != 2 || rows[0]["access"] != "owner" || rows[0]["areas"] != nil || rows[1]["org"] != "acme" {
		t.Errorf("the teams = %v", rows)
	}
	if areas := acctest.Object(t, rows[1]["areas"], "areas"); areas["code"] != "write" || areas["issues"] != "read" {
		t.Errorf("a team given parts one by one shows them = %v", areas)
	}
	if got := names(t, suite.Call(t, "team_list", nil), "teams", "name"); strings.Join(got, ",") != "devs" {
		t.Errorf("the token's user's = %v", got)
	}
	for _, team := range []any{"DEVS", 12} {
		if got := names(t, suite.Call(t, "team_list", map[string]any{"org": "acme", "team": team}), "teams", "name"); strings.Join(got, ",") != "devs" {
			t.Errorf("one, as %v = %v", team, got)
		}
	}
	holds(t, "a team with no organization", suite.CallErr(t, "team_list", map[string]any{"team": "devs"}), "team needs org")
	holds(t, "no such team", suite.CallErr(t, "team_list", map[string]any{"org": "acme", "team": "ops"}), "acme has no team named ops")
}

func TestTeamCreate(t *testing.T) {
	t.Parallel()

	fj := withTeams(t)
	fj.AnswerMade("POST /orgs/acme/teams", `{"id":14,"name":"ops","organization":{"name":"acme"},"permission":"read","units_map":{"repo.code":"read"}}`)
	suite := session(t, fj, everything)

	if out := suite.Call(t, "team_create", map[string]any{"org": "acme", "name": "ops", "dry_run": true}); changesOf(t, out) != "would make the team ops in acme, giving read" {
		t.Errorf("read unless given; a dry run = %v", out)
	}
	none(t, fj, "POST /orgs/acme/teams")

	suite.Call(t, "team_create", map[string]any{"org": "acme", "name": "ops", "access": "write", "areas": map[string]string{"Wiki": "none"}, "create_repos": true})
	sent := body(t, fj.Last("POST /orgs/acme/teams"))
	units := acctest.Object(t, sent["units_map"], "units_map")
	if len(units) != len(teamAreas) || units["repo.code"] != "write" || units["repo.wiki"] != "none" || !acctest.BoolOf(sent["can_create_org_repo"]) {
		t.Errorf("every part is given, and those set apart over it; sent %v", sent)
	}
	suite.Call(t, "team_create", map[string]any{"org": "acme", "name": "ops", "access": "admin"})
	if sent := body(t, fj.Last("POST /orgs/acme/teams")); sent["permission"] != "admin" || sent["units_map"] != nil {
		t.Errorf("admin gives every part; sent %v", sent)
	}

	holds(t, "a name in use", suite.CallErr(t, "team_create", map[string]any{"org": "acme", "name": "Devs"}), "acme has a team Devs already", "team_edit")
	holds(t, "admin and parts", suite.CallErr(t, "team_create", map[string]any{"org": "acme", "name": "ops", "access": "admin", "areas": map[string]string{"code": "read"}}), "admin or areas, not both")
	holds(t, "an unknown access", suite.CallErr(t, "team_create", map[string]any{"org": "acme", "name": "ops", "access": "owner"}), `access is "owner"`)
	holds(t, "an unknown part", suite.CallErr(t, "team_create", map[string]any{"org": "acme", "name": "ops", "areas": map[string]string{"docs": "read"}}), `areas holds "docs"`)
	holds(t, "an unknown level", suite.CallErr(t, "team_create", map[string]any{"org": "acme", "name": "ops", "areas": map[string]string{"code": "all"}}), `areas gives code "all"`)
}

func TestTeamEditAndDelete(t *testing.T) {
	t.Parallel()

	fj := withTeams(t)
	fj.Answer("PATCH /teams/12", devsTeam)
	fj.AnswerNothing("DELETE /teams/12")
	suite := session(t, fj, everything)

	out := suite.Call(t, "team_edit", map[string]any{"org": "acme", "team": "devs", "new_name": "developers", "description": "", "all_repos": true, "areas": map[string]string{"pulls": "write"}, "dry_run": true})
	want := `would change the name from "devs" to "developers"; would clear the description, which was "the developers"; would switch on reaching every repository; would give pulls write`
	if got := strings.Join(acctest.Strs(t, out["changes"], "changes"), "; "); got != want {
		t.Errorf("a dry run = %q", got)
	}
	none(t, fj, "PATCH /teams/12")

	suite.Call(t, "team_edit", map[string]any{"org": "acme", "team": "devs", "areas": map[string]string{"pulls": "write"}})
	sent := body(t, fj.Last("PATCH /teams/12"))
	if units := acctest.Object(t, sent["units_map"], "units_map"); units["repo.code"] != "write" || units["repo.pulls"] != "write" || sent["name"] != "devs" {
		t.Errorf("the parts it gives are kept beside the one changed, and its name is always sent; sent %v", sent)
	}
	suite.Call(t, "team_edit", map[string]any{"org": "acme", "team": "devs", "all_repos": true})
	if sent := body(t, fj.Last("PATCH /teams/12")); sent["permission"] != "write" || !acctest.BoolOf(sent["includes_all_repositories"]) {
		t.Errorf("reaching every repository goes with the access it gives; sent %v", sent)
	}
	if out := suite.Call(t, "team_edit", map[string]any{"org": "acme", "team": "devs", "access": "admin", "dry_run": true}); changesOf(t, out) != "would give admin, which was write" {
		t.Errorf("made admin = %v", out)
	}

	if out := suite.Call(t, "team_edit", map[string]any{"org": "acme", "team": "devs", "areas": map[string]string{"code": "write"}, "new_name": "devs"}); out["note"] != "nothing to do: it is that way already" {
		t.Errorf("as it is = %v", out)
	}
	holds(t, "nothing given", suite.CallErr(t, "team_edit", map[string]any{"org": "acme", "team": "devs"}), "nothing to change")
	holds(t, "an empty name", suite.CallErr(t, "team_edit", map[string]any{"org": "acme", "team": "devs", "new_name": ""}), "a team has to have a name")
	holds(t, "the owners' team", suite.CallErr(t, "team_edit", map[string]any{"org": "acme", "team": "owners", "description": "x"}), "the owners' team of acme")

	if out := suite.Call(t, "team_delete", map[string]any{"org": "acme", "team": "devs"}); changesOf(t, out) != "would delete the team devs of acme" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /teams/12")
	if out := suite.Call(t, "team_delete", map[string]any{"org": "acme", "team": 12, "confirm": true}); out["team"] != nil {
		t.Errorf("with confirm = %v", out)
	}
	holds(t, "the owners' team", suite.CallErr(t, "team_delete", map[string]any{"org": "acme", "team": "Owners", "confirm": true}), "does not let be deleted")
}

func TestTeamMembers(t *testing.T) {
	t.Parallel()

	fj := withTeams(t)
	fj.AnswerList("GET /teams/12/members", list(bobJSON), 1)
	fj.Answer("GET /teams/12/members/bob", bobJSON)
	fj.NotFound("GET /teams/12/members/carol", "")
	fj.NotFound("GET /teams/12/members/nobody", "")
	fj.AnswerNothing("PUT /teams/12/members/carol")
	fj.Fail("PUT /teams/12/members/nobody", http.StatusNotFound, "user does not exist")
	fj.AnswerNothing("DELETE /teams/12/members/bob")
	suite := session(t, fj, everything)

	if got := names(t, suite.Call(t, "team_members", map[string]any{"org": "acme", "team": "devs"}), "members", "login"); strings.Join(got, ",") != "bob" {
		t.Errorf("the members = %v", got)
	}
	if out := suite.Call(t, "team_members", map[string]any{"org": "acme", "team": "devs", "user": "bob"}); !acctest.BoolOf(out["member"]) {
		t.Errorf("bob = %v", out)
	}
	if out := suite.Call(t, "team_members", map[string]any{"org": "acme", "team": "devs", "user": "carol"}); !acctest.IsBool(out["member"], false) {
		t.Errorf("carol = %v", out)
	}

	if out := suite.Call(t, "team_member_add", map[string]any{"org": "acme", "team": "devs", "user": "carol", "dry_run": true}); changesOf(t, out) != "would put carol in the team devs" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "PUT /teams/12/members/carol")
	suite.Call(t, "team_member_add", map[string]any{"org": "acme", "team": "devs", "user": "carol"})
	if out := suite.Call(t, "team_member_add", map[string]any{"org": "acme", "team": "devs", "user": "bob"}); out["note"] != "nothing to do: bob is in devs already" {
		t.Errorf("in already = %v", out)
	}
	holds(t, "no such user", suite.CallErr(t, "team_member_add", map[string]any{"org": "acme", "team": "devs", "user": "nobody"}), "there is no user nobody")

	if out := suite.Call(t, "team_member_remove", map[string]any{"org": "acme", "team": "devs", "user": "bob"}); changesOf(t, out) != "would take bob out of the team devs" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /teams/12/members/bob")
	suite.Call(t, "team_member_remove", map[string]any{"org": "acme", "team": "devs", "user": "bob", "confirm": true})
	holds(t, "not in it", suite.CallErr(t, "team_member_remove", map[string]any{"org": "acme", "team": "devs", "user": "carol", "confirm": true}), "carol is not in the team devs")
	if len(fj.Requests("PUT /teams/12/members/carol")) != 1 || len(fj.Requests("DELETE /teams/12/members/bob")) != 1 {
		t.Errorf("the calls were %v", fj.Calls())
	}
}

func TestTeamRepos(t *testing.T) {
	t.Parallel()

	fj := withTeams(t)
	fj.AnswerList("GET /teams/12/repos", list(repoJSON("acme/tools", 7)), 1)
	fj.Answer("GET /teams/12/repos/acme/tools", repoJSON("acme/tools", 7))
	fj.NotFound("GET /teams/12/repos/acme/site", "")
	fj.NotFound("GET /teams/12/repos/acme/nope", "")
	fj.AnswerNothing("PUT /teams/12/repos/acme/site")
	fj.Fail("PUT /teams/12/repos/acme/nope", http.StatusNotFound, "repository does not exist")
	fj.AnswerNothing("DELETE /teams/12/repos/acme/tools")
	suite := session(t, fj, everything)

	if got := names(t, suite.Call(t, "team_repos", map[string]any{"org": "acme", "team": "devs"}), "repos", "name"); len(got) != 1 {
		t.Errorf("the repositories = %v", got)
	}
	if out := suite.Call(t, "team_repos", map[string]any{"org": "acme", "team": "devs", "repo": "acme/tools"}); !acctest.BoolOf(out["reaches"]) {
		t.Errorf("tools = %v", out)
	}
	if out := suite.Call(t, "team_repos", map[string]any{"org": "acme", "team": "devs", "repo": "site"}); !acctest.IsBool(out["reaches"], false) {
		t.Errorf("site = %v", out)
	}

	if out := suite.Call(t, "team_repo_add", map[string]any{"org": "acme", "team": "devs", "repo": "site", "dry_run": true}); changesOf(t, out) != "would let the team devs reach acme/site" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "PUT /teams/12/repos/acme/site")
	suite.Call(t, "team_repo_add", map[string]any{"org": "acme", "team": "devs", "repo": "acme/site"})
	if out := suite.Call(t, "team_repo_add", map[string]any{"org": "acme", "team": "devs", "repo": "tools"}); out["note"] != "nothing to do: devs reaches acme/tools already" {
		t.Errorf("reached already = %v", out)
	}
	if out := suite.Call(t, "team_repo_add", map[string]any{"org": "acme", "team": "everyone", "repo": "site"}); out["note"] != "nothing to do: everyone reaches every repository of acme" {
		t.Errorf("a team that reaches all = %v", out)
	}
	holds(t, "no such repository", suite.CallErr(t, "team_repo_add", map[string]any{"org": "acme", "team": "devs", "repo": "nope"}), "acme has no repository nope")

	if out := suite.Call(t, "team_repo_remove", map[string]any{"org": "acme", "team": "devs", "repo": "tools"}); changesOf(t, out) != "would stop the team devs reaching acme/tools" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /teams/12/repos/acme/tools")
	suite.Call(t, "team_repo_remove", map[string]any{"org": "acme", "team": "devs", "repo": "tools", "confirm": true})
	holds(t, "not reached", suite.CallErr(t, "team_repo_remove", map[string]any{"org": "acme", "team": "devs", "repo": "site", "confirm": true}), "devs does not reach acme/site")
	holds(t, "a team that reaches all", suite.CallErr(t, "team_repo_remove", map[string]any{"org": "acme", "team": "everyone", "repo": "tools", "confirm": true}), "team_edit with all_repos false")
}
