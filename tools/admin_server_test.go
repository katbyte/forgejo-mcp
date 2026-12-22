package tools

import (
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
)

const cronsJSON = `[{"name":"update_mirrors","schedule":"@every 10m","next":"2026-12-01T00:10:00Z","prev":"2026-12-01T00:00:00Z","exec_times":12},{"name":"delete_inactive_accounts","schedule":"@annually","exec_times":0}]`

func TestAdminCron(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.AnswerList("GET /admin/cron", cronsJSON, 2)
	fj.AnswerNothing("POST /admin/cron/update_mirrors")
	suite := session(t, fj, everything)

	rows := acctest.Rows(t, suite.Call(t, "admin_cron_list", nil)["tasks"], "tasks")
	if len(rows) != 2 || rows[0]["last"] != "2026-12-01T00:00:00Z" || acctest.Num(t, rows[0]["runs"], "runs") != 12 || rows[1]["next"] != nil {
		t.Errorf("the tasks = %v", rows)
	}

	if out := suite.Call(t, "admin_cron_run", map[string]any{"task": "update_mirrors"}); changesOf(t, out) != "would start the task update_mirrors" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "POST /admin/cron/update_mirrors")
	out := suite.Call(t, "admin_cron_run", map[string]any{"task": "update_mirrors", "confirm": true})
	if changesOf(t, out) != "started the task update_mirrors" || !strings.Contains(acctest.Str(out["note"]), "admin_cron_list") {
		t.Errorf("with confirm = %v", out)
	}
	holds(t, "no such task", suite.CallErr(t, "admin_cron_run", map[string]any{"task": "Update_Mirrors", "confirm": true}), "the server has no task Update_Mirrors")
	holds(t, "no task", suite.CallErr(t, "admin_cron_run", map[string]any{"task": " "}), "task is required")
}

func TestAdminUnadopted(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.AnswerList("GET /admin/unadopted", `["acme/old","bob/copied"]`, 2)
	fj.AnswerListWhen("GET /admin/unadopted", "query", "acme/old", `["acme/old"]`, 1)
	fj.AnswerListWhen("GET /admin/unadopted", "query", "acme/gone", `[]`, 0)
	fj.AnswerNothing("POST /admin/unadopted/acme/old")
	fj.AnswerNothing("DELETE /admin/unadopted/acme/old")
	fj.Answer("GET /repos/acme/old", repoJSON("acme/old", 12))
	suite := session(t, fj, everything)

	if got := acctest.Strs(t, suite.Call(t, "admin_unadopted_list", map[string]any{"pattern": "*/*"})["repos"], "repos"); strings.Join(got, ",") != "acme/old,bob/copied" {
		t.Errorf("the repositories = %v", got)
	}
	if q := fj.Last("GET /admin/unadopted").Query; q.Get("query") != "*/*" {
		t.Errorf("asked %v", q)
	}

	if out := suite.Call(t, "admin_unadopted_adopt", map[string]any{"repo": "acme/old", "dry_run": true}); changesOf(t, out) != "would adopt acme/old" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /admin/unadopted/acme/old")
	if out := suite.Call(t, "admin_unadopted_adopt", map[string]any{"repo": "acme/old"}); changesOf(t, out) != "adopted acme/old" || out["url"] != "https://forgejo.example.com/acme/old" {
		t.Errorf("adopted and read back = %v", out)
	}
	holds(t, "not on disk", suite.CallErr(t, "admin_unadopted_adopt", map[string]any{"repo": "acme/gone"}), "acme/gone is not a repository on disk that Forgejo does not know of")
	holds(t, "not owner/name", suite.CallErr(t, "admin_unadopted_adopt", map[string]any{"repo": "old"}), `repo is "old": it is owner/name`)

	if out := suite.Call(t, "admin_unadopted_delete", map[string]any{"repo": "acme/old"}); changesOf(t, out) != "would delete the files of acme/old" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /admin/unadopted/acme/old")
	if out := suite.Call(t, "admin_unadopted_delete", map[string]any{"repo": "acme/old", "confirm": true}); changesOf(t, out) != "deleted the files of acme/old" {
		t.Errorf("with confirm = %v", out)
	}
}

func TestAdminRepoFlags(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/flags", `["beta","internal"]`)
	fj.AnswerNothing("GET /repos/acme/tools/flags/beta")
	fj.NotFound("GET /repos/acme/tools/flags/gamma", "")
	fj.AnswerNothing("PUT /repos/acme/tools/flags/gamma")
	fj.AnswerNothing("DELETE /repos/acme/tools/flags/beta")
	fj.AnswerNothing("PUT /repos/acme/tools/flags")
	fj.AnswerNothing("DELETE /repos/acme/tools/flags")
	suite := session(t, fj, everything)
	tools := func(more map[string]any) map[string]any {
		more["repo"] = "acme/tools"

		return more
	}

	if got := acctest.Strs(t, suite.Call(t, "admin_repo_flags", tools(map[string]any{}))["flags"], "flags"); strings.Join(got, ",") != "beta,internal" {
		t.Errorf("the flags = %v", got)
	}
	if out := suite.Call(t, "admin_repo_flags", tools(map[string]any{"flag": "beta"})); !acctest.BoolOf(out["has"]) {
		t.Errorf("beta = %v", out)
	}
	if out := suite.Call(t, "admin_repo_flags", tools(map[string]any{"flag": "gamma"})); !acctest.IsBool(out["has"], false) {
		t.Errorf("gamma = %v", out)
	}

	out := suite.Call(t, "admin_repo_flags_set", tools(map[string]any{"add": []string{"gamma", "internal"}, "remove": []string{"beta", "delta"}, "dry_run": true}))
	if got := strings.Join(acctest.Strs(t, out["changes"], "changes"), "; "); got != "would put on gamma; would take off beta" {
		t.Errorf("only what is not that way already; a dry run = %q", got)
	}
	none(t, fj, "PUT /repos/acme/tools/flags/gamma", "DELETE /repos/acme/tools/flags/beta")
	suite.Call(t, "admin_repo_flags_set", tools(map[string]any{"add": []string{"gamma"}, "remove": []string{"beta"}}))
	if len(fj.Requests("PUT /repos/acme/tools/flags/gamma")) != 1 || len(fj.Requests("DELETE /repos/acme/tools/flags/beta")) != 1 {
		t.Errorf("the calls were %v", fj.Calls())
	}

	out = suite.Call(t, "admin_repo_flags_set", tools(map[string]any{"flags": []string{"internal", "gamma", " "}}))
	if got := strings.Join(acctest.Strs(t, out["changes"], "changes"), "; "); got != "put on gamma; took off beta" {
		t.Errorf("set whole = %q", got)
	}
	if sent := body(t, fj.Last("PUT /repos/acme/tools/flags")); strings.Join(acctest.Strs(t, sent["flags"], "flags"), ",") != "internal,gamma" {
		t.Errorf("sent %v", sent)
	}
	if out := suite.Call(t, "admin_repo_flags_set", tools(map[string]any{"flags": []string{}})); changesOf(t, out) != "took off beta, internal" || len(fj.Requests("DELETE /repos/acme/tools/flags")) != 1 {
		t.Errorf("an empty list takes every one off = %v", out)
	}

	if out := suite.Call(t, "admin_repo_flags_set", tools(map[string]any{"add": []string{"beta"}})); out["note"] != "nothing to do: it is that way already" {
		t.Errorf("as it is = %v", out)
	}
	holds(t, "both ways", suite.CallErr(t, "admin_repo_flags_set", tools(map[string]any{"flags": []string{"a"}, "add": []string{"b"}})), "give flags, or add and remove, not both")
	holds(t, "on and off", suite.CallErr(t, "admin_repo_flags_set", tools(map[string]any{"add": []string{"gamma"}, "remove": []string{"gamma"}})), "gamma is in both add and remove")
	holds(t, "nothing given", suite.CallErr(t, "admin_repo_flags_set", tools(map[string]any{})), "nothing to change")
}
