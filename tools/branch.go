package tools

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/pandorest/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// firstLine is a commit message's first line, which is what it is called.
func firstLine(message string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(message), "\n")

	return strings.TrimSpace(line)
}

// branchRow is one branch in a list.
type branchRow struct {
	Branch    string `json:"branch"`
	Commit    string `json:"commit"              jsonschema:"the commit it is at"`
	Message   string `json:"message,omitempty"   jsonschema:"that commit's first line"`
	Author    string `json:"author,omitempty"`
	When      string `json:"when,omitempty"`
	Protected bool   `json:"protected,omitempty" jsonschema:"a branch protection rule covers it"`
	CanPush   bool   `json:"can_push"            jsonschema:"the token's user may push to it"`
	CanMerge  bool   `json:"can_merge"           jsonschema:"the token's user may merge pull requests into it"`
}

func branchRowOf(b *forgejo.Branch) branchRow {
	row := branchRow{Branch: b.Name, Protected: b.Protected, CanPush: b.UserCanPush, CanMerge: b.UserCanMerge}
	if c := b.Commit; c != nil {
		row.Commit, row.Message, row.When = c.Id, firstLine(c.Message), when(c.Timestamp)
		if c.Author != nil {
			row.Author = cmp.Or(c.Author.Username, c.Author.Name)
		}
	}

	return row
}

// branchDetail is one branch in full: where it is and what guards it.
type branchDetail struct {
	branchRow

	Rule           string   `json:"rule,omitempty"             jsonschema:"the branch protection rule that covers it"`
	Approvals      int64    `json:"approvals,omitempty"        jsonschema:"how many approving reviews a pull request into it needs"`
	StatusChecks   []string `json:"status_checks,omitempty"    jsonschema:"the commit statuses that have to pass before a pull request into it can be merged"`
	Verified       bool     `json:"verified,omitempty"         jsonschema:"its commit is signed by a key Forgejo knows"`
	Default        bool     `json:"default,omitempty"          jsonschema:"it is the repository's default branch"`
	AheadOfDefault int64    `json:"ahead_of_default,omitempty" jsonschema:"how many commits it has that the default branch does not"`
}

// branchGet reads one branch, and says plainly when there is none by that name.
func (r *registry) branchGet(ctx context.Context, repo repoRef, branch string) (*forgejo.Branch, error) {
	got, err := r.fj.RepoGetBranch(ctx, repo.Owner, repo.Name, branch)
	switch {
	case client.IsNotFound(err):
		return nil, fmt.Errorf("%s has no branch %s: branch_list lists them", repo, branch)
	case err != nil:
		return nil, fmt.Errorf("the branch %s of %s could not be read: %w", branch, repo, refusal(err))
	}

	return got.Answer, nil
}

// ahead is how many commits head has that base does not, as Forgejo compares them.
func (r *registry) ahead(ctx context.Context, repo repoRef, base, head string) (int64, error) {
	got, err := r.fj.RepoCompareDiff(ctx, repo.Owner, repo.Name, base+"..."+head)
	if err != nil {
		return 0, fmt.Errorf("%s could not be compared with %s: %w", head, base, refusal(err))
	}

	return got.Answer.TotalCommits, nil
}

//nolint:gocyclo,maintidx // a dozen tools registered in one function, each a handler of its own: the count is theirs added up
func registerBranchTools(r *registry) {
	type branchListOut struct {
		Branches []branchRow `json:"branches"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "branch_list",
		Description: "List a repository's branches, each with the commit it is at, whether a protection rule covers it, and whether the token's user may push to it and merge into it.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		pageArg
	},
	) (*mcp.CallToolResult, branchListOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, branchListOut{}, err
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.Branch, int, error) {
			got, gerr := r.fj.RepoListBranchesWindow(ctx, repo.Owner, repo.Name, offset, limit)

			return got.Items, got.Total, gerr
		})
		if err != nil {
			return nil, branchListOut{}, fmt.Errorf("the branches of %s could not be listed: %w", repo, refusal(err))
		}
		out := branchListOut{Branches: make([]branchRow, 0, len(rows)), pageOut: page}
		for i := range rows {
			out.Branches = append(out.Branches, branchRowOf(&rows[i]))
		}

		return nil, out, nil
	})

	type branchArg struct {
		repoArg

		Branch string `json:"branch" jsonschema:"the branch's name"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "branch_get",
		Description: "Read one branch: the commit it is at and whether it is signed, the protection rule that covers it with the reviews and checks a pull request into it needs, and how far it is ahead of the default branch.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in branchArg) (*mcp.CallToolResult, branchDetail, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, branchDetail{}, err
		}
		name, err := required(in.Branch, "branch", "the branch's name")
		if err != nil {
			return nil, branchDetail{}, err
		}
		b, err := r.branchGet(ctx, repo, name)
		if err != nil {
			return nil, branchDetail{}, err
		}
		out := branchDetail{branchRow: branchRowOf(b), Rule: b.EffectiveBranchProtectionName, Approvals: b.RequiredApprovals}
		if b.EnableStatusCheck {
			out.StatusChecks = b.StatusCheckContexts
		}
		if b.Commit != nil && b.Commit.Verification != nil {
			out.Verified = b.Commit.Verification.Verified
		}
		now, err := r.repoGet(ctx, repo)
		if err != nil {
			return nil, out, err
		}
		out.Default = now.DefaultBranch == b.Name
		if !out.Default {
			if out.AheadOfDefault, err = r.ahead(ctx, repo, now.DefaultBranch, b.Name); err != nil {
				return nil, out, err
			}
		}

		return nil, out, nil
	})

	type branchChangeOut struct {
		Branch  *branchRow `json:"branch,omitempty"  jsonschema:"the branch as Forgejo has it now, read back"`
		Changes []string   `json:"changes"`
		DryRun  bool       `json:"dry_run,omitempty"`
		Note    string     `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "branch_create",
		Description: "Make a branch, at a branch, a tag or a commit: the default branch unless given. A name in use is refused. It is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		branchArg
		dryRunArg

		From string `json:"from,omitempty" jsonschema:"the branch, tag or commit to start it at; the default branch unless given"`
	},
	) (*mcp.CallToolResult, branchChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, branchChangeOut{}, err
		}
		name, err := required(in.Branch, "branch", "the new branch's name")
		if err != nil {
			return nil, branchChangeOut{}, err
		}
		from := strings.TrimSpace(in.From)
		if from == "" {
			now, gerr := r.repoGet(ctx, repo)
			if gerr != nil {
				return nil, branchChangeOut{}, gerr
			}
			from = now.DefaultBranch
		}
		out := branchChangeOut{Changes: []string{}, DryRun: in.DryRun}
		if in.DryRun {
			out.Changes = append(out.Changes, fmt.Sprintf("would make the branch %s at %s", name, from))

			return nil, out, nil
		}
		if _, err := r.fj.RepoCreateBranch(ctx, repo.Owner, repo.Name, forgejo.CreateBranchRepoOption{NewBranchName: name, OldRefName: from}); err != nil {
			return nil, out, fmt.Errorf("the branch %s was not made in %s: %w", name, repo, refusal(err))
		}
		out.Changes = append(out.Changes, fmt.Sprintf("made the branch %s at %s", name, from))
		b, err := r.branchGet(ctx, repo, name)
		if err != nil {
			out.Note = "it was done, and could not be read back: " + err.Error()

			return nil, out, nil //nolint:nilerr // the change was made: only reading it back failed, which the note says
		}
		row := branchRowOf(b)
		out.Branch = &row

		return nil, out, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "branch_rename",
		Description: "Give a branch a new name. Open pull requests into or from it follow it; a protection rule named for the old name does not, and a clone's copy keeps the old name until it is fetched again. The default branch can be renamed too.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		branchArg
		dryRunArg

		To string `json:"to" jsonschema:"the new name"`
	},
	) (*mcp.CallToolResult, branchChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, branchChangeOut{}, err
		}
		name, err := required(in.Branch, "branch", "the branch to rename")
		if err != nil {
			return nil, branchChangeOut{}, err
		}
		to, err := required(in.To, "to", "the new name")
		if err != nil {
			return nil, branchChangeOut{}, err
		}
		if _, err := r.branchGet(ctx, repo, name); err != nil {
			return nil, branchChangeOut{}, err
		}
		out := branchChangeOut{Changes: []string{}, DryRun: in.DryRun}
		if to == name {
			out.Note = "nothing to do: it has that name already"

			return nil, out, nil
		}
		if in.DryRun {
			out.Changes = append(out.Changes, fmt.Sprintf("would rename the branch %s to %s", name, to))

			return nil, out, nil
		}
		if _, err := r.fj.RepoUpdateBranch(ctx, repo.Owner, repo.Name, name, forgejo.UpdateBranchRepoOption{Name: to}); err != nil {
			return nil, out, fmt.Errorf("the branch %s of %s was not renamed: %w", name, repo, refusal(err))
		}
		out.Changes = append(out.Changes, fmt.Sprintf("renamed the branch %s to %s", name, to))
		b, err := r.branchGet(ctx, repo, to)
		if err != nil {
			out.Note = "it was done, and could not be read back: " + err.Error()

			return nil, out, nil //nolint:nilerr // the change was made: only reading it back failed, which the note says
		}
		row := branchRowOf(b)
		out.Branch = &row

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "branch_delete",
		Description: "Delete a branch. Commits on it that no other branch or tag has are lost; the answer says how many before anything is deleted. The default branch and a protected one are refused by Forgejo. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		branchArg
		confirmArg
	},
	) (*mcp.CallToolResult, branchChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, branchChangeOut{}, err
		}
		name, err := required(in.Branch, "branch", "the branch to delete")
		if err != nil {
			return nil, branchChangeOut{}, err
		}
		b, err := r.branchGet(ctx, repo, name)
		if err != nil {
			return nil, branchChangeOut{}, err
		}
		now, err := r.repoGet(ctx, repo)
		if err != nil {
			return nil, branchChangeOut{}, err
		}
		if now.DefaultBranch == name {
			return nil, branchChangeOut{}, fmt.Errorf("%s is the default branch of %s, which cannot be deleted: make another the default first (repo_edit default_branch)", name, repo)
		}
		lost, err := r.ahead(ctx, repo, now.DefaultBranch, name)
		if err != nil {
			return nil, branchChangeOut{}, err
		}
		row := branchRowOf(b)
		out := branchChangeOut{Branch: &row, Changes: []string{}, DryRun: !in.Confirm}
		said := fmt.Sprintf("delete the branch %s at %s", name, short(row.Commit))
		if lost > 0 {
			said += fmt.Sprintf(", which has %s the default branch %s does not", several(int(lost), "commit"), now.DefaultBranch)
		}
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.RepoDeleteBranch(ctx, repo.Owner, repo.Name, name); err != nil {
			return nil, out, fmt.Errorf("the branch %s of %s was not deleted: %w", name, repo, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))
		out.Branch = nil

		return nil, out, nil
	})
}

// short is a commit's name as people write it: its first ten digits.
func short(sha string) string {
	if len(sha) > 10 {
		return sha[:10]
	}

	return sha
}
