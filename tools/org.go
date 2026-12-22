package tools

import (
	"context"
	"encoding/base64"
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

// orgRow is one organization.
type orgRow struct {
	Name        string `json:"name"`
	ID          int64  `json:"id"`
	FullName    string `json:"full_name,omitempty"`
	Description string `json:"description,omitempty"`
	Website     string `json:"website,omitempty"`
	Location    string `json:"location,omitempty"`
	Email       string `json:"email,omitempty"       jsonschema:"the address it shows to be reached at"`
	Visibility  string `json:"visibility"            jsonschema:"public, limited (signed-in users only) or private (members only)"`
	TeamAccess  bool   `json:"team_access,omitempty" jsonschema:"a repository's administrators may change which teams reach it"`
}

func orgRowOf(o *forgejo.Organization) orgRow {
	return orgRow{
		Name: o.Name, ID: o.Id, FullName: o.FullName, Description: o.Description, Website: o.Website, Location: o.Location, Email: o.Email, Visibility: o.Visibility,
		TeamAccess: o.RepoAdminChangeTeamAccess,
	}
}

// orgGet reads an organization, and says plainly when there is none by that name.
func (r *registry) orgGet(ctx context.Context, name string) (*forgejo.Organization, error) {
	org := strings.TrimSpace(name)
	if org == "" {
		return nil, errors.New("org is required: the organization's name")
	}
	got, err := r.fj.OrgGet(ctx, org)
	switch {
	case client.IsNotFound(err):
		return nil, fmt.Errorf("there is no organization %s, or the token's user cannot see it", org)
	case err != nil:
		return nil, fmt.Errorf("the organization %s could not be read: %w", org, refusal(err))
	}

	return got.Answer, nil
}

// visibilities is who may see a user or an organization.
var visibilities = []string{"public", "limited", "private"}

func visibilityOf(given *string) (*string, error) {
	if given == nil {
		return nil, nil
	}
	v := strings.ToLower(strings.TrimSpace(*given))
	if slices.Contains(visibilities, v) {
		return &v, nil
	}

	return nil, fmt.Errorf("visibility is %q: it is public, limited or private", *given)
}

// orgFields is what an organization shows of itself, given to make or change one.
type orgFields struct {
	FullName    *string `json:"full_name,omitempty"`
	Description *string `json:"description,omitempty"`
	Website     *string `json:"website,omitempty"`
	Location    *string `json:"location,omitempty"`
	Email       *string `json:"email,omitempty"       jsonschema:"the address it shows to be reached at"`
	Visibility  *string `json:"visibility,omitempty"  jsonschema:"public, limited (signed-in users only) or private (members only)"`
	TeamAccess  *bool   `json:"team_access,omitempty" jsonschema:"let a repository's administrators change which teams reach it"`
}

// blockedRow is one user an organization or a user has blocked.
type blockedRow struct {
	User    string `json:"user"`
	ID      int64  `json:"id"`
	Blocked string `json:"blocked,omitempty" jsonschema:"when"`
}

// blockedRowsOf names the users blocked, which Forgejo gives only by number.
func (r *registry) blockedRowsOf(ctx context.Context, all []forgejo.BlockedUser) []blockedRow {
	rows := make([]blockedRow, 0, len(all))
	for _, b := range all {
		row := blockedRow{ID: b.BlockId, Blocked: when(b.CreatedAt), User: strconv.FormatInt(b.BlockId, 10)}
		if got, err := r.fj.UserSearch(ctx, forgejo.UserSearchOptions{Uid: new(b.BlockId)}); err == nil && got.Answer != nil && len(got.Answer.Data) > 0 {
			row.User = got.Answer.Data[0].Login
		}
		rows = append(rows, row)
	}

	return rows
}

// publicMembers is the members of an organization who show their membership to everyone. Forgejo's list of them holds every member when one of them
// asks, those who hide it too, so each is asked about in turn.
func (r *registry) publicMembers(ctx context.Context, org string) ([]forgejo.User, error) {
	listed, err := everyRow(mostAudited, r.fj.OrgListPublicMembersEach(ctx, org))
	if err != nil {
		return nil, fmt.Errorf("the public members of %s could not be listed: %w", org, refusal(err))
	}

	shown := make([]forgejo.User, 0, len(listed))
	for _, u := range listed {
		_, err := r.fj.OrgIsPublicMember(ctx, org, u.Login)
		switch {
		case client.IsNotFound(err):
		case err != nil:
			return nil, fmt.Errorf("whether %s shows membership of %s could not be read: %w", u.Login, org, refusal(err))
		default:
			shown = append(shown, u)
		}
	}

	return shown, nil
}

//nolint:gocyclo,maintidx // a dozen tools registered in one function, each a handler of its own: the count is theirs added up
func registerOrgTools(r *registry) {
	type orgsOut struct {
		Orgs []orgRow `json:"orgs"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "org_list",
		Description: "List the organizations the token's user belongs to, those another user belongs to that the token can see, or with all, every organization on the server it can see.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		User string `json:"user,omitempty" jsonschema:"the user whose organizations to list; left out, the token's user"`
		All  bool   `json:"all,omitempty"  jsonschema:"every organization on the server instead"`
		pageArg
	},
	) (*mcp.CallToolResult, orgsOut, error) {
		user := strings.TrimSpace(in.User)
		if user != "" && in.All {
			return nil, orgsOut{}, errors.New("give user or all, not both")
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.Organization, int, error) {
			switch {
			case in.All:
				got, err := r.fj.OrgGetAllWindow(ctx, offset, limit)

				return got.Items, got.Total, err
			case user != "":
				got, err := r.fj.OrgListUserOrgsWindow(ctx, user, offset, limit)

				return got.Items, got.Total, err
			}
			got, err := r.fj.OrgListCurrentUserOrgsWindow(ctx, offset, limit)

			return got.Items, got.Total, err
		})
		switch {
		case client.IsNotFound(err) && user != "":
			return nil, orgsOut{}, fmt.Errorf("there is no user %s", user)
		case err != nil:
			return nil, orgsOut{}, fmt.Errorf("the organizations could not be listed: %w", refusal(err))
		}
		out := orgsOut{Orgs: make([]orgRow, 0, len(rows)), pageOut: page}
		for i := range rows {
			out.Orgs = append(out.Orgs, orgRowOf(&rows[i]))
		}

		return nil, out, nil
	})

	type orgOut struct {
		orgRow

		Permissions *orgPermissions `json:"permissions,omitempty" jsonschema:"with user, what that user may do in it"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "org_get",
		Description: "Read an organization: its names, who may see it, and where to reach it; with user, also what that user may do in it.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		Org  string `json:"org"`
		User string `json:"user,omitempty" jsonschema:"also say what this user may do in it"`
	},
	) (*mcp.CallToolResult, orgOut, error) {
		got, err := r.orgGet(ctx, in.Org)
		if err != nil {
			return nil, orgOut{}, err
		}
		out := orgOut{orgRow: orgRowOf(got)}
		if user := strings.TrimSpace(in.User); user != "" {
			perms, err := r.fj.OrgGetUserPermissions(ctx, user, got.Name)
			if err != nil {
				return nil, out, fmt.Errorf("what %s may do in %s could not be read: %w", user, got.Name, refusal(err))
			}
			p := perms.Answer
			out.Permissions = &orgPermissions{Owner: p.IsOwner, Admin: p.IsAdmin, Write: p.CanWrite, Read: p.CanRead, CreateRepos: p.CanCreateRepository}
		}

		return nil, out, nil
	})

	type orgChangeOut struct {
		Org     *orgRow  `json:"org,omitempty"     jsonschema:"the organization as Forgejo has it now, read back"`
		Changes []string `json:"changes"`
		DryRun  bool     `json:"dry_run,omitempty"`
		Note    string   `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "org_create",
		Description: "Make an organization, owned by the token's user, who is put in its Owners team; or as an administrator, by another user. It is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		orgFields
		dryRunArg

		Name  string `json:"name"            jsonschema:"its name, as its address and every tool take it"`
		Owner string `json:"owner,omitempty" jsonschema:"the user to own it and be put in its Owners team; left out, the token's user. Another user needs an administrator's token"`
	},
	) (*mcp.CallToolResult, orgChangeOut, error) {
		name, err := required(in.Name, "name", "the organization's name")
		if err != nil {
			return nil, orgChangeOut{}, err
		}
		visibility, err := visibilityOf(in.Visibility)
		if err != nil {
			return nil, orgChangeOut{}, err
		}
		if _, err := r.fj.UserGet(ctx, name); err == nil {
			return nil, orgChangeOut{}, fmt.Errorf("the name %s is taken by a user or an organization", name)
		}
		owner := strings.TrimSpace(in.Owner)
		if owner != "" {
			got, gerr := r.userGet(ctx, owner)
			if gerr != nil {
				return nil, orgChangeOut{}, gerr
			}
			owner = got.Login
		}
		out := orgChangeOut{Changes: []string{}, DryRun: in.DryRun}
		said := "make the organization " + name
		if visibility != nil && *visibility != "public" {
			said += ", " + *visibility
		}
		if owner != "" {
			said += ", owned by " + owner
		}
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)

			return nil, out, nil
		}
		body := forgejo.CreateOrgOption{
			Username: name, FullName: strings.TrimSpace(deref(in.FullName)), Description: deref(in.Description), Website: strings.TrimSpace(deref(in.Website)),
			Location: strings.TrimSpace(deref(in.Location)), Email: strings.TrimSpace(deref(in.Email)), Visibility: deref(visibility), RepoAdminChangeTeamAccess: in.TeamAccess,
		}
		create := func() (*forgejo.Organization, error) {
			if owner != "" {
				got, gerr := r.fj.AdminCreateOrg(ctx, owner, body)

				return got.Answer, gerr
			}
			got, gerr := r.fj.OrgCreate(ctx, body)

			return got.Answer, gerr
		}
		made, err := create()
		if err != nil {
			return nil, out, fmt.Errorf("the organization %s was not made: %w", name, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))
		row := orgRowOf(made)
		out.Org = &row

		return nil, out, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "org_edit",
		Description: "Change an organization: what it shows of itself, who may see it, or its name. Only what is given changes. It is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		orgFields
		dryRunArg

		Org     string  `json:"org"`
		NewName *string `json:"new_name,omitempty" jsonschema:"rename it; its old address sends visitors to the new one"`
	},
	) (*mcp.CallToolResult, orgChangeOut, error) {
		now, err := r.orgGet(ctx, in.Org)
		if err != nil {
			return nil, orgChangeOut{}, err
		}
		was := orgRowOf(now)
		visibility, err := visibilityOf(in.Visibility)
		if err != nil {
			return nil, orgChangeOut{}, err
		}
		c := &changes{dryRun: in.DryRun}
		body := forgejo.EditOrgOption{}
		if c.text("the full name", was.FullName, in.FullName) {
			body.FullName = new(strings.TrimSpace(*in.FullName))
		}
		if c.text("the description", was.Description, in.Description) {
			body.Description = new(strings.TrimSpace(*in.Description))
		}
		if c.text("the website", was.Website, in.Website) {
			body.Website = new(strings.TrimSpace(*in.Website))
		}
		if c.text("the location", was.Location, in.Location) {
			body.Location = new(strings.TrimSpace(*in.Location))
		}
		if c.text("the email", was.Email, in.Email) {
			body.Email = new(strings.TrimSpace(*in.Email))
		}
		if c.text("who may see it", was.Visibility, visibility) {
			body.Visibility = visibility
		}
		if c.flag("letting repository administrators change team access", was.TeamAccess, in.TeamAccess) {
			body.RepoAdminChangeTeamAccess = in.TeamAccess
		}
		rename := strings.TrimSpace(deref(in.NewName))
		if in.NewName != nil && rename == "" {
			return nil, orgChangeOut{}, errors.New("new_name is empty: an organization has to have a name")
		}
		if rename != "" && rename != was.Name {
			c.line("rename it from %s to %s", was.Name, rename)
		}
		out := orgChangeOut{Org: &was, Changes: c.list(), DryRun: in.DryRun}
		if !c.any() {
			if !givenBeyond(in.orgFields) && in.NewName == nil {
				return nil, out, errNothingToChange
			}
			out.Note = "nothing to do: it is that way already"

			return nil, out, nil
		}
		if in.DryRun {
			return nil, out, nil
		}
		name := was.Name
		if body != (forgejo.EditOrgOption{}) {
			if _, err := r.fj.OrgEdit(ctx, name, body); err != nil {
				return nil, orgChangeOut{Org: &was, Changes: []string{}}, fmt.Errorf("%s was not changed: %w", name, refusal(err))
			}
		}
		if rename != "" && rename != was.Name {
			if _, err := r.fj.RenameOrg(ctx, name, forgejo.RenameOrgOption{NewName: rename}); err != nil {
				return nil, out, fmt.Errorf("%s was not renamed, though the rest was changed: %w", name, refusal(err))
			}
			name = rename
		}
		if back, err := r.orgGet(ctx, name); err == nil {
			row := orgRowOf(back)
			out.Org = &row
		}

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "org_delete",
		Description: "Delete an organization, with its teams. Forgejo refuses while it owns repositories or packages: they are moved or deleted first. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		confirmArg

		Org string `json:"org"`
	},
	) (*mcp.CallToolResult, orgChangeOut, error) {
		now, err := r.orgGet(ctx, in.Org)
		if err != nil {
			return nil, orgChangeOut{}, err
		}
		was := orgRowOf(now)
		repos, err := r.fj.OrgListRepos(ctx, was.Name, forgejo.OrgListReposOptions{Limit: new(1)})
		if err == nil && len(repos.Answer) > 0 {
			return nil, orgChangeOut{Org: &was}, fmt.Errorf("%s still owns repositories, so Forgejo would refuse: move or delete them first", was.Name)
		}
		out := orgChangeOut{Org: &was, Changes: []string{}, DryRun: !in.Confirm}
		said := "delete the organization " + was.Name
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.OrgDelete(ctx, was.Name); err != nil {
			return nil, out, fmt.Errorf("%s was not deleted: %w", was.Name, refusal(err))
		}
		out.Changes, out.Org = append(out.Changes, past(said)), nil

		return nil, out, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "org_avatar_set",
		Description: "Give an organization a picture, from a file on the machine this server runs on, in place of the one it has.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		dryRunArg

		Org  string `json:"org"`
		From string `json:"from" jsonschema:"the picture to use, a file on the machine this server runs on, by its full path: PNG, JPEG, GIF or WebP"`
	},
	) (*mcp.CallToolResult, orgChangeOut, error) {
		now, err := r.orgGet(ctx, in.Org)
		if err != nil {
			return nil, orgChangeOut{}, err
		}
		image, err := readLocalFile(in.From, avatarMost)
		if err != nil {
			return nil, orgChangeOut{}, err
		}
		out := orgChangeOut{Changes: []string{}, DryRun: in.DryRun}
		said := fmt.Sprintf("give %s the picture %s, %d bytes", now.Name, in.From, len(image))
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)

			return nil, out, nil
		}
		if _, err := r.fj.OrgUpdateAvatar(ctx, now.Name, forgejo.UpdateUserAvatarOption{Image: base64.StdEncoding.EncodeToString(image)}); err != nil {
			return nil, out, fmt.Errorf("%s was not given the picture: %w", now.Name, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "org_avatar_delete",
		Description: "Take an organization's picture away; it is shown with a made-up one. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		confirmArg

		Org string `json:"org"`
	},
	) (*mcp.CallToolResult, orgChangeOut, error) {
		now, err := r.orgGet(ctx, in.Org)
		if err != nil {
			return nil, orgChangeOut{}, err
		}
		out := orgChangeOut{Changes: []string{}, DryRun: !in.Confirm}
		said := "take away the picture of " + now.Name
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.OrgDeleteAvatar(ctx, now.Name); err != nil {
			return nil, out, fmt.Errorf("the picture of %s was not taken away: %w", now.Name, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))

		return nil, out, nil
	})

	type membersOut struct {
		Members []userRow `json:"members"`
		pageOut

		Member *bool `json:"member,omitempty" jsonschema:"with user, whether that user is a member"`
		Public *bool `json:"public,omitempty" jsonschema:"with user, whether that user shows the membership to everyone"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "org_members",
		Description: "List the members of an organization: every one the token can see, or with public, only those who show their membership to everyone. With user, whether that user is one.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		Org    string `json:"org"`
		Public bool   `json:"public,omitempty" jsonschema:"only those who show their membership"`
		User   string `json:"user,omitempty"   jsonschema:"only whether this user is a member"`
		pageArg
	},
	) (*mcp.CallToolResult, membersOut, error) {
		org, err := required(in.Org, "org", "the organization's name")
		if err != nil {
			return nil, membersOut{}, err
		}
		if user := strings.TrimSpace(in.User); user != "" {
			_, gerr := r.fj.OrgIsMember(ctx, org, user)
			member := gerr == nil
			if gerr != nil && !client.IsNotFound(gerr) {
				return nil, membersOut{}, fmt.Errorf("whether %s is a member of %s could not be read: %w", user, org, refusal(gerr))
			}
			_, gerr = r.fj.OrgIsPublicMember(ctx, org, user)
			if gerr != nil && !client.IsNotFound(gerr) {
				return nil, membersOut{}, fmt.Errorf("whether %s shows membership of %s could not be read: %w", user, org, refusal(gerr))
			}

			return nil, membersOut{Members: []userRow{}, Member: &member, Public: new(gerr == nil)}, nil
		}
		if in.Public {
			shown, perr := r.publicMembers(ctx, org)
			if perr != nil {
				return nil, membersOut{}, perr
			}
			limit, offset := in.Args()
			rows := shown[min(offset, len(shown)):min(offset+limit, len(shown))]

			return nil, membersOut{Members: userRowsOf(rows), pageOut: mcpregistry.Paged(offset, len(rows), len(shown))}, nil
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.User, int, error) {
			got, gerr := r.fj.OrgListMembersWindow(ctx, org, offset, limit)

			return got.Items, got.Total, gerr
		})
		if err != nil {
			return nil, membersOut{}, fmt.Errorf("the members of %s could not be listed: %w", org, refusal(err))
		}

		return nil, membersOut{Members: userRowsOf(rows), pageOut: page}, nil
	})

	type memberChangeOut struct {
		Org     string   `json:"org"`
		User    string   `json:"user"`
		Changes []string `json:"changes"`
		DryRun  bool     `json:"dry_run,omitempty"`
		Note    string   `json:"note,omitempty"`
	}
	add(r, deleteTool, &mcp.Tool{
		Name:        "org_member_remove",
		Description: "Take a user out of an organization, and out of every team of it. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		confirmArg

		Org  string `json:"org"`
		User string `json:"user"`
	},
	) (*mcp.CallToolResult, memberChangeOut, error) {
		org, err := required(in.Org, "org", "the organization's name")
		if err != nil {
			return nil, memberChangeOut{}, err
		}
		user, err := required(in.User, "user", "the member to take out")
		if err != nil {
			return nil, memberChangeOut{}, err
		}
		if _, err := r.fj.OrgIsMember(ctx, org, user); err != nil {
			if client.IsNotFound(err) {
				return nil, memberChangeOut{}, fmt.Errorf("%s is not a member of %s", user, org)
			}

			return nil, memberChangeOut{}, fmt.Errorf("whether %s is a member of %s could not be read: %w", user, org, refusal(err))
		}
		out := memberChangeOut{Org: org, User: user, Changes: []string{}, DryRun: !in.Confirm}
		said := fmt.Sprintf("take %s out of %s and its teams", user, org)
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.OrgDeleteMember(ctx, org, user); err != nil {
			return nil, out, fmt.Errorf("%s was not taken out of %s: %w", user, org, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))

		return nil, out, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "org_member_show",
		Description: "Show or hide a member's membership of an organization to everyone. Members may do it for themselves; owners for anyone.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		dryRunArg

		Org    string `json:"org"`
		User   string `json:"user,omitempty" jsonschema:"the member; left out, the token's user"`
		Public *bool  `json:"public"         jsonschema:"true shows it to everyone, false hides it from those outside"`
	},
	) (*mcp.CallToolResult, memberChangeOut, error) {
		org, err := required(in.Org, "org", "the organization's name")
		if err != nil {
			return nil, memberChangeOut{}, err
		}
		if in.Public == nil {
			return nil, memberChangeOut{}, errors.New("public is required: true shows the membership, false hides it")
		}
		user := strings.TrimSpace(in.User)
		if user == "" {
			me, gerr := r.whoami(ctx)
			if gerr != nil {
				return nil, memberChangeOut{}, gerr
			}
			user = me.Login
		}
		if _, err := r.fj.OrgIsMember(ctx, org, user); client.IsNotFound(err) {
			return nil, memberChangeOut{}, fmt.Errorf("%s is not a member of %s", user, org)
		}
		_, err = r.fj.OrgIsPublicMember(ctx, org, user)
		shown := err == nil
		out := memberChangeOut{Org: org, User: user, DryRun: in.DryRun}
		c := &changes{dryRun: in.DryRun}
		if !c.choice(shown, in.Public, fmt.Sprintf("show %s's membership of %s to everyone", user, org), fmt.Sprintf("hide %s's membership of %s", user, org)) {
			out.Changes, out.Note = c.list(), "nothing to do: it is that way already"

			return nil, out, nil
		}
		out.Changes = c.list()
		if in.DryRun {
			return nil, out, nil
		}
		if *in.Public {
			_, err = r.fj.OrgPublicizeMember(ctx, org, user)
		} else {
			_, err = r.fj.OrgConcealMember(ctx, org, user)
		}
		if err != nil {
			return nil, memberChangeOut{Org: org, User: user, Changes: []string{}}, fmt.Errorf("the membership of %s was not changed: %w", user, refusal(err))
		}

		return nil, out, nil
	})

	type blocksOut struct {
		Blocked []blockedRow `json:"blocked"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "org_blocks",
		Description: "List the users an organization has blocked: they cannot open issues or pull requests, comment, or star and watch its repositories.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		Org string `json:"org"`
		pageArg
	},
	) (*mcp.CallToolResult, blocksOut, error) {
		org, err := required(in.Org, "org", "the organization's name")
		if err != nil {
			return nil, blocksOut{}, err
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.BlockedUser, int, error) {
			got, gerr := r.fj.OrgListBlockedUsersWindow(ctx, org, offset, limit)

			return got.Items, got.Total, gerr
		})
		if err != nil {
			return nil, blocksOut{}, fmt.Errorf("the users %s has blocked could not be listed: %w", org, refusal(err))
		}

		return nil, blocksOut{Blocked: r.blockedRowsOf(ctx, rows), pageOut: page}, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "org_block",
		Description: "Block a user from an organization, so they cannot open issues or pull requests, comment, or star and watch its repositories; or with blocked false, let them again.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		dryRunArg

		Org     string `json:"org"`
		User    string `json:"user"`
		Blocked *bool  `json:"blocked,omitempty" jsonschema:"true (the default) blocks them, false lets them again"`
	},
	) (*mcp.CallToolResult, memberChangeOut, error) {
		org, err := required(in.Org, "org", "the organization's name")
		if err != nil {
			return nil, memberChangeOut{}, err
		}
		user, err := required(in.User, "user", "the user to block")
		if err != nil {
			return nil, memberChangeOut{}, err
		}
		id, err := r.userID(ctx, user)
		if err != nil {
			return nil, memberChangeOut{}, err
		}
		blocks, err := everyRow(5000, r.fj.OrgListBlockedUsersEach(ctx, org))
		if err != nil {
			return nil, memberChangeOut{}, fmt.Errorf("the users %s has blocked could not be listed: %w", org, refusal(err))
		}
		blocked := false
		for _, b := range blocks {
			if b.BlockId == id {
				blocked = true
			}
		}
		want := in.Blocked == nil || *in.Blocked
		out := memberChangeOut{Org: org, User: user, DryRun: in.DryRun}
		c := &changes{dryRun: in.DryRun}
		if !c.choice(blocked, &want, fmt.Sprintf("block %s from %s", user, org), fmt.Sprintf("unblock %s in %s", user, org)) {
			out.Changes, out.Note = c.list(), "nothing to do: it is that way already"

			return nil, out, nil
		}
		out.Changes = c.list()
		if in.DryRun {
			return nil, out, nil
		}
		if want {
			_, err = r.fj.OrgBlockUser(ctx, org, user)
		} else {
			_, err = r.fj.OrgUnblockUser(ctx, org, user)
		}
		if err != nil {
			return nil, memberChangeOut{Org: org, User: user, Changes: []string{}}, fmt.Errorf("%s was not changed for %s: %w", user, org, refusal(err))
		}

		return nil, out, nil
	})

	add(r, readTool, &mcp.Tool{
		Name:        "org_activity",
		Description: "List what has happened in an organization's repositories, newest first, or in those of one of its teams: pushes, issues, pull requests, releases and the like.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		Org  string `json:"org"`
		Team any    `json:"team,omitempty" jsonschema:"only what happened in this team's repositories, by its name or number"`
		Date string `json:"date,omitempty" jsonschema:"only what happened on this day, as 2026-01-31"`
		pageArg
	},
	) (*mcp.CallToolResult, activityListOut, error) {
		org, err := required(in.Org, "org", "the organization's name")
		if err != nil {
			return nil, activityListOut{}, err
		}
		date := strings.TrimSpace(in.Date)
		var fetch readWindow[forgejo.Activity]
		if in.Team != nil {
			team, gerr := r.teamOf(ctx, org, in.Team)
			if gerr != nil {
				return nil, activityListOut{}, gerr
			}
			fetch = func(ctx context.Context, offset, limit int) ([]forgejo.Activity, int, error) {
				got, gerr := r.fj.OrgListTeamActivityFeedsWindow(ctx, team.Id, offset, limit, forgejo.OrgListTeamActivityFeedsOptions{Date: date})

				return got.Items, got.Total, gerr
			}
		} else {
			fetch = func(ctx context.Context, offset, limit int) ([]forgejo.Activity, int, error) {
				got, gerr := r.fj.OrgListActivityFeedsWindow(ctx, org, offset, limit, forgejo.OrgListActivityFeedsOptions{Date: date})

				return got.Items, got.Total, gerr
			}
		}
		rows, page, err := windowOf(ctx, in.pageArg, fetch)
		if err != nil {
			return nil, activityListOut{}, fmt.Errorf("the activity of %s could not be listed: %w", org, refusal(err))
		}

		return nil, activityListOut{Activity: activityRowsOf(rows), pageOut: page}, nil
	})
}

// orgPermissions is what a user may do in an organization.
type orgPermissions struct {
	Owner       bool `json:"owner"`
	Admin       bool `json:"admin"`
	Write       bool `json:"write"`
	Read        bool `json:"read"`
	CreateRepos bool `json:"create_repos" jsonschema:"may make repositories in it"`
}
