package tools

import (
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
)

func TestLabelList(t *testing.T) {
	t.Parallel()

	fj := withLabels(t)
	fj.Answer("GET /repos/acme/tools/labels/11", bugLabelJSON)
	suite := session(t, fj, Options{})

	// a repository an organization owns can use the organization's labels too
	rows := acctest.Rows(t, suite.Call(t, "label_list", map[string]any{"repo": "acme/tools"})["labels"], "labels")
	if len(rows) != 2 || rows[0]["name"] != "bug" || rows[0]["color"] != "#ee0701" || rows[0]["org"] != nil || !acctest.BoolOf(rows[1]["org"]) {
		t.Errorf("the labels = %v", rows)
	}
	if got := names(t, suite.Call(t, "label_list", map[string]any{"org": "acme"}), "labels", "name"); strings.Join(got, ",") != "triage" {
		t.Errorf("the organization's = %v", got)
	}
	if got := names(t, suite.Call(t, "label_list", map[string]any{"repo": "acme/tools", "label": "BUG"}), "labels", "name"); strings.Join(got, ",") != "bug" {
		t.Errorf("one by name = %v", got)
	}
	if got := names(t, suite.Call(t, "label_list", map[string]any{"repo": "acme/tools", "label": 11}), "labels", "name"); strings.Join(got, ",") != "bug" {
		t.Errorf("one by number = %v", got)
	}
	holds(t, "both places", suite.CallErr(t, "label_list", map[string]any{"repo": "acme/tools", "org": "acme"}), "not both")
	holds(t, "no place", suite.CallErr(t, "label_list", nil), "repo is required, or org")
	holds(t, "no such label", suite.CallErr(t, "label_list", map[string]any{"repo": "acme/tools", "label": "nope"}), "acme/tools has no label nope")
}

func TestLabelCreate(t *testing.T) {
	t.Parallel()

	fj := withLabels(t)
	fj.AnswerMade("POST /repos/acme/tools/labels", `{"id":12,"name":"kind/feature","color":"00ff00","exclusive":true}`)
	fj.AnswerMade("POST /orgs/acme/labels", `{"id":22,"name":"urgent","color":"ff0000"}`)
	suite := session(t, fj, everything)

	if out := suite.Call(t, "label_create", map[string]any{"repo": "acme/tools", "name": "kind/feature", "color": "0f0", "dry_run": true}); changesOf(t, out) != "would make the label kind/feature in acme/tools" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /repos/acme/tools/labels")
	out := suite.Call(t, "label_create", map[string]any{"repo": "acme/tools", "name": "kind/feature", "color": "0F0", "exclusive": true})
	if !acctest.BoolOf(acctest.Object(t, out["label"], "label")["exclusive"]) {
		t.Errorf("made = %v", out)
	}
	if sent := body(t, fj.Last("POST /repos/acme/tools/labels")); sent["color"] != "#00ff00" || !acctest.BoolOf(sent["exclusive"]) {
		t.Errorf("a short color is spelled out, and sent %v", sent)
	}
	if out := suite.Call(t, "label_create", map[string]any{"org": "acme", "name": "urgent", "color": "#ff0000"}); !acctest.BoolOf(acctest.Object(t, out["label"], "label")["org"]) {
		t.Errorf("an organization's = %v", out)
	}

	holds(t, "a name in use", suite.CallErr(t, "label_create", map[string]any{"repo": "acme/tools", "name": "bug", "color": "#000000"}), "has a label bug already", "label_edit")
	holds(t, "no color", suite.CallErr(t, "label_create", map[string]any{"repo": "acme/tools", "name": "x"}), "color is required")
	holds(t, "a color that is none", suite.CallErr(t, "label_create", map[string]any{"repo": "acme/tools", "name": "x", "color": "red"}), "#rrggbb")
}

func TestLabelEditAndDelete(t *testing.T) {
	t.Parallel()

	fj := withLabels(t)
	fj.Answer("PATCH /repos/acme/tools/labels/11", `{"id":11,"name":"defect","color":"ee0701"}`)
	fj.AnswerNothing("DELETE /repos/acme/tools/labels/11")
	fj.Answer("PATCH /orgs/acme/labels/21", `{"id":21,"name":"triage","color":"00aabb","is_archived":true}`)
	suite := session(t, fj, everything)

	out := suite.Call(t, "label_edit", map[string]any{"repo": "acme/tools", "label": "bug", "name": "defect", "color": "#EE0701", "description": "", "dry_run": true})
	if got := strings.Join(acctest.Strs(t, out["changes"], "changes"), "; "); got != `would change the name from "bug" to "defect"; would clear the description, which was "something is wrong"` {
		t.Errorf("the same color in capitals is no change; a dry run = %q", got)
	}
	none(t, fj, "PATCH /repos/acme/tools/labels/11")
	if out := suite.Call(t, "label_edit", map[string]any{"repo": "acme/tools", "label": "bug", "name": "defect"}); acctest.Object(t, out["label"], "label")["name"] != "defect" {
		t.Errorf("renamed = %v", out)
	}
	if out := suite.Call(t, "label_edit", map[string]any{"org": "acme", "label": "triage", "archived": true}); !acctest.BoolOf(acctest.Object(t, out["label"], "label")["archived"]) {
		t.Errorf("an organization's archived = %v", out)
	}
	if out := suite.Call(t, "label_edit", map[string]any{"repo": "acme/tools", "label": "bug", "exclusive": false}); out["note"] != "nothing to do: it is that way already" {
		t.Errorf("as it is = %v", out)
	}
	holds(t, "nothing given", suite.CallErr(t, "label_edit", map[string]any{"repo": "acme/tools", "label": "bug"}), "nothing to change")
	holds(t, "an empty name", suite.CallErr(t, "label_edit", map[string]any{"repo": "acme/tools", "label": "bug", "name": " "}), "a label has to have one")

	if out := suite.Call(t, "label_delete", map[string]any{"repo": "acme/tools", "label": "bug"}); changesOf(t, out) != "would delete the label bug of acme/tools, taking it off every issue that has it" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /repos/acme/tools/labels/11")
	if out := suite.Call(t, "label_delete", map[string]any{"repo": "acme/tools", "label": "bug", "confirm": true}); !strings.HasPrefix(changesOf(t, out), "deleted the label bug") || out["label"] != nil {
		t.Errorf("with confirm = %v", out)
	}
}

func TestLabelTemplates(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.Answer("GET /label/templates", `["Default","Advanced"]`)
	fj.Answer("GET /label/templates/Default", `[{"name":"Kind/Bug","color":"ee0701","exclusive":true,"description":"Something is not working"}]`)
	suite := session(t, fj, Options{})

	if out := suite.Call(t, "label_templates", nil); strings.Join(acctest.Strs(t, out["templates"], "templates"), ",") != "Default,Advanced" {
		t.Errorf("the sets = %v", out)
	}
	rows := acctest.Rows(t, suite.Call(t, "label_templates", map[string]any{"template": "Default"})["labels"], "labels")
	if len(rows) != 1 || rows[0]["name"] != "Kind/Bug" || rows[0]["color"] != "#ee0701" || rows[0]["id"] != nil {
		t.Errorf("one set = %v", rows)
	}
}

func TestMilestones(t *testing.T) {
	t.Parallel()

	fj := withLabels(t)
	fj.AnswerMade("POST /repos/acme/tools/milestones", `{"id":32,"title":"v2.0","state":"open","due_on":"2027-06-30T00:00:00Z"}`)
	fj.Answer("PATCH /repos/acme/tools/milestones/31", milestoneJSON)
	fj.AnswerNothing("DELETE /repos/acme/tools/milestones/31")
	suite := session(t, fj, everything)

	out := suite.Call(t, "milestone_list", map[string]any{"repo": "acme/tools", "state": "all", "search": "v1"})
	if rows := acctest.Rows(t, out["milestones"], "milestones"); len(rows) != 1 || rows[0]["due"] != "2027-01-31" || acctest.Num(t, rows[0]["open_issues"], "open_issues") != 2 {
		t.Errorf("the milestones = %v", out)
	}
	if q := fj.Last("GET /repos/acme/tools/milestones").Query; q.Get("state") != "all" || q.Get("name") != "v1" {
		t.Errorf("asked %v", q)
	}
	if rows := acctest.Rows(t, suite.Call(t, "milestone_list", map[string]any{"repo": "acme/tools", "milestone": 31})["milestones"], "milestones"); len(rows) != 1 {
		t.Errorf("one = %v", rows)
	}

	if got := suite.Call(t, "milestone_create", map[string]any{"repo": "acme/tools", "title": "v2.0", "due": "2027-06-30"}); acctest.Object(t, got["milestone"], "milestone")["due"] != "2027-06-30" {
		t.Errorf("made = %v", got)
	}
	if sent := body(t, fj.Last("POST /repos/acme/tools/milestones")); sent["due_on"] != "2027-06-30T00:00:00Z" || sent["state"] != "open" {
		t.Errorf("sent %v", sent)
	}
	holds(t, "a title in use", suite.CallErr(t, "milestone_create", map[string]any{"repo": "acme/tools", "title": "V1.0"}), "has a milestone V1.0 already")

	// clearing a due date sends the time Forgejo reads as none
	out = suite.Call(t, "milestone_edit", map[string]any{"repo": "acme/tools", "milestone": "v1.0", "due": "", "closed": true})
	if got := strings.Join(acctest.Strs(t, out["changes"], "changes"), "; "); got != `cleared the due date, which was "2027-01-31"; closed it` {
		t.Errorf("changed = %q", got)
	}
	if sent := body(t, fj.Last("PATCH /repos/acme/tools/milestones/31")); sent["due_on"] != "1970-01-01T00:00:00Z" || sent["state"] != "closed" {
		t.Errorf("sent %v", sent)
	}
	holds(t, "nothing given", suite.CallErr(t, "milestone_edit", map[string]any{"repo": "acme/tools", "milestone": 31}), "nothing to change")

	if out := suite.Call(t, "milestone_delete", map[string]any{"repo": "acme/tools", "milestone": 31}); changesOf(t, out) != "would delete the milestone v1.0 of acme/tools, leaving its 3 issues in none" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /repos/acme/tools/milestones/31")
	if out := suite.Call(t, "milestone_delete", map[string]any{"repo": "acme/tools", "milestone": 31, "confirm": true}); !strings.HasPrefix(changesOf(t, out), "deleted the milestone v1.0") {
		t.Errorf("with confirm = %v", out)
	}
}
