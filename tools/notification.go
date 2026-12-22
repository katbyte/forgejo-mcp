package tools

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/pandorest/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// threadRow is one notification: something that happened in an issue, a pull request, a commit or a repository the token's user follows.
type threadRow struct {
	ID      int64  `json:"id"`
	Repo    string `json:"repo,omitempty"`
	Kind    string `json:"kind"             jsonschema:"issue, pull, commit or repository"`
	Title   string `json:"title"`
	State   string `json:"state,omitempty"  jsonschema:"for an issue or pull request, open, closed or merged"`
	Unread  bool   `json:"unread,omitempty"`
	Pinned  bool   `json:"pinned,omitempty"`
	Updated string `json:"updated"`
	URL     string `json:"url,omitempty"    jsonschema:"its page, or its latest comment's"`
}

func threadRowOf(t *forgejo.NotificationThread) threadRow {
	row := threadRow{ID: t.Id, Unread: t.Unread, Pinned: t.Pinned, Updated: when(t.UpdatedAt)}
	if t.Repository != nil {
		row.Repo = t.Repository.FullName
	}
	if s := t.Subject; s != nil {
		row.Kind, row.Title, row.State = strings.ToLower(s.Type), s.Title, s.State
		row.URL = s.HtmlUrl
		if s.LatestCommentHtmlUrl != "" {
			row.URL = s.LatestCommentHtmlUrl
		}
	}

	return row
}

// notifyStates is each state a notification is in, as Forgejo filters and marks them.
var notifyStates = []string{"unread", "read", "pinned"}

func notifyStatesOf(given []string) ([]string, error) {
	out := make([]string, 0, len(given))
	for _, s := range given {
		s = strings.ToLower(strings.TrimSpace(s))
		if !slices.Contains(notifyStates, s) {
			return nil, fmt.Errorf("status %q is not one: it is unread, read or pinned", s)
		}
		out = append(out, s)
	}

	return out, nil
}

//nolint:gocyclo // two tools registered in one function, each a handler of its own: the count is theirs added up
func registerNotificationTools(r *registry) {
	type notificationsOut struct {
		Notifications []threadRow `json:"notifications"`
		pageOut

		New int64 `json:"new,omitempty" jsonschema:"how many are unread, across every repository"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "notification_list",
		Description: "List the token's user's notifications, newest first: unread and pinned ones unless told otherwise, in every repository or one. Or with id, one of them.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		Repo   any      `json:"repo,omitempty"   jsonschema:"only those of this repository"`
		ID     int64    `json:"id,omitempty"     jsonschema:"only this notification"`
		Status []string `json:"status,omitempty" jsonschema:"only those in these states: unread, read or pinned; unread and pinned unless given"`
		Kind   []string `json:"kind,omitempty"   jsonschema:"only those of these: issue, pull or repository"`
		Since  string   `json:"since,omitempty"  jsonschema:"only those updated after this time, as 2026-01-31 or 2026-01-31T09:00:00Z"`
		Before string   `json:"before,omitempty" jsonschema:"only those updated before this time"`
		pageArg
	},
	) (*mcp.CallToolResult, notificationsOut, error) {
		if in.ID > 0 {
			got, err := r.fj.NotifyGetThread(ctx, in.ID)
			switch {
			case client.IsNotFound(err):
				return nil, notificationsOut{}, fmt.Errorf("the token's user has no notification %d", in.ID)
			case err != nil:
				return nil, notificationsOut{}, fmt.Errorf("notification %d could not be read: %w", in.ID, refusal(err))
			}

			return nil, notificationsOut{Notifications: []threadRow{threadRowOf(got.Answer)}, Total: 1}, nil
		}
		status, err := notifyStatesOf(in.Status)
		if err != nil {
			return nil, notificationsOut{}, err
		}
		kinds := make([]string, 0, len(in.Kind))
		for _, k := range in.Kind {
			k = strings.ToLower(strings.TrimSpace(k))
			if k != "issue" && k != "pull" && k != "repository" {
				return nil, notificationsOut{}, fmt.Errorf("kind %q is not one: it is issue, pull or repository", k)
			}
			kinds = append(kinds, k)
		}
		var since, before forgejo.Time
		if strings.TrimSpace(in.Since) != "" {
			if since, err = moment(in.Since, "since"); err != nil {
				return nil, notificationsOut{}, err
			}
		}
		if strings.TrimSpace(in.Before) != "" {
			if before, err = moment(in.Before, "before"); err != nil {
				return nil, notificationsOut{}, err
			}
		}
		// all is never sent: Forgejo then ignores the states asked for, and the states alone pick every one there is
		var fetch readWindow[forgejo.NotificationThread]
		where := "the token's user"
		if in.Repo != nil {
			repo, gerr := r.repoOf(ctx, repoArg{Repo: in.Repo})
			if gerr != nil {
				return nil, notificationsOut{}, gerr
			}
			where = repo.String()
			fetch = func(ctx context.Context, offset, limit int) ([]forgejo.NotificationThread, int, error) {
				got, gerr := r.fj.NotifyGetRepoListWindow(ctx, repo.Owner, repo.Name, offset, limit, forgejo.NotifyGetRepoListOptions{StatusTypes: status, SubjectType: kinds, Since: since, Before: before})

				return got.Items, got.Total, gerr
			}
		} else {
			fetch = func(ctx context.Context, offset, limit int) ([]forgejo.NotificationThread, int, error) {
				got, gerr := r.fj.NotifyGetListWindow(ctx, offset, limit, forgejo.NotifyGetListOptions{StatusTypes: status, SubjectType: kinds, Since: since, Before: before})

				return got.Items, got.Total, gerr
			}
		}
		rows, page, err := windowOf(ctx, in.pageArg, fetch)
		if err != nil {
			return nil, notificationsOut{}, fmt.Errorf("the notifications of %s could not be listed: %w", where, refusal(err))
		}
		out := notificationsOut{Notifications: make([]threadRow, 0, len(rows)), pageOut: page}
		for i := range rows {
			out.Notifications = append(out.Notifications, threadRowOf(&rows[i]))
		}
		if got, err := r.fj.NotifyNewAvailable(ctx); err == nil && got.Answer != nil {
			out.New = got.Answer.New
		}

		return nil, out, nil
	})

	type markOut struct {
		Notifications []threadRow `json:"notifications,omitempty" jsonschema:"those marked, as they are now"`
		Changes       []string    `json:"changes"`
		DryRun        bool        `json:"dry_run,omitempty"`
		Note          string      `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "notification_mark",
		Description: "Mark the token's user's notifications read, unread or pinned: one by its id, or all of those in a state, in every repository or one. Unread ones are marked read unless told otherwise.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		dryRunArg

		Repo   any      `json:"repo,omitempty"   jsonschema:"only those of this repository"`
		ID     int64    `json:"id,omitempty"     jsonschema:"only this notification"`
		To     string   `json:"to,omitempty"     jsonschema:"read (the default), unread or pinned"`
		Status []string `json:"status,omitempty" jsonschema:"which to mark, by the state they are in: unread unless given"`
		Before string   `json:"before,omitempty" jsonschema:"only those updated before this time, so any that come in meanwhile are left as they are"`
	},
	) (*mcp.CallToolResult, markOut, error) {
		to := strings.ToLower(strings.TrimSpace(in.To))
		if to == "" {
			to = "read"
		}
		if !slices.Contains(notifyStates, to) {
			return nil, markOut{}, fmt.Errorf("to is %q: it is read, unread or pinned", in.To)
		}
		status, err := notifyStatesOf(in.Status)
		if err != nil {
			return nil, markOut{}, err
		}
		if len(status) == 0 {
			status = []string{"unread"}
		}
		out := markOut{Changes: []string{}, DryRun: in.DryRun}
		if in.ID > 0 {
			if in.Repo != nil || len(in.Status) > 0 || in.Before != "" {
				return nil, markOut{}, errors.New("give id alone, or repo, status and before to pick several")
			}
			now, gerr := r.fj.NotifyGetThread(ctx, in.ID)
			switch {
			case client.IsNotFound(gerr):
				return nil, markOut{}, fmt.Errorf("the token's user has no notification %d", in.ID)
			case gerr != nil:
				return nil, markOut{}, fmt.Errorf("notification %d could not be read: %w", in.ID, refusal(gerr))
			}
			was := threadRowOf(now.Answer)
			state := "read"
			switch {
			case was.Pinned:
				state = "pinned"
			case was.Unread:
				state = "unread"
			}
			out.Notifications = []threadRow{was}
			if state == to {
				out.Note = "nothing to do: it is " + to + " already"

				return nil, out, nil
			}
			said := fmt.Sprintf("mark %q %s", was.Title, to)
			if in.DryRun {
				out.Changes = append(out.Changes, "would "+said)

				return nil, out, nil
			}
			got, gerr := r.fj.NotifyReadThread(ctx, in.ID, forgejo.NotifyReadThreadOptions{ToStatus: to})
			if gerr != nil {
				return nil, out, fmt.Errorf("notification %d was not marked: %w", in.ID, refusal(gerr))
			}
			out.Changes = append(out.Changes, past(said))
			if got.Answer != nil {
				out.Notifications = []threadRow{threadRowOf(got.Answer)}
			}

			return nil, out, nil
		}
		var before forgejo.Time
		if strings.TrimSpace(in.Before) != "" {
			if before, err = moment(in.Before, "before"); err != nil {
				return nil, markOut{}, err
			}
		}
		var repo *repoRef
		where := "every repository"
		if in.Repo != nil {
			got, gerr := r.repoOf(ctx, repoArg{Repo: in.Repo})
			if gerr != nil {
				return nil, markOut{}, gerr
			}
			repo, where = &got, got.String()
		}
		// those that would be marked are read first, so a dry run can say how many and the answer can say which
		threads := r.fj.NotifyGetListEach(ctx, forgejo.NotifyGetListOptions{StatusTypes: status, Before: before})
		if repo != nil {
			threads = r.fj.NotifyGetRepoListEach(ctx, repo.Owner, repo.Name, forgejo.NotifyGetRepoListOptions{StatusTypes: status, Before: before})
		}
		pending, err := everyRow(5000, threads)
		if err != nil {
			return nil, markOut{}, fmt.Errorf("the notifications of %s could not be listed: %w", where, refusal(err))
		}
		if len(pending) == 0 {
			out.Note = fmt.Sprintf("nothing to do: there is no %s notification in %s", strings.Join(status, " or "), where)

			return nil, out, nil
		}
		said := fmt.Sprintf("mark %s in %s %s", several(len(pending), strings.Join(status, " or ")+" notification"), where, to)
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)
			for i := range pending {
				out.Notifications = append(out.Notifications, threadRowOf(&pending[i]))
			}

			return nil, out, nil
		}
		var got []forgejo.NotificationThread
		if repo != nil {
			res, e := r.fj.NotifyReadRepoList(ctx, repo.Owner, repo.Name, forgejo.NotifyReadRepoListOptions{StatusTypes: status, ToStatus: to, LastReadAt: before})
			got, err = res.Answer, e
		} else {
			res, e := r.fj.NotifyReadList(ctx, forgejo.NotifyReadListOptions{StatusTypes: status, ToStatus: to, LastReadAt: before})
			got, err = res.Answer, e
		}
		if err != nil {
			return nil, out, fmt.Errorf("the notifications of %s were not marked: %w", where, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))
		for i := range got {
			out.Notifications = append(out.Notifications, threadRowOf(&got[i]))
		}

		return nil, out, nil
	})
}
