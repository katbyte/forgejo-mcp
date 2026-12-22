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

// A release is drafted, published, given files, changed and deleted.
func TestReleases(t *testing.T) {
	full := repoFor(t, "releases")

	draft := acctest.Object(t, call(t, "release_create", map[string]any{"repo": full, "tag": "v1", "name": "One", "body": "notes", "draft": true})["release"], "release")
	if !acctest.BoolOf(draft["draft"]) {
		t.Errorf("drafted = %v", draft)
	}
	refused(t, "tag_get", map[string]any{"repo": full, "tag": "v1"})
	// a draft is not the latest
	refused(t, "release_get", map[string]any{"repo": full, "latest": true})

	call(t, "release_edit", map[string]any{"repo": full, "release": "v1", "draft": false, "name": "One, published"})
	if got := call(t, "release_get", map[string]any{"repo": full, "latest": true}); got["tag"] != "v1" || got["name"] != "One, published" || acctest.BoolOf(got["draft"]) {
		t.Errorf("the latest = %v", got)
	}
	call(t, "tag_get", map[string]any{"repo": full, "tag": "v1"})
	if listed := names(call(t, "release_list", map[string]any{"repo": full}), "releases", "tag"); !slices.Equal(listed, []string{"v1"}) {
		t.Errorf("listed = %v", listed)
	}

	local := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(local, []byte("release notes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	uploaded := acctest.Object(t, call(t, "release_asset_add", map[string]any{"repo": full, "release": "v1", "from": local})["file"], "file")
	linked := acctest.Object(t, call(t, "release_asset_add", map[string]any{"repo": full, "release": "v1", "link": "https://example.com/x.tar.gz", "name": "x.tar.gz"})["file"], "file")
	if !acctest.BoolOf(linked["linked"]) || acctest.NumOr0(uploaded["size"]) != 14 {
		t.Errorf("files = %v, %v", uploaded, linked)
	}
	if got, err := world.Download(t.Context(), acctest.Str(uploaded["url"])); err != nil || got != "release notes\n" {
		t.Errorf("the file holds %q (%v)", got, err)
	}
	call(t, "release_asset_edit", map[string]any{"repo": full, "release": "v1", "id": uploaded["id"], "name": "renamed.txt"})
	if files := names(call(t, "release_assets", map[string]any{"repo": full, "release": "v1"}), "files", "name"); !slices.Equal(acctest.Sorted(files), []string{"renamed.txt", "x.tar.gz"}) {
		t.Errorf("its files = %v", files)
	}
	if one := acctest.Rows(t, call(t, "release_assets", map[string]any{"repo": full, "release": "v1", "id": linked["id"]})["files"], "files"); one[0]["url"] != "https://example.com/x.tar.gz" {
		t.Errorf("one file = %v", one)
	}
	call(t, "release_asset_delete", map[string]any{"repo": full, "release": "v1", "id": linked["id"], "confirm": true})
	if files := names(call(t, "release_assets", map[string]any{"repo": full, "release": "v1"}), "files", "name"); !slices.Equal(files, []string{"renamed.txt"}) {
		t.Errorf("its files after = %v", files)
	}

	// a prerelease is not the latest
	call(t, "release_create", map[string]any{"repo": full, "tag": "v2-rc", "prerelease": true})
	if got := call(t, "release_get", map[string]any{"repo": full, "latest": true}); got["tag"] != "v1" {
		t.Errorf("the latest with a prerelease after it = %v", got)
	}
	if listed := names(call(t, "release_list", map[string]any{"repo": full, "prerelease": true}), "releases", "tag"); !slices.Equal(listed, []string{"v2-rc"}) {
		t.Errorf("the prereleases = %v", listed)
	}

	if out := call(t, "release_delete", map[string]any{"repo": full, "release": "v2-rc"}); !acctest.IsBool(out["dry_run"], true) {
		t.Errorf("without confirm = %v", out)
	}
	call(t, "release_delete", map[string]any{"repo": full, "release": "v2-rc", "confirm": true})
	holds(t, "deleted", refused(t, "release_get", map[string]any{"repo": full, "release": "v2-rc"}), "v2-rc")

	// by its number, its tag is kept
	v1 := call(t, "release_get", map[string]any{"repo": full, "release": "v1"})
	call(t, "release_delete", map[string]any{"repo": full, "release": v1["id"], "confirm": true})
	refused(t, "release_get", map[string]any{"repo": full, "release": "v1"})
	call(t, "tag_get", map[string]any{"repo": full, "tag": "v1"})
}

// A wiki's first page makes it; pages are changed, renamed, listed with their history, and deleted.
func TestWiki(t *testing.T) {
	full := repoFor(t, "wiki")

	if out := call(t, "wiki_list", map[string]any{"repo": full}); len(acctest.RowsOf(out["pages"])) != 0 || !strings.Contains(acctest.Str(out["note"]), "no wiki yet") {
		t.Errorf("before = %v", out)
	}
	call(t, "wiki_write", map[string]any{"repo": full, "page": "Home", "content": "# Home\n\nwelcome\n", "message": "begin"})
	call(t, "wiki_write", map[string]any{"repo": full, "page": "Home", "content": "# Home\n\nwelcome back\n"})
	if page := call(t, "wiki_read", map[string]any{"repo": full, "page": "Home"}); page["content"] != "# Home\n\nwelcome back\n" {
		t.Errorf("read = %v", page)
	}
	if history := acctest.RowsOf(call(t, "wiki_history", map[string]any{"repo": full, "page": "Home"})["edits"]); len(history) != 2 {
		t.Errorf("its history = %v", history)
	}
	if out := call(t, "wiki_write", map[string]any{"repo": full, "page": "Home", "content": "# Home\n\nwelcome back\n"}); len(acctest.Texts(out["changes"])) != 0 {
		t.Errorf("the same again = %v", out)
	}

	call(t, "wiki_write", map[string]any{"repo": full, "page": "Getting Started", "content": "start\n"})
	call(t, "wiki_write", map[string]any{"repo": full, "page": "Getting Started", "title": "Start Here"})
	if page := call(t, "wiki_read", map[string]any{"repo": full, "page": "Start Here"}); page["content"] != "start\n" {
		t.Errorf("renamed, its text kept = %v", page)
	}
	if listed := names(call(t, "wiki_list", map[string]any{"repo": full}), "pages", "title"); !slices.Equal(acctest.Sorted(listed), []string{"Home", "Start Here"}) {
		t.Errorf("pages = %v", listed)
	}

	call(t, "wiki_delete", map[string]any{"repo": full, "page": "Start Here", "confirm": true})
	holds(t, "deleted", refused(t, "wiki_read", map[string]any{"repo": full, "page": "Start Here"}), "has no page")

	// turned off, it says so rather than that nothing is there
	call(t, "repo_edit", map[string]any{"repo": full, "wiki": false})
	holds(t, "turned off", refused(t, "wiki_write", map[string]any{"repo": full, "page": "Home", "content": "x"}), "has its wiki turned off")
}
