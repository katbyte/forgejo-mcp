package tools

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/pandorest/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// activityRow is one thing that happened, as a feed lists it.
type activityRow struct {
	When    string `json:"when"`
	Who     string `json:"who,omitempty"     jsonschema:"the user who did it"`
	What    string `json:"what"              jsonschema:"what was done, as Forgejo names it: create_repo, commit_repo, create_issue, merge_pull_request, push_tag, comment_issue and others"`
	Repo    string `json:"repo,omitempty"`
	Ref     string `json:"ref,omitempty"     jsonschema:"the branch or tag it was done on"`
	Content string `json:"content,omitempty" jsonschema:"what it carries, as Forgejo keeps it: an issue's number and title, a push's commits"`
	Comment int64  `json:"comment,omitempty" jsonschema:"the comment it is about, by its number"`
	Private bool   `json:"private,omitempty" jsonschema:"seen only by those who can see the repository"`
}

func activityRowsOf(all []forgejo.Activity) []activityRow {
	rows := make([]activityRow, 0, len(all))
	for _, a := range all {
		row := activityRow{When: when(a.Created), What: a.OpType, Ref: a.RefName, Content: a.Content, Comment: a.CommentId, Private: a.IsPrivate}
		if a.ActUser != nil {
			row.Who = a.ActUser.Login
		}
		if a.Repo != nil {
			row.Repo = a.Repo.FullName
		}
		rows = append(rows, row)
	}

	return rows
}

// activityListOut is what every feed answers.
type activityListOut struct {
	Activity []activityRow `json:"activity"`
	pageOut
}

// mineOrUser is a list that is the token's user's own unless another user is named: what it starred, what it watches.
type mineOrUser struct {
	User string `json:"user,omitempty" jsonschema:"the user whose list it is; left out, the token's user"`
	pageArg
}

//nolint:gocyclo,maintidx // a dozen tools registered in one function, each a handler of its own: the count is theirs added up
func registerRepoMoreTools(r *registry) {
	add(r, readTool, &mcp.Tool{
		Name:        "repo_forks",
		Description: "List a repository's forks: the copies of it others have made, each of which can send it pull requests.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		pageArg
	},
	) (*mcp.CallToolResult, repoListOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, repoListOut{}, err
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.Repository, int, error) {
			got, gerr := r.fj.ListForksWindow(ctx, repo.Owner, repo.Name, offset, limit)

			return got.Items, got.Total, gerr
		})
		if err != nil {
			return nil, repoListOut{}, fmt.Errorf("the forks of %s could not be listed: %w", repo, refusal(err))
		}

		return nil, repoListOut{Repos: repoRowsOf(rows), pageOut: page}, nil
	})

	type languageRow struct {
		Language string  `json:"language"`
		Bytes    int64   `json:"bytes"`
		Share    float64 `json:"share"    jsonschema:"its part of all the code, in percent"`
	}
	type languagesOut struct {
		Languages []languageRow `json:"languages" jsonschema:"most first"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "repo_languages",
		Description: "Say what languages a repository's code is in, by how much of it each makes up, as Forgejo counts it on the default branch.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in repoArg) (*mcp.CallToolResult, languagesOut, error) {
		repo, err := r.repoOf(ctx, in)
		if err != nil {
			return nil, languagesOut{}, err
		}
		got, err := r.fj.RepoGetLanguages(ctx, repo.Owner, repo.Name)
		if err != nil {
			return nil, languagesOut{}, fmt.Errorf("the languages of %s could not be read: %w", repo, refusal(err))
		}
		var total int64
		for _, n := range got.Answer {
			total += n
		}
		out := languagesOut{Languages: []languageRow{}}
		for lang, n := range got.Answer {
			out.Languages = append(out.Languages, languageRow{Language: lang, Bytes: n, Share: float64(n*1000/max(total, 1)) / 10})
		}
		slices.SortFunc(out.Languages, func(a, b languageRow) int {
			return cmp.Or(cmp.Compare(b.Bytes, a.Bytes), strings.Compare(a.Language, b.Language))
		})

		return nil, out, nil
	})

	add(r, readTool, &mcp.Tool{
		Name:        "repo_activity",
		Description: "List what has happened in a repository, newest first: pushes, branches and tags made and deleted, issues and pull requests opened, closed, merged and commented on, releases published.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		Date string `json:"date,omitempty" jsonschema:"only what happened on this day, as 2026-01-31"`
		pageArg
	},
	) (*mcp.CallToolResult, activityListOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, activityListOut{}, err
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.Activity, int, error) {
			got, gerr := r.fj.RepoListActivityFeedsWindow(ctx, repo.Owner, repo.Name, offset, limit, forgejo.RepoListActivityFeedsOptions{Date: strings.TrimSpace(in.Date)})

			return got.Items, got.Total, gerr
		})
		if err != nil {
			return nil, activityListOut{}, fmt.Errorf("what happened in %s could not be listed: %w", repo, refusal(err))
		}

		return nil, activityListOut{Activity: activityRowsOf(rows), pageOut: page}, nil
	})

	type topicRow struct {
		Topic string `json:"topic"`
		Repos int64  `json:"repos" jsonschema:"how many repositories have it"`
	}
	type topicsOut struct {
		Topics []topicRow `json:"topics"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "topic_search",
		Description: "Find the topics repositories on this server have, by a word in them, with how many repositories have each. repo_search with topic finds the repositories.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		Query string `json:"query" jsonschema:"a word the topics have in them"`
		pageArg
	},
	) (*mcp.CallToolResult, topicsOut, error) {
		query, err := required(in.Query, "query", "a word the topics have in them")
		if err != nil {
			return nil, topicsOut{}, err
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.TopicResponse, int, error) {
			got, gerr := r.fj.TopicSearchWindow(ctx, offset, limit, forgejo.TopicSearchOptions{Q: query})
			return got.Items, got.Total, gerr
		})
		if err != nil {
			return nil, topicsOut{}, fmt.Errorf("the topics could not be searched: %w", refusal(err))
		}
		out := topicsOut{Topics: make([]topicRow, 0, len(rows)), pageOut: page}
		for _, t := range rows {
			out.Topics = append(out.Topics, topicRow{Topic: t.TopicName, Repos: t.RepoCount})
		}

		return nil, out, nil
	})

	for _, t := range []struct {
		name, desc, what string
		list             func(ctx context.Context, repo repoRef, offset, limit int) ([]forgejo.User, int, error)
	}{
		{"repo_stargazers", "List the users who have starred a repository.", "who starred", func(ctx context.Context, repo repoRef, offset, limit int) ([]forgejo.User, int, error) {
			got, err := r.fj.RepoListStargazersWindow(ctx, repo.Owner, repo.Name, offset, limit)

			return got.Items, got.Total, err
		}},
		{"repo_watchers", "List the users who watch a repository: they are told of everything that happens in it.", "who watches", func(ctx context.Context, repo repoRef, offset, limit int) ([]forgejo.User, int, error) {
			got, err := r.fj.RepoListSubscribersWindow(ctx, repo.Owner, repo.Name, offset, limit)

			return got.Items, got.Total, err
		}},
	} {
		add(r, readTool, &mcp.Tool{Name: t.name, Description: t.desc}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
			repoArg
			pageArg
		},
		) (*mcp.CallToolResult, userListOut, error) {
			repo, err := r.repoOf(ctx, in.repoArg)
			if err != nil {
				return nil, userListOut{}, err
			}
			rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.User, int, error) {
				return t.list(ctx, repo, offset, limit)
			})
			if err != nil {
				return nil, userListOut{}, fmt.Errorf("%s %s could not be listed: %w", t.what, repo, refusal(err))
			}

			return nil, userListOut{Users: userRowsOf(rows), pageOut: page}, nil
		})
	}

	for _, t := range []struct {
		name, desc, what string
		mine             func(ctx context.Context, offset, limit int) ([]forgejo.Repository, int, error)
		theirs           func(ctx context.Context, user string, offset, limit int) ([]forgejo.Repository, int, error)
	}{
		{
			"repo_starred", "List the repositories a user has starred: the token's user's own, or another's.", "starred",
			func(ctx context.Context, offset, limit int) ([]forgejo.Repository, int, error) {
				got, err := r.fj.UserCurrentListStarredWindow(ctx, offset, limit)

				return got.Items, got.Total, err
			},
			func(ctx context.Context, user string, offset, limit int) ([]forgejo.Repository, int, error) {
				got, err := r.fj.UserListStarredWindow(ctx, user, offset, limit)

				return got.Items, got.Total, err
			},
		},
		{
			"repo_watched", "List the repositories a user watches, and so is told of everything that happens in: the token's user's own, or another's.", "watched",
			func(ctx context.Context, offset, limit int) ([]forgejo.Repository, int, error) {
				got, err := r.fj.UserCurrentListSubscriptionsWindow(ctx, offset, limit)

				return got.Items, got.Total, err
			},
			func(ctx context.Context, user string, offset, limit int) ([]forgejo.Repository, int, error) {
				got, err := r.fj.UserListSubscriptionsWindow(ctx, user, offset, limit)

				return got.Items, got.Total, err
			},
		},
	} {
		add(r, readTool, &mcp.Tool{Name: t.name, Description: t.desc}, func(ctx context.Context, _ *mcp.CallToolRequest, in mineOrUser) (*mcp.CallToolResult, repoListOut, error) {
			user := strings.TrimSpace(in.User)
			rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.Repository, int, error) {
				if user == "" {
					return t.mine(ctx, offset, limit)
				}

				return t.theirs(ctx, user, offset, limit)
			})
			if err != nil {
				return nil, repoListOut{}, fmt.Errorf("the repositories %s could not be listed: %w", t.what, refusal(err))
			}

			return nil, repoListOut{Repos: repoRowsOf(rows), pageOut: page}, nil
		})
	}

	type repoMarkIn struct {
		repoArg
		dryRunArg

		On *bool `json:"on,omitempty" jsonschema:"true to start, false to stop; left out, only say whether the token's user does"`
	}
	type repoMarkOut struct {
		Repo    string   `json:"repo"`
		On      bool     `json:"on"                jsonschema:"whether the token's user does now, read back"`
		Changes []string `json:"changes"`
		DryRun  bool     `json:"dry_run,omitempty"`
	}
	for _, t := range []struct {
		name, desc, start, stop string
		is                      func(ctx context.Context, repo repoRef) (bool, error)
		set                     func(ctx context.Context, repo repoRef, on bool) error
	}{
		{
			"repo_star", "Star a repository as the token's user, or take the star away, or with neither say whether it is starred. Stars are how a user keeps a list of repositories (repo_starred) and how others see what is liked.", "star", "unstar",
			func(ctx context.Context, repo repoRef) (bool, error) {
				// the repository is known to be there, so not found is not starred
				_, err := r.fj.UserCurrentCheckStarring(ctx, repo.Owner, repo.Name)
				if client.IsNotFound(err) {
					return false, nil
				}

				return err == nil, err
			},
			func(ctx context.Context, repo repoRef, on bool) error {
				if on {
					_, err := r.fj.UserCurrentPutStar(ctx, repo.Owner, repo.Name)

					return err
				}
				_, err := r.fj.UserCurrentDeleteStar(ctx, repo.Owner, repo.Name)

				return err
			},
		},
		{
			"repo_watch", "Watch a repository as the token's user, to be told of everything that happens in it, or stop watching it, or with neither say whether it is watched.", "watch", "stop watching",
			func(ctx context.Context, repo repoRef) (bool, error) {
				// the repository is known to be there, so not found is not watched
				got, err := r.fj.UserCurrentCheckSubscription(ctx, repo.Owner, repo.Name)
				if client.IsNotFound(err) {
					return false, nil
				}
				if err != nil {
					return false, err
				}

				return got.Answer != nil && got.Answer.Subscribed, nil
			},
			func(ctx context.Context, repo repoRef, on bool) error {
				if on {
					_, err := r.fj.UserCurrentPutSubscription(ctx, repo.Owner, repo.Name)

					return err
				}
				_, err := r.fj.UserCurrentDeleteSubscription(ctx, repo.Owner, repo.Name)

				return err
			},
		},
	} {
		add(r, writeTool, &mcp.Tool{Name: t.name, Description: t.desc}, func(ctx context.Context, _ *mcp.CallToolRequest, in repoMarkIn) (*mcp.CallToolResult, repoMarkOut, error) {
			repo, err := r.repoOf(ctx, in.repoArg)
			if err != nil {
				return nil, repoMarkOut{}, err
			}
			if _, err := r.repoGet(ctx, repo); err != nil {
				return nil, repoMarkOut{}, err
			}
			now, err := t.is(ctx, repo)
			if err != nil {
				return nil, repoMarkOut{}, fmt.Errorf("whether %s is marked could not be read: %w", repo, refusal(err))
			}
			c := &changes{dryRun: in.DryRun}
			out := repoMarkOut{Repo: repo.String(), On: now, DryRun: in.DryRun}
			if !c.choice(now, in.On, t.start+" it", t.stop+" it") || in.DryRun {
				out.Changes = c.list()

				return nil, out, nil
			}
			if err := t.set(ctx, repo, *in.On); err != nil {
				return nil, out, fmt.Errorf("%s was not changed: %w", repo, refusal(err))
			}
			out.Changes = c.list()
			if out.On, err = t.is(ctx, repo); err != nil {
				return nil, out, fmt.Errorf("it was done, and could not be read back: %w", refusal(err))
			}

			return nil, out, nil
		})
	}

	type editorConfigOut struct {
		Path     string            `json:"path"`
		Settings map[string]string `json:"settings" jsonschema:"each .editorconfig setting that applies to it, by name: indent_style, indent_size, end_of_line, charset and the rest; empty when none do"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "repo_editorconfig",
		Description: "Say how a file in a repository is to be written, by the repository's .editorconfig: its indentation, line endings, character set and the rest, as they apply to that path.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		Path string `json:"path"          jsonschema:"the file's path in the repository: cmd/main.go"`
		Ref  string `json:"ref,omitempty" jsonschema:"the branch, tag or commit to read the .editorconfig of; the default branch unless given"`
	},
	) (*mcp.CallToolResult, editorConfigOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, editorConfigOut{}, err
		}
		path, err := required(strings.TrimPrefix(in.Path, "/"), "path", "the file's path in the repository")
		if err != nil {
			return nil, editorConfigOut{}, err
		}
		out := editorConfigOut{Path: path, Settings: map[string]string{}}
		got, err := r.fj.RepoGetEditorConfig(ctx, repo.Owner, repo.Name, path, forgejo.RepoGetEditorConfigOptions{Ref: strings.TrimSpace(in.Ref)})
		switch {
		case client.IsNotFound(err) && slices.ContainsFunc(client.Messages(err), func(m string) bool { return strings.Contains(m, "rel_path: .editorconfig") }):
			// Forgejo answers a repository with no .editorconfig as not found, naming the file it looked for
			return nil, out, nil
		case err != nil:
			return nil, out, fmt.Errorf("the .editorconfig of %s could not be read: %w", repo, refusal(err))
		}
		if got.Answer != nil {
			out.Settings = got.Answer
		}

		return nil, out, nil
	})

	type permissionOut struct {
		Repo       string `json:"repo"`
		User       string `json:"user"`
		Permission string `json:"permission" jsonschema:"what the user may do there as a whole: none, read, write, admin or owner. A team that gives parts one by one can give more in some of them, such as pushing code, than this says: the team says what it gives in each"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "repo_permission",
		Description: "Say what a user may do in a repository, from all it is given there: as its owner, a collaborator or a member of a team. The token's user needs to be able to push to it to ask about another.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		User string `json:"user,omitempty" jsonschema:"the user to ask about; left out, the token's user"`
	},
	) (*mcp.CallToolResult, permissionOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, permissionOut{}, err
		}
		user := strings.TrimSpace(in.User)
		if user == "" {
			me, gerr := r.whoami(ctx)
			if gerr != nil {
				return nil, permissionOut{}, gerr
			}
			user = me.Login
		}
		got, err := r.fj.RepoGetRepoPermissions(ctx, repo.Owner, repo.Name, user)
		if err != nil {
			return nil, permissionOut{}, fmt.Errorf("what %s may do in %s could not be read: %w", user, repo, refusal(err))
		}

		return nil, permissionOut{Repo: repo.String(), User: user, Permission: got.Answer.Permission}, nil
	})

	type archiveOut struct {
		Saved string `json:"saved" jsonschema:"where it was written"`
		Bytes int64  `json:"bytes"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "repo_archive",
		Description: "Download a repository's files at a branch, tag or commit as one archive - zip, tar.gz or a git bundle, which holds its history too - and write it on the machine this server runs on. A file already there is not written over.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		Ref    string `json:"ref,omitempty"    jsonschema:"the branch, tag or commit; the default branch unless given"`
		Format string `json:"format,omitempty" jsonschema:"zip (the default), tar.gz or bundle"`
		To     string `json:"to"               jsonschema:"where to write it: a full path, or a folder to write it in under the name Forgejo gives it"`
	},
	) (*mcp.CallToolResult, archiveOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, archiveOut{}, err
		}
		format := cmp.Or(strings.TrimPrefix(strings.TrimSpace(in.Format), "."), "zip")
		if !slices.Contains([]string{"zip", "tar.gz", "bundle"}, format) {
			return nil, archiveOut{}, fmt.Errorf("format is %q: it is zip, tar.gz or bundle", format)
		}
		ref := strings.TrimSpace(in.Ref)
		if ref == "" {
			now, gerr := r.repoGet(ctx, repo)
			if gerr != nil {
				return nil, archiveOut{}, gerr
			}
			ref = now.DefaultBranch
		}
		if err := canSaveTo(in.To); err != nil {
			return nil, archiveOut{}, err
		}
		got, err := r.fj.RepoGetArchive(ctx, repo.Owner, repo.Name, ref+"."+format)
		if err != nil {
			return nil, archiveOut{}, fmt.Errorf("%s could not be downloaded at %s: %w", repo, ref, refusal(err))
		}
		body, _ := got.Reader()
		defer func() { _ = body.Close() }()
		to, err := saveTo(in.To, cmp.Or(got.Filename(), repo.Name+"-"+strings.ReplaceAll(ref, "/", "-")+"."+format))
		if err != nil {
			return nil, archiveOut{}, err
		}
		size, err := savedHere(to, body)
		if err != nil {
			return nil, archiveOut{}, err
		}

		return nil, archiveOut{Saved: to, Bytes: size}, nil
	})
}
