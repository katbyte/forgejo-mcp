package tools

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// spent is a time spent, in seconds, said as hours and minutes: 1h30m.
func spent(seconds int64) string {
	d := time.Duration(seconds) * time.Second
	if d < time.Minute {
		return d.String()
	}

	return strings.TrimSuffix(d.Truncate(time.Minute).String(), "0s")
}

// timeRow is one stretch of time spent on an issue, as someone tracked it.
type timeRow struct {
	ID      int64  `json:"id"`
	Issue   int64  `json:"issue,omitempty" jsonschema:"the issue or pull request, by its number"`
	Title   string `json:"title,omitempty"`
	Repo    string `json:"repo,omitempty"`
	User    string `json:"user"`
	Spent   string `json:"spent"           jsonschema:"how long, as 1h30m"`
	Seconds int64  `json:"seconds"`
	When    string `json:"when"            jsonschema:"when it was tracked"`
}

func timeRowsOf(all []forgejo.TrackedTime) []timeRow {
	rows := make([]timeRow, 0, len(all))
	for _, t := range all {
		row := timeRow{ID: t.Id, User: t.UserName, Spent: spent(t.Time), Seconds: t.Time, When: when(t.Created)}
		if t.Issue != nil {
			row.Issue, row.Title = t.Issue.Number, t.Issue.Title
			if t.Issue.Repository != nil {
				row.Repo = t.Issue.Repository.FullName
			}
		}
		rows = append(rows, row)
	}

	return rows
}

//nolint:gocyclo,maintidx // five tools registered in one function, each a handler of its own: the count is theirs added up
func registerIssueTimeTools(r *registry) {
	type timesOut struct {
		Times []timeRow `json:"times"`
		Spent string    `json:"spent" jsonschema:"the time on this page added up"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "issue_times",
		Description: "List the time tracked as spent: on one issue or pull request, across a repository, or without a repository the token's user's own everywhere; by who tracked it and when.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		Repo   any    `json:"repo,omitempty"   jsonschema:"the repository, as owner/name or its number; left out, the token's user's own time everywhere"`
		Number int64  `json:"number,omitempty" jsonschema:"only this issue or pull request"`
		User   string `json:"user,omitempty"   jsonschema:"only the time this user tracked; needs repo"`
		Since  string `json:"since,omitempty"  jsonschema:"only time tracked since this time, as 2026-10-09 or 2026-10-09T14:00:00Z"`
		Before string `json:"before,omitempty" jsonschema:"only time tracked before this time"`
		pageArg
	},
	) (*mcp.CallToolResult, timesOut, error) {
		since, err := moment(in.Since, "since")
		if err != nil {
			return nil, timesOut{}, err
		}
		before, err := moment(in.Before, "before")
		if err != nil {
			return nil, timesOut{}, err
		}
		user := strings.TrimSpace(in.User)
		var fetch readWindow[forgejo.TrackedTime]
		var where string
		switch {
		case in.Repo == nil && (in.Number > 0 || user != ""):
			return nil, timesOut{}, errors.New("number and user need repo: the repository the time was tracked in")
		case in.Repo == nil:
			where = "the token's user"
			fetch = func(ctx context.Context, offset, limit int) ([]forgejo.TrackedTime, int, error) {
				got, gerr := r.fj.UserCurrentTrackedTimesWindow(ctx, offset, limit, forgejo.UserCurrentTrackedTimesOptions{Since: since, Before: before})

				return got.Items, got.Total, gerr
			}
		default:
			repo, gerr := r.repoOf(ctx, repoArg{Repo: in.Repo})
			if gerr != nil {
				return nil, timesOut{}, gerr
			}
			where = repo.String()
			fetch = func(ctx context.Context, offset, limit int) ([]forgejo.TrackedTime, int, error) {
				got, gerr := r.fj.RepoTrackedTimesWindow(ctx, repo.Owner, repo.Name, offset, limit, forgejo.RepoTrackedTimesOptions{User: user, Since: since, Before: before})

				return got.Items, got.Total, gerr
			}
			if in.Number > 0 {
				where = fmt.Sprintf("#%d of %s", in.Number, repo)
				fetch = func(ctx context.Context, offset, limit int) ([]forgejo.TrackedTime, int, error) {
					got, gerr := r.fj.IssueTrackedTimesWindow(ctx, repo.Owner, repo.Name, in.Number, offset, limit, forgejo.IssueTrackedTimesOptions{User: user, Since: since, Before: before})

					return got.Items, got.Total, gerr
				}
			}
		}
		rows, page, err := windowOf(ctx, in.pageArg, fetch)
		if err != nil {
			return nil, timesOut{}, fmt.Errorf("the time tracked on %s could not be listed: %w", where, refusal(err))
		}
		out := timesOut{Times: timeRowsOf(rows), pageOut: page}
		var sum int64
		for _, t := range rows {
			sum += t.Time
		}
		out.Spent = spent(sum)

		return nil, out, nil
	})

	type timeChangeOut struct {
		Time    *timeRow `json:"time,omitempty"    jsonschema:"the time as Forgejo has it now"`
		Changes []string `json:"changes"`
		DryRun  bool     `json:"dry_run,omitempty"`
		Note    string   `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "issue_time_add",
		Description: "Track time spent on an issue or pull request, as the token's user, or as another user for an administrator. The repository has to track time.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		issueArg
		dryRunArg

		Spent string `json:"spent"          jsonschema:"how long, as 1h30m or 45m"`
		When  string `json:"when,omitempty" jsonschema:"when it was spent, as 2026-10-09; now unless given"`
		User  string `json:"user,omitempty" jsonschema:"track it as this user, which only an administrator can"`
	},
	) (*mcp.CallToolResult, timeChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, timeChangeOut{}, err
		}
		number, err := number(in.Number, "number")
		if err != nil {
			return nil, timeChangeOut{}, err
		}
		d, err := time.ParseDuration(strings.ReplaceAll(strings.TrimSpace(in.Spent), " ", ""))
		if err != nil || d < time.Second {
			return nil, timeChangeOut{}, fmt.Errorf("spent is %q: give how long, as 1h30m or 45m", in.Spent)
		}
		at, err := moment(in.When, "when")
		if err != nil {
			return nil, timeChangeOut{}, err
		}
		if _, err := r.issueGet(ctx, repo, number); err != nil {
			return nil, timeChangeOut{}, err
		}
		out := timeChangeOut{Changes: []string{}, DryRun: in.DryRun}
		said := fmt.Sprintf("track %s on #%d", spent(int64(d.Seconds())), number)
		if user := strings.TrimSpace(in.User); user != "" {
			said += " as " + user
		}
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)

			return nil, out, nil
		}
		got, err := r.fj.IssueAddTime(ctx, repo.Owner, repo.Name, number, forgejo.AddTimeOption{Time: int64(d.Seconds()), Created: at, UserName: strings.TrimSpace(in.User)})
		if err != nil {
			return nil, out, fmt.Errorf("the time was not tracked on #%d of %s: %w", number, repo, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))
		row := timeRowsOf([]forgejo.TrackedTime{*got.Answer})[0]
		out.Time = &row

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "issue_time_delete",
		Description: "Delete time tracked on an issue or pull request: one stretch by its id, or with all every stretch the token's user tracked on it. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		issueArg
		confirmArg

		ID  int64 `json:"id,omitempty"  jsonschema:"the stretch of time, by its id as issue_times gives it"`
		All bool  `json:"all,omitempty" jsonschema:"every stretch the token's user tracked on it"`
	},
	) (*mcp.CallToolResult, timeChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, timeChangeOut{}, err
		}
		number, err := number(in.Number, "number")
		if err != nil {
			return nil, timeChangeOut{}, err
		}
		if (in.ID > 0) == in.All {
			return nil, timeChangeOut{}, errors.New("give id or all, one of them: the stretch of time to delete, or every one the token's user tracked")
		}
		me, err := r.whoami(ctx)
		if err != nil {
			return nil, timeChangeOut{}, err
		}
		all, err := everyRow(5000, r.fj.IssueTrackedTimesEach(ctx, repo.Owner, repo.Name, number))
		if err != nil {
			return nil, timeChangeOut{}, fmt.Errorf("the time tracked on #%d of %s could not be listed: %w", number, repo, refusal(err))
		}
		out := timeChangeOut{Changes: []string{}, DryRun: !in.Confirm}
		var said string
		if in.ID > 0 {
			i := slices.IndexFunc(all, func(t forgejo.TrackedTime) bool { return t.Id == in.ID })
			if i < 0 {
				return nil, timeChangeOut{}, fmt.Errorf("#%d of %s has no tracked time %d: issue_times lists it", number, repo, in.ID)
			}
			row := timeRowsOf(all[i : i+1])[0]
			out.Time = &row
			said = fmt.Sprintf("delete %s %s tracked on #%d", row.Spent, row.User, number)
		} else {
			var sum int64
			for _, t := range all {
				if t.UserName == me.Login {
					sum += t.Time
				}
			}
			if sum == 0 {
				out.Note = fmt.Sprintf("nothing to do: %s has tracked no time on #%d", me.Login, number)

				return nil, out, nil
			}
			said = fmt.Sprintf("delete all %s %s tracked on #%d", spent(sum), me.Login, number)
		}
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if in.ID > 0 {
			_, err = r.fj.IssueDeleteTime(ctx, repo.Owner, repo.Name, number, in.ID)
		} else {
			_, err = r.fj.IssueResetTime(ctx, repo.Owner, repo.Name, number)
		}
		if err != nil {
			return nil, out, fmt.Errorf("the time on #%d of %s was not deleted: %w", number, repo, refusal(err))
		}
		out.Changes, out.Time = append(out.Changes, past(said)), nil

		return nil, out, nil
	})

	type stopwatchRow struct {
		Repo    string `json:"repo"`
		Issue   int64  `json:"issue"`
		Title   string `json:"title"`
		Started string `json:"started"`
		Running string `json:"running" jsonschema:"how long it has run, as 1h30m"`
	}
	type stopwatchesOut struct {
		Stopwatches []stopwatchRow `json:"stopwatches"`
		pageOut
	}
	stopwatches := func(ctx context.Context, in pageArg) ([]stopwatchRow, pageOut, error) {
		rows, page, err := windowOf(ctx, in, func(ctx context.Context, offset, limit int) ([]forgejo.StopWatch, int, error) {
			got, err := r.fj.UserGetStopWatchesWindow(ctx, offset, limit)

			return got.Items, got.Total, err
		})
		if err != nil {
			return nil, pageOut{}, fmt.Errorf("the token's user's stopwatches could not be listed: %w", refusal(err))
		}
		out := make([]stopwatchRow, 0, len(rows))
		for _, s := range rows {
			out = append(out, stopwatchRow{Repo: s.RepoOwnerName + "/" + s.RepoName, Issue: s.IssueIndex, Title: s.IssueTitle, Started: when(s.Created), Running: spent(s.Seconds)})
		}

		return out, page, nil
	}
	add(r, readTool, &mcp.Tool{
		Name:        "issue_stopwatches",
		Description: "List the token's user's running stopwatches: the issues they are timing now, and for how long.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		pageArg
	},
	) (*mcp.CallToolResult, stopwatchesOut, error) {
		rows, page, err := stopwatches(ctx, in.pageArg)
		if err != nil {
			return nil, stopwatchesOut{}, err
		}

		return nil, stopwatchesOut{Stopwatches: rows, pageOut: page}, nil
	})

	type stopwatchOut struct {
		Running *stopwatchRow `json:"running,omitempty" jsonschema:"the stopwatch on it now, if one runs"`
		Changes []string      `json:"changes"`
		DryRun  bool          `json:"dry_run,omitempty"`
		Note    string        `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "issue_stopwatch",
		Description: "Time work on an issue or pull request as the token's user: start a stopwatch, stop it, which tracks the time it ran, or cancel it, which tracks nothing.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		issueArg
		dryRunArg

		Action string `json:"action" jsonschema:"start, stop, or cancel"`
	},
	) (*mcp.CallToolResult, stopwatchOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, stopwatchOut{}, err
		}
		number, err := number(in.Number, "number")
		if err != nil {
			return nil, stopwatchOut{}, err
		}
		action := strings.ToLower(strings.TrimSpace(in.Action))
		if !slices.Contains([]string{"start", "stop", "cancel"}, action) {
			return nil, stopwatchOut{}, fmt.Errorf("action is %q: it is start, stop or cancel", in.Action)
		}
		running, _, err := stopwatches(ctx, pageArg{Limit: 1000})
		if err != nil {
			return nil, stopwatchOut{}, err
		}
		out := stopwatchOut{Changes: []string{}, DryRun: in.DryRun}
		if i := slices.IndexFunc(running, func(s stopwatchRow) bool { return s.Repo == repo.String() && s.Issue == number }); i >= 0 {
			out.Running = &running[i]
		}
		var said string
		switch {
		case action == "start" && out.Running != nil:
			out.Note = fmt.Sprintf("nothing to do: a stopwatch has run on #%d for %s", number, out.Running.Running)

			return nil, out, nil
		case action != "start" && out.Running == nil:
			out.Note = fmt.Sprintf("nothing to do: no stopwatch runs on #%d", number)

			return nil, out, nil
		case action == "start":
			said = fmt.Sprintf("start a stopwatch on #%d", number)
		case action == "stop":
			said = fmt.Sprintf("stop the stopwatch on #%d, tracking %s", number, out.Running.Running)
		default:
			said = fmt.Sprintf("cancel the stopwatch on #%d, tracking none of its %s", number, out.Running.Running)
		}
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)

			return nil, out, nil
		}
		switch action {
		case "start":
			_, err = r.fj.IssueStartStopWatch(ctx, repo.Owner, repo.Name, number)
		case "stop":
			_, err = r.fj.IssueStopStopWatch(ctx, repo.Owner, repo.Name, number)
		default:
			_, err = r.fj.IssueDeleteStopWatch(ctx, repo.Owner, repo.Name, number)
		}
		if err != nil {
			return nil, out, fmt.Errorf("the stopwatch on #%d of %s was not changed: %w", number, repo, refusal(err))
		}
		out.Changes, out.Running = append(out.Changes, past(said)), nil
		if action == "start" {
			if now, _, err := stopwatches(ctx, pageArg{Limit: 1000}); err == nil {
				if i := slices.IndexFunc(now, func(s stopwatchRow) bool { return s.Repo == repo.String() && s.Issue == number }); i >= 0 {
					out.Running = &now[i]
				}
			}
		}

		return nil, out, nil
	})
}
