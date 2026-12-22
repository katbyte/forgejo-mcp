//go:build acceptance

package tools_test

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
)

// Labels of a repository and of its organization, and milestones, are made, changed, used on an issue, and deleted.
func TestLabelsAndMilestones(t *testing.T) {
	full := repoFor(t, "labels")

	made := call(t, "label_create", map[string]any{"repo": full, "name": "bug", "color": "ee0701", "description": "broken"})
	id := acctest.Object(t, made["label"], "label")["id"]
	orgLabel := named(t, "org")
	call(t, "label_create", map[string]any{"org": acme, "name": orgLabel, "color": "#00aabb"})
	suite.DeleteLaterIfThere(t, "label_delete", map[string]any{"org": acme, "label": orgLabel, "confirm": true}, "no label")
	if labels := names(call(t, "label_list", map[string]any{"repo": full}), "labels", "name"); !slices.Contains(labels, "bug") || !slices.Contains(labels, orgLabel) {
		t.Errorf("the repository's, with its organization's = %v", labels)
	}
	holds(t, "made twice", refused(t, "label_create", map[string]any{"repo": full, "name": "bug", "color": "ee0701"}), "bug")
	call(t, "label_edit", map[string]any{"org": acme, "label": orgLabel, "description": "everywhere"})
	if got := acctest.Rows(t, call(t, "label_list", map[string]any{"org": acme, "label": orgLabel})["labels"], "labels"); got[0]["description"] != "everywhere" {
		t.Errorf("the organization's, edited = %v", got)
	}

	call(t, "label_edit", map[string]any{"repo": full, "label": "bug", "name": "kind/bug", "exclusive": true})
	label := acctest.Rows(t, call(t, "label_list", map[string]any{"repo": full, "label": id})["labels"], "labels")
	if label[0]["name"] != "kind/bug" || !acctest.BoolOf(label[0]["exclusive"]) || label[0]["color"] != "#ee0701" {
		t.Errorf("edited, and what was not asked kept = %v", label)
	}

	call(t, "milestone_create", map[string]any{"repo": full, "title": "v1", "due": "2030-01-31"})
	call(t, "milestone_edit", map[string]any{"repo": full, "milestone": "v1", "description": "the first", "closed": true})
	ms := acctest.Rows(t, call(t, "milestone_list", map[string]any{"repo": full, "state": "all"})["milestones"], "milestones")
	if len(ms) != 1 || ms[0]["state"] != "closed" || ms[0]["description"] != "the first" || ms[0]["due"] != "2030-01-31" {
		t.Errorf("milestones = %v", ms)
	}
	call(t, "milestone_edit", map[string]any{"repo": full, "milestone": "v1", "closed": false})

	issue := call(t, "issue_create", map[string]any{"repo": full, "title": "labelled", "labels": []string{"kind/bug", orgLabel}, "milestone": "v1"})
	number := acctest.Object(t, issue["issue"], "issue")["number"]
	// Forgejo counts a milestone's issues a moment after
	if !acctest.Eventually(func() bool {
		return acctest.NumOr0(acctest.Rows(t, call(t, "milestone_list", map[string]any{"repo": full, "milestone": "v1"})["milestones"], "milestones")[0]["open_issues"]) == 1
	}) {
		t.Error("the milestone does not count the issue")
	}

	call(t, "label_delete", map[string]any{"repo": full, "label": "kind/bug", "confirm": true})
	if got := acctest.Strs(t, call(t, "issue_get", map[string]any{"repo": full, "number": number})["labels"], "labels"); !slices.Equal(got, []string{orgLabel}) {
		t.Errorf("the issue's labels after = %v", got)
	}
	call(t, "milestone_delete", map[string]any{"repo": full, "milestone": "v1", "confirm": true})
	if got := call(t, "issue_get", map[string]any{"repo": full, "number": number}); got["milestone"] != nil {
		t.Errorf("the issue's milestone after = %v", got)
	}

	if sets := acctest.Strs(t, call(t, "label_templates", nil)["templates"], "templates"); !slices.Contains(sets, "Default") {
		t.Errorf("label sets = %v", sets)
	}
	if set := names(call(t, "label_templates", map[string]any{"template": "Default"}), "labels", "name"); !slices.Contains(set, "bug") {
		t.Errorf("the Default set = %v", set)
	}
}

// An issue is opened, found, changed, talked about, reacted to, given files, linked to others, pinned, followed and deleted.
func TestIssues(t *testing.T) {
	full := repoFor(t, "issues")
	call(t, "label_create", map[string]any{"repo": full, "name": "bug", "color": "ee0701"})
	call(t, "label_create", map[string]any{"repo": full, "name": "docs", "color": "0075ca"})
	call(t, "repo_collaborator_set", map[string]any{"repo": full, "user": bob, "permission": "write"})

	dry := call(t, "issue_create", map[string]any{"repo": full, "title": "broken", "dry_run": true})
	holds(t, "a dry run", changes(t, dry), `would open the issue "broken" in `+full)

	opened := acctest.Object(t, call(t, "issue_create", map[string]any{"repo": full, "title": "broken", "body": "it breaks", "labels": []string{"bug"}, "assignees": []string{bob}, "due": "2030-01-15"})["issue"], "issue")
	number := opened["number"]
	if got := call(t, "issue_get", map[string]any{"repo": full, "number": number}); got["body"] != "it breaks" || got["due"] != "2030-01-15" || !slices.Equal(acctest.Strs(t, got["assignees"], "assignees"), []string{bob}) {
		t.Errorf("read back = %v", got)
	}
	other := acctest.Object(t, call(t, "issue_create", map[string]any{"repo": full, "title": "another"})["issue"], "issue")["number"]

	if listed := names(call(t, "issue_list", map[string]any{"repo": full, "labels": []string{"bug"}}), "issues", "title"); !slices.Equal(listed, []string{"broken"}) {
		t.Errorf("by its label = %v", listed)
	}
	// what a search finds is indexed in the background
	if !acctest.Eventually(func() bool {
		return slices.Contains(names(call(t, "issue_search", map[string]any{"search": "broken", "owner": acme}), "issues", "repo"), full)
	}) {
		t.Error("the search does not find it")
	}
	if users := names(call(t, "issue_assignable", map[string]any{"repo": full}), "users", "login"); !slices.Contains(users, bob) {
		t.Errorf("who can be assigned = %v", users)
	}

	for round := range 2 {
		out := call(t, "issue_edit", map[string]any{"repo": full, "number": other, "title": "another, renamed", "closed": true})
		if round == 1 && len(acctest.Texts(out["changes"])) != 0 {
			t.Errorf("edited again = %v", out)
		}
	}
	if got := call(t, "issue_get", map[string]any{"repo": full, "number": other}); got["state"] != "closed" || got["title"] != "another, renamed" {
		t.Errorf("edited = %v", got)
	}
	call(t, "issue_labels", map[string]any{"repo": full, "number": other, "add": []string{"bug"}})
	if out := call(t, "issue_labels", map[string]any{"repo": full, "number": other, "remove": []string{"bug"}}); len(acctest.Texts(out["labels"])) != 0 {
		t.Errorf("labels after = %v", out)
	}
	// set whole, then emptied
	if out := call(t, "issue_labels", map[string]any{"repo": full, "number": other, "labels": []string{"bug", "docs"}}); !slices.Equal(acctest.Sorted(acctest.Texts(out["labels"])), []string{"bug", "docs"}) {
		t.Errorf("labels set = %v", out)
	}
	if out := call(t, "issue_labels", map[string]any{"repo": full, "number": other, "labels": []string{}}); len(acctest.Texts(out["labels"])) != 0 {
		t.Errorf("labels emptied = %v", out)
	}
	call(t, "issue_edit", map[string]any{"repo": full, "number": other, "due": "2031-02-03"})
	if got := call(t, "issue_get", map[string]any{"repo": full, "number": other}); !strings.HasPrefix(acctest.Str(got["due"]), "2031-02-03") {
		t.Errorf("due = %v", got)
	}

	// what is said on it, and what happened to it
	comment := acctest.Object(t, call(t, "issue_comment_add", map[string]any{"repo": full, "number": number, "body": "a comment"})["comment"], "comment")
	call(t, "issue_comment_edit", map[string]any{"repo": full, "comment": comment["id"], "body": "a comment, edited"})
	if rows := acctest.Rows(t, call(t, "issue_comments", map[string]any{"repo": full, "number": number})["comments"], "comments"); len(rows) != 1 || rows[0]["body"] != "a comment, edited" {
		t.Errorf("its comments = %v", rows)
	}
	if one := acctest.Rows(t, call(t, "issue_comments", map[string]any{"repo": full, "comment": comment["id"]})["comments"], "comments"); len(one) != 1 {
		t.Errorf("one by its id = %v", one)
	}
	kinds := names(call(t, "issue_comments", map[string]any{"repo": full, "number": number, "timeline": true}), "events", "kind")
	if !slices.Contains(kinds, "label") || !slices.Contains(kinds, "assignees") || !slices.Contains(kinds, "comment") {
		t.Errorf("its timeline = %v", kinds)
	}

	// a reaction on the issue and on the comment
	for _, on := range []map[string]any{{"number": number}, {"comment": comment["id"]}} {
		args := map[string]any{"repo": full, "reaction": "heart", "on": true}
		maps.Copy(args, on)
		call(t, "issue_react", args)
		list := map[string]any{"repo": full}
		maps.Copy(list, on)
		if got := acctest.RowsOf(call(t, "issue_reactions", list)["reactions"]); len(got) != 1 || got[0]["reaction"] != "heart" {
			t.Errorf("reactions on %v = %v", on, got)
		}
		args["on"] = false
		call(t, "issue_react", args)
		if got := acctest.RowsOf(call(t, "issue_reactions", list)["reactions"]); len(got) != 0 {
			t.Errorf("reactions on %v after = %v", on, got)
		}
	}

	// a file on the issue and one on the comment
	local := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(local, []byte("notes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, on := range []map[string]any{{"number": number}, {"comment": comment["id"]}} {
		args := map[string]any{"repo": full, "from": local}
		list := map[string]any{"repo": full}
		for k, v := range on {
			args[k], list[k] = v, v
		}
		file := acctest.Object(t, call(t, "issue_attachment_add", args)["file"], "file")
		if got, err := world.Download(t.Context(), acctest.Str(file["url"])); err != nil || got != "notes\n" {
			t.Errorf("the file on %v holds %q (%v)", on, got, err)
		}
		edit := map[string]any{"repo": full, "id": file["id"], "name": "renamed.txt"}
		maps.Copy(edit, on)
		call(t, "issue_attachment_edit", edit)
		if files := names(call(t, "issue_attachments", list), "files", "name"); !slices.Equal(files, []string{"renamed.txt"}) {
			t.Errorf("files on %v = %v", on, files)
		}
		delete(edit, "name")
		edit["confirm"] = true
		call(t, "issue_attachment_delete", edit)
		if files := acctest.RowsOf(call(t, "issue_attachments", list)["files"]); len(files) != 0 {
			t.Errorf("files on %v after = %v", on, files)
		}
	}

	call(t, "issue_comment_delete", map[string]any{"repo": full, "comment": comment["id"], "confirm": true})
	if rows := acctest.RowsOf(call(t, "issue_comments", map[string]any{"repo": full, "number": number})["comments"]); len(rows) != 0 {
		t.Errorf("comments after = %v", rows)
	}

	// it waits on the other, and the other is told it is waited on
	call(t, "issue_dependency_set", map[string]any{"repo": full, "number": number, "add_blocked_by": []any{other}})
	deps := call(t, "issue_dependencies", map[string]any{"repo": full, "number": number})
	if rows := acctest.Rows(t, deps["blocked_by"], "blocked_by"); len(rows) != 1 || rows[0]["issue"] != fmt.Sprintf("%s#%d", full, acctest.NumOr0(other)) {
		t.Errorf("what it waits on = %v", deps)
	}
	if rows := acctest.Rows(t, call(t, "issue_dependencies", map[string]any{"repo": full, "number": other})["blocks"], "blocks"); len(rows) != 1 {
		t.Errorf("what the other holds up = %v", rows)
	}
	call(t, "issue_dependency_set", map[string]any{"repo": full, "number": number, "remove_blocked_by": []any{other}})
	if rows := acctest.RowsOf(call(t, "issue_dependencies", map[string]any{"repo": full, "number": number})["blocked_by"]); len(rows) != 0 {
		t.Errorf("after = %v", rows)
	}

	call(t, "issue_pin", map[string]any{"repo": full, "number": number, "pinned": true})
	if pinned := names(call(t, "issue_pinned", map[string]any{"repo": full}), "issues", "title"); !slices.Equal(pinned, []string{"broken"}) {
		t.Errorf("pinned = %v", pinned)
	}
	// a second pinned goes after it, and is moved to the front
	third := acctest.Object(t, call(t, "issue_create", map[string]any{"repo": full, "title": "third"})["issue"], "issue")["number"]
	call(t, "issue_pin", map[string]any{"repo": full, "number": third, "pinned": true})
	call(t, "issue_pin", map[string]any{"repo": full, "number": third, "position": 1})
	if pinned := names(call(t, "issue_pinned", map[string]any{"repo": full}), "issues", "title"); !slices.Equal(pinned, []string{"third", "broken"}) {
		t.Errorf("pinned after the move = %v", pinned)
	}
	call(t, "issue_pin", map[string]any{"repo": full, "number": third, "pinned": false})
	call(t, "issue_pin", map[string]any{"repo": full, "number": number, "pinned": false})

	// bob is subscribed by the administrator, and then is not
	call(t, "issue_subscribe", map[string]any{"repo": full, "number": number, "user": bob, "on": true})
	if subs := names(call(t, "issue_subscribers", map[string]any{"repo": full, "number": number}), "subscribers", "login"); !slices.Contains(subs, bob) {
		t.Errorf("subscribers = %v", subs)
	}
	if out := call(t, "issue_subscribe", map[string]any{"repo": full, "number": number, "user": bob}); !acctest.BoolOf(out["subscribed"]) {
		t.Errorf("whether bob is = %v", out)
	}
	call(t, "issue_subscribe", map[string]any{"repo": full, "number": number, "user": bob, "on": false})

	if out := call(t, "issue_delete", map[string]any{"repo": full, "number": other}); !acctest.IsBool(out["dry_run"], true) {
		t.Errorf("without confirm = %v", out)
	}
	call(t, "issue_delete", map[string]any{"repo": full, "number": other, "confirm": true})
	holds(t, "deleted", refused(t, "issue_get", map[string]any{"repo": full, "number": other}), acctest.Str(other))
}

// Time is tracked on an issue by hand and by a stopwatch, listed and taken off.
func TestIssueTime(t *testing.T) {
	full := repoFor(t, "time")
	number := acctest.Object(t, call(t, "issue_create", map[string]any{"repo": full, "title": "timed"})["issue"], "issue")["number"]

	call(t, "issue_time_add", map[string]any{"repo": full, "number": number, "spent": "1h30m"})
	call(t, "issue_time_add", map[string]any{"repo": full, "number": number, "spent": "15m"})
	times := call(t, "issue_times", map[string]any{"repo": full, "number": number})
	if acctest.NumOr0(times["total"]) != 2 || times["spent"] != "1h45m" {
		t.Errorf("tracked = %v", times)
	}
	if mine := acctest.RowsOf(call(t, "issue_times", map[string]any{"limit": 50})["times"]); len(mine) == 0 {
		t.Error("the token's user's own time lists nothing")
	}

	call(t, "issue_stopwatch", map[string]any{"repo": full, "number": number, "action": "start"})
	if running := names(call(t, "issue_stopwatches", nil), "stopwatches", "repo"); !slices.Contains(running, full) {
		t.Errorf("running = %v", running)
	}
	if again := call(t, "issue_stopwatch", map[string]any{"repo": full, "number": number, "action": "start"}); !strings.HasPrefix(acctest.Str(again["note"]), "nothing to do: a stopwatch has run") {
		t.Errorf("started twice = %v", again)
	}
	call(t, "issue_stopwatch", map[string]any{"repo": full, "number": number, "action": "cancel"})
	if running := names(call(t, "issue_stopwatches", nil), "stopwatches", "repo"); slices.Contains(running, full) {
		t.Errorf("running after = %v", running)
	}
	// stopped rather than cancelled, what it ran is kept as time spent
	call(t, "issue_stopwatch", map[string]any{"repo": full, "number": number, "action": "start"})
	call(t, "issue_stopwatch", map[string]any{"repo": full, "number": number, "action": "stop"})
	if after := call(t, "issue_times", map[string]any{"repo": full, "number": number}); acctest.NumOr0(after["total"]) != 3 {
		t.Errorf("tracked after a stopwatch = %v", after)
	}
	times = call(t, "issue_times", map[string]any{"repo": full, "number": number})

	id := acctest.Rows(t, times["times"], "times")[0]["id"]
	call(t, "issue_time_delete", map[string]any{"repo": full, "number": number, "id": id, "confirm": true})
	if after := call(t, "issue_times", map[string]any{"repo": full, "number": number}); acctest.NumOr0(after["total"]) != 2 {
		t.Errorf("after one is taken off = %v", after)
	}
	call(t, "issue_time_delete", map[string]any{"repo": full, "number": number, "all": true, "confirm": true})
	if after := call(t, "issue_times", map[string]any{"repo": full, "number": number}); acctest.NumOr0(after["total"]) != 0 {
		t.Errorf("after all are = %v", after)
	}
}

// The templates a repository offers for a new issue are read from its default branch.
func TestIssueTemplates(t *testing.T) {
	full := repoFor(t, "templates")
	if out := call(t, "issue_templates", map[string]any{"repo": full}); len(acctest.RowsOf(out["templates"])) != 0 || !acctest.BoolOf(out["blank_issues"]) {
		t.Errorf("none = %v", out)
	}

	write(t, full, "main", map[string]string{
		".forgejo/issue_template/bug.md":     "---\nname: Bug\nabout: something broke\nlabels: [bug]\n---\nWhat broke?\n",
		".forgejo/issue_template/config.yml": "blank_issues_enabled: false\n",
	})
	out := call(t, "issue_templates", map[string]any{"repo": full})
	if got := names(out, "templates", "name"); !slices.Equal(got, []string{"Bug"}) || acctest.BoolOf(out["blank_issues"]) {
		t.Errorf("one = %v", out)
	}
}
