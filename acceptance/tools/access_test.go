//go:build acceptance

package tools_test

import (
	"slices"
	"testing"

	"github.com/katbyte/forgejo-mcp/lib/testenv"
	"github.com/katbyte/go-kt/mcp/acctest"
)

// Who can reach a repository: someone given it directly, a team of its organization's, and a deploy key. Each is given, read back, changed and taken
// away, and what bob may do follows.
func TestRepoAccess(t *testing.T) {
	full := repoFor(t, "access")
	call(t, "repo_edit", map[string]any{"repo": full, "private": true})

	// bob cannot see a private repository until it is shared with him
	if perm := call(t, "repo_permission", map[string]any{"repo": full, "user": bob}); perm["permission"] != "none" {
		t.Errorf("before = %v", perm)
	}
	for round := range 2 {
		out := call(t, "repo_collaborator_set", map[string]any{"repo": full, "user": bob, "permission": "write"})
		if round == 1 && len(acctest.Texts(out["changes"])) != 0 {
			t.Errorf("shared again = %v", out)
		}
	}
	rows := acctest.Rows(t, call(t, "repo_collaborators", map[string]any{"repo": full})["collaborators"], "collaborators")
	if len(rows) != 1 || rows[0]["login"] != bob || rows[0]["permission"] != "write" {
		t.Errorf("collaborators = %v", rows)
	}
	if perm := call(t, "repo_permission", map[string]any{"repo": full, "user": bob}); perm["permission"] != "write" {
		t.Errorf("shared = %v", perm)
	}
	call(t, "repo_collaborator_set", map[string]any{"repo": full, "user": bob, "permission": "admin"})
	if perm := call(t, "repo_permission", map[string]any{"repo": full, "user": bob}); perm["permission"] != "admin" {
		t.Errorf("made an administrator = %v", perm)
	}
	if out := call(t, "repo_collaborator_remove", map[string]any{"repo": full, "user": bob}); !acctest.IsBool(out["dry_run"], true) {
		t.Errorf("without confirm = %v", out)
	}
	call(t, "repo_collaborator_remove", map[string]any{"repo": full, "user": bob, "confirm": true})
	if perm := call(t, "repo_permission", map[string]any{"repo": full, "user": bob}); perm["permission"] != "none" {
		t.Errorf("after = %v", perm)
	}
	holds(t, "one not shared with", refused(t, "repo_collaborator_remove", map[string]any{"repo": full, "user": bob, "confirm": true}), bob)

	// a team reaches it once it is given it
	team := named(t, "team")
	call(t, "team_create", map[string]any{"org": acme, "name": team, "access": "read"})
	suite.DeleteLaterIfThere(t, "team_delete", map[string]any{"org": acme, "team": team, "confirm": true}, "no team")
	call(t, "repo_team_add", map[string]any{"repo": full, "team": team})
	if teams := names(call(t, "repo_teams", map[string]any{"repo": full}), "teams", "name"); !slices.Contains(teams, team) {
		t.Errorf("its teams = %v", teams)
	}
	call(t, "repo_team_remove", map[string]any{"repo": full, "team": team, "confirm": true})
	if teams := names(call(t, "repo_teams", map[string]any{"repo": full}), "teams", "name"); slices.Contains(teams, team) {
		t.Errorf("its teams after = %v", teams)
	}

	// a deploy key, read only unless it is asked to write
	key, err := testenv.SSHKey("deploy")
	if err != nil {
		t.Fatal(err)
	}
	added := call(t, "repo_key_add", map[string]any{"repo": full, "title": "deploy", "key": key, "writable": true})
	made := acctest.Object(t, added["key"], "key")
	if acctest.BoolOf(made["read_only"]) || made["title"] != "deploy" {
		t.Errorf("added = %v", added)
	}
	keys := acctest.Rows(t, call(t, "repo_keys", map[string]any{"repo": full})["keys"], "keys")
	if len(keys) != 1 || keys[0]["fingerprint"] != made["fingerprint"] {
		t.Errorf("its keys = %v", keys)
	}
	if one := acctest.RowsOf(call(t, "repo_keys", map[string]any{"repo": full, "fingerprint": made["fingerprint"]})["keys"]); len(one) != 1 {
		t.Errorf("by its fingerprint = %v", one)
	}
	holds(t, "added twice", refused(t, "repo_key_add", map[string]any{"repo": full, "title": "again", "key": key}), "already")
	call(t, "repo_key_delete", map[string]any{"repo": full, "id": made["id"], "confirm": true})
	if keys := acctest.RowsOf(call(t, "repo_keys", map[string]any{"repo": full})["keys"]); len(keys) != 0 {
		t.Errorf("after = %v", keys)
	}
}

// Who may push to and merge into a branch, and make which tags. A rule is made, changed, read back and taken away.
func TestProtections(t *testing.T) {
	full := repoFor(t, "protections")
	call(t, "repo_collaborator_set", map[string]any{"repo": full, "user": bob, "permission": "write"})

	dry := call(t, "branch_protection_set", map[string]any{"repo": full, "rule": "main", "approvals": 1, "dry_run": true})
	holds(t, "a dry run", changes(t, dry), "would protect main")
	if rules := acctest.RowsOf(call(t, "branch_protections", map[string]any{"repo": full})["rules"]); len(rules) != 0 {
		t.Errorf("made by a dry run = %v", rules)
	}

	call(t, "branch_protection_set", map[string]any{"repo": full, "rule": "main", "push": true, "push_only_listed": true, "push_users": []string{bob}, "approvals": 1, "checks": true, "status_checks": []string{"ci/test"}, "protected_files": "*.lock", "block_rejected": true})
	rule := acctest.Rows(t, call(t, "branch_protections", map[string]any{"repo": full, "rule": "main"})["rules"], "rules")
	if len(rule) != 1 || !acctest.BoolOf(rule[0]["push"]) || acctest.NumOr0(rule[0]["approvals"]) != 1 || !slices.Equal(acctest.Strs(t, rule[0]["push_users"], "push_users"), []string{bob}) {
		t.Errorf("made = %v", rule)
	}
	if checks := acctest.Strs(t, rule[0]["status_checks"], "status_checks"); !slices.Equal(checks, []string{"ci/test"}) {
		t.Errorf("its checks = %v", rule)
	}

	for round := range 2 {
		out := call(t, "branch_protection_set", map[string]any{"repo": full, "rule": "main", "approvals": 2})
		if round == 1 && out["note"] != "nothing to do: it is that way already" {
			t.Errorf("changed again = %v", out)
		}
	}
	if rule := acctest.Rows(t, call(t, "branch_protections", map[string]any{"repo": full, "rule": "main"})["rules"], "rules"); acctest.NumOr0(rule[0]["approvals"]) != 2 || !acctest.BoolOf(rule[0]["push"]) {
		t.Errorf("changed, and what was not asked kept = %v", rule)
	}

	// a protected branch cannot be deleted
	refused(t, "branch_delete", map[string]any{"repo": full, "branch": "main", "confirm": true})
	call(t, "branch_protection_delete", map[string]any{"repo": full, "rule": "main", "confirm": true})
	if rules := acctest.RowsOf(call(t, "branch_protections", map[string]any{"repo": full})["rules"]); len(rules) != 0 {
		t.Errorf("after = %v", rules)
	}
	holds(t, "a rule there is not", refused(t, "branch_protection_delete", map[string]any{"repo": full, "rule": "main", "confirm": true}), "main")

	made := call(t, "tag_protection_set", map[string]any{"repo": full, "pattern": "v*", "users": []string{world.User}})
	id := acctest.Object(t, made["rule"], "rule")["id"]
	if rules := acctest.Rows(t, call(t, "tag_protections", map[string]any{"repo": full})["rules"], "rules"); len(rules) != 1 || rules[0]["pattern"] != "v*" {
		t.Errorf("tag rules = %v", rules)
	}
	call(t, "tag_protection_set", map[string]any{"repo": full, "id": id, "pattern": "release-*"})
	if rules := acctest.Rows(t, call(t, "tag_protections", map[string]any{"repo": full, "id": id})["rules"], "rules"); rules[0]["pattern"] != "release-*" {
		t.Errorf("changed = %v", rules)
	}
	call(t, "tag_protection_delete", map[string]any{"repo": full, "id": id, "confirm": true})
	holds(t, "gone", refused(t, "tag_protection_delete", map[string]any{"repo": full, "id": id, "confirm": true}), "it is not there")
}
