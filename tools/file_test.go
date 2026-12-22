package tools

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
)

const (
	readmeSHA = "4444444444dddddddddddddddddddddddddddddd"
	readmeAt  = `{"name":"README.md","path":"README.md","type":"file","size":12,"sha":"` + readmeSHA + `","last_commit_sha":"` + mainSHA + `","last_commit_when":"2026-12-01T00:00:00Z"}`
	docsAt    = `{"name":"docs","path":"docs","type":"dir","sha":"5555555555eeeeeeeeeeeeeeeeeeeeeeeeeeeeee"}`
	guideAt   = `{"name":"guide.md","path":"docs/guide.md","type":"file","size":5,"sha":"6666666666ffffffffffffffffffffffffffffff"}`
	committed = `{"commit":{"sha":"` + workSHA + `"}}`
)

func TestFileList(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/contents", list(readmeAt, docsAt))
	fj.Answer("GET /repos/acme/tools/contents/docs", list(guideAt))
	fj.Answer("GET /repos/acme/tools/contents/README.md", readmeAt)
	fj.NotFound("GET /repos/acme/tools/contents/gone", "")
	suite := session(t, fj, Options{})

	out := suite.Call(t, "file_list", map[string]any{"repo": "acme/tools", "ref": "v1.0"})
	rows := acctest.Rows(t, out["entries"], "entries")
	if len(rows) != 2 || rows[0]["kind"] != "file" || rows[0]["last_commit"] != mainSHA || rows[1]["kind"] != "dir" {
		t.Errorf("the top = %v", rows)
	}
	if q := fj.Last("GET /repos/acme/tools/contents").Query; q.Get("ref") != "v1.0" {
		t.Errorf("asked %v", q)
	}

	// a folder in either shape Forgejo answers, and a file is a list of itself
	if got := names(t, suite.Call(t, "file_list", map[string]any{"repo": "acme/tools", "path": "/docs/"}), "entries", "path"); strings.Join(got, " ") != "docs/guide.md" {
		t.Errorf("a folder = %v", got)
	}
	if got := names(t, suite.Call(t, "file_list", map[string]any{"repo": "acme/tools", "path": "README.md"}), "entries", "path"); strings.Join(got, " ") != "README.md" {
		t.Errorf("a file = %v", got)
	}
	holds(t, "nothing there", suite.CallErr(t, "file_list", map[string]any{"repo": "acme/tools", "path": "gone", "ref": "v1.0"}), "acme/tools has nothing at gone at v1.0")
}

func TestFileRead(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/contents/README.md", readmeAt)
	fj.AnswerText("GET /repos/acme/tools/raw/README.md", "text/plain", "# Tools\n\n\tx\n")
	fj.Answer("GET /repos/acme/tools/contents/logo.png", strings.Replace(readmeAt, "README.md", "logo.png", 2))
	fj.AnswerText("GET /repos/acme/tools/raw/logo.png", "image/png", string(pngHeader))
	fj.Answer("GET /repos/acme/tools/contents/big.txt", strings.Replace(readmeAt, "README.md", "big.txt", 2))
	fj.AnswerText("GET /repos/acme/tools/raw/big.txt", "text/plain", strings.Repeat("y", fileMost+1))
	fj.Answer("GET /repos/acme/tools/contents/docs", list(guideAt))
	suite := session(t, fj, Options{})

	out := suite.Call(t, "file_read", map[string]any{"repo": "acme/tools", "path": "README.md"})
	if out["content"] != "# Tools\n\n\tx\n" || out["sha"] != readmeSHA {
		t.Errorf("a file, as it is = %v", out)
	}
	if out := suite.Call(t, "file_read", map[string]any{"repo": "acme/tools", "path": "logo.png"}); !acctest.BoolOf(out["binary"]) || out["content"] != nil {
		t.Errorf("a picture = %v", out)
	}
	if out := suite.Call(t, "file_read", map[string]any{"repo": "acme/tools", "path": "big.txt"}); !acctest.BoolOf(out["truncated"]) || len(acctest.Str(out["content"])) != fileMost {
		t.Errorf("a file longer than an answer holds = truncated %v", out["truncated"])
	}
	holds(t, "a folder", suite.CallErr(t, "file_read", map[string]any{"repo": "acme/tools", "path": "docs"}), "docs of acme/tools is a folder", "file_list")
}

func TestFileDownload(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerText("GET /repos/acme/tools/media/docs/guide.md", "text/plain", "whole")
	fj.AnswerText("GET /repos/acme/tools/raw/docs/guide.md", "text/plain", "version https://git-lfs.github.com/spec/v1\n")
	suite := session(t, fj, Options{})
	dir := t.TempDir()

	out := suite.Call(t, "file_download", map[string]any{"repo": "acme/tools", "path": "docs/guide.md", "to": dir})
	if acctest.Str(out["saved"]) != filepath.Join(dir, "guide.md") || acctest.Num(t, out["bytes"], "bytes") != 5 {
		t.Errorf("saved = %v", out)
	}
	pointer := filepath.Join(dir, "pointer.txt")
	suite.Call(t, "file_download", map[string]any{"repo": "acme/tools", "path": "docs/guide.md", "to": pointer, "pointer": true})
	if got, _ := os.ReadFile(pointer); !strings.HasPrefix(string(got), "version https://git-lfs") { //nolint:gosec // G304: a file the test made
		t.Errorf("the pointer = %q", got)
	}
	holds(t, "a file there already", suite.CallErr(t, "file_download", map[string]any{"repo": "acme/tools", "path": "docs/guide.md", "to": pointer}), "is there already")
}

func TestFileWrite(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.NotFound("GET /repos/acme/tools/contents/docs/new.md", "")
	fj.AnswerMade("POST /repos/acme/tools/contents/docs/new.md", committed)
	fj.Answer("GET /repos/acme/tools/contents/README.md", readmeAt)
	fj.AnswerText("GET /repos/acme/tools/raw/README.md", "text/plain", "# Tools old\n")
	fj.Answer("PUT /repos/acme/tools/contents/README.md", committed)
	suite := session(t, fj, everything)

	if out := suite.Call(t, "file_write", map[string]any{"repo": "acme/tools", "path": "docs/new.md", "content": "hello", "dry_run": true}); changesOf(t, out) != "would make docs/new.md, 5 bytes, on main" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /repos/acme/tools/contents/docs/new.md")

	out := suite.Call(t, "file_write", map[string]any{"repo": "acme/tools", "path": "docs/new.md", "content": "hello", "new_branch": "add-docs", "author_name": "Bob", "author_email": "bob@example.com"})
	if out["commit"] != workSHA || out["branch"] != "add-docs" || changesOf(t, out) != "made docs/new.md, 5 bytes, on the new branch add-docs from main" {
		t.Errorf("made = %v", out)
	}
	sent := body(t, fj.Last("POST /repos/acme/tools/contents/docs/new.md"))
	if sent["content"] != base64.StdEncoding.EncodeToString([]byte("hello")) || sent["message"] != "Make docs/new.md" || sent["new_branch"] != "add-docs" || acctest.Object(t, sent["author"], "author")["name"] != "Bob" {
		t.Errorf("sent %v", sent)
	}

	// a file there is replaced with its sha; one that holds it already is left
	suite.Call(t, "file_write", map[string]any{"repo": "acme/tools", "path": "README.md", "content": "# Tools\n", "message": "Say it"})
	if sent := body(t, fj.Last("PUT /repos/acme/tools/contents/README.md")); sent["sha"] != readmeSHA || sent["message"] != "Say it" {
		t.Errorf("sent %v", sent)
	}
	if out := suite.Call(t, "file_write", map[string]any{"repo": "acme/tools", "path": "README.md", "content": "# Tools old\n"}); out["note"] != "nothing to do: README.md holds that already" || len(fj.Requests("PUT /repos/acme/tools/contents/README.md")) != 1 {
		t.Errorf("the same again = %v", out)
	}

	holds(t, "changed since it was read", suite.CallErr(t, "file_write", map[string]any{"repo": "acme/tools", "path": "README.md", "content": "x", "sha": "9999999999"}), "has changed since sha 9999999999 was read")
	holds(t, "both content and from", suite.CallErr(t, "file_write", map[string]any{"repo": "acme/tools", "path": "README.md", "content": "x", "from": "/x"}), "not both")
	holds(t, "a relative from", suite.CallErr(t, "file_write", map[string]any{"repo": "acme/tools", "path": "README.md", "from": "notes.txt"}), "full path")
	holds(t, "a folder as from", suite.CallErr(t, "file_write", map[string]any{"repo": "acme/tools", "path": "README.md", "from": t.TempDir()}), "is a folder")
	holds(t, "moving what is not there", suite.CallErr(t, "file_write", map[string]any{"repo": "acme/tools", "path": "docs/b.md", "rename": "docs/new.md", "content": "x"}), "there is no docs/new.md on main to move")
}

func TestFileWriteFrom(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.NotFound("GET /repos/acme/tools/contents/logo.png", "")
	fj.AnswerMade("POST /repos/acme/tools/contents/logo.png", committed)
	suite := session(t, fj, everything)

	suite.Call(t, "file_write", map[string]any{"repo": "acme/tools", "path": "logo.png", "from": picture(t)})
	if sent := body(t, fj.Last("POST /repos/acme/tools/contents/logo.png")); sent["content"] != base64.StdEncoding.EncodeToString(pngHeader) {
		t.Errorf("a local file is sent as it is, and sent %v", sent)
	}
}

func TestFileDelete(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/contents/README.md", readmeAt)
	fj.Answer("DELETE /repos/acme/tools/contents/README.md", committed)
	fj.Answer("GET /repos/acme/tools/contents/docs", list(guideAt))
	suite := session(t, fj, everything)

	if out := suite.Call(t, "file_delete", map[string]any{"repo": "acme/tools", "path": "README.md"}); changesOf(t, out) != "would delete README.md, 12 bytes, on main" || !acctest.BoolOf(out["dry_run"]) {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /repos/acme/tools/contents/README.md")
	if out := suite.Call(t, "file_delete", map[string]any{"repo": "acme/tools", "path": "README.md", "confirm": true}); out["commit"] != workSHA || changesOf(t, out) != "deleted README.md, 12 bytes, on main" {
		t.Errorf("with confirm = %v", out)
	}
	if sent := body(t, fj.Last("DELETE /repos/acme/tools/contents/README.md")); sent["sha"] != readmeSHA || sent["message"] != "Delete README.md" {
		t.Errorf("sent %v", sent)
	}
	holds(t, "a folder", suite.CallErr(t, "file_delete", map[string]any{"repo": "acme/tools", "path": "docs", "confirm": true}), "is a folder", "file_commit")
	holds(t, "changed since it was read", suite.CallErr(t, "file_delete", map[string]any{"repo": "acme/tools", "path": "README.md", "sha": "9999999999", "confirm": true}), "has changed since")
}

func TestFileCommit(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/contents/README.md", readmeAt)
	fj.Answer("GET /repos/acme/tools/contents/docs/guide.md", guideAt)
	fj.AnswerMade("POST /repos/acme/tools/contents", committed)
	suite := session(t, fj, everything)
	files := []map[string]any{
		{"op": "create", "path": "docs/new.md", "content": "new"},
		{"op": "update", "path": "README.md", "content": "# Tools\n"},
		{"op": "update", "path": "docs/moved.md", "from": "docs/guide.md", "content": "moved"},
		{"op": "delete", "path": "README.md"},
	}

	out := suite.Call(t, "file_commit", map[string]any{"repo": "acme/tools", "files": files, "dry_run": true})
	if got := strings.Join(acctest.Strs(t, out["changes"], "changes"), "; "); got != "would create docs/new.md; would update README.md; would update docs/moved.md from docs/guide.md; would delete README.md" || out["note"] != "on main" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /repos/acme/tools/contents")

	out = suite.Call(t, "file_commit", map[string]any{"repo": "acme/tools", "files": files})
	if out["commit"] != workSHA || acctest.Strs(t, out["changes"], "changes")[0] != "created docs/new.md" {
		t.Errorf("committed = %v", out)
	}
	sent := body(t, fj.Last("POST /repos/acme/tools/contents"))
	ops := acctest.Rows(t, sent["files"], "files")
	if len(ops) != 4 || ops[1]["sha"] != readmeSHA || ops[2]["from_path"] != "docs/guide.md" || ops[2]["sha"] != "6666666666ffffffffffffffffffffffffffffff" || sent["message"] != "Change 4 files" {
		t.Errorf("sent %v", sent)
	}

	holds(t, "no files", suite.CallErr(t, "file_commit", map[string]any{"repo": "acme/tools", "files": []any{}}), "files is required")
	holds(t, "an unknown op", suite.CallErr(t, "file_commit", map[string]any{"repo": "acme/tools", "files": []map[string]any{{"op": "copy", "path": "a"}}}), "it is create, update or delete")
	holds(t, "no content to write", suite.CallErr(t, "file_commit", map[string]any{"repo": "acme/tools", "files": []map[string]any{{"op": "create", "path": "a"}}}), "content is required to create it")
}

func TestFilePatch(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/branches/main", branchJSON("main", mainSHA))
	fj.AnswerMade("POST /repos/acme/tools/diffpatch", committed)
	suite := session(t, fj, everything)
	diff := "diff --git a/README.md b/README.md\n--- a/README.md\n+++ b/README.md\n@@ -1 +1 @@\n-old\n+new"

	if out := suite.Call(t, "file_patch", map[string]any{"repo": "acme/tools", "diff": diff, "dry_run": true}); changesOf(t, out) != "would apply a diff touching 1 file on main" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /repos/acme/tools/diffpatch")
	if out := suite.Call(t, "file_patch", map[string]any{"repo": "acme/tools", "diff": diff}); out["commit"] != workSHA {
		t.Errorf("applied = %v", out)
	}

	// the branch's commit is sent, so a branch that moved on refuses it; the diff ends in a line break, as git needs
	if sent := body(t, fj.Last("POST /repos/acme/tools/diffpatch")); sent["sha"] != mainSHA || sent["content"] != diff+"\n" {
		t.Errorf("sent %v", sent)
	}
	holds(t, "no diff", suite.CallErr(t, "file_patch", map[string]any{"repo": "acme/tools", "diff": " "}), "diff is required")
}
