package tools

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/pandorest/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// fullRef is a branch as Forgejo's lists of runs match it, as refs/heads/main; a ref given whole is kept.
func fullRef(given string) string {
	ref := strings.TrimSpace(given)
	if ref == "" || strings.HasPrefix(ref, "refs/") {
		return ref
	}

	return "refs/heads/" + ref
}

// runRow is one run of a workflow.
type runRow struct {
	Number        int64             `json:"number"                   jsonschema:"its number in the repository, as its address shows"`
	Workflow      string            `json:"workflow"`
	Title         string            `json:"title"`
	Event         string            `json:"event"                    jsonschema:"what started it"`
	Ref           string            `json:"ref,omitempty"            jsonschema:"the branch or tag it ran for"`
	Commit        string            `json:"commit,omitempty"`
	By            string            `json:"by,omitempty"`
	Status        string            `json:"status"                   jsonschema:"waiting, blocked, running, success, failure, cancelled or skipped"`
	NeedsApproval bool              `json:"needs_approval,omitempty" jsonschema:"from a fork, it waits for someone who can write to approve it"`
	Inputs        map[string]string `json:"inputs,omitempty"         jsonschema:"what it was started with, for one started by hand"`
	Started       string            `json:"started,omitempty"`
	Took          string            `json:"took,omitempty"`
	Created       string            `json:"created"`
	URL           string            `json:"url"`
}

func runRowOf(a *forgejo.ActionRun) runRow {
	row := runRow{
		Number: a.IndexInRepo, Workflow: a.WorkflowId, Title: a.Title, Event: cmp.Or(a.TriggerEvent, a.Event), Ref: a.Prettyref, Commit: a.CommitSha, Status: a.Status,
		NeedsApproval: a.NeedApproval, Started: when(a.Started), Created: when(a.Created), URL: a.HtmlUrl,
	}
	if a.TriggerUser != nil {
		row.By = a.TriggerUser.Login
	}
	if a.Duration > 0 {
		row.Took = time.Duration(a.Duration).Round(time.Second).String()
	}
	var payload struct {
		Inputs map[string]any `json:"inputs"`
	}
	if a.EventPayload != "" && json.Unmarshal([]byte(a.EventPayload), &payload) == nil && len(payload.Inputs) > 0 {
		row.Inputs = map[string]string{}
		for k, v := range payload.Inputs {
			row.Inputs[k] = fmt.Sprint(v)
		}
	}

	return row
}

// runStatuses is each state a run or a task is in, as Forgejo filters by it.
var runStatuses = []string{"unknown", "waiting", "running", "success", "failure", "cancelled", "skipped", "blocked"}

// statusesOf is the states given, checked: Forgejo refuses one it does not know.
func statusesOf(given []string) ([]string, error) {
	out := make([]string, 0, len(given))
	for _, s := range given {
		s = strings.ToLower(strings.TrimSpace(s))
		if !slices.Contains(runStatuses, s) {
			return nil, fmt.Errorf("status %q is not one: it is %s", s, strings.Join(runStatuses, ", "))
		}
		out = append(out, s)
	}

	return out, nil
}

// taskRow is one job of a run as a runner takes it.
type taskRow struct {
	ID       int64  `json:"id"`
	Run      int64  `json:"run"               jsonschema:"the number of the run it is a job of"`
	Job      string `json:"job"`
	Workflow string `json:"workflow"`
	Title    string `json:"title"`
	Event    string `json:"event"`
	Branch   string `json:"branch,omitempty"`
	Commit   string `json:"commit,omitempty"`
	Status   string `json:"status"`
	Started  string `json:"started,omitempty"`
	Updated  string `json:"updated,omitempty"`
	URL      string `json:"url"`
}

// jobRow is one job waiting for a runner to take it.
type jobRow struct {
	ID      int64    `json:"id"`
	Name    string   `json:"name"`
	Repo    string   `json:"repo,omitempty"`
	Status  string   `json:"status"`
	RunsOn  []string `json:"runs_on"           jsonschema:"the labels a runner needs to take it"`
	Needs   []string `json:"needs,omitempty"   jsonschema:"the jobs it waits for"`
	Attempt int64    `json:"attempt,omitempty"`
}

// actionPlace is where Actions settings and runners are kept: a repository, an organization, the token's own user, or the whole instance.
type actionPlace struct {
	Repo     any    `json:"repo,omitempty"     jsonschema:"a repository's, as owner/name or its number"`
	Org      string `json:"org,omitempty"      jsonschema:"or an organization's, for all its repositories"`
	Mine     bool   `json:"mine,omitempty"     jsonschema:"or the token's own user's, for all the repositories it owns"`
	Instance bool   `json:"instance,omitempty" jsonschema:"or the whole instance's, for administrators"`
}

// place is an actionPlace checked: which one it is, and its repository when it is one.
type place struct {
	kind string // repo, org, mine or instance
	repo repoRef
	org  string
	what string // how an answer names it, as "acme/a1" or "your own user"
}

// placeOf is the place a call names. Those that cannot be at the instance are told so plainly.
func (r *registry) placeOf(ctx context.Context, in actionPlace, instance bool) (place, error) {
	org := strings.TrimSpace(in.Org)
	given := 0
	for _, set := range []bool{in.Repo != nil, org != "", in.Mine, in.Instance} {
		if set {
			given++
		}
	}
	switch {
	case given != 1 && instance:
		return place{}, errors.New("give one of repo, org, mine or instance")
	case given != 1 || (in.Instance && !instance):
		return place{}, errors.New("give one of repo, org or mine: Forgejo keeps these for those, not for the instance")
	case in.Repo != nil:
		repo, err := r.repoOf(ctx, repoArg{Repo: in.Repo})
		if err != nil {
			return place{}, err
		}

		return place{kind: "repo", repo: repo, what: repo.String()}, nil
	case org != "":
		return place{kind: "org", org: org, what: org}, nil
	case in.Mine:
		return place{kind: "mine", what: "your own user"}, nil
	}

	return place{kind: "instance", what: "the instance"}, nil
}

//nolint:gocyclo,maintidx // four tools registered in one function, each a handler of its own: the count is theirs added up
func registerActionTools(r *registry) {
	type runsOut struct {
		Runs []runRow `json:"runs"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "action_runs",
		Description: "List the runs of a repository's workflows, newest first: what started each, for which branch and commit, and how it went; or with run, one of them.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg

		Run      int64    `json:"run,omitempty"      jsonschema:"only this run, by its number"`
		Workflow string   `json:"workflow,omitempty" jsonschema:"only those of this workflow, by its file name, as build.yml"`
		Ref      string   `json:"ref,omitempty"      jsonschema:"only those for this branch, or a whole ref as refs/tags/v1"`
		Commit   string   `json:"commit,omitempty"   jsonschema:"only those for this commit"`
		Event    []string `json:"event,omitempty"    jsonschema:"only those started by these, as push, pull_request, schedule or workflow_dispatch"`
		Status   []string `json:"status,omitempty"   jsonschema:"only those in these states: waiting, blocked, running, success, failure, cancelled or skipped"`
		pageArg
	},
	) (*mcp.CallToolResult, runsOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, runsOut{}, err
		}
		status, err := statusesOf(in.Status)
		if err != nil {
			return nil, runsOut{}, err
		}
		filter := forgejo.ListActionRunsOptions{Event: in.Event, Status: status, HeadSha: strings.TrimSpace(in.Commit), Ref: fullRef(in.Ref), WorkflowId: strings.TrimSpace(in.Workflow)}
		if in.Run > 0 {
			filter.RunNumber = &in.Run
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.ActionRun, int, error) {
			got, gerr := r.fj.ListActionRunsWindow(ctx, repo.Owner, repo.Name, offset, limit, filter)
			return got.Items, got.Total, gerr
		})
		if err != nil {
			return nil, runsOut{}, fmt.Errorf("the runs of %s could not be listed: %w", repo, refusal(err))
		}
		if in.Run > 0 && len(rows) == 0 {
			return nil, runsOut{}, fmt.Errorf("%s has no run %d", repo, in.Run)
		}
		out := runsOut{Runs: make([]runRow, 0, len(rows)), pageOut: page}
		for i := range rows {
			out.Runs = append(out.Runs, runRowOf(&rows[i]))
		}

		return nil, out, nil
	})

	type tasksOut struct {
		Tasks []taskRow `json:"tasks"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "action_tasks",
		Description: "List the jobs of a repository's runs as runners took them, newest first, each with its state.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg

		Status []string `json:"status,omitempty" jsonschema:"only those in these states: waiting, running, success, failure, cancelled or skipped"`
		pageArg
	},
	) (*mcp.CallToolResult, tasksOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, tasksOut{}, err
		}
		status, err := statusesOf(in.Status)
		if err != nil {
			return nil, tasksOut{}, err
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.ActionTask, int, error) {
			got, gerr := r.fj.ListActionTasksWindow(ctx, repo.Owner, repo.Name, offset, limit, forgejo.ListActionTasksOptions{Status: status})
			return got.Items, got.Total, gerr
		})
		if err != nil {
			return nil, tasksOut{}, fmt.Errorf("the tasks of %s could not be listed: %w", repo, refusal(err))
		}
		out := tasksOut{Tasks: make([]taskRow, 0, len(rows)), pageOut: page}
		for _, t := range rows {
			out.Tasks = append(out.Tasks, taskRow{
				ID: t.Id, Run: t.RunNumber, Job: t.Name, Workflow: t.WorkflowId, Title: t.DisplayTitle, Event: t.Event, Branch: t.HeadBranch, Commit: t.HeadSha, Status: t.Status,
				Started: when(t.RunStartedAt), Updated: when(t.UpdatedAt), URL: t.Url,
			})
		}

		return nil, out, nil
	})

	type jobsOut struct {
		Jobs []jobRow `json:"jobs"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "action_jobs",
		Description: "List the jobs waiting for a runner to take them in a repository, an organization's repositories, the token's own user's or the whole instance, and the labels a runner needs to take each.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		actionPlace

		Labels []string `json:"labels,omitempty" jsonschema:"only those a runner with these labels could take"`
	},
	) (*mcp.CallToolResult, jobsOut, error) {
		at, err := r.placeOf(ctx, in.actionPlace, true)
		if err != nil {
			return nil, jobsOut{}, err
		}
		labels := strings.Join(in.Labels, ",")
		var got []forgejo.ActionRunJob
		switch at.kind {
		case "repo":
			res, e := r.fj.RepoSearchRunJobs(ctx, at.repo.Owner, at.repo.Name, forgejo.RepoSearchRunJobsOptions{Labels: labels})
			got, err = res.Answer, e
		case "org":
			res, e := r.fj.OrgSearchRunJobs(ctx, at.org, forgejo.OrgSearchRunJobsOptions{Labels: labels})
			got, err = res.Answer, e
		case "mine":
			res, e := r.fj.UserSearchRunJobs(ctx, forgejo.UserSearchRunJobsOptions{Labels: labels})
			got, err = res.Answer, e
		default:
			res, e := r.fj.AdminGetActionRunJobs(ctx, forgejo.AdminGetActionRunJobsOptions{Labels: labels})
			got, err = res.Answer, e
		}
		if err != nil {
			return nil, jobsOut{}, fmt.Errorf("the waiting jobs of %s could not be listed: %w", at.what, refusal(err))
		}
		out := jobsOut{Jobs: make([]jobRow, 0, len(got))}
		names := map[int64]string{}
		for _, j := range got {
			row := jobRow{ID: j.Id, Name: j.Name, Status: j.Status, RunsOn: j.RunsOn, Needs: j.Needs, Attempt: j.Attempt}
			if at.kind == "repo" {
				row.Repo = at.repo.String()
			} else if j.RepoId > 0 {
				if _, seen := names[j.RepoId]; !seen {
					names[j.RepoId] = strconv.FormatInt(j.RepoId, 10)
					if repo, err := r.repoOf(ctx, repoArg{Repo: float64(j.RepoId)}); err == nil {
						names[j.RepoId] = repo.String()
					}
				}
				row.Repo = names[j.RepoId]
			}
			out.Jobs = append(out.Jobs, row)
		}

		return nil, out, nil
	})

	type dispatchOut struct {
		Run     *runRow  `json:"run,omitempty"     jsonschema:"the run it started, read back"`
		Jobs    []string `json:"jobs,omitempty"`
		Changes []string `json:"changes"`
		DryRun  bool     `json:"dry_run,omitempty"`
		Note    string   `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "action_dispatch",
		Description: "Start a run of a workflow by hand, for one that allows it, with the inputs it takes. Forgejo drops an input the workflow does not take; the answer names any it dropped.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		dryRunArg

		Workflow string            `json:"workflow"         jsonschema:"the workflow, by its file name, as build.yml"`
		Ref      string            `json:"ref,omitempty"    jsonschema:"the branch or tag to run it on; the default branch unless given"`
		Inputs   map[string]string `json:"inputs,omitempty" jsonschema:"what to start it with, by the names the workflow gives its inputs"`
	},
	) (*mcp.CallToolResult, dispatchOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, dispatchOut{}, err
		}
		workflow, err := required(in.Workflow, "workflow", "the workflow, by its file name")
		if err != nil {
			return nil, dispatchOut{}, err
		}
		ref := strings.TrimSpace(in.Ref)
		if ref == "" {
			got, gerr := r.repoGet(ctx, repo)
			if gerr != nil {
				return nil, dispatchOut{}, gerr
			}
			ref = got.DefaultBranch
		}
		out := dispatchOut{Changes: []string{}, DryRun: in.DryRun}
		said := fmt.Sprintf("start %s on %s", workflow, ref)
		if len(in.Inputs) > 0 {
			var with []string
			for _, k := range slices.Sorted(maps.Keys(in.Inputs)) {
				with = append(with, k+"="+in.Inputs[k])
			}
			said += ", with " + strings.Join(with, ", ")
		}
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)

			return nil, out, nil
		}
		got, err := r.fj.DispatchWorkflow(ctx, repo.Owner, repo.Name, workflow, forgejo.DispatchWorkflowOption{Ref: ref, Inputs: in.Inputs, ReturnRunInfo: new(true)})
		switch {
		case client.IsNotFound(err):
			return nil, out, fmt.Errorf("%s has no workflow %s on %s that can be started by hand", repo, workflow, ref)
		case err != nil:
			return nil, out, fmt.Errorf("%s was not started: %w", workflow, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))
		out.Jobs = got.Answer.Jobs
		run, err := r.fj.ActionRun(ctx, repo.Owner, repo.Name, got.Answer.Id)
		if err != nil {
			out.Note = fmt.Sprintf("it is run %d, which could not be read back: %v", got.Answer.RunNumber, refusal(err))

			return nil, out, nil
		}
		row := runRowOf(run.Answer)
		out.Run = &row
		var dropped []string
		for k := range in.Inputs {
			if _, kept := row.Inputs[k]; !kept {
				dropped = append(dropped, k)
			}
		}
		if len(dropped) > 0 {
			slices.Sort(dropped)
			out.Note = fmt.Sprintf("the workflow takes no input %s, so Forgejo dropped it", strings.Join(dropped, ", "))
		}

		return nil, out, nil
	})
}
