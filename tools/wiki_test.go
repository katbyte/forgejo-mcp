package tools

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/katbyte/forgejo-mcp/sdk/forgejotest"
	"github.com/katbyte/go-kt/mcp/acctest"
)

const homeText = "# Home\n\nWelcome\n"

// wikiChangeJSON is one change to a page of acme/tools's wiki.
func wikiChangeJSON(sha, message string) string {
	return `{"sha":"` + sha + `","message":"` + message + `\n","author":{"name":"Alice","email":"alice@example.com","date":"2026-12-01T00:00:00Z"}}`
}

// wikiPageJSON is a page of acme/tools's wiki, as it is listed, or read with its text when text is given.
func wikiPageJSON(title, sub, text string) string {
	content := ""
	if text != "" {
		content = `,"commit_count":3,"content_base64":"` + base64.StdEncoding.EncodeToString([]byte(text)) + `"`
	}

	return `{"title":"` + title + `","sub_url":"` + sub + `","html_url":"https://forgejo.example.com/acme/tools/wiki/` + sub + `","last_commit":` + wikiChangeJSON("aaa111", "Update "+title) + content + `}`
}

// withWiki is withRepo with a wiki of two pages, Home and Getting Started.
func withWiki(t *testing.T) *forgejotest.Server {
	t.Helper()

	fj := withRepo(t)
	fj.AnswerList("GET /repos/acme/tools/wiki/pages", list(wikiPageJSON("Home", "Home", ""), wikiPageJSON("Getting Started", "Getting-Started", "")), 2)
	fj.Answer("GET /repos/acme/tools/wiki/page/Home", wikiPageJSON("Home", "Home", homeText))
	fj.NotFound("GET /repos/acme/tools/wiki/page/Nope", "")

	return fj
}

func TestWikiListAndRead(t *testing.T) {
	t.Parallel()

	fj := withWiki(t)
	// a page asked for by a title with a space in it comes back with no name in its address, which the list has
	fj.Answer("GET /repos/acme/tools/wiki/page/Getting Started", `{"title":"Getting Started","sub_url":"","commit_count":1,"content_base64":"aGk="}`)
	fj.Answer("GET /repos/acme/tools/wiki/page/Logo", `{"title":"Logo","sub_url":"Logo","commit_count":1,"content_base64":"`+base64.StdEncoding.EncodeToString([]byte{0xff, 0xfe, 0x00})+`"}`)
	suite := session(t, fj, Options{})

	rows := acctest.Rows(t, suite.Call(t, "wiki_list", map[string]any{"repo": "acme/tools"})["pages"], "pages")
	if len(rows) != 2 || rows[1]["page"] != "Getting-Started" || acctest.Object(t, rows[0]["last"], "last")["message"] != "Update Home" {
		t.Errorf("the pages = %v", rows)
	}

	out := suite.Call(t, "wiki_read", map[string]any{"repo": "acme/tools", "page": "Home"})
	if out["content"] != homeText || acctest.Num(t, out["times_changed"], "times_changed") != 3 || acctest.Object(t, out["last"], "last")["by"] != "Alice" {
		t.Errorf("a page = %v", out)
	}
	if out := suite.Call(t, "wiki_read", map[string]any{"repo": "acme/tools", "page": "Getting Started"}); out["page"] != "Getting-Started" || out["content"] != "hi" {
		t.Errorf("by its title = %v", out)
	}
	if out := suite.Call(t, "wiki_read", map[string]any{"repo": "acme/tools", "page": "Logo"}); !acctest.BoolOf(out["binary"]) || out["content"] != nil {
		t.Errorf("not text = %v", out)
	}
	holds(t, "no such page", suite.CallErr(t, "wiki_read", map[string]any{"repo": "acme/tools", "page": "Nope"}), "the wiki of acme/tools has no page Nope", "wiki_list")
}

func TestWikiListNone(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.NotFound("GET /repos/acme/tools/wiki/pages", "")
	suite := session(t, fj, Options{})

	// Forgejo says the same of a wiki turned off and one with no page yet
	holds(t, "a wiki turned off", suite.CallErr(t, "wiki_list", map[string]any{"repo": "acme/tools"}), "acme/tools has its wiki turned off", "repo_edit")
	fj.Answer("GET /repos/acme/tools", repoJSON("acme/tools", 7, `"has_wiki":true`))
	if out := suite.Call(t, "wiki_list", map[string]any{"repo": "acme/tools"}); len(acctest.Rows(t, out["pages"], "pages")) != 0 || out["note"] != "it has no wiki yet: wiki_write makes its first page" {
		t.Errorf("no page yet = %v", out)
	}
}

func TestWikiHistory(t *testing.T) {
	t.Parallel()

	fj := withWiki(t)
	call := "GET /repos/acme/tools/wiki/revisions/Home"
	fj.AnswerWhen(call, "page", "1", `{"count":3,"commits":[`+wikiChangeJSON("ccc333", "Third")+`,`+wikiChangeJSON("bbb222", "Second")+`]}`)
	fj.AnswerWhen(call, "page", "2", `{"count":3,"commits":[`+wikiChangeJSON("aaa111", "First")+`]}`)
	fj.NotFound("GET /repos/acme/tools/wiki/revisions/Nope", "")
	suite := session(t, fj, Options{})

	out := suite.Call(t, "wiki_history", map[string]any{"repo": "acme/tools", "page": "Home"})
	rows := acctest.Rows(t, out["edits"], "edits")
	said := make([]string, 0, len(rows))
	for _, row := range rows {
		said = append(said, acctest.Str(row["message"]))
	}
	if strings.Join(said, ",") != "Third,Second,First" || acctest.Num(t, out["total"], "total") != 3 || len(fj.Requests(call)) != 2 {
		t.Errorf("every page is read = %v", out)
	}

	out = suite.Call(t, "wiki_history", map[string]any{"repo": "acme/tools", "page": "Home", "limit": 1})
	if rows := acctest.Rows(t, out["edits"], "edits"); len(rows) != 1 || acctest.Num(t, out["next_offset"], "next_offset") != 1 || len(fj.Requests(call)) != 3 {
		t.Errorf("only as many pages as asked for are read = %v", out)
	}
	holds(t, "no such page", suite.CallErr(t, "wiki_history", map[string]any{"repo": "acme/tools", "page": "Nope"}), "has no page Nope")
}

func TestWikiWrite(t *testing.T) {
	t.Parallel()

	fj := withWiki(t)
	fj.AnswerMade("POST /repos/acme/tools/wiki/new", wikiPageJSON("Nope", "Nope", "hi"))
	fj.Answer("PATCH /repos/acme/tools/wiki/page/Home", wikiPageJSON("Start", "Start", "new\n"))
	suite := session(t, fj, everything)

	if out := suite.Call(t, "wiki_write", map[string]any{"repo": "acme/tools", "page": "Nope", "content": "hi", "dry_run": true}); changesOf(t, out) != "would make the wiki page Nope, 2 bytes" {
		t.Errorf("a new page, dry run = %v", out)
	}
	none(t, fj, "POST /repos/acme/tools/wiki/new")
	if out := suite.Call(t, "wiki_write", map[string]any{"repo": "acme/tools", "page": "Nope", "content": "hi", "message": "begin"}); acctest.Object(t, out["page"], "page")["page"] != "Nope" {
		t.Errorf("made = %v", out)
	}
	if sent := body(t, fj.Last("POST /repos/acme/tools/wiki/new")); sent["title"] != "Nope" || sent["content_base64"] != "aGk=" || sent["message"] != "begin" {
		t.Errorf("sent %v", sent)
	}

	out := suite.Call(t, "wiki_write", map[string]any{"repo": "acme/tools", "page": "Home", "title": "Start", "content": "new\n", "dry_run": true})
	if changesOf(t, out) != `would change the wiki page Home: rename it from "Home" to "Start", set its text, 4 bytes` {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "PATCH /repos/acme/tools/wiki/page/Home")

	// a rename alone sends the text it has, as Forgejo takes the text sent as the whole page
	suite.Call(t, "wiki_write", map[string]any{"repo": "acme/tools", "page": "Home", "title": "Start"})
	if sent := body(t, fj.Last("PATCH /repos/acme/tools/wiki/page/Home")); sent["title"] != "Start" || sent["content_base64"] != base64.StdEncoding.EncodeToString([]byte(homeText)) {
		t.Errorf("sent %v", sent)
	}

	text := filepath.Join(t.TempDir(), "home.md")
	if err := os.WriteFile(text, []byte(homeText), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := suite.Call(t, "wiki_write", map[string]any{"repo": "acme/tools", "page": "Home", "from": text, "title": "Home"}); out["note"] != "nothing to do: it is that way already" {
		t.Errorf("as it is = %v", out)
	}
	holds(t, "nothing given", suite.CallErr(t, "wiki_write", map[string]any{"repo": "acme/tools", "page": "Home"}), "nothing to change")
	holds(t, "a new page with no text", suite.CallErr(t, "wiki_write", map[string]any{"repo": "acme/tools", "page": "Nope"}), "content is required")
}

func TestWikiDelete(t *testing.T) {
	t.Parallel()

	fj := withWiki(t)
	fj.AnswerNothing("DELETE /repos/acme/tools/wiki/page/Home")
	suite := session(t, fj, everything)

	if out := suite.Call(t, "wiki_delete", map[string]any{"repo": "acme/tools", "page": "Home"}); changesOf(t, out) != "would delete the wiki page Home, with 3 changes in its history" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /repos/acme/tools/wiki/page/Home")
	if out := suite.Call(t, "wiki_delete", map[string]any{"repo": "acme/tools", "page": "Home", "confirm": true}); !strings.HasPrefix(changesOf(t, out), "deleted the wiki page Home") || out["page"] != nil {
		t.Errorf("with confirm = %v", out)
	}
	holds(t, "no such page", suite.CallErr(t, "wiki_delete", map[string]any{"repo": "acme/tools", "page": "Nope", "confirm": true}), "has no page Nope")
}

func TestWikiWriteTurnedOff(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.NotFound("GET /repos/acme/tools/wiki/page/Home", "")
	fj.NotFound("POST /repos/acme/tools/wiki/new", "")
	suite := session(t, fj, everything)

	holds(t, "a wiki turned off", suite.CallErr(t, "wiki_write", map[string]any{"repo": "acme/tools", "page": "Home", "content": "hi"}), "acme/tools has its wiki turned off: repo_edit with wiki true turns it on")
}
