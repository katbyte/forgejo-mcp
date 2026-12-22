package tools

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/pandorest/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// repoArg names one repository: owner/name, as Forgejo shows it, or its number.
type repoArg struct {
	Repo any `json:"repo" jsonschema:"the repository: owner/name, as repo_list gives it, or its number"`
}

// repoRef is a repository a call is about, as Forgejo's paths name it.
type repoRef struct {
	Owner, Name string
}

func (r repoRef) String() string { return r.Owner + "/" + r.Name }

// repoOf is the repository an argument names: owner/name as it came, or the one a number is, which Forgejo is asked for.
func (r *registry) repoOf(ctx context.Context, in repoArg) (repoRef, error) {
	given, err := named(in.Repo, "repo")
	if err != nil {
		return repoRef{}, err
	}
	if given == "" {
		return repoRef{}, errors.New("repo is required: owner/name, as repo_list gives it, or its number")
	}
	if id, err := strconv.ParseInt(given, 10, 64); err == nil {
		got, err := r.fj.RepoGetByID(ctx, id)
		if err != nil {
			return repoRef{}, fmt.Errorf("no repository numbered %d could be read: %w", id, refusal(err))
		}

		return repoRef{Owner: got.Answer.Owner.Login, Name: got.Answer.Name}, nil
	}
	owner, name, ok := strings.Cut(strings.Trim(given, "/"), "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return repoRef{}, fmt.Errorf("repo is %q: it is owner/name, as repo_list gives it, or the repository's number", given)
	}

	return repoRef{Owner: owner, Name: strings.TrimSuffix(name, ".git")}, nil
}

// repoRow is one repository in a list.
type repoRow struct {
	Repo          string   `json:"repo"                     jsonschema:"owner/name, which every repository tool takes"`
	ID            int64    `json:"id"`
	Description   string   `json:"description,omitempty"`
	Private       bool     `json:"private"`
	Fork          bool     `json:"fork,omitempty"           jsonschema:"a fork of another repository"`
	Mirror        bool     `json:"mirror,omitempty"         jsonschema:"a pull mirror, which Forgejo keeps up to date from somewhere else and which nobody pushes to"`
	Archived      bool     `json:"archived,omitempty"       jsonschema:"archived: read-only, kept for reference"`
	Template      bool     `json:"template,omitempty"       jsonschema:"a template that new repositories can be made from"`
	Empty         bool     `json:"empty,omitempty"          jsonschema:"has no commits yet"`
	DefaultBranch string   `json:"default_branch,omitempty"`
	Language      string   `json:"language,omitempty"       jsonschema:"the language most of its code is in"`
	Topics        []string `json:"topics,omitempty"`
	Stars         int64    `json:"stars,omitempty"`
	Forks         int64    `json:"forks,omitempty"`
	OpenIssues    int64    `json:"open_issues,omitempty"`
	OpenPulls     int64    `json:"open_pulls,omitempty"`
	SizeKB        int64    `json:"size_kb,omitempty"        jsonschema:"how much it takes on disk, in kilobytes"`
	Updated       string   `json:"updated,omitempty"        jsonschema:"when it last changed"`
}

// when is a time as an answer gives it: RFC 3339, or nothing for a time that was never set, which Forgejo sends as the start of 1970.
func when(t forgejo.Time) string {
	if t.IsZero() || t.Unix() == 0 {
		return ""
	}

	return t.Format(time.RFC3339)
}

func repoRowOf(r *forgejo.Repository) repoRow {
	return repoRow{
		Repo: r.FullName, ID: r.Id, Description: r.Description, Private: r.Private, Fork: r.Fork, Mirror: r.Mirror, Archived: r.Archived, Template: r.Template, Empty: r.Empty,
		DefaultBranch: r.DefaultBranch, Language: r.Language, Topics: r.Topics, Stars: r.StarsCount, Forks: r.ForksCount, OpenIssues: r.OpenIssuesCount, OpenPulls: r.OpenPrCounter,
		SizeKB: r.Size, Updated: when(r.UpdatedAt),
	}
}

func repoRowsOf(all []forgejo.Repository) []repoRow {
	rows := make([]repoRow, 0, len(all))
	for i := range all {
		rows = append(rows, repoRowOf(&all[i]))
	}

	return rows
}

// repoListOut is what every list of repositories answers.
type repoListOut struct {
	Repos []repoRow `json:"repos"`
	pageOut
}

// repoDetail is one repository in full: what it is, what it has switched on, and how its pull requests are merged.
type repoDetail struct {
	repoRow

	Owner       string `json:"owner"`
	Parent      string `json:"parent,omitempty"       jsonschema:"for a fork, the repository it was forked from"`
	Website     string `json:"website,omitempty"`
	HTMLURL     string `json:"html_url"`
	CloneURL    string `json:"clone_url"`
	SSHURL      string `json:"ssh_url,omitempty"`
	OriginalURL string `json:"original_url,omitempty" jsonschema:"for a migrated repository or a mirror, where it came from"`
	ObjectHash  string `json:"object_format"          jsonschema:"the hash its git objects are named by: sha1 or sha256"`
	Created     string `json:"created"`
	ArchivedAt  string `json:"archived_at,omitempty"`
	Internal    bool   `json:"internal,omitempty"     jsonschema:"seen only by the members of its organization"`
	Releases    int64  `json:"releases,omitempty"`
	Watchers    int64  `json:"watchers,omitempty"`
	// what the token's user may do here
	CanRead  bool `json:"can_read"  jsonschema:"the token's user can read it"`
	CanWrite bool `json:"can_write" jsonschema:"the token's user can push to it"`
	CanAdmin bool `json:"can_admin" jsonschema:"the token's user can change its settings and delete it"`
	// what it has switched on
	Units []string `json:"units" jsonschema:"what it has switched on: issues, pulls, wiki, releases, packages, projects, actions"`
	// how pull requests are merged
	MergeStyles         []string `json:"merge_styles"                   jsonschema:"the ways a pull request may be merged: merge, rebase, rebase-merge, squash, fast-forward-only"`
	DefaultMergeStyle   string   `json:"default_merge_style,omitempty"`
	DefaultUpdateStyle  string   `json:"default_update_style,omitempty" jsonschema:"how a pull request's branch is brought up to date with its base: merge or rebase"`
	DeleteBranchOnMerge bool     `json:"delete_branch_after_merge"      jsonschema:"a pull request's branch is deleted when it is merged, unless the merge says otherwise"`
	MaintainerEdit      bool     `json:"maintainer_edit"                jsonschema:"maintainers may push to a pull request's branch, unless its author says otherwise"`
	IgnoreWhitespace    bool     `json:"ignore_whitespace_conflicts"`
	// the issue tracker and wiki
	TimeTracking     bool   `json:"time_tracking,omitempty"          jsonschema:"time can be tracked on its issues"`
	ContributorsTime bool   `json:"only_contributors_time,omitempty" jsonschema:"only contributors may track time"`
	Dependencies     bool   `json:"dependencies,omitempty"           jsonschema:"issues may wait on one another"`
	ExternalTracker  string `json:"external_tracker,omitempty"       jsonschema:"the address of the issue tracker outside Forgejo that its issues link to, when it uses one"`
	ExternalWiki     string `json:"external_wiki,omitempty"          jsonschema:"the address of the wiki outside Forgejo it uses, when it uses one"`
	WikiBranch       string `json:"wiki_branch,omitempty"`
	WikiEveryone     bool   `json:"wiki_editable_by_all,omitempty"   jsonschema:"anyone signed in may edit its wiki"`
	HasWikiPages     bool   `json:"has_wiki_pages,omitempty"`
	// a mirror's schedule
	MirrorInterval string `json:"mirror_interval,omitempty" jsonschema:"how often a pull mirror is brought up to date, as 8h0m0s"`
	MirrorUpdated  string `json:"mirror_updated,omitempty"  jsonschema:"when a pull mirror was last brought up to date"`
	// a transfer waiting to be accepted
	TransferTo string `json:"transfer_to,omitempty" jsonschema:"the user or organization it is being given to, waiting for them to accept"`
}

func repoDetailOf(r *forgejo.Repository) repoDetail {
	d := repoDetail{
		repoRow: repoRowOf(r), Website: r.Website, HTMLURL: r.HtmlUrl, CloneURL: r.CloneUrl, SSHURL: r.SshUrl, OriginalURL: r.OriginalUrl, ObjectHash: r.ObjectFormatName,
		Created: when(r.CreatedAt), ArchivedAt: when(r.ArchivedAt), Internal: r.Internal, Releases: r.ReleaseCounter, Watchers: r.WatchersCount,
		DefaultMergeStyle: r.DefaultMergeStyle, DefaultUpdateStyle: r.DefaultUpdateStyle, DeleteBranchOnMerge: r.DefaultDeleteBranchAfterMerge, MaintainerEdit: r.DefaultAllowMaintainerEdit,
		IgnoreWhitespace: r.IgnoreWhitespaceConflicts, WikiBranch: r.WikiBranch, WikiEveryone: r.GloballyEditableWiki, HasWikiPages: r.HasWikiContents,
		MirrorInterval: r.MirrorInterval, MirrorUpdated: when(r.MirrorUpdated), Units: []string{}, MergeStyles: []string{},
	}
	if r.Owner != nil {
		d.Owner = r.Owner.Login
	}
	if r.Parent != nil {
		d.Parent = r.Parent.FullName
	}
	if r.Permissions != nil {
		d.CanRead, d.CanWrite, d.CanAdmin = r.Permissions.Pull, r.Permissions.Push, r.Permissions.Admin
	}
	for _, u := range []struct {
		on   bool
		name string
	}{{r.HasIssues, "issues"}, {r.HasPullRequests, "pulls"}, {r.HasWiki, "wiki"}, {r.HasReleases, "releases"}, {r.HasPackages, "packages"}, {r.HasProjects, "projects"}, {r.HasActions, "actions"}} {
		if u.on {
			d.Units = append(d.Units, u.name)
		}
	}
	for _, s := range []struct {
		on   bool
		name string
	}{{r.AllowMergeCommits, "merge"}, {r.AllowRebase, "rebase"}, {r.AllowRebaseExplicit, "rebase-merge"}, {r.AllowSquashMerge, "squash"}, {r.AllowFastForwardOnlyMerge, "fast-forward-only"}} {
		if s.on {
			d.MergeStyles = append(d.MergeStyles, s.name)
		}
	}
	if r.InternalTracker != nil {
		d.TimeTracking = r.InternalTracker.EnableTimeTracker != nil && *r.InternalTracker.EnableTimeTracker
		d.ContributorsTime = r.InternalTracker.AllowOnlyContributorsToTrackTime != nil && *r.InternalTracker.AllowOnlyContributorsToTrackTime
		d.Dependencies = r.InternalTracker.EnableIssueDependencies != nil && *r.InternalTracker.EnableIssueDependencies
	}
	if r.ExternalTracker != nil {
		d.ExternalTracker = r.ExternalTracker.ExternalTrackerUrl
	}
	if r.ExternalWiki != nil {
		d.ExternalWiki = r.ExternalWiki.ExternalWikiUrl
	}
	if r.RepoTransfer != nil && r.RepoTransfer.Recipient != nil {
		d.TransferTo = r.RepoTransfer.Recipient.Login
	}

	return d
}

// repoGet reads one repository whole.
func (r *registry) repoGet(ctx context.Context, repo repoRef) (*forgejo.Repository, error) {
	got, err := r.fj.RepoGet(ctx, repo.Owner, repo.Name)
	if client.IsNotFound(err) {
		// Forgejo answers the same for a private repository the token's user cannot see
		return nil, fmt.Errorf("there is no repository %s, or the token's user cannot see it", repo)
	}
	if err != nil {
		return nil, fmt.Errorf("the repository %s could not be read: %w", repo, refusal(err))
	}

	return got.Answer, nil
}

// isOrg reports whether an owner is an organization rather than a user, which Forgejo lists and makes repositories for by different calls.
func (r *registry) isOrg(ctx context.Context, owner string) (bool, error) {
	_, err := r.fj.OrgGet(ctx, owner)
	switch {
	case err == nil:
		return true, nil
	case client.IsNotFound(err):
		return false, nil
	default:
		return false, fmt.Errorf("whether %s is an organization could not be told: %w", owner, refusal(err))
	}
}

//nolint:gocyclo,maintidx // a dozen tools registered in one function, each a handler of its own: the count is theirs added up
func registerRepoTools(r *registry) {
	type repoListIn struct {
		Owner string `json:"owner,omitempty" jsonschema:"the user or organization whose repositories to list; left out, the token's user's own, and those it can reach as a collaborator or a member"`
		pageArg
	}
	add(r, readTool, &mcp.Tool{
		Name:        "repo_list",
		Description: "List repositories: a user's or an organization's, or with no owner the ones the token's user owns or can reach as a collaborator or a member of an organization. Private ones are listed only where the token's user can see them. repo_search finds repositories across the whole server by name, topic and kind.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in repoListIn) (*mcp.CallToolResult, repoListOut, error) {
		owner := strings.TrimSpace(in.Owner)
		var fetch readWindow[forgejo.Repository]
		switch owner {
		case "":
			fetch = func(ctx context.Context, offset, limit int) ([]forgejo.Repository, int, error) {
				got, err := r.fj.UserCurrentListReposWindow(ctx, offset, limit)

				return got.Items, got.Total, err
			}
		default:
			org, err := r.isOrg(ctx, owner)
			if err != nil {
				return nil, repoListOut{}, err
			}
			fetch = func(ctx context.Context, offset, limit int) ([]forgejo.Repository, int, error) {
				if org {
					got, err := r.fj.OrgListReposWindow(ctx, owner, offset, limit)

					return got.Items, got.Total, err
				}
				got, err := r.fj.UserListReposWindow(ctx, owner, offset, limit)

				return got.Items, got.Total, err
			}
		}
		rows, page, err := windowOf(ctx, in.pageArg, fetch)
		if err != nil {
			return nil, repoListOut{}, fmt.Errorf("the repositories could not be listed: %w", refusal(err))
		}

		return nil, repoListOut{Repos: repoRowsOf(rows), pageOut: page}, nil
	})

	type repoSearchIn struct {
		Query         string `json:"query,omitempty"               jsonschema:"words to find in a repository's name, and in its description with include_description, or a topic with topic"`
		Topic         bool   `json:"topic,omitempty"               jsonschema:"find query as one of a repository's topics rather than in its name"`
		Description   bool   `json:"include_description,omitempty" jsonschema:"look for query in descriptions as well as names"`
		Owner         string `json:"owner,omitempty"               jsonschema:"only repositories this user or organization owns or contributes to"`
		OwnedOnly     bool   `json:"owned_only,omitempty"          jsonschema:"with owner, only those it owns"`
		StarredBy     string `json:"starred_by,omitempty"          jsonschema:"only repositories this user has starred"`
		Team          int64  `json:"team,omitempty"                jsonschema:"only repositories of this team, by its number"`
		PriorityOwner string `json:"priority_owner,omitempty"      jsonschema:"put this user's or organization's repositories first"`
		Private       *bool  `json:"private,omitempty"             jsonschema:"true for private repositories only, false for public ones only; left out, both"`
		WithPrivate   *bool  `json:"include_private,omitempty"     jsonschema:"include the private repositories the token's user can see; true unless given"`
		Template      *bool  `json:"template,omitempty"            jsonschema:"include templates; true unless given"`
		Archived      *bool  `json:"archived,omitempty"            jsonschema:"true for archived repositories only, false for the others only; left out, both"`
		Kind          string `json:"kind,omitempty"                jsonschema:"only one kind: fork, source (not a fork or a mirror), mirror, or collaborative (the token's user is a collaborator)"`
		Sort          string `json:"sort,omitempty"                jsonschema:"alpha (the default), created, updated, size, git_size, lfs_size, stars, forks or id"`
		Order         string `json:"order,omitempty"               jsonschema:"asc (the default) or desc"`
		pageArg
	}
	add(r, readTool, &mcp.Tool{
		Name:        "repo_search",
		Description: "Find repositories across the whole server: by words in the name or the description, by topic, by owner, by who starred them, by team, and by kind - private or public, archived, template, fork, mirror. Only what the token's user can see is found.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in repoSearchIn) (*mcp.CallToolResult, repoListOut, error) {
		opts := forgejo.RepoSearchOptions{Q: strings.TrimSpace(in.Query), Private: in.WithPrivate, IsPrivate: in.Private, Template: in.Template, Archived: in.Archived, Mode: in.Kind, Sort: in.Sort, Order: in.Order}
		if in.Topic {
			opts.Topic = new(true)
		}
		if in.Description {
			opts.IncludeDesc = new(true)
		}
		if in.Team > 0 {
			opts.TeamId = &in.Team
		}
		for _, who := range []struct {
			name string
			into **int64
		}{{in.Owner, &opts.Uid}, {in.StarredBy, &opts.StarredBy}, {in.PriorityOwner, &opts.PriorityOwnerId}} {
			if strings.TrimSpace(who.name) == "" {
				continue
			}
			id, err := r.userID(ctx, who.name)
			if err != nil {
				return nil, repoListOut{}, err
			}
			*who.into = &id
		}
		if in.OwnedOnly {
			if opts.Uid == nil {
				return nil, repoListOut{}, errors.New("owned_only needs owner beside it: whose repositories they are")
			}
			opts.Exclusive = new(true)
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.Repository, int, error) {
			got, err := r.fj.RepoSearchWindow(ctx, offset, limit, opts)
			return got.Items, got.Total, err
		})
		if err != nil {
			return nil, repoListOut{}, fmt.Errorf("the search could not be made: %w", refusal(err))
		}

		return nil, repoListOut{Repos: repoRowsOf(rows), pageOut: page}, nil
	})

	add(r, readTool, &mcp.Tool{
		Name:        "repo_get",
		Description: "Read one repository in full: what it is, where it came from, what the token's user may do there, what it has switched on (issues, pull requests, wiki, releases, packages, actions), how its pull requests are merged, its issue tracker's settings and a mirror's schedule.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in repoArg) (*mcp.CallToolResult, repoDetail, error) {
		repo, err := r.repoOf(ctx, in)
		if err != nil {
			return nil, repoDetail{}, err
		}
		got, err := r.repoGet(ctx, repo)
		if err != nil {
			return nil, repoDetail{}, err
		}

		return nil, repoDetailOf(got), nil
	})
}

// userID is the number of a user or an organization, which a search takes where it does not take a name. A number is taken as it is.
func (r *registry) userID(ctx context.Context, who string) (int64, error) {
	who = strings.TrimSpace(who)
	if id, err := strconv.ParseInt(who, 10, 64); err == nil {
		return id, nil
	}
	got, err := r.fj.UserGet(ctx, who)
	if err != nil {
		return 0, fmt.Errorf("no user or organization named %s could be read: %w", who, refusal(err))
	}

	return got.Answer.Id, nil
}
