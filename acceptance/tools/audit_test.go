//go:build acceptance

package tools_test

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/katbyte/forgejo-mcp/lib/testenv"
	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/go-kt/mcp/acctest"
)

// scopedAudits is every audit that can be narrowed to one owner, in the order audit_all runs them.
var scopedAudits = []string{"audit_mirrors", "audit_actions", "audit_hooks", "audit_quota", "audit_pulls", "audit_protections", "audit_access", "audit_repos", "audit_branches"}

// audited is what an audit found, by where it is, what it is and what was found, as "acme/tools #3 stale_pull", and its whole answer.
func audited(t *testing.T, tool string, args map[string]any) (found map[string]map[string]any, out map[string]any) {
	t.Helper()

	out = call(t, tool, args)
	found = map[string]map[string]any{}
	for _, row := range acctest.RowsOf(out["findings"]) {
		where := acctest.Str(row["repo"]) + acctest.Str(row["owner"])
		found[strings.TrimSpace(where+" "+acctest.Str(row["name"]))+" "+acctest.Str(row["check"])] = row
	}
	if acctest.NumOr0(out["total"]) != len(found) || out["failed"] != nil {
		t.Errorf("%s: total %v for %d findings, failed %v", tool, out["total"], len(found), out["failed"])
	}

	return found, out
}

// sql runs a statement on the server's database, to make something look as old as an audit needs it to be.
func sql(t *testing.T, statement string) {
	t.Helper()

	if _, err := world.SQL(t.Context(), statement); err != nil {
		t.Fatalf("%s: %v", statement, err)
	}
}

// daysAgo is a time so many days before now, as the database holds it.
func daysAgo(days int) string {
	return strconv.FormatInt(time.Now().Add(-time.Duration(days)*24*time.Hour).Unix(), 10)
}

// dropOrg deletes an organization the audit test made, with its repositories, the folder it left on disk and its packages.
func dropOrg(ctx context.Context, org string) {
	repos, _ := world.Forgejo.OrgListRepos(ctx, org, forgejo.OrgListReposOptions{Limit: new(50)})
	for i := range repos.Answer {
		_, _ = world.Forgejo.RepoDelete(ctx, org, repos.Answer[i].Name)
	}
	_, _ = world.Forgejo.AdminDeleteUnadoptedRepository(ctx, org, "lost")
	_, _ = world.Forgejo.OrgDelete(ctx, org)
}

// An organization is given one of each thing the audits look for, each audit narrowed to it finds its own and nothing it should not, each is put
// right with the tool its audit names, and then every audit finds nothing there.
func TestAudits(t *testing.T) {
	if world == nil {
		t.Skip(testenv.NotConfigured)
	}
	org := named(t, "org")
	work, old, empty := org+"/work", org+"/old", org+"/empty"
	dropOrg(t.Context(), org)
	later := noCancel(t)
	t.Cleanup(func() { dropOrg(later, org) })
	call(t, "org_create", map[string]any{"name": org})
	owner := map[string]any{"owner": org}

	// before anything is in it, nothing is found, and each audit says it looked at nothing
	for _, tool := range scopedAudits {
		if found, out := audited(t, tool, owner); len(found) != 0 || (tool != "audit_quota" && tool != "audit_actions" && tool != "audit_hooks" && acctest.NumOr0(out["checked"]) != 0) {
			t.Errorf("%s of an empty organization = %v", tool, out)
		}
	}

	// the repositories: one worked in, one left a year, one never pushed to, and a folder on disk Forgejo does not know of
	for _, name := range []string{"work", "old"} {
		call(t, "repo_create", map[string]any{"name": name, "owner": org, "init": true, "default_branch": "main"})
	}
	call(t, "repo_create", map[string]any{"name": "empty", "owner": org})
	if _, err := world.InServer(t.Context(), "git", "init", "-q", "--bare", testenv.GitPath(org, "lost")); err != nil {
		t.Fatal(err)
	}

	// in work: two workflows that no runner takes, a branch last changed two years ago, a pull request that conflicts and one left alone
	write(t, work, "main", map[string]string{
		".forgejo/workflows/fail.yml": "on: [workflow_dispatch]\njobs:\n  it:\n    runs-on: nothing-has-this\n    steps:\n      - run: exit 1\n",
		".forgejo/workflows/wait.yml": "on: [workflow_dispatch]\njobs:\n  it:\n    runs-on: nothing-has-this\n    steps:\n      - run: echo it\n",
	})
	long := forgejo.Time{Time: time.Now().AddDate(-2, 0, 0)}
	if _, err := world.Forgejo.RepoChangeFiles(t.Context(), org, "work", forgejo.ChangeFilesOptions{Branch: "main", NewBranch: "forgotten", Message: "long ago", Dates: &forgejo.CommitDateOptions{Author: long, Committer: long}, Files: []forgejo.ChangeFileOperation{{Operation: "create", Path: "old.md", Content: "b2xk"}}}); err != nil {
		t.Fatal(err)
	}
	call(t, "branch_create", map[string]any{"repo": work, "branch": "clash", "from": "main"})
	call(t, "branch_create", map[string]any{"repo": work, "branch": "slow", "from": "main"})
	write(t, work, "clash", map[string]string{"same.txt": "theirs\n"})
	write(t, work, "main", map[string]string{"same.txt": "ours\n"})
	write(t, work, "slow", map[string]string{"slow.txt": "slow\n"})
	clash := acctest.NumOr0(acctest.Object(t, call(t, "pull_create", map[string]any{"repo": work, "head": "clash", "title": "clashes"})["pull"], "pull")["number"])
	slow := acctest.NumOr0(acctest.Object(t, call(t, "pull_create", map[string]any{"repo": work, "head": "slow", "title": "left alone"})["pull"], "pull")["number"])

	// who and what may reach it: a deploy key that can push, and bob, from outside the organization, as an administrator
	key, err := testenv.SSHKey("audit")
	if err != nil {
		t.Fatal(err)
	}
	deployKey := acctest.Object(t, call(t, "repo_key_add", map[string]any{"repo": work, "title": "pushes", "key": key, "writable": true})["key"], "key")
	call(t, "repo_collaborator_set", map[string]any{"repo": work, "user": bob, "permission": "admin"})

	// webhooks: one switched off, and one that would send over plain http to another machine; it is for releases, which work never has, so it
	// sends nothing, and its address is one kept for examples that leads nowhere
	off := acctest.Object(t, call(t, "hook_create", map[string]any{"repo": work, "url": nowhere + "off", "active": false})["hook"], "hook")
	plain := acctest.Object(t, call(t, "hook_create", map[string]any{"repo": work, "url": "http://192.0.2.1:9/hook", "events": []string{"release"}})["hook"], "hook")

	// mirrors: a pull mirror never brought up to date by itself, one long behind, and a push mirror to where nothing listens
	call(t, "repo_migrate", map[string]any{"from": insideURL(work), "name": "copy-off", "owner": org, "mirror": true, "mirror_interval": "0"})
	call(t, "repo_migrate", map[string]any{"from": insideURL(work), "name": "copy-late", "owner": org, "mirror": true, "mirror_interval": "10m"})
	call(t, "repo_push_mirror_add", map[string]any{"repo": work, "to": nowhere + "nowhere.git", "interval": "8h"})
	holds(t, "a push to where nothing listens", refused(t, "repo_push_mirror_sync", map[string]any{"repo": work}), "Could not connect to server")

	// Actions: a runner that never connected, a workflow whose run failed, a run waiting two hours, and one waiting as long for approval
	runner := acctest.Object(t, call(t, "action_runner_register", map[string]any{"org": org, "name": "it-audit-runner"})["runner"], "runner")
	call(t, "action_dispatch", map[string]any{"repo": work, "workflow": "fail.yml", "ref": "main"})
	call(t, "action_dispatch", map[string]any{"repo": work, "workflow": "wait.yml", "ref": "main"})
	call(t, "action_dispatch", map[string]any{"repo": work, "workflow": "wait.yml", "ref": "main"})
	putPackage(t, org, "it-audit-pkg", "1.0.0")

	// made to look as old as each audit needs: Forgejo sets these times itself, so the database is changed behind it
	repoID := func(name string) string {
		return "(select id from repository where owner_name = '" + org + "' and lower_name = '" + name + "')"
	}
	sql(t, "update action_run set status = 2 where repo_id = "+repoID("work")+" and workflow_id = 'fail.yml';")
	sql(t, "update action_run set created = "+strconv.FormatInt(time.Now().Add(-2*time.Hour).Unix(), 10)+" where repo_id = "+repoID("work")+" and workflow_id = 'wait.yml';")
	sql(t, "update action_run set need_approval = 1 where id = (select max(id) from action_run where repo_id = "+repoID("work")+" and workflow_id = 'wait.yml');")
	sql(t, "update mirror set updated_unix = "+daysAgo(2)+" where repo_id = "+repoID("copy-late")+";")
	sql(t, "update issue set updated_unix = "+daysAgo(100)+" where repo_id = "+repoID("work")+" and `index` = "+strconv.Itoa(slow)+";")
	sql(t, "update repository set updated_unix = "+daysAgo(400)+" where id = "+repoID("old")+";")
	sql(t, "update repository set created_unix = "+daysAgo(10)+" where id = "+repoID("empty")+";")

	// a quota that is over, on its packages, and one nearly reached, on its repositories, whose size settles once the mirrors are made
	over, near := named(t, "over"), named(t, "near")
	call(t, "admin_quota_rule_set", map[string]any{"name": over, "limit": 1, "subjects": []string{"size:assets:packages:all"}})
	suite.DeleteLaterIfThere(t, "admin_quota_rule_delete", map[string]any{"name": over, "confirm": true}, "no quota rule")
	call(t, "admin_quota_rule_set", map[string]any{"name": near, "limit": 1 << 30, "subjects": []string{"size:repos:public"}})
	suite.DeleteLaterIfThere(t, "admin_quota_rule_delete", map[string]any{"name": near, "confirm": true}, "no quota rule")
	call(t, "admin_quota_group_create", map[string]any{"name": org, "rules": []string{over, near}, "users": []string{org}})
	suite.DeleteLaterIfThere(t, "admin_quota_group_delete", map[string]any{"name": org, "confirm": true}, "no quota group")
	var quota map[string]map[string]any
	if !acctest.Eventually(func() bool {
		used := acctest.NumOr0(acctest.Object(t, call(t, "quota_get", map[string]any{"org": org})["used"], "used")["repos_public"])
		call(t, "admin_quota_rule_set", map[string]any{"name": near, "limit": int64(used) + int64(used)/20 + 1})
		quota, _ = audited(t, "audit_quota", owner)

		return quota[org+" size:repos:public near_quota"] != nil
	}) {
		t.Errorf("the nearly reached quota was never found: %v", quota)
	}
	if quota[org+" size:assets:packages:all over_quota"] == nil || len(quota) != 2 {
		t.Errorf("the quota over its limit = %v", quota)
	}

	// what is broken now
	var mirrors map[string]map[string]any
	if !acctest.Eventually(func() bool {
		mirrors, _ = audited(t, "audit_mirrors", owner)

		return len(mirrors) == 3
	}) {
		t.Errorf("mirrors = %v", mirrors)
	}
	for _, want := range []string{org + "/copy-off " + org + "/copy-off mirror_sync_off", org + "/copy-late " + org + "/copy-late mirror_behind"} {
		if mirrors[want] == nil {
			t.Errorf("mirrors has no %s: %v", want, mirrors)
		}
	}
	var pushMirror string
	for k, f := range mirrors {
		if f["check"] == "push_mirror_failing" && strings.HasPrefix(k, work+" ") {
			pushMirror = acctest.Str(f["name"])
		}
	}
	if pushMirror == "" {
		t.Errorf("the failing push mirror was not found: %v", mirrors)
	}

	actions, _ := audited(t, "audit_actions", owner)
	for _, want := range []string{work + " fail.yml workflow_failing", work + " wait.yml run_waiting", work + " wait.yml run_needs_approval", org + " it-audit-runner runner_offline"} {
		if actions[want] == nil {
			t.Errorf("actions has no %s: %v", want, actions)
		}
	}
	if found := actions[org+" it-audit-runner runner_offline"]; acctest.NumOr0(found["id"]) != acctest.NumOr0(runner["id"]) || len(actions) != 4 {
		t.Errorf("the runner = %v", found)
	}

	hooks, _ := audited(t, "audit_hooks", owner)
	if hooks[work+" "+nowhere+"off hook_off"] == nil || hooks[work+" http://192.0.2.1:9/hook hook_plain_http"] == nil || len(hooks) != 2 {
		t.Errorf("hooks = %v", hooks)
	}

	// what is at risk
	var pulls map[string]map[string]any
	if !acctest.Eventually(func() bool {
		pulls, _ = audited(t, "audit_pulls", owner)

		// Forgejo calls a pull request not mergeable while it is still checking it, so the one that does not conflict is waited for too
		return pulls[fmt.Sprintf("%s #%d not_mergeable", work, clash)] != nil && pulls[fmt.Sprintf("%s #%d not_mergeable", work, slow)] == nil
	}) {
		t.Errorf("the pull request that conflicts was not found alone: %v", pulls)
	}
	if pulls[fmt.Sprintf("%s #%d stale_pull", work, slow)] == nil || len(pulls) != 2 {
		t.Errorf("pulls = %v", pulls)
	}

	protections, _ := audited(t, "audit_protections", owner)
	if protections[work+" main default_branch_unprotected"] == nil || protections[old+" main default_branch_unprotected"] == nil || len(protections) != 2 {
		t.Errorf("protections, with no empty repository or mirror = %v", protections)
	}

	access, _ := audited(t, "audit_access", owner)
	if access[work+" "+bob+" collaborator_admin"] == nil || access[work+" "+bob+" outside_collaborator"] == nil || access[work+" "+acctest.Str(deployKey["fingerprint"])+" deploy_key_writes"] == nil || len(access) != 3 {
		t.Errorf("access = %v", access)
	}

	// what is only untidy
	repos, _ := audited(t, "audit_repos", owner)
	if repos[empty+" "+empty+" empty"] == nil || repos[old+" "+old+" untouched"] == nil || repos[org+" "+org+"/lost unadopted"] == nil || len(repos) != 3 {
		t.Errorf("repos = %v", repos)
	}
	branches, _ := audited(t, "audit_branches", owner)
	if branches[work+" forgotten stale_branch"] == nil || len(branches) != 1 {
		t.Errorf("branches = %v", branches)
	}

	// every one at once counts what each found
	all := call(t, "audit_all", owner)
	counted := map[string]map[string]any{}
	for _, row := range acctest.Rows(t, all["audits"], "audits") {
		counted[acctest.Str(row["audit"])] = row
	}
	for _, tool := range scopedAudits {
		if acctest.NumOr0(counted[tool]["findings"]) == 0 {
			t.Errorf("audit_all counts nothing for %s: %v", tool, counted[tool])
		}
	}
	if !strings.Contains(acctest.Str(counted["audit_users"]["note"]), "whole server") {
		t.Errorf("audit_users narrowed to one owner = %v", counted["audit_users"])
	}

	// each put right with the tool its audit names
	call(t, "repo_delete", map[string]any{"repo": org + "/copy-off", "confirm": true})
	call(t, "repo_delete", map[string]any{"repo": org + "/copy-late", "confirm": true})
	call(t, "repo_push_mirror_delete", map[string]any{"repo": work, "name": pushMirror, "confirm": true})
	call(t, "action_runner_delete", map[string]any{"org": org, "id": runner["id"], "confirm": true})
	call(t, "repo_edit", map[string]any{"repo": work, "actions": false})
	call(t, "hook_delete", map[string]any{"repo": work, "id": off["id"], "confirm": true})
	call(t, "hook_delete", map[string]any{"repo": work, "id": plain["id"], "confirm": true})
	call(t, "admin_quota_group_delete", map[string]any{"name": org, "confirm": true})
	call(t, "pull_edit", map[string]any{"repo": work, "number": clash, "closed": true})
	call(t, "pull_edit", map[string]any{"repo": work, "number": slow, "closed": true})
	call(t, "branch_protection_set", map[string]any{"repo": work, "rule": "main"})
	call(t, "repo_edit", map[string]any{"repo": old, "archived": true})
	call(t, "repo_key_delete", map[string]any{"repo": work, "id": deployKey["id"], "confirm": true})
	call(t, "repo_collaborator_remove", map[string]any{"repo": work, "user": bob, "confirm": true})
	call(t, "repo_delete", map[string]any{"repo": empty, "confirm": true})
	call(t, "admin_unadopted_delete", map[string]any{"repo": org + "/lost", "confirm": true})
	call(t, "branch_delete", map[string]any{"repo": work, "branch": "forgotten", "confirm": true})

	after := call(t, "audit_all", owner)
	if acctest.NumOr0(after["total"]) != 0 || after["note"] != nil {
		t.Errorf("audit_all once all is put right = %v", after)
	}
}

// Accounts worth a second look are found across the whole server: one never activated, one made long ago that never signed in, one that has not
// signed in for over a year, and the administrators.
func TestAuditUsers(t *testing.T) {
	if world == nil {
		t.Skip(testenv.NotConfigured)
	}
	asleep, never, dormant := named(t, "asleep"), named(t, "never"), named(t, "dormant")
	for _, name := range []string{asleep, never, dormant} {
		_, _ = world.Forgejo.AdminDeleteUser(t.Context(), name, forgejo.AdminDeleteUserOptions{Purge: new(true)})
		call(t, "admin_user_create", map[string]any{"name": name, "email": name + "@example.com", "password": suite.Secret(name + "-password-123"), "must_change": false})
		suite.DeleteLaterIfThere(t, "admin_user_delete", map[string]any{"user": name, "purge": true, "confirm": true}, "no user")
	}
	call(t, "admin_user_edit", map[string]any{"user": asleep, "active": false})
	sql(t, "update user set created_unix = "+daysAgo(400)+" where lower_name = '"+never+"';")
	sql(t, "update user set created_unix = "+daysAgo(800)+", last_login_unix = "+daysAgo(400)+" where lower_name = '"+dormant+"';")

	found, _ := audited(t, "audit_users", nil)
	for _, want := range []string{asleep + " not_activated", never + " never_signed_in", dormant + " dormant", world.User + " admin"} {
		if found[want] == nil {
			t.Errorf("users has no %s: %v", want, found)
		}
	}
	if found[bob+" admin"] != nil || found[asleep+" never_signed_in"] != nil {
		t.Errorf("found what is not so: %v", found)
	}
	// a shorter time makes more of them old enough
	if shorter, _ := audited(t, "audit_users", map[string]any{"days": 1}); shorter[never+" never_signed_in"] == nil {
		t.Errorf("with a day = %v", shorter)
	}

	for _, name := range []string{asleep, never, dormant} {
		call(t, "admin_user_delete", map[string]any{"user": name, "purge": true, "confirm": true})
	}
	found, _ = audited(t, "audit_users", nil)
	for k := range found {
		if strings.HasPrefix(k, named(t, "")) {
			t.Errorf("found after they were deleted: %s", k)
		}
	}
	if !slices.ContainsFunc(acctest.RowsOf(call(t, "audit_users", nil)["findings"]), func(f map[string]any) bool { return f["name"] == world.User }) {
		t.Error("the administrator is no longer found")
	}
}
