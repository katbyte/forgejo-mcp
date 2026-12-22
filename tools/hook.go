package tools

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/pandorest/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// hookEvents is each event a hook can be set off by, as Forgejo takes it, and the events it stands for as Forgejo then reports them: issues and
// pull_request take in everything that happens to one.
var hookEvents = map[string][]string{
	"create": {"create"}, "delete": {"delete"}, "fork": {"fork"}, "push": {"push"}, "wiki": {"wiki"}, "repository": {"repository"}, "release": {"release"},
	"package": {"package"}, "issues": {"issues", "issue_assign", "issue_label", "issue_milestone", "issue_comment"}, "issue_assign": {"issue_assign"},
	"issue_label": {"issue_label"}, "issue_milestone": {"issue_milestone"}, "issue_comment": {"issue_comment"},
	"pull_request": {
		"pull_request", "pull_request_assign", "pull_request_label", "pull_request_milestone", "pull_request_comment", "pull_request_review_approved",
		"pull_request_review_rejected", "pull_request_review_comment", "pull_request_sync", "pull_request_review_request",
	},
	"pull_request_assign": {"pull_request_assign"}, "pull_request_label": {"pull_request_label"}, "pull_request_milestone": {"pull_request_milestone"},
	"pull_request_comment": {"pull_request_comment"}, "pull_request_review": {"pull_request_review_approved", "pull_request_review_rejected"},
	"pull_request_sync": {"pull_request_sync"}, "pull_request_review_request": {"pull_request_review_request"},
	"action_run_failure": {"action_run_failure"}, "action_run_recover": {"action_run_recover"}, "action_run_success": {"action_run_success"},
}

// hookEventsOf is the events given, checked, and the events Forgejo will report for them, sorted. Forgejo drops a name it does not know without a word.
func hookEventsOf(given []string) (send, reported []string, err error) {
	for _, e := range given {
		e = strings.ToLower(strings.TrimSpace(e))
		stands, ok := hookEvents[e]
		if !ok {
			return nil, nil, fmt.Errorf("no hook is set off by %q: it is one of %s", e, strings.Join(slices.Sorted(maps.Keys(hookEvents)), ", "))
		}
		send = append(send, e)
		reported = append(reported, stands...)
	}
	slices.Sort(reported)

	return send, slices.Compact(reported), nil
}

// hookSecretInURL is the kinds of hook whose address holds the key to post to it, so only its host is shown.
var hookSecretInURL = map[string]bool{"discord": true, "slack": true, "telegram": true, "msteams": true, "dingtalk": true, "feishu": true, "wechatwork": true}

// hookURL is where a hook posts, without the parts that can hold its key.
func hookURL(kind, raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "(not shown: not an address)"
	}
	shown := u.Scheme + "://" + u.Host
	if hookSecretInURL[kind] {
		return shown + "/…"
	}
	shown += u.Path
	if u.RawQuery != "" {
		shown += "?…"
	}

	return shown
}

// hookRow is one webhook.
type hookRow struct {
	ID            int64    `json:"id"`
	Type          string   `json:"type"`
	URL           string   `json:"url"                     jsonschema:"where it posts, without the parts that can hold a key"`
	Events        []string `json:"events"`
	Branches      string   `json:"branches,omitempty"      jsonschema:"only pushes to branches matching this pattern set it off"`
	ContentType   string   `json:"content_type,omitempty"`
	Active        bool     `json:"active"`
	Authorization bool     `json:"authorization,omitempty" jsonschema:"it sends an Authorization header, which is not shown"`
	Settings      any      `json:"settings,omitempty"      jsonschema:"what its kind of hook also takes, as a chat channel"`
	Updated       string   `json:"updated,omitempty"`
}

func hookRowOf(h *forgejo.Hook) hookRow {
	events := slices.Clone(h.Events)
	slices.Sort(events)

	return hookRow{
		ID: h.Id, Type: h.Type, URL: hookURL(h.Type, h.Url), Events: events, Branches: h.BranchFilter, ContentType: h.ContentType,
		Active: h.Active, Authorization: h.AuthorizationHeader != "", Settings: h.Metadata, Updated: when(h.UpdatedAt),
	}
}

// hookPlace is where a webhook is kept: a repository, an organization, the token's own user, or the whole instance.
type hookPlace struct {
	Repo     any    `json:"repo,omitempty"     jsonschema:"a repository's hooks, as owner/name or its number"`
	Org      string `json:"org,omitempty"      jsonschema:"or an organization's, set off by any of its repositories"`
	Mine     bool   `json:"mine,omitempty"     jsonschema:"or the token's own user's, set off by any repository it owns"`
	Instance bool   `json:"instance,omitempty" jsonschema:"or the instance's, for administrators: listed are the system hooks every repository sets off; made is a default hook, which each repository made afterwards gets a copy of"`
}

// hooks is one place's webhooks, reached by the calls that place takes.
type hooks struct {
	what   string
	list   func(ctx context.Context, offset, limit int) ([]forgejo.Hook, int, error)
	get    func(ctx context.Context, id int64) (*forgejo.Hook, error)
	create func(ctx context.Context, body forgejo.CreateHookOption) (*forgejo.Hook, error)
	edit   func(ctx context.Context, id int64, body forgejo.EditHookOption) (*forgejo.Hook, error)
	delete func(ctx context.Context, id int64) error
	repo   *repoRef
}

//nolint:gocyclo // one place in four, each reached by its own five calls
func (r *registry) hooksAt(ctx context.Context, in hookPlace) (*hooks, error) {
	org := strings.TrimSpace(in.Org)
	given := 0
	for _, set := range []bool{in.Repo != nil, org != "", in.Mine, in.Instance} {
		if set {
			given++
		}
	}
	if given != 1 {
		return nil, errors.New("give one of repo, org, mine or instance: where the hooks are kept")
	}
	switch {
	case in.Repo != nil:
		repo, err := r.repoOf(ctx, repoArg{Repo: in.Repo})
		if err != nil {
			return nil, err
		}

		return &hooks{
			what: "the hooks of " + repo.String(), repo: &repo,
			list: func(ctx context.Context, offset, limit int) ([]forgejo.Hook, int, error) {
				got, err := r.fj.RepoListHooksWindow(ctx, repo.Owner, repo.Name, offset, limit)

				return got.Items, got.Total, err
			},
			get: func(ctx context.Context, id int64) (*forgejo.Hook, error) {
				got, err := r.fj.RepoGetHook(ctx, repo.Owner, repo.Name, id)

				return got.Answer, err
			},
			create: func(ctx context.Context, body forgejo.CreateHookOption) (*forgejo.Hook, error) {
				got, err := r.fj.RepoCreateHook(ctx, repo.Owner, repo.Name, body)

				return got.Answer, err
			},
			edit: func(ctx context.Context, id int64, body forgejo.EditHookOption) (*forgejo.Hook, error) {
				got, err := r.fj.RepoEditHook(ctx, repo.Owner, repo.Name, id, body)

				return got.Answer, err
			},
			delete: func(ctx context.Context, id int64) error {
				_, err := r.fj.RepoDeleteHook(ctx, repo.Owner, repo.Name, id)

				return err
			},
		}, nil
	case org != "":
		return &hooks{
			what: "the hooks of " + org,
			list: func(ctx context.Context, offset, limit int) ([]forgejo.Hook, int, error) {
				got, err := r.fj.OrgListHooksWindow(ctx, org, offset, limit)

				return got.Items, got.Total, err
			},
			get: func(ctx context.Context, id int64) (*forgejo.Hook, error) {
				got, err := r.fj.OrgGetHook(ctx, org, id)

				return got.Answer, err
			},
			create: func(ctx context.Context, body forgejo.CreateHookOption) (*forgejo.Hook, error) {
				got, err := r.fj.OrgCreateHook(ctx, org, body)

				return got.Answer, err
			},
			edit: func(ctx context.Context, id int64, body forgejo.EditHookOption) (*forgejo.Hook, error) {
				got, err := r.fj.OrgEditHook(ctx, org, id, body)

				return got.Answer, err
			},
			delete: func(ctx context.Context, id int64) error {
				_, err := r.fj.OrgDeleteHook(ctx, org, id)

				return err
			},
		}, nil
	case in.Mine:
		return &hooks{
			what: "your own hooks",
			list: func(ctx context.Context, offset, limit int) ([]forgejo.Hook, int, error) {
				got, err := r.fj.UserListHooksWindow(ctx, offset, limit)

				return got.Items, got.Total, err
			},
			get: func(ctx context.Context, id int64) (*forgejo.Hook, error) {
				got, err := r.fj.UserGetHook(ctx, id)

				return got.Answer, err
			},
			create: func(ctx context.Context, body forgejo.CreateHookOption) (*forgejo.Hook, error) {
				got, err := r.fj.UserCreateHook(ctx, body)

				return got.Answer, err
			},
			edit: func(ctx context.Context, id int64, body forgejo.EditHookOption) (*forgejo.Hook, error) {
				got, err := r.fj.UserEditHook(ctx, id, body)

				return got.Answer, err
			},
			delete: func(ctx context.Context, id int64) error {
				_, err := r.fj.UserDeleteHook(ctx, id)

				return err
			},
		}, nil
	}

	return &hooks{
		what: "the instance's hooks",
		list: func(ctx context.Context, offset, limit int) ([]forgejo.Hook, int, error) {
			got, err := r.fj.AdminListHooksWindow(ctx, offset, limit)

			return got.Items, got.Total, err
		},
		get: func(ctx context.Context, id int64) (*forgejo.Hook, error) {
			got, err := r.fj.AdminGetHook(ctx, id)

			return got.Answer, err
		},
		create: func(ctx context.Context, body forgejo.CreateHookOption) (*forgejo.Hook, error) {
			got, err := r.fj.AdminCreateHook(ctx, body)

			return got.Answer, err
		},
		edit: func(ctx context.Context, id int64, body forgejo.EditHookOption) (*forgejo.Hook, error) {
			got, err := r.fj.AdminEditHook(ctx, id, body)

			return got.Answer, err
		},
		delete: func(ctx context.Context, id int64) error {
			_, err := r.fj.AdminDeleteHook(ctx, id)

			return err
		},
	}, nil
}

// one reads one hook of a place, and says plainly when there is none by that id.
func (h *hooks) one(ctx context.Context, id int64) (*forgejo.Hook, error) {
	if id <= 0 {
		return nil, errors.New("id is required: the hook, by its id as hook_list gives it")
	}
	got, err := h.get(ctx, id)
	switch {
	case client.IsNotFound(err):
		return nil, fmt.Errorf("there is no hook %d among %s: hook_list lists them", id, h.what)
	case err != nil:
		return nil, fmt.Errorf("hook %d could not be read: %w", id, refusal(err))
	}

	return got, nil
}

// hookSends is what a hook posts and how, given to make or change one.
type hookSends struct {
	Branches      *string           `json:"branches,omitempty"      jsonschema:"only pushes to branches matching this pattern set it off, as main or {main,release/*}"`
	ContentType   *string           `json:"content_type,omitempty"  jsonschema:"json (the default) or form"`
	Method        *string           `json:"method,omitempty"        jsonschema:"for a forgejo, gitea or gogs hook, post (the default) or get"`
	Secret        *string           `json:"secret,omitempty"        jsonschema:"a key the receiver checks each post's signature with; never shown back"`
	Authorization *string           `json:"authorization,omitempty" jsonschema:"the whole Authorization header to send, as Bearer and a token; never shown back"`
	Active        *bool             `json:"active,omitempty"        jsonschema:"whether it posts at all; true unless given"`
	Settings      map[string]string `json:"settings,omitempty"      jsonschema:"what its kind of hook also takes, as channel, username or icon_url for slack"`
}

// config is what of the hook's settings goes in its config, the rest of the hook being fields of its own.
func (s hookSends) config(address string) (map[string]string, error) {
	config := map[string]string{}
	for k, v := range s.Settings {
		if k == "url" || k == "content_type" || k == "secret" || k == "http_method" {
			return nil, fmt.Errorf("settings holds %s, which is given by a field of its own", k)
		}
		config[k] = v
	}
	if address != "" {
		u, err := url.Parse(address)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return nil, fmt.Errorf("url is %q: it is an http or https address", address)
		}
		config["url"] = address
	}
	if s.ContentType != nil {
		kind := strings.ToLower(strings.TrimSpace(*s.ContentType))
		if kind != "json" && kind != "form" {
			return nil, fmt.Errorf("content_type is %q: it is json or form", *s.ContentType)
		}
		config["content_type"] = kind
	}
	if s.Method != nil {
		method := strings.ToLower(strings.TrimSpace(*s.Method))
		if method != "post" && method != "get" {
			return nil, fmt.Errorf("method is %q: it is post or get", *s.Method)
		}
		config["http_method"] = method
	}
	if s.Secret != nil {
		config["secret"] = *s.Secret
	}

	return config, nil
}

//nolint:gocyclo,maintidx // five tools registered in one function, each a handler of its own: the count is theirs added up
func registerHookTools(r *registry) {
	type hookListOut struct {
		Hooks []hookRow `json:"hooks"`
		pageOut

		Note string `json:"note,omitempty"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "hook_list",
		Description: "List the webhooks of a repository, an organization, the token's own user or the instance: where each posts, what sets it off, and whether it is on; or with id, one of them. Keys and the parts of an address that can hold one are not shown.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		hookPlace

		ID int64 `json:"id,omitempty" jsonschema:"only this hook"`
		pageArg
	},
	) (*mcp.CallToolResult, hookListOut, error) {
		at, err := r.hooksAt(ctx, in.hookPlace)
		if err != nil {
			return nil, hookListOut{}, err
		}
		if in.ID > 0 {
			got, gerr := at.one(ctx, in.ID)
			if gerr != nil {
				return nil, hookListOut{}, gerr
			}

			return nil, hookListOut{Hooks: []hookRow{hookRowOf(got)}, Total: 1}, nil
		}
		rows, page, err := windowOf(ctx, in.pageArg, at.list)
		if err != nil {
			return nil, hookListOut{}, fmt.Errorf("%s could not be listed: %w", at.what, refusal(err))
		}
		out := hookListOut{Hooks: make([]hookRow, 0, len(rows)), pageOut: page}
		if in.Instance {
			out.Note = "only system hooks are listed; a default hook, as hook_create makes, is read by its id"
		}
		for i := range rows {
			out.Hooks = append(out.Hooks, hookRowOf(&rows[i]))
		}

		return nil, out, nil
	})

	type hookChangeOut struct {
		Hook    *hookRow `json:"hook,omitempty"    jsonschema:"the hook as Forgejo has it now"`
		Changes []string `json:"changes"`
		DryRun  bool     `json:"dry_run,omitempty"`
		Note    string   `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name: "hook_create",
		Description: "Make a webhook that posts to an address when something happens in a repository, an organization's repositories or the token's own user's; or, for the instance, " +
			"one each repository made afterwards gets a copy of. It is on, and set off by pushes, unless told otherwise.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		hookPlace
		hookSends
		dryRunArg

		Type   string   `json:"type,omitempty"   jsonschema:"what kind of receiver it posts to: forgejo (the default), gitea, gogs, slack, discord, msteams, telegram, dingtalk, feishu, wechatwork, packagist, matrix or sourcehut_builds"`
		URL    string   `json:"url"              jsonschema:"where it posts"`
		Events []string `json:"events,omitempty" jsonschema:"what sets it off: push (the default), create, delete, fork, issues, pull_request, release, wiki and the like; issues and pull_request take in all that happens to one"`
	},
	) (*mcp.CallToolResult, hookChangeOut, error) {
		at, err := r.hooksAt(ctx, in.hookPlace)
		if err != nil {
			return nil, hookChangeOut{}, err
		}
		address, err := required(in.URL, "url", "where the hook posts")
		if err != nil {
			return nil, hookChangeOut{}, err
		}
		kind := cmp.Or(strings.ToLower(strings.TrimSpace(in.Type)), "forgejo")
		in.ContentType = cmp.Or(in.ContentType, new("json"))
		config, err := in.config(address)
		if err != nil {
			return nil, hookChangeOut{}, err
		}
		events := in.Events
		if len(events) == 0 {
			events = []string{"push"}
		}
		send, reported, err := hookEventsOf(events)
		if err != nil {
			return nil, hookChangeOut{}, err
		}
		out := hookChangeOut{Changes: []string{}, DryRun: in.DryRun}
		said := fmt.Sprintf("make a %s hook posting to %s on %s", kind, hookURL(kind, address), strings.Join(send, ", "))
		if b := strings.TrimSpace(deref(in.Branches)); b != "" {
			said += ", for pushes to " + b
		}
		active := in.Active == nil || *in.Active
		if !active {
			said += ", turned off"
		}
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)

			return nil, out, nil
		}
		got, err := at.create(ctx, forgejo.CreateHookOption{
			Type: kind, Config: config, Events: send, BranchFilter: strings.TrimSpace(deref(in.Branches)), AuthorizationHeader: deref(in.Authorization), Active: new(active),
		})
		if err != nil {
			return nil, out, fmt.Errorf("the hook was not made: %w", refusal(err))
		}
		out.Changes = append(out.Changes, past(said))
		row := hookRowOf(got)
		out.Hook = &row
		if !slices.Equal(row.Events, reported) {
			out.Note = fmt.Sprintf("Forgejo keeps it for %s, not all that was asked", strings.Join(row.Events, ", "))
		}
		if in.Instance {
			out.Note = strings.TrimPrefix(out.Note+"; ", "; ") + fmt.Sprintf("it is a default hook: each repository made from now on gets a copy, those already there do not, and Forgejo leaves it out of the list, so it is read by its id, %d", row.ID)
		}

		return nil, out, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "hook_edit",
		Description: "Change a webhook: where it posts, what sets it off, its key or header, or turn it on or off. Only what is given changes. Forgejo keeps an Authorization header once set: it can be replaced, not taken away.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		hookPlace
		hookSends
		dryRunArg

		ID     int64    `json:"id"               jsonschema:"the hook, by its id"`
		URL    *string  `json:"url,omitempty"    jsonschema:"where it posts"`
		Events []string `json:"events,omitempty" jsonschema:"what sets it off, in place of what does now"`
	},
	) (*mcp.CallToolResult, hookChangeOut, error) {
		at, err := r.hooksAt(ctx, in.hookPlace)
		if err != nil {
			return nil, hookChangeOut{}, err
		}
		now, err := at.one(ctx, in.ID)
		if err != nil {
			return nil, hookChangeOut{}, err
		}
		was := hookRowOf(now)
		if in.Authorization != nil && strings.TrimSpace(*in.Authorization) == "" {
			return nil, hookChangeOut{Hook: &was}, errors.New("authorization is empty: Forgejo keeps the header once set, so it can be replaced but not taken away; a new hook without one is the way")
		}
		c := &changes{dryRun: in.DryRun}
		// what is given and differs goes in the config; the rest is left out so Forgejo keeps it
		sends := in.hookSends
		address := ""
		if in.URL != nil && strings.TrimSpace(*in.URL) != now.Url {
			address = strings.TrimSpace(*in.URL)
			c.line("point it at %s", hookURL(now.Type, address))
		}
		if sends.ContentType != nil && strings.EqualFold(strings.TrimSpace(*sends.ContentType), was.ContentType) {
			sends.ContentType = nil
		}
		c.text("the content type", was.ContentType, sends.ContentType)
		if sends.Method != nil {
			c.line("set the method to %s", strings.ToLower(strings.TrimSpace(*sends.Method)))
		}
		if sends.Secret != nil {
			c.line("replace the secret")
		}
		// Forgejo replaces a hook's own settings whole, so those not given go back as they are
		if len(sends.Settings) > 0 {
			kept := map[string]any{}
			if held, ok := now.Metadata.(map[string]any); ok {
				kept = held
			}
			merged := map[string]string{}
			for k, v := range kept {
				if text, ok := v.(string); ok {
					merged[k] = text
				}
			}
			for _, k := range slices.Sorted(maps.Keys(sends.Settings)) {
				if merged[k] != sends.Settings[k] {
					c.line("set %s to %q", k, sends.Settings[k])
				}
				merged[k] = sends.Settings[k]
			}
			sends.Settings = merged
		}
		config, err := sends.config(address)
		if err != nil {
			return nil, hookChangeOut{Hook: &was}, err
		}
		body := forgejo.EditHookOption{Config: config, BranchFilter: now.BranchFilter}
		if len(config) == 0 {
			body.Config = nil
		}
		if in.Events != nil {
			send, reported, gerr := hookEventsOf(in.Events)
			if gerr != nil {
				return nil, hookChangeOut{Hook: &was}, gerr
			}
			if len(send) == 0 {
				return nil, hookChangeOut{Hook: &was}, errors.New("events is empty: a hook is set off by something, or turned off with active false")
			}
			if !slices.Equal(reported, was.Events) {
				c.line("set it off on %s, which was %s", strings.Join(send, ", "), strings.Join(was.Events, ", "))
				body.Events = send
			}
		}
		// Forgejo empties the branch pattern of a hook it is not sent, so the one it has goes back unless another is given
		if c.text("the branch pattern", was.Branches, in.Branches) {
			body.BranchFilter = strings.TrimSpace(*in.Branches)
		}
		if in.Authorization != nil {
			c.line("replace the Authorization header")
			body.AuthorizationHeader = *in.Authorization
		}
		if c.choice(was.Active, in.Active, "turn it on", "turn it off") {
			body.Active = in.Active
		}
		out := hookChangeOut{Hook: &was, Changes: c.list(), DryRun: in.DryRun}
		if !c.any() {
			if in.URL == nil && in.Events == nil && !givenBeyond(in.hookSends) {
				return nil, out, errNothingToChange
			}
			out.Note = "nothing to do: it is that way already"

			return nil, out, nil
		}
		if in.DryRun {
			return nil, out, nil
		}
		got, err := at.edit(ctx, now.Id, body)
		if err != nil {
			return nil, hookChangeOut{Hook: &was, Changes: []string{}}, fmt.Errorf("hook %d was not changed: %w", now.Id, refusal(err))
		}
		row := hookRowOf(got)
		out.Hook = &row

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "hook_delete",
		Description: "Delete a webhook, so it posts no more. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		hookPlace
		confirmArg

		ID int64 `json:"id" jsonschema:"the hook, by its id"`
	},
	) (*mcp.CallToolResult, hookChangeOut, error) {
		at, err := r.hooksAt(ctx, in.hookPlace)
		if err != nil {
			return nil, hookChangeOut{}, err
		}
		now, err := at.one(ctx, in.ID)
		if err != nil {
			return nil, hookChangeOut{}, err
		}
		was := hookRowOf(now)
		out := hookChangeOut{Hook: &was, Changes: []string{}, DryRun: !in.Confirm}
		said := fmt.Sprintf("delete the %s hook posting to %s", was.Type, was.URL)
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if err := at.delete(ctx, now.Id); err != nil {
			return nil, out, fmt.Errorf("hook %d was not deleted: %w", now.Id, refusal(err))
		}
		out.Changes, out.Hook = append(out.Changes, past(said)), nil

		return nil, out, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "hook_test",
		Description: "Have a repository's webhook post a push as it would for a real one, to check the receiver gets it. The push is of a branch's or tag's newest commit, the default branch's unless given.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		dryRunArg

		ID  int64  `json:"id"            jsonschema:"the hook, by its id"`
		Ref string `json:"ref,omitempty" jsonschema:"the branch, tag or commit whose newest commit the push carries"`
	},
	) (*mcp.CallToolResult, hookChangeOut, error) {
		at, err := r.hooksAt(ctx, hookPlace{Repo: in.Repo})
		if err != nil {
			return nil, hookChangeOut{}, err
		}
		now, err := at.one(ctx, in.ID)
		if err != nil {
			return nil, hookChangeOut{}, err
		}
		was := hookRowOf(now)
		out := hookChangeOut{Hook: &was, Changes: []string{}, DryRun: in.DryRun}
		ref := strings.TrimSpace(in.Ref)
		said := fmt.Sprintf("send the %s hook a test push of %s, to %s", was.Type, cmp.Or(ref, "the default branch"), was.URL)
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)

			return nil, out, nil
		}
		_, err = r.fj.RepoTestHook(ctx, at.repo.Owner, at.repo.Name, now.Id, forgejo.RepoTestHookOptions{Ref: ref})
		switch {
		case client.IsNotFound(err) && ref != "":
			return nil, out, fmt.Errorf("%s has no branch, tag or commit %s", at.repo, ref)
		case err != nil:
			return nil, out, fmt.Errorf("hook %d was not tested: %w", now.Id, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))
		out.Note = "Forgejo sends it in the background: whether the receiver took it shows in the hook's recent deliveries on its settings page"

		return nil, out, nil
	})
}
