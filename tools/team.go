package tools

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/pandorest/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// teamAreas is each part of a repository a team can be given a level of access to.
var teamAreas = []string{"code", "issues", "ext_issues", "pulls", "releases", "wiki", "ext_wiki", "projects", "packages", "actions"}

// teamRow is one team of an organization.
type teamRow struct {
	ID          int64             `json:"id"`
	Name        string            `json:"name"`
	Org         string            `json:"org,omitempty"`
	Description string            `json:"description,omitempty"`
	Access      string            `json:"access"                 jsonschema:"read, write, admin or owner; for a team given parts one by one, the lowest of them"`
	Areas       map[string]string `json:"areas,omitempty"        jsonschema:"what it gives in each part of a repository"`
	AllRepos    bool              `json:"all_repos,omitempty"    jsonschema:"it reaches every repository of the organization, those made later too"`
	CreateRepos bool              `json:"create_repos,omitempty" jsonschema:"its members may make repositories in the organization"`
}

func teamRowOf(t *forgejo.Team) teamRow {
	row := teamRow{ID: t.Id, Name: t.Name, Description: t.Description, Access: t.Permission, AllRepos: t.IncludesAllRepositories, CreateRepos: t.CanCreateOrgRepo}
	if t.Organization != nil {
		row.Org = t.Organization.Name
	}
	if t.Permission != "owner" && t.Permission != "admin" && len(t.UnitsMap) > 0 {
		row.Areas = map[string]string{}
		for unit, level := range t.UnitsMap {
			row.Areas[strings.TrimPrefix(unit, "repo.")] = level
		}
	}

	return row
}

// teamAccess is the access a team is given, as one level for every part of a repository and the parts given otherwise.
type teamAccess struct {
	Access *string           `json:"access,omitempty" jsonschema:"read, write or admin, for every part of a repository; admin also lets members change a repository's settings"`
	Areas  map[string]string `json:"areas,omitempty"  jsonschema:"none, read or write for single parts, over access: code, issues, pulls, releases, wiki, projects, packages, actions, ext_issues, ext_wiki"`
}

// units is the access as Forgejo takes it, built on what a team has: every part at access when given, then each part given. Forgejo replaces a team's
// parts whole, so those not given go back as they are. admin is a level of its own, for which Forgejo sets every part.
func (a teamAccess) units(now map[string]string) (access string, parts map[string]string, err error) {
	level := strings.ToLower(strings.TrimSpace(deref(a.Access)))
	switch level {
	case "", "read", "write":
	case "admin":
		if len(a.Areas) > 0 {
			return "", nil, errors.New("give access admin or areas, not both: admin gives every part")
		}

		return "admin", nil, nil
	default:
		return "", nil, fmt.Errorf("access is %q: it is read, write or admin", *a.Access)
	}
	units := map[string]string{}
	maps.Copy(units, now)
	if level != "" {
		for _, area := range teamAreas {
			units["repo."+area] = level
		}
	}
	for area, given := range a.Areas {
		area = strings.ToLower(strings.TrimSpace(area))
		if !slices.Contains(teamAreas, area) {
			return "", nil, fmt.Errorf("areas holds %q, which is not a part of a repository: it is one of %s", area, strings.Join(teamAreas, ", "))
		}
		given = strings.ToLower(strings.TrimSpace(given))
		if given != "none" && given != "read" && given != "write" {
			return "", nil, fmt.Errorf("areas gives %s %q: it is none, read or write", area, given)
		}
		units["repo."+area] = given
	}

	return "", units, nil
}

// teamArg names one team of an organization.
type teamArg struct {
	Org  string `json:"org"`
	Team any    `json:"team" jsonschema:"the team, by its name or its number"`
}

func (r *registry) teamIn(ctx context.Context, in teamArg) (*forgejo.Team, string, error) {
	org, err := required(in.Org, "org", "the organization the team is in")
	if err != nil {
		return nil, "", err
	}
	team, err := r.teamOf(ctx, org, in.Team)

	return team, org, err
}

//nolint:gocyclo,maintidx // a dozen tools registered in one function, each a handler of its own: the count is theirs added up
func registerTeamTools(r *registry) {
	type teamsOut struct {
		Teams []teamRow `json:"teams"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "team_list",
		Description: "List the teams of an organization, or those the token's user is in, with what each gives in the repositories it reaches; or with team, one of them.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		Org  string `json:"org,omitempty"  jsonschema:"the organization; left out, the teams the token's user is in"`
		Team any    `json:"team,omitempty" jsonschema:"only this team, by its name or its number"`
		pageArg
	},
	) (*mcp.CallToolResult, teamsOut, error) {
		org := strings.TrimSpace(in.Org)
		if in.Team != nil {
			if org == "" {
				return nil, teamsOut{}, errors.New("team needs org: the organization it is in")
			}
			got, err := r.teamOf(ctx, org, in.Team)
			if err != nil {
				return nil, teamsOut{}, err
			}

			return nil, teamsOut{Teams: []teamRow{teamRowOf(got)}, Total: 1}, nil
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.Team, int, error) {
			if org != "" {
				got, err := r.fj.OrgListTeamsWindow(ctx, org, offset, limit)

				return got.Items, got.Total, err
			}
			got, err := r.fj.UserListTeamsWindow(ctx, offset, limit)

			return got.Items, got.Total, err
		})
		if err != nil {
			return nil, teamsOut{}, fmt.Errorf("the teams could not be listed: %w", refusal(err))
		}
		out := teamsOut{Teams: make([]teamRow, 0, len(rows)), pageOut: page}
		for i := range rows {
			out.Teams = append(out.Teams, teamRowOf(&rows[i]))
		}

		return nil, out, nil
	})

	type teamChangeOut struct {
		Team    *teamRow `json:"team,omitempty"    jsonschema:"the team as Forgejo has it now, read back"`
		Changes []string `json:"changes"`
		DryRun  bool     `json:"dry_run,omitempty"`
		Note    string   `json:"note,omitempty"`
	}
	type teamFields struct {
		teamAccess

		Description *string `json:"description,omitempty"`
		AllRepos    *bool   `json:"all_repos,omitempty"    jsonschema:"reach every repository of the organization, those made later too"`
		CreateRepos *bool   `json:"create_repos,omitempty" jsonschema:"let its members make repositories in the organization"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "team_create",
		Description: "Make a team in an organization, giving read access to every part of the repositories it reaches unless told otherwise. It is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		teamFields
		dryRunArg

		Org  string `json:"org"`
		Name string `json:"name"`
	},
	) (*mcp.CallToolResult, teamChangeOut, error) {
		org, err := required(in.Org, "org", "the organization to make the team in")
		if err != nil {
			return nil, teamChangeOut{}, err
		}
		name, err := required(in.Name, "name", "the team's name")
		if err != nil {
			return nil, teamChangeOut{}, err
		}
		if _, err := r.teamOf(ctx, org, name); err == nil {
			return nil, teamChangeOut{}, fmt.Errorf("%s has a team %s already: team_edit changes it", org, name)
		}
		access := in.teamAccess
		if access.Access == nil {
			access.Access = new("read")
		}
		permission, units, err := access.units(nil)
		if err != nil {
			return nil, teamChangeOut{}, err
		}
		out := teamChangeOut{Changes: []string{}, DryRun: in.DryRun}
		said := fmt.Sprintf("make the team %s in %s, giving %s", name, org, *access.Access)
		if len(access.Areas) > 0 {
			said += " with parts set apart"
		}
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)

			return nil, out, nil
		}
		got, err := r.fj.OrgCreateTeam(ctx, org, forgejo.CreateTeamOption{
			Name: name, Description: strings.TrimSpace(deref(in.Description)), Permission: permission, UnitsMap: units, IncludesAllRepositories: in.AllRepos,
			CanCreateOrgRepo: in.CreateRepos,
		})
		if err != nil {
			return nil, out, fmt.Errorf("the team %s was not made in %s: %w", name, org, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))
		row := teamRowOf(got.Answer)
		out.Team = &row

		return nil, out, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "team_edit",
		Description: "Change a team: its name, description, the access it gives, and whether it reaches every repository. Only what is given changes. It is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		teamArg
		teamFields
		dryRunArg

		NewName *string `json:"new_name,omitempty" jsonschema:"rename it"`
	},
	) (*mcp.CallToolResult, teamChangeOut, error) {
		now, org, err := r.teamIn(ctx, in.teamArg)
		if err != nil {
			return nil, teamChangeOut{}, err
		}
		was := teamRowOf(now)
		if was.Access == "owner" {
			return nil, teamChangeOut{Team: &was}, fmt.Errorf("%s is the owners' team of %s, which Forgejo does not let be changed", was.Name, org)
		}
		c := &changes{dryRun: in.DryRun}
		body := forgejo.EditTeamOption{}
		if in.NewName != nil && strings.TrimSpace(*in.NewName) == "" {
			return nil, teamChangeOut{}, errors.New("new_name is empty: a team has to have a name")
		}
		if c.text("the name", was.Name, in.NewName) {
			body.Name = new(strings.TrimSpace(*in.NewName))
		}
		if c.text("the description", was.Description, in.Description) {
			body.Description = new(strings.TrimSpace(*in.Description))
		}
		if c.flag("reaching every repository", was.AllRepos, in.AllRepos) {
			body.IncludesAllRepositories = in.AllRepos
		}
		if c.flag("letting members make repositories", was.CreateRepos, in.CreateRepos) {
			body.CanCreateOrgRepo = in.CreateRepos
		}
		if in.Access != nil || len(in.Areas) > 0 {
			start := now.UnitsMap
			if was.Access == "admin" {
				start = nil
			}
			permission, units, gerr := in.units(start)
			if gerr != nil {
				return nil, teamChangeOut{}, gerr
			}
			switch {
			case permission == "admin" && was.Access != "admin":
				c.line("give admin, which was %s", was.Access)
				body.Permission = new("admin")
			case permission == "" && (was.Access == "admin" || !maps.Equal(units, now.UnitsMap)):
				var parts []string
				for _, unit := range slices.Sorted(maps.Keys(units)) {
					if now.UnitsMap[unit] != units[unit] || was.Access == "admin" {
						parts = append(parts, fmt.Sprintf("%s %s", strings.TrimPrefix(unit, "repo."), units[unit]))
					}
				}
				c.line("give %s", strings.Join(parts, ", "))
				// Forgejo takes the parts only with a level beside them, which it then sets to the lowest of the parts
				body.UnitsMap, body.Permission = units, new("read")
			}
		}
		// Forgejo changes whether a team reaches every repository only when it is also sent the team's level
		if body.IncludesAllRepositories != nil && body.Permission == nil {
			body.Permission = new(was.Access)
		}
		out := teamChangeOut{Team: &was, Changes: c.list(), DryRun: in.DryRun}
		if !c.any() {
			if !givenBeyond(in.teamFields) && in.NewName == nil {
				return nil, out, errNothingToChange
			}
			out.Note = "nothing to do: it is that way already"

			return nil, out, nil
		}
		if in.DryRun {
			return nil, out, nil
		}
		// Forgejo needs the name with every change, so the one it has goes back unless another is given
		if body.Name == nil {
			body.Name = new(was.Name)
		}
		got, err := r.fj.OrgEditTeam(ctx, now.Id, body)
		if err != nil {
			return nil, teamChangeOut{Team: &was, Changes: []string{}}, fmt.Errorf("the team %s was not changed: %w", was.Name, refusal(err))
		}
		row := teamRowOf(got.Answer)
		out.Team = &row

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "team_delete",
		Description: "Delete a team. Its members stay in the organization, and lose what it gave them. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		teamArg
		confirmArg
	},
	) (*mcp.CallToolResult, teamChangeOut, error) {
		now, org, err := r.teamIn(ctx, in.teamArg)
		if err != nil {
			return nil, teamChangeOut{}, err
		}
		was := teamRowOf(now)
		if was.Access == "owner" {
			return nil, teamChangeOut{Team: &was}, fmt.Errorf("%s is the owners' team of %s, which Forgejo does not let be deleted", was.Name, org)
		}
		out := teamChangeOut{Team: &was, Changes: []string{}, DryRun: !in.Confirm}
		said := fmt.Sprintf("delete the team %s of %s", was.Name, org)
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.OrgDeleteTeam(ctx, now.Id); err != nil {
			return nil, out, fmt.Errorf("the team %s was not deleted: %w", was.Name, refusal(err))
		}
		out.Changes, out.Team = append(out.Changes, past(said)), nil

		return nil, out, nil
	})

	type teamMembersOut struct {
		Members []userRow `json:"members"`
		pageOut

		Member *bool `json:"member,omitempty" jsonschema:"with user, whether that user is in the team"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "team_members",
		Description: "List the members of a team; with user, whether that user is one.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		teamArg

		User string `json:"user,omitempty" jsonschema:"only whether this user is in it"`
		pageArg
	},
	) (*mcp.CallToolResult, teamMembersOut, error) {
		team, _, err := r.teamIn(ctx, in.teamArg)
		if err != nil {
			return nil, teamMembersOut{}, err
		}
		if user := strings.TrimSpace(in.User); user != "" {
			_, gerr := r.fj.OrgListTeamMember(ctx, team.Id, user)
			if gerr != nil && !client.IsNotFound(gerr) {
				return nil, teamMembersOut{}, fmt.Errorf("whether %s is in %s could not be read: %w", user, team.Name, refusal(gerr))
			}

			return nil, teamMembersOut{Members: []userRow{}, Member: new(gerr == nil)}, nil
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.User, int, error) {
			got, gerr := r.fj.OrgListTeamMembersWindow(ctx, team.Id, offset, limit)

			return got.Items, got.Total, gerr
		})
		if err != nil {
			return nil, teamMembersOut{}, fmt.Errorf("the members of %s could not be listed: %w", team.Name, refusal(err))
		}

		return nil, teamMembersOut{Members: userRowsOf(rows), pageOut: page}, nil
	})

	type teamMemberOut struct {
		Team    string   `json:"team"`
		Changes []string `json:"changes"`
		DryRun  bool     `json:"dry_run,omitempty"`
		Note    string   `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "team_member_add",
		Description: "Put a user in a team, which makes them a member of its organization too.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		teamArg
		dryRunArg

		User string `json:"user"`
	},
	) (*mcp.CallToolResult, teamMemberOut, error) {
		team, _, err := r.teamIn(ctx, in.teamArg)
		if err != nil {
			return nil, teamMemberOut{}, err
		}
		user, err := required(in.User, "user", "the user to put in the team")
		if err != nil {
			return nil, teamMemberOut{}, err
		}
		out := teamMemberOut{Team: team.Name, Changes: []string{}, DryRun: in.DryRun}
		if _, err := r.fj.OrgListTeamMember(ctx, team.Id, user); err == nil {
			out.Note = fmt.Sprintf("nothing to do: %s is in %s already", user, team.Name)

			return nil, out, nil
		}
		said := fmt.Sprintf("put %s in the team %s", user, team.Name)
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)

			return nil, out, nil
		}
		_, err = r.fj.OrgAddTeamMember(ctx, team.Id, user)
		switch {
		case client.IsNotFound(err):
			return nil, out, fmt.Errorf("there is no user %s", user)
		case err != nil:
			return nil, out, fmt.Errorf("%s was not put in %s: %w", user, team.Name, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "team_member_remove",
		Description: "Take a user out of a team. They stay in its organization while in another of its teams. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		teamArg
		confirmArg

		User string `json:"user"`
	},
	) (*mcp.CallToolResult, teamMemberOut, error) {
		team, _, err := r.teamIn(ctx, in.teamArg)
		if err != nil {
			return nil, teamMemberOut{}, err
		}
		user, err := required(in.User, "user", "the user to take out")
		if err != nil {
			return nil, teamMemberOut{}, err
		}
		if _, err := r.fj.OrgListTeamMember(ctx, team.Id, user); client.IsNotFound(err) {
			return nil, teamMemberOut{}, fmt.Errorf("%s is not in the team %s", user, team.Name)
		}
		out := teamMemberOut{Team: team.Name, Changes: []string{}, DryRun: !in.Confirm}
		said := fmt.Sprintf("take %s out of the team %s", user, team.Name)
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.OrgRemoveTeamMember(ctx, team.Id, user); err != nil {
			return nil, out, fmt.Errorf("%s was not taken out of %s: %w", user, team.Name, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))

		return nil, out, nil
	})

	type teamReposOut struct {
		Repos []repoRow `json:"repos"`
		pageOut

		Reaches *bool `json:"reaches,omitempty" jsonschema:"with repo, whether the team reaches it"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "team_repos",
		Description: "List the repositories a team reaches; with repo, whether it reaches that one.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		teamArg

		Repo string `json:"repo,omitempty" jsonschema:"only whether it reaches this repository of the organization, by its name"`
		pageArg
	},
	) (*mcp.CallToolResult, teamReposOut, error) {
		team, org, err := r.teamIn(ctx, in.teamArg)
		if err != nil {
			return nil, teamReposOut{}, err
		}
		if name := strings.TrimSpace(in.Repo); name != "" {
			name = name[strings.LastIndex(name, "/")+1:]
			_, gerr := r.fj.OrgListTeamRepo(ctx, team.Id, org, name)
			if gerr != nil && !client.IsNotFound(gerr) {
				return nil, teamReposOut{}, fmt.Errorf("whether %s reaches %s could not be read: %w", team.Name, name, refusal(gerr))
			}

			return nil, teamReposOut{Repos: []repoRow{}, Reaches: new(gerr == nil)}, nil
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.Repository, int, error) {
			got, gerr := r.fj.OrgListTeamReposWindow(ctx, team.Id, offset, limit)

			return got.Items, got.Total, gerr
		})
		if err != nil {
			return nil, teamReposOut{}, fmt.Errorf("the repositories of %s could not be listed: %w", team.Name, refusal(err))
		}
		out := teamReposOut{Repos: make([]repoRow, 0, len(rows)), pageOut: page}
		for i := range rows {
			out.Repos = append(out.Repos, repoRowOf(&rows[i]))
		}

		return nil, out, nil
	})

	type teamRepoIn struct {
		teamArg

		Repo string `json:"repo" jsonschema:"the repository of the organization, by its name"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "team_repo_add",
		Description: "Let a team reach one of its organization's repositories, with the access the team gives.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		teamRepoIn
		dryRunArg
	},
	) (*mcp.CallToolResult, teamMemberOut, error) {
		team, org, err := r.teamIn(ctx, in.teamArg)
		if err != nil {
			return nil, teamMemberOut{}, err
		}
		name, err := required(in.Repo, "repo", "the repository, by its name")
		if err != nil {
			return nil, teamMemberOut{}, err
		}
		name = name[strings.LastIndex(name, "/")+1:]
		out := teamMemberOut{Team: team.Name, Changes: []string{}, DryRun: in.DryRun}
		if team.IncludesAllRepositories {
			out.Note = fmt.Sprintf("nothing to do: %s reaches every repository of %s", team.Name, org)

			return nil, out, nil
		}
		if _, err := r.fj.OrgListTeamRepo(ctx, team.Id, org, name); err == nil {
			out.Note = fmt.Sprintf("nothing to do: %s reaches %s/%s already", team.Name, org, name)

			return nil, out, nil
		}
		said := fmt.Sprintf("let the team %s reach %s/%s", team.Name, org, name)
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)

			return nil, out, nil
		}
		_, err = r.fj.OrgAddTeamRepository(ctx, team.Id, org, name)
		switch {
		case client.IsNotFound(err):
			return nil, out, fmt.Errorf("%s has no repository %s", org, name)
		case err != nil:
			return nil, out, fmt.Errorf("%s was not let reach %s: %w", team.Name, name, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "team_repo_remove",
		Description: "Stop a team reaching one of its organization's repositories. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		teamRepoIn
		confirmArg
	},
	) (*mcp.CallToolResult, teamMemberOut, error) {
		team, org, err := r.teamIn(ctx, in.teamArg)
		if err != nil {
			return nil, teamMemberOut{}, err
		}
		name, err := required(in.Repo, "repo", "the repository, by its name")
		if err != nil {
			return nil, teamMemberOut{}, err
		}
		name = name[strings.LastIndex(name, "/")+1:]
		if team.IncludesAllRepositories {
			return nil, teamMemberOut{}, fmt.Errorf("%s reaches every repository of %s: team_edit with all_repos false stops that first", team.Name, org)
		}
		if _, err := r.fj.OrgListTeamRepo(ctx, team.Id, org, name); client.IsNotFound(err) {
			return nil, teamMemberOut{}, fmt.Errorf("%s does not reach %s/%s", team.Name, org, name)
		}
		out := teamMemberOut{Team: team.Name, Changes: []string{}, DryRun: !in.Confirm}
		said := fmt.Sprintf("stop the team %s reaching %s/%s", team.Name, org, name)
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.OrgRemoveTeamRepository(ctx, team.Id, org, name); err != nil {
			return nil, out, fmt.Errorf("%s was not stopped reaching %s: %w", team.Name, name, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))

		return nil, out, nil
	})
}
