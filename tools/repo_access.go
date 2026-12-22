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
	"github.com/katbyte/go-kt/parallel"
	"github.com/katbyte/pandorest/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// askAtOnce is how many calls a tool makes to Forgejo at the same time, when it asks the same of many things.
const askAtOnce = 8

// collaboratorRow is one user given a repository of its own: what it may do there.
type collaboratorRow struct {
	userRow

	Permission string `json:"permission" jsonschema:"what the user may do there, from all it is given: read, write, admin or owner"`
}

// deployKeyRow is one deploy key: an SSH key that reaches one repository, for a machine rather than a person.
type deployKeyRow struct {
	ID          int64  `json:"id"                jsonschema:"its number, which repo_key_delete takes"`
	Title       string `json:"title"`
	Fingerprint string `json:"fingerprint"`
	ReadOnly    bool   `json:"read_only"         jsonschema:"it can clone and pull, and not push"`
	Created     string `json:"created,omitempty"`
	Key         string `json:"key,omitempty"     jsonschema:"the public key, with read_key"`
}

func deployKeyRowOf(k *forgejo.DeployKey, withKey bool) deployKeyRow {
	row := deployKeyRow{ID: k.Id, Title: k.Title, Fingerprint: k.Fingerprint, ReadOnly: k.ReadOnly, Created: when(k.CreatedAt)}
	if withKey {
		row.Key = k.Key
	}

	return row
}

// teamOf is the team an argument names in the organization that owns a repository: its name, or its number.
func (r *registry) teamOf(ctx context.Context, org string, given any) (*forgejo.Team, error) {
	name, err := named(given, "team")
	if err != nil {
		return nil, err
	}
	if name == "" {
		return nil, errors.New("team is required: its name, or its number")
	}
	if id, err := strconv.ParseInt(name, 10, 64); err == nil {
		got, err := r.fj.OrgGetTeam(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("no team numbered %d could be read: %w", id, refusal(err))
		}

		return got.Answer, nil
	}
	got, err := r.fj.TeamSearch(ctx, org, forgejo.TeamSearchOptions{Q: name, Limit: new(forgejoPage)})
	if err != nil {
		return nil, fmt.Errorf("the teams of %s could not be searched: %w", org, refusal(err))
	}
	if got.Answer != nil {
		for i := range got.Answer.Data {
			if strings.EqualFold(got.Answer.Data[i].Name, name) {
				return &got.Answer.Data[i], nil
			}
		}
	}

	return nil, fmt.Errorf("%s has no team named %s", org, name)
}

//nolint:gocyclo,maintidx // a dozen tools registered in one function, each a handler of its own: the count is theirs added up
func registerRepoAccessTools(r *registry) {
	type collaboratorsOut struct {
		Collaborators []collaboratorRow `json:"collaborators"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "repo_collaborators",
		Description: "List the users a repository has been shared with one by one, and what each may do there. The token's user needs to be able to push to it. Those who reach it through a team are not listed: repo_teams lists the teams.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		pageArg
	},
	) (*mcp.CallToolResult, collaboratorsOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, collaboratorsOut{}, err
		}
		users, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.User, int, error) {
			got, gerr := r.fj.RepoListCollaboratorsWindow(ctx, repo.Owner, repo.Name, offset, limit)

			return got.Items, got.Total, gerr
		})
		if err != nil {
			return nil, collaboratorsOut{}, fmt.Errorf("the collaborators of %s could not be listed: %w", repo, refusal(err))
		}
		out := collaboratorsOut{Collaborators: make([]collaboratorRow, len(users)), pageOut: page}
		if err := parallel.Each(ctx, len(users), askAtOnce, func(ctx context.Context, i int) error {
			out.Collaborators[i] = collaboratorRow{userRow: userRowOf(&users[i])}
			got, gerr := r.fj.RepoGetRepoPermissions(ctx, repo.Owner, repo.Name, users[i].Login)
			if gerr != nil {
				return fmt.Errorf("what %s may do in %s could not be read: %w", users[i].Login, repo, refusal(gerr))
			}
			out.Collaborators[i].Permission = got.Answer.Permission

			return nil
		}); err != nil {
			return nil, collaboratorsOut{}, err
		}

		return nil, out, nil
	})

	type collaboratorSetIn struct {
		repoArg
		dryRunArg

		User       string `json:"user"                 jsonschema:"the user to share it with"`
		Permission string `json:"permission,omitempty" jsonschema:"what the user may do there: read, write (the default) or admin"`
	}
	type collaboratorSetOut struct {
		Repo       string   `json:"repo"`
		User       string   `json:"user"`
		Permission string   `json:"permission"        jsonschema:"what the user may do there now, read back, from all it is given"`
		Changes    []string `json:"changes"`
		DryRun     bool     `json:"dry_run,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "repo_collaborator_set",
		Description: "Share a repository with a user as a collaborator, or change what a collaborator may do there: read, write or admin. A user already a collaborator with that permission is left as it is. What it may do is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in collaboratorSetIn) (*mcp.CallToolResult, collaboratorSetOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, collaboratorSetOut{}, err
		}
		user, err := required(in.User, "user", "the user to share it with")
		if err != nil {
			return nil, collaboratorSetOut{}, err
		}
		want := cmp.Or(strings.ToLower(strings.TrimSpace(in.Permission)), "write")
		if !slices.Contains([]string{"read", "write", "admin"}, want) {
			return nil, collaboratorSetOut{}, fmt.Errorf("permission is %q: it is read, write or admin", in.Permission)
		}
		out := collaboratorSetOut{Repo: repo.String(), User: user, Changes: []string{}, DryRun: in.DryRun}
		_, err = r.fj.RepoCheckCollaborator(ctx, repo.Owner, repo.Name, user)
		already := err == nil
		if err != nil && !client.IsNotFound(err) {
			return nil, out, fmt.Errorf("whether %s is a collaborator on %s could not be read: %w", user, repo, refusal(err))
		}
		if already {
			got, gerr := r.fj.RepoGetRepoPermissions(ctx, repo.Owner, repo.Name, user)
			if gerr != nil {
				return nil, out, fmt.Errorf("what %s may do in %s could not be read: %w", user, repo, refusal(gerr))
			}
			out.Permission = got.Answer.Permission
		}
		c := &changes{dryRun: in.DryRun}
		switch {
		case already && out.Permission == want:
			return nil, out, nil
		case already:
			c.line("change what %s may do from %s to %s", user, out.Permission, want)
		default:
			c.line("share it with %s, who may %s", user, want)
		}
		out.Changes = c.list()
		if in.DryRun {
			return nil, out, nil
		}
		if _, err := r.fj.RepoAddCollaborator(ctx, repo.Owner, repo.Name, user, forgejo.AddCollaboratorOption{Permission: want}); err != nil {
			out.Changes = []string{}

			return nil, out, fmt.Errorf("%s was not made a collaborator on %s: %w", user, repo, refusal(err))
		}
		got, err := r.fj.RepoGetRepoPermissions(ctx, repo.Owner, repo.Name, user)
		if err != nil {
			return nil, out, fmt.Errorf("it was done, and what %s may do could not be read back: %w", user, refusal(err))
		}
		out.Permission = got.Answer.Permission

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "repo_collaborator_remove",
		Description: "Stop sharing a repository with a collaborator: it can no longer reach it, unless as a member of a team that has it or because the repository is public. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		confirmArg

		User string `json:"user" jsonschema:"the collaborator to take off it"`
	},
	) (*mcp.CallToolResult, repoChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, repoChangeOut{}, err
		}
		user, err := required(in.User, "user", "the collaborator to take off it")
		if err != nil {
			return nil, repoChangeOut{}, err
		}
		if _, err := r.fj.RepoCheckCollaborator(ctx, repo.Owner, repo.Name, user); err != nil {
			if client.IsNotFound(err) {
				return nil, repoChangeOut{}, fmt.Errorf("%s is not a collaborator on %s: repo_collaborators lists them", user, repo)
			}

			return nil, repoChangeOut{}, fmt.Errorf("whether %s is a collaborator on %s could not be read: %w", user, repo, refusal(err))
		}
		out := repoChangeOut{Changes: []string{}, DryRun: !in.Confirm}
		if !in.Confirm {
			out.Changes = append(out.Changes, fmt.Sprintf("would stop sharing %s with %s", repo, user))
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.RepoDeleteCollaborator(ctx, repo.Owner, repo.Name, user); err != nil {
			return nil, out, fmt.Errorf("%s was not taken off %s: %w", user, repo, refusal(err))
		}
		out.Changes = append(out.Changes, fmt.Sprintf("stopped sharing %s with %s", repo, user))

		return nil, out, nil
	})

	type teamsOut struct {
		Teams []teamRow `json:"teams"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "repo_teams",
		Description: "List the teams of an organization that have one of its repositories, and what each may do there. Teams that have every repository of the organization are listed too.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in repoArg) (*mcp.CallToolResult, teamsOut, error) {
		repo, err := r.repoOf(ctx, in)
		if err != nil {
			return nil, teamsOut{}, err
		}
		got, err := r.fj.RepoListTeams(ctx, repo.Owner, repo.Name)
		if err != nil {
			return nil, teamsOut{}, fmt.Errorf("the teams of %s could not be listed: %w", repo, refusal(err))
		}
		out := teamsOut{Teams: make([]teamRow, 0, len(got.Answer))}
		for i := range got.Answer {
			out.Teams = append(out.Teams, teamRowOf(&got.Answer[i]))
		}

		return nil, out, nil
	})

	type repoTeamIn struct {
		repoArg

		Team any `json:"team" jsonschema:"the team: its name in the organization that owns the repository, or its number"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "repo_team_add",
		Description: "Give a team of the organization that owns a repository the repository: its members may then do there what the team may. A team that has it already is left as it is.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoTeamIn
		dryRunArg
	},
	) (*mcp.CallToolResult, repoChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, repoChangeOut{}, err
		}
		team, err := r.teamOf(ctx, repo.Owner, in.Team)
		if err != nil {
			return nil, repoChangeOut{}, err
		}
		out := repoChangeOut{Changes: []string{}, DryRun: in.DryRun}
		has, err := r.teamHas(ctx, repo, team.Name)
		if err != nil {
			return nil, out, err
		}
		if has {
			out.Note = "the team " + team.Name + " has it already"

			return nil, out, nil
		}
		if in.DryRun {
			out.Changes = append(out.Changes, fmt.Sprintf("would give the team %s %s", team.Name, repo))

			return nil, out, nil
		}
		if _, err := r.fj.RepoAddTeam(ctx, repo.Owner, repo.Name, team.Name); err != nil {
			return nil, out, fmt.Errorf("the team %s was not given %s: %w", team.Name, repo, refusal(err))
		}
		out.Changes = append(out.Changes, fmt.Sprintf("gave the team %s %s", team.Name, repo))

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "repo_team_remove",
		Description: "Take a repository from a team: its members can no longer reach it through that team. A team that has every repository of the organization cannot have one taken. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoTeamIn
		confirmArg
	},
	) (*mcp.CallToolResult, repoChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, repoChangeOut{}, err
		}
		team, err := r.teamOf(ctx, repo.Owner, in.Team)
		if err != nil {
			return nil, repoChangeOut{}, err
		}
		has, err := r.teamHas(ctx, repo, team.Name)
		if err != nil {
			return nil, repoChangeOut{}, err
		}
		if !has {
			return nil, repoChangeOut{}, fmt.Errorf("the team %s does not have %s: repo_teams lists the teams that do", team.Name, repo)
		}
		out := repoChangeOut{Changes: []string{}, DryRun: !in.Confirm}
		if !in.Confirm {
			out.Changes = append(out.Changes, fmt.Sprintf("would take %s from the team %s", repo, team.Name))
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.RepoDeleteTeam(ctx, repo.Owner, repo.Name, team.Name); err != nil {
			return nil, out, fmt.Errorf("%s was not taken from the team %s: %w", repo, team.Name, refusal(err))
		}
		out.Changes = append(out.Changes, fmt.Sprintf("took %s from the team %s", repo, team.Name))

		return nil, out, nil
	})

	type keysOut struct {
		Keys []deployKeyRow `json:"keys"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "repo_keys",
		Description: "List a repository's deploy keys: SSH keys that reach this one repository, for a machine rather than a person, to clone it and, unless read-only, to push. One can be looked up by its number or its fingerprint.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg

		ID          int64  `json:"id,omitempty"          jsonschema:"only the key with this number"`
		Fingerprint string `json:"fingerprint,omitempty" jsonschema:"only the key with this fingerprint: SHA256:..."`
		ReadKey     bool   `json:"read_key,omitempty"    jsonschema:"answer each public key whole"`
		pageArg
	},
	) (*mcp.CallToolResult, keysOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, keysOut{}, err
		}
		if in.ID > 0 {
			got, gerr := r.fj.RepoGetKey(ctx, repo.Owner, repo.Name, in.ID)
			if gerr != nil {
				return nil, keysOut{}, fmt.Errorf("deploy key %d of %s could not be read: %w", in.ID, repo, refusal(gerr))
			}

			return nil, keysOut{Keys: []deployKeyRow{deployKeyRowOf(got.Answer, in.ReadKey)}, Total: 1}, nil
		}
		keys, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.DeployKey, int, error) {
			got, gerr := r.fj.RepoListKeysWindow(ctx, repo.Owner, repo.Name, offset, limit, forgejo.RepoListKeysOptions{Fingerprint: strings.TrimSpace(in.Fingerprint)})

			return got.Items, got.Total, gerr
		})
		if err != nil {
			return nil, keysOut{}, fmt.Errorf("the deploy keys of %s could not be listed: %w", repo, refusal(err))
		}
		out := keysOut{Keys: make([]deployKeyRow, 0, len(keys)), pageOut: page}
		for i := range keys {
			out.Keys = append(out.Keys, deployKeyRowOf(&keys[i], in.ReadKey))
		}

		return nil, out, nil
	})

	type keyAddOut struct {
		Key     *deployKeyRow `json:"key,omitempty"     jsonschema:"the key as Forgejo has it now, read back"`
		Changes []string      `json:"changes"`
		DryRun  bool          `json:"dry_run,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "repo_key_add",
		Description: "Give a repository a deploy key: an SSH public key that can clone it, and push to it too when not read-only. A key can be on one repository only, and not also a user's. It is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		dryRunArg

		Title    string `json:"title"              jsonschema:"what to call it: the machine it is for"`
		Key      string `json:"key"                jsonschema:"the SSH public key, as ssh-ed25519 AAAA... comment"`
		Writable bool   `json:"writable,omitempty" jsonschema:"let it push as well; read-only unless given"`
	},
	) (*mcp.CallToolResult, keyAddOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, keyAddOut{}, err
		}
		title, err := required(in.Title, "title", "what to call the key")
		if err != nil {
			return nil, keyAddOut{}, err
		}
		key, err := required(in.Key, "key", "the SSH public key")
		if err != nil {
			return nil, keyAddOut{}, err
		}
		kind := "read-only"
		if in.Writable {
			kind = "writable"
		}
		out := keyAddOut{Changes: []string{}, DryRun: in.DryRun}
		if in.DryRun {
			out.Changes = append(out.Changes, fmt.Sprintf("would give %s the %s deploy key %s", repo, kind, title))

			return nil, out, nil
		}
		made, err := r.fj.RepoCreateKey(ctx, repo.Owner, repo.Name, forgejo.CreateKeyOption{Title: title, Key: key, ReadOnly: new(!in.Writable)})
		if err != nil {
			return nil, out, fmt.Errorf("%s was not given the deploy key %s: %w", repo, title, refusal(err))
		}
		out.Changes = append(out.Changes, fmt.Sprintf("gave %s the %s deploy key %s", repo, kind, title))
		got, err := r.fj.RepoGetKey(ctx, repo.Owner, repo.Name, made.Answer.Id)
		if err != nil {
			return nil, out, fmt.Errorf("it was done, and could not be read back: %w", refusal(err))
		}
		row := deployKeyRowOf(got.Answer, false)
		out.Key = &row

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "repo_key_delete",
		Description: "Take a deploy key off a repository: the machine that holds it can no longer reach the repository with it. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		confirmArg

		ID int64 `json:"id" jsonschema:"the key's number, as repo_keys gives it"`
	},
	) (*mcp.CallToolResult, repoChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, repoChangeOut{}, err
		}
		id, err := number(in.ID, "id")
		if err != nil {
			return nil, repoChangeOut{}, err
		}
		got, err := r.fj.RepoGetKey(ctx, repo.Owner, repo.Name, id)
		if err != nil {
			return nil, repoChangeOut{}, fmt.Errorf("deploy key %d of %s could not be read: %w", id, repo, refusal(err))
		}
		out := repoChangeOut{Changes: []string{}, DryRun: !in.Confirm}
		if !in.Confirm {
			out.Changes = append(out.Changes, fmt.Sprintf("would take the deploy key %s (%s) off %s", got.Answer.Title, got.Answer.Fingerprint, repo))
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.RepoDeleteKey(ctx, repo.Owner, repo.Name, id); err != nil {
			return nil, out, fmt.Errorf("the deploy key %s was not taken off %s: %w", got.Answer.Title, repo, refusal(err))
		}
		out.Changes = append(out.Changes, fmt.Sprintf("took the deploy key %s (%s) off %s", got.Answer.Title, got.Answer.Fingerprint, repo))

		return nil, out, nil
	})
}

// teamHas reports whether a team has a repository, which Forgejo answers as the team or as not found.
func (r *registry) teamHas(ctx context.Context, repo repoRef, team string) (bool, error) {
	_, err := r.fj.RepoCheckTeam(ctx, repo.Owner, repo.Name, team)
	switch {
	case err == nil:
		return true, nil
	case client.IsNotFound(err):
		return false, nil
	default:
		return false, fmt.Errorf("whether the team %s has %s could not be read: %w", team, repo, refusal(err))
	}
}
