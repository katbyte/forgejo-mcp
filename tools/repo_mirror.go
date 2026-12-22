package tools

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/pandorest/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// pushMirrorRow is one push mirror: somewhere else a repository's branches are pushed to, on a schedule or on every push.
type pushMirrorRow struct {
	Name       string `json:"name"                  jsonschema:"its remote's name, which repo_push_mirror_delete takes"`
	To         string `json:"to"                    jsonschema:"the address it pushes to"`
	Interval   string `json:"interval,omitempty"    jsonschema:"how often it pushes, as 8h0m0s; 0s for only on a push"`
	OnPush     bool   `json:"on_push"               jsonschema:"it pushes whenever the repository is pushed to"`
	Branches   string `json:"branches,omitempty"    jsonschema:"the branches it pushes, as a pattern; all unless given"`
	LastPushed string `json:"last_pushed,omitempty"`
	LastError  string `json:"last_error,omitempty"  jsonschema:"what went wrong the last time it pushed, as the other end said it"`
	PublicKey  string `json:"public_key,omitempty"  jsonschema:"for one that pushes over SSH, the key the other end has to let in"`
	Created    string `json:"created,omitempty"`
}

func pushMirrorRowOf(m *forgejo.PushMirror) pushMirrorRow {
	return pushMirrorRow{
		Name: m.RemoteName, To: m.RemoteAddress, Interval: m.Interval, OnPush: m.SyncOnCommit, Branches: m.BranchFilter, LastPushed: when(m.LastUpdate), LastError: m.LastError,
		PublicKey: m.PublicKey, Created: when(m.Created),
	}
}

// forkStatusOut is how far a fork's branch is behind the repository it was forked from.
type forkStatusOut struct {
	Repo    string   `json:"repo"`
	Branch  string   `json:"branch"`
	Parent  string   `json:"parent"            jsonschema:"the repository it was forked from"`
	Behind  int64    `json:"behind"            jsonschema:"how many commits the parent's branch has that the fork's does not"`
	CanSync bool     `json:"can_sync"          jsonschema:"repo_fork_sync can bring it up to date: it is behind, and has nothing of its own the parent lacks"`
	Fork    string   `json:"fork_commit"       jsonschema:"the commit the fork's branch is at"`
	Base    string   `json:"parent_commit"     jsonschema:"the commit the parent's branch is at"`
	Changes []string `json:"changes,omitempty"`
	DryRun  bool     `json:"dry_run,omitempty"`
	Note    string   `json:"note,omitempty"`
}

// pushFailures is what went wrong with each push mirror of a repository whose last push failed, as the other end said it, or nothing when it cannot
// be read or none failed.
func (r *registry) pushFailures(ctx context.Context, repo repoRef) string {
	got, err := r.fj.RepoListPushMirrors(ctx, repo.Owner, repo.Name, forgejo.RepoListPushMirrorsOptions{Limit: new(forgejoPage)})
	if err != nil {
		return ""
	}

	var failed []string
	for _, m := range got.Answer {
		if said := strings.TrimSpace(m.LastError); said != "" {
			// Forgejo says the same once for each try, a line each
			said, _, _ = strings.Cut(said, "\n")
			failed = append(failed, fmt.Sprintf("the push to %s failed: %s", hookURL("", m.RemoteAddress), said))
		}
	}

	return strings.Join(failed, "; ")
}

//nolint:gocyclo,maintidx // a dozen tools registered in one function, each a handler of its own: the count is theirs added up
func registerRepoMirrorTools(r *registry) {
	add(r, writeTool, &mcp.Tool{
		Name:        "repo_mirror_sync",
		Description: "Bring a pull mirror up to date now, from where it is mirrored from, rather than waiting for its schedule. Forgejo does it in the background and answers at once; repo_get's mirror_updated says when it last finished.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		dryRunArg
	},
	) (*mcp.CallToolResult, repoChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, repoChangeOut{}, err
		}
		now, err := r.repoGet(ctx, repo)
		if err != nil {
			return nil, repoChangeOut{}, err
		}
		if !now.Mirror {
			return nil, repoChangeOut{}, fmt.Errorf("%s is no pull mirror: repo_push_mirror_sync pushes its push mirrors", repo)
		}
		out := repoChangeOut{Changes: []string{}, DryRun: in.DryRun}
		if in.DryRun {
			out.Changes = append(out.Changes, fmt.Sprintf("would bring %s up to date from %s", repo, now.OriginalUrl))

			return nil, out, nil
		}
		if _, err := r.fj.RepoMirrorSync(ctx, repo.Owner, repo.Name); err != nil {
			return nil, out, fmt.Errorf("%s was not brought up to date: %w", repo, refusal(err))
		}
		out.Changes = append(out.Changes, fmt.Sprintf("started bringing %s up to date from %s", repo, now.OriginalUrl))
		r.readBack(ctx, repo, &out)

		return nil, out, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "repo_convert",
		Description: "Turn a pull mirror into an ordinary repository: it stops being brought up to date from where it came from, and can be pushed to. It cannot be made a mirror again. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		confirmArg
	},
	) (*mcp.CallToolResult, repoChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, repoChangeOut{}, err
		}
		now, err := r.repoGet(ctx, repo)
		if err != nil {
			return nil, repoChangeOut{}, err
		}
		if !now.Mirror {
			return nil, repoChangeOut{}, fmt.Errorf("%s is no pull mirror, so there is nothing to turn into an ordinary repository", repo)
		}
		out := repoChangeOut{Changes: []string{}, DryRun: !in.Confirm}
		if !in.Confirm {
			out.Changes = append(out.Changes, fmt.Sprintf("would stop %s mirroring %s and make it an ordinary repository", repo, now.OriginalUrl))
			out.Note = "nothing was done: it cannot be made a mirror again. Call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.RepoConvert(ctx, repo.Owner, repo.Name); err != nil {
			return nil, out, fmt.Errorf("%s was not made an ordinary repository: %w", repo, refusal(err))
		}
		out.Changes = append(out.Changes, fmt.Sprintf("stopped %s mirroring %s: it is an ordinary repository", repo, now.OriginalUrl))
		r.readBack(ctx, repo, &out)

		return nil, out, nil
	})

	type pushMirrorsOut struct {
		Mirrors []pushMirrorRow `json:"mirrors"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "repo_push_mirrors",
		Description: "List a repository's push mirrors: the places its branches are pushed to, on a schedule or on every push, with when each last pushed and what went wrong if it did. One can be read by its name.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg

		Name string `json:"name,omitempty" jsonschema:"only the push mirror with this remote name"`
		pageArg
	},
	) (*mcp.CallToolResult, pushMirrorsOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, pushMirrorsOut{}, err
		}
		if name := strings.TrimSpace(in.Name); name != "" {
			got, gerr := r.fj.RepoGetPushMirrorByRemoteName(ctx, repo.Owner, repo.Name, name)
			if gerr != nil {
				return nil, pushMirrorsOut{}, fmt.Errorf("the push mirror %s of %s could not be read: %w", name, repo, refusal(gerr))
			}

			return nil, pushMirrorsOut{Mirrors: []pushMirrorRow{pushMirrorRowOf(got.Answer)}, Total: 1}, nil
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.PushMirror, int, error) {
			got, gerr := r.fj.RepoListPushMirrorsWindow(ctx, repo.Owner, repo.Name, offset, limit)

			return got.Items, got.Total, gerr
		})
		if err != nil {
			return nil, pushMirrorsOut{}, fmt.Errorf("the push mirrors of %s could not be listed: %w", repo, refusal(err))
		}
		out := pushMirrorsOut{Mirrors: make([]pushMirrorRow, 0, len(rows)), pageOut: page}
		for i := range rows {
			out.Mirrors = append(out.Mirrors, pushMirrorRowOf(&rows[i]))
		}

		return nil, out, nil
	})

	type pushMirrorAddOut struct {
		Mirror  *pushMirrorRow `json:"mirror,omitempty"  jsonschema:"the push mirror as Forgejo has it now"`
		Changes []string       `json:"changes"`
		DryRun  bool           `json:"dry_run,omitempty"`
		Note    string         `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "repo_push_mirror_add",
		Description: "Have a repository's branches pushed to somewhere else as well: on a schedule, on every push, or both. Over HTTPS it signs in with the username and password or token given, which Forgejo keeps; over SSH Forgejo makes a key of its own, answered as public_key, for the other end to let in. Forgejo answers before it first pushes.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		dryRunArg

		To       string `json:"to"                 jsonschema:"the address to push to: https://... or, with ssh, git@host:owner/name.git"`
		Username string `json:"username,omitempty" jsonschema:"who to sign in as there, over HTTPS"`
		Password string `json:"password,omitempty" jsonschema:"the password or access token to sign in with there, over HTTPS"`
		SSH      bool   `json:"ssh,omitempty"      jsonschema:"push over SSH with a key Forgejo makes, rather than a password"`
		Interval string `json:"interval,omitempty" jsonschema:"how often to push, as 8h0m0s; 0s for only on a push. The server's default unless given"`
		OnPush   bool   `json:"on_push,omitempty"  jsonschema:"push whenever the repository is pushed to"`
		Branches string `json:"branches,omitempty" jsonschema:"only the branches that match this pattern: main, release/*, or {main,dev}"`
	},
	) (*mcp.CallToolResult, pushMirrorAddOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, pushMirrorAddOut{}, err
		}
		to, err := required(in.To, "to", "the address to push to")
		if err != nil {
			return nil, pushMirrorAddOut{}, err
		}
		out := pushMirrorAddOut{Changes: []string{}, DryRun: in.DryRun}
		if in.DryRun {
			out.Changes = append(out.Changes, fmt.Sprintf("would push %s to %s", repo, to))

			return nil, out, nil
		}
		made, err := r.fj.RepoAddPushMirror(ctx, repo.Owner, repo.Name, forgejo.CreatePushMirrorOption{
			RemoteAddress: to, RemoteUsername: in.Username, RemotePassword: in.Password, UseSsh: new(in.SSH), Interval: strings.TrimSpace(in.Interval), SyncOnCommit: new(in.OnPush),
			BranchFilter: strings.TrimSpace(in.Branches),
		})
		switch {
		case client.IsUnauthorized(err) && slices.Equal(client.Messages(err), []string{"Permission denied"}):
			// Forgejo's word for an address it will not push to
			return nil, out, fmt.Errorf("the push to %s was refused: Forgejo will not push to an address it cannot look up, one on its own network, or one that is no git address; its administrator allows its own network with [migrations] ALLOW_LOCALNETWORKS", to)
		case err != nil:
			return nil, out, fmt.Errorf("%s was not set to push to %s: %w", repo, to, refusal(err))
		}
		out.Changes = append(out.Changes, fmt.Sprintf("set %s to push to %s", repo, to))
		got, err := r.fj.RepoGetPushMirrorByRemoteName(ctx, repo.Owner, repo.Name, made.Answer.RemoteName)
		if err != nil {
			out.Note = "it was done, and could not be read back: " + refusal(err).Error()

			return nil, out, nil
		}
		row := pushMirrorRowOf(got.Answer)
		out.Mirror = &row
		if row.PublicKey != "" {
			out.Note = "the other end has to let in public_key, as a deploy key that can push, before this can push there"
		}

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "repo_push_mirror_delete",
		Description: "Stop pushing a repository to one of its push mirrors, and forget the credentials it had. What was pushed there stays. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		confirmArg

		Name string `json:"name" jsonschema:"the push mirror's remote name, as repo_push_mirrors gives it"`
	},
	) (*mcp.CallToolResult, repoChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, repoChangeOut{}, err
		}
		name, err := required(in.Name, "name", "the push mirror's remote name, as repo_push_mirrors gives it")
		if err != nil {
			return nil, repoChangeOut{}, err
		}
		got, err := r.fj.RepoGetPushMirrorByRemoteName(ctx, repo.Owner, repo.Name, name)
		if err != nil {
			return nil, repoChangeOut{}, fmt.Errorf("the push mirror %s of %s could not be read: %w", name, repo, refusal(err))
		}
		out := repoChangeOut{Changes: []string{}, DryRun: !in.Confirm}
		if !in.Confirm {
			out.Changes = append(out.Changes, fmt.Sprintf("would stop pushing %s to %s", repo, got.Answer.RemoteAddress))
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.RepoDeletePushMirror(ctx, repo.Owner, repo.Name, name); err != nil {
			return nil, out, fmt.Errorf("the push mirror %s of %s was not removed: %w", name, repo, refusal(err))
		}
		out.Changes = append(out.Changes, fmt.Sprintf("stopped pushing %s to %s", repo, got.Answer.RemoteAddress))

		return nil, out, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "repo_push_mirror_sync",
		Description: "Push a repository to all its push mirrors now, rather than waiting for their schedules. A push that fails is refused with what the other end said; repo_push_mirrors says when each last pushed.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		dryRunArg
	},
	) (*mcp.CallToolResult, repoChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, repoChangeOut{}, err
		}
		got, err := r.fj.RepoListPushMirrors(ctx, repo.Owner, repo.Name, forgejo.RepoListPushMirrorsOptions{Limit: new(forgejoPage)})
		if err != nil {
			return nil, repoChangeOut{}, fmt.Errorf("the push mirrors of %s could not be listed: %w", repo, refusal(err))
		}
		if len(got.Answer) == 0 {
			return nil, repoChangeOut{}, fmt.Errorf("%s has no push mirrors: repo_push_mirror_add adds one", repo)
		}
		out := repoChangeOut{Changes: []string{}, DryRun: in.DryRun}
		if in.DryRun {
			out.Changes = append(out.Changes, fmt.Sprintf("would push %s to its %s", repo, several(len(got.Answer), "push mirror")))

			return nil, out, nil
		}
		if _, err := r.fj.RepoPushMirrorSync(ctx, repo.Owner, repo.Name); err != nil {
			// Forgejo says only that a push failed; each mirror holds what the other end said
			if failed := r.pushFailures(ctx, repo); failed != "" {
				return nil, out, fmt.Errorf("%s was not pushed to all its mirrors: %s", repo, failed)
			}

			return nil, out, fmt.Errorf("%s was not pushed to its mirrors: %w", repo, refusal(err))
		}
		out.Changes = append(out.Changes, fmt.Sprintf("pushed %s to its %s", repo, several(len(got.Answer), "push mirror")))

		return nil, out, nil
	})

	type forkIn struct {
		repoArg

		Branch string `json:"branch,omitempty" jsonschema:"the branch to compare with the parent's branch of the same name; the default branch unless given"`
	}
	status := func(ctx context.Context, in forkIn) (repoRef, forkStatusOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return repo, forkStatusOut{}, err
		}
		now, err := r.repoGet(ctx, repo)
		if err != nil {
			return repo, forkStatusOut{}, err
		}
		if !now.Fork || now.Parent == nil {
			return repo, forkStatusOut{}, fmt.Errorf("%s is no fork, so there is nothing to bring it up to date with", repo)
		}
		out := forkStatusOut{Repo: repo.String(), Branch: strings.TrimSpace(in.Branch), Parent: now.Parent.FullName}
		var info *forgejo.SyncForkInfo
		if out.Branch == "" {
			out.Branch = now.DefaultBranch
			got, err := r.fj.RepoSyncForkDefaultInfo(ctx, repo.Owner, repo.Name)
			if err != nil {
				return repo, out, fmt.Errorf("how far %s is behind %s could not be read: %w", repo, out.Parent, refusal(err))
			}
			info = got.Answer
		} else {
			got, err := r.fj.RepoSyncForkBranchInfo(ctx, repo.Owner, repo.Name, out.Branch)
			if err != nil {
				return repo, out, fmt.Errorf("how far %s of %s is behind %s could not be read: %w", out.Branch, repo, out.Parent, refusal(err))
			}
			info = got.Answer
		}
		out.Behind, out.CanSync, out.Fork, out.Base = info.CommitsBehind, info.Allowed, info.ForkCommit, info.BaseCommit

		return repo, out, nil
	}
	add(r, readTool, &mcp.Tool{
		Name:        "repo_fork_status",
		Description: "Say how far a fork's branch is behind the same branch of the repository it was forked from, and whether repo_fork_sync can bring it up to date.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in forkIn) (*mcp.CallToolResult, forkStatusOut, error) {
		_, out, err := status(ctx, in)

		return nil, out, err
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "repo_fork_sync",
		Description: "Bring a fork's branch up to date with the same branch of the repository it was forked from, by fast-forward. A branch with commits of its own the parent lacks is refused, since it would take merging. It is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		forkIn
		dryRunArg
	},
	) (*mcp.CallToolResult, forkStatusOut, error) {
		repo, out, err := status(ctx, in.forkIn)
		if err != nil {
			return nil, out, err
		}
		out.DryRun = in.DryRun
		c := &changes{dryRun: in.DryRun}
		switch {
		case out.Behind == 0:
			out.Note = "it is up to date"

			return nil, out, nil
		case !out.CanSync:
			return nil, out, fmt.Errorf("%s of %s has commits of its own that %s lacks, so it cannot be brought up to date by fast-forward: merge %s into it instead", out.Branch, repo, out.Parent, out.Parent)
		}
		c.line("bring %s of %s up to date with %s, which is %s ahead", out.Branch, repo, out.Parent, several(int(out.Behind), "commit"))
		out.Changes = c.list()
		if in.DryRun {
			return nil, out, nil
		}
		if in.Branch == "" {
			_, err = r.fj.RepoSyncForkDefault(ctx, repo.Owner, repo.Name)
		} else {
			_, err = r.fj.RepoSyncForkBranch(ctx, repo.Owner, repo.Name, out.Branch)
		}
		if err != nil {
			out.Changes = []string{}

			return nil, out, fmt.Errorf("%s of %s was not brought up to date: %w", out.Branch, repo, refusal(err))
		}
		_, after, err := status(ctx, in.forkIn)
		if err != nil {
			return nil, out, fmt.Errorf("it was done, and could not be read back: %w", err)
		}
		after.Changes, after.DryRun = out.Changes, false

		return nil, after, nil
	})
}
