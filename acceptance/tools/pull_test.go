//go:build acceptance

package tools_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/go-kt/mcp/acctest"
)

// pullFor opens a pull request in a repository of its own, from a branch with one new file, and gives the repository and its number.
func pullFor(t *testing.T, what string) (repo string, number int) {
	t.Helper()

	repo = repoFor(t, what)
	call(t, "file_write", map[string]any{"repo": repo, "path": "docs/c.md", "content": "line one\nline two\nline three\n", "new_branch": "work"})
	out := call(t, "pull_create", map[string]any{"repo": repo, "head": "work", "title": "add c", "body": "adds c"})

	return repo, acctest.NumOr0(acctest.Object(t, out["pull"], "pull")["number"])
}

// A pull request is opened, read, changed, reviewed by its author and by someone else, and merged once it is allowed.
func TestPulls(t *testing.T) {
	if bobs == nil {
		t.Skip("no second user")
	}
	full, number := pullFor(t, "pulls")
	owner, name, _ := strings.Cut(full, "/")
	call(t, "repo_collaborator_set", map[string]any{"repo": full, "user": bob, "permission": "write"})

	got := call(t, "pull_get", map[string]any{"repo": full, "number": number})
	if got["head"] != "work" || got["base"] != "main" || !acctest.BoolOf(got["mergeable"]) || acctest.NumOr0(got["changed_files"]) != 1 {
		t.Errorf("read = %v", got)
	}
	if byBranches := call(t, "pull_get", map[string]any{"repo": full, "head": "work", "base": "main"}); acctest.NumOr0(byBranches["number"]) != number {
		t.Errorf("by its branches = %v", byBranches)
	}
	if listed := names(call(t, "pull_list", map[string]any{"repo": full}), "pulls", "title"); !slices.Equal(listed, []string{"add c"}) {
		t.Errorf("listed = %v", listed)
	}
	holds(t, "opened twice", refused(t, "pull_create", map[string]any{"repo": full, "head": "work", "title": "again"}), "work")

	call(t, "pull_edit", map[string]any{"repo": full, "number": number, "title": "add c, edited", "maintainer_edit": true})
	if got := call(t, "pull_get", map[string]any{"repo": full, "number": number}); got["title"] != "add c, edited" || !acctest.BoolOf(got["maintainer_edit"]) {
		t.Errorf("edited = %v", got)
	}
	if commits := acctest.RowsOf(call(t, "pull_commits", map[string]any{"repo": full, "number": number})["commits"]); len(commits) != 1 {
		t.Errorf("its commits = %v", commits)
	}
	if files := names(call(t, "pull_files", map[string]any{"repo": full, "number": number}), "files", "path"); !slices.Equal(files, []string{"docs/c.md"}) {
		t.Errorf("its files = %v", files)
	}
	if diff := acctest.Str(call(t, "pull_diff", map[string]any{"repo": full, "number": number})["diff"]); !strings.Contains(diff, "+line two") {
		t.Errorf("its diff = %q", diff)
	}

	// bob is asked to review it, and then is not
	if who := names(call(t, "pull_reviewers", map[string]any{"repo": full}), "users", "login"); !slices.Contains(who, bob) {
		t.Errorf("who may review = %v", who)
	}
	call(t, "pull_review_request", map[string]any{"repo": full, "number": number, "users": []string{bob}})
	if asked := acctest.Strs(t, call(t, "pull_get", map[string]any{"repo": full, "number": number})["reviewers"], "reviewers"); !slices.Equal(asked, []string{bob}) {
		t.Errorf("asked = %v", asked)
	}
	call(t, "pull_review_request", map[string]any{"repo": full, "number": number, "users": []string{bob}, "withdraw": true})
	if asked := call(t, "pull_get", map[string]any{"repo": full, "number": number})["reviewers"]; asked != nil {
		t.Errorf("asked after = %v", asked)
	}

	// a review kept to itself, with comments on lines, then sent
	began := acctest.Object(t, call(t, "pull_review_create", map[string]any{"repo": full, "number": number, "verdict": "pending", "body": "a draft", "comments": []map[string]any{{"path": "docs/c.md", "line": 2, "body": "on line two"}}})["review"], "review")
	review := began["id"]
	call(t, "pull_review_comment_add", map[string]any{"repo": full, "number": number, "review": review, "path": "docs/c.md", "line": 3, "body": "on line three"})
	drafted := call(t, "pull_reviews", map[string]any{"repo": full, "number": number, "review": review})
	comments := acctest.Rows(t, drafted["comments"], "comments")
	if len(comments) != 2 {
		t.Fatalf("the draft = %v", drafted)
	}
	byBody := map[string]any{}
	for _, c := range comments {
		byBody[acctest.Str(c["body"])] = c["id"]
	}
	call(t, "pull_review_comment_delete", map[string]any{"repo": full, "number": number, "review": review, "comment": byBody["on line three"], "confirm": true})
	sent := acctest.Object(t, call(t, "pull_review_submit", map[string]any{"repo": full, "number": number, "review": review, "verdict": "comment", "body": "done"})["review"], "review")
	if sent["state"] != "comment" || acctest.NumOr0(sent["comments"]) != 1 {
		t.Errorf("sent = %v", sent)
	}
	if one := acctest.Rows(t, call(t, "pull_reviews", map[string]any{"repo": full, "number": number, "review": review, "comment": byBody["on line two"]})["comments"], "comments"); one[0]["body"] != "on line two" {
		t.Errorf("one comment = %v", one)
	}

	// a draft thrown away
	thrown := acctest.Object(t, call(t, "pull_review_create", map[string]any{"repo": full, "number": number, "verdict": "pending", "body": "to throw"})["review"], "review")["id"]
	call(t, "pull_review_delete", map[string]any{"repo": full, "number": number, "review": thrown, "confirm": true})
	if ids := names(call(t, "pull_reviews", map[string]any{"repo": full, "number": number}), "reviews", "id"); len(ids) != 1 {
		t.Errorf("reviews after one is thrown away = %v", ids)
	}

	// bob asks for changes, and the administrator sets that aside and lets it count again
	changed, err := bobs.Forgejo.RepoCreatePullReview(t.Context(), owner, name, int64(number), forgejo.CreatePullReviewOptions{Event: "REQUEST_CHANGES", Body: "fix it"})
	if err != nil {
		t.Fatal(err)
	}
	call(t, "pull_review_dismiss", map[string]any{"repo": full, "number": number, "review": changed.Answer.Id, "message": "not needed"})
	if rows := acctest.RowsOf(call(t, "pull_reviews", map[string]any{"repo": full, "number": number, "review": changed.Answer.Id})["reviews"]); len(rows) != 1 || !acctest.BoolOf(rows[0]["dismissed"]) {
		t.Errorf("set aside = %v", rows)
	}
	call(t, "pull_review_dismiss", map[string]any{"repo": full, "number": number, "review": changed.Answer.Id, "dismissed": false})
	if rows := acctest.RowsOf(call(t, "pull_reviews", map[string]any{"repo": full, "number": number, "review": changed.Answer.Id})["reviews"]); len(rows) != 1 || acctest.BoolOf(rows[0]["dismissed"]) {
		t.Errorf("counting again = %v", rows)
	}

	// main moves on, and the branch is brought up to date with it
	write(t, full, "main", map[string]string{"elsewhere.md": "elsewhere\n"})
	updated := call(t, "pull_update", map[string]any{"repo": full, "number": number})
	holds(t, "brought up to date", changes(t, updated), "work")
	if again := call(t, "pull_update", map[string]any{"repo": full, "number": number}); !strings.HasPrefix(acctest.Str(again["note"]), "nothing to do") {
		t.Errorf("up to date already = %v", again)
	}

	// a style the repository does not allow is refused before anything is asked, and the dry run does nothing
	call(t, "repo_edit", map[string]any{"repo": full, "allow_squash": false})
	holds(t, "a style switched off", refused(t, "pull_merge", map[string]any{"repo": full, "number": number, "style": "squash", "confirm": true}), "does not allow merging by squash")
	if dry := call(t, "pull_merge", map[string]any{"repo": full, "number": number, "style": "merge"}); !acctest.IsBool(dry["dry_run"], true) {
		t.Errorf("without confirm = %v", dry)
	}
	if acctest.BoolOf(call(t, "pull_get", map[string]any{"repo": full, "number": number})["merged"]) {
		t.Fatal("merged by a dry run")
	}
	merged := mergeNow(t, full, number, map[string]any{"style": "merge", "delete_branch": true})
	if pull := acctest.Object(t, merged["pull"], "pull"); !acctest.BoolOf(pull["merged"]) || pull["merged_by"] != world.User {
		t.Errorf("merged = %v", merged)
	}
	refused(t, "branch_get", map[string]any{"repo": full, "branch": "work"})
	if again := call(t, "pull_merge", map[string]any{"repo": full, "number": number, "confirm": true}); !strings.HasPrefix(acctest.Str(again["note"]), "nothing to do") {
		t.Errorf("merged twice = %v", again)
	}
}

// mergeNow merges a pull request, asking again while Forgejo says it is busy with a push it was just sent.
func mergeNow(t *testing.T, repo string, number int, args map[string]any) map[string]any {
	t.Helper()

	args["repo"], args["number"], args["confirm"] = repo, number, true
	var out map[string]any
	if !acctest.Eventually(func() bool {
		var err error
		out, err = suite.Invoke("pull_merge", args)

		return err == nil
	}) {
		t.Fatalf("pull_merge %v never merged", args)
	}

	return out
}

// A merge put off until a required check passes waits, and is called off.
func TestPullMergedOnceChecksPass(t *testing.T) {
	full, number := pullFor(t, "automerge")
	call(t, "branch_protection_set", map[string]any{"repo": full, "rule": "main", "checks": true, "status_checks": []string{"ci/never"}})

	scheduled := mergeNow(t, full, number, map[string]any{"when_checks_pass": true})
	holds(t, "put off", acctest.Str(scheduled["note"]), "it merges once its required checks pass")
	if acctest.BoolOf(call(t, "pull_get", map[string]any{"repo": full, "number": number})["merged"]) {
		t.Fatal("merged with its check not passed")
	}
	holds(t, "called off", changes(t, call(t, "pull_automerge_cancel", map[string]any{"repo": full, "number": number})), "stopped")
	if again := call(t, "pull_automerge_cancel", map[string]any{"repo": full, "number": number}); !strings.HasPrefix(acctest.Str(again["note"]), "nothing to do") {
		t.Errorf("called off twice = %v", again)
	}
}
