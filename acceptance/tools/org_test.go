//go:build acceptance

package tools_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
)

// An organization is made, found, changed, given a picture, made to block someone, and deleted.
func TestOrgs(t *testing.T) {
	org := named(t, "org")
	_, _ = world.Forgejo.OrgDelete(t.Context(), org)

	holds(t, "a dry run", changes(t, call(t, "org_create", map[string]any{"name": org, "dry_run": true})), "would make the organization "+org)
	refused(t, "org_get", map[string]any{"org": org})

	made := call(t, "org_create", map[string]any{"name": org, "full_name": "Its Name", "visibility": "private", "description": "made by a test"})
	suite.DeleteLaterIfThere(t, "org_delete", map[string]any{"org": org, "confirm": true}, "no organization")
	if got := acctest.Object(t, made["org"], "org"); got["visibility"] != "private" {
		t.Errorf("made = %v", made)
	}
	if got := call(t, "org_get", map[string]any{"org": org}); got["full_name"] != "Its Name" || got["description"] != "made by a test" {
		t.Errorf("read = %v", got)
	}
	if mine := names(call(t, "org_list", map[string]any{"limit": 100}), "orgs", "name"); !slices.Contains(mine, org) {
		t.Errorf("the token's user's = %v", mine)
	}
	if every := names(call(t, "org_list", map[string]any{"all": true, "limit": 100}), "orgs", "name"); !slices.Contains(every, org) {
		t.Errorf("every one = %v", every)
	}
	holds(t, "made twice", refused(t, "org_create", map[string]any{"name": org}), org)

	for round := range 2 {
		out := call(t, "org_edit", map[string]any{"org": org, "description": "changed", "website": "https://example.com", "visibility": "public"})
		if round == 1 && len(acctest.Texts(out["changes"])) != 0 {
			t.Errorf("edited again = %v", out)
		}
	}
	if got := call(t, "org_get", map[string]any{"org": org}); got["description"] != "changed" || got["visibility"] != "public" {
		t.Errorf("edited = %v", got)
	}

	png := filepath.Join(t.TempDir(), "dot.png")
	if err := os.WriteFile(png, dotPNG, 0o600); err != nil {
		t.Fatal(err)
	}
	call(t, "org_avatar_set", map[string]any{"org": org, "from": png})
	call(t, "org_avatar_delete", map[string]any{"org": org, "confirm": true})

	// the administrator made it, so is a member; making it public is said and read back
	if members := names(call(t, "org_members", map[string]any{"org": org}), "members", "login"); !slices.Equal(members, []string{world.User}) {
		t.Errorf("members = %v", members)
	}
	call(t, "org_member_show", map[string]any{"org": org, "public": true})
	if public := names(call(t, "org_members", map[string]any{"org": org, "public": true}), "members", "login"); !slices.Equal(public, []string{world.User}) {
		t.Errorf("public members = %v", public)
	}
	call(t, "org_member_show", map[string]any{"org": org, "public": false})
	if public := acctest.RowsOf(call(t, "org_members", map[string]any{"org": org, "public": true})["members"]); len(public) != 0 {
		t.Errorf("public members after = %v", public)
	}

	call(t, "org_block", map[string]any{"org": org, "user": bob})
	if blocked := names(call(t, "org_blocks", map[string]any{"org": org}), "blocked", "user"); !slices.Equal(blocked, []string{bob}) {
		t.Errorf("blocked = %v", blocked)
	}
	if out := call(t, "org_block", map[string]any{"org": org, "user": bob}); len(acctest.Texts(out["changes"])) != 0 {
		t.Errorf("blocked twice = %v", out)
	}
	call(t, "org_block", map[string]any{"org": org, "user": bob, "blocked": false})
	if blocked := acctest.RowsOf(call(t, "org_blocks", map[string]any{"org": org})["blocked"]); len(blocked) != 0 {
		t.Errorf("blocked after = %v", blocked)
	}

	// renamed, it is found by its new name only, and named back
	call(t, "org_edit", map[string]any{"org": org, "new_name": org + "-2"})
	call(t, "org_get", map[string]any{"org": org + "-2"})
	refused(t, "org_get", map[string]any{"org": org})
	call(t, "org_edit", map[string]any{"org": org + "-2", "new_name": org})

	call(t, "repo_create", map[string]any{"name": "first", "owner": org})
	if done := acctest.RowsOf(call(t, "org_activity", map[string]any{"org": org})["activity"]); len(done) == 0 {
		t.Error("no activity")
	}

	// an organization with a repository in it is not deleted until the repository is
	refused(t, "org_delete", map[string]any{"org": org, "confirm": true})
	call(t, "repo_delete", map[string]any{"repo": org + "/first", "confirm": true})
	if out := call(t, "org_delete", map[string]any{"org": org}); !acctest.IsBool(out["dry_run"], true) {
		t.Errorf("without confirm = %v", out)
	}
	call(t, "org_delete", map[string]any{"org": org, "confirm": true})
	refused(t, "org_get", map[string]any{"org": org})

	// made by the administrator for bob, he owns it
	theirs := named(t, "bobs")
	_, _ = world.Forgejo.OrgDelete(t.Context(), theirs)
	call(t, "org_create", map[string]any{"name": theirs, "owner": bob})
	suite.DeleteLaterIfThere(t, "org_delete", map[string]any{"org": theirs, "confirm": true}, "no organization")
	if members := names(call(t, "org_members", map[string]any{"org": theirs}), "members", "login"); !slices.Equal(members, []string{bob}) {
		t.Errorf("its members = %v", members)
	}
	call(t, "org_delete", map[string]any{"org": theirs, "confirm": true})
}

// A team is made with what it may do in each part of a repository, given members and repositories, changed, and deleted; bob's membership of the
// organization follows his membership of its teams.
func TestTeams(t *testing.T) {
	team := named(t, "team")
	full := repoFor(t, "teams")
	name := strings.TrimPrefix(full, acme+"/")

	made := call(t, "team_create", map[string]any{"org": acme, "name": team, "access": "write", "areas": map[string]string{"issues": "read"}, "description": "made by a test"})
	suite.DeleteLaterIfThere(t, "team_delete", map[string]any{"org": acme, "team": team, "confirm": true}, "no team")
	areas := acctest.Object(t, acctest.Object(t, made["team"], "team")["areas"], "areas")
	if areas["issues"] != "read" || areas["code"] != "write" {
		t.Errorf("made = %v", made)
	}
	if teams := names(call(t, "team_list", map[string]any{"org": acme}), "teams", "name"); !slices.Contains(teams, team) {
		t.Errorf("acme's teams = %v", teams)
	}
	if mine := names(call(t, "team_list", map[string]any{"limit": 100}), "teams", "name"); !slices.Contains(mine, "Owners") {
		t.Errorf("the token's user's teams = %v", mine)
	}
	holds(t, "areas and admin", refused(t, "team_create", map[string]any{"org": acme, "name": team + "-x", "access": "admin", "areas": map[string]string{"code": "read"}}), "not both")

	call(t, "team_member_add", map[string]any{"org": acme, "team": team, "user": bob})
	if members := names(call(t, "team_members", map[string]any{"org": acme, "team": team}), "members", "login"); !slices.Equal(members, []string{bob}) {
		t.Errorf("its members = %v", members)
	}
	if members := names(call(t, "org_members", map[string]any{"org": acme}), "members", "login"); !slices.Contains(members, bob) {
		t.Errorf("acme's members with bob in a team = %v", members)
	}

	call(t, "team_repo_add", map[string]any{"org": acme, "team": team, "repo": name})
	if repos := names(call(t, "team_repos", map[string]any{"org": acme, "team": team}), "repos", "repo"); !slices.Equal(repos, []string{full}) {
		t.Errorf("its repositories = %v", repos)
	}
	// Forgejo calls what a team gives part by part read as a whole, so it is bob's own view of the repository that says he may push
	if bobs != nil {
		held, err := bobs.Forgejo.RepoGet(t.Context(), acme, name)
		if err != nil || held.Answer.Permissions == nil || !held.Answer.Permissions.Push {
			t.Errorf("bob through the team may not push: %v", err)
		}
	}
	call(t, "team_repo_remove", map[string]any{"org": acme, "team": team, "repo": name, "confirm": true})
	if repos := acctest.RowsOf(call(t, "team_repos", map[string]any{"org": acme, "team": team})["repos"]); len(repos) != 0 {
		t.Errorf("its repositories after = %v", repos)
	}

	renamed := team + "-renamed"
	call(t, "team_edit", map[string]any{"org": acme, "team": team, "new_name": renamed, "create_repos": true})
	suite.DeleteLaterIfThere(t, "team_delete", map[string]any{"org": acme, "team": renamed, "confirm": true}, "no team")
	if got := acctest.Rows(t, call(t, "team_list", map[string]any{"org": acme, "team": renamed})["teams"], "teams"); !acctest.BoolOf(got[0]["create_repos"]) {
		t.Errorf("edited = %v", got)
	}

	call(t, "team_member_remove", map[string]any{"org": acme, "team": renamed, "user": bob, "confirm": true})
	call(t, "team_member_add", map[string]any{"org": acme, "team": renamed, "user": bob})
	call(t, "org_member_remove", map[string]any{"org": acme, "user": bob, "confirm": true})
	if members := names(call(t, "org_members", map[string]any{"org": acme}), "members", "login"); slices.Contains(members, bob) {
		t.Errorf("acme's members after bob is taken out = %v", members)
	}
	holds(t, "not a member", refused(t, "org_member_remove", map[string]any{"org": acme, "user": bob, "confirm": true}), "not a member")

	call(t, "team_delete", map[string]any{"org": acme, "team": renamed, "confirm": true})
	if teams := names(call(t, "team_list", map[string]any{"org": acme}), "teams", "name"); slices.Contains(teams, renamed) {
		t.Errorf("acme's teams after = %v", teams)
	}
}
