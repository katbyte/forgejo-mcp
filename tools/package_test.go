package tools

import (
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
)

// packageJSON is a version of one of acme's generic packages, with what else is given.
func packageJSON(name, version string, more ...string) string {
	extra := ""
	if len(more) > 0 {
		extra = "," + strings.Join(more, ",")
	}

	return `{"id":701,"owner":{"login":"acme"},"creator":{"login":"alice"},"type":"generic","name":"` + name + `","version":"` + version + `","created_at":"2026-12-01T00:00:00Z",` +
		`"html_url":"https://forgejo.example.com/acme/-/packages/generic/` + name + `/` + version + `"` + extra + `}`
}

const linkedToTools = `"repository":{"full_name":"acme/tools"}`

func TestPackageListAndGet(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.AnswerList("GET /packages/acme", list(packageJSON("tool", "1.1.0", linkedToTools), packageJSON("tool", "1.0.0", linkedToTools), packageJSON("tool-extra", "0.1.0")), 3)
	fj.Answer("GET /packages/acme/generic/tool/1.0.0", packageJSON("tool", "1.0.0", linkedToTools))
	fj.Answer("GET /packages/acme/generic/tool/1.0.0/files", `[{"id":1,"name":"tool.tar.gz","size":2048,"sha256":"abc123"}]`)
	fj.NotFound("GET /packages/acme/generic/tool/9.9", "")
	suite := session(t, fj, Options{})

	rows := acctest.Rows(t, suite.Call(t, "package_list", map[string]any{"owner": "acme", "type": "Generic", "search": "tool"})["packages"], "packages")
	if len(rows) != 3 || rows[0]["repo"] != "acme/tools" || rows[0]["by"] != "alice" || rows[2]["repo"] != nil {
		t.Errorf("the packages = %v", rows)
	}
	if q := fj.Last("GET /packages/acme").Query; q.Get("type") != "generic" || q.Get("q") != "tool" {
		t.Errorf("asked %v", q)
	}

	out := suite.Call(t, "package_get", map[string]any{"owner": "acme", "type": "generic", "name": "tool", "version": "1.0.0"})
	if files := acctest.Rows(t, out["files"], "files"); len(files) != 1 || files[0]["sha256"] != "abc123" || out["version"] != "1.0.0" {
		t.Errorf("one = %v", out)
	}
	holds(t, "no such version", suite.CallErr(t, "package_get", map[string]any{"owner": "acme", "type": "generic", "name": "tool", "version": "9.9"}), "the generic package tool of acme has no version 9.9", "package_list")
	holds(t, "an unknown kind", suite.CallErr(t, "package_list", map[string]any{"owner": "acme", "type": "zip"}), `type is "zip": it is one of`)
	holds(t, "no kind", suite.CallErr(t, "package_get", map[string]any{"owner": "acme", "type": " ", "name": "tool", "version": "1"}), "type is required")
}

func TestPackageLinkAndDelete(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.AnswerList("GET /packages/acme", list(packageJSON("tool", "1.1.0", linkedToTools), packageJSON("tool-extra", "0.1.0")), 2)
	fj.AnswerMade("POST /packages/acme/generic/tool/-/link/site", "")
	fj.AnswerNothing("POST /packages/acme/generic/tool/-/unlink")
	fj.Fail("POST /packages/acme/generic/tool/-/link/nope", http.StatusNotFound, "repository not found")
	fj.Answer("GET /packages/acme/generic/tool/1.1.0/files", `[{"id":1,"name":"tool.tar.gz","size":2048},{"id":2,"name":"tool.sig","size":64}]`)
	fj.AnswerNothing("DELETE /packages/acme/generic/tool/1.1.0")
	suite := session(t, fj, everything)
	tool := map[string]any{"owner": "acme", "type": "generic", "name": "tool"}
	with := func(more map[string]any) map[string]any {
		in := map[string]any{}
		maps.Copy(in, tool)
		maps.Copy(in, more)

		return in
	}

	if out := suite.Call(t, "package_link", with(map[string]any{"repo": "acme/tools"})); out["note"] != "nothing to do: it is linked to acme/tools" {
		t.Errorf("linked already = %v", out)
	}
	if out := suite.Call(t, "package_link", with(map[string]any{"repo": "site", "dry_run": true})); changesOf(t, out) != "would link the generic package tool of acme to acme/site, which was linked to acme/tools" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /packages/acme/generic/tool/-/link/site")
	suite.Call(t, "package_link", with(map[string]any{"repo": "acme/site"}))
	if out := suite.Call(t, "package_link", with(map[string]any{"repo": ""})); changesOf(t, out) != "unlinked the generic package tool of acme from acme/tools" {
		t.Errorf("unlinked = %v", out)
	}
	if len(fj.Requests("POST /packages/acme/generic/tool/-/link/site")) != 1 || len(fj.Requests("POST /packages/acme/generic/tool/-/unlink")) != 1 {
		t.Errorf("the calls were %v", fj.Calls())
	}

	holds(t, "another owner's repository", suite.CallErr(t, "package_link", with(map[string]any{"repo": "bob/site"})), "repo bob/site is not acme's")
	holds(t, "no such repository", suite.CallErr(t, "package_link", with(map[string]any{"repo": "nope"})), "acme has no repository nope")
	holds(t, "no such package", suite.CallErr(t, "package_link", map[string]any{"owner": "acme", "type": "generic", "name": "tool-x", "repo": "site"}), "acme has no generic package tool-x")

	if out := suite.Call(t, "package_delete", with(map[string]any{"version": "1.1.0"})); changesOf(t, out) != "would delete version 1.1.0 of the generic package tool of acme, 2 files of 2112 bytes" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /packages/acme/generic/tool/1.1.0")
	if out := suite.Call(t, "package_delete", with(map[string]any{"version": "1.1.0", "confirm": true})); !strings.HasPrefix(changesOf(t, out), "deleted version 1.1.0") {
		t.Errorf("with confirm = %v", out)
	}
}
