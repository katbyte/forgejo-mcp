package tools

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
)

func TestGitRefs(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/git/refs", `[{"ref":"refs/heads/main","object":{"sha":"`+mainSHA+`","type":"commit"}},{"ref":"refs/tags/v2.0","object":{"sha":"3333333333cccccccccccccccccccccccccccccc","type":"tag"}}]`)
	fj.Answer("GET /repos/acme/tools/git/refs/tags/v2", `[{"ref":"refs/tags/v2.0","object":{"sha":"3333333333cccccccccccccccccccccccccccccc","type":"tag"}}]`)
	suite := session(t, fj, Options{})

	rows := acctest.Rows(t, suite.Call(t, "git_refs", map[string]any{"repo": "acme/tools"})["refs"], "refs")
	if len(rows) != 2 || rows[0]["ref"] != "refs/heads/main" || rows[1]["kind"] != "tag" {
		t.Errorf("every ref = %v", rows)
	}

	// a prefix may be given with refs/ or without, and with a slash inside, which goes as one part of the address
	if got := names(t, suite.Call(t, "git_refs", map[string]any{"repo": "acme/tools", "prefix": "refs/tags/v2/"}), "refs", "ref"); strings.Join(got, " ") != "refs/tags/v2.0" {
		t.Errorf("under a prefix = %v", got)
	}
}

func TestGitTree(t *testing.T) {
	t.Parallel()

	entry := func(path string) string {
		return `{"path":"` + path + `","mode":"100644","type":"blob","sha":"` + readmeSHA + `","size":3}`
	}
	fj := withRepo(t)
	suite := session(t, fj, Options{})

	// Forgejo answers a page of its own size, so a longer list is read a page at a time and cut to what was asked
	fj.Answer("GET /repos/acme/tools/git/trees/main", `{"sha":"t1","total_count":3,"truncated":false,"tree":[`+entry("a")+`,`+entry("b")+`]}`)
	out := suite.Call(t, "git_tree", map[string]any{"repo": "acme/tools", "tree": "main", "recursive": true, "limit": 2})
	if got := names(t, out, "entries", "path"); strings.Join(got, " ") != "a b" || acctest.Num(t, out["total"], "total") != 3 {
		t.Errorf("a page = %v", out)
	}
	q := fj.Last("GET /repos/acme/tools/git/trees/main").Query
	if q.Get("recursive") != "true" || q.Get("per_page") != "2" || q.Get("page") != "1" {
		t.Errorf("asked %v", q)
	}

	fj.AnswerWhen("GET /repos/acme/tools/git/trees/main", "page", "2", `{"sha":"t1","total_count":3,"truncated":true,"tree":[`+entry("c")+`]}`)
	out = suite.Call(t, "git_tree", map[string]any{"repo": "acme/tools", "tree": "main", "limit": 2, "offset": 2})
	if got := names(t, out, "entries", "path"); strings.Join(got, " ") != "c" || !acctest.BoolOf(out["truncated"]) {
		t.Errorf("the last page = %v", out)
	}
	if q := fj.Last("GET /repos/acme/tools/git/trees/main").Query; q.Get("page") != "2" {
		t.Errorf("asked %v", q)
	}
}

func TestGitBlob(t *testing.T) {
	t.Parallel()

	text := base64.StdEncoding.EncodeToString([]byte("line one\nline two\n"))
	picture := base64.StdEncoding.EncodeToString(pngHeader)
	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/git/blobs/"+readmeSHA, `{"sha":"`+readmeSHA+`","size":18,"encoding":"base64","content":"`+text+`"}`)
	fj.Answer("GET /repos/acme/tools/git/blobs", `[{"sha":"`+readmeSHA+`","size":18,"encoding":"base64","content":"`+text+`"},{"sha":"p","size":33,"encoding":"base64","content":"`+picture+`"}]`)
	suite := session(t, fj, Options{})

	one := acctest.Rows(t, suite.Call(t, "git_blob", map[string]any{"repo": "acme/tools", "shas": []string{readmeSHA}})["blobs"], "blobs")
	if len(one) != 1 || one[0]["content"] != "line one\nline two\n" {
		t.Errorf("one blob, as text = %v", one)
	}
	both := acctest.Rows(t, suite.Call(t, "git_blob", map[string]any{"repo": "acme/tools", "shas": []string{readmeSHA, " p "}})["blobs"], "blobs")
	if len(both) != 2 || both[1]["base64"] != picture || both[1]["content"] != nil {
		t.Errorf("a blob that is not text = %v", both)
	}
	if q := fj.Last("GET /repos/acme/tools/git/blobs").Query; q.Get("shas") != readmeSHA+",p" {
		t.Errorf("asked %v", q)
	}
	holds(t, "no shas", suite.CallErr(t, "git_blob", map[string]any{"repo": "acme/tools", "shas": []string{" "}}), "shas is required")
}
