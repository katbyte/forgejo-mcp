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

// quotaSubjects is each kind of storage a quota rule can hold to a limit.
var quotaSubjects = []string{
	"size:all", "size:repos:all", "size:repos:public", "size:repos:private", "size:git:all", "size:git:lfs", "size:assets:all", "size:assets:attachments:all",
	"size:assets:attachments:issues", "size:assets:attachments:releases", "size:assets:artifacts", "size:assets:packages:all", "size:assets:wiki",
}

// quotaSubjectsOf is the subjects given, checked, trimmed and without repeats.
func quotaSubjectsOf(given []string) ([]string, error) {
	out := []string{}
	for _, s := range given {
		s = strings.ToLower(strings.TrimSpace(s))
		if !slices.Contains(quotaSubjects, s) {
			return nil, fmt.Errorf("%q is not a quota subject: it is one of %s", s, strings.Join(quotaSubjects, ", "))
		}
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("subjects is required: what the limit holds, such as size:all or size:git:lfs")
	}

	return out, nil
}

// quotaRuleRow is one quota rule: a limit on some kinds of storage.
type quotaRuleRow struct {
	Name     string   `json:"name"`
	Limit    int64    `json:"limit"    jsonschema:"the most bytes allowed; -1 for no limit, 0 for none at all"`
	Subjects []string `json:"subjects" jsonschema:"the kinds of storage it counts together"`
}

func quotaRuleRowOf(r *forgejo.QuotaRuleInfo) quotaRuleRow {
	return quotaRuleRow{Name: r.Name, Limit: r.Limit, Subjects: append([]string{}, r.Subjects...)}
}

// quotaGroupRow is one quota group: rules that hold together for the users in it.
type quotaGroupRow struct {
	Name  string         `json:"name"`
	Rules []quotaRuleRow `json:"rules"`
	Users []string       `json:"users,omitempty"`
}

func quotaGroupRowOf(g *forgejo.QuotaGroup) quotaGroupRow {
	row := quotaGroupRow{Name: g.Name, Rules: []quotaRuleRow{}}
	for i := range g.Rules {
		row.Rules = append(row.Rules, quotaRuleRowOf(&g.Rules[i]))
	}

	return row
}

// quotaUsed is how much storage a user or organization takes, in bytes, by kind.
type quotaUsed struct {
	ReposPublic        int64 `json:"repos_public"`
	ReposPrivate       int64 `json:"repos_private"`
	LFS                int64 `json:"lfs"`
	IssueAttachments   int64 `json:"attachments_on_issues"`
	ReleaseAttachments int64 `json:"attachments_on_releases"`
	Artifacts          int64 `json:"artifacts"`
	Packages           int64 `json:"packages"`
}

// quotaOut is a user's or organization's storage, and the quota groups that limit it.
type quotaOut struct {
	Of     string          `json:"of"`
	Used   quotaUsed       `json:"used"             jsonschema:"in bytes"`
	Groups []quotaGroupRow `json:"groups"           jsonschema:"the quota groups that limit it; none, and nothing is limited"`
	Within *bool           `json:"within,omitempty" jsonschema:"with subject, whether it is within its limits for that kind of storage"`
}

func quotaOutOf(of string, q *forgejo.QuotaInfo) quotaOut {
	out := quotaOut{Of: of, Groups: []quotaGroupRow{}}
	for i := range q.Groups {
		out.Groups = append(out.Groups, quotaGroupRowOf(&q.Groups[i]))
	}
	if q.Used == nil || q.Used.Size == nil {
		return out
	}
	size := q.Used.Size
	if size.Repos != nil {
		out.Used.ReposPublic, out.Used.ReposPrivate = size.Repos.Public, size.Repos.Private
	}
	if size.Git != nil {
		out.Used.LFS = size.Git.LFS
	}
	if a := size.Assets; a != nil {
		out.Used.Artifacts = a.Artifacts
		if a.Attachments != nil {
			out.Used.IssueAttachments, out.Used.ReleaseAttachments = a.Attachments.Issues, a.Attachments.Releases
		}
		if a.Packages != nil {
			out.Used.Packages = a.Packages.All
		}
	}

	return out
}

// quotaItemRow is one thing that counts towards a user's or organization's storage.
type quotaItemRow struct {
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	Type    string `json:"type,omitempty"    jsonschema:"for a package, its kind"`
	Version string `json:"version,omitempty" jsonschema:"for a package"`
	In      string `json:"in,omitempty"      jsonschema:"for an attachment, the issue or release it is on"`
	URL     string `json:"url,omitempty"`
}

// quotaList is a page of what counts towards an organization's storage when org is given, or the token's user's otherwise, as rows.
func quotaList[T any](org string, ofOrg, ofUser func(offset, limit int) ([]T, int, error), rowOf func(T) quotaItemRow) readWindow[quotaItemRow] {
	return func(_ context.Context, offset, limit int) ([]quotaItemRow, int, error) {
		fetch := ofUser
		if org != "" {
			fetch = ofOrg
		}
		got, total, err := fetch(offset, limit)
		rows := make([]quotaItemRow, 0, len(got))
		for _, item := range got {
			rows = append(rows, rowOf(item))
		}

		return rows, total, err
	}
}

// limitWords says a quota rule's limit: -1 is no limit, and 0 allows nothing.
func limitWords(limit int64) string {
	switch limit {
	case -1:
		return "no limit"
	case 0:
		return "nothing"
	}

	return fmt.Sprintf("%d bytes", limit)
}

// theRules names quota rules: the rule x, or the rules x, y.
func theRules(names []string) string {
	if len(names) == 1 {
		return "the rule " + names[0]
	}

	return "the rules " + strings.Join(names, ", ")
}

// quotaOff words Forgejo's answer when quotas are not switched on, which is that the page is not there.
func quotaOff(err error) error {
	if client.IsNotFound(err) {
		return errors.New("quotas are not switched on in this server's settings ([quota] ENABLED)")
	}

	return refusal(err)
}

//nolint:gocyclo,maintidx // nine tools registered in one function, each a handler of its own: the count is theirs added up
func registerQuotaTools(r *registry) {
	add(r, readTool, &mcp.Tool{
		Name:        "quota_get",
		Description: "Read how much storage the token's user, an organization, or as an administrator another user takes, by kind, and the quota limits that hold it; with subject, whether it is within them.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		Org     string `json:"org,omitempty"     jsonschema:"an organization the token's user is in"`
		User    string `json:"user,omitempty"    jsonschema:"another user, for an administrator"`
		Subject string `json:"subject,omitempty" jsonschema:"whether it is within its limits for this kind of storage, such as size:all or size:git:lfs"`
	},
	) (*mcp.CallToolResult, quotaOut, error) {
		org, user := strings.TrimSpace(in.Org), strings.TrimSpace(in.User)
		if org != "" && user != "" {
			return nil, quotaOut{}, errors.New("give org or user, not both")
		}
		var subject string
		if strings.TrimSpace(in.Subject) != "" {
			if user != "" {
				return nil, quotaOut{}, errors.New("subject is checked for the token's user or an organization only: Forgejo cannot check it for another user")
			}
			got, err := quotaSubjectsOf([]string{in.Subject})
			if err != nil {
				return nil, quotaOut{}, err
			}
			subject = got[0]
		}
		var out quotaOut
		switch {
		case org != "":
			got, err := r.fj.OrgGetQuota(ctx, org)
			if err != nil {
				return nil, quotaOut{}, fmt.Errorf("the storage of %s could not be read: %w", org, quotaOff(err))
			}
			out = quotaOutOf(org, got.Answer)
		case user != "":
			got, err := r.fj.AdminGetUserQuota(ctx, user)
			if err != nil {
				return nil, quotaOut{}, fmt.Errorf("the storage of %s could not be read: %w", user, quotaOff(err))
			}
			out = quotaOutOf(user, got.Answer)
		default:
			me, err := r.whoami(ctx)
			if err != nil {
				return nil, quotaOut{}, err
			}
			// a user's own quota leaves out the names of its rules and groups, which an administrator sees by asking for it as anyone else's
			var got *forgejo.QuotaInfo
			if me.IsAdmin {
				answer, aerr := r.fj.AdminGetUserQuota(ctx, me.Login)
				got, err = answer.Answer, aerr
			} else {
				answer, aerr := r.fj.UserGetQuota(ctx)
				got, err = answer.Answer, aerr
			}
			if err != nil {
				return nil, quotaOut{}, fmt.Errorf("the storage of the token's user could not be read: %w", quotaOff(err))
			}
			out = quotaOutOf(me.Login, got)
		}
		if subject == "" {
			return nil, out, nil
		}
		var within *bool
		if org != "" {
			got, err := r.fj.OrgCheckQuota(ctx, org, forgejo.OrgCheckQuotaOptions{Subject: subject})
			if err != nil {
				return nil, out, fmt.Errorf("whether %s is within its limits could not be read: %w", org, quotaOff(err))
			}
			within = got.Answer
		} else {
			got, err := r.fj.UserCheckQuota(ctx, forgejo.UserCheckQuotaOptions{Subject: subject})
			if err != nil {
				return nil, out, fmt.Errorf("whether the token's user is within its limits could not be read: %w", quotaOff(err))
			}
			within = got.Answer
		}
		out.Within = within

		return nil, out, nil
	})

	type quotaItemsOut struct {
		Items []quotaItemRow `json:"items"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "quota_items",
		Description: "List what counts towards the storage of the token's user or an organization, of one kind: attachments on issues and releases, Actions artifacts, or packages, each with its size.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		Kind string `json:"kind"          jsonschema:"attachments, artifacts or packages"`
		Org  string `json:"org,omitempty" jsonschema:"an organization the token's user is in; left out, the token's user"`
		pageArg
	},
	) (*mcp.CallToolResult, quotaItemsOut, error) {
		kind := strings.ToLower(strings.TrimSpace(in.Kind))
		org := strings.TrimSpace(in.Org)
		var fetch readWindow[quotaItemRow]
		switch kind {
		case "attachments":
			fetch = quotaList(org, func(offset, limit int) ([]forgejo.QuotaUsedAttachment, int, error) {
				got, err := r.fj.OrgListQuotaAttachmentsWindow(ctx, org, offset, limit)

				return got.Items, got.Total, err
			}, func(offset, limit int) ([]forgejo.QuotaUsedAttachment, int, error) {
				got, err := r.fj.UserListQuotaAttachmentsWindow(ctx, offset, limit)

				return got.Items, got.Total, err
			}, func(a forgejo.QuotaUsedAttachment) quotaItemRow {
				row := quotaItemRow{Name: a.Name, Size: a.Size}
				if a.ContainedIn != nil {
					row.In = a.ContainedIn.HtmlUrl
				}

				return row
			})
		case "artifacts":
			fetch = quotaList(org, func(offset, limit int) ([]forgejo.QuotaUsedArtifact, int, error) {
				got, err := r.fj.OrgListQuotaArtifactsWindow(ctx, org, offset, limit)

				return got.Items, got.Total, err
			}, func(offset, limit int) ([]forgejo.QuotaUsedArtifact, int, error) {
				got, err := r.fj.UserListQuotaArtifactsWindow(ctx, offset, limit)

				return got.Items, got.Total, err
			}, func(a forgejo.QuotaUsedArtifact) quotaItemRow {
				return quotaItemRow{Name: a.Name, Size: a.Size, URL: a.HtmlUrl}
			})
		case "packages":
			fetch = quotaList(org, func(offset, limit int) ([]forgejo.QuotaUsedPackage, int, error) {
				got, err := r.fj.OrgListQuotaPackagesWindow(ctx, org, offset, limit)

				return got.Items, got.Total, err
			}, func(offset, limit int) ([]forgejo.QuotaUsedPackage, int, error) {
				got, err := r.fj.UserListQuotaPackagesWindow(ctx, offset, limit)

				return got.Items, got.Total, err
			}, func(p forgejo.QuotaUsedPackage) quotaItemRow {
				return quotaItemRow{Name: p.Name, Size: p.Size, Type: p.Type, Version: p.Version, URL: p.HtmlUrl}
			})
		default:
			return nil, quotaItemsOut{}, fmt.Errorf("kind is %q: it is attachments, artifacts or packages", in.Kind)
		}
		rows, page, err := windowOf(ctx, in.pageArg, fetch)
		if err != nil {
			return nil, quotaItemsOut{}, fmt.Errorf("the %s could not be listed: %w", kind, quotaOff(err))
		}

		return nil, quotaItemsOut{Items: rows, pageOut: page}, nil
	})

	ruleGet := func(ctx context.Context, name string) (*forgejo.QuotaRuleInfo, error) {
		got, err := r.fj.AdminGetQuotaRule(ctx, name)
		switch {
		case client.IsNotFound(err):
			return nil, nil
		case err != nil:
			return nil, fmt.Errorf("the quota rule %s could not be read: %w", name, refusal(err))
		}

		return got.Answer, nil
	}
	groupGet := func(ctx context.Context, name string) (*forgejo.QuotaGroup, error) {
		got, err := r.fj.AdminGetQuotaGroup(ctx, name)
		switch {
		case client.IsNotFound(err):
			return nil, nil
		case err != nil:
			return nil, fmt.Errorf("the quota group %s could not be read: %w", name, refusal(err))
		}

		return got.Answer, nil
	}
	groupUsers := func(ctx context.Context, name string) ([]string, error) {
		got, err := r.fj.AdminListUsersInQuotaGroup(ctx, name)
		if err != nil {
			return nil, fmt.Errorf("the users of the quota group %s could not be listed: %w", name, refusal(err))
		}
		users := []string{}
		for _, u := range got.Answer {
			users = append(users, u.Login)
		}

		return users, nil
	}

	type rulesOut struct {
		Rules []quotaRuleRow `json:"rules"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "admin_quota_rules",
		Description: "List the server's quota rules: limits on kinds of storage, which hold once put in a quota group; or with name, one of them. Needs an administrator's token.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		Name string `json:"name,omitempty" jsonschema:"only this rule"`
	},
	) (*mcp.CallToolResult, rulesOut, error) {
		if name := strings.TrimSpace(in.Name); name != "" {
			got, err := ruleGet(ctx, name)
			switch {
			case err != nil:
				return nil, rulesOut{}, err
			case got == nil:
				return nil, rulesOut{}, fmt.Errorf("there is no quota rule %s", name)
			}

			return nil, rulesOut{Rules: []quotaRuleRow{quotaRuleRowOf(got)}}, nil
		}
		got, err := r.fj.AdminListQuotaRules(ctx)
		if err != nil {
			return nil, rulesOut{}, fmt.Errorf("the quota rules could not be listed: %w", quotaOff(err))
		}
		out := rulesOut{Rules: []quotaRuleRow{}}
		for i := range got.Answer {
			out.Rules = append(out.Rules, quotaRuleRowOf(&got.Answer[i]))
		}

		return nil, out, nil
	})

	type ruleChangeOut struct {
		Rule    *quotaRuleRow `json:"rule,omitempty"    jsonschema:"the rule as Forgejo has it now, read back"`
		Changes []string      `json:"changes"`
		DryRun  bool          `json:"dry_run,omitempty"`
		Note    string        `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "admin_quota_rule_set",
		Description: "Make a quota rule, or change the limit or subjects of one there is. A rule limits nothing until it is in a quota group. Needs an administrator's token. It is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		dryRunArg

		Name     string   `json:"name"`
		Limit    *int64   `json:"limit,omitempty"    jsonschema:"the most bytes allowed; -1 for no limit, 0 for none at all. Needed to make a rule"`
		Subjects []string `json:"subjects,omitempty" jsonschema:"the kinds of storage it counts together: size:all, size:repos:all, size:repos:public, size:repos:private, size:git:all, size:git:lfs, size:assets:all, size:assets:attachments:all, size:assets:attachments:issues, size:assets:attachments:releases, size:assets:artifacts, size:assets:packages:all, size:assets:wiki. Needed to make a rule"`
	},
	) (*mcp.CallToolResult, ruleChangeOut, error) {
		name, err := required(in.Name, "name", "the rule's name")
		if err != nil {
			return nil, ruleChangeOut{}, err
		}
		var subjects []string
		if in.Subjects != nil {
			if subjects, err = quotaSubjectsOf(in.Subjects); err != nil {
				return nil, ruleChangeOut{}, err
			}
		}
		if in.Limit != nil && *in.Limit < -1 {
			return nil, ruleChangeOut{}, fmt.Errorf("limit is %d: it is a number of bytes, or -1 for no limit", *in.Limit)
		}
		now, err := ruleGet(ctx, name)
		if err != nil {
			return nil, ruleChangeOut{}, err
		}
		out := ruleChangeOut{Changes: []string{}, DryRun: in.DryRun}
		if now == nil {
			if in.Limit == nil || subjects == nil {
				return nil, ruleChangeOut{}, fmt.Errorf("there is no quota rule %s: limit and subjects make one", name)
			}
			said := fmt.Sprintf("make the quota rule %s: %s for %s", name, limitWords(*in.Limit), strings.Join(subjects, ", "))
			if in.DryRun {
				out.Changes = append(out.Changes, "would "+said)

				return nil, out, nil
			}
			got, gerr := r.fj.AdminCreateQuotaRule(ctx, forgejo.CreateQuotaRuleOptions{Name: name, Limit: in.Limit, Subjects: subjects})
			if gerr != nil {
				return nil, out, fmt.Errorf("the quota rule %s was not made: %w", name, quotaOff(gerr))
			}
			out.Changes = append(out.Changes, past(said))
			row := quotaRuleRowOf(got.Answer)
			out.Rule = &row

			return nil, out, nil
		}
		was := quotaRuleRowOf(now)
		out.Rule = &was
		c := &changes{dryRun: in.DryRun}
		body := forgejo.EditQuotaRuleOptions{}
		if c.count("the limit", was.Limit, in.Limit) {
			body.Limit = in.Limit
		}
		if subjects != nil && c.listed("the subjects", was.Subjects, subjects) {
			body.Subjects = subjects
		}
		out.Changes = c.list()
		if !c.any() {
			if in.Limit == nil && subjects == nil {
				return nil, out, errNothingToChange
			}
			out.Note = "nothing to do: it is that way already"

			return nil, out, nil
		}
		if in.DryRun {
			return nil, out, nil
		}
		got, err := r.fj.AdminEditQuotaRule(ctx, name, body)
		if err != nil {
			return nil, ruleChangeOut{Rule: &was, Changes: []string{}}, fmt.Errorf("the quota rule %s was not changed: %w", name, refusal(err))
		}
		row := quotaRuleRowOf(got.Answer)
		out.Rule = &row

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "admin_quota_rule_delete",
		Description: "Delete a quota rule; it is taken out of every quota group it is in. Needs an administrator's token. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		confirmArg

		Name string `json:"name"`
	},
	) (*mcp.CallToolResult, ruleChangeOut, error) {
		name, err := required(in.Name, "name", "the rule's name")
		if err != nil {
			return nil, ruleChangeOut{}, err
		}
		now, err := ruleGet(ctx, name)
		switch {
		case err != nil:
			return nil, ruleChangeOut{}, err
		case now == nil:
			return nil, ruleChangeOut{}, fmt.Errorf("there is no quota rule %s", name)
		}
		was := quotaRuleRowOf(now)
		out := ruleChangeOut{Rule: &was, Changes: []string{}, DryRun: !in.Confirm}
		said := "delete the quota rule " + name
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.AdminDeleteQuotaRule(ctx, name); err != nil {
			return nil, out, fmt.Errorf("the quota rule %s was not deleted: %w", name, refusal(err))
		}
		out.Changes, out.Rule = append(out.Changes, past(said)), nil

		return nil, out, nil
	})

	type groupsOut struct {
		Groups []quotaGroupRow `json:"groups"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "admin_quota_groups",
		Description: "List the server's quota groups with their rules; or with name, one of them with the users in it. Needs an administrator's token.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		Name string `json:"name,omitempty" jsonschema:"only this group, with its users"`
	},
	) (*mcp.CallToolResult, groupsOut, error) {
		if name := strings.TrimSpace(in.Name); name != "" {
			got, err := groupGet(ctx, name)
			switch {
			case err != nil:
				return nil, groupsOut{}, err
			case got == nil:
				return nil, groupsOut{}, fmt.Errorf("there is no quota group %s", name)
			}
			row := quotaGroupRowOf(got)
			if row.Users, err = groupUsers(ctx, name); err != nil {
				return nil, groupsOut{}, err
			}

			return nil, groupsOut{Groups: []quotaGroupRow{row}}, nil
		}
		got, err := r.fj.AdminListQuotaGroups(ctx)
		if err != nil {
			return nil, groupsOut{}, fmt.Errorf("the quota groups could not be listed: %w", quotaOff(err))
		}
		out := groupsOut{Groups: []quotaGroupRow{}}
		for i := range got.Answer {
			out.Groups = append(out.Groups, quotaGroupRowOf(&got.Answer[i]))
		}

		return nil, out, nil
	})

	type groupChangeOut struct {
		Group   *quotaGroupRow `json:"group,omitempty"   jsonschema:"the group as Forgejo has it now, read back"`
		Changes []string       `json:"changes"`
		DryRun  bool           `json:"dry_run,omitempty"`
		Note    string         `json:"note,omitempty"`
	}
	readBack := func(ctx context.Context, name string, out *groupChangeOut) error {
		got, err := groupGet(ctx, name)
		if err == nil && got == nil {
			err = errors.New("it is not there")
		}
		if err != nil {
			return fmt.Errorf("it was done, and could not be read back: %w", err)
		}
		row := quotaGroupRowOf(got)
		if row.Users, err = groupUsers(ctx, name); err != nil {
			return fmt.Errorf("it was done, and could not be read back: %w", err)
		}
		out.Group = &row

		return nil
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "admin_quota_group_create",
		Description: "Make a quota group, with rules there are and users to put in it. Needs an administrator's token. It is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		dryRunArg

		Name  string   `json:"name"`
		Rules []string `json:"rules,omitempty" jsonschema:"rules to put in it, by name"`
		Users []string `json:"users,omitempty" jsonschema:"users to put in it"`
	},
	) (*mcp.CallToolResult, groupChangeOut, error) {
		name, err := required(in.Name, "name", "the group's name")
		if err != nil {
			return nil, groupChangeOut{}, err
		}
		if now, err := groupGet(ctx, name); err != nil {
			return nil, groupChangeOut{}, err
		} else if now != nil {
			return nil, groupChangeOut{}, fmt.Errorf("there is a quota group %s already: admin_quota_group_set changes it", name)
		}
		rules, users := namesOf(in.Rules), namesOf(in.Users)
		for _, rule := range rules {
			if got, err := ruleGet(ctx, rule); err != nil {
				return nil, groupChangeOut{}, err
			} else if got == nil {
				return nil, groupChangeOut{}, fmt.Errorf("there is no quota rule %s: admin_quota_rule_set makes one", rule)
			}
		}
		out := groupChangeOut{Changes: []string{}, DryRun: in.DryRun}
		c := &changes{dryRun: in.DryRun}
		c.line("make the quota group %s", name)
		if len(rules) > 0 {
			c.line("put in %s", theRules(rules))
		}
		if len(users) > 0 {
			c.line("put in %s", strings.Join(users, ", "))
		}
		if in.DryRun {
			out.Changes = c.list()

			return nil, out, nil
		}
		if _, err := r.fj.AdminCreateQuotaGroup(ctx, forgejo.CreateQuotaGroupOptions{Name: name}); err != nil {
			return nil, out, fmt.Errorf("the quota group %s was not made: %w", name, quotaOff(err))
		}
		out.Changes = append(out.Changes, past("make the quota group "+name))
		for _, rule := range rules {
			if _, err := r.fj.AdminAddRuleToQuotaGroup(ctx, name, rule); err != nil {
				return nil, out, fmt.Errorf("the rule %s was not put in %s: %w", rule, name, refusal(err))
			}
			out.Changes = append(out.Changes, past("put in the rule "+rule))
		}
		for _, user := range users {
			if _, err := r.fj.AdminAddUserToQuotaGroup(ctx, name, user); err != nil {
				return nil, out, fmt.Errorf("%s was not put in %s: %w", user, name, refusal(err))
			}
			out.Changes = append(out.Changes, past("put in "+user))
		}

		err = readBack(ctx, name, &out)

		return nil, out, err
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "admin_quota_group_set",
		Description: "Put rules and users in a quota group, or take them out. Needs an administrator's token. It is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		dryRunArg

		Name        string   `json:"name"`
		AddRules    []string `json:"add_rules,omitempty"`
		RemoveRules []string `json:"remove_rules,omitempty"`
		AddUsers    []string `json:"add_users,omitempty"`
		RemoveUsers []string `json:"remove_users,omitempty"`
	},
	) (*mcp.CallToolResult, groupChangeOut, error) {
		name, err := required(in.Name, "name", "the group's name")
		if err != nil {
			return nil, groupChangeOut{}, err
		}
		now, err := groupGet(ctx, name)
		switch {
		case err != nil:
			return nil, groupChangeOut{}, err
		case now == nil:
			return nil, groupChangeOut{}, fmt.Errorf("there is no quota group %s", name)
		}
		was := quotaGroupRowOf(now)
		if was.Users, err = groupUsers(ctx, name); err != nil {
			return nil, groupChangeOut{}, err
		}
		var rulesIn []string
		for _, rule := range was.Rules {
			rulesIn = append(rulesIn, rule.Name)
		}
		addRules, removeRules, addUsers, removeUsers := namesOf(in.AddRules), namesOf(in.RemoveRules), namesOf(in.AddUsers), namesOf(in.RemoveUsers)
		if len(addRules)+len(removeRules)+len(addUsers)+len(removeUsers) == 0 {
			return nil, groupChangeOut{}, errNothingToChange
		}
		for _, both := range [][2][]string{{addRules, removeRules}, {addUsers, removeUsers}} {
			for _, x := range both[0] {
				if slices.Contains(both[1], x) {
					return nil, groupChangeOut{}, fmt.Errorf("%s is to be both put in and taken out", x)
				}
			}
		}
		addRules = slices.DeleteFunc(addRules, func(x string) bool { return slices.Contains(rulesIn, x) })
		removeRules = slices.DeleteFunc(removeRules, func(x string) bool { return !slices.Contains(rulesIn, x) })
		addUsers = slices.DeleteFunc(addUsers, func(x string) bool {
			return slices.ContainsFunc(was.Users, func(u string) bool { return strings.EqualFold(u, x) })
		})
		removeUsers = slices.DeleteFunc(removeUsers, func(x string) bool {
			return !slices.ContainsFunc(was.Users, func(u string) bool { return strings.EqualFold(u, x) })
		})
		for _, rule := range addRules {
			if got, err := ruleGet(ctx, rule); err != nil {
				return nil, groupChangeOut{}, err
			} else if got == nil {
				return nil, groupChangeOut{}, fmt.Errorf("there is no quota rule %s", rule)
			}
		}
		c := &changes{dryRun: in.DryRun}
		if len(addRules) > 0 {
			c.line("put in %s", theRules(addRules))
		}
		if len(removeRules) > 0 {
			c.line("take out %s", theRules(removeRules))
		}
		if len(addUsers) > 0 {
			c.line("put in %s", strings.Join(addUsers, ", "))
		}
		if len(removeUsers) > 0 {
			c.line("take out %s", strings.Join(removeUsers, ", "))
		}
		out := groupChangeOut{Group: &was, Changes: c.list(), DryRun: in.DryRun}
		if !c.any() {
			out.Note = "nothing to do: it is that way already"

			return nil, out, nil
		}
		if in.DryRun {
			return nil, out, nil
		}
		steps := []struct {
			names []string
			do    func(string) error
			says  string
		}{
			{addRules, func(x string) error { _, gerr := r.fj.AdminAddRuleToQuotaGroup(ctx, name, x); return gerr }, "the rule %s was not put in %s: %w"},
			{removeRules, func(x string) error { _, gerr := r.fj.AdminRemoveRuleFromQuotaGroup(ctx, name, x); return gerr }, "the rule %s was not taken out of %s: %w"},
			{addUsers, func(x string) error { _, gerr := r.fj.AdminAddUserToQuotaGroup(ctx, name, x); return gerr }, "%s was not put in %s: %w"},
			{removeUsers, func(x string) error { _, gerr := r.fj.AdminRemoveUserFromQuotaGroup(ctx, name, x); return gerr }, "%s was not taken out of %s: %w"},
		}
		for _, step := range steps {
			for _, x := range step.names {
				if err := step.do(x); err != nil {
					return nil, out, fmt.Errorf(step.says, x, name, refusal(err))
				}
			}
		}

		err = readBack(ctx, name, &out)

		return nil, out, err
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "admin_quota_group_delete",
		Description: "Delete a quota group: its users are no longer held by its rules, and the rules stay. Needs an administrator's token. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		confirmArg

		Name string `json:"name"`
	},
	) (*mcp.CallToolResult, groupChangeOut, error) {
		name, err := required(in.Name, "name", "the group's name")
		if err != nil {
			return nil, groupChangeOut{}, err
		}
		now, err := groupGet(ctx, name)
		switch {
		case err != nil:
			return nil, groupChangeOut{}, err
		case now == nil:
			return nil, groupChangeOut{}, fmt.Errorf("there is no quota group %s", name)
		}
		was := quotaGroupRowOf(now)
		if was.Users, err = groupUsers(ctx, name); err != nil {
			return nil, groupChangeOut{}, err
		}
		out := groupChangeOut{Group: &was, Changes: []string{}, DryRun: !in.Confirm}
		said := "delete the quota group " + name
		if len(was.Users) > 0 {
			said += ", which holds " + several(len(was.Users), "user")
		}
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.AdminDeleteQuotaGroup(ctx, name); err != nil {
			return nil, out, fmt.Errorf("the quota group %s was not deleted: %w", name, refusal(err))
		}
		out.Changes, out.Group = append(out.Changes, past(said)), nil

		return nil, out, nil
	})
}
