package tools

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// repoChangeOut is what a tool that makes or changes a repository answers.
type repoChangeOut struct {
	Repo    *repoDetail `json:"repo,omitempty"    jsonschema:"the repository as Forgejo has it now, read back; absent for a dry run of making one"`
	Changes []string    `json:"changes"           jsonschema:"what was done, in words; empty when nothing needed doing"`
	DryRun  bool        `json:"dry_run,omitempty" jsonschema:"nothing was done: changes says what would be"`
	Note    string      `json:"note,omitempty"`
}

// readBack is a repository read after a change, into what the tool answers; one that cannot be read is said in the note, since the change was made.
func (r *registry) readBack(ctx context.Context, repo repoRef, out *repoChangeOut) {
	got, err := r.repoGet(ctx, repo)
	if err != nil {
		out.Note = "it was done, and could not be read back: " + err.Error()

		return
	}
	d := repoDetailOf(got)
	out.Repo = &d
}

//nolint:gocyclo,maintidx // a dozen tools registered in one function, each a handler of its own: the count is theirs added up
func registerRepoWriteTools(r *registry) {
	type repoCreateIn struct {
		dryRunArg

		Name          string `json:"name"                     jsonschema:"what to call it: letters, digits, dashes, dots and underscores"`
		Owner         string `json:"owner,omitempty"          jsonschema:"the organization to make it in, or another user to make it for (which takes an administrator); left out, the token's user"`
		Description   string `json:"description,omitempty"`
		Private       bool   `json:"private,omitempty"        jsonschema:"seen only by its owner and those it is shared with"`
		Template      bool   `json:"template,omitempty"       jsonschema:"make it a template that others can be made from"`
		Init          bool   `json:"init,omitempty"           jsonschema:"give it a first commit, with the readme, licence and .gitignore asked for; without it the repository is empty"`
		DefaultBranch string `json:"default_branch,omitempty" jsonschema:"the name of its first branch; the server's default (main) unless given"`
		Readme        string `json:"readme,omitempty"         jsonschema:"the readme template to start it with, with init: Default"`
		License       string `json:"license,omitempty"        jsonschema:"the licence to start it with, with init, as template_list gives the licences: MIT, Apache-2.0"`
		Gitignores    string `json:"gitignores,omitempty"     jsonschema:"the .gitignore templates to start it with, with init, joined by commas: Go,Node"`
		Labels        string `json:"labels,omitempty"         jsonschema:"the set of issue labels to start it with: Default, Advanced"`
		ObjectFormat  string `json:"object_format,omitempty"  jsonschema:"what its git objects are named by: sha1 (the default) or sha256. It cannot be changed afterwards"`
		TrustModel    string `json:"trust_model,omitempty"    jsonschema:"whose signatures on commits it trusts: default, collaborator, committer or collaboratorcommitter"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "repo_create",
		Description: "Make a repository: the token's user's own, an organization's, or another user's (which takes an administrator). Empty unless init is given, which starts it with a first commit holding the readme, licence and .gitignore asked for. A name in use for that owner is refused by Forgejo. It is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in repoCreateIn) (*mcp.CallToolResult, repoChangeOut, error) {
		name, err := required(in.Name, "name", "what to call the repository")
		if err != nil {
			return nil, repoChangeOut{}, err
		}
		owner := strings.TrimSpace(in.Owner)
		body := forgejo.CreateRepoOption{
			Name: name, Description: in.Description, Private: new(in.Private), Template: new(in.Template), AutoInit: new(in.Init), DefaultBranch: in.DefaultBranch,
			Readme: in.Readme, License: in.License, Gitignores: in.Gitignores, IssueLabels: in.Labels, ObjectFormatName: in.ObjectFormat, TrustModel: in.TrustModel,
		}
		me, err := r.whoami(ctx)
		if err != nil {
			return nil, repoChangeOut{}, err
		}
		owner = cmp.Or(owner, me.Login)
		repo := repoRef{Owner: owner, Name: name}

		out := repoChangeOut{Changes: []string{}, DryRun: in.DryRun}
		if in.DryRun {
			out.Changes = append(out.Changes, "would make "+repo.String())

			return nil, out, nil
		}

		switch {
		case strings.EqualFold(owner, me.Login):
			_, err = r.fj.CreateCurrentUserRepo(ctx, body)
		default:
			var org bool
			if org, err = r.isOrg(ctx, owner); err != nil {
				return nil, out, err
			}
			if org {
				_, err = r.fj.CreateOrgRepo(ctx, owner, body)
			} else {
				_, err = r.fj.AdminCreateRepo(ctx, owner, body)
			}
		}
		if err != nil {
			return nil, out, fmt.Errorf("%s was not made: %w", repo, refusal(err))
		}
		out.Changes = append(out.Changes, "made "+repo.String())
		r.readBack(ctx, repo, &out)

		return nil, out, nil
	})

	type repoGenerateIn struct {
		dryRunArg

		Template      any    `json:"template"                     jsonschema:"the template repository to make it from: owner/name or its number"`
		Name          string `json:"name"                         jsonschema:"what to call the new repository"`
		Owner         string `json:"owner,omitempty"              jsonschema:"the user or organization the new repository is for; left out, the token's user"`
		Description   string `json:"description,omitempty"`
		Private       bool   `json:"private,omitempty"`
		DefaultBranch string `json:"default_branch,omitempty"     jsonschema:"the name of its default branch; the template's unless given"`
		Content       bool   `json:"content,omitempty"            jsonschema:"copy the files of the template's default branch"`
		Topics        bool   `json:"topics,omitempty"             jsonschema:"copy its topics"`
		Labels        bool   `json:"labels,omitempty"             jsonschema:"copy its issue labels"`
		Avatar        bool   `json:"avatar,omitempty"             jsonschema:"copy its avatar"`
		Webhooks      bool   `json:"webhooks,omitempty"           jsonschema:"copy its webhooks"`
		GitHooks      bool   `json:"git_hooks,omitempty"          jsonschema:"copy its git hooks"`
		Protections   bool   `json:"protected_branches,omitempty" jsonschema:"copy its branch protection rules"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "repo_generate",
		Description: "Make a repository from a template repository, copying what is asked for: the files of its default branch, its topics, labels, avatar, webhooks, git hooks and branch protections. Nothing is copied unless asked. The template must be marked as one (repo_edit template). It is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in repoGenerateIn) (*mcp.CallToolResult, repoChangeOut, error) {
		tmpl, err := r.repoOf(ctx, repoArg{Repo: in.Template})
		if err != nil {
			return nil, repoChangeOut{}, fmt.Errorf("template: %w", err)
		}
		name, err := required(in.Name, "name", "what to call the new repository")
		if err != nil {
			return nil, repoChangeOut{}, err
		}
		owner := strings.TrimSpace(in.Owner)
		if owner == "" {
			me, gerr := r.whoami(ctx)
			if gerr != nil {
				return nil, repoChangeOut{}, gerr
			}
			owner = me.Login
		}
		repo := repoRef{Owner: owner, Name: name}
		out := repoChangeOut{Changes: []string{}, DryRun: in.DryRun}
		if in.DryRun {
			out.Changes = append(out.Changes, fmt.Sprintf("would make %s from %s", repo, tmpl))

			return nil, out, nil
		}
		if _, err := r.fj.GenerateRepo(ctx, tmpl.Owner, tmpl.Name, forgejo.GenerateRepoOption{
			Name: name, Owner: owner, Description: in.Description, Private: new(in.Private), DefaultBranch: in.DefaultBranch, GitContent: new(in.Content), Topics: new(in.Topics),
			Labels: new(in.Labels), Avatar: new(in.Avatar), Webhooks: new(in.Webhooks), GitHooks: new(in.GitHooks), ProtectedBranch: new(in.Protections),
		}); err != nil {
			return nil, out, fmt.Errorf("%s was not made from %s: %w", repo, tmpl, refusal(err))
		}
		out.Changes = append(out.Changes, fmt.Sprintf("made %s from %s", repo, tmpl))
		r.readBack(ctx, repo, &out)

		return nil, out, nil
	})

	type repoMigrateIn struct {
		dryRunArg

		From           string `json:"from"                      jsonschema:"the address to clone from: https://github.com/owner/name.git"`
		Service        string `json:"service,omitempty"         jsonschema:"what is there, which decides what besides the code can be brought: git (the default, code only), github, gitlab, gitea, forgejo, gogs, onedev, gitbucket or codebase"`
		Name           string `json:"name"                      jsonschema:"what to call the repository here"`
		Owner          string `json:"owner,omitempty"           jsonschema:"the user or organization it is for here; left out, the token's user"`
		Description    string `json:"description,omitempty"`
		Private        bool   `json:"private,omitempty"`
		Mirror         bool   `json:"mirror,omitempty"          jsonschema:"keep it as a pull mirror, brought up to date from there on a schedule, rather than a copy that goes its own way"`
		MirrorInterval string `json:"mirror_interval,omitempty" jsonschema:"how often a mirror is brought up to date, as 8h0m0s; the server's default unless given"`
		Username       string `json:"username,omitempty"        jsonschema:"who to sign in as there, for a repository that is not public"`
		Password       string `json:"password,omitempty"        jsonschema:"the password to sign in with there"`
		Token          string `json:"token,omitempty"           jsonschema:"an access token of the service there, in place of a password"`
		Issues         bool   `json:"issues,omitempty"          jsonschema:"bring its issues too, from a service that has them"`
		Labels         bool   `json:"labels,omitempty"`
		Milestones     bool   `json:"milestones,omitempty"`
		Pulls          bool   `json:"pulls,omitempty"           jsonschema:"bring its pull requests"`
		Releases       bool   `json:"releases,omitempty"`
		Wiki           bool   `json:"wiki,omitempty"`
		LFS            bool   `json:"lfs,omitempty"             jsonschema:"bring its large files kept with git LFS"`
		LFSEndpoint    string `json:"lfs_endpoint,omitempty"    jsonschema:"where its LFS files are, when not beside it"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "repo_migrate",
		Description: "Bring a repository here from somewhere else: its code, and from a service that has them its issues, labels, milestones, pull requests, releases and wiki. As a mirror it is brought up to date from there on a schedule and nobody pushes to it here. The credentials given are used to clone and, for a mirror, kept by Forgejo to fetch with; they are never answered. Forgejo does the whole migration before it answers, so a large one takes a while.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in repoMigrateIn) (*mcp.CallToolResult, repoChangeOut, error) {
		from, err := required(in.From, "from", "the address to clone from")
		if err != nil {
			return nil, repoChangeOut{}, err
		}
		name, err := required(in.Name, "name", "what to call the repository here")
		if err != nil {
			return nil, repoChangeOut{}, err
		}
		owner := strings.TrimSpace(in.Owner)
		if owner == "" {
			me, gerr := r.whoami(ctx)
			if gerr != nil {
				return nil, repoChangeOut{}, gerr
			}
			owner = me.Login
		}
		repo := repoRef{Owner: owner, Name: name}
		out := repoChangeOut{Changes: []string{}, DryRun: in.DryRun}
		kind := "copy"
		if in.Mirror {
			kind = "mirror"
		}
		if in.DryRun {
			out.Changes = append(out.Changes, fmt.Sprintf("would make %s a %s of %s", repo, kind, from))

			return nil, out, nil
		}
		if _, err := r.fj.RepoMigrate(ctx, forgejo.MigrateRepoOptions{
			CloneAddr: from, Service: in.Service, RepoName: name, RepoOwner: owner, Description: in.Description, Private: new(in.Private), Mirror: new(in.Mirror), MirrorInterval: in.MirrorInterval,
			AuthUsername: in.Username, AuthPassword: in.Password, AuthToken: in.Token, Issues: new(in.Issues), Labels: new(in.Labels), Milestones: new(in.Milestones),
			PullRequests: new(in.Pulls), Releases: new(in.Releases), Wiki: new(in.Wiki), Lfs: new(in.LFS), LfsEndpoint: in.LFSEndpoint,
		}); err != nil {
			return nil, out, fmt.Errorf("%s was not brought here: %w", from, refusal(err))
		}
		out.Changes = append(out.Changes, fmt.Sprintf("made %s a %s of %s", repo, kind, from))
		r.readBack(ctx, repo, &out)

		return nil, out, nil
	})

	type repoForkIn struct {
		repoArg
		dryRunArg

		Name         string `json:"name,omitempty"         jsonschema:"what to call the fork; the repository's own name unless given"`
		Organization string `json:"organization,omitempty" jsonschema:"the organization to fork it into; left out, the token's user"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "repo_fork",
		Description: "Fork a repository: a copy of it for the token's user or one of its organizations, which keeps track of where it came from so that pull requests can be made back. Forgejo makes the copy in the background and answers at once; the fork is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in repoForkIn) (*mcp.CallToolResult, repoChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, repoChangeOut{}, err
		}
		out := repoChangeOut{Changes: []string{}, DryRun: in.DryRun}
		into := strings.TrimSpace(in.Organization)
		if into == "" {
			me, gerr := r.whoami(ctx)
			if gerr != nil {
				return nil, out, gerr
			}
			into = me.Login
		}
		fork := repoRef{Owner: into, Name: cmp.Or(strings.TrimSpace(in.Name), repo.Name)}
		if in.DryRun {
			out.Changes = append(out.Changes, fmt.Sprintf("would fork %s as %s", repo, fork))

			return nil, out, nil
		}
		made, err := r.fj.CreateFork(ctx, repo.Owner, repo.Name, forgejo.CreateForkOption{Name: strings.TrimSpace(in.Name), Organization: strings.TrimSpace(in.Organization)})
		if err != nil {
			return nil, out, fmt.Errorf("%s was not forked: %w", repo, refusal(err))
		}
		if made.Answer != nil && made.Answer.FullName != "" {
			fork.Owner, fork.Name, _ = strings.Cut(made.Answer.FullName, "/")
		}
		out.Changes = append(out.Changes, fmt.Sprintf("forked %s as %s", repo, fork))
		r.readBack(ctx, fork, &out)

		return nil, out, nil
	})

	type repoEditIn struct {
		repoArg
		dryRunArg
		confirmArg
		repoEditFields
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "repo_edit",
		Description: "Change a repository's settings: its name, description, website and default branch; whether it is private, a template or archived; what it has switched on (issues, pull requests, wiki, releases, packages, projects, actions); how pull requests are merged; its issue tracker and wiki; and a mirror's schedule. What is not given is kept. Making a private repository public needs confirm. It is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in repoEditIn) (*mcp.CallToolResult, repoChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, repoChangeOut{}, err
		}
		if !givenBeyond(in, "repo", "dry_run", "confirm") {
			return nil, repoChangeOut{}, errNothingToChange
		}
		now, err := r.repoGet(ctx, repo)
		if err != nil {
			return nil, repoChangeOut{}, err
		}
		was := repoDetailOf(now)

		// making a private repository public cannot be taken back, so without confirm it is said and not done
		goingPublic := now.Private && in.Private != nil && !*in.Private
		c := &changes{dryRun: in.DryRun || (goingPublic && !in.Confirm)}
		body, err := repoEditBody(now, &was, in.repoEditFields, c)
		if err != nil {
			return nil, repoChangeOut{}, fmt.Errorf("%s: %w", repo, err)
		}

		out := repoChangeOut{Repo: &was, Changes: c.list(), DryRun: c.dryRun}
		switch {
		case !c.any():
			out.Note = "nothing to do: it is that way already"

			return nil, out, nil
		case goingPublic && !in.Confirm && !in.DryRun:
			out.Note = "nothing was done: making a private repository public lets anyone see everything it holds and has ever held, which cannot be taken back. Call again with confirm to do it"

			return nil, out, nil
		case c.dryRun:
			return nil, out, nil
		}

		if _, err := r.fj.RepoEdit(ctx, repo.Owner, repo.Name, body); err != nil {
			out.Changes = []string{}

			return nil, out, fmt.Errorf("%s was not changed: %w", repo, refusal(err))
		}
		after := repo
		if body.Name != nil {
			after.Name = *body.Name
		}
		r.readBack(ctx, after, &out)

		return nil, out, nil
	})

	type repoDeleteIn struct {
		repoArg
		confirmArg
	}
	type repoDeleteOut struct {
		Repo    string   `json:"repo"`
		Deleted bool     `json:"deleted"            jsonschema:"it was deleted, and is read back as gone"`
		WouldGo []string `json:"would_go,omitempty" jsonschema:"what deleting it takes away, said before anything is deleted"`
		Note    string   `json:"note,omitempty"`
	}
	add(r, deleteTool, &mcp.Tool{
		Name:        "repo_delete",
		Description: "Delete a repository: its code, issues, pull requests, releases, wiki and everything else it holds, for good. Without confirm nothing is deleted, and the answer says what would go.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in repoDeleteIn) (*mcp.CallToolResult, repoDeleteOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, repoDeleteOut{}, err
		}
		now, err := r.repoGet(ctx, repo)
		if err != nil {
			return nil, repoDeleteOut{}, err
		}
		out := repoDeleteOut{Repo: repo.String(), WouldGo: []string{
			fmt.Sprintf("the repository %s, %d KB of git", repo, now.Size),
			fmt.Sprintf("%s and %s still open, with every closed one and its comments", several(int(now.OpenIssuesCount), "issue"), several(int(now.OpenPrCounter), "pull request")),
			several(int(now.ReleaseCounter), "release") + " with their files",
		}}
		if now.HasWikiContents {
			out.WouldGo = append(out.WouldGo, "its wiki")
		}
		if now.ForksCount > 0 {
			out.WouldGo = append(out.WouldGo, fmt.Sprintf("the link from its %s back to it: they stay, as repositories of their own", several(int(now.ForksCount), "fork")))
		}
		if !in.Confirm {
			out.Note = "nothing was deleted: call again with confirm to delete it"

			return nil, out, nil
		}
		if _, err := r.fj.RepoDelete(ctx, repo.Owner, repo.Name); err != nil {
			return nil, out, fmt.Errorf("%s was not deleted: %w", repo, refusal(err))
		}
		if _, err := r.fj.RepoGet(ctx, repo.Owner, repo.Name); err == nil {
			return nil, out, fmt.Errorf("%s was answered as deleted, and is still there", repo)
		}
		out.Deleted, out.WouldGo = true, nil

		return nil, out, nil
	})

	type repoTransferIn struct {
		repoArg
		confirmArg

		To    string  `json:"to"              jsonschema:"the user or organization to give it to"`
		Teams []int64 `json:"teams,omitempty" jsonschema:"for an organization, the teams to give it to there, by their numbers"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "repo_transfer",
		Description: "Give a repository to another user or organization. Given to a user, it waits for them to accept (repo_transfer_accept) unless the token's user is an administrator; given to an organization the token's user can make repositories in, it moves at once. Its address changes and the old one redirects. Without confirm nothing is done, and the answer says what would be.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in repoTransferIn) (*mcp.CallToolResult, repoChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, repoChangeOut{}, err
		}
		to, err := required(in.To, "to", "the user or organization to give it to")
		if err != nil {
			return nil, repoChangeOut{}, err
		}
		out := repoChangeOut{Changes: []string{}, DryRun: !in.Confirm}
		if !in.Confirm {
			out.Changes = append(out.Changes, fmt.Sprintf("would give %s to %s", repo, to))
			out.Note = "nothing was done: call again with confirm to give it away"

			return nil, out, nil
		}
		if _, err := r.fj.RepoTransfer(ctx, repo.Owner, repo.Name, forgejo.TransferRepoOption{NewOwner: to, TeamIds: in.Teams}); err != nil {
			return nil, out, fmt.Errorf("%s was not given to %s: %w", repo, to, refusal(err))
		}
		moved := repoRef{Owner: to, Name: repo.Name}
		if got, err := r.repoGet(ctx, moved); err == nil {
			d := repoDetailOf(got)
			out.Repo = &d
			out.Changes = append(out.Changes, fmt.Sprintf("gave %s to %s, where it is now %s", repo, to, moved))

			return nil, out, nil
		}
		out.Changes = append(out.Changes, fmt.Sprintf("offered %s to %s", repo, to))
		r.readBack(ctx, repo, &out)
		if out.Repo != nil && out.Repo.TransferTo != "" {
			out.Note = to + " has to accept it, with repo_transfer_accept as that user, or it can be taken back with repo_transfer_reject"
		}

		return nil, out, nil
	})

	type transferAnswerIn struct {
		repoArg
		dryRunArg
	}
	for _, t := range []struct {
		name, desc, did string
		call            func(ctx context.Context, repo repoRef) error
	}{
		{"repo_transfer_accept", "Accept a repository being given to the token's user, or to an organization it administers: it moves to them, and its old address redirects.", "accepted", func(ctx context.Context, repo repoRef) error {
			_, err := r.fj.AcceptRepoTransfer(ctx, repo.Owner, repo.Name)

			return err
		}},
		{"repo_transfer_reject", "Turn down a repository being given to the token's user, or take back one it offered: it stays where it is.", "turned down", func(ctx context.Context, repo repoRef) error {
			_, err := r.fj.RejectRepoTransfer(ctx, repo.Owner, repo.Name)

			return err
		}},
	} {
		add(r, writeTool, &mcp.Tool{Name: t.name, Description: t.desc}, func(ctx context.Context, _ *mcp.CallToolRequest, in transferAnswerIn) (*mcp.CallToolResult, repoChangeOut, error) {
			repo, err := r.repoOf(ctx, in.repoArg)
			if err != nil {
				return nil, repoChangeOut{}, err
			}
			now, err := r.repoGet(ctx, repo)
			if err != nil {
				return nil, repoChangeOut{}, err
			}
			out := repoChangeOut{Changes: []string{}, DryRun: in.DryRun}
			if now.RepoTransfer == nil || now.RepoTransfer.Recipient == nil {
				return nil, out, fmt.Errorf("%s is not being given to anyone: there is no transfer to answer", repo)
			}
			to := now.RepoTransfer.Recipient.Login
			if in.DryRun {
				out.Changes = append(out.Changes, fmt.Sprintf("would have %s %s for %s", t.did, repo, to))

				return nil, out, nil
			}
			if err := t.call(ctx, repo); err != nil {
				return nil, out, fmt.Errorf("the transfer of %s to %s was not answered: %w", repo, to, refusal(err))
			}
			out.Changes = append(out.Changes, fmt.Sprintf("%s %s for %s", t.did, repo, to))
			where := repo
			if t.name == "repo_transfer_accept" {
				where.Owner = to
			}
			r.readBack(ctx, where, &out)

			return nil, out, nil
		})
	}

	type repoTopicsIn struct {
		repoArg
		dryRunArg

		Topics *[]string `json:"topics,omitempty"        jsonschema:"every topic it is to have, in place of the ones it has; an empty list takes them all away"`
		Add    []string  `json:"add_topics,omitempty"    jsonschema:"topics to give it, beside the ones it has"`
		Remove []string  `json:"remove_topics,omitempty" jsonschema:"topics to take from it"`
	}
	type repoTopicsOut struct {
		Topics  []string `json:"topics"            jsonschema:"the topics it has now, read back"`
		Changes []string `json:"changes"`
		DryRun  bool     `json:"dry_run,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "repo_topics_set",
		Description: "Set a repository's topics, the words it can be found by (repo_search with topic): all of them at once, or some added and some taken away. A topic is lower case letters, digits and dashes, at most 35 characters. They are read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in repoTopicsIn) (*mcp.CallToolResult, repoTopicsOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, repoTopicsOut{}, err
		}
		if in.Topics == nil && len(in.Add) == 0 && len(in.Remove) == 0 {
			return nil, repoTopicsOut{}, errors.New("nothing to change was given: topics, add_topics or remove_topics")
		}
		now, err := r.topicsOf(ctx, repo)
		if err != nil {
			return nil, repoTopicsOut{}, err
		}
		c := &changes{dryRun: in.DryRun}
		out := repoTopicsOut{Topics: now, DryRun: in.DryRun}
		if in.Topics != nil {
			if c.listed("its topics", now, *in.Topics) && !in.DryRun {
				if _, err := r.fj.RepoUpdateTopics(ctx, repo.Owner, repo.Name, forgejo.RepoTopicOptions{Topics: *in.Topics}); err != nil {
					return nil, out, fmt.Errorf("the topics of %s were not set: %w", repo, refusal(err))
				}
			}
		}
		for _, topic := range in.Add {
			if containsFold(now, topic) {
				continue
			}
			c.line("add the topic %s", topic)
			if !in.DryRun {
				if _, err := r.fj.RepoAddTopic(ctx, repo.Owner, repo.Name, topic); err != nil {
					return nil, out, fmt.Errorf("the topic %s was not added to %s: %w", topic, repo, refusal(err))
				}
			}
		}
		for _, topic := range in.Remove {
			if !containsFold(now, topic) {
				continue
			}
			c.line("take away the topic %s", topic)
			if !in.DryRun {
				if _, err := r.fj.RepoDeleteTopic(ctx, repo.Owner, repo.Name, topic); err != nil {
					return nil, out, fmt.Errorf("the topic %s was not taken from %s: %w", topic, repo, refusal(err))
				}
			}
		}
		out.Changes = c.list()
		if !in.DryRun && c.any() {
			if out.Topics, err = r.topicsOf(ctx, repo); err != nil {
				return nil, out, err
			}
		}

		return nil, out, nil
	})

	type repoAvatarIn struct {
		repoArg
		dryRunArg

		From string `json:"from" jsonschema:"the picture to use, a file on the machine this server runs on, by its full path: PNG, JPEG, GIF or WebP"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "repo_avatar_set",
		Description: "Give a repository a picture, from a file on the machine this server runs on, in place of the one it has.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in repoAvatarIn) (*mcp.CallToolResult, repoChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, repoChangeOut{}, err
		}
		image, err := readLocalFile(in.From, avatarMost)
		if err != nil {
			return nil, repoChangeOut{}, err
		}
		out := repoChangeOut{Changes: []string{}, DryRun: in.DryRun}
		if in.DryRun {
			out.Changes = append(out.Changes, fmt.Sprintf("would give %s the picture %s, %d bytes", repo, in.From, len(image)))

			return nil, out, nil
		}
		if _, err := r.fj.RepoUpdateAvatar(ctx, repo.Owner, repo.Name, forgejo.UpdateRepoAvatarOption{Image: base64.StdEncoding.EncodeToString(image)}); err != nil {
			return nil, out, fmt.Errorf("%s was not given the picture: %w", repo, refusal(err))
		}
		out.Changes = append(out.Changes, fmt.Sprintf("gave %s the picture %s", repo, in.From))

		return nil, out, nil
	})

	type repoAvatarDeleteIn struct {
		repoArg
		confirmArg
	}
	add(r, deleteTool, &mcp.Tool{
		Name:        "repo_avatar_delete",
		Description: "Take a repository's picture away; it is shown with none. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in repoAvatarDeleteIn) (*mcp.CallToolResult, repoChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, repoChangeOut{}, err
		}
		out := repoChangeOut{Changes: []string{}, DryRun: !in.Confirm}
		if !in.Confirm {
			out.Changes = append(out.Changes, "would take away the picture of "+repo.String())
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.RepoDeleteAvatar(ctx, repo.Owner, repo.Name); err != nil {
			return nil, out, fmt.Errorf("the picture of %s was not taken away: %w", repo, refusal(err))
		}
		out.Changes = append(out.Changes, "took away the picture of "+repo.String())

		return nil, out, nil
	})
}

// topicsOf is every topic a repository has.
func (r *registry) topicsOf(ctx context.Context, repo repoRef) ([]string, error) {
	got, err := r.fj.RepoListTopics(ctx, repo.Owner, repo.Name, forgejo.RepoListTopicsOptions{Limit: new(forgejoPage)})
	if err != nil {
		return nil, fmt.Errorf("the topics of %s could not be read: %w", repo, refusal(err))
	}
	if got.Answer == nil || got.Answer.Topics == nil {
		return []string{}, nil
	}

	return got.Answer.Topics, nil
}

// containsFold reports whether a list holds a text, whatever its case.
func containsFold(list []string, text string) bool {
	for _, have := range list {
		if strings.EqualFold(have, strings.TrimSpace(text)) {
			return true
		}
	}

	return false
}

// deref is the value behind a pointer, or the zero value when there is none.
func deref[T any](p *T) T {
	if p == nil {
		var zero T

		return zero
	}

	return *p
}
