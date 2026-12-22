package tools

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/pandorest/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// pullRow is one pull request in a list.
type pullRow struct {
	Number    int64    `json:"number"`
	Title     string   `json:"title"`
	State     string   `json:"state"               jsonschema:"open or closed"`
	Merged    bool     `json:"merged,omitempty"`
	Draft     bool     `json:"draft,omitempty"     jsonschema:"marked as not ready to merge"`
	Author    string   `json:"author,omitempty"`
	Head      string   `json:"head"                jsonschema:"the branch it brings in; owner:branch for one from a fork"`
	Base      string   `json:"base"                jsonschema:"the branch it goes into"`
	Labels    []string `json:"labels,omitempty"`
	Assignees []string `json:"assignees,omitempty"`
	Reviewers []string `json:"reviewers,omitempty" jsonschema:"the users and teams asked to review it, who have not yet"`
	Milestone string   `json:"milestone,omitempty"`
	Comments  int64    `json:"comments,omitempty"`
	Updated   string   `json:"updated,omitempty"`
}

func pullRowOf(p *forgejo.PullRequest) pullRow {
	row := pullRow{Number: p.Number, Title: p.Title, State: p.State, Merged: p.Merged, Draft: p.Draft, Comments: p.Comments, Updated: when(p.UpdatedAt)}
	if p.User != nil {
		row.Author = p.User.Login
	}
	if p.Base != nil {
		row.Base = p.Base.Ref
	}
	if p.Head != nil {
		row.Head = p.Head.Ref
		if p.Base != nil && p.Head.RepoId != p.Base.RepoId && p.Head.Label != "" {
			row.Head = p.Head.Label
		}
	}
	for _, l := range p.Labels {
		row.Labels = append(row.Labels, l.Name)
	}
	for _, a := range p.Assignees {
		row.Assignees = append(row.Assignees, a.Login)
	}
	for _, u := range p.RequestedReviewers {
		row.Reviewers = append(row.Reviewers, u.Login)
	}
	for _, t := range p.RequestedReviewersTeams {
		row.Reviewers = append(row.Reviewers, "team "+t.Name)
	}
	if p.Milestone != nil {
		row.Milestone = p.Milestone.Title
	}

	return row
}

func pullRowsOf(all []forgejo.PullRequest) []pullRow {
	rows := make([]pullRow, 0, len(all))
	for i := range all {
		rows = append(rows, pullRowOf(&all[i]))
	}

	return rows
}

// pullDetail is one pull request in full.
type pullDetail struct {
	pullRow

	Body           string `json:"body"`
	Created        string `json:"created"`
	Closed         string `json:"closed,omitempty"`
	MergedAt       string `json:"merged_at,omitempty"`
	MergedBy       string `json:"merged_by,omitempty"`
	MergeCommit    string `json:"merge_commit,omitempty"    jsonschema:"the commit it was merged as"`
	Mergeable      bool   `json:"mergeable"                 jsonschema:"it can be merged without a conflict"`
	HeadSHA        string `json:"head_sha"                  jsonschema:"the commit its branch is at, which pull_merge checks has not moved"`
	HeadRepo       string `json:"head_repo,omitempty"       jsonschema:"the fork its branch is in, when it is not this repository"`
	Additions      int64  `json:"additions"`
	Deletions      int64  `json:"deletions"`
	ChangedFiles   int64  `json:"changed_files"`
	MaintainerEdit bool   `json:"maintainer_edit,omitempty" jsonschema:"those who can write to the base may push to its branch in the fork"`
	Locked         bool   `json:"locked,omitempty"`
	Pinned         bool   `json:"pinned,omitempty"`
	Due            string `json:"due,omitempty"`
	ReviewComments int64  `json:"review_comments,omitempty"`
	URL            string `json:"url"`
}

func pullDetailOf(p *forgejo.PullRequest) pullDetail {
	out := pullDetail{
		pullRow: pullRowOf(p), Body: p.Body, Created: when(p.CreatedAt), Closed: when(p.ClosedAt), MergedAt: when(p.MergedAt), MergeCommit: p.MergeCommitSha, Mergeable: p.Mergeable,
		Additions: p.Additions, Deletions: p.Deletions, ChangedFiles: p.ChangedFiles, MaintainerEdit: p.AllowMaintainerEdit, Locked: p.IsLocked, Pinned: p.PinOrder > 0, Due: day(p.DueDate),
		ReviewComments: p.ReviewComments, URL: p.HtmlUrl,
	}
	if p.MergedBy != nil {
		out.MergedBy = p.MergedBy.Login
	}
	if p.Head != nil {
		out.HeadSHA = p.Head.Sha
		if p.Head.Repo != nil && p.Base != nil && p.Head.RepoId != p.Base.RepoId {
			out.HeadRepo = p.Head.Repo.FullName
		}
	}

	return out
}

// pullGet reads one pull request, and says plainly when there is none by that number.
func (r *registry) pullGet(ctx context.Context, repo repoRef, number int64) (*forgejo.PullRequest, error) {
	got, err := r.fj.RepoGetPullRequest(ctx, repo.Owner, repo.Name, number)
	switch {
	case client.IsNotFound(err):
		return nil, fmt.Errorf("%s has no pull request #%d", repo, number)
	case err != nil:
		return nil, fmt.Errorf("pull request #%d of %s could not be read: %w", number, repo, refusal(err))
	}

	return got.Answer, nil
}

// pullChangeOut is what a tool that makes or changes a pull request answers.
type pullChangeOut struct {
	Pull    *pullDetail `json:"pull,omitempty"    jsonschema:"the pull request as Forgejo has it now, read back"`
	Changes []string    `json:"changes"`
	DryRun  bool        `json:"dry_run,omitempty"`
	Note    string      `json:"note,omitempty"`
}

// readBackPull puts the pull request as Forgejo has it now in an answer, or says it could not be read.
func (r *registry) readBackPull(ctx context.Context, repo repoRef, number int64, out *pullChangeOut) {
	got, err := r.pullGet(ctx, repo, number)
	if err != nil {
		out.Note = cmp.Or(out.Note, "it was done, and could not be read back: "+err.Error())

		return
	}
	detail := pullDetailOf(got)
	out.Pull = &detail
}

// pullSorts is each order a pull request list takes, by the word Forgejo takes it as.
var pullSorts = map[string]string{
	"": "", "newest": "", "oldest": "oldest", "updated": "recentupdate", "least_updated": "leastupdate", "recently_closed": "recentclose", "most_comments": "mostcomment",
	"least_comments": "leastcomment", "priority": "priority",
}

// mergeTries is how many times a merge is asked for while Forgejo says to try again later, a second apart.
const mergeTries = 5

// saysTryLater reports whether Forgejo refused a merge only for now, while it checks the pull request.
func saysTryLater(err error) bool {
	return strings.Contains(strings.ToLower(strings.Join(client.Messages(err), " ")), "try again later")
}

// mergeStyles is how a pull request can be merged, as Forgejo names them.
var mergeStyles = []string{"merge", "rebase", "rebase-merge", "squash", "fast-forward-only", "manually-merged"}

//nolint:gocyclo,maintidx // a dozen tools registered in one function, each a handler of its own: the count is theirs added up
func registerPullTools(r *registry) {
	type pullListOut struct {
		Pulls []pullRow `json:"pulls"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "pull_list",
		Description: "List a repository's pull requests, newest first: open, closed or all; by milestone, labels and who opened them.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg

		State     string   `json:"state,omitempty"     jsonschema:"open (the default), closed or all"`
		Sort      string   `json:"sort,omitempty"      jsonschema:"newest (the default), oldest, updated, least_updated, recently_closed, most_comments, least_comments or priority"`
		Milestone any      `json:"milestone,omitempty" jsonschema:"only those in this milestone, by its title or number"`
		Labels    []string `json:"labels,omitempty"    jsonschema:"only those with these labels, by name"`
		Author    string   `json:"author,omitempty"    jsonschema:"only those opened by this user"`
		pageArg
	},
	) (*mcp.CallToolResult, pullListOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, pullListOut{}, err
		}
		state, err := stateArg(in.State)
		if err != nil {
			return nil, pullListOut{}, err
		}
		sort, ok := pullSorts[strings.ToLower(strings.TrimSpace(in.Sort))]
		if !ok {
			return nil, pullListOut{}, fmt.Errorf("sort is %q: it is newest, oldest, updated, least_updated, recently_closed, most_comments, least_comments or priority", in.Sort)
		}
		var milestone *int64
		if in.Milestone != nil {
			m, gerr := r.milestoneFind(ctx, repo, in.Milestone)
			if gerr != nil {
				return nil, pullListOut{}, gerr
			}
			milestone = &m.Id
		}
		labels, err := r.labelIDs(ctx, repo, in.Labels)
		if err != nil {
			return nil, pullListOut{}, err
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.PullRequest, int, error) {
			got, gerr := r.fj.RepoListPullRequestsWindow(ctx, repo.Owner, repo.Name, offset, limit, forgejo.RepoListPullRequestsOptions{
				State: state, Sort: sort, Milestone: milestone, Labels: labels, Poster: strings.TrimSpace(in.Author),
			})

			return got.Items, got.Total, gerr
		})
		if err != nil {
			return nil, pullListOut{}, fmt.Errorf("the pull requests of %s could not be listed: %w", repo, refusal(err))
		}

		return nil, pullListOut{Pulls: pullRowsOf(rows), pageOut: page}, nil
	})

	add(r, readTool, &mcp.Tool{
		Name:        "pull_get",
		Description: "Read one pull request, by its number or by the branches it goes from and into: its text, branches, whether it can be merged without a conflict, how much it changes, who is asked to review it, and how and when it was merged.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg

		Number int64  `json:"number,omitempty" jsonschema:"the pull request's number"`
		Head   string `json:"head,omitempty"   jsonschema:"or the branch it brings in, with base"`
		Base   string `json:"base,omitempty"   jsonschema:"the branch it goes into"`
	},
	) (*mcp.CallToolResult, pullDetail, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, pullDetail{}, err
		}
		head, base := strings.TrimSpace(in.Head), strings.TrimSpace(in.Base)
		switch {
		case in.Number > 0 && (head != "" || base != ""):
			return nil, pullDetail{}, errors.New("give number, or head and base: not both")
		case in.Number > 0:
			got, gerr := r.pullGet(ctx, repo, in.Number)
			if gerr != nil {
				return nil, pullDetail{}, gerr
			}

			return nil, pullDetailOf(got), nil
		case head == "" || base == "":
			return nil, pullDetail{}, errors.New("number is required, or head and base: the branches the pull request goes from and into")
		}
		got, err := r.fj.RepoGetPullRequestByBaseHead(ctx, repo.Owner, repo.Name, base, head)
		switch {
		case client.IsNotFound(err):
			return nil, pullDetail{}, fmt.Errorf("%s has no pull request from %s into %s", repo, head, base)
		case err != nil:
			return nil, pullDetail{}, fmt.Errorf("the pull request from %s into %s could not be read: %w", head, base, refusal(err))
		}

		return nil, pullDetailOf(got.Answer), nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "pull_create",
		Description: "Open a pull request, as the token's user: asking for a branch, or one in a fork as owner:branch, to be merged into another. With labels, assignees, a milestone, a due date and reviewers to ask if given. One already open between the same branches is refused. It is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		dryRunArg

		Head      string   `json:"head"                jsonschema:"the branch to bring in; owner:branch for one in a fork"`
		Base      string   `json:"base,omitempty"      jsonschema:"the branch to merge it into; the default branch unless given"`
		Title     string   `json:"title"`
		Body      string   `json:"body,omitempty"      jsonschema:"its text, in Markdown"`
		Labels    []string `json:"labels,omitempty"    jsonschema:"its labels, by name"`
		Assignees []string `json:"assignees,omitempty"`
		Milestone any      `json:"milestone,omitempty" jsonschema:"the milestone to put it in, by its title or number"`
		Due       string   `json:"due,omitempty"       jsonschema:"when it is due, as 2026-10-09"`
		Reviewers []string `json:"reviewers,omitempty" jsonschema:"users to ask to review it"`
		Teams     []string `json:"teams,omitempty"     jsonschema:"teams to ask to review it"`
	},
	) (*mcp.CallToolResult, pullChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, pullChangeOut{}, err
		}
		head, err := required(in.Head, "head", "the branch to bring in")
		if err != nil {
			return nil, pullChangeOut{}, err
		}
		title, err := required(in.Title, "title", "the pull request's title")
		if err != nil {
			return nil, pullChangeOut{}, err
		}
		due, err := moment(in.Due, "due")
		if err != nil {
			return nil, pullChangeOut{}, err
		}
		base := strings.TrimSpace(in.Base)
		if base == "" {
			now, gerr := r.repoGet(ctx, repo)
			if gerr != nil {
				return nil, pullChangeOut{}, gerr
			}
			base = now.DefaultBranch
		}
		if open, err := r.fj.RepoGetPullRequestByBaseHead(ctx, repo.Owner, repo.Name, base, head); err == nil && open.Answer.State == "open" {
			return nil, pullChangeOut{}, fmt.Errorf("#%d, %q, is open from %s into %s already: pull_edit changes it", open.Answer.Number, open.Answer.Title, head, base)
		}
		labels, err := r.labelIDs(ctx, repo, in.Labels)
		if err != nil {
			return nil, pullChangeOut{}, err
		}
		var milestone int64
		if in.Milestone != nil {
			m, gerr := r.milestoneFind(ctx, repo, in.Milestone)
			if gerr != nil {
				return nil, pullChangeOut{}, gerr
			}
			milestone = m.Id
		}
		out := pullChangeOut{Changes: []string{}, DryRun: in.DryRun}
		said := fmt.Sprintf("open a pull request from %s into %s, %q", head, base, title)
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)
			if len(in.Reviewers)+len(in.Teams) > 0 {
				out.Changes = append(out.Changes, "would ask "+strings.Join(slices.Concat(in.Reviewers, in.Teams), ", ")+" to review it")
			}

			return nil, out, nil
		}
		got, err := r.fj.RepoCreatePullRequest(ctx, repo.Owner, repo.Name, forgejo.CreatePullRequestOption{
			Head: head, Base: base, Title: title, Body: in.Body, Labels: labels, Assignees: in.Assignees, Milestone: milestone, DueDate: due,
		})
		if err != nil {
			return nil, out, fmt.Errorf("the pull request was not opened in %s: %w", repo, refusal(err))
		}
		number := got.Answer.Number
		out.Changes = append(out.Changes, fmt.Sprintf("opened #%d from %s into %s, %q", number, head, base, title))
		if len(in.Reviewers)+len(in.Teams) > 0 {
			if _, err := r.fj.RepoCreatePullReviewRequests(ctx, repo.Owner, repo.Name, number, forgejo.PullReviewRequestOptions{Reviewers: in.Reviewers, TeamReviewers: in.Teams}); err != nil {
				out.Note = "it was opened, and its reviewers were not asked: " + refusal(err).Error()
			} else {
				out.Changes = append(out.Changes, "asked "+strings.Join(slices.Concat(in.Reviewers, in.Teams), ", ")+" to review it")
			}
		}
		r.readBackPull(ctx, repo, number, &out)

		return nil, out, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "pull_edit",
		Description: "Change a pull request: its title, text, the branch it goes into, labels, assignees, milestone and due date, whether maintainers may push to its branch, or close or reopen it. Only what is given changes. It is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		issueArg
		dryRunArg

		Title          *string   `json:"title,omitempty"`
		Body           *string   `json:"body,omitempty"            jsonschema:"its whole text, in Markdown; empty clears it"`
		Base           *string   `json:"base,omitempty"            jsonschema:"the branch to merge it into instead"`
		Closed         *bool     `json:"closed,omitempty"          jsonschema:"true closes it unmerged, false reopens it"`
		Labels         *[]string `json:"labels,omitempty"          jsonschema:"every label it is to have, by name, in place of the ones it has"`
		Assignees      *[]string `json:"assignees,omitempty"       jsonschema:"everyone it is to be assigned to, in place of who it is now; empty unassigns it"`
		Milestone      any       `json:"milestone,omitempty"       jsonschema:"the milestone to put it in, by its title or number; empty or 0 takes it out"`
		Due            *string   `json:"due,omitempty"             jsonschema:"when it is due, as 2026-10-09; empty clears it"`
		MaintainerEdit *bool     `json:"maintainer_edit,omitempty" jsonschema:"let those who can write to the base push to its branch in a fork"`
	},
	) (*mcp.CallToolResult, pullChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, pullChangeOut{}, err
		}
		number, err := number(in.Number, "number")
		if err != nil {
			return nil, pullChangeOut{}, err
		}
		now, err := r.pullGet(ctx, repo, number)
		if err != nil {
			return nil, pullChangeOut{}, err
		}
		was := pullDetailOf(now)
		c := &changes{dryRun: in.DryRun}
		body := forgejo.EditPullRequestOption{}
		if in.Title != nil && strings.TrimSpace(*in.Title) == "" {
			return nil, pullChangeOut{}, errors.New("title is empty: a pull request has to have one")
		}
		if c.text("the title", was.Title, in.Title) {
			body.Title = new(strings.TrimSpace(*in.Title))
		}
		if in.Body != nil && strings.TrimSpace(*in.Body) != strings.TrimSpace(was.Body) {
			c.line("change the text")
			body.Body = in.Body
		}
		if c.text("the branch it goes into", was.Base, in.Base) {
			body.Base = new(strings.TrimSpace(*in.Base))
		}
		if c.choice(was.State == "closed", in.Closed, "close it", "reopen it") {
			body.State = new("open")
			if *in.Closed {
				body.State = new("closed")
			}
		}
		if in.Labels != nil && c.listed("the labels", was.Labels, *in.Labels) {
			ids, err := r.labelIDs(ctx, repo, *in.Labels)
			if err != nil {
				return nil, pullChangeOut{}, err
			}
			body.Labels = append([]int64{}, ids...)
		}
		if in.Assignees != nil && c.listed("the assignees", was.Assignees, *in.Assignees) {
			body.Assignees = append([]string{}, *in.Assignees...)
		}
		if in.Milestone != nil {
			text, err := named(in.Milestone, "milestone")
			if err != nil {
				return nil, pullChangeOut{}, err
			}
			want, id := "", int64(0)
			if text != "" && text != "0" {
				m, err := r.milestoneFind(ctx, repo, text)
				if err != nil {
					return nil, pullChangeOut{}, err
				}
				want, id = m.Title, m.Id
			}
			if want != was.Milestone {
				switch {
				case want == "":
					c.line("take it out of the milestone %s", was.Milestone)
				case was.Milestone == "":
					c.line("put it in the milestone %s", want)
				default:
					c.line("move it from the milestone %s to %s", was.Milestone, want)
				}
				body.Milestone = &id
			}
		}
		if in.Due != nil {
			t, err := moment(*in.Due, "due")
			if err != nil {
				return nil, pullChangeOut{}, err
			}
			if want := day(t); c.text("the due date", was.Due, &want) {
				body.DueDate = t
				if t.IsZero() {
					body.UnsetDueDate = new(true)
				}
			}
		}
		if c.choice(was.MaintainerEdit, in.MaintainerEdit, "let maintainers push to its branch", "stop maintainers pushing to its branch") {
			body.AllowMaintainerEdit = in.MaintainerEdit
		}
		out := pullChangeOut{Pull: &was, Changes: c.list(), DryRun: in.DryRun}
		if !c.any() {
			if !givenBeyond(in, "repo", "number", "dry_run") {
				return nil, out, errNothingToChange
			}
			out.Note = "nothing to do: it is that way already"

			return nil, out, nil
		}
		if in.DryRun {
			return nil, out, nil
		}
		if _, err := r.fj.RepoEditPullRequest(ctx, repo.Owner, repo.Name, number, body); err != nil {
			return nil, pullChangeOut{Changes: []string{}}, fmt.Errorf("pull request #%d of %s was not changed: %w", number, repo, refusal(err))
		}
		r.readBackPull(ctx, repo, number, &out)

		return nil, out, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "pull_merge",
		Description: "Merge a pull request: by a merge commit, rebase, rebase then merge, squash or fast-forward only, as the repository allows; or mark it merged by hand. With when_checks_pass it merges once its required checks pass. It is refused if its branch moved since it was read. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		issueArg
		confirmArg

		Style          string `json:"style,omitempty"            jsonschema:"merge, rebase, rebase-merge, squash, fast-forward-only, or manually-merged for one merged outside Forgejo; the repository's own default unless given"`
		Title          string `json:"title,omitempty"            jsonschema:"the merge or squash commit's title"`
		Message        string `json:"message,omitempty"          jsonschema:"the merge or squash commit's message"`
		DeleteBranch   *bool  `json:"delete_branch,omitempty"    jsonschema:"delete its branch afterwards; the repository's own setting unless given"`
		WhenChecksPass bool   `json:"when_checks_pass,omitempty" jsonschema:"merge it once its required checks pass, rather than now"`
		Head           string `json:"head_sha,omitempty"         jsonschema:"the commit its branch has to be at, as pull_get gave it; read now unless given"`
		Commit         string `json:"commit,omitempty"           jsonschema:"for manually-merged, the commit it was merged as"`
		Force          bool   `json:"force,omitempty"            jsonschema:"merge though its branch protection says no, which only an administrator may"`
	},
	) (*mcp.CallToolResult, pullChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, pullChangeOut{}, err
		}
		number, err := number(in.Number, "number")
		if err != nil {
			return nil, pullChangeOut{}, err
		}
		if _, err := r.fj.RepoPullRequestIsMerged(ctx, repo.Owner, repo.Name, number); err == nil {
			out := pullChangeOut{Changes: []string{}, Note: fmt.Sprintf("nothing to do: #%d is merged already", number)}
			r.readBackPull(ctx, repo, number, &out)

			return nil, out, nil
		} else if !client.IsNotFound(err) {
			return nil, pullChangeOut{}, fmt.Errorf("whether #%d of %s is merged could not be read: %w", number, repo, refusal(err))
		}
		now, err := r.pullGet(ctx, repo, number)
		if err != nil {
			return nil, pullChangeOut{}, err
		}
		was := pullDetailOf(now)
		if was.State == "closed" {
			return nil, pullChangeOut{}, fmt.Errorf("#%d is closed: reopen it with pull_edit first", number)
		}
		held, err := r.repoGet(ctx, repo)
		if err != nil {
			return nil, pullChangeOut{}, err
		}
		style := cmp.Or(strings.ToLower(strings.TrimSpace(in.Style)), held.DefaultMergeStyle, "merge")
		if !slices.Contains(mergeStyles, style) {
			return nil, pullChangeOut{}, fmt.Errorf("style is %q: it is %s", in.Style, strings.Join(mergeStyles, ", "))
		}
		// Forgejo refuses a style the repository has switched off only when asked to merge, so a dry run would say it would do what it cannot. Whether
		// one may be marked merged by hand is a setting Forgejo does not read back, so that is left to it.
		if allowed := repoDetailOf(held).MergeStyles; style != "manually-merged" && !slices.Contains(allowed, style) {
			return nil, pullChangeOut{}, fmt.Errorf("%s does not allow merging by %s: it allows %s, which repo_edit changes", repo, style, strings.Join(allowed, ", "))
		}
		if style == "manually-merged" && strings.TrimSpace(in.Commit) == "" {
			return nil, pullChangeOut{}, errors.New("commit is required for manually-merged: the commit it was merged as")
		}
		head := cmp.Or(strings.TrimSpace(in.Head), was.HeadSHA)
		said := fmt.Sprintf("merge #%d, %q, from %s into %s by %s", number, was.Title, was.Head, was.Base, style)
		if style == "manually-merged" {
			said = fmt.Sprintf("mark #%d merged by hand as %s", number, short(in.Commit))
		}
		if in.WhenChecksPass {
			said += " once its required checks pass"
		}
		out := pullChangeOut{Pull: &was, Changes: []string{}, DryRun: !in.Confirm}
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"
			if !was.Mergeable && style != "manually-merged" {
				out.Note += "; Forgejo says it cannot be merged without a conflict now"
			}

			return nil, out, nil
		}
		body := forgejo.MergePullRequestOption{
			Do: style, MergeTitleField: strings.TrimSpace(in.Title), MergeMessageField: strings.TrimSpace(in.Message), DeleteBranchAfterMerge: in.DeleteBranch,
			MergeWhenChecksSucceed: new(in.WhenChecksPass), HeadCommitId: head, MergeCommitID: strings.TrimSpace(in.Commit), ForceMerge: new(in.Force),
		}
		// Forgejo answers "try again later" while it is still checking whether a pull request can be merged, as it does for a moment after a push
		for attempt := 1; ; attempt++ {
			_, err = r.fj.RepoMergePullRequest(ctx, repo.Owner, repo.Name, number, body)
			if err == nil || attempt == mergeTries || client.StatusCode(err) != http.StatusMethodNotAllowed || !saysTryLater(err) {
				break
			}
			select {
			case <-ctx.Done():
				return nil, out, ctx.Err()
			case <-time.After(time.Second):
			}
		}
		switch {
		case client.IsConflict(err) && strings.Contains(strings.Join(client.Messages(err), " "), "head out of date"):
			return nil, out, fmt.Errorf("#%d was not merged: its branch has moved on from %s since it was read. Read it again with pull_get and decide again", number, short(head))
		case client.StatusCode(err) == http.StatusMethodNotAllowed && saysTryLater(err):
			return nil, out, fmt.Errorf("#%d was not merged: Forgejo is still checking whether it can be, as it does for a while after a push. Try again in a moment", number)
		case err != nil:
			return nil, out, fmt.Errorf("#%d of %s was not merged: %w", number, repo, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))
		r.readBackPull(ctx, repo, number, &out)
		if in.WhenChecksPass && out.Pull != nil && !out.Pull.Merged {
			out.Note = "it merges once its required checks pass; pull_automerge_cancel stops that"
		}

		return nil, out, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "pull_automerge_cancel",
		Description: "Stop a pull request merging by itself once its checks pass, as pull_merge with when_checks_pass set it to.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		issueArg
		dryRunArg
	},
	) (*mcp.CallToolResult, pullChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, pullChangeOut{}, err
		}
		number, err := number(in.Number, "number")
		if err != nil {
			return nil, pullChangeOut{}, err
		}
		if _, err := r.pullGet(ctx, repo, number); err != nil {
			return nil, pullChangeOut{}, err
		}
		out := pullChangeOut{Changes: []string{}, DryRun: in.DryRun}
		said := fmt.Sprintf("stop #%d merging by itself", number)
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)

			return nil, out, nil
		}
		_, err = r.fj.RepoCancelScheduledAutoMerge(ctx, repo.Owner, repo.Name, number)
		switch {
		case client.IsNotFound(err):
			out.Note = fmt.Sprintf("nothing to do: #%d was not set to merge by itself", number)
		case err != nil:
			return nil, out, fmt.Errorf("#%d of %s was not stopped merging by itself: %w", number, repo, refusal(err))
		default:
			out.Changes = append(out.Changes, past(said))
		}

		return nil, out, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "pull_update",
		Description: "Bring a pull request's branch up to date with the branch it goes into, by merging that in or by rebasing onto it.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		issueArg
		dryRunArg

		Style string `json:"style,omitempty" jsonschema:"merge (the default) or rebase"`
	},
	) (*mcp.CallToolResult, pullChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, pullChangeOut{}, err
		}
		number, err := number(in.Number, "number")
		if err != nil {
			return nil, pullChangeOut{}, err
		}
		style := cmp.Or(strings.ToLower(strings.TrimSpace(in.Style)), "merge")
		if style != "merge" && style != "rebase" {
			return nil, pullChangeOut{}, fmt.Errorf("style is %q: it is merge or rebase", in.Style)
		}
		now, err := r.pullGet(ctx, repo, number)
		if err != nil {
			return nil, pullChangeOut{}, err
		}
		was := pullDetailOf(now)
		out := pullChangeOut{Pull: &was, Changes: []string{}, DryRun: in.DryRun}
		said := fmt.Sprintf("bring %s up to date with %s by %s", was.Head, was.Base, style)
		if was.HeadRepo == "" {
			behind, err := r.ahead(ctx, repo, was.HeadSHA, was.Base)
			if err != nil {
				return nil, pullChangeOut{}, err
			}
			if behind == 0 {
				out.Note = fmt.Sprintf("nothing to do: %s has every commit of %s", was.Head, was.Base)

				return nil, out, nil
			}
			said += fmt.Sprintf(", from %s behind", several(int(behind), "commit"))
		}
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)

			return nil, out, nil
		}
		if _, err := r.fj.RepoUpdatePullRequest(ctx, repo.Owner, repo.Name, number, forgejo.RepoUpdatePullRequestOptions{Style: style}); err != nil {
			return nil, out, fmt.Errorf("the branch of #%d of %s was not brought up to date: %w", number, repo, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))
		r.readBackPull(ctx, repo, number, &out)

		return nil, out, nil
	})

	type pullCommitsOut struct {
		Commits []commitRow `json:"commits"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "pull_commits",
		Description: "List the commits a pull request brings in, oldest first.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		issueArg
		pageArg
	},
	) (*mcp.CallToolResult, pullCommitsOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, pullCommitsOut{}, err
		}
		number, err := number(in.Number, "number")
		if err != nil {
			return nil, pullCommitsOut{}, err
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.Commit, int, error) {
			got, gerr := r.fj.RepoGetPullRequestCommitsWindow(ctx, repo.Owner, repo.Name, number, offset, limit, forgejo.RepoGetPullRequestCommitsOptions{Verification: new(false), Files: new(false)})

			return got.Items, got.Total, gerr
		})
		if err != nil {
			return nil, pullCommitsOut{}, fmt.Errorf("the commits of #%d of %s could not be listed: %w", number, repo, refusal(err))
		}

		return nil, pullCommitsOut{Commits: commitRowsOf(rows), pageOut: page}, nil
	})

	type changedRow struct {
		Path      string `json:"path"`
		Status    string `json:"status"         jsonschema:"added, modified, deleted or renamed"`
		From      string `json:"from,omitempty" jsonschema:"where a renamed file was"`
		Additions int64  `json:"additions"`
		Deletions int64  `json:"deletions"`
	}
	type pullFilesOut struct {
		Files []changedRow `json:"files"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "pull_files",
		Description: "List the files a pull request changes, each with how many lines it adds and takes away.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		issueArg

		Whitespace string `json:"whitespace,omitempty" jsonschema:"show-all (the default), ignore-all, ignore-change or ignore-eol: which changes to spaces to count"`
		pageArg
	},
	) (*mcp.CallToolResult, pullFilesOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, pullFilesOut{}, err
		}
		number, err := number(in.Number, "number")
		if err != nil {
			return nil, pullFilesOut{}, err
		}
		space := strings.ToLower(strings.TrimSpace(in.Whitespace))
		if space != "" && !slices.Contains([]string{"show-all", "ignore-all", "ignore-change", "ignore-eol"}, space) {
			return nil, pullFilesOut{}, fmt.Errorf("whitespace is %q: it is show-all, ignore-all, ignore-change or ignore-eol", in.Whitespace)
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.ChangedFile, int, error) {
			got, gerr := r.fj.RepoGetPullRequestFilesWindow(ctx, repo.Owner, repo.Name, number, offset, limit, forgejo.RepoGetPullRequestFilesOptions{Whitespace: space})

			return got.Items, got.Total, gerr
		})
		if err != nil {
			return nil, pullFilesOut{}, fmt.Errorf("the files of #%d of %s could not be listed: %w", number, repo, refusal(err))
		}
		out := pullFilesOut{Files: make([]changedRow, 0, len(rows)), pageOut: page}
		for _, f := range rows {
			out.Files = append(out.Files, changedRow{Path: f.Filename, Status: f.Status, From: f.PreviousFilename, Additions: f.Additions, Deletions: f.Deletions})
		}

		return nil, out, nil
	})

	type pullDiffOut struct {
		Number    int64  `json:"number"`
		Kind      string `json:"kind"                jsonschema:"diff, or patch, which is each commit as a mail"`
		Diff      string `json:"diff"`
		Truncated bool   `json:"truncated,omitempty" jsonschema:"there was more than one answer holds; pull_files lists every file it changes"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "pull_diff",
		Description: "Read a pull request's changes as one diff, or as a patch: each commit as a mail, which git am applies. A very large one is cut short and said to be.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		issueArg

		Patch  bool `json:"patch,omitempty"  jsonschema:"answer a patch rather than a diff"`
		Binary bool `json:"binary,omitempty" jsonschema:"include the changes to files that are not text"`
	},
	) (*mcp.CallToolResult, pullDiffOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, pullDiffOut{}, err
		}
		number, err := number(in.Number, "number")
		if err != nil {
			return nil, pullDiffOut{}, err
		}
		out := pullDiffOut{Number: number, Kind: "diff"}
		if in.Patch {
			out.Kind = "patch"
		}
		got, err := r.fj.RepoDownloadPullDiffOrPatch(ctx, repo.Owner, repo.Name, number, out.Kind, forgejo.RepoDownloadPullDiffOrPatchOptions{Binary: new(in.Binary)})
		if err != nil {
			return nil, out, fmt.Errorf("the %s of #%d of %s could not be read: %w", out.Kind, number, repo, refusal(err))
		}
		body, _ := got.Reader()
		if out.Diff, out.Truncated, err = readStart(body, diffMost); err != nil {
			return nil, out, fmt.Errorf("the %s of #%d was cut off: %w", out.Kind, number, err)
		}

		return nil, out, nil
	})

	type reviewersOut struct {
		Users []userRow `json:"users"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "pull_reviewers",
		Description: "List the users a repository's pull requests can ask to review them.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in repoArg) (*mcp.CallToolResult, reviewersOut, error) {
		repo, err := r.repoOf(ctx, in)
		if err != nil {
			return nil, reviewersOut{}, err
		}
		got, err := r.fj.RepoGetReviewers(ctx, repo.Owner, repo.Name)
		if err != nil {
			return nil, reviewersOut{}, fmt.Errorf("who can review in %s could not be listed: %w", repo, refusal(err))
		}

		return nil, reviewersOut{Users: userRowsOf(got.Answer)}, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "pull_review_request",
		Description: "Ask users or teams to review a pull request, or with withdraw take the asking back. It is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		issueArg
		dryRunArg

		Users    []string `json:"users,omitempty"    jsonschema:"the users to ask"`
		Teams    []string `json:"teams,omitempty"    jsonschema:"the teams to ask"`
		Withdraw bool     `json:"withdraw,omitempty" jsonschema:"take the asking back rather than ask"`
	},
	) (*mcp.CallToolResult, pullChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, pullChangeOut{}, err
		}
		number, err := number(in.Number, "number")
		if err != nil {
			return nil, pullChangeOut{}, err
		}
		if len(in.Users)+len(in.Teams) == 0 {
			return nil, pullChangeOut{}, errors.New("users or teams is required: who to ask")
		}
		now, err := r.pullGet(ctx, repo, number)
		if err != nil {
			return nil, pullChangeOut{}, err
		}
		was := pullDetailOf(now)
		asked := func(who string) bool {
			return slices.ContainsFunc(was.Reviewers, func(r string) bool { return strings.EqualFold(r, who) })
		}
		c := &changes{dryRun: in.DryRun}
		body := forgejo.PullReviewRequestOptions{}
		for _, u := range in.Users {
			if u = strings.TrimSpace(u); u != "" && asked(u) == in.Withdraw {
				body.Reviewers = append(body.Reviewers, u)
			}
		}
		for _, t := range in.Teams {
			if t = strings.TrimSpace(t); t != "" && asked("team "+t) == in.Withdraw {
				body.TeamReviewers = append(body.TeamReviewers, t)
			}
		}
		who := slices.Concat(body.Reviewers, body.TeamReviewers)
		if len(who) > 0 {
			if in.Withdraw {
				c.line("stop asking %s to review #%d", strings.Join(who, ", "), number)
			} else {
				c.line("ask %s to review #%d", strings.Join(who, ", "), number)
			}
		}
		out := pullChangeOut{Pull: &was, Changes: c.list(), DryRun: in.DryRun}
		if !c.any() {
			out.Note = "nothing to do: it is that way already"

			return nil, out, nil
		}
		if in.DryRun {
			return nil, out, nil
		}
		if in.Withdraw {
			_, err = r.fj.RepoDeletePullReviewRequests(ctx, repo.Owner, repo.Name, number, body)
		} else {
			_, err = r.fj.RepoCreatePullReviewRequests(ctx, repo.Owner, repo.Name, number, body)
		}
		if err != nil {
			return nil, pullChangeOut{Changes: []string{}}, fmt.Errorf("the reviewers of #%d of %s were not changed: %w", number, repo, refusal(err))
		}
		r.readBackPull(ctx, repo, number, &out)

		return nil, out, nil
	})
}
