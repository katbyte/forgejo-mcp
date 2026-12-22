package tools

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/pandorest/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// userDetail is one user in full, as far as the token may see.
type userDetail struct {
	userRow

	Email       string `json:"email,omitempty"       jsonschema:"shown when the user shows it, or to an administrator"`
	Description string `json:"description,omitempty"`
	Website     string `json:"website,omitempty"`
	Location    string `json:"location,omitempty"`
	Pronouns    string `json:"pronouns,omitempty"`
	Followers   int64  `json:"followers"`
	Following   int64  `json:"following"`
	Stars       int64  `json:"stars"                 jsonschema:"how many repositories it has starred"`
	Created     string `json:"created"`
	LastLogin   string `json:"last_login,omitempty"  jsonschema:"shown to an administrator"`
	URL         string `json:"url"`
}

func userDetailOf(u *forgejo.User) userDetail {
	return userDetail{
		userRow: userRowOf(u), Email: u.Email, Description: u.Description, Website: u.Website, Location: u.Location, Pronouns: u.Pronouns, Followers: u.FollowersCount,
		Following: u.FollowingCount, Stars: u.StarredReposCount, Created: when(u.Created), LastLogin: when(u.LastLogin), URL: u.HtmlUrl,
	}
}

// userGet reads one user, and says plainly when there is none by that name.
func (r *registry) userGet(ctx context.Context, name string) (*forgejo.User, error) {
	user, err := required(name, "user", "the user's name")
	if err != nil {
		return nil, err
	}
	got, err := r.fj.UserGet(ctx, user)
	switch {
	case client.IsNotFound(err):
		return nil, fmt.Errorf("there is no user %s, or the token's user cannot see them", user)
	case err != nil:
		return nil, fmt.Errorf("the user %s could not be read: %w", user, refusal(err))
	}

	return got.Answer, nil
}

// heatmapDay is how much a user did on one day.
type heatmapDay struct {
	Day           string `json:"day"`
	Contributions int64  `json:"contributions"`
}

//nolint:gocyclo,maintidx // seven tools registered in one function, each a handler of its own: the count is theirs added up
func registerUserTools(r *registry) {
	add(r, readTool, &mcp.Tool{
		Name:        "user_get",
		Description: "Read a user, or an organization's own user: their names, what they show of themselves, and how many follow them. Left out, the token's own user.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		User string `json:"user,omitempty" jsonschema:"the user; left out, the token's own"`
	},
	) (*mcp.CallToolResult, userDetail, error) {
		if strings.TrimSpace(in.User) == "" {
			me, err := r.whoami(ctx)
			if err != nil {
				return nil, userDetail{}, err
			}

			return nil, userDetailOf(me), nil
		}
		got, err := r.userGet(ctx, in.User)
		if err != nil {
			return nil, userDetail{}, err
		}

		return nil, userDetailOf(got), nil
	})

	type usersOut struct {
		Users []userRow `json:"users"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "user_search",
		Description: "Find users whose name, full name or shown email has given words in it.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		Query string `json:"query"          jsonschema:"what to look for"`
		Sort  string `json:"sort,omitempty" jsonschema:"newest, oldest, alphabetically, reversealphabetically, recentupdate or leastupdate"`
		pageArg
	},
	) (*mcp.CallToolResult, usersOut, error) {
		query, err := required(in.Query, "query", "what to look for")
		if err != nil {
			return nil, usersOut{}, err
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.User, int, error) {
			got, gerr := r.fj.UserSearchWindow(ctx, offset, limit, forgejo.UserSearchOptions{Q: query, Sort: strings.TrimSpace(in.Sort)})
			return got.Items, got.Total, gerr
		})
		if err != nil {
			return nil, usersOut{}, fmt.Errorf("users could not be searched: %w", refusal(err))
		}

		return nil, usersOut{Users: userRowsOf(rows), pageOut: page}, nil
	})

	add(r, readTool, &mcp.Tool{
		Name:        "user_activity",
		Description: "List what a user has done, newest first, or what happened in the repositories they follow: pushes, issues, pull requests, releases and the like.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		User   string `json:"user"`
		Theirs bool   `json:"theirs,omitempty" jsonschema:"only what they did themselves, not what others did where they follow"`
		Date   string `json:"date,omitempty"   jsonschema:"only what happened on this day, as 2026-01-31"`
		pageArg
	},
	) (*mcp.CallToolResult, activityListOut, error) {
		user, err := required(in.User, "user", "the user")
		if err != nil {
			return nil, activityListOut{}, err
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.Activity, int, error) {
			got, gerr := r.fj.UserListActivityFeedsWindow(ctx, user, offset, limit, forgejo.UserListActivityFeedsOptions{OnlyPerformedBy: new(in.Theirs), Date: strings.TrimSpace(in.Date)})

			return got.Items, got.Total, gerr
		})
		switch {
		case client.IsNotFound(err):
			return nil, activityListOut{}, fmt.Errorf("there is no user %s", user)
		case err != nil:
			return nil, activityListOut{}, fmt.Errorf("the activity of %s could not be listed: %w", user, refusal(err))
		}

		return nil, activityListOut{Activity: activityRowsOf(rows), pageOut: page}, nil
	})

	type heatmapOut struct {
		User  string       `json:"user"`
		Days  []heatmapDay `json:"days"  jsonschema:"each day they did something, oldest first"`
		Total int64        `json:"total" jsonschema:"all they did in the year"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "user_heatmap",
		Description: "Count what a user did each day over the last year, as their profile's grid of squares shows it. Days they did nothing are left out.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		User string `json:"user"`
	},
	) (*mcp.CallToolResult, heatmapOut, error) {
		user, err := required(in.User, "user", "the user")
		if err != nil {
			return nil, heatmapOut{}, err
		}
		got, err := r.fj.UserGetHeatmapData(ctx, user)
		switch {
		case client.IsNotFound(err):
			return nil, heatmapOut{}, fmt.Errorf("there is no user %s", user)
		case err != nil:
			return nil, heatmapOut{}, fmt.Errorf("the activity of %s could not be counted: %w", user, refusal(err))
		}
		// Forgejo counts in quarter hours; they are added up into days
		out := heatmapOut{User: user, Days: []heatmapDay{}}
		at := map[string]int{}
		for _, h := range got.Answer {
			day := time.Unix(h.Timestamp, 0).UTC().Format(time.DateOnly)
			if i, seen := at[day]; seen {
				out.Days[i].Contributions += h.Contributions
			} else {
				at[day] = len(out.Days)
				out.Days = append(out.Days, heatmapDay{Day: day, Contributions: h.Contributions})
			}
			out.Total += h.Contributions
		}

		return nil, out, nil
	})

	type followsOut struct {
		Users []userRow `json:"users"`
		pageOut

		Follows *bool `json:"follows,omitempty" jsonschema:"with target, whether the user follows them"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "user_follows",
		Description: "List who follows a user, or with following, who they follow; with target, whether they follow that one user. Left out, the token's own user.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		User      string `json:"user,omitempty"      jsonschema:"the user; left out, the token's own"`
		Following bool   `json:"following,omitempty" jsonschema:"who they follow, in place of who follows them"`
		Target    string `json:"target,omitempty"    jsonschema:"only whether they follow this user"`
		pageArg
	},
	) (*mcp.CallToolResult, followsOut, error) {
		user, target := strings.TrimSpace(in.User), strings.TrimSpace(in.Target)
		if target != "" {
			var err error
			if user == "" {
				_, err = r.fj.UserCurrentCheckFollowing(ctx, target)
			} else {
				_, err = r.fj.UserCheckFollowing(ctx, user, target)
			}
			if err != nil && !client.IsNotFound(err) {
				return nil, followsOut{}, fmt.Errorf("whether %s is followed could not be read: %w", target, refusal(err))
			}

			return nil, followsOut{Users: []userRow{}, Follows: new(err == nil)}, nil
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.User, int, error) {
			switch {
			case user == "" && in.Following:
				got, err := r.fj.UserCurrentListFollowingWindow(ctx, offset, limit)

				return got.Items, got.Total, err
			case user == "":
				got, err := r.fj.UserCurrentListFollowersWindow(ctx, offset, limit)

				return got.Items, got.Total, err
			case in.Following:
				got, err := r.fj.UserListFollowingWindow(ctx, user, offset, limit)

				return got.Items, got.Total, err
			}
			got, err := r.fj.UserListFollowersWindow(ctx, user, offset, limit)

			return got.Items, got.Total, err
		})
		switch {
		case client.IsNotFound(err) && user != "":
			return nil, followsOut{}, fmt.Errorf("there is no user %s", user)
		case err != nil:
			return nil, followsOut{}, fmt.Errorf("the follows could not be listed: %w", refusal(err))
		}

		return nil, followsOut{Users: userRowsOf(rows), pageOut: page}, nil
	})

	type relationOut struct {
		User    string   `json:"user"`
		Changes []string `json:"changes"`
		DryRun  bool     `json:"dry_run,omitempty"`
		Note    string   `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "user_follow",
		Description: "Follow a user as the token's user, so what they do shows in its feed; or with following false, stop.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		dryRunArg

		User      string `json:"user"`
		Following *bool  `json:"following,omitempty" jsonschema:"true (the default) follows them, false stops"`
	},
	) (*mcp.CallToolResult, relationOut, error) {
		got, err := r.userGet(ctx, in.User)
		if err != nil {
			return nil, relationOut{}, err
		}
		user := got.Login
		_, err = r.fj.UserCurrentCheckFollowing(ctx, user)
		follows := err == nil
		want := in.Following == nil || *in.Following
		out := relationOut{User: user, DryRun: in.DryRun}
		c := &changes{dryRun: in.DryRun}
		if !c.choice(follows, &want, "follow "+user, "stop following "+user) {
			out.Changes, out.Note = c.list(), "nothing to do: it is that way already"

			return nil, out, nil
		}
		out.Changes = c.list()
		if in.DryRun {
			return nil, out, nil
		}
		if want {
			_, err = r.fj.UserCurrentPutFollow(ctx, user)
		} else {
			_, err = r.fj.UserCurrentDeleteFollow(ctx, user)
		}
		if err != nil {
			return nil, relationOut{User: user, Changes: []string{}}, fmt.Errorf("%s was not changed: %w", user, refusal(err))
		}

		return nil, out, nil
	})

	type blocksOut struct {
		Blocked []blockedRow `json:"blocked"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "user_blocks",
		Description: "List the users the token's user has blocked: they cannot follow it, or open issues and pull requests, comment, or star and watch in its repositories.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		pageArg
	},
	) (*mcp.CallToolResult, blocksOut, error) {
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.BlockedUser, int, error) {
			got, err := r.fj.UserListBlockedUsersWindow(ctx, offset, limit)

			return got.Items, got.Total, err
		})
		if err != nil {
			return nil, blocksOut{}, fmt.Errorf("the blocked users could not be listed: %w", refusal(err))
		}

		return nil, blocksOut{Blocked: r.blockedRowsOf(ctx, rows), pageOut: page}, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "user_block",
		Description: "Block a user as the token's user, so they cannot follow it, or open issues and pull requests, comment, or star and watch in its repositories; or with blocked false, unblock them.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		dryRunArg

		User    string `json:"user"`
		Blocked *bool  `json:"blocked,omitempty" jsonschema:"true (the default) blocks them, false unblocks them"`
	},
	) (*mcp.CallToolResult, relationOut, error) {
		got, err := r.userGet(ctx, in.User)
		if err != nil {
			return nil, relationOut{}, err
		}
		user := got.Login
		blocks, err := everyRow(5000, r.fj.UserListBlockedUsersEach(ctx))
		if err != nil {
			return nil, relationOut{}, fmt.Errorf("the blocked users could not be listed: %w", refusal(err))
		}
		blocked := false
		for _, b := range blocks {
			if b.BlockId == got.Id {
				blocked = true
			}
		}
		want := in.Blocked == nil || *in.Blocked
		out := relationOut{User: user, DryRun: in.DryRun}
		c := &changes{dryRun: in.DryRun}
		if !c.choice(blocked, &want, "block "+user, "unblock "+user) {
			out.Changes, out.Note = c.list(), "nothing to do: it is that way already"

			return nil, out, nil
		}
		out.Changes = c.list()
		if in.DryRun {
			return nil, out, nil
		}
		if want {
			_, err = r.fj.UserBlockUser(ctx, user)
		} else {
			_, err = r.fj.UserUnblockUser(ctx, user)
		}
		if err != nil {
			return nil, relationOut{User: user, Changes: []string{}}, fmt.Errorf("%s was not changed: %w", user, refusal(err))
		}

		return nil, out, nil
	})
}
