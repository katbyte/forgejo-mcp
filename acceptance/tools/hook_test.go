//go:build acceptance

package tools_test

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/katbyte/forgejo-mcp/lib/testenv"
	"github.com/katbyte/go-kt/mcp/acctest"
)

// nowhere is where the suite's webhooks post: a port nothing listens on, so a delivery fails at once and reaches no one.
const nowhere = "http://127.0.0.1:9/"

// Webhooks of a repository, an organization, the token's user and the server are made, read, changed, tried and deleted.
func TestHooks(t *testing.T) {
	full := repoFor(t, "hooks")

	for _, at := range []map[string]any{{"repo": full}, {"org": acme}, {"mine": true}} {
		args := map[string]any{"url": nowhere + "hook", "events": []string{"push", "issues"}, "secret": suite.Secret("not-a-real-secret")}
		maps.Copy(args, at)
		made := acctest.Object(t, call(t, "hook_create", args)["hook"], "hook")
		id := made["id"]
		del := map[string]any{"id": id, "confirm": true}
		maps.Copy(del, at)
		suite.DeleteLaterIfThere(t, "hook_delete", del, "no hook")
		if events := acctest.Strs(t, made["events"], "events"); !slices.Contains(events, "push") || !slices.Contains(events, "issues") || !acctest.BoolOf(made["active"]) {
			t.Errorf("%v: made = %v", at, made)
		}

		list := map[string]any{"id": id}
		maps.Copy(list, at)
		edit := map[string]any{"id": id, "active": false, "url": nowhere + "changed"}
		maps.Copy(edit, at)
		call(t, "hook_edit", edit)
		if got := acctest.Rows(t, call(t, "hook_list", list)["hooks"], "hooks"); acctest.BoolOf(got[0]["active"]) || got[0]["url"] != nowhere+"changed" {
			t.Errorf("%v: edited = %v", at, got)
		}
		if strings.Contains(flat(made), "not-a-real-secret") {
			t.Errorf("%v: the secret is said back", at)
		}

		call(t, "hook_delete", del)
		holds(t, fmt.Sprint(at, " gone"), refused(t, "hook_list", list), "no hook")
	}

	// a repository's hook is tried with a push of its newest commit, which goes nowhere
	made := acctest.Object(t, call(t, "hook_create", map[string]any{"repo": full, "url": nowhere + "tried"})["hook"], "hook")
	if tried := call(t, "hook_test", map[string]any{"repo": full, "id": made["id"]}); len(acctest.Texts(tried["changes"])) != 1 {
		t.Errorf("tried = %v", tried)
	}

	// the server's: a default hook is copied to each repository made after it, and is not in the list
	server := acctest.Object(t, call(t, "hook_create", map[string]any{"instance": true, "url": nowhere + "all"})["hook"], "hook")
	suite.DeleteLaterIfThere(t, "hook_delete", map[string]any{"instance": true, "id": server["id"], "confirm": true}, "no hook")
	later := repoFor(t, "after")
	if copied := names(call(t, "hook_list", map[string]any{"repo": later}), "hooks", "url"); !slices.Contains(copied, nowhere+"all") {
		t.Errorf("a repository made after it has %v", copied)
	}
	if one := acctest.Rows(t, call(t, "hook_list", map[string]any{"instance": true, "id": server["id"]})["hooks"], "hooks"); one[0]["url"] != nowhere+"all" {
		t.Errorf("by its id = %v", one)
	}
	call(t, "hook_edit", map[string]any{"instance": true, "id": server["id"], "active": false})
	if one := acctest.Rows(t, call(t, "hook_list", map[string]any{"instance": true, "id": server["id"]})["hooks"], "hooks"); acctest.BoolOf(one[0]["active"]) {
		t.Errorf("switched off = %v", one)
	}
	call(t, "hook_delete", map[string]any{"instance": true, "id": server["id"], "confirm": true})
}

// A repository's git hooks, the scripts git runs on a push, are set, read and taken away.
func TestGitHooks(t *testing.T) {
	full := repoFor(t, "githooks")

	if hooks := names(call(t, "hook_git_list", map[string]any{"repo": full}), "hooks", "name"); !slices.Contains(hooks, "pre-receive") {
		t.Errorf("git hooks = %v", hooks)
	}
	script := "#!/bin/sh\nexit 0\n"
	call(t, "hook_git_set", map[string]any{"repo": full, "hook": "pre-receive", "content": script})
	if one := acctest.Rows(t, call(t, "hook_git_list", map[string]any{"repo": full, "hook": "pre-receive"})["hooks"], "hooks"); !acctest.BoolOf(one[0]["active"]) || one[0]["content"] != script {
		t.Errorf("set = %v", one)
	}
	if out := call(t, "hook_git_set", map[string]any{"repo": full, "hook": "pre-receive", "content": script}); len(acctest.Texts(out["changes"])) != 0 {
		t.Errorf("the same again = %v", out)
	}
	// a push still goes through it
	write(t, full, "main", map[string]string{"after.md": "after\n"})

	call(t, "hook_git_delete", map[string]any{"repo": full, "hook": "pre-receive", "confirm": true})
	if one := acctest.Rows(t, call(t, "hook_git_list", map[string]any{"repo": full, "hook": "pre-receive"})["hooks"], "hooks"); acctest.BoolOf(one[0]["active"]) {
		t.Errorf("after = %v", one)
	}
}

// A workflow is started by hand and waits for a runner; a runner is registered, takes another workflow's jobs and is removed; secrets and variables
// of a repository, an organization and the token's user are set, read and deleted.
func TestActions(t *testing.T) {
	full := repoFor(t, "actions")
	write(t, full, "main", map[string]string{".forgejo/workflows/it.yml": "on: [workflow_dispatch]\njobs:\n  it:\n    runs-on: nothing-has-this\n    steps:\n      - run: echo it\n"})

	started := call(t, "action_dispatch", map[string]any{"repo": full, "workflow": "it.yml", "ref": "main"})
	run := acctest.Object(t, started["run"], "run")
	if run["status"] != "waiting" || !slices.Equal(acctest.Strs(t, started["jobs"], "jobs"), []string{"it"}) {
		t.Errorf("started = %v", started)
	}
	if one := acctest.Rows(t, call(t, "action_runs", map[string]any{"repo": full, "run": run["number"]})["runs"], "runs"); one[0]["workflow"] != "it.yml" {
		t.Errorf("the run = %v", one)
	}
	if jobs := acctest.Rows(t, call(t, "action_jobs", map[string]any{"repo": full})["jobs"], "jobs"); jobs[0]["status"] != "waiting" || !slices.Equal(acctest.Strs(t, jobs[0]["runs_on"], "runs_on"), []string{"nothing-has-this"}) {
		t.Errorf("its jobs = %v", jobs)
	}
	if tasks := acctest.RowsOf(call(t, "action_tasks", map[string]any{"repo": full})["tasks"]); len(tasks) != 0 {
		t.Errorf("tasks with no runner = %v", tasks)
	}

	// the server's and the token's user's own, registered and removed
	for _, at := range []map[string]any{{"instance": true}, {"mine": true}} {
		args := map[string]any{"name": "it-runner-" + strings.Join(slices.Collect(maps.Keys(at)), "")}
		maps.Copy(args, at)
		out := call(t, "action_runner_register", args)
		suite.Secret(acctest.Str(out["token"]))
		got := acctest.Object(t, out["runner"], "runner")
		del := map[string]any{"id": got["id"], "confirm": true}
		maps.Copy(del, at)
		call(t, "action_runner_delete", del)
	}

	registered := call(t, "action_runner_register", map[string]any{"repo": full, "name": "it-runner"})
	suite.Secret(acctest.Str(registered["token"]))
	runner := acctest.Object(t, registered["runner"], "runner")
	if runner["status"] != "offline" || acctest.Str(registered["uuid"]) == "" {
		t.Errorf("registered = %v", registered)
	}
	if runners := names(call(t, "action_runners", map[string]any{"repo": full}), "runners", "name"); !slices.Equal(runners, []string{"it-runner"}) {
		t.Errorf("runners = %v", runners)
	}

	// run, it takes a workflow's three jobs, which are then listed a page at a time with the count of them all
	stop, err := world.Runner(t.Context(), acctest.Str(registered["uuid"]), acctest.Str(registered["token"]))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	write(t, full, "main", map[string]string{".forgejo/workflows/ran.yml": testenv.RunnerWorkflow(3)})
	call(t, "action_dispatch", map[string]any{"repo": full, "workflow": "ran.yml", "ref": "main"})
	finished := func() bool {
		tasks := acctest.RowsOf(call(t, "action_tasks", map[string]any{"repo": full})["tasks"])

		return len(tasks) == 3 && !slices.ContainsFunc(tasks, func(task map[string]any) bool { return task["status"] != "success" })
	}
	if !acctest.EventuallyWithin(time.Minute, finished) {
		t.Fatalf("tasks = %v", call(t, "action_tasks", map[string]any{"repo": full}))
	}
	stop()

	first := call(t, "action_tasks", map[string]any{"repo": full, "limit": 2})
	rest := call(t, "action_tasks", map[string]any{"repo": full, "limit": 2, "offset": first["next_offset"]})
	jobs := append(names(first, "tasks", "job"), names(rest, "tasks", "job")...)
	if acctest.NumOr0(first["total"]) != 3 || acctest.NumOr0(first["next_offset"]) != 2 || rest["next_offset"] != nil || !slices.Equal(acctest.Sorted(jobs), []string{"job1", "job2", "job3"}) {
		t.Errorf("tasks two at a time = %v, then %v", first, rest)
	}

	call(t, "action_runner_delete", map[string]any{"repo": full, "id": runner["id"], "confirm": true})
	if runners := acctest.RowsOf(call(t, "action_runners", map[string]any{"repo": full})["runners"]); len(runners) != 0 {
		t.Errorf("runners after = %v", runners)
	}

	name := "IT_" + strings.ToUpper(strings.ReplaceAll(named(t, "v"), "-", "_"))
	for _, at := range []map[string]any{{"repo": full}, {"org": acme}, {"mine": true}} {
		with := func(more map[string]any) map[string]any {
			maps.Copy(more, at)

			return more
		}
		call(t, "action_secret_set", with(map[string]any{"name": name, "value": suite.Secret("not-a-real-secret-value")}))
		// Forgejo lists no user's own secrets
		if at["mine"] != nil {
			holds(t, "the token's user's secrets", refused(t, "action_secrets", with(map[string]any{})), "not listed by Forgejo")
		} else if secrets := names(call(t, "action_secrets", with(map[string]any{})), "secrets", "name"); !slices.Contains(secrets, name) {
			t.Errorf("%v: secrets = %v", at, secrets)
		}
		call(t, "action_secret_delete", with(map[string]any{"name": name, "confirm": true}))

		call(t, "action_variable_set", with(map[string]any{"name": name, "value": "one"}))
		suite.DeleteLaterIfThere(t, "action_variable_delete", with(map[string]any{"name": name + "_2", "confirm": true}), "no variable")
		call(t, "action_variable_set", with(map[string]any{"name": name, "new_name": name + "_2", "value": "two"}))
		if got := acctest.Rows(t, call(t, "action_variables", with(map[string]any{"name": name + "_2"}))["variables"], "variables"); got[0]["value"] != "two" {
			t.Errorf("%v: the variable = %v", at, got)
		}
		call(t, "action_variable_delete", with(map[string]any{"name": name + "_2", "confirm": true}))
	}
}

// A package published to the server is found, read, linked to a repository and deleted.
func TestPackages(t *testing.T) {
	full := repoFor(t, "packages")
	pkg := named(t, "pkg")
	putPackage(t, acme, pkg, "1.0.0")

	if listed := names(call(t, "package_list", map[string]any{"owner": acme, "type": "generic"}), "packages", "name"); !slices.Contains(listed, pkg) {
		t.Errorf("acme's packages = %v", listed)
	}
	got := call(t, "package_get", map[string]any{"owner": acme, "type": "generic", "name": pkg, "version": "1.0.0"})
	if got["by"] != world.User || !strings.Contains(flat(got), "notes.txt") {
		t.Errorf("read = %v", got)
	}

	_, name, _ := strings.Cut(full, "/")
	call(t, "package_link", map[string]any{"owner": acme, "type": "generic", "name": pkg, "repo": name})
	if got := call(t, "package_get", map[string]any{"owner": acme, "type": "generic", "name": pkg, "version": "1.0.0"}); got["repo"] != full {
		t.Errorf("linked = %v", got)
	}
	call(t, "package_link", map[string]any{"owner": acme, "type": "generic", "name": pkg, "repo": ""})
	if got := call(t, "package_get", map[string]any{"owner": acme, "type": "generic", "name": pkg, "version": "1.0.0"}); got["repo"] != nil {
		t.Errorf("unlinked = %v", got)
	}

	call(t, "package_delete", map[string]any{"owner": acme, "type": "generic", "name": pkg, "version": "1.0.0", "confirm": true})
	refused(t, "package_get", map[string]any{"owner": acme, "type": "generic", "name": pkg, "version": "1.0.0"})
}

// putPackage publishes a generic package with one file, as a build would, through the package registry rather than the API: the API has no call
// that makes one.
func putPackage(t *testing.T, owner, name, version string) {
	t.Helper()

	url := fmt.Sprintf("%s/api/packages/%s/generic/%s/%s/notes.txt", world.Server, owner, name, version)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPut, url, strings.NewReader("notes\n"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "token "+world.Token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("publishing %s/%s: %s", owner, name, res.Status)
	}
	later := noCancel(t)
	t.Cleanup(func() { _, _ = world.Forgejo.DeletePackage(later, owner, "generic", name, version) })
}
