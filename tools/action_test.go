package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/katbyte/forgejo-mcp/sdk/forgejotest"
	"github.com/katbyte/go-kt/mcp/acctest"
)

// runJSON is run 12 of acme/tools's build.yml, started by hand with two inputs.
const runJSON = `{"id":201,"index_in_repo":12,"workflow_id":"build.yml","title":"Build","event":"workflow_dispatch","trigger_event":"workflow_dispatch","prettyref":"main",` +
	`"commit_sha":"` + workSHA + `","status":"success","started":"2026-12-01T00:00:00Z","created":"2026-12-01T00:00:00Z","duration":90000000000,` +
	`"html_url":"https://forgejo.example.com/acme/tools/actions/runs/12","trigger_user":{"login":"alice"},"event_payload":"{\"inputs\":{\"level\":\"debug\",\"n\":3}}"}`

func TestActionWords(t *testing.T) {
	t.Parallel()

	for given, want := range map[string]string{"": "", " main ": "refs/heads/main", "refs/tags/v1": "refs/tags/v1"} { //nolint:gocritic // mapKey: the spaces are what is tested
		if got := fullRef(given); got != want {
			t.Errorf("fullRef(%q) = %q, wants %q", given, got, want)
		}
	}
	if got, err := statusesOf([]string{" Failure", "running"}); err != nil || strings.Join(got, ",") != "failure,running" {
		t.Errorf("statusesOf = %v, %v", got, err)
	}
	if _, err := statusesOf([]string{"broken"}); err == nil || !strings.Contains(err.Error(), `status "broken" is not one`) {
		t.Errorf("an unknown status = %v", err)
	}
}

func TestActionRunsAndTasks(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools/actions/runs", `{"total_count":1,"workflow_runs":[`+runJSON+`]}`)
	fj.AnswerWhen("GET /repos/acme/tools/actions/runs", "run_number", "99", `{"total_count":0,"workflow_runs":[]}`)
	fj.Answer("GET /repos/acme/tools/actions/tasks", `{"total_count":1,"workflow_runs":[{"id":301,"run_number":12,"name":"test","workflow_id":"build.yml","display_title":"Build","event":"push","head_branch":"main","head_sha":"`+workSHA+`","status":"failure","url":"https://forgejo.example.com/acme/tools/actions/runs/12/jobs/0"}]}`)
	suite := session(t, fj, Options{})

	out := suite.Call(t, "action_runs", map[string]any{"repo": "acme/tools", "workflow": "build.yml", "ref": "main", "commit": workSHA, "event": []string{"push"}, "status": []string{"Success"}})
	rows := acctest.Rows(t, out["runs"], "runs")
	if len(rows) != 1 || acctest.Num(t, rows[0]["number"], "number") != 12 || rows[0]["took"] != "1m30s" || rows[0]["by"] != "alice" || acctest.Num(t, out["total"], "total") != 1 {
		t.Errorf("the runs = %v", out)
	}
	if inputs := acctest.Object(t, rows[0]["inputs"], "inputs"); inputs["level"] != "debug" || inputs["n"] != "3" {
		t.Errorf("what it was started with = %v", inputs)
	}
	q := fj.Last("GET /repos/acme/tools/actions/runs").Query
	if q.Get("workflow_id") != "build.yml" || q.Get("ref") != "refs/heads/main" || q.Get("head_sha") != workSHA || q.Get("event") != "push" || q.Get("status") != "success" {
		t.Errorf("a branch is asked for by its whole ref; asked %v", q)
	}
	holds(t, "no such run", suite.CallErr(t, "action_runs", map[string]any{"repo": "acme/tools", "run": 99}), "acme/tools has no run 99")
	holds(t, "an unknown status", suite.CallErr(t, "action_runs", map[string]any{"repo": "acme/tools", "status": []string{"broken"}}), "is not one")

	tasks := acctest.Rows(t, suite.Call(t, "action_tasks", map[string]any{"repo": "acme/tools", "status": []string{"failure"}})["tasks"], "tasks")
	if len(tasks) != 1 || tasks[0]["job"] != "test" || acctest.Num(t, tasks[0]["run"], "run") != 12 || tasks[0]["branch"] != "main" {
		t.Errorf("the tasks = %v", tasks)
	}
	if q := fj.Last("GET /repos/acme/tools/actions/tasks").Query; q.Get("status") != "failure" {
		t.Errorf("asked %v", q)
	}
}

func TestActionJobs(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	job := `{"id":401,"name":"test","status":"waiting","runs_on":["docker"],"needs":["build"],"attempt":1,"repo_id":7}`
	fj.Answer("GET /repos/acme/tools/actions/runners/jobs", list(job))
	fj.Answer("GET /orgs/acme/actions/runners/jobs", list(job, `{"id":402,"name":"lint","status":"waiting","runs_on":["docker"],"repo_id":7}`))
	fj.Answer("GET /user/actions/runners/jobs", list())
	fj.Answer("GET /admin/actions/runners/jobs", list(`{"id":403,"name":"gone","status":"waiting","runs_on":["arm"],"repo_id":99}`))
	fj.NotFound("GET /repositories/99", "")
	suite := session(t, fj, Options{})

	rows := acctest.Rows(t, suite.Call(t, "action_jobs", map[string]any{"repo": "acme/tools", "labels": []string{"docker", "linux"}})["jobs"], "jobs")
	if len(rows) != 1 || rows[0]["repo"] != "acme/tools" || strings.Join(acctest.Strs(t, rows[0]["needs"], "needs"), ",") != "build" {
		t.Errorf("a repository's = %v", rows)
	}
	if q := fj.Last("GET /repos/acme/tools/actions/runners/jobs").Query; q.Get("labels") != "docker,linux" {
		t.Errorf("asked %v", q)
	}

	// each repository is named once, however many of its jobs wait
	rows = acctest.Rows(t, suite.Call(t, "action_jobs", map[string]any{"org": "acme"})["jobs"], "jobs")
	if len(rows) != 2 || rows[1]["repo"] != "acme/tools" || len(fj.Requests("GET /repositories/7")) != 1 {
		t.Errorf("an organization's = %v", rows)
	}
	suite.Call(t, "action_jobs", map[string]any{"mine": true})
	if rows := acctest.Rows(t, suite.Call(t, "action_jobs", map[string]any{"instance": true})["jobs"], "jobs"); rows[0]["repo"] != "99" {
		t.Errorf("a repository that cannot be read goes by its number = %v", rows)
	}
	holds(t, "no place", suite.CallErr(t, "action_jobs", nil), "give one of repo, org, mine or instance")
}

func TestActionDispatch(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerMade("POST /repos/acme/tools/actions/workflows/build.yml/dispatches", `{"id":201,"run_number":12,"jobs":["test"]}`)
	fj.Answer("GET /repos/acme/tools/actions/runs/201", runJSON)
	fj.NotFound("POST /repos/acme/tools/actions/workflows/nope.yml/dispatches", "")
	suite := session(t, fj, everything)

	if out := suite.Call(t, "action_dispatch", map[string]any{"repo": "acme/tools", "workflow": "build.yml", "inputs": map[string]string{"n": "3", "level": "debug"}, "dry_run": true}); changesOf(t, out) != "would start build.yml on main, with level=debug, n=3" {
		t.Errorf("the default branch unless given; a dry run = %v", out)
	}
	none(t, fj, "POST /repos/acme/tools/actions/workflows/build.yml/dispatches")

	out := suite.Call(t, "action_dispatch", map[string]any{"repo": "acme/tools", "workflow": "build.yml", "ref": "main", "inputs": map[string]string{"level": "debug", "colour": "red"}})
	if changesOf(t, out) != "started build.yml on main, with colour=red, level=debug" || acctest.Num(t, acctest.Object(t, out["run"], "run")["number"], "number") != 12 {
		t.Errorf("started = %v", out)
	}
	if out["note"] != "the workflow takes no input colour, so Forgejo dropped it" {
		t.Errorf("an input dropped is named = %v", out["note"])
	}
	if sent := body(t, fj.Last("POST /repos/acme/tools/actions/workflows/build.yml/dispatches")); sent["ref"] != "main" || !acctest.BoolOf(sent["return_run_info"]) {
		t.Errorf("sent %v", sent)
	}
	holds(t, "no such workflow", suite.CallErr(t, "action_dispatch", map[string]any{"repo": "acme/tools", "workflow": "nope.yml"}), "acme/tools has no workflow nope.yml on main that can be started by hand")
	holds(t, "no workflow", suite.CallErr(t, "action_dispatch", map[string]any{"repo": "acme/tools", "workflow": " "}), "workflow is required")
}

func TestActionSecrets(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerList("GET /repos/acme/tools/actions/secrets", list(`{"name":"DEPLOY_KEY","created_at":"2026-12-01T00:00:00Z"}`), 1)
	fj.AnswerList("GET /orgs/acme/actions/secrets", list(), 0)
	fj.AnswerNothing("PUT /repos/acme/tools/actions/secrets/DEPLOY_KEY")
	fj.AnswerMade("PUT /orgs/acme/actions/secrets/TOKEN", "")
	fj.AnswerMade("PUT /user/actions/secrets/MINE", "")
	fj.AnswerNothing("DELETE /repos/acme/tools/actions/secrets/DEPLOY_KEY")
	suite := session(t, fj, everything)

	if got := names(t, suite.Call(t, "action_secrets", map[string]any{"repo": "acme/tools"}), "secrets", "name"); strings.Join(got, ",") != "DEPLOY_KEY" {
		t.Errorf("the secrets = %v", got)
	}
	holds(t, "a user's own", suite.CallErr(t, "action_secrets", map[string]any{"mine": true}), "a user's own secrets are not listed by Forgejo")
	holds(t, "the instance's", suite.CallErr(t, "action_secrets", map[string]any{"instance": true}), "not for the instance")

	if out := suite.Call(t, "action_secret_set", map[string]any{"repo": "acme/tools", "name": "deploy_key", "value": "x", "dry_run": true}); changesOf(t, out) != "would replace the value of the secret deploy_key of acme/tools" {
		t.Errorf("one there already, dry run = %v", out)
	}
	if out := suite.Call(t, "action_secret_set", map[string]any{"org": "acme", "name": "TOKEN", "value": "x", "dry_run": true}); changesOf(t, out) != "would make the secret TOKEN of acme" {
		t.Errorf("a new one, dry run = %v", out)
	}
	if out := suite.Call(t, "action_secret_set", map[string]any{"mine": true, "name": "MINE", "value": "x", "dry_run": true}); changesOf(t, out) != "would set the secret MINE of your own user" {
		t.Errorf("one whose names cannot be listed, dry run = %v", out)
	}
	none(t, fj, "PUT /repos/acme/tools/actions/secrets/DEPLOY_KEY")

	// whether it was made or replaced is told by what Forgejo answers
	key := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(key, []byte("-----BEGIN KEY-----\nabc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := suite.Call(t, "action_secret_set", map[string]any{"repo": "acme/tools", "name": "DEPLOY_KEY", "from": key}); changesOf(t, out) != "replaced the value of the secret DEPLOY_KEY of acme/tools" || strings.Contains(acctest.Str(out["note"]), "BEGIN") {
		t.Errorf("replaced = %v", out)
	}
	if sent := body(t, fj.Last("PUT /repos/acme/tools/actions/secrets/DEPLOY_KEY")); sent["data"] != "-----BEGIN KEY-----\nabc\n" {
		t.Errorf("sent %v", sent)
	}
	if out := suite.Call(t, "action_secret_set", map[string]any{"org": "acme", "name": "TOKEN", "value": "x"}); changesOf(t, out) != "made the secret TOKEN of acme" {
		t.Errorf("made = %v", out)
	}
	suite.Call(t, "action_secret_set", map[string]any{"mine": true, "name": "MINE", "value": "x"})

	holds(t, "an empty value", suite.CallErr(t, "action_secret_set", map[string]any{"repo": "acme/tools", "name": "X", "value": ""}), "Forgejo keeps no empty secret")
	holds(t, "both ways", suite.CallErr(t, "action_secret_set", map[string]any{"repo": "acme/tools", "name": "X", "value": "x", "from": key}), "not both")
	holds(t, "a relative path", suite.CallErr(t, "action_secret_set", map[string]any{"repo": "acme/tools", "name": "X", "from": "key"}), "full path")
	holds(t, "a folder", suite.CallErr(t, "action_secret_set", map[string]any{"repo": "acme/tools", "name": "X", "from": t.TempDir()}), "is a folder")

	if out := suite.Call(t, "action_secret_delete", map[string]any{"repo": "acme/tools", "name": "deploy_key"}); changesOf(t, out) != "would delete the secret DEPLOY_KEY of acme/tools" {
		t.Errorf("its name as kept; without confirm = %v", out)
	}
	none(t, fj, "DELETE /repos/acme/tools/actions/secrets/DEPLOY_KEY")
	suite.Call(t, "action_secret_delete", map[string]any{"repo": "acme/tools", "name": "DEPLOY_KEY", "confirm": true})
	if len(fj.Requests("DELETE /repos/acme/tools/actions/secrets/DEPLOY_KEY")) != 1 {
		t.Errorf("the calls were %v", fj.Calls())
	}
	holds(t, "no such secret", suite.CallErr(t, "action_secret_delete", map[string]any{"repo": "acme/tools", "name": "NOPE"}), "acme/tools has no secret NOPE")
}

func TestActionVariables(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	level := `{"name":"LEVEL","data":"info","repo_id":7}`
	fj.AnswerList("GET /repos/acme/tools/actions/variables", list(level), 1)
	fj.Answer("GET /repos/acme/tools/actions/variables/LEVEL", level)
	fj.NotFound("GET /repos/acme/tools/actions/variables/NEW", "")
	fj.NotFound("GET /user/actions/variables/NOPE", "")
	fj.NotFound("GET /repos/acme/tools/actions/variables/NEW2", "")
	fj.Answer("GET /repos/acme/tools/actions/variables/LOG_LEVEL", `{"name":"LOG_LEVEL","data":"debug"}`)
	fj.AnswerMade("POST /repos/acme/tools/actions/variables/NEW", "")
	fj.AnswerNothing("PUT /repos/acme/tools/actions/variables/LEVEL")
	fj.AnswerNothing("DELETE /repos/acme/tools/actions/variables/LEVEL")
	fj.AnswerList("GET /user/actions/variables", list(), 0)
	suite := session(t, fj, everything)

	if rows := acctest.Rows(t, suite.Call(t, "action_variables", map[string]any{"repo": "acme/tools"})["variables"], "variables"); len(rows) != 1 || rows[0]["value"] != "info" {
		t.Errorf("the variables = %v", rows)
	}
	if rows := acctest.Rows(t, suite.Call(t, "action_variables", map[string]any{"repo": "acme/tools", "name": "LEVEL"})["variables"], "variables"); len(rows) != 1 {
		t.Errorf("one = %v", rows)
	}
	suite.Call(t, "action_variables", map[string]any{"mine": true})
	holds(t, "no such variable", suite.CallErr(t, "action_variables", map[string]any{"mine": true, "name": "NOPE"}), "your own user has no variable NOPE")

	if out := suite.Call(t, "action_variable_set", map[string]any{"repo": "acme/tools", "name": "NEW", "value": "1", "dry_run": true}); changesOf(t, out) != "would make the variable NEW of acme/tools" {
		t.Errorf("a new one, dry run = %v", out)
	}
	none(t, fj, "POST /repos/acme/tools/actions/variables/NEW")
	fj.Then("POST /repos/acme/tools/actions/variables/NEW", func(forgejotest.Request) {
		fj.Answer("GET /repos/acme/tools/actions/variables/NEW", `{"name":"NEW","data":"1"}`)
	})
	if out := suite.Call(t, "action_variable_set", map[string]any{"repo": "acme/tools", "name": "NEW", "value": "1"}); acctest.Object(t, out["variable"], "variable")["value"] != "1" {
		t.Errorf("made, read back = %v", out)
	}

	out := suite.Call(t, "action_variable_set", map[string]any{"repo": "acme/tools", "name": "LEVEL", "value": "debug", "new_name": "LOG_LEVEL"})
	if got := strings.Join(acctest.Strs(t, out["changes"], "changes"), "; "); got != `renamed the variable LEVEL to LOG_LEVEL; changed the value of LEVEL from "info" to "debug"` || acctest.Object(t, out["variable"], "variable")["name"] != "LOG_LEVEL" {
		t.Errorf("changed = %q", got)
	}
	if sent := body(t, fj.Last("PUT /repos/acme/tools/actions/variables/LEVEL")); sent["name"] != "LOG_LEVEL" || sent["value"] != "debug" {
		t.Errorf("sent %v", sent)
	}
	suite.Call(t, "action_variable_set", map[string]any{"repo": "acme/tools", "name": "LEVEL", "new_name": "LOG_LEVEL"})
	if sent := body(t, fj.Last("PUT /repos/acme/tools/actions/variables/LEVEL")); sent["value"] != "info" {
		t.Errorf("a rename alone keeps the value, which Forgejo takes whole; sent %v", sent)
	}

	if out := suite.Call(t, "action_variable_set", map[string]any{"repo": "acme/tools", "name": "LEVEL", "value": "info"}); out["note"] != "nothing to do: it is that way already" {
		t.Errorf("as it is = %v", out)
	}
	holds(t, "a new one with no value", suite.CallErr(t, "action_variable_set", map[string]any{"repo": "acme/tools", "name": "NEW2"}), "acme/tools has no variable NEW2 yet: value is required")
	holds(t, "a rename of none", suite.CallErr(t, "action_variable_set", map[string]any{"repo": "acme/tools", "name": "NEW2", "new_name": "X"}), "has no variable NEW2 to rename")
	holds(t, "an empty value", suite.CallErr(t, "action_variable_set", map[string]any{"repo": "acme/tools", "name": "LEVEL", "value": ""}), "Forgejo keeps no empty variable")

	if out := suite.Call(t, "action_variable_delete", map[string]any{"repo": "acme/tools", "name": "LEVEL"}); changesOf(t, out) != "would delete the variable LEVEL of acme/tools" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /repos/acme/tools/actions/variables/LEVEL")
	if out := suite.Call(t, "action_variable_delete", map[string]any{"repo": "acme/tools", "name": "LEVEL", "confirm": true}); out["variable"] != nil {
		t.Errorf("with confirm = %v", out)
	}
}

func TestActionRunners(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	runner := `{"id":501,"uuid":"u-501","name":"box","status":"online","labels":["docker"],"version":"v6.0.0","repo_id":7}`
	fj.AnswerList("GET /repos/acme/tools/actions/runners", list(runner), 1)
	fj.Answer("GET /repos/acme/tools/actions/runners/501", runner)
	fj.NotFound("GET /repos/acme/tools/actions/runners/599", "")
	fj.AnswerList("GET /admin/actions/runners", list(runner), 1)
	fj.AnswerMade("POST /repos/acme/tools/actions/runners", `{"id":501,"uuid":"u-501","token":"secret-token"}`)
	fj.AnswerNothing("DELETE /repos/acme/tools/actions/runners/501")
	suite := session(t, fj, everything)

	rows := acctest.Rows(t, suite.Call(t, "action_runners", map[string]any{"repo": "acme/tools", "visible": true})["runners"], "runners")
	if len(rows) != 1 || rows[0]["status"] != "online" || acctest.Num(t, rows[0]["repo"], "repo") != 7 {
		t.Errorf("the runners = %v", rows)
	}
	if q := fj.Last("GET /repos/acme/tools/actions/runners").Query; q.Get("visible") != "true" {
		t.Errorf("asked %v", q)
	}
	suite.Call(t, "action_runners", map[string]any{"instance": true})
	if rows := acctest.Rows(t, suite.Call(t, "action_runners", map[string]any{"repo": "acme/tools", "id": 501})["runners"], "runners"); len(rows) != 1 {
		t.Errorf("one = %v", rows)
	}
	holds(t, "no such runner", suite.CallErr(t, "action_runners", map[string]any{"repo": "acme/tools", "id": 599}), "there is no runner 599 among the runners of acme/tools")

	if out := suite.Call(t, "action_runner_register", map[string]any{"repo": "acme/tools", "name": "box", "ephemeral": true, "dry_run": true}); changesOf(t, out) != "would register the runner box for the workflows of acme/tools, for one job" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /repos/acme/tools/actions/runners")
	out := suite.Call(t, "action_runner_register", map[string]any{"repo": "acme/tools", "name": "box"})
	if out["token"] != "secret-token" || out["uuid"] != "u-501" || out["note"] != "keep the token: Forgejo does not show it again" || acctest.Object(t, out["runner"], "runner")["name"] != "box" {
		t.Errorf("registered = %v", out)
	}

	if out := suite.Call(t, "action_runner_delete", map[string]any{"repo": "acme/tools", "id": 501}); changesOf(t, out) != "would remove the runner box, online" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /repos/acme/tools/actions/runners/501")
	if out := suite.Call(t, "action_runner_delete", map[string]any{"repo": "acme/tools", "id": 501, "confirm": true}); out["runner"] != nil {
		t.Errorf("with confirm = %v", out)
	}
	holds(t, "no id", suite.CallErr(t, "action_runner_delete", map[string]any{"repo": "acme/tools", "id": 0}), "id is required")
}
