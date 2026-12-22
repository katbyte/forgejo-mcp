package tools

import (
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
)

func TestTemplateList(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.Answer("GET /gitignore/templates", `["Go","Node"]`)
	fj.Answer("GET /gitignore/templates/Go", `{"name":"Go","source":"*.exe\n*.test\n"}`)
	fj.NotFound("GET /gitignore/templates/Cobol", "")
	fj.Answer("GET /licenses", `[{"key":"mit","name":"MIT License"}]`)
	fj.Answer("GET /licenses/mit", `{"key":"mit","name":"MIT License","body":"MIT License\n\nCopyright","implementation":"Create a text file named LICENSE"}`)
	suite := session(t, fj, Options{})

	if got := names(t, suite.Call(t, "template_list", map[string]any{"kind": "gitignore"}), "templates", "name"); strings.Join(got, " ") != "Go Node" {
		t.Errorf("the .gitignore templates = %v", got)
	}
	if one := acctest.Rows(t, suite.Call(t, "template_list", map[string]any{"kind": "gitignore", "name": "Go"})["templates"], "templates"); one[0]["text"] != "*.exe\n*.test\n" {
		t.Errorf("one, whole, with its lines = %v", one)
	}
	if one := acctest.Rows(t, suite.Call(t, "template_list", map[string]any{"kind": "License", "name": "mit"})["templates"], "templates"); one[0]["text"] != "MIT License\n\nCopyright" || one[0]["how"] == nil {
		t.Errorf("a licence = %v", one)
	}
	if got := names(t, suite.Call(t, "template_list", map[string]any{"kind": "license"}), "templates", "name"); strings.Join(got, " ") != "mit" {
		t.Errorf("the licences = %v", got)
	}
	holds(t, "one there is not", suite.CallErr(t, "template_list", map[string]any{"kind": "gitignore", "name": "Cobol"}), "there is no .gitignore template Cobol")
	holds(t, "an unknown kind", suite.CallErr(t, "template_list", map[string]any{"kind": "readme"}), "gitignore or license")
}

func TestCommitSigningKey(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerText("GET /signing-key.gpg", "text/plain", "-----BEGIN PGP PUBLIC KEY BLOCK-----\n...\n")
	fj.AnswerText("GET /signing-key.ssh", "text/plain", "")
	fj.NotFound("GET /repos/acme/tools/signing-key.gpg", "")
	suite := session(t, fj, Options{})

	if out := suite.Call(t, "commit_signing_key", nil); !strings.HasPrefix(acctest.Str(out["key"]), "-----BEGIN PGP") || out["kind"] != "gpg" {
		t.Errorf("the server's = %v", out)
	}
	if out := suite.Call(t, "commit_signing_key", map[string]any{"kind": "ssh"}); out["key"] != nil || !strings.Contains(acctest.Str(out["note"]), "has no SSH signing key") {
		t.Errorf("none = %v", out)
	}
	if out := suite.Call(t, "commit_signing_key", map[string]any{"repo": "acme/tools"}); !strings.Contains(acctest.Str(out["note"]), "acme/tools has no GPG signing key") {
		t.Errorf("a repository's = %v", out)
	}
	holds(t, "a repository's SSH key", suite.CallErr(t, "commit_signing_key", map[string]any{"kind": "ssh", "repo": "acme/tools"}), "GPG key of its own only")
	holds(t, "an unknown kind", suite.CallErr(t, "commit_signing_key", map[string]any{"kind": "x509"}), "gpg or ssh")
}

func TestMarkupRender(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerText("POST /markdown", "text/html", "<p>hi <strong>there</strong></p>\n<p>next</p>\n")
	fj.AnswerText("POST /markup", "text/html", "<p>file</p>\n")
	suite := session(t, fj, Options{})

	if out := suite.Call(t, "markup_render", map[string]any{"text": "hi **there**\n\nnext", "repo": "acme/tools", "comment": true}); out["html"] != "<p>hi <strong>there</strong></p>\n<p>next</p>\n" {
		t.Errorf("rendered = %v", out)
	}
	if sent := body(t, fj.Last("POST /markdown")); sent["Mode"] != "comment" || sent["Context"] != "acme/tools" {
		t.Errorf("sent %v", sent)
	}

	// as a file of the repository, its links made from the branch it is on
	suite.Call(t, "markup_render", map[string]any{"text": "x", "repo": "acme/tools", "path": "/docs/a.md/"})
	if sent := body(t, fj.Last("POST /markup")); sent["Mode"] != "file" || sent["FilePath"] != "docs/a.md" || sent["BranchPath"] != "branch/main" || sent["Context"] != "acme/tools" {
		t.Errorf("sent %v", sent)
	}

	holds(t, "no text", suite.CallErr(t, "markup_render", map[string]any{"text": ""}), "text is required")
	holds(t, "a path with no repository", suite.CallErr(t, "markup_render", map[string]any{"text": "x", "path": "a.md"}), "need repo")
	holds(t, "two ways at once", suite.CallErr(t, "markup_render", map[string]any{"text": "x", "repo": "acme/tools", "comment": true, "wiki": true}), "not more than one")
}
