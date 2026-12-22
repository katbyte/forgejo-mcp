package tools

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// issueRef is an issue named from another: by its number in the same repository, or as owner/name#12 in another.
type issueRef struct {
	repo   repoRef
	number int64
}

func (i issueRef) String() string { return fmt.Sprintf("%s#%d", i.repo, i.number) }

// issueRefOf reads an issue named from one in repo: 12, "#12", or "owner/name#12".
func issueRefOf(repo repoRef, given any) (issueRef, error) {
	text, err := named(given, "issue")
	if err != nil {
		return issueRef{}, err
	}
	where, num, found := strings.Cut(text, "#")
	if !found {
		where, num = "", text
	}
	n, err := strconv.ParseInt(strings.TrimSpace(num), 10, 64)
	if err != nil || n <= 0 {
		return issueRef{}, fmt.Errorf("%q is no issue: give its number, or owner/name#12 for one in another repository", text)
	}
	if where = strings.TrimSpace(where); where == "" {
		return issueRef{repo: repo, number: n}, nil
	}
	owner, name, ok := strings.Cut(where, "/")
	if !ok || owner == "" || name == "" {
		return issueRef{}, fmt.Errorf("%q is no issue: another repository's is owner/name#12", text)
	}

	return issueRef{repo: repoRef{Owner: owner, Name: name}, number: n}, nil
}

// issueRefsOf is issues as issueRef reads them, from one in repo.
func issueRefsOf(repo repoRef, given []any) ([]issueRef, error) {
	out := make([]issueRef, 0, len(given))
	for _, g := range given {
		ref, err := issueRefOf(repo, g)
		if err != nil {
			return nil, err
		}
		out = append(out, ref)
	}

	return out, nil
}

// linkedRow is an issue another is linked to.
type linkedRow struct {
	Issue string `json:"issue" jsonschema:"owner/name#12"`
	Title string `json:"title"`
	State string `json:"state"`
}

func linkedRowsOf(all []forgejo.Issue) []linkedRow {
	rows := make([]linkedRow, 0, len(all))
	for _, i := range all {
		where := ""
		if i.Repository != nil {
			where = i.Repository.FullName
		}
		rows = append(rows, linkedRow{Issue: fmt.Sprintf("%s#%d", where, i.Number), Title: i.Title, State: i.State})
	}

	return rows
}

//nolint:gocyclo,maintidx // a dozen tools registered in one function, each a handler of its own: the count is theirs added up
func registerIssueMoreTools(r *registry) {
	type labelsOut struct {
		Labels  []string `json:"labels"            jsonschema:"its labels now, read back"`
		Changes []string `json:"changes"`
		DryRun  bool     `json:"dry_run,omitempty"`
		Note    string   `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "issue_labels",
		Description: "Set the labels of an issue or pull request: all at once in place of the ones it has, or add some and take some off. An exclusive label takes off the other of its scope. They are read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		issueArg
		dryRunArg

		Labels *[]string `json:"labels,omitempty" jsonschema:"every label it is to have, by name, in place of the ones it has; empty takes them all off"`
		Add    []string  `json:"add,omitempty"    jsonschema:"labels to give it, by name"`
		Remove []string  `json:"remove,omitempty" jsonschema:"labels to take off it, by name"`
	},
	) (*mcp.CallToolResult, labelsOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, labelsOut{}, err
		}
		number, err := number(in.Number, "number")
		if err != nil {
			return nil, labelsOut{}, err
		}
		if in.Labels != nil && (len(in.Add) > 0 || len(in.Remove) > 0) {
			return nil, labelsOut{}, errors.New("give labels, or add and remove: not both")
		}
		if in.Labels == nil && len(in.Add) == 0 && len(in.Remove) == 0 {
			return nil, labelsOut{}, errNothingToChange
		}
		read := func() ([]string, error) {
			got, gerr := r.fj.IssueGetLabels(ctx, repo.Owner, repo.Name, number)
			if gerr != nil {
				return nil, fmt.Errorf("the labels of #%d of %s could not be read: %w", number, repo, refusal(gerr))
			}
			names := []string{}
			for _, l := range got.Answer {
				names = append(names, l.Name)
			}

			return names, nil
		}
		now, err := read()
		if err != nil {
			return nil, labelsOut{}, err
		}
		c := &changes{dryRun: in.DryRun}
		out := labelsOut{Labels: now, DryRun: in.DryRun}
		ids := func(names []string) ([]any, error) {
			got, gerr := r.labelIDs(ctx, repo, names)
			if gerr != nil {
				return nil, gerr
			}
			out := make([]any, 0, len(got))
			for _, id := range got {
				out = append(out, id)
			}

			return out, nil
		}
		has := func(name string) bool {
			return slices.ContainsFunc(now, func(n string) bool { return strings.EqualFold(n, name) })
		}
		var replace, adding []any
		var removing []string
		switch {
		case in.Labels != nil:
			if c.listed("the labels", now, *in.Labels) {
				if replace, err = ids(*in.Labels); err != nil {
					return nil, labelsOut{}, err
				}
			}
		default:
			var add []string
			for _, name := range in.Add {
				if name = strings.TrimSpace(name); name != "" && !has(name) {
					add = append(add, name)
					c.line("add the label %s", name)
				}
			}
			if adding, err = ids(add); err != nil {
				return nil, labelsOut{}, err
			}
			for _, name := range in.Remove {
				// taken off by the name it has on the issue: Forgejo refuses an organization's label by its number here
				if i := slices.IndexFunc(now, func(n string) bool { return strings.EqualFold(n, strings.TrimSpace(name)) }); i >= 0 && !slices.Contains(removing, now[i]) {
					removing = append(removing, now[i])
					c.line("take off the label %s", now[i])
				}
			}
		}
		out.Changes = c.list()
		if !c.any() {
			out.Note = "nothing to do: it has those labels already"

			return nil, out, nil
		}
		if in.DryRun {
			return nil, out, nil
		}
		switch {
		case in.Labels != nil && len(*in.Labels) == 0:
			_, err = r.fj.IssueClearLabels(ctx, repo.Owner, repo.Name, number, forgejo.DeleteLabelsOption{})
		case in.Labels != nil:
			_, err = r.fj.IssueReplaceLabels(ctx, repo.Owner, repo.Name, number, forgejo.IssueLabelsOption{Labels: replace})
		default:
			if len(adding) > 0 {
				_, err = r.fj.IssueAddLabel(ctx, repo.Owner, repo.Name, number, forgejo.IssueLabelsOption{Labels: adding})
			}
			for _, name := range removing {
				if err != nil {
					break
				}
				_, err = r.fj.IssueRemoveLabel(ctx, repo.Owner, repo.Name, number, name, forgejo.DeleteLabelsOption{})
			}
		}
		if err != nil {
			return nil, labelsOut{Labels: now, Changes: []string{}}, fmt.Errorf("the labels of #%d of %s were not all changed: %w", number, repo, refusal(err))
		}
		if out.Labels, err = read(); err != nil {
			out.Note = "it was done, and could not be read back: " + err.Error()
		}

		return nil, out, nil
	})

	type dependenciesOut struct {
		BlockedBy []linkedRow `json:"blocked_by" jsonschema:"the issues that have to be closed before this one can be"`
		Blocks    []linkedRow `json:"blocks"     jsonschema:"the issues waiting on this one to be closed"`
	}
	readLinks := func(ctx context.Context, repo repoRef, number int64) (dependenciesOut, error) {
		by, err := everyRow(2000, r.fj.IssueListIssueDependenciesEach(ctx, repo.Owner, repo.Name, number))
		if err != nil {
			return dependenciesOut{}, fmt.Errorf("what blocks #%d of %s could not be read: %w", number, repo, refusal(err))
		}
		blocks, err := everyRow(2000, r.fj.IssueListBlocksEach(ctx, repo.Owner, repo.Name, number))
		if err != nil {
			return dependenciesOut{}, fmt.Errorf("what #%d of %s blocks could not be read: %w", number, repo, refusal(err))
		}

		return dependenciesOut{BlockedBy: linkedRowsOf(by), Blocks: linkedRowsOf(blocks)}, nil
	}
	add(r, readTool, &mcp.Tool{
		Name:        "issue_dependencies",
		Description: "Read what an issue or pull request waits on and what waits on it: the issues that have to be closed before it can be, and the ones it holds up.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in issueArg) (*mcp.CallToolResult, dependenciesOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, dependenciesOut{}, err
		}
		number, err := number(in.Number, "number")
		if err != nil {
			return nil, dependenciesOut{}, err
		}
		out, err := readLinks(ctx, repo, number)

		return nil, out, err
	})

	type dependencySetOut struct {
		dependenciesOut

		Changes []string `json:"changes"`
		DryRun  bool     `json:"dry_run,omitempty"`
		Note    string   `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "issue_dependency_set",
		Description: "Say what an issue or pull request waits on, or holds up: add or take away the issues that have to be closed before it can be, and the ones it blocks. The repository has to allow dependencies. They are read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		issueArg
		dryRunArg

		AddBlockedBy    []any `json:"add_blocked_by,omitempty"    jsonschema:"issues it is to wait on: 12, or owner/name#12 in another repository"`
		RemoveBlockedBy []any `json:"remove_blocked_by,omitempty" jsonschema:"issues it is to stop waiting on"`
		AddBlocks       []any `json:"add_blocks,omitempty"        jsonschema:"issues it is to hold up"`
		RemoveBlocks    []any `json:"remove_blocks,omitempty"     jsonschema:"issues it is to stop holding up"`
	},
	) (*mcp.CallToolResult, dependencySetOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, dependencySetOut{}, err
		}
		number, err := number(in.Number, "number")
		if err != nil {
			return nil, dependencySetOut{}, err
		}
		now, err := readLinks(ctx, repo, number)
		if err != nil {
			return nil, dependencySetOut{}, err
		}
		has := func(list []linkedRow, ref issueRef) bool {
			return slices.ContainsFunc(list, func(l linkedRow) bool { return strings.EqualFold(l.Issue, ref.String()) })
		}
		type step struct {
			ref  issueRef
			call func(context.Context, string, string, int64, forgejo.IssueMeta) error
		}
		c := &changes{dryRun: in.DryRun}
		var steps []step
		for _, group := range []struct {
			given []any
			list  []linkedRow
			want  bool
			said  string
			call  func(context.Context, string, string, int64, forgejo.IssueMeta) error
		}{
			{in.AddBlockedBy, now.BlockedBy, true, "make it wait on %s", func(ctx context.Context, o, n string, i int64, m forgejo.IssueMeta) error {
				_, gerr := r.fj.IssueCreateIssueDependencies(ctx, o, n, i, m)

				return gerr
			}},
			{in.RemoveBlockedBy, now.BlockedBy, false, "stop it waiting on %s", func(ctx context.Context, o, n string, i int64, m forgejo.IssueMeta) error {
				_, gerr := r.fj.IssueRemoveIssueDependencies(ctx, o, n, i, m)

				return gerr
			}},
			{in.AddBlocks, now.Blocks, true, "make it hold up %s", func(ctx context.Context, o, n string, i int64, m forgejo.IssueMeta) error {
				_, gerr := r.fj.IssueCreateIssueBlocking(ctx, o, n, i, m)

				return gerr
			}},
			{in.RemoveBlocks, now.Blocks, false, "stop it holding up %s", func(ctx context.Context, o, n string, i int64, m forgejo.IssueMeta) error {
				_, gerr := r.fj.IssueRemoveIssueBlocking(ctx, o, n, i, m)

				return gerr
			}},
		} {
			refs, gerr := issueRefsOf(repo, group.given)
			if gerr != nil {
				return nil, dependencySetOut{}, gerr
			}
			for _, ref := range refs {
				if has(group.list, ref) == group.want {
					continue
				}
				c.line(group.said, ref)
				steps = append(steps, step{ref, group.call})
			}
		}
		out := dependencySetOut{dependenciesOut: now, Changes: c.list(), DryRun: in.DryRun}
		if len(in.AddBlockedBy)+len(in.RemoveBlockedBy)+len(in.AddBlocks)+len(in.RemoveBlocks) == 0 {
			return nil, out, errNothingToChange
		}
		if !c.any() {
			out.Note = "nothing to do: it is that way already"

			return nil, out, nil
		}
		if in.DryRun {
			return nil, out, nil
		}
		for i, s := range steps {
			if err := s.call(ctx, repo.Owner, repo.Name, number, forgejo.IssueMeta{Owner: s.ref.repo.Owner, Repo: s.ref.repo.Name, Index: s.ref.number}); err != nil {
				out.Changes = out.Changes[:i]

				return nil, out, fmt.Errorf("#%d of %s was not linked to %s, and what is in changes was done: %w", number, repo, s.ref, refusal(err))
			}
		}
		if out.dependenciesOut, err = readLinks(ctx, repo, number); err != nil {
			out.Note = "it was done, and could not be read back: " + err.Error()
		}

		return nil, out, nil
	})

	type pinnedOut struct {
		Issues     []issueRow `json:"issues,omitempty"`
		Pulls      []pullRow  `json:"pulls,omitempty"`
		MoreIssues bool       `json:"more_issues_can_be_pinned" jsonschema:"another issue can be pinned: there is a most"`
		MorePulls  bool       `json:"more_pulls_can_be_pinned"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "issue_pinned",
		Description: "List the issues, or with pulls the pull requests, pinned to the top of a repository's list, in their order, and whether another can be pinned.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg

		Pulls bool `json:"pulls,omitempty" jsonschema:"the pinned pull requests rather than issues"`
	},
	) (*mcp.CallToolResult, pinnedOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, pinnedOut{}, err
		}
		allowed, err := r.fj.RepoNewPinAllowed(ctx, repo.Owner, repo.Name)
		if err != nil {
			return nil, pinnedOut{}, fmt.Errorf("whether %s can pin more could not be read: %w", repo, refusal(err))
		}
		out := pinnedOut{MoreIssues: allowed.Answer.Issues, MorePulls: allowed.Answer.PullRequests}
		if in.Pulls {
			got, gerr := r.fj.RepoListPinnedPullRequests(ctx, repo.Owner, repo.Name)
			if gerr != nil {
				return nil, out, fmt.Errorf("the pinned pull requests of %s could not be listed: %w", repo, refusal(gerr))
			}
			out.Pulls = pullRowsOf(got.Answer)

			return nil, out, nil
		}
		got, err := r.fj.RepoListPinnedIssues(ctx, repo.Owner, repo.Name)
		if err != nil {
			return nil, out, fmt.Errorf("the pinned issues of %s could not be listed: %w", repo, refusal(err))
		}
		out.Issues = issueRowsOf(got.Answer)
		for i := range out.Issues {
			out.Issues[i].Repo = ""
		}

		return nil, out, nil
	})

	type pinOut struct {
		Pinned   bool     `json:"pinned"`
		Position int64    `json:"position,omitempty" jsonschema:"where it is among the pinned, from 1"`
		Changes  []string `json:"changes"`
		DryRun   bool     `json:"dry_run,omitempty"`
		Note     string   `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "issue_pin",
		Description: "Pin an issue or pull request to the top of its repository's list, move it among the pinned, or unpin it. Only those who can write to the repository may, and a repository pins a few at most.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		issueArg
		dryRunArg

		Pinned   *bool `json:"pinned,omitempty"   jsonschema:"true pins it, false unpins it"`
		Position int64 `json:"position,omitempty" jsonschema:"where to put it among the pinned, from 1"`
	},
	) (*mcp.CallToolResult, pinOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, pinOut{}, err
		}
		number, err := number(in.Number, "number")
		if err != nil {
			return nil, pinOut{}, err
		}
		if in.Pinned == nil && in.Position <= 0 {
			return nil, pinOut{}, errNothingToChange
		}
		if in.Pinned != nil && !*in.Pinned && in.Position > 0 {
			return nil, pinOut{}, errors.New("position is where to put it among the pinned, and it is being unpinned")
		}
		issue, err := r.issueGet(ctx, repo, number)
		if err != nil {
			return nil, pinOut{}, err
		}
		pinned := issue.PinOrder > 0
		c := &changes{dryRun: in.DryRun}
		out := pinOut{Pinned: pinned, Position: issue.PinOrder, DryRun: in.DryRun}
		pin := c.choice(pinned, in.Pinned, fmt.Sprintf("pin #%d", number), fmt.Sprintf("unpin #%d", number))
		move := in.Position > 0 && in.Position != issue.PinOrder && (pinned || pin)
		if move {
			c.line("move #%d to place %d among the pinned", number, in.Position)
		}
		if pin && !pinned {
			allowed, gerr := r.fj.RepoNewPinAllowed(ctx, repo.Owner, repo.Name)
			if gerr != nil {
				return nil, pinOut{}, fmt.Errorf("whether %s can pin more could not be read: %w", repo, refusal(gerr))
			}
			if (issue.PullRequest == nil && !allowed.Answer.Issues) || (issue.PullRequest != nil && !allowed.Answer.PullRequests) {
				return nil, pinOut{}, fmt.Errorf("%s has as many pinned as it can: unpin one first (issue_pinned lists them)", repo)
			}
		}
		if in.Position > 0 && !pinned && !pin {
			return nil, pinOut{}, fmt.Errorf("#%d is not pinned, so it has no place among the pinned: pin it with pinned", number)
		}
		out.Changes = c.list()
		if !c.any() {
			out.Note = "nothing to do: it is that way already"

			return nil, out, nil
		}
		if in.DryRun {
			return nil, out, nil
		}
		switch {
		case pin && *in.Pinned:
			_, err = r.fj.PinIssue(ctx, repo.Owner, repo.Name, number)
		case pin:
			_, err = r.fj.UnpinIssue(ctx, repo.Owner, repo.Name, number)
		}
		if err == nil && move {
			_, err = r.fj.MoveIssuePin(ctx, repo.Owner, repo.Name, number, in.Position)
		}
		if err != nil {
			return nil, pinOut{Pinned: pinned, Position: issue.PinOrder, Changes: []string{}}, fmt.Errorf("#%d of %s was not pinned as asked: %w", number, repo, refusal(err))
		}
		if now, err := r.issueGet(ctx, repo, number); err == nil {
			out.Pinned, out.Position = now.PinOrder > 0, now.PinOrder
		}

		return nil, out, nil
	})

	type subscribersOut struct {
		Subscribed  bool      `json:"subscribed"  jsonschema:"the token's user is told of what happens on it"`
		Subscribers []userRow `json:"subscribers"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "issue_subscribers",
		Description: "List who is told of what happens on an issue or pull request, and whether the token's user is.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		issueArg
		pageArg
	},
	) (*mcp.CallToolResult, subscribersOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, subscribersOut{}, err
		}
		number, err := number(in.Number, "number")
		if err != nil {
			return nil, subscribersOut{}, err
		}
		mine, err := r.fj.IssueCheckSubscription(ctx, repo.Owner, repo.Name, number)
		if err != nil {
			return nil, subscribersOut{}, fmt.Errorf("whether the token's user follows #%d of %s could not be read: %w", number, repo, refusal(err))
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.User, int, error) {
			got, gerr := r.fj.IssueSubscriptionsWindow(ctx, repo.Owner, repo.Name, number, offset, limit)

			return got.Items, got.Total, gerr
		})
		if err != nil {
			return nil, subscribersOut{}, fmt.Errorf("who follows #%d of %s could not be listed: %w", number, repo, refusal(err))
		}

		return nil, subscribersOut{Subscribed: mine.Answer.Subscribed, Subscribers: userRowsOf(rows), pageOut: page}, nil
	})

	type subscribeOut struct {
		User       string   `json:"user"`
		Subscribed bool     `json:"subscribed"`
		Changes    []string `json:"changes"`
		DryRun     bool     `json:"dry_run,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "issue_subscribe",
		Description: "Have a user told of what happens on an issue or pull request, or stop it; the token's user unless another is named, which takes an administrator or one who can write to the repository. With neither, say whether they are.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		issueArg
		dryRunArg

		User string `json:"user,omitempty" jsonschema:"the user; the token's user unless given"`
		On   *bool  `json:"on,omitempty"   jsonschema:"true subscribes them, false unsubscribes them; left out, only say whether they are"`
	},
	) (*mcp.CallToolResult, subscribeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, subscribeOut{}, err
		}
		number, err := number(in.Number, "number")
		if err != nil {
			return nil, subscribeOut{}, err
		}
		user := strings.TrimSpace(in.User)
		if user == "" {
			me, gerr := r.whoami(ctx)
			if gerr != nil {
				return nil, subscribeOut{}, gerr
			}
			user = me.Login
		}
		all, err := everyRow(5000, r.fj.IssueSubscriptionsEach(ctx, repo.Owner, repo.Name, number))
		if err != nil {
			return nil, subscribeOut{}, fmt.Errorf("who follows #%d of %s could not be listed: %w", number, repo, refusal(err))
		}
		now := slices.ContainsFunc(all, func(u forgejo.User) bool { return strings.EqualFold(u.Login, user) })
		c := &changes{dryRun: in.DryRun}
		out := subscribeOut{User: user, Subscribed: now, DryRun: in.DryRun}
		if !c.choice(now, in.On, fmt.Sprintf("subscribe %s to #%d", user, number), fmt.Sprintf("unsubscribe %s from #%d", user, number)) || in.DryRun {
			out.Changes = c.list()

			return nil, out, nil
		}
		if *in.On {
			_, err = r.fj.IssueAddSubscription(ctx, repo.Owner, repo.Name, number, user)
		} else {
			_, err = r.fj.IssueDeleteSubscription(ctx, repo.Owner, repo.Name, number, user)
		}
		if err != nil {
			return nil, out, fmt.Errorf("%s was not changed on #%d of %s: %w", user, number, repo, refusal(err))
		}
		out.Changes, out.Subscribed = c.list(), *in.On

		return nil, out, nil
	})

	type templateRow struct {
		Name   string   `json:"name"`
		About  string   `json:"about,omitempty"  jsonschema:"what it is for"`
		File   string   `json:"file"`
		Title  string   `json:"title,omitempty"  jsonschema:"the title an issue starts with"`
		Labels []string `json:"labels,omitempty" jsonschema:"the labels an issue starts with"`
		Ref    string   `json:"ref,omitempty"`
		Body   string   `json:"body,omitempty"   jsonschema:"the text an issue starts with, for a Markdown template"`
		Fields []string `json:"fields,omitempty" jsonschema:"the fields a form template asks for, by label"`
	}
	type contactRow struct {
		Name  string `json:"name"`
		URL   string `json:"url"`
		About string `json:"about,omitempty"`
	}
	type templatesOut struct {
		Templates   []templateRow `json:"templates"`
		BlankIssues bool          `json:"blank_issues"           jsonschema:"an issue can be opened without a template"`
		Contacts    []contactRow  `json:"contacts,omitempty"     jsonschema:"places outside the tracker it points people to"`
		ConfigValid bool          `json:"config_valid"`
		ConfigError string        `json:"config_error,omitempty" jsonschema:"what is wrong with the repository's issue config file"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "issue_templates",
		Description: "Read the templates a repository offers for a new issue, with the title, labels and text or form fields each starts with, whether an issue can be opened without one, and whether its issue config file is valid.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in repoArg) (*mcp.CallToolResult, templatesOut, error) {
		repo, err := r.repoOf(ctx, in)
		if err != nil {
			return nil, templatesOut{}, err
		}
		got, err := r.fj.RepoGetIssueTemplates(ctx, repo.Owner, repo.Name)
		if err != nil {
			return nil, templatesOut{}, fmt.Errorf("the issue templates of %s could not be read: %w", repo, refusal(err))
		}
		out := templatesOut{Templates: []templateRow{}}
		for _, t := range got.Answer {
			row := templateRow{Name: t.Name, About: t.About, File: t.FileName, Title: t.Title, Labels: t.Labels, Ref: t.Ref, Body: t.Content}
			for _, f := range t.Body {
				label, ok := f.Attributes["label"].(string)
				if !ok || label == "" {
					continue
				}
				row.Fields = append(row.Fields, label)
			}
			out.Templates = append(out.Templates, row)
		}
		config, err := r.fj.RepoGetIssueConfig(ctx, repo.Owner, repo.Name)
		if err != nil {
			return nil, out, fmt.Errorf("the issue config of %s could not be read: %w", repo, refusal(err))
		}
		out.BlankIssues = config.Answer.BlankIssuesEnabled
		for _, l := range config.Answer.ContactLinks {
			out.Contacts = append(out.Contacts, contactRow{Name: l.Name, URL: l.Url, About: l.About})
		}
		valid, err := r.fj.RepoValidateIssueConfig(ctx, repo.Owner, repo.Name)
		if err != nil {
			return nil, out, fmt.Errorf("whether the issue config of %s is valid could not be read: %w", repo, refusal(err))
		}
		out.ConfigValid, out.ConfigError = valid.Answer.Valid, valid.Answer.Message

		return nil, out, nil
	})

	type assignableOut struct {
		Users []userRow `json:"users"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "issue_assignable",
		Description: "List the users an issue or pull request in a repository can be assigned to: those who can write to it.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in repoArg) (*mcp.CallToolResult, assignableOut, error) {
		repo, err := r.repoOf(ctx, in)
		if err != nil {
			return nil, assignableOut{}, err
		}
		got, err := r.fj.RepoGetAssignees(ctx, repo.Owner, repo.Name)
		if err != nil {
			return nil, assignableOut{}, fmt.Errorf("who can be assigned in %s could not be listed: %w", repo, refusal(err))
		}

		return nil, assignableOut{Users: userRowsOf(got.Answer)}, nil
	})
}
