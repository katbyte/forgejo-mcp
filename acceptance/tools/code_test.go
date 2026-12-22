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

// Files are made, changed, moved, patched and deleted, one at a time and several in a commit, and each is read back from the branch.
func TestFiles(t *testing.T) {
	full := repoFor(t, "files")

	dry := call(t, "file_write", map[string]any{"repo": full, "path": "docs/a.md", "content": "a\n", "dry_run": true})
	holds(t, "a dry run", changes(t, dry), "would make docs/a.md")
	holds(t, "not made by a dry run", refused(t, "file_read", map[string]any{"repo": full, "path": "docs/a.md"}), "has nothing at docs/a.md")

	made := call(t, "file_write", map[string]any{"repo": full, "path": "docs/a.md", "content": "a\n", "message": "add a"})
	if file := call(t, "file_read", map[string]any{"repo": full, "path": "docs/a.md"}); file["content"] != "a\n" || file["last_commit"] != made["commit"] {
		t.Errorf("read back = %v, made %v", file, made)
	}
	if commit := call(t, "commit_get", map[string]any{"repo": full, "sha": made["commit"]}); commit["message"] != "add a" {
		t.Errorf("its commit = %v", commit)
	}
	if entries := names(call(t, "file_list", map[string]any{"repo": full, "path": "docs"}), "entries", "name"); !slices.Equal(entries, []string{"a.md"}) {
		t.Errorf("the folder = %v", entries)
	}
	if out := call(t, "file_write", map[string]any{"repo": full, "path": "docs/a.md", "content": "a\n"}); out["note"] == nil || len(acctest.Texts(out["changes"])) != 0 {
		t.Errorf("the same again = %v", out)
	}

	// from a file on this machine, on a new branch
	local := filepath.Join(t.TempDir(), "b.md")
	if err := os.WriteFile(local, []byte("b from disk\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	call(t, "file_write", map[string]any{"repo": full, "path": "docs/b.md", "from": local, "new_branch": "side"})
	if file := call(t, "file_read", map[string]any{"repo": full, "path": "docs/b.md", "ref": "side"}); file["content"] != "b from disk\n" {
		t.Errorf("from disk = %v", file)
	}
	holds(t, "not on main", refused(t, "file_read", map[string]any{"repo": full, "path": "docs/b.md"}), "has nothing at docs/b.md")

	// a stale sha is refused, so a change made since is not lost
	holds(t, "a stale sha", refused(t, "file_write", map[string]any{"repo": full, "path": "docs/a.md", "content": "lost\n", "sha": strings.Repeat("0", 40)}), "docs/a.md")

	// moved, with its text changed on the way
	call(t, "file_write", map[string]any{"repo": full, "path": "docs/a2.md", "rename": "docs/a.md", "content": "a2\n"})
	if file := call(t, "file_read", map[string]any{"repo": full, "path": "docs/a2.md"}); file["content"] != "a2\n" {
		t.Errorf("moved = %v", file)
	}
	refused(t, "file_read", map[string]any{"repo": full, "path": "docs/a.md"})

	// several files as one commit, all or none
	commit := call(t, "file_commit", map[string]any{"repo": full, "message": "several", "files": []map[string]any{
		{"op": "create", "path": "one.txt", "content": "1\n"},
		{"op": "update", "path": "docs/a2.md", "content": "a3\n"},
		{"op": "delete", "path": "README.md"},
	}})
	if len(acctest.Texts(commit["changes"])) != 3 {
		t.Errorf("committed = %v", commit)
	}
	if entries := names(call(t, "file_list", map[string]any{"repo": full}), "entries", "name"); !slices.Equal(acctest.Sorted(entries), []string{"docs", "one.txt"}) {
		t.Errorf("after the commit = %v", entries)
	}
	refused(t, "file_commit", map[string]any{"repo": full, "files": []map[string]any{{"op": "create", "path": "two.txt", "content": "2"}, {"op": "delete", "path": "no-such-file"}}})
	refused(t, "file_read", map[string]any{"repo": full, "path": "two.txt"})

	patched := call(t, "file_patch", map[string]any{"repo": full, "diff": "--- a/one.txt\n+++ b/one.txt\n@@ -1 +1,2 @@\n 1\n+2\n"})
	holds(t, "patched", changes(t, patched), "applied a diff touching 1 file")
	if file := call(t, "file_read", map[string]any{"repo": full, "path": "one.txt"}); file["content"] != "1\n2\n" {
		t.Errorf("patched = %v", file)
	}

	to := filepath.Join(t.TempDir(), "one.txt")
	if saved := call(t, "file_download", map[string]any{"repo": full, "path": "one.txt", "to": to}); acctest.NumOr0(saved["bytes"]) != 4 {
		t.Errorf("downloaded = %v", saved)
	}
	if got, err := os.ReadFile(to); err != nil || string(got) != "1\n2\n" { //nolint:gosec // G304: the file the test asked for
		t.Errorf("the download holds %q, %v", got, err)
	}

	if out := call(t, "file_delete", map[string]any{"repo": full, "path": "one.txt"}); !acctest.IsBool(out["dry_run"], true) {
		t.Errorf("without confirm = %v", out)
	}
	call(t, "file_delete", map[string]any{"repo": full, "path": "one.txt", "confirm": true})
	holds(t, "deleted", refused(t, "file_read", map[string]any{"repo": full, "path": "one.txt"}), "has nothing at one.txt")
}

// Branches and tags are made, read, renamed and deleted, and git's own view of the repository follows.
func TestBranchesAndTags(t *testing.T) {
	full := repoFor(t, "branches")
	head := write(t, full, "main", map[string]string{"a.md": "a\n"})
	side := write(t, full, "main", map[string]string{"b.md": "b\n"})
	call(t, "branch_create", map[string]any{"repo": full, "branch": "old", "from": head})

	if branches := names(call(t, "branch_list", map[string]any{"repo": full}), "branches", "branch"); !slices.Equal(acctest.Sorted(branches), []string{"main", "old"}) {
		t.Errorf("branches = %v", branches)
	}
	if got := call(t, "branch_get", map[string]any{"repo": full, "branch": "old"}); got["commit"] != head {
		t.Errorf("old = %v, want %s", got, head)
	}
	holds(t, "made twice", refused(t, "branch_create", map[string]any{"repo": full, "branch": "old"}), "old")

	call(t, "branch_rename", map[string]any{"repo": full, "branch": "old", "to": "older"})
	holds(t, "by its old name", refused(t, "branch_get", map[string]any{"repo": full, "branch": "old"}), "old")
	if out := call(t, "branch_delete", map[string]any{"repo": full, "branch": "older"}); !acctest.IsBool(out["dry_run"], true) {
		t.Errorf("without confirm = %v", out)
	}
	call(t, "branch_delete", map[string]any{"repo": full, "branch": "older", "confirm": true})
	refused(t, "branch_get", map[string]any{"repo": full, "branch": "older"})

	call(t, "tag_create", map[string]any{"repo": full, "tag": "v1", "message": "the first"})
	call(t, "tag_create", map[string]any{"repo": full, "tag": "v0", "target": head})
	if tag := call(t, "tag_get", map[string]any{"repo": full, "tag": "v1"}); !acctest.BoolOf(tag["annotated"]) || tag["message"] != "the first" || tag["commit"] != side {
		t.Errorf("v1 = %v", tag)
	}
	if tag := call(t, "tag_get", map[string]any{"repo": full, "tag": "v0"}); acctest.BoolOf(tag["annotated"]) || tag["commit"] != head {
		t.Errorf("v0 = %v", tag)
	}
	if tags := names(call(t, "tag_list", map[string]any{"repo": full}), "tags", "tag"); !slices.Equal(acctest.Sorted(tags), []string{"v0", "v1"}) {
		t.Errorf("tags = %v", tags)
	}
	if refs := names(call(t, "git_refs", map[string]any{"repo": full, "prefix": "tags"}), "refs", "ref"); !slices.Equal(acctest.Sorted(refs), []string{"refs/tags/v0", "refs/tags/v1"}) {
		t.Errorf("the tag refs = %v", refs)
	}
	call(t, "tag_delete", map[string]any{"repo": full, "tag": "v0", "confirm": true})
	refused(t, "tag_get", map[string]any{"repo": full, "tag": "v0"})
}

// Commits are listed, read, compared and given notes and statuses; git's trees and blobs are read as git keeps them.
func TestCommits(t *testing.T) {
	full := repoFor(t, "commits")
	first := write(t, full, "main", map[string]string{"docs/a.md": "a\n"})
	call(t, "branch_create", map[string]any{"repo": full, "branch": "work"})
	second := write(t, full, "work", map[string]string{"docs/b.md": "b\n"})

	if listed := names(call(t, "commit_list", map[string]any{"repo": full, "ref": "work", "limit": 2}), "commits", "sha"); !slices.Equal(listed, []string{second, first}) {
		t.Errorf("work's latest two = %v", listed)
	}
	if listed := names(call(t, "commit_list", map[string]any{"repo": full, "path": "docs/a.md"}), "commits", "sha"); !slices.Equal(listed, []string{first}) {
		t.Errorf("of one file = %v", listed)
	}
	got := call(t, "commit_get", map[string]any{"repo": full, "sha": second})
	if files := acctest.Rows(t, got["files"], "files"); len(files) != 1 || files[0]["path"] != "docs/b.md" || files[0]["status"] != "added" {
		t.Errorf("the commit = %v", got)
	}
	if diff := call(t, "commit_diff", map[string]any{"repo": full, "sha": second}); !strings.Contains(acctest.Str(diff["diff"]), "+b") {
		t.Errorf("its diff = %v", diff)
	}
	if patch := call(t, "commit_diff", map[string]any{"repo": full, "sha": second, "patch": true}); !strings.HasPrefix(acctest.Str(patch["diff"]), "From "+second) {
		t.Errorf("its patch = %v", patch)
	}
	compared := call(t, "commit_compare", map[string]any{"repo": full, "base": "main", "head": "work"})
	if acctest.NumOr0(compared["ahead"]) != 1 || !slices.Equal(names(compared, "commits", "sha"), []string{second}) {
		t.Errorf("compared = %v", compared)
	}

	call(t, "commit_note_set", map[string]any{"repo": full, "sha": second, "note": "looked at"})
	if got := call(t, "commit_get", map[string]any{"repo": full, "sha": second}); got["note"] != "looked at" {
		t.Errorf("with its note = %v", got)
	}
	call(t, "commit_note_delete", map[string]any{"repo": full, "sha": second, "confirm": true})
	if got := call(t, "commit_get", map[string]any{"repo": full, "sha": second}); got["note"] != nil {
		t.Errorf("its note after = %v", got)
	}

	call(t, "commit_status_set", map[string]any{"repo": full, "sha": second, "state": "success", "context": "ci/test", "description": "passed", "link": "https://example.com/ci/1"})
	call(t, "commit_status_set", map[string]any{"repo": full, "sha": second, "state": "failure", "context": "ci/lint"})
	statuses := call(t, "commit_statuses", map[string]any{"repo": full, "ref": "work"})
	if statuses["state"] != "failure" || statuses["sha"] != second || len(acctest.RowsOf(statuses["statuses"])) != 2 {
		t.Errorf("its statuses = %v", statuses)
	}
	holds(t, "a state there is not", refused(t, "commit_status_set", map[string]any{"repo": full, "sha": second, "state": "fine", "context": "x"}), "state")

	tree := call(t, "git_tree", map[string]any{"repo": full, "tree": "work", "recursive": true})
	var blob string
	for _, entry := range acctest.RowsOf(tree["entries"]) {
		if entry["path"] == "docs/b.md" {
			blob = acctest.Str(entry["sha"])
		}
	}
	if blob == "" {
		t.Fatalf("the tree = %v", tree)
	}
	if blobs := acctest.Rows(t, call(t, "git_blob", map[string]any{"repo": full, "shas": []string{blob}})["blobs"], "blobs"); blobs[0]["content"] != "b\n" {
		t.Errorf("the blob = %v", blobs)
	}
}

// Markup is turned into the page Forgejo would show, and a server with no signing key says so.
func TestMarkupAndSigning(t *testing.T) {
	full := repoFor(t, "markup")

	html := acctest.Str(call(t, "markup_render", map[string]any{"text": "# hi\n\nsee @" + bob})["html"])
	if !strings.Contains(html, "<h1") || !strings.Contains(html, "/"+bob+"\"") {
		t.Errorf("rendered = %q", html)
	}
	if wiki := acctest.Str(call(t, "markup_render", map[string]any{"text": "[[Home]]", "repo": full, "wiki": true})["html"]); !strings.Contains(wiki, full+"/wiki/Home") {
		t.Errorf("a wiki link = %q", wiki)
	}
	// as a file of the repository, its links lead to the branch's files, from the top of the branch as the description says
	if file := acctest.Str(call(t, "markup_render", map[string]any{"text": "[next](next.md)", "repo": full, "path": "docs/index.md"})["html"]); !strings.Contains(file, full+"/src/branch/main/next.md") {
		t.Errorf("a link in a file = %q", file)
	}

	for _, args := range []map[string]any{{}, {"kind": "ssh"}, {"repo": full}} {
		if out := call(t, "commit_signing_key", args); !strings.Contains(acctest.Str(out["note"]), "no") {
			t.Errorf("%v = %v", args, out)
		}
	}
}
