package tools

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/pandorest/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// commentRow is one comment on an issue or pull request.
type commentRow struct {
	ID     int64    `json:"id"`
	Issue  int64    `json:"issue,omitempty"  jsonschema:"the issue or pull request it is on, by its number"`
	Author string   `json:"author"`
	Body   string   `json:"body"`
	When   string   `json:"when"`
	Edited string   `json:"edited,omitempty" jsonschema:"when it was last changed, if it was"`
	Files  []string `json:"files,omitempty"  jsonschema:"the files attached to it, by name"`
}

// numberIn is the issue or pull request number at the end of an address Forgejo gives one by, or 0.
func numberIn(address string) int64 {
	n, _ := strconv.ParseInt(address[strings.LastIndex(address, "/")+1:], 10, 64)

	return n
}

func commentRowOf(c *forgejo.Comment) commentRow {
	row := commentRow{ID: c.Id, Issue: numberIn(c.IssueUrl + c.PullRequestUrl), Author: c.OriginalAuthor, Body: c.Body, When: when(c.CreatedAt)}
	if c.User != nil && c.OriginalAuthor == "" {
		row.Author = c.User.Login
	}
	if c.UpdatedAt.Sub(c.CreatedAt.Time) > 0 {
		row.Edited = when(c.UpdatedAt)
	}
	for _, a := range c.Assets {
		row.Files = append(row.Files, a.Name)
	}

	return row
}

// eventRow is one thing that happened on an issue or pull request: a comment, or a change made to it.
type eventRow struct {
	ID   int64  `json:"id"`
	Kind string `json:"kind"           jsonschema:"what happened, as Forgejo names it: comment, close, reopen, label, milestone, assignees, change_title, issue_ref, commit_ref, review, merge_pull and others"`
	By   string `json:"by,omitempty"`
	When string `json:"when"`
	Body string `json:"body,omitempty" jsonschema:"what was said, for a comment or a review"`
	What string `json:"what,omitempty" jsonschema:"what it changed, in words"`
}

func eventRowOf(t *forgejo.TimelineComment) eventRow {
	row := eventRow{ID: t.Id, Kind: t.Type, When: when(t.CreatedAt)}
	if t.User != nil {
		row.By = t.User.Login
	}
	var what []string
	switch {
	case t.Label != nil && t.Body == "1":
		what = append(what, "added the label "+t.Label.Name)
	case t.Label != nil:
		what = append(what, "took off the label "+t.Label.Name)
	case t.Type == "comment" || t.Type == "review" || t.Type == "code":
		row.Body = t.Body
	case t.Body != "":
		what = append(what, t.Body)
	}
	if t.OldMilestone != nil || t.Milestone != nil {
		from, to := "", ""
		if t.OldMilestone != nil {
			from = t.OldMilestone.Title
		}
		if t.Milestone != nil {
			to = t.Milestone.Title
		}
		switch {
		case from == "":
			what = append(what, "put it in the milestone "+to)
		case to == "":
			what = append(what, "took it out of the milestone "+from)
		default:
			what = append(what, "moved it from the milestone "+from+" to "+to)
		}
	}
	if t.Assignee != nil {
		if t.RemovedAssignee {
			what = append(what, "unassigned "+t.Assignee.Login)
		} else {
			what = append(what, "assigned "+t.Assignee.Login)
		}
	}
	if t.AssigneeTeam != nil {
		what = append(what, "asked the team "+t.AssigneeTeam.Name)
	}
	if t.OldTitle != "" || t.NewTitle != "" {
		what = append(what, fmt.Sprintf("renamed it from %q to %q", t.OldTitle, t.NewTitle))
	}
	if t.OldRef != "" || t.NewRef != "" {
		what = append(what, fmt.Sprintf("changed the branch from %s to %s", t.OldRef, t.NewRef))
	}
	if t.RefIssue != nil {
		where := ""
		if t.RefIssue.Repository != nil {
			where = t.RefIssue.Repository.FullName
		}
		what = append(what, fmt.Sprintf("mentioned it from %s#%d, %q", where, t.RefIssue.Number, t.RefIssue.Title))
	}
	if t.RefCommitSha != "" {
		what = append(what, "mentioned it in the commit "+short(t.RefCommitSha))
	}
	if t.DependentIssue != nil {
		what = append(what, fmt.Sprintf("#%d, %q", t.DependentIssue.Number, t.DependentIssue.Title))
	}
	if t.TrackedTime != nil {
		what = append(what, "time spent: "+spent(t.TrackedTime.Time))
	}
	row.What = strings.Join(what, "; ")

	return row
}

// onArg names an issue or pull request by its number, or a comment on one by its id: what a reaction or a file is put on.
type onArg struct {
	repoArg

	Number  int64 `json:"number,omitempty"  jsonschema:"the issue or pull request, by its number"`
	Comment int64 `json:"comment,omitempty" jsonschema:"or a comment on one, by its id"`
}

// what is the issue or comment an onArg names, said for an answer, or why it names neither or both.
func (o onArg) what() (string, error) {
	switch {
	case o.Number > 0 && o.Comment > 0:
		return "", errors.New("give number or comment, not both")
	case o.Number > 0:
		return "#" + strconv.FormatInt(o.Number, 10), nil
	case o.Comment > 0:
		return "comment " + strconv.FormatInt(o.Comment, 10), nil
	default:
		return "", errors.New("number is required, or comment: the issue or the comment on one")
	}
}

// reactionRow is one reaction and who gave it.
type reactionRow struct {
	Reaction string   `json:"reaction" jsonschema:"+1, -1, laugh, hooray, confused, heart, rocket or eyes, or another the server allows"`
	Count    int      `json:"count"`
	Users    []string `json:"users"`
}

func reactionRowsOf(all []forgejo.Reaction) []reactionRow {
	var rows []reactionRow
	for _, r := range all {
		i := slices.IndexFunc(rows, func(row reactionRow) bool { return row.Reaction == r.Content })
		if i < 0 {
			rows = append(rows, reactionRow{Reaction: r.Content, Users: []string{}})
			i = len(rows) - 1
		}
		rows[i].Count++
		if r.User != nil {
			rows[i].Users = append(rows[i].Users, r.User.Login)
		}
	}
	if rows == nil {
		return []reactionRow{}
	}

	return rows
}

// attachmentRow is one file attached to an issue, a comment or a release.
type attachmentRow struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	Downloads int64  `json:"downloads,omitempty"`
	Created   string `json:"created,omitempty"`
	URL       string `json:"url"                 jsonschema:"where it is downloaded from"`
	Linked    bool   `json:"linked,omitempty"    jsonschema:"kept elsewhere: Forgejo only points to it"`
}

func attachmentRowOf(a *forgejo.Attachment) attachmentRow {
	return attachmentRow{ID: a.Id, Name: a.Name, Size: a.Size, Downloads: a.DownloadCount, Created: when(a.CreatedAt), URL: a.BrowserDownloadUrl, Linked: a.Type == "external"}
}

func attachmentRowsOf(all []forgejo.Attachment) []attachmentRow {
	rows := make([]attachmentRow, 0, len(all))
	for i := range all {
		rows = append(rows, attachmentRowOf(&all[i]))
	}

	return rows
}

// commentGet reads one comment, and says plainly when there is none by that id.
func (r *registry) commentGet(ctx context.Context, repo repoRef, id int64) (*forgejo.Comment, error) {
	got, err := r.fj.IssueGetComment(ctx, repo.Owner, repo.Name, id)
	switch {
	case client.IsNotFound(err):
		return nil, fmt.Errorf("%s has no comment %d: issue_comments lists them", repo, id)
	case err != nil:
		return nil, fmt.Errorf("comment %d of %s could not be read: %w", id, repo, refusal(err))
	}

	return got.Answer, nil
}

//nolint:gocyclo,maintidx // a dozen tools registered in one function, each a handler of its own: the count is theirs added up
func registerIssueCommentTools(r *registry) {
	type commentsOut struct {
		Comments []commentRow `json:"comments,omitempty"`
		Events   []eventRow   `json:"events,omitempty"   jsonschema:"with timeline, everything that happened, oldest first"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "issue_comments",
		Description: "Read what was said on an issue or pull request, oldest first; with timeline, everything that happened to it too, as labels, assignees, renames, closing and mentions from elsewhere. Without a number, the newest comments across the whole repository. With comment, one comment by its id.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg

		Number   int64  `json:"number,omitempty"   jsonschema:"the issue or pull request; left out, comments across the repository"`
		Comment  int64  `json:"comment,omitempty"  jsonschema:"only this comment, by its id"`
		Timeline bool   `json:"timeline,omitempty" jsonschema:"everything that happened to the issue, not only what was said; needs number"`
		Since    string `json:"since,omitempty"    jsonschema:"only those since this time, as 2026-10-09 or 2026-10-09T14:00:00Z"`
		Before   string `json:"before,omitempty"   jsonschema:"only those before this time"`
		pageArg
	},
	) (*mcp.CallToolResult, commentsOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, commentsOut{}, err
		}
		if in.Comment > 0 {
			got, gerr := r.commentGet(ctx, repo, in.Comment)
			if gerr != nil {
				return nil, commentsOut{}, gerr
			}

			return nil, commentsOut{Comments: []commentRow{commentRowOf(got)}, Total: 1}, nil
		}
		since, err := moment(in.Since, "since")
		if err != nil {
			return nil, commentsOut{}, err
		}
		before, err := moment(in.Before, "before")
		if err != nil {
			return nil, commentsOut{}, err
		}
		switch {
		case in.Timeline && in.Number <= 0:
			return nil, commentsOut{}, errors.New("timeline needs number: the issue or pull request whose timeline to read")
		case in.Timeline:
			rows, page, lerr := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.TimelineComment, int, error) {
				got, gerr := r.fj.IssueGetCommentsAndTimelineWindow(ctx, repo.Owner, repo.Name, in.Number, offset, limit, forgejo.IssueGetCommentsAndTimelineOptions{Since: since, Before: before})

				return got.Items, got.Total, gerr
			})
			if lerr != nil {
				return nil, commentsOut{}, fmt.Errorf("the timeline of #%d of %s could not be read: %w", in.Number, repo, refusal(lerr))
			}
			out := commentsOut{Events: make([]eventRow, 0, len(rows)), pageOut: page}
			for i := range rows {
				out.Events = append(out.Events, eventRowOf(&rows[i]))
			}

			return nil, out, nil
		case in.Number > 0:
			// Forgejo answers an issue's comments all at once, so they are paged here
			got, gerr := r.fj.IssueGetComments(ctx, repo.Owner, repo.Name, in.Number, forgejo.IssueGetCommentsOptions{Since: since, Before: before})
			if gerr != nil {
				return nil, commentsOut{}, fmt.Errorf("the comments on #%d of %s could not be read: %w", in.Number, repo, refusal(gerr))
			}
			limit, offset := in.Args()
			all := got.Answer[min(offset, len(got.Answer)):]
			out := commentsOut{Comments: make([]commentRow, 0, min(limit, len(all)))}
			for i := range all[:min(limit, len(all))] {
				row := commentRowOf(&all[i])
				row.Issue = 0
				out.Comments = append(out.Comments, row)
			}
			out.pageOut = mcpregistry.Paged(offset, len(out.Comments), len(got.Answer))

			return nil, out, nil
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.Comment, int, error) {
			got, gerr := r.fj.IssueGetRepoCommentsWindow(ctx, repo.Owner, repo.Name, offset, limit, forgejo.IssueGetRepoCommentsOptions{Since: since, Before: before})

			return got.Items, got.Total, gerr
		})
		if err != nil {
			return nil, commentsOut{}, fmt.Errorf("the comments of %s could not be read: %w", repo, refusal(err))
		}
		out := commentsOut{Comments: make([]commentRow, 0, len(rows)), pageOut: page}
		for i := range rows {
			out.Comments = append(out.Comments, commentRowOf(&rows[i]))
		}

		return nil, out, nil
	})

	type commentChangeOut struct {
		Comment *commentRow `json:"comment,omitempty" jsonschema:"the comment as Forgejo has it now"`
		Changes []string    `json:"changes"`
		DryRun  bool        `json:"dry_run,omitempty"`
		Note    string      `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "issue_comment_add",
		Description: "Comment on an issue or pull request, as the token's user. On a locked one, only those who can write to the repository may.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		issueArg
		dryRunArg

		Body string `json:"body" jsonschema:"what to say, in Markdown"`
	},
	) (*mcp.CallToolResult, commentChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, commentChangeOut{}, err
		}
		number, err := number(in.Number, "number")
		if err != nil {
			return nil, commentChangeOut{}, err
		}
		if strings.TrimSpace(in.Body) == "" {
			return nil, commentChangeOut{}, errors.New("body is required: what to say")
		}
		issue, err := r.issueGet(ctx, repo, number)
		if err != nil {
			return nil, commentChangeOut{}, err
		}
		out := commentChangeOut{Changes: []string{}, DryRun: in.DryRun}
		said := fmt.Sprintf("comment on #%d, %q", number, issue.Title)
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)

			return nil, out, nil
		}
		got, err := r.fj.IssueCreateComment(ctx, repo.Owner, repo.Name, number, forgejo.CreateIssueCommentOption{Body: in.Body})
		if err != nil {
			return nil, out, fmt.Errorf("the comment was not made on #%d of %s: %w", number, repo, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))
		row := commentRowOf(got.Answer)
		out.Comment = &row

		return nil, out, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "issue_comment_edit",
		Description: "Change what a comment says. Only its author, or those who can write to the repository, may. It is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		dryRunArg

		Comment int64  `json:"comment" jsonschema:"the comment, by its id"`
		Body    string `json:"body"    jsonschema:"its whole text, in Markdown"`
	},
	) (*mcp.CallToolResult, commentChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, commentChangeOut{}, err
		}
		id, err := number(in.Comment, "comment")
		if err != nil {
			return nil, commentChangeOut{}, err
		}
		if strings.TrimSpace(in.Body) == "" {
			return nil, commentChangeOut{}, errors.New("body is required: what it is to say; issue_comment_delete takes a comment away")
		}
		now, err := r.commentGet(ctx, repo, id)
		if err != nil {
			return nil, commentChangeOut{}, err
		}
		was := commentRowOf(now)
		out := commentChangeOut{Comment: &was, Changes: []string{}, DryRun: in.DryRun}
		if strings.TrimSpace(now.Body) == strings.TrimSpace(in.Body) {
			out.Note = "nothing to do: it says that already"

			return nil, out, nil
		}
		said := fmt.Sprintf("change what comment %d says", id)
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)

			return nil, out, nil
		}
		got, err := r.fj.IssueEditComment(ctx, repo.Owner, repo.Name, id, forgejo.EditIssueCommentOption{Body: in.Body})
		if err != nil {
			return nil, commentChangeOut{Changes: []string{}}, fmt.Errorf("comment %d of %s was not changed: %w", id, repo, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))
		if got.Answer != nil {
			row := commentRowOf(got.Answer)
			out.Comment = &row
		}

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "issue_comment_delete",
		Description: "Delete a comment for good, with the files attached to it. Only its author, or those who can write to the repository, may. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		confirmArg

		Comment int64 `json:"comment" jsonschema:"the comment, by its id"`
	},
	) (*mcp.CallToolResult, commentChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, commentChangeOut{}, err
		}
		id, err := number(in.Comment, "comment")
		if err != nil {
			return nil, commentChangeOut{}, err
		}
		now, err := r.commentGet(ctx, repo, id)
		if err != nil {
			return nil, commentChangeOut{}, err
		}
		was := commentRowOf(now)
		out := commentChangeOut{Comment: &was, Changes: []string{}, DryRun: !in.Confirm}
		said := fmt.Sprintf("delete comment %d by %s on #%d", id, was.Author, was.Issue)
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.IssueDeleteComment(ctx, repo.Owner, repo.Name, id); err != nil {
			return nil, out, fmt.Errorf("comment %d of %s was not deleted: %w", id, repo, refusal(err))
		}
		out.Changes, out.Comment = append(out.Changes, past(said)), nil

		return nil, out, nil
	})

	type reactionsOut struct {
		On        string        `json:"on"`
		Reactions []reactionRow `json:"reactions"`
	}
	reactionsOn := func(ctx context.Context, repo repoRef, in onArg) ([]forgejo.Reaction, error) {
		if in.Comment > 0 {
			got, err := r.fj.IssueGetCommentReactions(ctx, repo.Owner, repo.Name, in.Comment)

			return got.Answer, err
		}

		return everyRow(5000, r.fj.IssueGetIssueReactionsEach(ctx, repo.Owner, repo.Name, in.Number))
	}
	add(r, readTool, &mcp.Tool{
		Name:        "issue_reactions",
		Description: "Read the reactions on an issue, a pull request or a comment: each one, how many gave it, and who.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in onArg) (*mcp.CallToolResult, reactionsOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, reactionsOut{}, err
		}
		on, err := in.what()
		if err != nil {
			return nil, reactionsOut{}, err
		}
		all, err := reactionsOn(ctx, repo, in)
		if err != nil {
			return nil, reactionsOut{}, fmt.Errorf("the reactions on %s of %s could not be read: %w", on, repo, refusal(err))
		}

		return nil, reactionsOut{On: on, Reactions: reactionRowsOf(all)}, nil
	})

	type reactOut struct {
		On       string   `json:"on"`
		Reaction string   `json:"reaction"`
		Given    bool     `json:"given"             jsonschema:"the token's user has given it now"`
		Changes  []string `json:"changes"`
		DryRun   bool     `json:"dry_run,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "issue_react",
		Description: "React to an issue, a pull request or a comment as the token's user, as with +1, heart or rocket, or take the reaction back; or with neither, say whether it is given.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		onArg
		dryRunArg

		Reaction string `json:"reaction"     jsonschema:"+1, -1, laugh, hooray, confused, heart, rocket or eyes, or another the server allows"`
		On       *bool  `json:"on,omitempty" jsonschema:"true gives it, false takes it back; left out, only say whether it is given"`
	},
	) (*mcp.CallToolResult, reactOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, reactOut{}, err
		}
		on, err := in.what()
		if err != nil {
			return nil, reactOut{}, err
		}
		reaction, err := required(in.Reaction, "reaction", "+1, -1, laugh, hooray, confused, heart, rocket or eyes")
		if err != nil {
			return nil, reactOut{}, err
		}
		me, err := r.whoami(ctx)
		if err != nil {
			return nil, reactOut{}, err
		}
		all, err := reactionsOn(ctx, repo, in.onArg)
		if err != nil {
			return nil, reactOut{}, fmt.Errorf("the reactions on %s of %s could not be read: %w", on, repo, refusal(err))
		}
		given := slices.ContainsFunc(all, func(x forgejo.Reaction) bool { return x.Content == reaction && x.User != nil && x.User.Id == me.Id })
		c := &changes{dryRun: in.DryRun}
		out := reactOut{On: on, Reaction: reaction, Given: given, DryRun: in.DryRun}
		if !c.choice(given, in.On, "give "+reaction+" on "+on, "take back "+reaction+" on "+on) || in.DryRun {
			out.Changes = c.list()

			return nil, out, nil
		}
		body := forgejo.EditReactionOption{Content: reaction}
		switch {
		case in.Comment > 0 && *in.On:
			_, err = r.fj.IssuePostCommentReaction(ctx, repo.Owner, repo.Name, in.Comment, body)
		case in.Comment > 0:
			_, err = r.fj.IssueDeleteCommentReaction(ctx, repo.Owner, repo.Name, in.Comment, body)
		case *in.On:
			_, err = r.fj.IssuePostIssueReaction(ctx, repo.Owner, repo.Name, in.Number, body)
		default:
			_, err = r.fj.IssueDeleteIssueReaction(ctx, repo.Owner, repo.Name, in.Number, body)
		}
		if err != nil {
			return nil, out, fmt.Errorf("the reaction on %s of %s was not changed: %w", on, repo, refusal(err))
		}
		out.Changes, out.Given = c.list(), *in.On

		return nil, out, nil
	})

	type attachmentsOut struct {
		On    string          `json:"on"`
		Files []attachmentRow `json:"files"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "issue_attachments",
		Description: "List the files attached to an issue, a pull request or a comment, each with its size and where it is downloaded from; or with id, read one.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		onArg

		ID int64 `json:"id,omitempty" jsonschema:"only this file, by its id"`
	},
	) (*mcp.CallToolResult, attachmentsOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, attachmentsOut{}, err
		}
		on, err := in.what()
		if err != nil {
			return nil, attachmentsOut{}, err
		}
		out := attachmentsOut{On: on}
		switch {
		case in.ID > 0 && in.Comment > 0:
			got, err := r.fj.IssueGetIssueCommentAttachment(ctx, repo.Owner, repo.Name, in.Comment, in.ID)
			if err != nil {
				return nil, out, fmt.Errorf("file %d on %s of %s could not be read: %w", in.ID, on, repo, refusal(err))
			}
			out.Files = []attachmentRow{attachmentRowOf(got.Answer)}
		case in.ID > 0:
			got, err := r.fj.IssueGetIssueAttachment(ctx, repo.Owner, repo.Name, in.Number, in.ID)
			if err != nil {
				return nil, out, fmt.Errorf("file %d on %s of %s could not be read: %w", in.ID, on, repo, refusal(err))
			}
			out.Files = []attachmentRow{attachmentRowOf(got.Answer)}
		case in.Comment > 0:
			got, err := r.fj.IssueListIssueCommentAttachments(ctx, repo.Owner, repo.Name, in.Comment)
			if err != nil {
				return nil, out, fmt.Errorf("the files on %s of %s could not be listed: %w", on, repo, refusal(err))
			}
			out.Files = attachmentRowsOf(got.Answer)
		default:
			got, err := r.fj.IssueListIssueAttachments(ctx, repo.Owner, repo.Name, in.Number)
			if err != nil {
				return nil, out, fmt.Errorf("the files on %s of %s could not be listed: %w", on, repo, refusal(err))
			}
			out.Files = attachmentRowsOf(got.Answer)
		}

		return nil, out, nil
	})

	type attachmentChangeOut struct {
		On      string         `json:"on"`
		File    *attachmentRow `json:"file,omitempty"    jsonschema:"the file as Forgejo has it now"`
		Changes []string       `json:"changes"`
		DryRun  bool           `json:"dry_run,omitempty"`
		Note    string         `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "issue_attachment_add",
		Description: "Attach a file on the machine this server runs on to an issue, a pull request or a comment. Forgejo takes only the kinds and sizes its administrator allows.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		onArg
		dryRunArg

		From string `json:"from"           jsonschema:"the file, by its full path on the machine this server runs on"`
		Name string `json:"name,omitempty" jsonschema:"the name to give it there; its own unless given"`
	},
	) (*mcp.CallToolResult, attachmentChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, attachmentChangeOut{}, err
		}
		on, err := in.what()
		if err != nil {
			return nil, attachmentChangeOut{}, err
		}
		up, err := openUpload(in.From)
		if err != nil {
			return nil, attachmentChangeOut{}, err
		}
		defer func() { _ = up.Close() }()

		name := strings.TrimSpace(in.Name)
		out := attachmentChangeOut{On: on, Changes: []string{}, DryRun: in.DryRun}
		said := fmt.Sprintf("attach %s, %d bytes, to %s", cmp.Or(name, up.Name), up.size, on)
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)

			return nil, out, nil
		}
		var got *forgejo.Attachment
		if in.Comment > 0 {
			res, err := r.fj.IssueCreateIssueCommentAttachment(ctx, repo.Owner, repo.Name, in.Comment, forgejo.IssueCreateIssueCommentAttachmentOptions{Name: name, Attachment: up.File})
			if err != nil {
				return nil, out, fmt.Errorf("the file was not attached to %s of %s: %w", on, repo, refusal(err))
			}
			got = res.Answer
		} else {
			res, err := r.fj.IssueCreateIssueAttachment(ctx, repo.Owner, repo.Name, in.Number, forgejo.IssueCreateIssueAttachmentOptions{Name: name, Attachment: up.File})
			if err != nil {
				return nil, out, fmt.Errorf("the file was not attached to %s of %s: %w", on, repo, refusal(err))
			}
			got = res.Answer
		}
		out.Changes = append(out.Changes, past(said))
		row := attachmentRowOf(got)
		out.File = &row

		return nil, out, nil
	})

	attachmentOf := func(ctx context.Context, repo repoRef, in onArg, id int64) (*forgejo.Attachment, error) {
		if in.Comment > 0 {
			got, err := r.fj.IssueGetIssueCommentAttachment(ctx, repo.Owner, repo.Name, in.Comment, id)

			return got.Answer, err
		}
		got, err := r.fj.IssueGetIssueAttachment(ctx, repo.Owner, repo.Name, in.Number, id)

		return got.Answer, err
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "issue_attachment_edit",
		Description: "Rename a file attached to an issue, a pull request or a comment.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		onArg
		dryRunArg

		ID   int64  `json:"id"   jsonschema:"the file, by its id"`
		Name string `json:"name" jsonschema:"its new name"`
	},
	) (*mcp.CallToolResult, attachmentChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, attachmentChangeOut{}, err
		}
		on, err := in.what()
		if err != nil {
			return nil, attachmentChangeOut{}, err
		}
		id, err := number(in.ID, "id")
		if err != nil {
			return nil, attachmentChangeOut{}, err
		}
		name, err := required(in.Name, "name", "the file's new name")
		if err != nil {
			return nil, attachmentChangeOut{}, err
		}
		now, err := attachmentOf(ctx, repo, in.onArg, id)
		if err != nil {
			return nil, attachmentChangeOut{}, fmt.Errorf("file %d on %s of %s could not be read: %w", id, on, repo, refusal(err))
		}
		was := attachmentRowOf(now)
		c := &changes{dryRun: in.DryRun}
		out := attachmentChangeOut{On: on, File: &was, DryRun: in.DryRun}
		if !c.text("the name", was.Name, &name) || in.DryRun {
			out.Changes = c.list()

			return nil, out, nil
		}
		body := forgejo.EditAttachmentOptions{Name: name}
		var got *forgejo.Attachment
		if in.Comment > 0 {
			res, err := r.fj.IssueEditIssueCommentAttachment(ctx, repo.Owner, repo.Name, in.Comment, id, body)
			if err != nil {
				return nil, attachmentChangeOut{Changes: []string{}}, fmt.Errorf("file %d on %s of %s was not renamed: %w", id, on, repo, refusal(err))
			}
			got = res.Answer
		} else {
			res, err := r.fj.IssueEditIssueAttachment(ctx, repo.Owner, repo.Name, in.Number, id, body)
			if err != nil {
				return nil, attachmentChangeOut{Changes: []string{}}, fmt.Errorf("file %d on %s of %s was not renamed: %w", id, on, repo, refusal(err))
			}
			got = res.Answer
		}
		out.Changes = c.list()
		row := attachmentRowOf(got)
		out.File = &row

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "issue_attachment_delete",
		Description: "Delete a file attached to an issue, a pull request or a comment, for good. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		onArg
		confirmArg

		ID int64 `json:"id" jsonschema:"the file, by its id"`
	},
	) (*mcp.CallToolResult, attachmentChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, attachmentChangeOut{}, err
		}
		on, err := in.what()
		if err != nil {
			return nil, attachmentChangeOut{}, err
		}
		id, err := number(in.ID, "id")
		if err != nil {
			return nil, attachmentChangeOut{}, err
		}
		now, err := attachmentOf(ctx, repo, in.onArg, id)
		if err != nil {
			return nil, attachmentChangeOut{}, fmt.Errorf("file %d on %s of %s could not be read: %w", id, on, repo, refusal(err))
		}
		was := attachmentRowOf(now)
		out := attachmentChangeOut{On: on, File: &was, Changes: []string{}, DryRun: !in.Confirm}
		said := fmt.Sprintf("delete the file %s, %d bytes, from %s", was.Name, was.Size, on)
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if in.Comment > 0 {
			_, err = r.fj.IssueDeleteIssueCommentAttachment(ctx, repo.Owner, repo.Name, in.Comment, id)
		} else {
			_, err = r.fj.IssueDeleteIssueAttachment(ctx, repo.Owner, repo.Name, in.Number, id)
		}
		if err != nil {
			return nil, out, fmt.Errorf("file %d on %s of %s was not deleted: %w", id, on, repo, refusal(err))
		}
		out.Changes, out.File = append(out.Changes, past(said)), nil

		return nil, out, nil
	})
}
