//go:build acceptance

package tools_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/go-kt/mcp/acctest"
)

// A repository is made, found, changed and deleted, and each change is read back from Forgejo rather than taken from the answer to it.
func TestRepoMadeChangedAndDeleted(t *testing.T) {
	name := named(t, "it")
	full := acme + "/" + name
	_, _ = world.Forgejo.RepoDelete(t.Context(), acme, name)

	dry := call(t, "repo_create", map[string]any{"name": name, "owner": acme, "dry_run": true})
	holds(t, "a dry run", changes(t, dry), "would make "+full)
	holds(t, "not made by a dry run", refused(t, "repo_get", map[string]any{"repo": full}), "there is no repository "+full)

	made := call(t, "repo_create", map[string]any{"name": name, "owner": acme, "description": "made by a test", "init": true, "default_branch": "main", "license": "MIT", "gitignores": "Go", "labels": "Default"})
	suite.DeleteLaterIfThere(t, "repo_delete", map[string]any{"repo": full, "confirm": true}, "no repository")
	if repo := acctest.Object(t, made["repo"], "repo"); repo["repo"] != full || repo["default_branch"] != "main" || !acctest.BoolOf(repo["can_admin"]) {
		t.Errorf("made = %v", made)
	}
	// what it was made with is in it
	if files := names(call(t, "file_list", map[string]any{"repo": full}), "entries", "name"); !slices.Contains(files, "LICENSE") || !slices.Contains(files, ".gitignore") || !slices.Contains(files, "README.md") {
		t.Errorf("its files = %v", files)
	}
	if labels := names(call(t, "label_list", map[string]any{"repo": full}), "labels", "name"); !slices.Contains(labels, "bug") {
		t.Errorf("its labels = %v", labels)
	}
	holds(t, "made twice", refused(t, "repo_create", map[string]any{"name": name, "owner": acme}), "already")

	// found by its name, its number and among its owner's
	got := call(t, "repo_get", map[string]any{"repo": full})
	if got["description"] != "made by a test" || got["owner"] != acme {
		t.Errorf("read = %v", got)
	}
	if byNumber := call(t, "repo_get", map[string]any{"repo": acctest.NumOr0(got["id"])}); byNumber["repo"] != full {
		t.Errorf("by its number = %v", byNumber)
	}
	if listed := names(call(t, "repo_list", map[string]any{"owner": acme, "limit": 50}), "repos", "repo"); !slices.Contains(listed, full) {
		t.Errorf("acme's = %v", listed)
	}
	if found := names(call(t, "repo_search", map[string]any{"query": name}), "repos", "repo"); !slices.Equal(found, []string{full}) {
		t.Errorf("searched for = %v", found)
	}

	for round := range 2 {
		edited := call(t, "repo_edit", map[string]any{"repo": full, "description": "changed", "website": "https://example.com", "wiki": false, "allow_squash": false, "default_merge_style": "rebase", "private": true})
		now := call(t, "repo_get", map[string]any{"repo": full})
		if now["description"] != "changed" || now["website"] != "https://example.com" || !acctest.BoolOf(now["private"]) || now["default_merge_style"] != "rebase" {
			t.Errorf("round %d: read back after %v = %v", round, changes(t, edited), now)
		}
		if units := acctest.Strs(t, now["units"], "units"); slices.Contains(units, "wiki") {
			t.Errorf("round %d: the wiki is still on: %v", round, units)
		}
		if styles := acctest.Strs(t, now["merge_styles"], "merge_styles"); slices.Contains(styles, "squash") {
			t.Errorf("round %d: squash is still allowed: %v", round, styles)
		}
		// the second time there is nothing to change, and it says so
		if round == 1 && len(acctest.Texts(edited["changes"])) != 0 {
			t.Errorf("edited again = %v", edited)
		}
	}

	// archived, it says so, and a change is refused until it is not
	call(t, "repo_edit", map[string]any{"repo": full, "archived": true})
	if !acctest.BoolOf(call(t, "repo_get", map[string]any{"repo": full})["archived"]) {
		t.Error("not archived")
	}
	refused(t, "file_write", map[string]any{"repo": full, "path": "a.txt", "content": "a"})
	call(t, "repo_edit", map[string]any{"repo": full, "archived": false})

	// a rename leaves the old name pointing at the new one, which the tools follow and say
	call(t, "repo_edit", map[string]any{"repo": full, "name": name + "-renamed"})
	suite.DeleteLaterIfThere(t, "repo_delete", map[string]any{"repo": full + "-renamed", "confirm": true}, "no repository")
	holds(t, "by its old name", refused(t, "repo_get", map[string]any{"repo": full}), "it has moved to "+full+"-renamed")
	call(t, "repo_edit", map[string]any{"repo": full + "-renamed", "name": name})

	// deleting asks first
	if out := call(t, "repo_delete", map[string]any{"repo": full}); !acctest.IsBool(out["deleted"], false) || !strings.HasPrefix(strings.Join(acctest.Texts(out["would_go"]), "; "), "the repository "+full+", ") {
		t.Errorf("without confirm = %v", out)
	}
	call(t, "repo_get", map[string]any{"repo": full})
	if out := call(t, "repo_delete", map[string]any{"repo": full, "confirm": true}); !acctest.BoolOf(out["deleted"]) {
		t.Errorf("deleted = %v", out)
	}
	holds(t, "gone", refused(t, "repo_get", map[string]any{"repo": full}), "there is no repository "+full+", or the token's user cannot see it")
}

// What a repository says about itself and who follows it.
func TestRepoInfo(t *testing.T) {
	full := repoFor(t, "info")
	write(t, full, "main", map[string]string{"main.go": "package main\n\nfunc main() {}\n", ".editorconfig": "root = true\n\n[*.go]\nindent_style = tab\n"})

	// the languages are worked out in the background after a push
	if !acctest.Eventually(func() bool {
		return len(acctest.RowsOf(call(t, "repo_languages", map[string]any{"repo": full})["languages"])) > 0
	}) {
		t.Error("no languages were worked out")
	}
	if settings := acctest.Object(t, call(t, "repo_editorconfig", map[string]any{"repo": full, "path": "main.go"})["settings"], "settings"); settings["indent_style"] != "tab" {
		t.Errorf("the editorconfig of main.go = %v", settings)
	}

	topics := call(t, "repo_topics_set", map[string]any{"repo": full, "topics": []string{"tools", "testing"}})
	if got := acctest.Strs(t, topics["topics"], "topics"); !slices.Equal(acctest.Sorted(got), []string{"testing", "tools"}) {
		t.Errorf("topics = %v", topics)
	}
	call(t, "repo_topics_set", map[string]any{"repo": full, "add_topics": []string{"more"}, "remove_topics": []string{"testing"}})
	if got := acctest.Strs(t, call(t, "repo_get", map[string]any{"repo": full})["topics"], "topics"); !slices.Equal(acctest.Sorted(got), []string{"more", "tools"}) {
		t.Errorf("topics read back = %v", got)
	}
	if found := acctest.RowsOf(call(t, "topic_search", map[string]any{"query": "tools"})["topics"]); len(found) == 0 {
		t.Error("the topic is not found")
	}

	// a star and a watch, each said, read back, and taken away
	for _, c := range []struct{ tool, list, mine string }{{"repo_star", "repo_stargazers", "repo_starred"}, {"repo_watch", "repo_watchers", "repo_watched"}} {
		call(t, c.tool, map[string]any{"repo": full, "on": false})
		if out := call(t, c.tool, map[string]any{"repo": full}); acctest.BoolOf(out["on"]) {
			t.Errorf("%s with neither, before = %v", c.tool, out)
		}
		if out := call(t, c.tool, map[string]any{"repo": full, "on": true}); !acctest.BoolOf(out["on"]) || len(acctest.Texts(out["changes"])) != 1 {
			t.Errorf("%s on = %v", c.tool, out)
		}
		if users := names(call(t, c.list, map[string]any{"repo": full}), "users", "login"); !slices.Contains(users, world.User) {
			t.Errorf("%s = %v", c.list, users)
		}
		if repos := names(call(t, c.mine, map[string]any{"limit": 100}), "repos", "repo"); !slices.Contains(repos, full) {
			t.Errorf("%s = %v", c.mine, repos)
		}
		if out := call(t, c.tool, map[string]any{"repo": full, "on": false}); acctest.BoolOf(out["on"]) {
			t.Errorf("%s off = %v", c.tool, out)
		}
	}

	if perm := call(t, "repo_permission", map[string]any{"repo": full, "user": bob}); perm["permission"] != "read" {
		t.Errorf("bob's permission = %v", perm)
	}
	if done := acctest.RowsOf(call(t, "repo_activity", map[string]any{"repo": full})["activity"]); len(done) == 0 {
		t.Error("no activity")
	}

	// the whole repository as a file, saved where it is asked to be
	to := filepath.Join(t.TempDir(), "repo.zip")
	saved := call(t, "repo_archive", map[string]any{"repo": full, "to": to})
	head := make([]byte, 2)
	if f, err := os.Open(to); err != nil { //nolint:gosec // G304: the file the test asked for
		t.Errorf("not saved: %v, %v", err, saved)
	} else {
		_, _ = f.Read(head)
		_ = f.Close()
	}
	if string(head) != "PK" || acctest.NumOr0(saved["bytes"]) == 0 {
		t.Errorf("the archive = %v, starting %q", saved, head)
	}
	holds(t, "an archive kept already", refused(t, "repo_archive", map[string]any{"repo": full, "to": to}), "already")

	png := filepath.Join(t.TempDir(), "dot.png")
	if err := os.WriteFile(png, dotPNG, 0o600); err != nil {
		t.Fatal(err)
	}
	holds(t, "a picture", changes(t, call(t, "repo_avatar_set", map[string]any{"repo": full, "from": png})), "gave "+full+" the picture")
	holds(t, "no picture", changes(t, call(t, "repo_avatar_delete", map[string]any{"repo": full, "confirm": true})), "took away the picture")
}

// dotPNG is a picture of one pixel, for the tools that set one.
var dotPNG = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\rIDATx\x9cc\xf8\xcf\xc0\xf0\x1f\x00\x05\x00\x01\xff\x89\x99=\x1d\x00\x00\x00\x00IEND\xaeB`\x82")

// A fork is made, falls behind its parent, and is brought up to date.
func TestRepoForkedAndSynced(t *testing.T) {
	parent := repoFor(t, "parent")
	fork := world.User + "/" + named(t, "fork")
	_, _ = world.Forgejo.RepoDelete(t.Context(), world.User, named(t, "fork"))

	made := call(t, "repo_fork", map[string]any{"repo": parent, "name": named(t, "fork")})
	suite.DeleteLaterIfThere(t, "repo_delete", map[string]any{"repo": fork, "confirm": true}, "no repository")
	if repo := acctest.Object(t, made["repo"], "repo"); repo["repo"] != fork || repo["parent"] != parent || !acctest.BoolOf(repo["fork"]) {
		t.Errorf("forked = %v", made)
	}
	if forks := names(call(t, "repo_forks", map[string]any{"repo": parent}), "repos", "repo"); !slices.Equal(forks, []string{fork}) {
		t.Errorf("its forks = %v", forks)
	}
	if status := call(t, "repo_fork_status", map[string]any{"repo": fork}); acctest.NumOr0(status["behind"]) != 0 {
		t.Errorf("fresh = %v", status)
	}
	if out := call(t, "repo_fork_sync", map[string]any{"repo": fork}); out["note"] != "it is up to date" {
		t.Errorf("syncing one up to date = %v", out)
	}

	head := write(t, parent, "main", map[string]string{"new.md": "new\n"})
	if status := call(t, "repo_fork_status", map[string]any{"repo": fork}); acctest.NumOr0(status["behind"]) != 1 || !acctest.BoolOf(status["can_sync"]) || status["parent_commit"] != head {
		t.Errorf("behind = %v", status)
	}
	if dry := call(t, "repo_fork_sync", map[string]any{"repo": fork, "dry_run": true}); len(acctest.Texts(dry["changes"])) != 1 {
		t.Errorf("a dry run = %v", dry)
	}
	call(t, "repo_fork_sync", map[string]any{"repo": fork})
	if branch := call(t, "branch_get", map[string]any{"repo": fork, "branch": "main"}); branch["commit"] != head {
		t.Errorf("after the sync its main = %v, want %s", branch, head)
	}
	// a branch other than the default, named
	call(t, "branch_create", map[string]any{"repo": parent, "branch": "side"})
	call(t, "branch_create", map[string]any{"repo": fork, "branch": "side"})
	side := write(t, parent, "side", map[string]string{"side.md": "side\n"})
	call(t, "repo_fork_sync", map[string]any{"repo": fork, "branch": "side"})
	if branch := call(t, "branch_get", map[string]any{"repo": fork, "branch": "side"}); branch["commit"] != side {
		t.Errorf("after the sync its side = %v, want %s", branch, side)
	}
	holds(t, "not a fork", refused(t, "repo_fork_status", map[string]any{"repo": parent}), "is no fork")
}

// A template makes a repository like itself.
func TestRepoGeneratedFromATemplate(t *testing.T) {
	template := repoFor(t, "template")
	write(t, template, "main", map[string]string{"docs/start.md": "start here\n"})
	call(t, "repo_topics_set", map[string]any{"repo": template, "topics": []string{"starter"}})
	holds(t, "not a template", refused(t, "repo_generate", map[string]any{"template": template, "name": named(t, "made"), "owner": acme, "content": true}), "not a template")

	call(t, "repo_edit", map[string]any{"repo": template, "template": true})
	made := acme + "/" + named(t, "made")
	_, _ = world.Forgejo.RepoDelete(t.Context(), acme, named(t, "made"))
	out := call(t, "repo_generate", map[string]any{"template": template, "name": named(t, "made"), "owner": acme, "content": true, "topics": true})
	suite.DeleteLaterIfThere(t, "repo_delete", map[string]any{"repo": made, "confirm": true}, "no repository")
	if repo := acctest.Object(t, out["repo"], "repo"); repo["repo"] != made || !slices.Contains(acctest.Strs(t, repo["topics"], "topics"), "starter") {
		t.Errorf("made = %v", out)
	}
	if file := call(t, "file_read", map[string]any{"repo": made, "path": "docs/start.md"}); file["content"] != "start here\n" {
		t.Errorf("its file = %v", file)
	}
}

// A repository is copied from a git address as a mirror, brought up to date, and made an ordinary repository.
func TestRepoMigratedMirroredAndConverted(t *testing.T) {
	from := repoFor(t, "upstream")
	name := named(t, "mirror")
	full := acme + "/" + name
	_, _ = world.Forgejo.RepoDelete(t.Context(), acme, name)

	// the server reaches the repository it copies from inside its own container
	out := call(t, "repo_migrate", map[string]any{"from": insideURL(from), "name": name, "owner": acme, "mirror": true, "mirror_interval": "8h"})
	suite.DeleteLaterIfThere(t, "repo_delete", map[string]any{"repo": full, "confirm": true}, "no repository")
	if repo := acctest.Object(t, out["repo"], "repo"); !acctest.BoolOf(repo["mirror"]) || repo["mirror_interval"] != "8h0m0s" {
		t.Errorf("migrated = %v", out)
	}

	head := write(t, from, "main", map[string]string{"later.md": "later\n"})
	call(t, "repo_mirror_sync", map[string]any{"repo": full})
	if !acctest.Eventually(func() bool {
		return call(t, "branch_get", map[string]any{"repo": full, "branch": "main"})["commit"] == head
	}) {
		t.Error("the mirror was not brought up to date")
	}
	holds(t, "not a mirror", refused(t, "repo_mirror_sync", map[string]any{"repo": from}), "is no pull mirror")

	if dry := call(t, "repo_convert", map[string]any{"repo": full}); !acctest.IsBool(dry["dry_run"], true) {
		t.Errorf("without confirm = %v", dry)
	}
	call(t, "repo_convert", map[string]any{"repo": full, "confirm": true})
	if acctest.BoolOf(call(t, "repo_get", map[string]any{"repo": full})["mirror"]) {
		t.Error("still a mirror")
	}
}

// insideURL is a repository's address as the server reaches it from inside its container.
func insideURL(full string) string {
	return "http://127.0.0.1:3000/" + full + ".git"
}

// A repository pushes what changes in it to another.
func TestRepoPushMirrors(t *testing.T) {
	from := repoFor(t, "pushes")
	to := repoFor(t, "pushed")

	added := call(t, "repo_push_mirror_add", map[string]any{"repo": from, "to": insideURL(to), "username": world.User, "password": suite.Secret(world.Password), "interval": "8h"})
	mirror := acctest.Object(t, added["mirror"], "mirror")
	if mirror["to"] != insideURL(to) || mirror["interval"] != "8h0m0s" {
		t.Errorf("added = %v", added)
	}
	if listed := names(call(t, "repo_push_mirrors", map[string]any{"repo": from}), "mirrors", "name"); !slices.Equal(listed, []string{acctest.Str(mirror["name"])}) {
		t.Errorf("listed = %v", listed)
	}

	head := write(t, from, "main", map[string]string{"pushed.md": "pushed\n"})
	call(t, "repo_push_mirror_sync", map[string]any{"repo": from})
	if !acctest.Eventually(func() bool {
		return call(t, "branch_get", map[string]any{"repo": to, "branch": "main"})["commit"] == head
	}) {
		t.Error("nothing was pushed")
	}

	call(t, "repo_push_mirror_delete", map[string]any{"repo": from, "name": mirror["name"], "confirm": true})
	if listed := acctest.RowsOf(call(t, "repo_push_mirrors", map[string]any{"repo": from})["mirrors"]); len(listed) != 0 {
		t.Errorf("after the delete = %v", listed)
	}
}

// A repository given to the administrator by someone else waits for them to take it, or turn it down.
func TestRepoTransferredAcceptedAndRejected(t *testing.T) {
	if bobs == nil {
		t.Skip("no second user")
	}
	ctx := t.Context()
	for _, c := range []struct {
		what, tool string
		owner      string // who has it after
	}{{"taken", "repo_transfer_accept", world.User}, {"refused", "repo_transfer_reject", bob}} {
		name := named(t, c.what)
		_, _ = bobs.Forgejo.RepoDelete(ctx, bob, name)
		_, _ = world.Forgejo.RepoDelete(ctx, world.User, name)
		if _, err := bobs.Forgejo.CreateCurrentUserRepo(ctx, forgejo.CreateRepoOption{Name: name}); err != nil {
			t.Fatal(err)
		}
		later := noCancel(t)
		t.Cleanup(func() {
			_, _ = bobs.Forgejo.RepoDelete(later, bob, name)
			_, _ = world.Forgejo.RepoDelete(later, world.User, name)
		})
		if _, err := bobs.Forgejo.RepoTransfer(ctx, bob, name, forgejo.TransferRepoOption{NewOwner: world.User}); err != nil {
			t.Fatal(err)
		}
		if got := call(t, "repo_get", map[string]any{"repo": bob + "/" + name}); got["transfer_to"] != world.User {
			t.Errorf("%s: waiting = %v", c.what, got)
		}

		if dry := call(t, c.tool, map[string]any{"repo": bob + "/" + name, "dry_run": true}); len(acctest.Texts(dry["changes"])) != 1 {
			t.Errorf("%s: a dry run = %v", c.what, dry)
		}
		call(t, c.tool, map[string]any{"repo": bob + "/" + name})
		if got := call(t, "repo_get", map[string]any{"repo": c.owner + "/" + name}); got["owner"] != c.owner || got["transfer_to"] != nil {
			t.Errorf("%s: after = %v", c.what, got)
		}
	}

	// the administrator's own goes at once, and asks first
	mine := named(t, "given")
	_, _ = world.Forgejo.RepoDelete(ctx, world.User, mine)
	_, _ = bobs.Forgejo.RepoDelete(ctx, bob, mine)
	call(t, "repo_create", map[string]any{"name": mine})
	suite.DeleteLaterIfThere(t, "repo_delete", map[string]any{"repo": world.User + "/" + mine, "confirm": true}, "no repository")
	later := noCancel(t)
	t.Cleanup(func() { _, _ = bobs.Forgejo.RepoDelete(later, bob, mine) })
	if dry := call(t, "repo_transfer", map[string]any{"repo": world.User + "/" + mine, "to": bob}); !acctest.IsBool(dry["dry_run"], true) {
		t.Errorf("without confirm = %v", dry)
	}
	given := call(t, "repo_transfer", map[string]any{"repo": world.User + "/" + mine, "to": bob, "confirm": true})
	if repo := acctest.Object(t, given["repo"], "repo"); repo["repo"] != bob+"/"+mine {
		t.Errorf("given = %v", given)
	}
	if !strings.Contains(refused(t, "repo_get", map[string]any{"repo": world.User + "/" + mine}), "it has moved to "+bob+"/"+mine) {
		t.Error("the old name does not say where it went")
	}
}
