package tools

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/pandorest/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// adminUserRow is one user as an administrator sees them.
type adminUserRow struct {
	userDetail

	SignInBlocked bool   `json:"sign_in_blocked,omitempty" jsonschema:"they may not sign in"`
	LoginName     string `json:"login_name,omitempty"      jsonschema:"their name at the outside sign-in source"`
	Source        int64  `json:"source,omitempty"          jsonschema:"the outside sign-in source they use, by its number; left out for Forgejo's own"`
}

func adminUserRowOf(u *forgejo.User) adminUserRow {
	return adminUserRow{userDetail: userDetailOf(u), SignInBlocked: u.ProhibitLogin, LoginName: u.LoginName, Source: u.SourceId}
}

// madePassword is a password for a new user when none is given, which they are made to change when they first sign in.
func madePassword() string {
	text := rand.Text()

	return text[:len(text)/2] + "-" + strings.ToLower(text[len(text)/2:])
}

// adminUserFields is what an administrator can set on a user, beside what the user can set themselves.
type adminUserFields struct {
	FullName    *string `json:"full_name,omitempty"`
	Email       *string `json:"email,omitempty"       jsonschema:"the address Forgejo writes to"`
	Description *string `json:"description,omitempty"`
	Website     *string `json:"website,omitempty"`
	Location    *string `json:"location,omitempty"`
	Pronouns    *string `json:"pronouns,omitempty"`
	Visibility  *string `json:"visibility,omitempty"  jsonschema:"who may see them: public, limited (signed-in users) or private (themselves and administrators)"`
	Restricted  *bool   `json:"restricted,omitempty"  jsonschema:"see only what they are given access to"`
}

//nolint:gocyclo,maintidx // eight tools registered in one function, each a handler of its own: the count is theirs added up
func registerAdminUserTools(r *registry) {
	type adminUsersOut struct {
		Users []adminUserRow `json:"users"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "admin_user_list",
		Description: "List every user of the server as an administrator sees them, with their addresses, when they last signed in, and whether they may. Needs an administrator's token.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		LoginName string `json:"login_name,omitempty" jsonschema:"only the user with this name at an outside sign-in source"`
		Source    int64  `json:"source,omitempty"     jsonschema:"only users of this outside sign-in source, by its number"`
		Sort      string `json:"sort,omitempty"       jsonschema:"newest, oldest, alphabetically, reversealphabetically, recentupdate or leastupdate"`
		pageArg
	},
	) (*mcp.CallToolResult, adminUsersOut, error) {
		opts := forgejo.AdminSearchUsersOptions{LoginName: strings.TrimSpace(in.LoginName), Sort: strings.TrimSpace(in.Sort)}
		if in.Source != 0 {
			opts.SourceId = &in.Source
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.User, int, error) {
			got, err := r.fj.AdminSearchUsersWindow(ctx, offset, limit, opts)

			return got.Items, got.Total, err
		})
		if err != nil {
			return nil, adminUsersOut{}, fmt.Errorf("the users could not be listed: %w", refusal(err))
		}
		out := adminUsersOut{Users: make([]adminUserRow, 0, len(rows)), pageOut: page}
		for i := range rows {
			out.Users = append(out.Users, adminUserRowOf(&rows[i]))
		}

		return nil, out, nil
	})

	type adminUserChangeOut struct {
		User     *adminUserRow `json:"user,omitempty"     jsonschema:"the user as Forgejo has them now, read back"`
		Password string        `json:"password,omitempty" jsonschema:"the password made for them, shown this once: pass it on, they change it when they first sign in"`
		Changes  []string      `json:"changes"`
		DryRun   bool          `json:"dry_run,omitempty"`
		Note     string        `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "admin_user_create",
		Description: "Make a user. Without a password one is made and shown this once, and they change it when they first sign in. Needs an administrator's token. They are read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		adminUserFields
		dryRunArg

		Name       string `json:"name"                  jsonschema:"their user name, as their address and every tool take it"`
		Password   string `json:"password,omitempty"    jsonschema:"left out, one is made"`
		MustChange *bool  `json:"must_change,omitempty" jsonschema:"make them change the password when they first sign in; true unless given"`
		Notify     bool   `json:"notify,omitempty"      jsonschema:"mail them that the account was made"`
		Source     int64  `json:"source,omitempty"      jsonschema:"sign them in through this outside source, by its number, in place of a password"`
		LoginName  string `json:"login_name,omitempty"  jsonschema:"their name at that source"`
	},
	) (*mcp.CallToolResult, adminUserChangeOut, error) {
		name, err := required(in.Name, "name", "the user's name")
		if err != nil {
			return nil, adminUserChangeOut{}, err
		}
		email, err := required(deref(in.Email), "email", "the address Forgejo writes to")
		if err != nil {
			return nil, adminUserChangeOut{}, err
		}
		visibility, err := visibilityOf(in.Visibility)
		if err != nil {
			return nil, adminUserChangeOut{}, err
		}
		if _, err := r.fj.UserGet(ctx, name); err == nil {
			return nil, adminUserChangeOut{}, fmt.Errorf("the name %s is taken by a user or an organization", name)
		}
		password, made := in.Password, false
		if password == "" && in.Source == 0 {
			password, made = madePassword(), true
		}
		out := adminUserChangeOut{Changes: []string{}, DryRun: in.DryRun}
		said := fmt.Sprintf("make the user %s, %s", name, email)
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)
			if made {
				out.Note = "a password would be made for them"
			}

			return nil, out, nil
		}
		got, err := r.fj.AdminCreateUser(ctx, forgejo.CreateUserOption{
			Username: name, Email: email, FullName: strings.TrimSpace(deref(in.FullName)), Password: password, MustChangePassword: new(in.MustChange == nil || *in.MustChange), Restricted: in.Restricted,
			Visibility: deref(visibility), SendNotify: &in.Notify, SourceId: in.Source, LoginName: strings.TrimSpace(in.LoginName),
		})
		if err != nil {
			return nil, out, fmt.Errorf("the user %s was not made: %w", name, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))
		// what Forgejo does not take when a user is made is set straight after
		rest := forgejo.EditUserOption{Description: in.Description, Website: in.Website, Location: in.Location, Pronouns: in.Pronouns}
		if givenBeyond(rest) {
			if _, err := r.fj.AdminEditUser(ctx, name, rest); err != nil {
				return nil, out, fmt.Errorf("they were made, and their description, website, location or pronouns were not set: %w", refusal(err))
			}
		}
		if made {
			out.Password = password
		}
		back, err := r.userGet(ctx, got.Answer.Login)
		if err != nil {
			return nil, out, fmt.Errorf("it was done, and could not be read back: %w", err)
		}
		row := adminUserRowOf(back)
		out.User = &row

		return nil, out, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "admin_user_edit",
		Description: "Change a user as an administrator: what they show, whether they may sign in or are an administrator, what they may make, their password, or their name. Only what is given changes. Needs an administrator's token. They are read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		adminUserFields
		dryRunArg

		User          string   `json:"user"`
		NewName       *string  `json:"new_name,omitempty"        jsonschema:"rename them; their old address is kept as a redirect until another takes it"`
		Admin         *bool    `json:"admin,omitempty"           jsonschema:"an administrator of the whole server"`
		Active        *bool    `json:"active,omitempty"          jsonschema:"their account is confirmed and works"`
		SignInBlocked *bool    `json:"sign_in_blocked,omitempty" jsonschema:"they may not sign in"`
		Password      *string  `json:"password,omitempty"        jsonschema:"a new password for them"`
		MustChange    *bool    `json:"must_change,omitempty"     jsonschema:"make them change their password when they next sign in"`
		MakeOrgs      *bool    `json:"make_orgs,omitempty"       jsonschema:"they may make organizations"`
		GitHooks      *bool    `json:"git_hooks,omitempty"       jsonschema:"they may write git hooks, which run on the server: only for someone trusted with it"`
		LocalImport   *bool    `json:"local_import,omitempty"    jsonschema:"they may make a repository from a folder on the server"`
		MaxRepos      *int64   `json:"max_repos,omitempty"       jsonschema:"the most repositories they may own; -1 for the server's own limit"`
		Source        *int64   `json:"source,omitempty"          jsonschema:"sign them in through this outside source, by its number; 0 for Forgejo's own"`
		LoginName     *string  `json:"login_name,omitempty"      jsonschema:"their name at that source"`
		QuotaGroups   []string `json:"quota_groups,omitempty"    jsonschema:"in place of the quota groups they are in; an empty list takes them out of every one"`
	},
	) (*mcp.CallToolResult, adminUserChangeOut, error) {
		now, err := r.userGet(ctx, in.User)
		if err != nil {
			return nil, adminUserChangeOut{}, err
		}
		visibility, err := visibilityOf(in.Visibility)
		if err != nil {
			return nil, adminUserChangeOut{}, err
		}
		if in.NewName != nil && strings.TrimSpace(*in.NewName) == "" {
			return nil, adminUserChangeOut{}, errors.New("new_name is empty: a user has to have a name")
		}
		if in.Password != nil && *in.Password == "" {
			return nil, adminUserChangeOut{}, errors.New("password is empty: give the new password")
		}
		was := adminUserRowOf(now)
		c := &changes{dryRun: in.DryRun}
		body := forgejo.EditUserOption{}
		texts := []struct {
			what string
			now  string
			want *string
			into **string
		}{
			{"the full name", now.FullName, in.FullName, &body.FullName},
			{"the email address", now.Email, in.Email, &body.Email},
			{"the description", now.Description, in.Description, &body.Description},
			{"the website", now.Website, in.Website, &body.Website},
			{"the location", now.Location, in.Location, &body.Location},
			{"the pronouns", now.Pronouns, in.Pronouns, &body.Pronouns},
			{"who may see them", now.Visibility, visibility, &body.Visibility},
			{"the name at the sign-in source", now.LoginName, in.LoginName, &body.LoginName},
		}
		for _, t := range texts {
			if c.text(t.what, t.now, t.want) {
				*t.into = new(strings.TrimSpace(*t.want))
			}
		}
		flags := []struct {
			what string
			now  bool
			want *bool
			into **bool
		}{
			{"being an administrator", now.IsAdmin, in.Admin, &body.Admin},
			{"being active", now.Active, in.Active, &body.Active},
			{"blocking them from signing in", now.ProhibitLogin, in.SignInBlocked, &body.ProhibitLogin},
			{"seeing only what they are given", now.Restricted, in.Restricted, &body.Restricted},
		}
		for _, f := range flags {
			if c.flag(f.what, f.now, f.want) {
				*f.into = f.want
			}
		}
		if c.count("the sign-in source", now.SourceId, in.Source) {
			body.SourceId = in.Source
		}
		// Forgejo does not show these, so they are sent as given, without knowing what they were
		unseen := []struct {
			on, off string
			want    *bool
			into    **bool
		}{
			{"make them change their password", "stop making them change their password", in.MustChange, &body.MustChangePassword},
			{"let them make organizations", "stop them making organizations", in.MakeOrgs, &body.AllowCreateOrganization},
			{"let them write git hooks", "stop them writing git hooks", in.GitHooks, &body.AllowGitHook},
			{"let them make repositories from folders on the server", "stop them making repositories from folders on the server", in.LocalImport, &body.AllowImportLocal},
		}
		for _, u := range unseen {
			if u.want == nil {
				continue
			}
			if *u.want {
				c.line("%s", u.on)
			} else {
				c.line("%s", u.off)
			}
			*u.into = u.want
		}
		if in.MaxRepos != nil {
			c.line("set the most repositories they may own to %d", *in.MaxRepos)
			body.MaxRepoCreation = in.MaxRepos
		}
		if in.Password != nil {
			c.line("set a new password")
			body.Password = in.Password
		}
		var quotaGroups []string
		if in.QuotaGroups != nil {
			got, gerr := r.fj.AdminGetUserQuota(ctx, now.Login)
			if gerr != nil {
				return nil, adminUserChangeOut{}, fmt.Errorf("the quota groups of %s could not be read: %w", now.Login, quotaOff(gerr))
			}
			var quotaIn []string
			for _, g := range got.Answer.Groups {
				quotaIn = append(quotaIn, g.Name)
			}
			slices.Sort(quotaIn)
			want := namesOf(in.QuotaGroups)
			slices.Sort(want)
			if !slices.Equal(quotaIn, want) {
				switch {
				case len(want) == 0:
					c.line("take them out of the quota groups %s", strings.Join(quotaIn, ", "))
				case len(quotaIn) == 0:
					c.line("put them in the quota groups %s", strings.Join(want, ", "))
				default:
					c.line("put them in the quota groups %s, in place of %s", strings.Join(want, ", "), strings.Join(quotaIn, ", "))
				}
				quotaGroups = want
			}
		}
		rename := in.NewName != nil && strings.TrimSpace(*in.NewName) != now.Login
		if rename {
			c.line("rename them from %s to %s", now.Login, strings.TrimSpace(*in.NewName))
		}
		out := adminUserChangeOut{User: &was, Changes: c.list(), DryRun: in.DryRun}
		if !c.any() {
			if !givenBeyond(in, "user", "dry_run") && in.QuotaGroups == nil {
				return nil, out, errNothingToChange
			}
			out.Note = "nothing to do: it is that way already"

			return nil, out, nil
		}
		if in.DryRun {
			return nil, out, nil
		}
		name := now.Login
		if givenBeyond(body) {
			if _, err := r.fj.AdminEditUser(ctx, name, body); err != nil {
				return nil, adminUserChangeOut{User: &was, Changes: []string{}}, fmt.Errorf("%s was not changed: %w", name, refusal(err))
			}
		}
		if quotaGroups != nil {
			if _, err := r.fj.AdminSetUserQuotaGroups(ctx, name, forgejo.SetUserQuotaGroupsOptions{Groups: quotaGroups}); err != nil {
				return nil, out, fmt.Errorf("the quota groups of %s were not set: %w", name, refusal(err))
			}
		}
		if rename {
			to := strings.TrimSpace(*in.NewName)
			if _, err := r.fj.AdminRenameUser(ctx, name, forgejo.RenameUserOption{NewUsername: to}); err != nil {
				return nil, out, fmt.Errorf("%s was not renamed to %s: %w", name, to, refusal(err))
			}
			name = to
		}
		back, err := r.userGet(ctx, name)
		if err != nil {
			return nil, out, fmt.Errorf("it was done, and could not be read back: %w", err)
		}
		row := adminUserRowOf(back)
		out.User = &row

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "admin_user_delete",
		Description: "Delete a user. Forgejo refuses while they own repositories or are in an organization, unless purge deletes their repositories and takes them out of organizations too. Needs an administrator's token. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		confirmArg

		User  string `json:"user"`
		Purge bool   `json:"purge,omitempty" jsonschema:"delete their repositories with them, take them out of organizations, and delete those they are the last owner of"`
	},
	) (*mcp.CallToolResult, adminUserChangeOut, error) {
		now, err := r.userGet(ctx, in.User)
		if err != nil {
			return nil, adminUserChangeOut{}, err
		}
		was := adminUserRowOf(now)
		repos, err := everyRow(5000, r.fj.UserListReposEach(ctx, now.Login))
		if err != nil {
			return nil, adminUserChangeOut{}, fmt.Errorf("the repositories of %s could not be listed: %w", now.Login, refusal(err))
		}
		owned := slices.DeleteFunc(repos, func(repo forgejo.Repository) bool { return repo.Owner == nil || repo.Owner.Id != now.Id })
		orgs, err := everyRow(5000, r.fj.OrgListUserOrgsEach(ctx, now.Login))
		if err != nil {
			return nil, adminUserChangeOut{}, fmt.Errorf("the organizations of %s could not be listed: %w", now.Login, refusal(err))
		}
		var memberOf []string
		for _, o := range orgs {
			memberOf = append(memberOf, o.Name)
		}
		switch {
		case in.Purge:
		case len(owned) > 0:
			return nil, adminUserChangeOut{User: &was}, fmt.Errorf("%s owns %s, so Forgejo would refuse: move or delete them, or give purge to delete them too", now.Login, several(len(owned), "repository"))
		case len(memberOf) > 0:
			return nil, adminUserChangeOut{User: &was}, fmt.Errorf("%s is in %s, so Forgejo would refuse: take them out, or give purge to do it with the delete", now.Login, strings.Join(memberOf, ", "))
		}
		out := adminUserChangeOut{User: &was, Changes: []string{}, DryRun: !in.Confirm}
		said := "delete the user " + now.Login
		if in.Purge {
			if len(owned) > 0 {
				said += ", with " + several(len(owned), "repository")
			}
			if len(memberOf) > 0 {
				said += ", taking them out of " + strings.Join(memberOf, ", ")
			}
		}
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.AdminDeleteUser(ctx, now.Login, forgejo.AdminDeleteUserOptions{Purge: &in.Purge}); err != nil {
			return nil, out, fmt.Errorf("%s was not deleted: %w", now.Login, refusal(err))
		}
		out.Changes, out.User = append(out.Changes, past(said)), nil

		return nil, out, nil
	})

	type adminKeyOut struct {
		User    string     `json:"user"`
		Key     *sshKeyRow `json:"key,omitempty"     jsonschema:"the key as Forgejo has it now, read back"`
		Changes []string   `json:"changes"`
		DryRun  bool       `json:"dry_run,omitempty"`
		Note    string     `json:"note,omitempty"`
	}
	keyOf := func(ctx context.Context, user string, id int64) (*forgejo.PublicKey, error) {
		keys, err := everyRow(5000, r.fj.UserListKeysEach(ctx, user))
		if err != nil {
			return nil, fmt.Errorf("the SSH keys of %s could not be listed: %w", user, refusal(err))
		}
		for i := range keys {
			if keys[i].Id == id {
				return &keys[i], nil
			}
		}

		return nil, fmt.Errorf("%s has no SSH key %d", user, id)
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "admin_user_key_add",
		Description: "Give a user, the token's own too, an SSH key to push and pull with. A key can be on one user only, and not also a deploy key. Needs an administrator's token. It is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		dryRunArg

		User  string `json:"user"`
		Title string `json:"title" jsonschema:"what to call it: the machine it is on"`
		Key   string `json:"key"   jsonschema:"the SSH public key, as ssh-ed25519 AAAA... comment"`
	},
	) (*mcp.CallToolResult, adminKeyOut, error) {
		user, err := r.userGet(ctx, in.User)
		if err != nil {
			return nil, adminKeyOut{}, err
		}
		title, err := required(in.Title, "title", "what to call the key")
		if err != nil {
			return nil, adminKeyOut{}, err
		}
		key, err := required(in.Key, "key", "the SSH public key")
		if err != nil {
			return nil, adminKeyOut{}, err
		}
		out := adminKeyOut{User: user.Login, Changes: []string{}, DryRun: in.DryRun}
		said := fmt.Sprintf("give %s the SSH key %s", user.Login, title)
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)

			return nil, out, nil
		}
		made, err := r.fj.AdminCreatePublicKey(ctx, user.Login, forgejo.CreateKeyOption{Title: title, Key: key})
		if err != nil {
			return nil, out, fmt.Errorf("%s was not given the SSH key %s: %w", user.Login, title, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))
		back, err := keyOf(ctx, user.Login, made.Answer.Id)
		if err != nil {
			return nil, out, fmt.Errorf("it was done, and could not be read back: %w", err)
		}
		row := sshKeyRowOf(back, false)
		out.Key = &row

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "admin_user_key_delete",
		Description: "Take an SSH key off a user: the machine that holds it can no longer push or pull as them. Needs an administrator's token. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		confirmArg

		User string `json:"user"`
		ID   int64  `json:"id"   jsonschema:"the key's number"`
	},
	) (*mcp.CallToolResult, adminKeyOut, error) {
		user, err := required(in.User, "user", "the user the key is on")
		if err != nil {
			return nil, adminKeyOut{}, err
		}
		id, err := number(in.ID, "id")
		if err != nil {
			return nil, adminKeyOut{}, err
		}
		key, err := keyOf(ctx, user, id)
		if err != nil {
			return nil, adminKeyOut{}, err
		}
		row := sshKeyRowOf(key, false)
		out := adminKeyOut{User: user, Key: &row, Changes: []string{}, DryRun: !in.Confirm}
		said := fmt.Sprintf("take the SSH key %s, %s, off %s", row.Title, row.Fingerprint, user)
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.AdminDeleteUserPublicKey(ctx, user, id); err != nil {
			return nil, out, fmt.Errorf("the SSH key %s was not taken off %s: %w", row.Title, user, refusal(err))
		}
		out.Changes, out.Key = append(out.Changes, past(said)), nil

		return nil, out, nil
	})

	type adminEmailRow struct {
		Email    string `json:"email"`
		User     string `json:"user,omitempty"`
		Primary  bool   `json:"primary,omitempty"`
		Verified bool   `json:"verified"`
	}
	type adminEmailsOut struct {
		Emails []adminEmailRow `json:"emails"`
		pageOut
	}
	emailRowsOf := func(all []forgejo.Email) []adminEmailRow {
		rows := make([]adminEmailRow, 0, len(all))
		for _, e := range all {
			rows = append(rows, adminEmailRow{Email: e.Email, User: e.Username, Primary: e.Primary, Verified: e.Verified})
		}

		return rows
	}
	add(r, readTool, &mcp.Tool{
		Name:        "admin_emails",
		Description: "List the email addresses of every user, or those with given words in them, or one user's. Needs an administrator's token.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		User  string `json:"user,omitempty"  jsonschema:"only this user's"`
		Query string `json:"query,omitempty" jsonschema:"only addresses with this in them"`
		pageArg
	},
	) (*mcp.CallToolResult, adminEmailsOut, error) {
		user, query := strings.TrimSpace(in.User), strings.TrimSpace(in.Query)
		if user != "" {
			if query != "" {
				return nil, adminEmailsOut{}, errors.New("give user or query, not both")
			}
			got, err := r.fj.AdminListUserEmails(ctx, user)
			switch {
			case client.IsNotFound(err):
				return nil, adminEmailsOut{}, fmt.Errorf("there is no user %s", user)
			case err != nil:
				return nil, adminEmailsOut{}, fmt.Errorf("the addresses of %s could not be listed: %w", user, refusal(err))
			}
			rows := emailRowsOf(got.Answer)
			for i := range rows {
				rows[i].User = user
			}

			return nil, adminEmailsOut{Emails: rows, Total: len(rows)}, nil
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.Email, int, error) {
			if query != "" {
				got, err := r.fj.AdminSearchEmailsWindow(ctx, offset, limit, forgejo.AdminSearchEmailsOptions{Q: query})

				return got.Items, got.Total, err
			}
			got, err := r.fj.AdminGetAllEmailsWindow(ctx, offset, limit)

			return got.Items, got.Total, err
		})
		if err != nil {
			return nil, adminEmailsOut{}, fmt.Errorf("the addresses could not be listed: %w", refusal(err))
		}

		return nil, adminEmailsOut{Emails: emailRowsOf(rows), pageOut: page}, nil
	})

	type adminEmailChangeOut struct {
		User    string          `json:"user"`
		Emails  []adminEmailRow `json:"emails"`
		Changes []string        `json:"changes"`
		DryRun  bool            `json:"dry_run,omitempty"`
		Note    string          `json:"note,omitempty"`
	}
	add(r, deleteTool, &mcp.Tool{
		Name:        "admin_email_delete",
		Description: "Take email addresses off a user. The one Forgejo writes to cannot go. Needs an administrator's token. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		confirmArg

		User   string   `json:"user"`
		Emails []string `json:"emails"`
	},
	) (*mcp.CallToolResult, adminEmailChangeOut, error) {
		user, err := required(in.User, "user", "the user the addresses are on")
		if err != nil {
			return nil, adminEmailChangeOut{}, err
		}
		var given []string
		for _, e := range in.Emails {
			if e = strings.TrimSpace(e); e != "" && !slices.Contains(given, e) {
				given = append(given, e)
			}
		}
		if len(given) == 0 {
			return nil, adminEmailChangeOut{}, errors.New("emails is required: one address or more")
		}
		read := func() ([]adminEmailRow, error) {
			got, gerr := r.fj.AdminListUserEmails(ctx, user)
			switch {
			case client.IsNotFound(gerr):
				return nil, fmt.Errorf("there is no user %s", user)
			case gerr != nil:
				return nil, fmt.Errorf("the addresses of %s could not be listed: %w", user, refusal(gerr))
			}

			return emailRowsOf(got.Answer), nil
		}
		now, err := read()
		if err != nil {
			return nil, adminEmailChangeOut{}, err
		}
		for _, e := range given {
			i := slices.IndexFunc(now, func(row adminEmailRow) bool { return strings.EqualFold(row.Email, e) })
			switch {
			case i < 0:
				return nil, adminEmailChangeOut{User: user, Emails: now}, fmt.Errorf("%s is not one of the addresses of %s", e, user)
			case now[i].Primary:
				return nil, adminEmailChangeOut{User: user, Emails: now}, fmt.Errorf("%s is the address Forgejo writes to, which cannot be taken off; admin_user_edit with email gives them another first", e)
			}
		}
		out := adminEmailChangeOut{User: user, Emails: now, Changes: []string{}, DryRun: !in.Confirm}
		said := fmt.Sprintf("take %s off %s", strings.Join(given, ", "), user)
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.AdminDeleteUserEmails(ctx, user, forgejo.DeleteEmailOption{Emails: given}); err != nil {
			return nil, out, fmt.Errorf("the addresses were not taken off %s: %w", user, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))
		if out.Emails, err = read(); err != nil {
			return nil, out, fmt.Errorf("it was done, and could not be read back: %w", err)
		}

		return nil, out, nil
	})
}
