//go:build acceptance

package tools_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/forgejo-mcp/lib/testenv"
	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/go-kt/mcp/acctest"
)

// An account is made by the administrator, changed in every way an administrator can, given a second address that is then taken off, and
// deleted with what it made.
func TestAdminUsers(t *testing.T) {
	name := named(t, "user")
	_, _ = world.Forgejo.AdminDeleteUser(t.Context(), name, forgejo.AdminDeleteUserOptions{Purge: new(true)})

	holds(t, "a dry run", changes(t, call(t, "admin_user_create", map[string]any{"name": name, "email": name + "@example.com", "password": suite.Secret("it-user-password-1"), "dry_run": true})), "would make the user "+name)
	refused(t, "user_get", map[string]any{"user": name})

	// the password world.Another signs in with, so the test can act as them later
	made := call(t, "admin_user_create", map[string]any{"name": name, "email": name + "@example.com", "password": suite.Secret(name + "-password-123"), "must_change": false, "full_name": "It User"})
	suite.DeleteLaterIfThere(t, "admin_user_delete", map[string]any{"user": name, "purge": true, "confirm": true}, "no user")
	if user := acctest.Object(t, made["user"], "user"); user["login"] != name || user["full_name"] != "It User" {
		t.Errorf("made = %v", made)
	}
	if listed := names(call(t, "admin_user_list", map[string]any{"limit": 100}), "users", "login"); !slices.Contains(listed, name) {
		t.Errorf("listed = %v", listed)
	}
	holds(t, "made twice", refused(t, "admin_user_create", map[string]any{"name": name, "email": "other-" + name + "@example.com", "password": suite.Secret("it-user-password-1")}), name)

	for round := range 2 {
		out := call(t, "admin_user_edit", map[string]any{"user": name, "restricted": true, "location": "elsewhere"})
		if round == 1 && len(acctest.Texts(out["changes"])) != 0 {
			t.Errorf("edited again = %v", out)
		}
	}
	if got := call(t, "user_get", map[string]any{"user": name}); !acctest.BoolOf(got["restricted"]) || got["location"] != "elsewhere" {
		t.Errorf("edited = %v", got)
	}

	// Forgejo does not show these, so they are said every time and read from its database
	for range 2 {
		holds(t, "unseen", changes(t, call(t, "admin_user_edit", map[string]any{"user": name, "max_repos": 3, "make_orgs": false})), "stopped them making organizations", "set the most repositories they may own to 3")
	}
	if held, err := world.SQL(t.Context(), "select max_repo_creation, allow_create_organization from user where lower_name = '"+name+"';"); err != nil || strings.TrimSpace(held) != "3|0" {
		t.Errorf("held = %q, %v", held, err)
	}
	call(t, "admin_user_edit", map[string]any{"user": name, "active": false, "sign_in_blocked": true})
	call(t, "admin_user_edit", map[string]any{"user": name, "active": true, "sign_in_blocked": false})

	// a second address, added as them and taken off by the administrator
	someone, err := world.Another(t.Context(), name)
	if err == nil {
		suite.Secret(someone.Token)
		_, err = someone.Forgejo.UserAddEmail(t.Context(), forgejo.CreateEmailOption{Emails: []string{"second-" + name + "@example.com"}})
	}
	if err != nil {
		t.Fatal(err)
	}
	if emails := names(call(t, "admin_emails", map[string]any{"user": name}), "emails", "email"); !slices.Equal(acctest.Sorted(emails), []string{name + "@example.com", "second-" + name + "@example.com"}) {
		t.Errorf("their addresses = %v", emails)
	}
	if found := names(call(t, "admin_emails", map[string]any{"query": "second-" + name}), "emails", "user"); !slices.Equal(found, []string{name}) {
		t.Errorf("searched for = %v", found)
	}
	holds(t, "the first address", refused(t, "admin_email_delete", map[string]any{"user": name, "emails": []string{name + "@example.com"}, "confirm": true}), "cannot be taken off")
	call(t, "admin_email_delete", map[string]any{"user": name, "emails": []string{"second-" + name + "@example.com"}, "confirm": true})
	if emails := names(call(t, "admin_emails", map[string]any{"user": name}), "emails", "email"); len(emails) != 1 {
		t.Errorf("their addresses after = %v", emails)
	}
	call(t, "admin_user_edit", map[string]any{"user": name, "password": suite.Secret("it-user-password-2")})

	// renamed, and deleted with a repository of theirs
	call(t, "admin_user_edit", map[string]any{"user": name, "new_name": name + "-2"})
	suite.DeleteLaterIfThere(t, "admin_user_delete", map[string]any{"user": name + "-2", "purge": true, "confirm": true}, "no user")
	refused(t, "user_get", map[string]any{"user": name})
	if _, err := world.Forgejo.AdminCreateRepo(t.Context(), name+"-2", forgejo.CreateRepoOption{Name: "theirs"}); err != nil {
		t.Fatal(err)
	}
	if out := call(t, "admin_user_delete", map[string]any{"user": name + "-2", "purge": true}); !acctest.IsBool(out["dry_run"], true) {
		t.Errorf("without confirm = %v", out)
	}
	call(t, "admin_user_delete", map[string]any{"user": name + "-2", "purge": true, "confirm": true})
	refused(t, "user_get", map[string]any{"user": name + "-2"})
	refused(t, "repo_get", map[string]any{"repo": name + "-2/theirs"})
}

// The server's own: its scheduled tasks, the repositories on its disk it does not know of, and the flags it puts on repositories.
func TestAdminServer(t *testing.T) {
	tasks := names(call(t, "admin_cron_list", map[string]any{"limit": 100}), "tasks", "name")
	if !slices.Contains(tasks, "repo_health_check") {
		t.Fatalf("tasks = %v", tasks)
	}
	if out := call(t, "admin_cron_run", map[string]any{"task": "repo_health_check"}); !acctest.IsBool(out["dry_run"], true) {
		t.Errorf("without confirm = %v", out)
	}
	call(t, "admin_cron_run", map[string]any{"task": "repo_health_check", "confirm": true})
	holds(t, "a task there is not", refused(t, "admin_cron_run", map[string]any{"task": "no_such_task", "confirm": true}), "no_such_task")

	// two repositories on disk that Forgejo does not know of: one is taken on, one deleted
	adopt, drop := named(t, "adopt"), named(t, "drop")
	for _, name := range []string{adopt, drop} {
		_, _ = world.Forgejo.RepoDelete(t.Context(), acme, name)
		_, _ = world.Forgejo.AdminDeleteUnadoptedRepository(t.Context(), acme, name)
		if _, err := world.InServer(t.Context(), "git", "init", "-q", "--bare", testenv.GitPath(acme, name)); err != nil {
			t.Fatal(err)
		}
	}
	later := noCancel(t)
	t.Cleanup(func() {
		_, _ = world.Forgejo.RepoDelete(later, acme, adopt)
		_, _ = world.Forgejo.AdminDeleteUnadoptedRepository(later, acme, drop)
	})
	if found := acctest.Strs(t, call(t, "admin_unadopted_list", map[string]any{"pattern": acme + "/it-*"})["repos"], "repos"); !slices.Equal(acctest.Sorted(found), acctest.Sorted([]string{acme + "/" + adopt, acme + "/" + drop})) {
		t.Errorf("unadopted = %v", found)
	}
	call(t, "admin_unadopted_adopt", map[string]any{"repo": acme + "/" + adopt})
	call(t, "repo_get", map[string]any{"repo": acme + "/" + adopt})
	call(t, "admin_unadopted_delete", map[string]any{"repo": acme + "/" + drop, "confirm": true})
	if found := acctest.Texts(call(t, "admin_unadopted_list", map[string]any{"pattern": acme + "/it-*"})["repos"]); len(found) != 0 {
		t.Errorf("unadopted after = %v", found)
	}

	full := repoFor(t, "flags")
	call(t, "admin_repo_flags_set", map[string]any{"repo": full, "add": []string{"reviewed", "trusted"}})
	if flags := acctest.Strs(t, call(t, "admin_repo_flags", map[string]any{"repo": full})["flags"], "flags"); !slices.Equal(acctest.Sorted(flags), []string{"reviewed", "trusted"}) {
		t.Errorf("flags = %v", flags)
	}
	if one := call(t, "admin_repo_flags", map[string]any{"repo": full, "flag": "trusted"}); !acctest.BoolOf(one["has"]) {
		t.Errorf("whether it has one = %v", one)
	}
	call(t, "admin_repo_flags_set", map[string]any{"repo": full, "remove": []string{"trusted"}})
	call(t, "admin_repo_flags_set", map[string]any{"repo": full, "flags": []string{"replaced"}})
	if flags := acctest.Strs(t, call(t, "admin_repo_flags", map[string]any{"repo": full})["flags"], "flags"); !slices.Equal(flags, []string{"replaced"}) {
		t.Errorf("flags replaced = %v", flags)
	}
	call(t, "admin_repo_flags_set", map[string]any{"repo": full, "flags": []string{}})
	if flags := acctest.Texts(call(t, "admin_repo_flags", map[string]any{"repo": full})["flags"]); len(flags) != 0 {
		t.Errorf("flags after = %v", flags)
	}
}

// Quota rules and groups are made, put together and taken apart; what an owner uses and what takes the space is read.
func TestQuota(t *testing.T) {
	rule, group := named(t, "rule"), named(t, "group")

	call(t, "admin_quota_rule_set", map[string]any{"name": rule, "limit": 1 << 30, "subjects": []string{"size:repos:all"}})
	suite.DeleteLaterIfThere(t, "admin_quota_rule_delete", map[string]any{"name": rule, "confirm": true}, "no quota rule")
	call(t, "admin_quota_rule_set", map[string]any{"name": rule, "limit": 2 << 30})
	if got := acctest.Rows(t, call(t, "admin_quota_rules", map[string]any{"name": rule})["rules"], "rules"); acctest.NumOr0(got[0]["limit"]) != 2<<30 || !slices.Equal(acctest.Strs(t, got[0]["subjects"], "subjects"), []string{"size:repos:all"}) {
		t.Errorf("the rule = %v", got)
	}

	call(t, "admin_quota_group_create", map[string]any{"name": group, "rules": []string{rule}, "users": []string{bob}})
	suite.DeleteLaterIfThere(t, "admin_quota_group_delete", map[string]any{"name": group, "confirm": true}, "no quota group")
	got := acctest.Rows(t, call(t, "admin_quota_groups", map[string]any{"name": group})["groups"], "groups")
	if !slices.Equal(acctest.Strs(t, got[0]["users"], "users"), []string{bob}) || len(acctest.RowsOf(got[0]["rules"])) != 1 {
		t.Errorf("the group = %v", got)
	}
	if quota := call(t, "quota_get", map[string]any{"user": bob}); !slices.Contains(names(quota, "groups", "name"), group) {
		t.Errorf("bob's quota = %v", quota)
	}
	holds(t, "a subject for another user", refused(t, "quota_get", map[string]any{"user": bob, "subject": "size:repos:all"}), "Forgejo cannot check it for another user")
	// put in and taken out from the user's side, as well as the group's
	call(t, "admin_user_edit", map[string]any{"user": bob, "quota_groups": []string{}})
	if quota := call(t, "quota_get", map[string]any{"user": bob}); slices.Contains(names(quota, "groups", "name"), group) {
		t.Errorf("bob's quota out of the group = %v", quota)
	}
	call(t, "admin_user_edit", map[string]any{"user": bob, "quota_groups": []string{group}})
	if quota := call(t, "quota_get", map[string]any{"user": bob}); !slices.Contains(names(quota, "groups", "name"), group) {
		t.Errorf("bob's quota back in = %v", quota)
	}
	call(t, "admin_quota_group_set", map[string]any{"name": group, "remove_users": []string{bob}, "remove_rules": []string{rule}})
	got = acctest.Rows(t, call(t, "admin_quota_groups", map[string]any{"name": group})["groups"], "groups")
	if got[0]["users"] != nil || len(acctest.RowsOf(got[0]["rules"])) != 0 {
		t.Errorf("the group emptied = %v", got)
	}
	call(t, "admin_quota_group_delete", map[string]any{"name": group, "confirm": true})
	call(t, "admin_quota_rule_delete", map[string]any{"name": rule, "confirm": true})
	if rules := names(call(t, "admin_quota_rules", nil), "rules", "name"); slices.Contains(rules, rule) {
		t.Errorf("rules after = %v", rules)
	}

	if mine := call(t, "quota_get", map[string]any{"subject": "size:all"}); !acctest.BoolOf(mine["within"]) || mine["of"] != world.User {
		t.Errorf("the administrator's = %v", mine)
	}
	repoFor(t, "used")
	if !acctest.Eventually(func() bool {
		return acctest.NumOr0(acctest.Object(t, call(t, "quota_get", map[string]any{"org": acme})["used"], "used")["repos_public"]) > 0
	}) {
		t.Error("acme's repository takes no room")
	}
	for _, kind := range []string{"attachments", "packages", "artifacts"} {
		call(t, "quota_items", map[string]any{"kind": kind, "org": acme})
	}
	holds(t, "a kind there is not", refused(t, "quota_items", map[string]any{"kind": "music"}), "music")
}

// Someone else's comment reaches the token's user as a notification, which is read, marked and pinned.
func TestNotifications(t *testing.T) {
	if bobs == nil {
		t.Skip("no second user")
	}
	full := repoFor(t, "notifications")
	owner, name, _ := strings.Cut(full, "/")
	number := acctest.Object(t, call(t, "issue_create", map[string]any{"repo": full, "title": "tell me"})["issue"], "issue")["number"]
	if _, err := bobs.Forgejo.IssueCreateComment(t.Context(), owner, name, int64(acctest.NumOr0(number)), forgejo.CreateIssueCommentOption{Body: "told"}); err != nil {
		t.Fatal(err)
	}

	var id any
	if !acctest.Eventually(func() bool {
		rows := acctest.RowsOf(call(t, "notification_list", map[string]any{"repo": full})["notifications"])
		if len(rows) > 0 {
			id = rows[0]["id"]
		}

		return id != nil
	}) {
		t.Fatal("no notification came")
	}

	call(t, "notification_mark", map[string]any{"id": id, "to": "pinned"})
	if pinned := acctest.Rows(t, call(t, "notification_list", map[string]any{"id": id})["notifications"], "notifications"); !acctest.BoolOf(pinned[0]["pinned"]) {
		t.Errorf("pinned = %v", pinned)
	}
	call(t, "notification_mark", map[string]any{"id": id, "to": "read"})
	if unread := acctest.RowsOf(call(t, "notification_list", map[string]any{"repo": full})["notifications"]); len(unread) != 0 {
		t.Errorf("unread after = %v", unread)
	}
	if read := acctest.RowsOf(call(t, "notification_list", map[string]any{"repo": full, "status": []string{"read"}})["notifications"]); len(read) != 1 {
		t.Errorf("read = %v", read)
	}
	call(t, "notification_mark", map[string]any{"repo": full, "status": []string{"read"}, "to": "unread"})
	if unread := acctest.RowsOf(call(t, "notification_list", map[string]any{"repo": full})["notifications"]); len(unread) != 1 {
		t.Errorf("unread again = %v", unread)
	}
	// every repository's at once
	call(t, "notification_mark", nil)
	if unread := acctest.RowsOf(call(t, "notification_list", map[string]any{"repo": full})["notifications"]); len(unread) != 0 {
		t.Errorf("unread after all are marked = %v", unread)
	}
}

// What every server offers whoever asks: its version and settings, and the templates a new repository starts from.
func TestServerAndTemplates(t *testing.T) {
	info := call(t, "server_info", nil)
	if info["user"] != world.User || !acctest.BoolOf(info["admin"]) || !strings.HasPrefix(acctest.Str(info["version"]), "15.") || acctest.NumOr0(info["max_page"]) != 50 {
		t.Errorf("server_info = %v", info)
	}

	if ignores := names(call(t, "template_list", map[string]any{"kind": "gitignore"}), "templates", "name"); !slices.Contains(ignores, "Go") {
		t.Errorf("gitignore templates = %v", ignores)
	}
	mit := acctest.Rows(t, call(t, "template_list", map[string]any{"kind": "license", "name": "MIT"})["templates"], "templates")
	if !strings.HasPrefix(acctest.Str(mit[0]["text"]), "MIT License") {
		t.Errorf("the MIT license = %v", mit)
	}
	holds(t, "a kind there is not", refused(t, "template_list", map[string]any{"kind": "readme"}), "gitignore or license")
}
