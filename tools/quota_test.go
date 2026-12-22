package tools

import (
	"net/http"
	"strings"
	"testing"

	"github.com/katbyte/forgejo-mcp/sdk/forgejotest"
	"github.com/katbyte/go-kt/mcp/acctest"
)

const (
	lfsRule   = `{"name":"lfs-1g","limit":1073741824,"subjects":["size:git:lfs"]}`
	allRule   = `{"name":"all-5g","limit":5368709120,"subjects":["size:all"]}`
	smallJSON = `{"name":"small","rules":[` + lfsRule + `]}`
	quotaJSON = `{"groups":[` + smallJSON + `],"used":{"size":{"repos":{"public":100,"private":200},"git":{"LFS":300},"assets":{"artifacts":40,"attachments":{"issues":10,"releases":20},"packages":{"all":50}}}}}`
)

func TestQuotaGet(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.Answer("GET /admin/users/alice/quota", quotaJSON)
	fj.Answer("GET /admin/users/bob/quota", `{"groups":[]}`)
	fj.Answer("GET /orgs/acme/quota", quotaJSON)
	fj.Answer("GET /orgs/acme/quota/check", "true")
	fj.Answer("GET /user/quota/check", "false")
	fj.NotFound("GET /orgs/nope/quota", "")
	suite := session(t, fj, Options{})

	out := suite.Call(t, "quota_get", nil)
	used := acctest.Object(t, out["used"], "used")
	if out["of"] != "alice" || acctest.Num(t, used["lfs"], "lfs") != 300 || acctest.Num(t, used["attachments_on_releases"], "attachments") != 20 || acctest.Num(t, used["packages"], "packages") != 50 {
		t.Errorf("an administrator's own is read as an administrator = %v", out)
	}
	if groups := acctest.Rows(t, out["groups"], "groups"); len(groups) != 1 || acctest.Rows(t, groups[0]["rules"], "rules")[0]["name"] != "lfs-1g" {
		t.Errorf("the groups = %v", groups)
	}
	if out := suite.Call(t, "quota_get", map[string]any{"subject": "Size:Git:LFS"}); !acctest.IsBool(out["within"], false) {
		t.Errorf("within = %v", out)
	}
	if q := fj.Last("GET /user/quota/check").Query; q.Get("subject") != "size:git:lfs" {
		t.Errorf("asked %v", q)
	}
	if out := suite.Call(t, "quota_get", map[string]any{"org": "acme", "subject": "size:all"}); out["of"] != "acme" || !acctest.BoolOf(out["within"]) {
		t.Errorf("acme's = %v", out)
	}
	if out := suite.Call(t, "quota_get", map[string]any{"user": "bob"}); len(acctest.Rows(t, out["groups"], "groups")) != 0 || out["within"] != nil {
		t.Errorf("one held by nothing = %v", out)
	}

	holds(t, "both", suite.CallErr(t, "quota_get", map[string]any{"org": "acme", "user": "bob"}), "give org or user, not both")
	holds(t, "another's subject", suite.CallErr(t, "quota_get", map[string]any{"user": "bob", "subject": "size:all"}), "Forgejo cannot check it for another user")
	holds(t, "an unknown subject", suite.CallErr(t, "quota_get", map[string]any{"subject": "size:disk"}), `"size:disk" is not a quota subject`)
	holds(t, "quotas off", suite.CallErr(t, "quota_get", map[string]any{"org": "nope"}), "quotas are not switched on in this server's settings ([quota] ENABLED)")
}

func TestQuotaGetNotAdmin(t *testing.T) {
	t.Parallel()

	fj := forgejotest.New(t)
	fj.Answer(whoami, bobJSON)
	fj.Answer("GET /user/quota", quotaJSON)
	suite := session(t, fj, Options{})

	if out := suite.Call(t, "quota_get", nil); out["of"] != "bob" {
		t.Errorf("one not an administrator reads their own = %v", out)
	}
}

func TestQuotaItems(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.AnswerList("GET /user/quota/attachments", `[{"name":"log.txt","size":120,"contained_in":{"html_url":"https://forgejo.example.com/acme/tools/issues/3"}}]`, 1)
	fj.AnswerList("GET /orgs/acme/quota/attachments", list(), 0)
	fj.AnswerList("GET /user/quota/artifacts", `[{"name":"build","size":4096,"html_url":"https://forgejo.example.com/acme/tools/actions/runs/12"}]`, 1)
	fj.AnswerList("GET /orgs/acme/quota/packages", `[{"name":"tool","size":2048,"type":"generic","version":"1.0.0"}]`, 1)
	fj.NotFound("GET /user/quota/packages", "")
	suite := session(t, fj, Options{})

	if rows := acctest.Rows(t, suite.Call(t, "quota_items", map[string]any{"kind": "Attachments"})["items"], "items"); len(rows) != 1 || rows[0]["in"] != "https://forgejo.example.com/acme/tools/issues/3" {
		t.Errorf("the attachments = %v", rows)
	}
	suite.Call(t, "quota_items", map[string]any{"kind": "attachments", "org": "acme"})
	if rows := acctest.Rows(t, suite.Call(t, "quota_items", map[string]any{"kind": "artifacts"})["items"], "items"); len(rows) != 1 || acctest.Num(t, rows[0]["size"], "size") != 4096 {
		t.Errorf("the artifacts = %v", rows)
	}
	if rows := acctest.Rows(t, suite.Call(t, "quota_items", map[string]any{"kind": "packages", "org": "acme"})["items"], "items"); len(rows) != 1 || rows[0]["type"] != "generic" || rows[0]["version"] != "1.0.0" {
		t.Errorf("acme's packages = %v", rows)
	}
	holds(t, "quotas off", suite.CallErr(t, "quota_items", map[string]any{"kind": "packages"}), "the packages could not be listed: quotas are not switched on")
	holds(t, "an unknown kind", suite.CallErr(t, "quota_items", map[string]any{"kind": "wiki"}), `kind is "wiki": it is attachments, artifacts or packages`)
}

func TestQuotaRules(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.Answer("GET /admin/quota/rules", list(lfsRule, allRule))
	fj.Answer("GET /admin/quota/rules/lfs-1g", lfsRule)
	fj.NotFound("GET /admin/quota/rules/nope", "")
	fj.NotFound("GET /admin/quota/rules/wiki-0", "")
	fj.AnswerMade("POST /admin/quota/rules", `{"name":"wiki-0","limit":0,"subjects":["size:assets:wiki"]}`)
	fj.Answer("PATCH /admin/quota/rules/lfs-1g", `{"name":"lfs-1g","limit":-1,"subjects":["size:git:lfs","size:assets:all"]}`)
	fj.AnswerNothing("DELETE /admin/quota/rules/lfs-1g")
	suite := session(t, fj, everything)

	if got := names(t, suite.Call(t, "admin_quota_rules", nil), "rules", "name"); strings.Join(got, ",") != "lfs-1g,all-5g" {
		t.Errorf("the rules = %v", got)
	}
	if rows := acctest.Rows(t, suite.Call(t, "admin_quota_rules", map[string]any{"name": "lfs-1g"})["rules"], "rules"); len(rows) != 1 || acctest.Num(t, rows[0]["limit"], "limit") != 1073741824 {
		t.Errorf("one = %v", rows)
	}
	holds(t, "no such rule", suite.CallErr(t, "admin_quota_rules", map[string]any{"name": "nope"}), "there is no quota rule nope")

	if out := suite.Call(t, "admin_quota_rule_set", map[string]any{"name": "wiki-0", "limit": 0, "subjects": []string{"size:assets:wiki"}, "dry_run": true}); changesOf(t, out) != "would make the quota rule wiki-0: nothing for size:assets:wiki" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /admin/quota/rules")
	out := suite.Call(t, "admin_quota_rule_set", map[string]any{"name": "wiki-0", "limit": 0, "subjects": []string{"size:assets:wiki"}})
	if changesOf(t, out) != "made the quota rule wiki-0: nothing for size:assets:wiki" || acctest.Object(t, out["rule"], "rule")["name"] != "wiki-0" {
		t.Errorf("made = %v", out)
	}
	if sent := body(t, fj.Last("POST /admin/quota/rules")); sent["limit"] != float64(0) || sent["name"] != "wiki-0" {
		t.Errorf("a limit of nothing is sent as 0; sent %v", sent)
	}
	holds(t, "a new one half given", suite.CallErr(t, "admin_quota_rule_set", map[string]any{"name": "nope", "limit": 5}), "there is no quota rule nope: limit and subjects make one")

	out = suite.Call(t, "admin_quota_rule_set", map[string]any{"name": "lfs-1g", "limit": -1, "subjects": []string{"size:git:lfs", "size:assets:all"}, "dry_run": true})
	if got := strings.Join(acctest.Strs(t, out["changes"], "changes"), "; "); got != "would change the limit from 1073741824 to -1; would set the subjects to [size:git:lfs, size:assets:all], which was [size:git:lfs]" {
		t.Errorf("a dry run = %q", got)
	}
	none(t, fj, "PATCH /admin/quota/rules/lfs-1g")
	out = suite.Call(t, "admin_quota_rule_set", map[string]any{"name": "lfs-1g", "limit": -1})
	if acctest.Num(t, acctest.Object(t, out["rule"], "rule")["limit"], "limit") != -1 {
		t.Errorf("read back = %v", out)
	}
	if sent := body(t, fj.Last("PATCH /admin/quota/rules/lfs-1g")); len(sent) != 1 || sent["limit"] != float64(-1) {
		t.Errorf("only what changes is sent; sent %v", sent)
	}
	if out := suite.Call(t, "admin_quota_rule_set", map[string]any{"name": "lfs-1g", "subjects": []string{"size:git:lfs"}}); out["note"] != "nothing to do: it is that way already" {
		t.Errorf("as it is = %v", out)
	}
	holds(t, "nothing given", suite.CallErr(t, "admin_quota_rule_set", map[string]any{"name": "lfs-1g"}), "nothing to change")
	holds(t, "a limit below none", suite.CallErr(t, "admin_quota_rule_set", map[string]any{"name": "lfs-1g", "limit": -2}), "limit is -2")
	holds(t, "no subjects", suite.CallErr(t, "admin_quota_rule_set", map[string]any{"name": "lfs-1g", "subjects": []string{}}), "subjects is required")

	if out := suite.Call(t, "admin_quota_rule_delete", map[string]any{"name": "lfs-1g"}); changesOf(t, out) != "would delete the quota rule lfs-1g" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /admin/quota/rules/lfs-1g")
	if out := suite.Call(t, "admin_quota_rule_delete", map[string]any{"name": "lfs-1g", "confirm": true}); changesOf(t, out) != "deleted the quota rule lfs-1g" || out["rule"] != nil {
		t.Errorf("with confirm = %v", out)
	}
	holds(t, "no such rule", suite.CallErr(t, "admin_quota_rule_delete", map[string]any{"name": "nope", "confirm": true}), "there is no quota rule nope")
}

func TestQuotaRulesOff(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.Fail("GET /admin/quota/rules", http.StatusNotFound, "")
	fj.Fail("GET /admin/quota/groups", http.StatusNotFound, "")
	suite := session(t, fj, Options{})

	holds(t, "rules", suite.CallErr(t, "admin_quota_rules", nil), "quotas are not switched on")
	holds(t, "groups", suite.CallErr(t, "admin_quota_groups", nil), "quotas are not switched on")
}

func TestQuotaGroups(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.Answer("GET /admin/quota/groups", list(smallJSON))
	fj.Answer("GET /admin/quota/groups/small", smallJSON)
	fj.Answer("GET /admin/quota/groups/small/users", list(bobJSON))
	fj.NotFound("GET /admin/quota/groups/nope", "")
	fj.NotFound("GET /admin/quota/groups/big", "")
	fj.Answer("GET /admin/quota/rules/lfs-1g", lfsRule)
	fj.Answer("GET /admin/quota/rules/all-5g", allRule)
	fj.NotFound("GET /admin/quota/rules/nope", "")
	fj.AnswerMade("POST /admin/quota/groups", `{"name":"big"}`)
	fj.Then("POST /admin/quota/groups", func(forgejotest.Request) {
		fj.Answer("GET /admin/quota/groups/big", `{"name":"big","rules":[`+lfsRule+`]}`)
		fj.Answer("GET /admin/quota/groups/big/users", list(carolJSON))
	})
	for _, call := range []string{"PUT /admin/quota/groups/big/rules/lfs-1g", "PUT /admin/quota/groups/big/users/carol", "PUT /admin/quota/groups/small/rules/all-5g", "DELETE /admin/quota/groups/small/rules/lfs-1g", "PUT /admin/quota/groups/small/users/carol", "DELETE /admin/quota/groups/small"} {
		fj.AnswerNothing(call)
	}
	suite := session(t, fj, everything)

	if rows := acctest.Rows(t, suite.Call(t, "admin_quota_groups", nil)["groups"], "groups"); len(rows) != 1 || rows[0]["users"] != nil {
		t.Errorf("the groups, without their users = %v", rows)
	}
	if rows := acctest.Rows(t, suite.Call(t, "admin_quota_groups", map[string]any{"name": "small"})["groups"], "groups"); strings.Join(acctest.Strs(t, rows[0]["users"], "users"), ",") != "bob" {
		t.Errorf("one, with its users = %v", rows)
	}
	holds(t, "no such group", suite.CallErr(t, "admin_quota_groups", map[string]any{"name": "nope"}), "there is no quota group nope")

	out := suite.Call(t, "admin_quota_group_create", map[string]any{"name": "big", "rules": []string{"lfs-1g"}, "users": []string{"carol"}, "dry_run": true})
	if got := strings.Join(acctest.Strs(t, out["changes"], "changes"), "; "); got != "would make the quota group big; would put in the rule lfs-1g; would put in carol" {
		t.Errorf("a dry run = %q", got)
	}
	none(t, fj, "POST /admin/quota/groups")
	out = suite.Call(t, "admin_quota_group_create", map[string]any{"name": "big", "rules": []string{"lfs-1g"}, "users": []string{"carol"}})
	if got := strings.Join(acctest.Strs(t, out["changes"], "changes"), "; "); got != "made the quota group big; put in the rule lfs-1g; put in carol" {
		t.Errorf("made = %q", got)
	}
	if group := acctest.Object(t, out["group"], "group"); strings.Join(acctest.Strs(t, group["users"], "users"), ",") != "carol" {
		t.Errorf("read back = %v", group)
	}
	holds(t, "one there is", suite.CallErr(t, "admin_quota_group_create", map[string]any{"name": "small"}), "there is a quota group small already: admin_quota_group_set changes it")
	holds(t, "an unknown rule", suite.CallErr(t, "admin_quota_group_create", map[string]any{"name": "nope", "rules": []string{"nope"}}), "there is no quota rule nope: admin_quota_rule_set makes one")

	set := map[string]any{"name": "small", "add_rules": []string{"all-5g", "lfs-1g"}, "remove_rules": []string{"lfs-1g", "other"}, "add_users": []string{"carol", "BOB"}, "remove_users": []string{"dave"}}
	holds(t, "both ways", suite.CallErr(t, "admin_quota_group_set", set), "lfs-1g is to be both put in and taken out")
	set["add_rules"], set["dry_run"] = []string{"all-5g"}, true
	if got := strings.Join(acctest.Strs(t, suite.Call(t, "admin_quota_group_set", set)["changes"], "changes"), "; "); got != "would put in the rule all-5g; would take out the rule lfs-1g; would put in carol" {
		t.Errorf("only what is not that way already; a dry run = %q", got)
	}
	none(t, fj, "PUT /admin/quota/groups/small/rules/all-5g", "DELETE /admin/quota/groups/small/rules/lfs-1g", "PUT /admin/quota/groups/small/users/carol")
	delete(set, "dry_run")
	if got := strings.Join(acctest.Strs(t, suite.Call(t, "admin_quota_group_set", set)["changes"], "changes"), "; "); got != "put in the rule all-5g; took out the rule lfs-1g; put in carol" {
		t.Errorf("done = %q", got)
	}
	for _, call := range []string{"PUT /admin/quota/groups/small/rules/all-5g", "DELETE /admin/quota/groups/small/rules/lfs-1g", "PUT /admin/quota/groups/small/users/carol"} {
		if len(fj.Requests(call)) != 1 {
			t.Errorf("%s was made %d times", call, len(fj.Requests(call)))
		}
	}
	if out := suite.Call(t, "admin_quota_group_set", map[string]any{"name": "small", "add_users": []string{"bob"}}); out["note"] != "nothing to do: it is that way already" {
		t.Errorf("as it is = %v", out)
	}
	holds(t, "nothing given", suite.CallErr(t, "admin_quota_group_set", map[string]any{"name": "small"}), "nothing to change")
	holds(t, "an unknown rule", suite.CallErr(t, "admin_quota_group_set", map[string]any{"name": "small", "add_rules": []string{"nope"}}), "there is no quota rule nope")
	holds(t, "no such group", suite.CallErr(t, "admin_quota_group_set", map[string]any{"name": "nope", "add_users": []string{"bob"}}), "there is no quota group nope")

	if out := suite.Call(t, "admin_quota_group_delete", map[string]any{"name": "small"}); changesOf(t, out) != "would delete the quota group small, which holds 1 user" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /admin/quota/groups/small")
	if out := suite.Call(t, "admin_quota_group_delete", map[string]any{"name": "small", "confirm": true}); changesOf(t, out) != "deleted the quota group small, which holds 1 user" || out["group"] != nil {
		t.Errorf("with confirm = %v", out)
	}
}
