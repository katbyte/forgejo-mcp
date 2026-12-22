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

// cronRow is one of the server's own tasks that run on a schedule.
type cronRow struct {
	Name     string `json:"name"`
	Schedule string `json:"schedule"       jsonschema:"when it runs, as @every 10m or a cron line"`
	Next     string `json:"next,omitempty"`
	Last     string `json:"last,omitempty"`
	Runs     int64  `json:"runs"           jsonschema:"how often it has run since the server started"`
}

func cronRowOf(c *forgejo.Cron) cronRow {
	return cronRow{Name: c.Name, Schedule: c.Schedule, Next: when(c.Next), Last: when(c.Prev), Runs: c.ExecTimes}
}

// namesOf is the names given, trimmed and without repeats, which Forgejo refuses.
func namesOf(given []string) []string {
	out := []string{}
	for _, f := range given {
		if f = strings.TrimSpace(f); f != "" && !slices.Contains(out, f) {
			out = append(out, f)
		}
	}

	return out
}

//nolint:gocyclo,maintidx // seven tools registered in one function, each a handler of its own: the count is theirs added up
func registerAdminServerTools(r *registry) {
	crons := func(ctx context.Context) ([]forgejo.Cron, error) {
		all, err := everyRow(500, r.fj.AdminCronListEach(ctx))
		if err != nil {
			return nil, fmt.Errorf("the server's tasks could not be listed: %w", refusal(err))
		}

		return all, nil
	}

	type cronsOut struct {
		Tasks []cronRow `json:"tasks"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "admin_cron_list",
		Description: "List the server's own tasks that run on a schedule: mirror updates, clean-ups, health checks and the like, with when each runs next and last ran. Needs an administrator's token.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		pageArg
	},
	) (*mcp.CallToolResult, cronsOut, error) {
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.Cron, int, error) {
			got, err := r.fj.AdminCronListWindow(ctx, offset, limit)

			return got.Items, got.Total, err
		})
		if err != nil {
			return nil, cronsOut{}, fmt.Errorf("the server's tasks could not be listed: %w", refusal(err))
		}
		out := cronsOut{Tasks: make([]cronRow, 0, len(rows)), pageOut: page}
		for i := range rows {
			out.Tasks = append(out.Tasks, cronRowOf(&rows[i]))
		}

		return nil, out, nil
	})

	type cronRunOut struct {
		Task    *cronRow `json:"task,omitempty"`
		Changes []string `json:"changes"`
		DryRun  bool     `json:"dry_run,omitempty"`
		Note    string   `json:"note,omitempty"`
	}
	add(r, deleteTool, &mcp.Tool{
		Name:        "admin_cron_run",
		Description: "Run one of the server's scheduled tasks now. Some delete things, such as inactive accounts, repositories whose files are gone, or old archives, so nothing is done without confirm. Needs an administrator's token.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		confirmArg

		Task string `json:"task" jsonschema:"the task, by its name as admin_cron_list gives it"`
	},
	) (*mcp.CallToolResult, cronRunOut, error) {
		name, err := required(in.Task, "task", "the task's name, as admin_cron_list gives it")
		if err != nil {
			return nil, cronRunOut{}, err
		}
		all, err := crons(ctx)
		if err != nil {
			return nil, cronRunOut{}, err
		}
		i := slices.IndexFunc(all, func(c forgejo.Cron) bool { return c.Name == name })
		if i < 0 {
			return nil, cronRunOut{}, fmt.Errorf("the server has no task %s: admin_cron_list lists them", name)
		}
		was := cronRowOf(&all[i])
		out := cronRunOut{Task: &was, Changes: []string{}, DryRun: !in.Confirm}
		said := "start the task " + name
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.AdminCronRun(ctx, name); err != nil {
			return nil, out, fmt.Errorf("the task %s was not started: %w", name, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))
		out.Note = "it runs on the server by itself: admin_cron_list shows when it last ran"

		return nil, out, nil
	})

	type unadoptedOut struct {
		Repos []string `json:"repos" jsonschema:"each as owner/name"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "admin_unadopted_list",
		Description: "List the repositories on the server's disk that Forgejo does not know of, such as ones copied in by hand or left by a failed delete. Needs an administrator's token.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		Pattern string `json:"pattern,omitempty" jsonschema:"only those matching this, as acme/* or */backup*"`
		pageArg
	},
	) (*mcp.CallToolResult, unadoptedOut, error) {
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]string, int, error) {
			got, err := r.fj.AdminUnadoptedListWindow(ctx, offset, limit, forgejo.AdminUnadoptedListOptions{Query: strings.TrimSpace(in.Pattern)})

			return got.Items, got.Total, err
		})
		if err != nil {
			return nil, unadoptedOut{}, fmt.Errorf("the repositories Forgejo does not know of could not be listed: %w", refusal(err))
		}

		return nil, unadoptedOut{Repos: rows, pageOut: page}, nil
	})

	type unadoptedChangeOut struct {
		Repo    string   `json:"repo"`
		Changes []string `json:"changes"`
		DryRun  bool     `json:"dry_run,omitempty"`
		Note    string   `json:"note,omitempty"`
		URL     string   `json:"url,omitempty"`
	}
	// unadopted is the owner and name of one repository Forgejo does not know of, checked to be among them.
	unadopted := func(ctx context.Context, given string) (string, string, error) {
		repo, err := required(given, "repo", "the repository, as owner/name")
		if err != nil {
			return "", "", err
		}
		owner, name, found := strings.Cut(repo, "/")
		if !found || owner == "" || name == "" {
			return "", "", fmt.Errorf("repo is %q: it is owner/name", given)
		}
		all, err := everyRow(5000, r.fj.AdminUnadoptedListEach(ctx, forgejo.AdminUnadoptedListOptions{Query: repo}))
		if err != nil {
			return "", "", fmt.Errorf("the repositories Forgejo does not know of could not be listed: %w", refusal(err))
		}
		if !slices.ContainsFunc(all, func(s string) bool { return strings.EqualFold(s, repo) }) {
			return "", "", fmt.Errorf("%s is not a repository on disk that Forgejo does not know of: admin_unadopted_list lists them", repo)
		}

		return owner, name, nil
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "admin_unadopted_adopt",
		Description: "Make a repository Forgejo does not know of, from its files on the server's disk, under the owner its folder is in. Needs an administrator's token. It is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		dryRunArg

		Repo string `json:"repo" jsonschema:"the repository, as owner/name, as admin_unadopted_list gives it"`
	},
	) (*mcp.CallToolResult, unadoptedChangeOut, error) {
		owner, name, err := unadopted(ctx, in.Repo)
		if err != nil {
			return nil, unadoptedChangeOut{}, err
		}
		repo := owner + "/" + name
		out := unadoptedChangeOut{Repo: repo, Changes: []string{}, DryRun: in.DryRun}
		said := "adopt " + repo
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)

			return nil, out, nil
		}
		if _, err := r.fj.AdminAdoptRepository(ctx, owner, name); err != nil {
			return nil, out, fmt.Errorf("%s was not adopted: %w", repo, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))
		got, err := r.fj.RepoGet(ctx, owner, name)
		if err != nil {
			return nil, out, fmt.Errorf("it was done, and could not be read back: %w", refusal(err))
		}
		out.URL = got.Answer.HtmlUrl

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "admin_unadopted_delete",
		Description: "Delete the files of a repository Forgejo does not know of from the server's disk. Needs an administrator's token. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		confirmArg

		Repo string `json:"repo" jsonschema:"the repository, as owner/name, as admin_unadopted_list gives it"`
	},
	) (*mcp.CallToolResult, unadoptedChangeOut, error) {
		owner, name, err := unadopted(ctx, in.Repo)
		if err != nil {
			return nil, unadoptedChangeOut{}, err
		}
		repo := owner + "/" + name
		out := unadoptedChangeOut{Repo: repo, Changes: []string{}, DryRun: !in.Confirm}
		said := "delete the files of " + repo
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.AdminDeleteUnadoptedRepository(ctx, owner, name); err != nil {
			return nil, out, fmt.Errorf("the files of %s were not deleted: %w", repo, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))

		return nil, out, nil
	})

	type flagsOut struct {
		Repo    string   `json:"repo"`
		Flags   []string `json:"flags"`
		Has     *bool    `json:"has,omitempty"     jsonschema:"with flag, whether the repository has it"`
		Changes []string `json:"changes,omitempty"`
		DryRun  bool     `json:"dry_run,omitempty"`
		Note    string   `json:"note,omitempty"`
	}
	flagsNow := func(ctx context.Context, repo repoRef) ([]string, error) {
		got, err := r.fj.RepoListFlags(ctx, repo.Owner, repo.Name)
		if err != nil {
			return nil, fmt.Errorf("the flags of %s could not be read: %w", repo, refusal(err))
		}

		return append([]string{}, got.Answer...), nil
	}
	add(r, readTool, &mcp.Tool{
		Name:        "admin_repo_flags",
		Description: "List the flags an administrator has put on a repository: words the server's own setup reads, which its owners cannot see or change; with flag, whether it has that one. Needs an administrator's token, and flags switched on in the server's settings.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg

		Flag string `json:"flag,omitempty" jsonschema:"only whether it has this flag"`
	},
	) (*mcp.CallToolResult, flagsOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, flagsOut{}, err
		}
		if flag := strings.TrimSpace(in.Flag); flag != "" {
			_, gerr := r.fj.RepoCheckFlag(ctx, repo.Owner, repo.Name, flag)
			if gerr != nil && !client.IsNotFound(gerr) {
				return nil, flagsOut{}, fmt.Errorf("whether %s has the flag %s could not be read: %w", repo, flag, refusal(gerr))
			}

			return nil, flagsOut{Repo: repo.String(), Flags: []string{}, Has: new(gerr == nil)}, nil
		}
		flags, err := flagsNow(ctx, repo)
		if err != nil {
			return nil, flagsOut{}, err
		}

		return nil, flagsOut{Repo: repo.String(), Flags: flags}, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "admin_repo_flags_set",
		Description: "Put flags on a repository or take them off, or with flags, set them all at once; an empty flags takes every one off. Needs an administrator's token. They are read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		dryRunArg

		Flags  []string `json:"flags,omitempty"  jsonschema:"in place of every flag it has"`
		Add    []string `json:"add,omitempty"    jsonschema:"flags to put on it"`
		Remove []string `json:"remove,omitempty" jsonschema:"flags to take off it"`
	},
	) (*mcp.CallToolResult, flagsOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, flagsOut{}, err
		}
		replace := in.Flags != nil
		if replace && (len(in.Add) > 0 || len(in.Remove) > 0) {
			return nil, flagsOut{}, errors.New("give flags, or add and remove, not both")
		}
		if !replace && len(in.Add) == 0 && len(in.Remove) == 0 {
			return nil, flagsOut{}, errNothingToChange
		}
		now, err := flagsNow(ctx, repo)
		if err != nil {
			return nil, flagsOut{}, err
		}
		add, remove := namesOf(in.Add), namesOf(in.Remove)
		if replace {
			want := namesOf(in.Flags)
			add = slices.DeleteFunc(slices.Clone(want), func(f string) bool { return slices.Contains(now, f) })
			remove = slices.DeleteFunc(slices.Clone(now), func(f string) bool { return slices.Contains(want, f) })
		} else {
			for _, f := range add {
				if slices.Contains(remove, f) {
					return nil, flagsOut{}, fmt.Errorf("%s is in both add and remove", f)
				}
			}
			add = slices.DeleteFunc(add, func(f string) bool { return slices.Contains(now, f) })
			remove = slices.DeleteFunc(remove, func(f string) bool { return !slices.Contains(now, f) })
		}
		c := &changes{dryRun: in.DryRun}
		if len(add) > 0 {
			c.line("put on %s", strings.Join(add, ", "))
		}
		if len(remove) > 0 {
			c.line("take off %s", strings.Join(remove, ", "))
		}
		out := flagsOut{Repo: repo.String(), Flags: now, Changes: c.list(), DryRun: in.DryRun}
		if !c.any() {
			out.Note = "nothing to do: it is that way already"

			return nil, out, nil
		}
		if in.DryRun {
			return nil, out, nil
		}
		switch {
		case replace && len(namesOf(in.Flags)) == 0:
			_, err = r.fj.RepoDeleteAllFlags(ctx, repo.Owner, repo.Name)
		case replace:
			_, err = r.fj.RepoReplaceAllFlags(ctx, repo.Owner, repo.Name, forgejo.ReplaceFlagsOption{Flags: namesOf(in.Flags)})
		default:
			for _, f := range add {
				if _, err = r.fj.RepoAddFlag(ctx, repo.Owner, repo.Name, f); err != nil {
					break
				}
			}
			for _, f := range remove {
				if err != nil {
					break
				}
				_, err = r.fj.RepoDeleteFlag(ctx, repo.Owner, repo.Name, f)
			}
		}
		if err != nil {
			return nil, flagsOut{Repo: repo.String(), Flags: now, Changes: []string{}}, fmt.Errorf("the flags of %s were not changed: %w", repo, refusal(err))
		}
		if out.Flags, err = flagsNow(ctx, repo); err != nil {
			return nil, out, fmt.Errorf("it was done, and could not be read back: %w", err)
		}

		return nil, out, nil
	})
}
