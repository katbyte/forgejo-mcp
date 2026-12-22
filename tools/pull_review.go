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

// reviewRow is one review of a pull request.
type reviewRow struct {
	ID        int64  `json:"id"`
	By        string `json:"by"                  jsonschema:"the user who reviewed, or the team asked"`
	State     string `json:"state"               jsonschema:"approved, request_changes, comment, pending (begun and not sent) or request_review (asked for, not given)"`
	Body      string `json:"body,omitempty"`
	Comments  int64  `json:"comments,omitempty"  jsonschema:"how many comments it makes on lines of the changes"`
	Commit    string `json:"commit,omitempty"    jsonschema:"the commit it reviewed"`
	Official  bool   `json:"official,omitempty"  jsonschema:"by one whose approval counts toward what a branch protection rule needs"`
	Stale     bool   `json:"stale,omitempty"     jsonschema:"of commits since replaced"`
	Dismissed bool   `json:"dismissed,omitempty" jsonschema:"set aside, so it no longer counts"`
	When      string `json:"when,omitempty"`
}

func reviewRowOf(v *forgejo.PullReview) reviewRow {
	row := reviewRow{ID: v.Id, State: strings.ToLower(v.State), Body: v.Body, Comments: v.CommentsCount, Commit: v.CommitId, Official: v.Official, Stale: v.Stale, Dismissed: v.Dismissed, When: when(v.SubmittedAt)}
	switch {
	case v.User != nil:
		row.By = v.User.Login
	case v.Team != nil:
		row.By = "team " + v.Team.Name
	}

	return row
}

// reviewCommentRow is one comment a review makes on a line of a pull request's changes.
type reviewCommentRow struct {
	ID       int64  `json:"id"`
	Review   int64  `json:"review"`
	By       string `json:"by"`
	Path     string `json:"path"`
	Line     int    `json:"line,omitempty"     jsonschema:"the line in the changed file it is on"`
	OldLine  int    `json:"old_line,omitempty" jsonschema:"the line in the file as it was, for one on a line taken away"`
	Body     string `json:"body"`
	Hunk     string `json:"hunk,omitempty"     jsonschema:"the part of the diff it is on"`
	Resolved string `json:"resolved,omitempty" jsonschema:"who marked it dealt with"`
	When     string `json:"when"`
}

func reviewCommentRowOf(c *forgejo.PullReviewComment) reviewCommentRow {
	row := reviewCommentRow{ID: c.Id, Review: c.PullRequestReviewId, Path: c.Path, Line: c.Position, OldLine: c.OriginalPosition, Body: c.Body, Hunk: c.DiffHunk, When: when(c.CreatedAt)}
	if c.User != nil {
		row.By = c.User.Login
	}
	if c.Resolver != nil {
		row.Resolved = c.Resolver.Login
	}

	return row
}

// reviewEvents is what a review says, as Forgejo takes it.
var reviewEvents = map[string]string{"approve": "APPROVED", "request_changes": "REQUEST_CHANGES", "comment": "COMMENT", "pending": "PENDING"}

// reviewEvent is a review's verdict as Forgejo takes it, from the word given.
func reviewEvent(given string, pending bool) (string, error) {
	word := strings.ToLower(strings.TrimSpace(given))
	event, ok := reviewEvents[word]
	if !ok || (!pending && word == "pending") {
		if pending {
			return "", fmt.Errorf("verdict is %q: it is approve, request_changes, comment, or pending to begin one and send it later", given)
		}

		return "", fmt.Errorf("verdict is %q: it is approve, request_changes or comment", given)
	}

	return event, nil
}

// reviewArg names one review of a pull request.
type reviewArg struct {
	issueArg

	Review int64 `json:"review" jsonschema:"the review, by its id as pull_reviews gives it"`
}

// reviewGet reads one review, and says plainly when there is none by that id.
func (r *registry) reviewGet(ctx context.Context, repo repoRef, number, id int64) (*forgejo.PullReview, error) {
	got, err := r.fj.RepoGetPullReview(ctx, repo.Owner, repo.Name, number, id)
	switch {
	case client.IsNotFound(err):
		return nil, fmt.Errorf("#%d of %s has no review %d: pull_reviews lists them", number, repo, id)
	case err != nil:
		return nil, fmt.Errorf("review %d of #%d could not be read: %w", id, number, refusal(err))
	}

	return got.Answer, nil
}

//nolint:gocyclo,maintidx // seven tools registered in one function, each a handler of its own: the count is theirs added up
func registerPullReviewTools(r *registry) {
	type reviewsOut struct {
		Reviews  []reviewRow        `json:"reviews,omitempty"`
		Comments []reviewCommentRow `json:"comments,omitempty" jsonschema:"with review, the comments it makes on lines of the changes"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "pull_reviews",
		Description: "List the reviews of a pull request: who approved, asked for changes or commented, on which commit, and whether each still counts. With review, one review and the comments it makes on lines of the changes; with comment, one such comment.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		issueArg

		Review  int64 `json:"review,omitempty"  jsonschema:"only this review, with its comments"`
		Comment int64 `json:"comment,omitempty" jsonschema:"only this comment of that review"`
		pageArg
	},
	) (*mcp.CallToolResult, reviewsOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, reviewsOut{}, err
		}
		number, err := number(in.Number, "number")
		if err != nil {
			return nil, reviewsOut{}, err
		}
		switch {
		case in.Comment > 0 && in.Review <= 0:
			return nil, reviewsOut{}, errors.New("comment needs review: the review it is in")
		case in.Comment > 0:
			got, gerr := r.fj.RepoGetPullReviewComment(ctx, repo.Owner, repo.Name, number, in.Review, in.Comment)
			if gerr != nil {
				return nil, reviewsOut{}, fmt.Errorf("comment %d of review %d could not be read: %w", in.Comment, in.Review, refusal(gerr))
			}

			return nil, reviewsOut{Comments: []reviewCommentRow{reviewCommentRowOf(got.Answer)}, Total: 1}, nil
		case in.Review > 0:
			review, gerr := r.reviewGet(ctx, repo, number, in.Review)
			if gerr != nil {
				return nil, reviewsOut{}, gerr
			}
			got, gerr := r.fj.RepoGetPullReviewComments(ctx, repo.Owner, repo.Name, number, in.Review)
			if gerr != nil {
				return nil, reviewsOut{}, fmt.Errorf("the comments of review %d could not be read: %w", in.Review, refusal(gerr))
			}
			out := reviewsOut{Reviews: []reviewRow{reviewRowOf(review)}, Comments: []reviewCommentRow{}, Total: 1}
			for i := range got.Answer {
				out.Comments = append(out.Comments, reviewCommentRowOf(&got.Answer[i]))
			}

			return nil, out, nil
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.PullReview, int, error) {
			got, gerr := r.fj.RepoListPullReviewsWindow(ctx, repo.Owner, repo.Name, number, offset, limit)

			return got.Items, got.Total, gerr
		})
		if err != nil {
			return nil, reviewsOut{}, fmt.Errorf("the reviews of #%d of %s could not be listed: %w", number, repo, refusal(err))
		}
		out := reviewsOut{Reviews: make([]reviewRow, 0, len(rows)), pageOut: page}
		for i := range rows {
			out.Reviews = append(out.Reviews, reviewRowOf(&rows[i]))
		}

		return nil, out, nil
	})

	type reviewChangeOut struct {
		Review  *reviewRow `json:"review,omitempty"  jsonschema:"the review as Forgejo has it now"`
		Changes []string   `json:"changes"`
		DryRun  bool       `json:"dry_run,omitempty"`
		Note    string     `json:"note,omitempty"`
	}
	type lineComment struct {
		Path    string `json:"path"               jsonschema:"the changed file"`
		Line    int64  `json:"line,omitempty"     jsonschema:"the line in the file as changed"`
		OldLine int64  `json:"old_line,omitempty" jsonschema:"or the line in the file as it was, for a line taken away"`
		Body    string `json:"body"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "pull_review_create",
		Description: "Review a pull request as the token's user: approve it, ask for changes, or comment, with comments on lines of the changes; or with pending begin a review to add to and send later. The author of a pull request cannot approve it or ask for changes.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		issueArg
		dryRunArg

		Verdict  string        `json:"verdict"            jsonschema:"approve, request_changes, comment, or pending to begin a review and send it later"`
		Body     string        `json:"body,omitempty"     jsonschema:"what to say of it as a whole"`
		Comments []lineComment `json:"comments,omitempty" jsonschema:"comments on lines of the changes"`
		Commit   string        `json:"commit,omitempty"   jsonschema:"the commit reviewed; its branch's newest unless given"`
	},
	) (*mcp.CallToolResult, reviewChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, reviewChangeOut{}, err
		}
		number, err := number(in.Number, "number")
		if err != nil {
			return nil, reviewChangeOut{}, err
		}
		event, err := reviewEvent(in.Verdict, true)
		if err != nil {
			return nil, reviewChangeOut{}, err
		}
		if event == "REQUEST_CHANGES" && strings.TrimSpace(in.Body) == "" && len(in.Comments) == 0 {
			return nil, reviewChangeOut{}, errors.New("body is required to ask for changes: say what they are")
		}
		comments := make([]forgejo.CreatePullReviewComment, 0, len(in.Comments))
		for _, c := range in.Comments {
			if strings.TrimSpace(c.Path) == "" || strings.TrimSpace(c.Body) == "" || (c.Line > 0) == (c.OldLine > 0) {
				return nil, reviewChangeOut{}, errors.New("each comment takes path, body, and line or old_line: one of the two")
			}
			comments = append(comments, forgejo.CreatePullReviewComment{Path: strings.TrimSpace(c.Path), Body: c.Body, NewPosition: c.Line, OldPosition: c.OldLine})
		}
		pull, err := r.pullGet(ctx, repo, number)
		if err != nil {
			return nil, reviewChangeOut{}, err
		}
		out := reviewChangeOut{Changes: []string{}, DryRun: in.DryRun}
		said := fmt.Sprintf("review #%d: %s", number, strings.ToLower(strings.ReplaceAll(event, "_", " ")))
		if event == "PENDING" {
			said = fmt.Sprintf("begin a review of #%d, to send later", number)
		}
		if len(comments) > 0 {
			said += ", with " + several(len(comments), "comment") + " on lines"
		}
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)

			return nil, out, nil
		}
		got, err := r.fj.RepoCreatePullReview(ctx, repo.Owner, repo.Name, number, forgejo.CreatePullReviewOptions{
			Event: event, Body: in.Body, Comments: comments, CommitId: cmp.Or(strings.TrimSpace(in.Commit), pullDetailOf(pull).HeadSHA),
		})
		if err != nil {
			return nil, out, fmt.Errorf("the review of #%d of %s was not made: %w", number, repo, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))
		row := reviewRowOf(got.Answer)
		out.Review = &row
		if event == "PENDING" {
			out.Note = fmt.Sprintf("it is review %d, which nobody else sees until pull_review_submit sends it", row.ID)
		}

		return nil, out, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "pull_review_submit",
		Description: "Send a review begun as pending, with its verdict: approve, request_changes or comment.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		reviewArg
		dryRunArg

		Verdict string `json:"verdict"        jsonschema:"approve, request_changes or comment"`
		Body    string `json:"body,omitempty" jsonschema:"what to say of it as a whole"`
	},
	) (*mcp.CallToolResult, reviewChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, reviewChangeOut{}, err
		}
		number, err := number(in.Number, "number")
		if err != nil {
			return nil, reviewChangeOut{}, err
		}
		event, err := reviewEvent(in.Verdict, false)
		if err != nil {
			return nil, reviewChangeOut{}, err
		}
		now, err := r.reviewGet(ctx, repo, number, in.Review)
		if err != nil {
			return nil, reviewChangeOut{}, err
		}
		was := reviewRowOf(now)
		if was.State != "pending" {
			return nil, reviewChangeOut{Review: &was}, fmt.Errorf("review %d was sent already, as %s", in.Review, was.State)
		}
		out := reviewChangeOut{Review: &was, Changes: []string{}, DryRun: in.DryRun}
		said := fmt.Sprintf("send review %d of #%d: %s", in.Review, number, strings.ToLower(strings.ReplaceAll(event, "_", " ")))
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)

			return nil, out, nil
		}
		got, err := r.fj.RepoSubmitPullReview(ctx, repo.Owner, repo.Name, number, in.Review, forgejo.SubmitPullReviewOptions{Event: event, Body: in.Body})
		if err != nil {
			return nil, out, fmt.Errorf("review %d of #%d was not sent: %w", in.Review, number, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))
		row := reviewRowOf(got.Answer)
		out.Review = &row

		return nil, out, nil
	})

	type reviewCommentOut struct {
		Comment *reviewCommentRow `json:"comment,omitempty"`
		Changes []string          `json:"changes"`
		DryRun  bool              `json:"dry_run,omitempty"`
		Note    string            `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "pull_review_comment_add",
		Description: "Add a comment on a line of a pull request's changes to a review begun as pending, before it is sent.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		reviewArg
		dryRunArg
		lineComment
	},
	) (*mcp.CallToolResult, reviewCommentOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, reviewCommentOut{}, err
		}
		number, err := number(in.Number, "number")
		if err != nil {
			return nil, reviewCommentOut{}, err
		}
		if strings.TrimSpace(in.Path) == "" || strings.TrimSpace(in.Body) == "" || (in.Line > 0) == (in.OldLine > 0) {
			return nil, reviewCommentOut{}, errors.New("path, body, and line or old_line are required: one of the two")
		}
		now, err := r.reviewGet(ctx, repo, number, in.Review)
		if err != nil {
			return nil, reviewCommentOut{}, err
		}
		if !strings.EqualFold(now.State, "pending") {
			return nil, reviewCommentOut{}, fmt.Errorf("review %d was sent already, and only a pending one takes more comments: begin another with pull_review_create", in.Review)
		}
		line := in.Line
		if line == 0 {
			line = in.OldLine
		}
		out := reviewCommentOut{Changes: []string{}, DryRun: in.DryRun}
		said := fmt.Sprintf("comment on %s line %d in review %d", in.Path, line, in.Review)
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)

			return nil, out, nil
		}
		got, err := r.fj.RepoCreatePullReviewComment(ctx, repo.Owner, repo.Name, number, in.Review, forgejo.CreatePullReviewComment{
			Path: strings.TrimSpace(in.Path), Body: in.Body, NewPosition: in.Line, OldPosition: in.OldLine,
		})
		if err != nil {
			return nil, out, fmt.Errorf("the comment was not added to review %d: %w", in.Review, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))
		row := reviewCommentRowOf(got.Answer)
		out.Comment = &row

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "pull_review_comment_delete",
		Description: "Delete a comment a review makes on a line of a pull request's changes. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		reviewArg
		confirmArg

		Comment int64 `json:"comment" jsonschema:"the comment, by its id"`
	},
	) (*mcp.CallToolResult, reviewCommentOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, reviewCommentOut{}, err
		}
		number, err := number(in.Number, "number")
		if err != nil {
			return nil, reviewCommentOut{}, err
		}
		got, err := r.fj.RepoGetPullReviewComment(ctx, repo.Owner, repo.Name, number, in.Review, in.Comment)
		if err != nil {
			return nil, reviewCommentOut{}, fmt.Errorf("comment %d of review %d could not be read: %w", in.Comment, in.Review, refusal(err))
		}
		row := reviewCommentRowOf(got.Answer)
		out := reviewCommentOut{Comment: &row, Changes: []string{}, DryRun: !in.Confirm}
		said := fmt.Sprintf("delete the comment by %s on %s line %d", row.By, row.Path, max(row.Line, row.OldLine))
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.RepoDeletePullReviewComment(ctx, repo.Owner, repo.Name, number, in.Review, in.Comment); err != nil {
			return nil, out, fmt.Errorf("comment %d of review %d was not deleted: %w", in.Comment, in.Review, refusal(err))
		}
		out.Changes, out.Comment = append(out.Changes, past(said)), nil

		return nil, out, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "pull_review_dismiss",
		Description: "Set an approval or a request for changes aside so it no longer counts toward a merge, saying why; or with dismissed false let it count again. Only those who can write to the repository may.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		reviewArg
		dryRunArg

		Dismissed *bool  `json:"dismissed,omitempty" jsonschema:"true (the default) sets it aside, false lets it count again"`
		Message   string `json:"message,omitempty"   jsonschema:"why it is set aside"`
		Priors    bool   `json:"priors,omitempty"    jsonschema:"set aside the same reviewer's earlier reviews too"`
	},
	) (*mcp.CallToolResult, reviewChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, reviewChangeOut{}, err
		}
		number, err := number(in.Number, "number")
		if err != nil {
			return nil, reviewChangeOut{}, err
		}
		now, err := r.reviewGet(ctx, repo, number, in.Review)
		if err != nil {
			return nil, reviewChangeOut{}, err
		}
		was := reviewRowOf(now)
		want := in.Dismissed == nil || *in.Dismissed
		if want && was.State != "approved" && was.State != "request_changes" {
			return nil, reviewChangeOut{Review: &was}, fmt.Errorf("review %d is a %s, and only an approval or a request for changes counts toward a merge, so there is nothing to set aside", in.Review, was.State)
		}
		c := &changes{dryRun: in.DryRun}
		out := reviewChangeOut{Review: &was, DryRun: in.DryRun}
		if !c.choice(was.Dismissed, &want, "set aside the review by "+was.By, fmt.Sprintf("let the review by %s count again", was.By)) {
			out.Changes, out.Note = c.list(), "nothing to do: it is that way already"

			return nil, out, nil
		}
		out.Changes = c.list()
		if in.DryRun {
			return nil, out, nil
		}
		var got *forgejo.PullReview
		if want {
			res, err := r.fj.RepoDismissPullReview(ctx, repo.Owner, repo.Name, number, in.Review, forgejo.DismissPullReviewOptions{Message: in.Message, Priors: new(in.Priors)})
			if err != nil {
				return nil, reviewChangeOut{Review: &was, Changes: []string{}}, fmt.Errorf("review %d of #%d was not set aside: %w", in.Review, number, refusal(err))
			}
			got = res.Answer
		} else {
			res, err := r.fj.RepoUnDismissPullReview(ctx, repo.Owner, repo.Name, number, in.Review)
			if err != nil {
				return nil, reviewChangeOut{Review: &was, Changes: []string{}}, fmt.Errorf("review %d of #%d was not let count again: %w", in.Review, number, refusal(err))
			}
			got = res.Answer
		}
		row := reviewRowOf(got)
		out.Review = &row

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "pull_review_delete",
		Description: "Delete a review, with its comments on lines. Only its own author may, and only one not yet sent, or the repository's administrators. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		reviewArg
		confirmArg
	},
	) (*mcp.CallToolResult, reviewChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, reviewChangeOut{}, err
		}
		number, err := number(in.Number, "number")
		if err != nil {
			return nil, reviewChangeOut{}, err
		}
		now, err := r.reviewGet(ctx, repo, number, in.Review)
		if err != nil {
			return nil, reviewChangeOut{}, err
		}
		was := reviewRowOf(now)
		out := reviewChangeOut{Review: &was, Changes: []string{}, DryRun: !in.Confirm}
		said := fmt.Sprintf("delete the %s review by %s, with its %s", was.State, was.By, several(int(was.Comments), "comment"))
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.RepoDeletePullReview(ctx, repo.Owner, repo.Name, number, in.Review); err != nil {
			return nil, out, fmt.Errorf("review %d of #%d was not deleted: %w", in.Review, number, refusal(err))
		}
		out.Changes, out.Review = append(out.Changes, past(said)), nil

		return nil, out, nil
	})
}
