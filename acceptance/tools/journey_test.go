//go:build acceptance

package tools_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/go-kt/mcp/acctest"
)

// A journey is the tools chained as a session chains them: one tool's answer is what the next is asked about, every change is read back from
// Forgejo rather than taken from the answer to it, and each is made twice, since a second go is where a tool that only worked on a clean start shows.

// An issue is reported, fixed on a branch of its own, merged by a pull request that closes it, and the fix released.
func TestJourneyAnIssueIsFixedAndReleased(t *testing.T) {
	full := repoFor(t, "fixed")

	for round := range 2 {
		issue := acctest.Object(t, call(t, "issue_create", map[string]any{"repo": full, "title": fmt.Sprintf("broken, round %d", round), "body": "it is broken"})["issue"], "issue")
		number := acctest.NumOr0(issue["number"])
		branch := fmt.Sprintf("fix-%d", number)

		call(t, "branch_create", map[string]any{"repo": full, "branch": branch})
		commit := write(t, full, branch, map[string]string{branch + ".md": "fixed\n"})
		if got := call(t, "branch_get", map[string]any{"repo": full, "branch": branch}); got["commit"] != commit {
			t.Fatalf("round %d: the branch after the commit = %v", round, got)
		}

		pull := acctest.NumOr0(acctest.Object(t, call(t, "pull_create", map[string]any{"repo": full, "head": branch, "title": "fix it", "body": fmt.Sprintf("Closes #%d", number)})["pull"], "pull")["number"])
		if got := call(t, "pull_get", map[string]any{"repo": full, "number": pull}); got["head"] != branch || acctest.NumOr0(got["changed_files"]) != 1 {
			t.Errorf("round %d: the pull request = %v", round, got)
		}
		mergeNow(t, full, pull, map[string]any{"delete_branch": true})

		// the merge closes the issue, takes the branch away and puts the commit on main
		asked := map[string]any{"repo": full, "number": number}
		if !acctest.Eventually(func() bool { return call(t, "issue_get", asked)["state"] == "closed" }) {
			t.Errorf("round %d: issue %d was not closed by the merge", round, number)
		}
		refused(t, "branch_get", map[string]any{"repo": full, "branch": branch})
		if on := names(call(t, "commit_list", map[string]any{"repo": full, "ref": "main", "limit": 5}), "commits", "sha"); !slices.Contains(on, commit) {
			t.Errorf("round %d: main's commits = %v, without %s", round, on, commit)
		}

		// released, it is the latest, and its tag is the commit main is at
		tag := fmt.Sprintf("v0.%d.0", round+1)
		call(t, "release_create", map[string]any{"repo": full, "tag": tag, "name": tag, "body": fmt.Sprintf("fixes #%d", number), "target": "main"})
		if latest := call(t, "release_get", map[string]any{"repo": full, "latest": true}); latest["tag"] != tag {
			t.Errorf("round %d: the latest release = %v", round, latest)
		}
		main := acctest.Str(call(t, "branch_get", map[string]any{"repo": full, "branch": "main"})["commit"])
		if got := call(t, "tag_get", map[string]any{"repo": full, "tag": tag}); !strings.Contains(flat(got), main) {
			t.Errorf("round %d: tag %s = %v, not at %s", round, tag, got, main)
		}
	}
	if open := acctest.RowsOf(call(t, "issue_list", map[string]any{"repo": full})["issues"]); len(open) != 0 {
		t.Errorf("open issues at the end = %v", open)
	}
}

// A branch that needs a reviewer's approval is not merged until it has one: bob is made a reviewer through a team, asked, approves with his own
// account, and only then does the merge go through.
func TestJourneyAMergeWaitsForApproval(t *testing.T) {
	if bobs == nil {
		t.Skip("no second user")
	}
	full := repoFor(t, "approval")
	owner, name, _ := strings.Cut(full, "/")
	team := named(t, "team")

	call(t, "team_create", map[string]any{"org": acme, "name": team, "access": "write"})
	suite.DeleteLaterIfThere(t, "team_delete", map[string]any{"org": acme, "team": team, "confirm": true}, "no team")
	call(t, "team_member_add", map[string]any{"org": acme, "team": team, "user": bob})
	call(t, "team_repo_add", map[string]any{"org": acme, "team": team, "repo": name})
	call(t, "branch_protection_set", map[string]any{"repo": full, "rule": "main", "approvals": 1})

	for round := range 2 {
		branch := fmt.Sprintf("change-%d", round)
		call(t, "branch_create", map[string]any{"repo": full, "branch": branch})
		write(t, full, branch, map[string]string{branch + ".md": "a change\n"})
		pull := acctest.NumOr0(acctest.Object(t, call(t, "pull_create", map[string]any{"repo": full, "head": branch, "title": "a change", "reviewers": []string{bob}})["pull"], "pull")["number"])

		// not approved, it is refused in words that say why
		holds(t, fmt.Sprint("round ", round, ": unapproved"), refused(t, "pull_merge", map[string]any{"repo": full, "number": pull, "confirm": true}), "approv")
		if acctest.BoolOf(call(t, "pull_get", map[string]any{"repo": full, "number": pull})["merged"]) {
			t.Fatalf("round %d: merged without an approval", round)
		}

		if _, err := bobs.Forgejo.RepoCreatePullReview(t.Context(), owner, name, int64(pull), forgejo.CreatePullReviewOptions{Event: "APPROVED", Body: "looks right"}); err != nil {
			t.Fatal(err)
		}
		reviews := acctest.Rows(t, call(t, "pull_reviews", map[string]any{"repo": full, "number": pull})["reviews"], "reviews")
		if i := slices.IndexFunc(reviews, func(r map[string]any) bool { return r["by"] == bob }); i < 0 || reviews[i]["state"] != "approved" {
			t.Errorf("round %d: reviews = %v", round, reviews)
		}

		merged := mergeNow(t, full, pull, map[string]any{"delete_branch": true})
		if !acctest.BoolOf(acctest.Object(t, merged["pull"], "pull")["merged"]) {
			t.Errorf("round %d: merged = %v", round, merged)
		}
	}
}
