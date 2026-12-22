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

// gitHookNames is the scripts a repository's git runs on the Forgejo server when it is pushed to.
var gitHookNames = []string{"pre-receive", "update", "post-receive"}

// gitHookRefused words Forgejo's refusal of git hooks: they are off for the instance, or the user is not allowed them.
func gitHookRefused(err error) error {
	if client.StatusCode(err) == 403 && strings.Contains(strings.Join(client.Messages(err), " "), "Git hooks") {
		return errors.New("this Forgejo does not let the token's user change git hooks: its administrator has to turn them on for the instance and allow that user")
	}

	return refusal(err)
}

// gitHookName is the hook a call names, checked.
func gitHookName(given string) (string, error) {
	name := strings.ToLower(strings.TrimSpace(given))
	if slices.Contains(gitHookNames, name) {
		return name, nil
	}

	return "", fmt.Errorf("hook is %q: it is %s", given, strings.Join(gitHookNames, ", "))
}

// gitHookRow is one of a repository's git hooks.
type gitHookRow struct {
	Name    string `json:"name"`
	Active  bool   `json:"active"            jsonschema:"it has a script of its own, which runs"`
	Content string `json:"content,omitempty" jsonschema:"the script"`
}

func registerGitHookTools(r *registry) {
	type gitHooksOut struct {
		Hooks []gitHookRow `json:"hooks"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "hook_git_list",
		Description: "List the scripts a repository's git runs on the Forgejo server when it is pushed to, and which are in use; or with hook, read one. Forgejo shows them only to those it lets change them.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg

		Hook string `json:"hook,omitempty" jsonschema:"only this one, with its script: pre-receive, update or post-receive"`
	},
	) (*mcp.CallToolResult, gitHooksOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, gitHooksOut{}, err
		}
		if strings.TrimSpace(in.Hook) != "" {
			name, gerr := gitHookName(in.Hook)
			if gerr != nil {
				return nil, gitHooksOut{}, gerr
			}
			got, gerr := r.fj.RepoGetGitHook(ctx, repo.Owner, repo.Name, name)
			if gerr != nil {
				return nil, gitHooksOut{}, fmt.Errorf("the %s hook of %s could not be read: %w", name, repo, gitHookRefused(gerr))
			}

			return nil, gitHooksOut{Hooks: []gitHookRow{{Name: got.Answer.Name, Active: got.Answer.IsActive, Content: got.Answer.Content}}}, nil
		}
		got, err := r.fj.RepoListGitHooks(ctx, repo.Owner, repo.Name)
		if err != nil {
			return nil, gitHooksOut{}, fmt.Errorf("the git hooks of %s could not be listed: %w", repo, gitHookRefused(err))
		}
		out := gitHooksOut{Hooks: make([]gitHookRow, 0, len(got.Answer))}
		for _, h := range got.Answer {
			out.Hooks = append(out.Hooks, gitHookRow{Name: h.Name, Active: h.IsActive})
		}

		return nil, out, nil
	})

	type gitHookOut struct {
		Hook    *gitHookRow `json:"hook,omitempty"`
		Changes []string    `json:"changes"`
		DryRun  bool        `json:"dry_run,omitempty"`
		Note    string      `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "hook_git_set",
		Description: "Set the script a repository's git runs on the Forgejo server when it is pushed to. It runs as the server's own user on every push, so it can do anything that user can.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		dryRunArg

		Hook    string `json:"hook"    jsonschema:"pre-receive, update or post-receive"`
		Content string `json:"content" jsonschema:"the whole script, starting with its #! line"`
	},
	) (*mcp.CallToolResult, gitHookOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, gitHookOut{}, err
		}
		name, err := gitHookName(in.Hook)
		if err != nil {
			return nil, gitHookOut{}, err
		}
		if strings.TrimSpace(in.Content) == "" {
			return nil, gitHookOut{}, errors.New("content is empty: hook_git_delete takes a script away")
		}
		now, err := r.fj.RepoGetGitHook(ctx, repo.Owner, repo.Name, name)
		if err != nil {
			return nil, gitHookOut{}, fmt.Errorf("the %s hook of %s could not be read: %w", name, repo, gitHookRefused(err))
		}
		out := gitHookOut{Changes: []string{}, DryRun: in.DryRun}
		if now.Answer.IsActive && now.Answer.Content == in.Content {
			out.Hook = &gitHookRow{Name: name, Active: true}
			out.Note = "nothing to do: it is that way already"

			return nil, out, nil
		}
		said := fmt.Sprintf("set the %s script of %s, %d bytes", name, repo, len(in.Content))
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)

			return nil, out, nil
		}
		got, err := r.fj.RepoEditGitHook(ctx, repo.Owner, repo.Name, name, forgejo.EditGitHookOption{Content: in.Content})
		if err != nil {
			return nil, out, fmt.Errorf("the %s hook of %s was not set: %w", name, repo, gitHookRefused(err))
		}
		out.Changes = append(out.Changes, past(said))
		out.Hook = &gitHookRow{Name: got.Answer.Name, Active: got.Answer.IsActive}

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "hook_git_delete",
		Description: "Take away the script a repository's git runs on the Forgejo server when it is pushed to. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		confirmArg

		Hook string `json:"hook" jsonschema:"pre-receive, update or post-receive"`
	},
	) (*mcp.CallToolResult, gitHookOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, gitHookOut{}, err
		}
		name, err := gitHookName(in.Hook)
		if err != nil {
			return nil, gitHookOut{}, err
		}
		now, err := r.fj.RepoGetGitHook(ctx, repo.Owner, repo.Name, name)
		if err != nil {
			return nil, gitHookOut{}, fmt.Errorf("the %s hook of %s could not be read: %w", name, repo, gitHookRefused(err))
		}
		out := gitHookOut{Hook: &gitHookRow{Name: name, Active: now.Answer.IsActive}, Changes: []string{}, DryRun: !in.Confirm}
		if !now.Answer.IsActive {
			out.Note = "nothing to do: it has no script"

			return nil, out, nil
		}
		said := fmt.Sprintf("take away the %s script of %s", name, repo)
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.RepoDeleteGitHook(ctx, repo.Owner, repo.Name, name); err != nil {
			return nil, out, fmt.Errorf("the %s hook of %s was not taken away: %w", name, repo, gitHookRefused(err))
		}
		out.Changes, out.Hook = append(out.Changes, past(said)), nil

		return nil, out, nil
	})
}
