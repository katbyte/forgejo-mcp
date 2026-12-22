package tools

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/forgejo-mcp/sdk/forgejotest"
	"github.com/katbyte/go-kt/mcp/acctest"
)

const notAdmin = `"permissions":{"admin":false,"push":true,"pull":true}`

// hoursAgo is a time that many hours before now, as Forgejo writes it; the audits weigh what they find against the clock.
func hoursAgo(h float64) string {
	return time.Now().Add(-time.Duration(h * float64(time.Hour))).UTC().Format(time.RFC3339)
}

func daysAgo(d float64) string { return hoursAgo(24 * d) }

// at is a field holding a time, for the fixtures that take more fields.
func at(field, when string) string { return `"` + field + `":"` + when + `"` }

// found is what an audit answered, each finding as check:name, in the order given.
func found(t *testing.T, out map[string]any) string {
	t.Helper()

	rows := acctest.Rows(t, out["findings"], "findings")
	all := make([]string, 0, len(rows))
	for _, f := range rows {
		all = append(all, acctest.Str(f["check"])+":"+acctest.Str(f["name"]))
	}

	return strings.Join(all, " ")
}

// finding is the one finding of an audit's answer with a check and a name.
func finding(t *testing.T, out map[string]any, check, name string) map[string]any {
	t.Helper()

	for _, f := range acctest.Rows(t, out["findings"], "findings") {
		if f["check"] == check && f["name"] == name {
			return f
		}
	}
	t.Fatalf("no %s finding for %s in %v", check, name, out["findings"])

	return nil
}

// withAcmeRepos is withOrg with the repositories acme has, as the audits of one owner read them.
func withAcmeRepos(t *testing.T, repos ...string) *forgejotest.Server {
	t.Helper()

	fj := withOrg(t)
	fj.AnswerList("GET /orgs/acme/repos", list(repos...), len(repos))

	return fj
}

func TestRuleCovers(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		rule, branch string
		covers       bool
	}{
		{"main", "main", true},
		{"main", "master", false},
		{"release/*", "release/v1", true},
		{"release/*", "release/v1/x", false},
		{"release/**", "release/v1/x", true},
		{"rel*", "rel/one", false},
		{"{rel,foo}/on?", "rel/one", true},
		{"{rel,foo}/on?", "bar/one", false},
		{"v[0-9].x", "v1.x", true},
		{"v[!0-9].x", "v1.x", false},
		{"a.b", "axb", false},
		{`a\*`, "a*", true},
		{"x[", "x[", true},
		{"x[y", "x[y", true},
	} {
		if got := ruleCovers(c.rule, c.branch); got != c.covers {
			t.Errorf("ruleCovers(%q, %q) = %v", c.rule, c.branch, got)
		}
	}
}

func TestQuotaReckoning(t *testing.T) {
	t.Parallel()

	read := func(raw string) *forgejo.QuotaInfo {
		var q forgejo.QuotaInfo
		if err := json.Unmarshal([]byte(raw), &q); err != nil {
			t.Fatal(err)
		}

		return &q
	}
	used := `"used":{"size":{"repos":{"public":100,"private":200},"git":{"LFS":950},"assets":{"artifacts":600}}}`

	q := read(`{"groups":[{"name":"small","rules":[{"name":"lfs","limit":1000,"subjects":["size:git:lfs"]},{"name":"assets","limit":500,"subjects":["size:assets:all"]},{"name":"open","limit":-1,"subjects":["size:all"]}]}],` + used + `}`)
	if got := quotaUse(q.Used, "size:git:all"); got != 1250 {
		t.Errorf("git counts its repositories and LFS together = %d", got)
	}
	out := newAuditOut()
	quotaFlaws(&out, "acme", q)
	if len(out.Findings) != 2 || out.ByCheck["near_quota"] != 1 || out.ByCheck["over_quota"] != 1 {
		t.Errorf("a rule with no limit says nothing; the findings = %+v", out.Findings)
	}
	if d := out.Findings[0].Detail; d != "it uses 950 bytes of size:git:lfs, 95% of the 1000 bytes the rule lfs of the group small allows" {
		t.Errorf("near = %q", d)
	}
	if d := out.Findings[1].Detail; d != "it uses 600 bytes of size:assets:all, where the rule assets of the group small allows 500 bytes: Forgejo refuses whatever would add to it" {
		t.Errorf("over = %q", d)
	}

	q = read(`{"groups":[{"name":"small","rules":[{"name":"assets","limit":500,"subjects":["size:assets:all"]}]},{"name":"big","rules":[{"name":"all","limit":-1,"subjects":["size:all"]}]}],` + used + `}`)
	out = newAuditOut()
	quotaFlaws(&out, "acme", q)
	if len(out.Findings) != 0 {
		t.Errorf("another group that allows more lets it through; the findings = %+v", out.Findings)
	}
}

func TestAuditWords(t *testing.T) {
	t.Parallel()

	if got := passedOver(1, "why"); got != "1 repository was passed over: why" {
		t.Errorf("one = %q", got)
	}
	if got := passedOver(4, "why"); got != "4 repositories were passed over: why" {
		t.Errorf("four = %q", got)
	}
	for n, want := range map[int64]string{1: "1 byte", 1023: "1023 bytes", 1536: "1.5 KiB", 5 << 30: "5.0 GiB"} {
		if got := bytesWords(n); got != want {
			t.Errorf("bytesWords(%d) = %q", n, got)
		}
	}
	for d, want := range map[time.Duration]string{30 * time.Second: "less than a minute", 5 * time.Minute: "5 minutes", 47 * time.Hour: "47 hours", 72 * time.Hour: "3 days"} {
		if got := span(d); got != want {
			t.Errorf("span(%s) = %q", d, got)
		}
	}
	for host, want := range map[string]bool{"localhost": true, "127.0.0.1": true, "::1": true, "10.0.0.1": false, "ci.example.com": false} {
		if loopback(host) != want {
			t.Errorf("loopback(%q) = %v", host, !want)
		}
	}
}

func TestAuditMirrors(t *testing.T) {
	t.Parallel()

	mirror := func(full, interval string, more ...string) string {
		return repoJSON(full, 20, append([]string{`"mirror":true`, `"mirror_interval":"` + interval + `"`, notAdmin}, more...)...)
	}
	fj := withAcmeRepos(t,
		mirror("acme/behind", "8h0m0s", at("mirror_updated", daysAgo(5))),
		mirror("acme/never", "8h0m0s", at("created_at", daysAgo(3))),
		mirror("acme/off", "0s"),
		mirror("acme/fresh", "8h0m0s", at("mirror_updated", hoursAgo(1))),
		repoJSON("acme/tools", 7),
		repoJSON("acme/broken", 21),
		repoJSON("acme/blank", 22, `"empty":true`),
	)
	fj.AnswerList("GET /repos/acme/tools/push_mirrors", `[{"remote_name":"remote_mirror_a","remote_address":"https://bob:secret@github.com/acme/tools.git","last_error":"authentication failed\nmore of the log","last_update":"`+hoursAgo(2)+`"},{"remote_name":"remote_mirror_b","remote_address":"https://codeberg.org/acme/tools.git"}]`, 2)
	fj.Fail("GET /repos/acme/broken/push_mirrors", http.StatusInternalServerError, "it broke")
	suite := session(t, fj, Options{})

	out := suite.Call(t, "audit_mirrors", map[string]any{"owner": "acme"})
	if got := found(t, out); got != "mirror_behind:acme/behind mirror_behind:acme/never mirror_sync_off:acme/off push_mirror_failing:remote_mirror_a" {
		t.Errorf("found %s", got)
	}
	if f := finding(t, out, "push_mirror_failing", "remote_mirror_a"); f["error"] != "authentication failed" || f["detail"] != "its last push to https://github.com/acme/tools.git failed, 2 hours ago, so what changes here is not reaching it" {
		t.Errorf("its sign-in is not shown, and only the first line of the error is = %v", f)
	}
	if f := finding(t, out, "mirror_behind", "acme/never"); !strings.Contains(acctest.Str(f["detail"]), "never been brought up to date since it was made, 3 days ago") {
		t.Errorf("never = %v", f)
	}
	failed := acctest.Rows(t, out["failed"], "failed")
	if acctest.Num(t, out["checked"], "checked") != 6 || len(failed) != 1 || failed[0]["of"] != "acme/broken" {
		t.Errorf("checked and failed = %v", out)
	}
	if out["note"] != "4 repositories were passed over: only a repository's administrators see its push mirrors" {
		t.Errorf("note = %v", out["note"])
	}
}

func TestAuditActions(t *testing.T) {
	t.Parallel()

	run := func(n, workflow, status, created string, more ...string) string {
		return `{"id":` + n + `00,"index_in_repo":` + n + `,"workflow_id":"` + workflow + `","status":"` + status + `","created":"` + created + `"` + strings.Join(append([]string{""}, more...), ",") + `}`
	}
	fj := withRepo(t)
	fj.AnswerWhen("GET /repos/acme/tools/actions/runs", "ref", "refs/heads/main", `{"total_count":3,"workflow_runs":[`+run("12", "build.yml", "failure", hoursAgo(3))+`,`+run("11", "build.yml", "success", hoursAgo(30))+`,`+run("10", "lint.yml", "success", hoursAgo(30))+`]}`)
	fj.AnswerWhen("GET /repos/acme/tools/actions/runs", "status", "waiting", `{"total_count":3,"workflow_runs":[`+run("13", "build.yml", "waiting", hoursAgo(2))+`,`+run("14", "test.yml", "blocked", hoursAgo(3), `"need_approval":true`)+`,`+run("15", "lint.yml", "waiting", hoursAgo(0.1))+`]}`)
	fj.AnswerList("GET /repos/acme/tools/actions/runners", `[{"id":3,"name":"box","status":"offline","labels":["docker","amd64"]},{"id":4,"name":"box2","status":"idle"}]`, 2)
	suite := session(t, fj, Options{})

	out := suite.Call(t, "audit_actions", map[string]any{"repo": "acme/tools"})
	by := acctest.Object(t, out["by_check"], "by_check")
	if len(by) != 4 || by["workflow_failing"] != float64(1) || by["run_waiting"] != float64(1) || by["run_needs_approval"] != float64(1) || by["runner_offline"] != float64(1) {
		t.Errorf("only the latest run of each workflow counts, and only waits over an hour; found %s", found(t, out))
	}
	if acctest.Num(t, out["checked"], "checked") != 7 {
		t.Errorf("checked = %v", out["checked"])
	}
	if f := finding(t, out, "runner_offline", "box"); f["repo"] != "acme/tools" || f["owner"] != nil || f["detail"] != "it is not connected, so the jobs only it would take wait; it takes docker, amd64" {
		t.Errorf("the runner = %v", f)
	}
	if f := finding(t, out, "run_needs_approval", "test.yml"); acctest.Num(t, f["id"], "id") != 14 {
		t.Errorf("approval = %v", f)
	}

	fj.Fail("GET /repos/acme/tools/actions/runners", http.StatusForbidden, "forbidden")
	if out := suite.Call(t, "audit_actions", map[string]any{"repo": "acme/tools"}); out["note"] != "the runners of acme/tools were not looked at: the token's user may not see them" || out["failed"] != nil {
		t.Errorf("runners it may not see = %v", out)
	}
}

func TestAuditHooks(t *testing.T) {
	t.Parallel()

	fj := withAcmeRepos(t, repoJSON("acme/tools", 7), repoJSON("acme/site", 8, notAdmin))
	fj.AnswerList("GET /repos/acme/tools/hooks", list(hookJSON("91", "forgejo", "https://ci.example.com/hook"), hookJSON("92", "forgejo", "http://hooks.example.com/in", `"active":false`), hookJSON("93", "forgejo", "http://127.0.0.1:9/")), 3)
	fj.AnswerList("GET /orgs/acme/hooks", list(hookJSON("94", "slack", "http://chat.example.net/services/T0/B0/secret")), 1)
	suite := session(t, fj, Options{})

	out := suite.Call(t, "audit_hooks", map[string]any{"owner": "acme"})
	if got := found(t, out); got != "hook_plain_http:http://chat.example.net/… hook_off:http://hooks.example.com/in hook_plain_http:http://hooks.example.com/in" {
		t.Errorf("a hook to this machine is fine, and a secret in an address is not shown; found %s", got)
	}
	if f := finding(t, out, "hook_plain_http", "http://chat.example.net/…"); f["owner"] != "acme" || acctest.Num(t, f["id"], "id") != 94 {
		t.Errorf("the organization's = %v", f)
	}
	if acctest.Num(t, out["checked"], "checked") != 4 || out["note"] != "1 repository was passed over: only a repository's administrators see its hooks" {
		t.Errorf("checked and note = %v", out)
	}
}

func TestAuditHooksWholeServer(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.Answer("GET /repos/search", `{"ok":true,"data":[]}`)
	fj.AnswerList("GET /user/hooks", list(), 0)
	fj.AnswerList("GET /orgs", list(acmeJSON), 1)
	fj.Fail("GET /orgs/acme/hooks", http.StatusForbidden, "forbidden")
	fj.AnswerList("GET /admin/hooks", list(hookJSON("95", "forgejo", "https://ci.example.com/all", `"active":false`)), 1)
	suite := session(t, fj, Options{})

	out := suite.Call(t, "audit_hooks", nil)
	if f := finding(t, out, "hook_off", "https://ci.example.com/all"); f["detail"] != "a hook of the server's own: it is switched off, so nothing is sent to it" {
		t.Errorf("the server's own = %v", f)
	}
	if out["note"] != "the hooks of 1 organization were not looked at: only an organization's owners see them" || out["failed"] != nil {
		t.Errorf("one it may not see = %v", out)
	}
}

func TestAuditQuota(t *testing.T) {
	t.Parallel()

	fj := withOrg(t)
	fj.Answer("GET /user/quota", `{"groups":[]}`)
	fj.Answer("GET /orgs/acme/quota", `{"groups":[{"name":"small","rules":[{"name":"lfs","limit":1000,"subjects":["size:git:lfs"]}]}],"used":{"size":{"git":{"LFS":1000}}}}`)
	fj.Answer("GET /admin/users/alice/quota", `{"groups":[]}`)
	fj.AnswerList("GET /admin/users", list(aliceJSON, bobJSON), 2)
	fj.Fail("GET /admin/users/bob/quota", http.StatusInternalServerError, "it broke")
	fj.AnswerList("GET /orgs", list(acmeJSON), 1)
	suite := session(t, fj, Options{})

	out := suite.Call(t, "audit_quota", map[string]any{"owner": "acme"})
	if got := found(t, out); got != "over_quota:lfs" || acctest.Num(t, out["checked"], "checked") != 1 {
		t.Errorf("acme = %s, %v", got, out)
	}

	out = suite.Call(t, "audit_quota", nil)
	failed := acctest.Rows(t, out["failed"], "failed")
	if found(t, out) != "over_quota:lfs" || len(failed) != 1 || failed[0]["of"] != "bob" || acctest.Num(t, out["checked"], "checked") != 2 {
		t.Errorf("every user and organization, for an administrator = %v", out)
	}
	if out["note"] != "1 of them is in no quota group, so the server's default limit holds them, which Forgejo does not show" {
		t.Errorf("note = %v", out["note"])
	}

	fj.NotFound("GET /user/quota", "")
	if out := suite.Call(t, "audit_quota", nil); out["note"] != "quotas are not switched on in this server's settings, so nothing holds anyone's storage" || acctest.Num(t, out["checked"], "checked") != 0 {
		t.Errorf("quotas off = %v", out)
	}
}

func TestAuditPulls(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools", repoJSON("acme/tools", 7, `"open_pr_counter":2`))
	fj.AnswerList("GET /repos/acme/tools/pulls", list(pullJSON(4, "broken", `"mergeable":false`, at("updated_at", hoursAgo(1))), pullJSON(5, "old", at("updated_at", daysAgo(100)))), 2)
	suite := session(t, fj, Options{})

	out := suite.Call(t, "audit_pulls", map[string]any{"repo": "acme/tools"})
	if got := found(t, out); got != "not_mergeable:#4 stale_pull:#5" {
		t.Errorf("found %s", got)
	}
	if f := finding(t, out, "stale_pull", "#5"); f["detail"] != `nothing has happened on "old" for 100 days` || acctest.Num(t, f["id"], "id") != 5 {
		t.Errorf("stale = %v", f)
	}
	if q := fj.Last("GET /repos/acme/tools/pulls").Query; q.Get("state") != "open" {
		t.Errorf("asked %v", q)
	}
	if got := found(t, suite.Call(t, "audit_pulls", map[string]any{"repo": "acme/tools", "days": 120})); got != "not_mergeable:#4" {
		t.Errorf("with days 120 = %s", got)
	}
	holds(t, "days below one", suite.CallErr(t, "audit_pulls", map[string]any{"repo": "acme/tools", "days": -1}), "days is -1: it is 1 or more, or left out for 90")
	holds(t, "owner and repo", suite.CallErr(t, "audit_pulls", map[string]any{"repo": "acme/tools", "owner": "acme"}), "give owner or repo, not both")
}

func TestAuditProtections(t *testing.T) {
	t.Parallel()

	fj := withAcmeRepos(t,
		repoJSON("acme/tools", 7),
		repoJSON("acme/site", 8, `"default_branch":"release/v1"`),
		repoJSON("acme/docs", 9, `"default_branch":"dev"`),
		repoJSON("acme/old", 10, `"archived":true`),
		repoJSON("acme/copy", 11, `"fork":true`),
		repoJSON("acme/upstream", 12, `"mirror":true`),
		repoJSON("acme/blank", 13, `"empty":true`),
		repoJSON("acme/theirs", 14, notAdmin),
	)
	fj.Answer("GET /repos/acme/tools/branch_protections", `[{"rule_name":"main"}]`)
	fj.Answer("GET /repos/acme/site/branch_protections", `[{"rule_name":"release/**"}]`)
	fj.Answer("GET /repos/acme/docs/branch_protections", `[{"branch_name":"main"}]`)
	suite := session(t, fj, Options{})

	out := suite.Call(t, "audit_protections", map[string]any{"owner": "acme"})
	if got := found(t, out); got != "default_branch_unprotected:dev" {
		t.Errorf("a pattern covers a branch as Forgejo matches it; found %s", got)
	}
	if acctest.Num(t, out["checked"], "checked") != 3 || out["note"] != "1 repository was passed over: only a repository's administrators see its protection rules" {
		t.Errorf("archived, forks, mirrors and empty ones are left alone = %v", out)
	}
}

func TestAuditAccess(t *testing.T) {
	t.Parallel()

	fj := withOrg(t)
	fj.Answer("GET /repos/acme/tools", repoJSON("acme/tools", 7))
	fj.AnswerList("GET /repos/acme/tools/keys", list(keyJSON, `{"id":6,"key_id":10,"title":"deploy","fingerprint":"SHA256:writes","read_only":false}`), 2)
	fj.AnswerList("GET /repos/acme/tools/collaborators", list(bobJSON, carolJSON), 2)
	fj.Answer("GET /repos/acme/tools/collaborators/bob/permission", `{"permission":"admin"}`)
	fj.Answer("GET /repos/acme/tools/collaborators/carol/permission", `{"permission":"write"}`)
	fj.AnswerList("GET /orgs/acme/members", list(aliceJSON, bobJSON), 2)
	suite := session(t, fj, Options{})

	out := suite.Call(t, "audit_access", map[string]any{"repo": "acme/tools"})
	if got := found(t, out); got != "collaborator_admin:bob outside_collaborator:carol deploy_key_writes:SHA256:writes" {
		t.Errorf("found %s", got)
	}
	if f := finding(t, out, "outside_collaborator", "carol"); f["detail"] != "they are not a member of acme, and were given write access to it directly, outside its teams" {
		t.Errorf("outside = %v", f)
	}
	if f := finding(t, out, "deploy_key_writes", "SHA256:writes"); acctest.Num(t, f["id"], "id") != 6 {
		t.Errorf("the key = %v", f)
	}
	if acctest.Num(t, out["checked"], "checked") != 4 {
		t.Errorf("checked = %v", out["checked"])
	}
}

func TestAuditUsers(t *testing.T) {
	t.Parallel()

	user := func(id, login string, more ...string) string {
		return `{"id":` + id + `,"login":"` + login + `","active":true,` + at("created", daysAgo(500)) + `,` + at("last_login", daysAgo(2)) + strings.Join(append([]string{""}, more...), ",") + `}`
	}
	fj := withUser(t)
	fj.AnswerList("GET /admin/users", list(
		user("1", "alice", `"is_admin":true`),
		user("2", "bob", `"active":false`),
		user("3", "carol", `"last_login":"1970-01-01T00:00:00Z"`),
		user("4", "dave", at("last_login", daysAgo(400))),
		user("5", "erin", `"prohibit_login":true`, at("last_login", daysAgo(400))),
	), 5)
	suite := session(t, fj, Options{})

	out := suite.Call(t, "audit_users", nil)
	if got := found(t, out); got != "admin:alice not_activated:bob never_signed_in:carol dormant:dave" {
		t.Errorf("one blocked from signing in is not dormant; found %s", got)
	}
	if f := finding(t, out, "never_signed_in", "carol"); f["detail"] != "it was made 500 days ago and has never signed in on the web" {
		t.Errorf("never = %v", f)
	}
	if got := found(t, suite.Call(t, "audit_users", map[string]any{"days": 1})); !strings.Contains(got, "dormant:alice") {
		t.Errorf("with days 1 = %s", got)
	}

	fj.Answer(whoami, bobJSON)
	other := session(t, fj, Options{})
	if out := other.Call(t, "audit_users", nil); out["note"] != "only an administrator's token sees every account, so nothing was looked at" {
		t.Errorf("not an administrator = %v", out)
	}
}

func TestAuditRepos(t *testing.T) {
	t.Parallel()

	fj := withAcmeRepos(t,
		repoJSON("acme/blank", 30, `"empty":true`, at("created_at", daysAgo(10))),
		repoJSON("acme/new", 31, `"empty":true`, at("created_at", daysAgo(2))),
		repoJSON("acme/stale", 32, at("updated_at", daysAgo(400))),
		repoJSON("acme/shelved", 33, `"archived":true`, at("updated_at", daysAgo(400))),
		repoJSON("acme/tools", 7, at("updated_at", hoursAgo(1))),
	)
	fj.AnswerList("GET /admin/unadopted", `["acme/lost","bob/elsewhere"]`, 2)
	suite := session(t, fj, Options{})

	out := suite.Call(t, "audit_repos", map[string]any{"owner": "acme"})
	if got := found(t, out); got != "unadopted:acme/lost empty:acme/blank untouched:acme/stale" {
		t.Errorf("only acme's folders; found %s", got)
	}
	if f := finding(t, out, "untouched", "acme/stale"); f["detail"] != "nothing has changed in it for 400 days" {
		t.Errorf("untouched = %v", f)
	}
	if acctest.Num(t, out["checked"], "checked") != 6 {
		t.Errorf("checked = %v", out["checked"])
	}

	out = suite.Call(t, "audit_repos", map[string]any{"owner": "acme", "limit": 1})
	if len(acctest.Rows(t, out["findings"], "findings")) != 1 || out["note"] != "1 of 3 findings: offset 1 has the next" {
		t.Errorf("a page = %v", out)
	}
}

func TestAuditBranches(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.AnswerList("GET /repos/acme/tools/branches", list(
		branchJSON("main", mainSHA),
		branchJSON("kept", workSHA, `"protected":true`, `"commit":{"id":"`+workSHA+`",`+at("timestamp", daysAgo(400))+`}`),
		branchJSON("old", workSHA, `"commit":{"id":"`+workSHA+`",`+at("timestamp", daysAgo(200))+`}`),
		branchJSON("new", workSHA, `"commit":{"id":"`+workSHA+`",`+at("timestamp", hoursAgo(5))+`}`),
	), 4)
	suite := session(t, fj, Options{})

	out := suite.Call(t, "audit_branches", map[string]any{"repo": "acme/tools"})
	if got := found(t, out); got != "stale_branch:old" || acctest.Num(t, out["checked"], "checked") != 2 {
		t.Errorf("the default and protected branches are left alone; found %s, %v", got, out)
	}
	if f := finding(t, out, "stale_branch", "old"); !strings.HasSuffix(acctest.Str(f["detail"]), ", 200 days ago") {
		t.Errorf("stale = %v", f)
	}
}

func TestAuditAll(t *testing.T) {
	t.Parallel()

	fj := withRepo(t)
	fj.Answer("GET /repos/acme/tools", repoJSON("acme/tools", 7, at("updated_at", hoursAgo(1))))
	fj.AnswerList("GET /repos/acme/tools/push_mirrors", list(), 0)
	fj.AnswerWhen("GET /repos/acme/tools/actions/runs", "ref", "refs/heads/main", `{"total_count":0,"workflow_runs":[]}`)
	fj.AnswerWhen("GET /repos/acme/tools/actions/runs", "status", "waiting", `{"total_count":0,"workflow_runs":[]}`)
	fj.AnswerList("GET /repos/acme/tools/actions/runners", list(), 0)
	fj.Fail("GET /repos/acme/tools/hooks", http.StatusInternalServerError, "it broke")
	fj.Fail("GET /user/quota", http.StatusInternalServerError, "it broke")
	fj.Answer("GET /repos/acme/tools/branch_protections", `[]`)
	fj.AnswerList("GET /repos/acme/tools/keys", list(), 0)
	fj.AnswerList("GET /repos/acme/tools/collaborators", list(), 0)
	fj.AnswerList("GET /repos/acme/tools/branches", list(branchJSON("main", mainSHA)), 1)
	suite := session(t, fj, Options{})

	out := suite.Call(t, "audit_all", map[string]any{"repo": "acme/tools"})
	rows := acctest.Rows(t, out["audits"], "audits")
	by := map[string]map[string]any{}
	for _, row := range rows {
		by[acctest.Str(row["audit"])] = row
	}
	if len(rows) != 10 || acctest.Num(t, out["total"], "total") != 1 || acctest.Num(t, by["audit_protections"]["findings"], "findings") != 1 {
		t.Errorf("every audit, with the findings added up = %v", out)
	}
	if acctest.Num(t, by["audit_hooks"]["failed"], "failed") != 1 || !strings.HasPrefix(acctest.Str(by["audit_quota"]["error"]), "the token's user's storage could not be read: ") {
		t.Errorf("one that could not read a part, and one that could not run = %v, %v", by["audit_hooks"], by["audit_quota"])
	}
	if by["audit_users"]["note"] != "it looks at the whole server, so it is not run for one owner or repository" {
		t.Errorf("a server-wide audit is left out of one repository's = %v", by["audit_users"])
	}
	if out["note"] != "2 audits could not look at everything: its count says nothing about what it could not read" {
		t.Errorf("note = %v", out["note"])
	}
}
