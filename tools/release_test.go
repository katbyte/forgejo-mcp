package tools

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
)

// releaseJSON is one release of acme/tools, with what else is given; a field given again in more wins.
func releaseJSON(id int, tag string, more ...string) string {
	extra := ""
	if len(more) > 0 {
		extra = "," + strings.Join(more, ",")
	}

	return `{"id":` + strconv.Itoa(id) + `,"tag_name":"` + tag + `","name":"","body":"","draft":false,"prerelease":false,"author":{"login":"alice"},"published_at":"2026-12-01T00:00:00Z",` +
		`"target_commitish":"main","html_url":"https://forgejo.example.com/acme/tools/releases/tag/` + tag + `","assets":[]` + extra + `}`
}

// linkJSON is a file a release points to, kept elsewhere.
const linkJSON = `{"id":42,"name":"site","size":0,"download_count":0,"created_at":"2026-12-01T00:00:00Z","browser_download_url":"https://example.com/x.tar.gz","type":"external"}`

// firstRelease is acme/tools's release 81, for the tag v1.0, offering log.txt.
var firstRelease = releaseJSON(81, "v1.0", `"name":"First","body":"notes\n\n- a\n","assets":[`+fileJSON+`]`)

func TestReleaseListAndGet(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerList("GET /repos/acme/tools/releases", list(firstRelease, releaseJSON(83, "v1.1", `"draft":true`)), 2)
	fj.Answer("GET /repos/acme/tools/releases/tags/v1.0", firstRelease)
	fj.Answer("GET /repos/acme/tools/releases/81", firstRelease)
	fj.Answer("GET /repos/acme/tools/releases/latest", firstRelease)
	fj.NotFound("GET /repos/acme/tools/releases/tags/v9", "")
	suite := session(t, fj, Options{})

	rows := acctest.Rows(t, suite.Call(t, "release_list", map[string]any{"repo": "acme/tools", "draft": false, "search": " v1 "})["releases"], "releases")
	if len(rows) != 2 || acctest.Num(t, rows[0]["files"], "files") != 1 || !acctest.BoolOf(rows[1]["draft"]) || rows[1]["published"] != nil {
		t.Errorf("a draft is not published; the releases = %v", rows)
	}
	if q := fj.Last("GET /repos/acme/tools/releases").Query; q.Get("draft") != "false" || q.Get("q") != "v1" {
		t.Errorf("asked %v", q)
	}

	for _, which := range []map[string]any{{"release": "v1.0"}, {"release": 81}, {"latest": true}} {
		which["repo"] = "acme/tools"
		out := suite.Call(t, "release_get", which)
		if out["tag"] != "v1.0" || out["body"] != "notes\n\n- a\n" || acctest.Rows(t, out["assets"], "assets")[0]["name"] != "log.txt" {
			t.Errorf("%v = %v", which, out)
		}
	}

	holds(t, "both ways", suite.CallErr(t, "release_get", map[string]any{"repo": "acme/tools", "release": "v1.0", "latest": true}), "not both")
	holds(t, "neither way", suite.CallErr(t, "release_get", map[string]any{"repo": "acme/tools"}), "release is required")
	holds(t, "no such tag", suite.CallErr(t, "release_get", map[string]any{"repo": "acme/tools", "release": "v9"}), "acme/tools has no release for the tag v9", "release_list")
	holds(t, "a number that is none", suite.CallErr(t, "release_get", map[string]any{"repo": "acme/tools", "release": 1.5}), "a whole one above 0")
}

func TestReleaseCreate(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/releases/tags/v1.0", firstRelease)
	fj.NotFound("GET /repos/acme/tools/releases/tags/v2.0", "")
	fj.NotFound("GET /repos/acme/tools/tags/v2.0", "")
	fj.NotFound("GET /repos/acme/tools/releases/tags/v1.5", "")
	fj.Answer("GET /repos/acme/tools/tags/v1.5", `{"name":"v1.5","id":"`+mainSHA+`","commit":{"sha":"`+mainSHA+`"}}`)
	fj.AnswerMade("POST /repos/acme/tools/releases", releaseJSON(84, "v1.5", `"prerelease":true`))
	suite := session(t, fj, everything)

	if out := suite.Call(t, "release_create", map[string]any{"repo": "acme/tools", "tag": "v2.0", "name": "Second", "target": "work", "dry_run": true}); changesOf(t, out) != "would publish the release Second of acme/tools, making the tag v2.0 at work" {
		t.Errorf("a dry run = %v", out)
	}
	if out := suite.Call(t, "release_create", map[string]any{"repo": "acme/tools", "tag": "v2.0", "draft": true, "dry_run": true}); changesOf(t, out) != "would save the draft release v2.0 of acme/tools, to make the tag v2.0 at the default branch once it is published" {
		t.Errorf("a draft makes its tag only when published; a dry run = %v", out)
	}
	none(t, fj, "POST /repos/acme/tools/releases")

	out := suite.Call(t, "release_create", map[string]any{"repo": "acme/tools", "tag": "v1.5", "body": "a\nb", "prerelease": true, "hide_archives": true})
	if changesOf(t, out) != "published the release v1.5 of acme/tools" || !acctest.BoolOf(acctest.Object(t, out["release"], "release")["prerelease"]) {
		t.Errorf("made = %v", out)
	}
	if sent := body(t, fj.Last("POST /repos/acme/tools/releases")); sent["tag_name"] != "v1.5" || sent["body"] != "a\nb" || !acctest.BoolOf(sent["prerelease"]) || !acctest.BoolOf(sent["hide_archive_links"]) {
		t.Errorf("sent %v", sent)
	}

	holds(t, "a tag with a release", suite.CallErr(t, "release_create", map[string]any{"repo": "acme/tools", "tag": "v1.0"}), "the tag v1.0 has a release already, number 81", "release_edit")
	holds(t, "no tag", suite.CallErr(t, "release_create", map[string]any{"repo": "acme/tools", "tag": " "}), "tag is required")
}

func TestReleaseEditAndDelete(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/releases/tags/v1.0", firstRelease)
	fj.Answer("GET /repos/acme/tools/releases/81", firstRelease)
	fj.Answer("GET /repos/acme/tools/tags/v1.0", `{"name":"v1.0","id":"`+mainSHA+`","commit":{"sha":"`+mainSHA+`"}}`)
	fj.Answer("PATCH /repos/acme/tools/releases/81", releaseJSON(81, "v1.0.1", `"name":"First release"`))
	fj.AnswerNothing("DELETE /repos/acme/tools/releases/tags/v1.0")
	fj.AnswerNothing("DELETE /repos/acme/tools/releases/81")
	suite := session(t, fj, everything)

	out := suite.Call(t, "release_edit", map[string]any{"repo": "acme/tools", "release": "v1.0", "name": "First release", "body": "new", "tag": "v1.0.1", "target": "work", "draft": true, "prerelease": true, "hide_archives": true, "dry_run": true})
	want := `would change the title from "First" to "First release"; would change the notes; would change the tag from "v1.0" to "v1.0.1"; would take it back to draft; would mark it a prerelease; would stop offering the source archives`
	if got := strings.Join(acctest.Strs(t, out["changes"], "changes"), "; "); got != want {
		t.Errorf("a dry run = %q", got)
	}
	none(t, fj, "PATCH /repos/acme/tools/releases/81")

	out = suite.Call(t, "release_edit", map[string]any{"repo": "acme/tools", "release": 81, "name": "First release", "tag": "v1.0.1", "target": "work"})
	if acctest.Object(t, out["release"], "release")["tag"] != "v1.0.1" {
		t.Errorf("changed = %v", out)
	}
	if sent := body(t, fj.Last("PATCH /repos/acme/tools/releases/81")); sent["tag_name"] != "v1.0.1" || sent["target_commitish"] != "work" || sent["body"] != nil {
		t.Errorf("sent %v", sent)
	}
	if out := suite.Call(t, "release_edit", map[string]any{"repo": "acme/tools", "release": "v1.0", "draft": false, "body": "notes\n\n- a"}); out["note"] != "nothing to do: it is that way already" {
		t.Errorf("as it is = %v", out)
	}
	holds(t, "nothing given", suite.CallErr(t, "release_edit", map[string]any{"repo": "acme/tools", "release": "v1.0"}), "nothing to change")
	holds(t, "an empty tag", suite.CallErr(t, "release_edit", map[string]any{"repo": "acme/tools", "release": "v1.0", "tag": ""}), "a release is for a tag")

	if out := suite.Call(t, "release_delete", map[string]any{"repo": "acme/tools", "release": "v1.0"}); changesOf(t, out) != "would delete the release First, for the tag v1.0, with its 1 file, keeping the tag" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /repos/acme/tools/releases/tags/v1.0", "DELETE /repos/acme/tools/releases/81")
	suite.Call(t, "release_delete", map[string]any{"repo": "acme/tools", "release": "v1.0", "confirm": true})
	suite.Call(t, "release_delete", map[string]any{"repo": "acme/tools", "release": 81, "confirm": true})
	if len(fj.Requests("DELETE /repos/acme/tools/releases/tags/v1.0")) != 1 || len(fj.Requests("DELETE /repos/acme/tools/releases/81")) != 1 {
		t.Errorf("deleted by tag or by number as given; the calls were %v", fj.Calls())
	}
}

func TestReleaseAssets(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/releases/tags/v1.0", firstRelease)
	fj.Answer("GET /repos/acme/tools/releases/81/assets", list(fileJSON, linkJSON))
	fj.Answer("GET /repos/acme/tools/releases/81/assets/41", fileJSON)
	fj.Answer("GET /repos/acme/tools/releases/81/assets/42", linkJSON)
	fj.AnswerMade("POST /repos/acme/tools/releases/81/assets", fileJSON)
	fj.AnswerMade("PATCH /repos/acme/tools/releases/81/assets/41", strings.Replace(fileJSON, "log.txt", "tool.log", 1))
	fj.AnswerNothing("DELETE /repos/acme/tools/releases/81/assets/41")
	suite := session(t, fj, everything)

	out := suite.Call(t, "release_assets", map[string]any{"repo": "acme/tools", "release": "v1.0"})
	if files := acctest.Rows(t, out["files"], "files"); len(files) != 2 || files[0]["linked"] != nil || !acctest.BoolOf(files[1]["linked"]) || out["release"] != "v1.0" {
		t.Errorf("the files = %v", out)
	}
	if files := acctest.Rows(t, suite.Call(t, "release_assets", map[string]any{"repo": "acme/tools", "release": "v1.0", "id": 41})["files"], "files"); len(files) != 1 {
		t.Errorf("one = %v", files)
	}

	tool := filepath.Join(t.TempDir(), "tool.tar.gz")
	if err := os.WriteFile(tool, []byte("bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := suite.Call(t, "release_asset_add", map[string]any{"repo": "acme/tools", "release": "v1.0", "from": tool, "dry_run": true}); changesOf(t, got) != "would offer tool.tar.gz, 5 bytes, with the release v1.0" {
		t.Errorf("a dry run = %v", got)
	}
	none(t, fj, "POST /repos/acme/tools/releases/81/assets")
	suite.Call(t, "release_asset_add", map[string]any{"repo": "acme/tools", "release": "v1.0", "from": tool})
	if sent := fj.Last("POST /repos/acme/tools/releases/81/assets"); !strings.Contains(sent.Body, `name="attachment"; filename="tool.tar.gz"`) || !strings.Contains(sent.Body, "bytes") {
		t.Errorf("sent %q", sent.Body)
	}
	out = suite.Call(t, "release_asset_add", map[string]any{"repo": "acme/tools", "release": "v1.0", "link": "https://example.com/x.tar.gz", "name": "site"})
	if changesOf(t, out) != "offered site, kept at https://example.com/x.tar.gz, with the release v1.0" {
		t.Errorf("a link = %v", out)
	}
	if sent := fj.Last("POST /repos/acme/tools/releases/81/assets"); !strings.Contains(sent.Body, `name="external_url"`) || sent.Query.Get("name") != "site" {
		t.Errorf("sent %q, asked %v", sent.Body, sent.Query)
	}
	holds(t, "neither", suite.CallErr(t, "release_asset_add", map[string]any{"repo": "acme/tools", "release": "v1.0"}), "give from or link")
	holds(t, "a link with no name", suite.CallErr(t, "release_asset_add", map[string]any{"repo": "acme/tools", "release": "v1.0", "link": "https://example.com/x"}), "name is required with link")

	if out := suite.Call(t, "release_asset_edit", map[string]any{"repo": "acme/tools", "release": "v1.0", "id": 41, "name": "tool.log"}); acctest.Object(t, out["file"], "file")["name"] != "tool.log" {
		t.Errorf("renamed = %v", out)
	}
	if out := suite.Call(t, "release_asset_edit", map[string]any{"repo": "acme/tools", "release": "v1.0", "id": 42, "link": "https://example.com/y.tar.gz", "dry_run": true}); changesOf(t, out) != `would change where it points from "https://example.com/x.tar.gz" to "https://example.com/y.tar.gz"` {
		t.Errorf("repointed = %v", out)
	}
	holds(t, "an uploaded file pointed elsewhere", suite.CallErr(t, "release_asset_edit", map[string]any{"repo": "acme/tools", "release": "v1.0", "id": 41, "link": "https://example.com/y"}), "log.txt was uploaded, so it cannot point elsewhere")

	if out := suite.Call(t, "release_asset_delete", map[string]any{"repo": "acme/tools", "release": "v1.0", "id": 42}); changesOf(t, out) != "would take site, kept at https://example.com/x.tar.gz, off the release v1.0" {
		t.Errorf("a link, without confirm = %v", out)
	}
	if out := suite.Call(t, "release_asset_delete", map[string]any{"repo": "acme/tools", "release": "v1.0", "id": 41}); changesOf(t, out) != "would delete log.txt, 120 bytes, from the release v1.0" {
		t.Errorf("a file, without confirm = %v", out)
	}
	none(t, fj, "DELETE /repos/acme/tools/releases/81/assets/41")
	if out := suite.Call(t, "release_asset_delete", map[string]any{"repo": "acme/tools", "release": "v1.0", "id": 41, "confirm": true}); !strings.HasPrefix(changesOf(t, out), "deleted log.txt") || out["file"] != nil {
		t.Errorf("with confirm = %v", out)
	}
}
