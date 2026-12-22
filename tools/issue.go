package tools

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/pandorest/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// issueArg names an issue in a repository by its number; a pull request's number names the pull request, which is an issue too.
type issueArg struct {
	repoArg

	Number int64 `json:"number" jsonschema:"the issue's number, as #12 shows it; a pull request's works too"`
}

// issueRow is one issue or pull request in a list.
type issueRow struct {
	Number    int64    `json:"number"`
	Title     string   `json:"title"`
	State     string   `json:"state"               jsonschema:"open or closed"`
	Pull      bool     `json:"pull,omitempty"      jsonschema:"it is a pull request"`
	Repo      string   `json:"repo,omitempty"      jsonschema:"the repository it is in"`
	Author    string   `json:"author,omitempty"`
	Assignees []string `json:"assignees,omitempty"`
	Labels    []string `json:"labels,omitempty"`
	Milestone string   `json:"milestone,omitempty"`
	Comments  int64    `json:"comments,omitempty"`
	Due       string   `json:"due,omitempty"`
	Updated   string   `json:"updated,omitempty"`
}

func issueRowOf(i *forgejo.Issue) issueRow {
	row := issueRow{Number: i.Number, Title: i.Title, State: i.State, Pull: i.PullRequest != nil, Comments: i.Comments, Due: day(i.DueDate), Updated: when(i.UpdatedAt)}
	if i.Repository != nil {
		row.Repo = i.Repository.FullName
	}
	row.Author = i.OriginalAuthor
	if i.User != nil && i.OriginalAuthor == "" {
		row.Author = i.User.Login
	}
	for _, a := range i.Assignees {
		row.Assignees = append(row.Assignees, a.Login)
	}
	for _, l := range i.Labels {
		row.Labels = append(row.Labels, l.Name)
	}
	if i.Milestone != nil {
		row.Milestone = i.Milestone.Title
	}

	return row
}

func issueRowsOf(all []forgejo.Issue) []issueRow {
	rows := make([]issueRow, 0, len(all))
	for i := range all {
		rows = append(rows, issueRowOf(&all[i]))
	}

	return rows
}

// issueDetail is one issue in full.
type issueDetail struct {
	issueRow

	Body     string   `json:"body"`
	Created  string   `json:"created"`
	Closed   string   `json:"closed,omitempty"   jsonschema:"when it was closed"`
	Locked   bool     `json:"locked,omitempty"   jsonschema:"only those who can write to the repository may comment"`
	Pinned   bool     `json:"pinned,omitempty"   jsonschema:"pinned to the top of the repository's issues"`
	Ref      string   `json:"ref,omitempty"      jsonschema:"the branch or tag it is about"`
	Merged   bool     `json:"merged,omitempty"   jsonschema:"a pull request that was merged"`
	Draft    bool     `json:"draft,omitempty"    jsonschema:"a pull request marked as not ready"`
	Files    []string `json:"files,omitempty"    jsonschema:"the files attached to it, by name"`
	Migrated bool     `json:"migrated,omitempty" jsonschema:"brought from another forge; author is who wrote it there"`
	URL      string   `json:"url"`
}

func issueDetailOf(i *forgejo.Issue) issueDetail {
	out := issueDetail{
		issueRow: issueRowOf(i), Body: i.Body, Created: when(i.CreatedAt), Closed: when(i.ClosedAt), Locked: i.IsLocked, Pinned: i.PinOrder > 0, Ref: i.Ref, Migrated: i.OriginalAuthor != "", URL: i.HtmlUrl,
	}
	if p := i.PullRequest; p != nil {
		out.Merged, out.Draft = p.Merged, p.Draft
	}
	for _, a := range i.Assets {
		out.Files = append(out.Files, a.Name)
	}

	return out
}

// issueGet reads one issue, and says plainly when there is none by that number.
func (r *registry) issueGet(ctx context.Context, repo repoRef, number int64) (*forgejo.Issue, error) {
	got, err := r.fj.IssueGetIssue(ctx, repo.Owner, repo.Name, number)
	switch {
	case client.IsNotFound(err):
		return nil, fmt.Errorf("%s has no issue or pull request #%d", repo, number)
	case err != nil:
		return nil, fmt.Errorf("#%d of %s could not be read: %w", number, repo, refusal(err))
	}

	return got.Answer, nil
}

// issueSorts is each order an issue list takes, by the word Forgejo takes it as.
var issueSorts = map[string]string{
	"": "", "newest": "latest", "oldest": "oldest", "updated": "recentupdate", "least_updated": "leastupdate", "most_comments": "mostcomment", "least_comments": "leastcomment",
	"due_soonest": "nearduedate", "due_latest": "farduedate", "relevance": "relevance",
}

// issueFilter is what every issue list takes to narrow it.
type issueFilter struct {
	State      string   `json:"state,omitempty"      jsonschema:"open (the default), closed or all"`
	Kind       string   `json:"kind,omitempty"       jsonschema:"issues (the default), pulls, or both"`
	Search     string   `json:"search,omitempty"     jsonschema:"only those with this in their title or text"`
	Labels     []string `json:"labels,omitempty"     jsonschema:"only those with any of these labels, by name"`
	Milestones []string `json:"milestones,omitempty" jsonschema:"only those in any of these milestones, by title"`
	Since      string   `json:"since,omitempty"      jsonschema:"only those changed since this time, as 2026-10-09 or 2026-10-09T14:00:00Z"`
	Before     string   `json:"before,omitempty"     jsonschema:"only those last changed before this time"`
	Sort       string   `json:"sort,omitempty"       jsonschema:"newest (the default), oldest, updated, least_updated, most_comments, least_comments, due_soonest, due_latest or relevance, which needs search"`
}

// issueArgs is the filter as Forgejo takes it.
type issueArgs struct {
	state, kind, sort string
	since, before     forgejo.Time
}

// args is the filter as Forgejo takes it.
func (f issueFilter) args() (issueArgs, error) {
	var a issueArgs
	var err error
	if a.state, err = stateArg(f.State); err != nil {
		return a, err
	}
	switch k := strings.ToLower(strings.TrimSpace(f.Kind)); k {
	case "", "issues":
		a.kind = "issues"
	case "pulls":
		a.kind = "pulls"
	case "both", "all":
	default:
		return a, fmt.Errorf("kind is %q: it is issues, pulls or both", f.Kind)
	}
	var ok bool
	if a.sort, ok = issueSorts[strings.ToLower(strings.TrimSpace(f.Sort))]; !ok {
		return a, fmt.Errorf("sort is %q: it is newest, oldest, updated, least_updated, most_comments, least_comments, due_soonest, due_latest or relevance", f.Sort)
	}
	if a.since, err = moment(f.Since, "since"); err != nil {
		return a, err
	}
	a.before, err = moment(f.Before, "before")

	return a, err
}

// joined is names as Forgejo takes a list of them in one argument.
func joined(names []string) string {
	var kept []string
	for _, n := range names {
		if n = strings.TrimSpace(n); n != "" {
			kept = append(kept, n)
		}
	}

	return strings.Join(kept, ",")
}

// issueChangeOut is what a tool that makes or changes an issue answers.
type issueChangeOut struct {
	Issue   *issueDetail `json:"issue,omitempty"   jsonschema:"the issue as Forgejo has it now, read back"`
	Changes []string     `json:"changes"`
	DryRun  bool         `json:"dry_run,omitempty"`
	Note    string       `json:"note,omitempty"`
}

// readBackIssue puts the issue as Forgejo has it now in an answer, or says it could not be read.
func (r *registry) readBackIssue(ctx context.Context, repo repoRef, number int64, out *issueChangeOut) {
	got, err := r.issueGet(ctx, repo, number)
	if err != nil {
		out.Note = "it was done, and could not be read back: " + err.Error()

		return
	}
	detail := issueDetailOf(got)
	out.Issue = &detail
}

//nolint:gocyclo,maintidx // six tools registered in one function, each a handler of its own: the count is theirs added up
func registerIssueTools(r *registry) {
	type issueListOut struct {
		Issues []issueRow `json:"issues"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "issue_list",
		Description: "List a repository's issues, or its pull requests, newest first: open, closed or all; by labels, milestones, words in them, who opened them, who they are assigned to and who they mention.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		issueFilter

		Author   string `json:"author,omitempty"   jsonschema:"only those opened by this user"`
		Assignee string `json:"assignee,omitempty" jsonschema:"only those assigned to this user"`
		Mentions string `json:"mentions,omitempty" jsonschema:"only those that mention this user"`
		pageArg
	},
	) (*mcp.CallToolResult, issueListOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, issueListOut{}, err
		}
		filter, err := in.args()
		if err != nil {
			return nil, issueListOut{}, err
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.Issue, int, error) {
			got, gerr := r.fj.IssueListIssuesWindow(ctx, repo.Owner, repo.Name, offset, limit, forgejo.IssueListIssuesOptions{
				State: filter.state, Type: filter.kind, Sort: filter.sort, Q: strings.TrimSpace(in.Search), Labels: joined(in.Labels), Milestones: joined(in.Milestones), Since: filter.since, Before: filter.before,
				CreatedBy: strings.TrimSpace(in.Author), AssignedBy: strings.TrimSpace(in.Assignee), MentionedBy: strings.TrimSpace(in.Mentions),
			})

			return got.Items, got.Total, gerr
		})
		if err != nil {
			return nil, issueListOut{}, fmt.Errorf("the issues of %s could not be listed: %w", repo, refusal(err))
		}
		out := issueListOut{Issues: issueRowsOf(rows), pageOut: page}
		for i := range out.Issues {
			out.Issues[i].Repo = ""
		}

		return nil, out, nil
	})

	add(r, readTool, &mcp.Tool{
		Name:        "issue_search",
		Description: "Search issues, or pull requests, across every repository the token's user can see: the ones assigned to them, opened by them, mentioning them, or asking for or having their review; or in one owner's repositories or one team's.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		issueFilter

		Assigned        bool   `json:"assigned,omitempty"         jsonschema:"only those assigned to the token's user"`
		Created         bool   `json:"created,omitempty"          jsonschema:"only those the token's user opened"`
		Mentioned       bool   `json:"mentioned,omitempty"        jsonschema:"only those that mention the token's user"`
		ReviewRequested bool   `json:"review_requested,omitempty" jsonschema:"only pull requests asking for the token's user's review"`
		Reviewed        bool   `json:"reviewed,omitempty"         jsonschema:"only pull requests the token's user has reviewed"`
		Owner           string `json:"owner,omitempty"            jsonschema:"only in this user's or organization's repositories"`
		Team            string `json:"team,omitempty"             jsonschema:"only in this team's repositories; needs owner, the team's organization"`
		pageArg
	},
	) (*mcp.CallToolResult, issueListOut, error) {
		filter, err := in.args()
		if err != nil {
			return nil, issueListOut{}, err
		}
		if strings.TrimSpace(in.Team) != "" && strings.TrimSpace(in.Owner) == "" {
			return nil, issueListOut{}, errors.New("team needs owner: the organization the team is in")
		}
		if (in.ReviewRequested || in.Reviewed) && strings.TrimSpace(in.Kind) == "" {
			filter.kind = "pulls"
		}
		yes := func(b bool) *bool {
			if b {
				return new(true)
			}

			return nil
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.Issue, int, error) {
			got, gerr := r.fj.IssueSearchIssuesWindow(ctx, offset, limit, forgejo.IssueSearchIssuesOptions{
				State: filter.state, Type: filter.kind, Sort: filter.sort, Q: strings.TrimSpace(in.Search), Labels: joined(in.Labels), Milestones: joined(in.Milestones), Since: filter.since, Before: filter.before,
				Assigned: yes(in.Assigned), Created: yes(in.Created), Mentioned: yes(in.Mentioned), ReviewRequested: yes(in.ReviewRequested), Reviewed: yes(in.Reviewed),
				Owner: strings.TrimSpace(in.Owner), Team: strings.TrimSpace(in.Team),
			})

			return got.Items, got.Total, gerr
		})
		if err != nil {
			return nil, issueListOut{}, fmt.Errorf("the issues could not be searched: %w", refusal(err))
		}

		return nil, issueListOut{Issues: issueRowsOf(rows), pageOut: page}, nil
	})

	add(r, readTool, &mcp.Tool{
		Name:        "issue_get",
		Description: "Read one issue or pull request by its number: its text, who opened it, its labels, assignees, milestone and due date, whether it is closed, locked or pinned, and the files attached to it. issue_comments reads what was said on it.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in issueArg) (*mcp.CallToolResult, issueDetail, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, issueDetail{}, err
		}
		number, err := number(in.Number, "number")
		if err != nil {
			return nil, issueDetail{}, err
		}
		got, err := r.issueGet(ctx, repo, number)
		if err != nil {
			return nil, issueDetail{}, err
		}
		out := issueDetailOf(got)
		out.Repo = ""

		return nil, out, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "issue_create",
		Description: "Open an issue in a repository, as the token's user: its title and text, and if given its labels, assignees, milestone, due date and the branch or tag it is about. It is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		dryRunArg

		Title     string   `json:"title"`
		Body      string   `json:"body,omitempty"      jsonschema:"its text, in Markdown"`
		Labels    []string `json:"labels,omitempty"    jsonschema:"its labels, by name: the repository's own or its organization's"`
		Assignees []string `json:"assignees,omitempty" jsonschema:"the users to assign it to, who have to be able to write to the repository"`
		Milestone any      `json:"milestone,omitempty" jsonschema:"the milestone to put it in, by its title or number"`
		Due       string   `json:"due,omitempty"       jsonschema:"when it is due, as 2026-10-09"`
		Ref       string   `json:"ref,omitempty"       jsonschema:"the branch or tag it is about"`
		Closed    bool     `json:"closed,omitempty"    jsonschema:"open it closed, as for a record of something done"`
	},
	) (*mcp.CallToolResult, issueChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, issueChangeOut{}, err
		}
		title, err := required(in.Title, "title", "the issue's title")
		if err != nil {
			return nil, issueChangeOut{}, err
		}
		due, err := moment(in.Due, "due")
		if err != nil {
			return nil, issueChangeOut{}, err
		}
		labels, err := r.labelIDs(ctx, repo, in.Labels)
		if err != nil {
			return nil, issueChangeOut{}, err
		}
		var milestone int64
		if in.Milestone != nil {
			m, gerr := r.milestoneFind(ctx, repo, in.Milestone)
			if gerr != nil {
				return nil, issueChangeOut{}, gerr
			}
			milestone = m.Id
		}
		out := issueChangeOut{Changes: []string{}, DryRun: in.DryRun}
		said := fmt.Sprintf("open the issue %q in %s", title, repo)
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)

			return nil, out, nil
		}
		got, err := r.fj.IssueCreateIssue(ctx, repo.Owner, repo.Name, forgejo.CreateIssueOption{
			Title: title, Body: in.Body, Labels: labels, Assignees: in.Assignees, Milestone: milestone, DueDate: due, Ref: strings.TrimSpace(in.Ref), Closed: new(in.Closed),
		})
		if err != nil {
			return nil, out, fmt.Errorf("the issue was not opened in %s: %w", repo, refusal(err))
		}
		out.Changes = append(out.Changes, fmt.Sprintf("opened #%d, %q, in %s", got.Answer.Number, title, repo))
		r.readBackIssue(ctx, repo, got.Answer.Number, &out)

		return nil, out, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "issue_edit",
		Description: "Change an issue or pull request: its title, text, assignees, milestone, due date and the branch or tag it is about, or close or reopen it. Only what is given changes. issue_labels sets its labels. It is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		issueArg
		dryRunArg

		Title     *string   `json:"title,omitempty"`
		Body      *string   `json:"body,omitempty"      jsonschema:"its whole text, in Markdown; empty clears it"`
		Closed    *bool     `json:"closed,omitempty"    jsonschema:"true closes it, false reopens it"`
		Assignees *[]string `json:"assignees,omitempty" jsonschema:"everyone it is to be assigned to, in place of who it is now; empty unassigns it"`
		Milestone any       `json:"milestone,omitempty" jsonschema:"the milestone to put it in, by its title or number; empty or 0 takes it out of its milestone"`
		Due       *string   `json:"due,omitempty"       jsonschema:"when it is due, as 2026-10-09; empty clears it"`
		Ref       *string   `json:"ref,omitempty"       jsonschema:"the branch or tag it is about; empty clears it"`
	},
	) (*mcp.CallToolResult, issueChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, issueChangeOut{}, err
		}
		number, err := number(in.Number, "number")
		if err != nil {
			return nil, issueChangeOut{}, err
		}
		now, err := r.issueGet(ctx, repo, number)
		if err != nil {
			return nil, issueChangeOut{}, err
		}
		was := issueDetailOf(now)
		c := &changes{dryRun: in.DryRun}
		body, edit := forgejo.EditIssueOption{}, false
		if in.Title != nil && strings.TrimSpace(*in.Title) == "" {
			return nil, issueChangeOut{}, errors.New("title is empty: an issue has to have one")
		}
		if c.text("the title", was.Title, in.Title) {
			body.Title, edit = new(strings.TrimSpace(*in.Title)), true
		}
		if in.Body != nil && strings.TrimSpace(*in.Body) != strings.TrimSpace(was.Body) {
			switch {
			case strings.TrimSpace(*in.Body) == "":
				c.line("clear the text")
			case strings.TrimSpace(was.Body) == "":
				c.line("set the text")
			default:
				c.line("change the text")
			}
			body.Body, edit = in.Body, true
		}
		if c.choice(was.State == "closed", in.Closed, "close it", "reopen it") {
			body.State, edit = new("open"), true
			if *in.Closed {
				body.State = new("closed")
			}
		}
		if in.Assignees != nil && c.listed("the assignees", was.Assignees, *in.Assignees) {
			body.Assignees, edit = append([]string{}, *in.Assignees...), true
		}
		if in.Milestone != nil {
			text, err := named(in.Milestone, "milestone")
			if err != nil {
				return nil, issueChangeOut{}, err
			}
			want, id := "", int64(0)
			if text != "" && text != "0" {
				m, err := r.milestoneFind(ctx, repo, text)
				if err != nil {
					return nil, issueChangeOut{}, err
				}
				want, id = m.Title, m.Id
			}
			switch {
			case want == was.Milestone:
			case want == "":
				c.line("take it out of the milestone %s", was.Milestone)
			case was.Milestone == "":
				c.line("put it in the milestone %s", want)
			default:
				c.line("move it from the milestone %s to %s", was.Milestone, want)
			}
			if want != was.Milestone {
				body.Milestone, edit = &id, true
			}
		}
		if c.text("the branch or tag it is about", was.Ref, in.Ref) {
			body.Ref, edit = new(strings.TrimSpace(*in.Ref)), true
		}
		var due *forgejo.Time
		if in.Due != nil {
			t, err := moment(*in.Due, "due")
			if err != nil {
				return nil, issueChangeOut{}, err
			}
			if want := day(t); c.text("the due date", was.Due, &want) {
				due = &t
			}
		}
		out := issueChangeOut{Issue: &was, Changes: c.list(), DryRun: in.DryRun}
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
		if edit {
			if _, err := r.fj.IssueEditIssue(ctx, repo.Owner, repo.Name, number, body); err != nil {
				return nil, issueChangeOut{Changes: []string{}}, fmt.Errorf("#%d of %s was not changed: %w", number, repo, refusal(err))
			}
		}
		if due != nil {
			if _, err := r.fj.IssueEditIssueDeadline(ctx, repo.Owner, repo.Name, number, forgejo.EditDeadlineOption{DueDate: *due}); err != nil {
				out.Note = "the rest was done, and the due date was not changed: " + refusal(err).Error()
			}
		}
		note := out.Note
		r.readBackIssue(ctx, repo, number, &out)
		out.Note = cmp.Or(note, out.Note)

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "issue_delete",
		Description: "Delete an issue or pull request for good, with everything said on it. Only the repository's owner or an administrator can. Closing it with issue_edit keeps it. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		issueArg
		confirmArg
	},
	) (*mcp.CallToolResult, issueChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, issueChangeOut{}, err
		}
		number, err := number(in.Number, "number")
		if err != nil {
			return nil, issueChangeOut{}, err
		}
		now, err := r.issueGet(ctx, repo, number)
		if err != nil {
			return nil, issueChangeOut{}, err
		}
		was := issueDetailOf(now)
		out := issueChangeOut{Issue: &was, Changes: []string{}, DryRun: !in.Confirm}
		said := fmt.Sprintf("delete #%d, %q, with its %s", number, now.Title, several(int(now.Comments), "comment"))
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.IssueDelete(ctx, repo.Owner, repo.Name, number); err != nil {
			return nil, out, fmt.Errorf("#%d of %s was not deleted: %w", number, repo, refusal(err))
		}
		out.Changes, out.Issue = append(out.Changes, past(said)), nil

		return nil, out, nil
	})
}
