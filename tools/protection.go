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

// branchRule is a branch protection rule: what may be pushed to the branches it covers, and what a pull request into them needs to be merged.
type branchRule struct {
	Rule string `json:"rule" jsonschema:"its name: a branch's name, or a pattern that covers several, as release/*"`
	// pushing
	Push            bool     `json:"push"                        jsonschema:"anyone may push to it at all; false lets changes in only by pull request"`
	PushOnlyListed  bool     `json:"push_only_listed,omitempty"  jsonschema:"only the users, teams and deploy keys listed may push"`
	PushUsers       []string `json:"push_users,omitempty"`
	PushTeams       []string `json:"push_teams,omitempty"`
	PushDeployKeys  bool     `json:"push_deploy_keys,omitempty"  jsonschema:"deploy keys that can write may push"`
	SignedOnly      bool     `json:"signed_only,omitempty"       jsonschema:"only signed commits are taken"`
	ProtectedFiles  string   `json:"protected_files,omitempty"   jsonschema:"files nobody may change by pushing, as patterns split by ;"`
	UnprotectedFile string   `json:"unprotected_files,omitempty" jsonschema:"files anyone who can write may push changes to, even where pushing is limited, as patterns split by ;"`
	// merging
	MergeOnlyListed bool     `json:"merge_only_listed,omitempty" jsonschema:"only the users and teams listed may merge pull requests into it"`
	MergeUsers      []string `json:"merge_users,omitempty"`
	MergeTeams      []string `json:"merge_teams,omitempty"`
	// reviews
	Approvals           int64    `json:"approvals,omitempty"             jsonschema:"how many approving reviews a pull request needs"`
	ApprovalsOnlyListed bool     `json:"approvals_only_listed,omitempty" jsonschema:"only the listed users' and teams' approvals count"`
	ApprovalUsers       []string `json:"approval_users,omitempty"`
	ApprovalTeams       []string `json:"approval_teams,omitempty"`
	DismissStale        bool     `json:"dismiss_stale,omitempty"         jsonschema:"an approval is withdrawn when new commits are pushed"`
	IgnoreStale         bool     `json:"ignore_stale,omitempty"          jsonschema:"an approval of older commits is not counted"`
	BlockRejected       bool     `json:"block_rejected,omitempty"        jsonschema:"a review asking for changes blocks the merge"`
	BlockOfficialAsked  bool     `json:"block_official_asked,omitempty"  jsonschema:"a review asked of an official reviewer and not given blocks the merge"`
	BlockOutdated       bool     `json:"block_outdated,omitempty"        jsonschema:"a pull request whose branch is behind blocks the merge until it is brought up to date"`
	// checks
	StatusChecks []string `json:"status_checks,omitempty"   jsonschema:"the commit statuses that have to pass, by name or pattern"`
	Checks       bool     `json:"checks,omitempty"          jsonschema:"statuses have to pass: the ones named, or all that are set when none is"`
	ApplyAdmins  bool     `json:"apply_to_admins,omitempty" jsonschema:"administrators are held to it too"`
	Updated      string   `json:"updated,omitempty"`
}

func branchRuleOf(b *forgejo.BranchProtection) branchRule {
	return branchRule{
		Rule: b.RuleName, Push: b.EnablePush, PushOnlyListed: b.EnablePushWhitelist, PushUsers: b.PushWhitelistUsernames, PushTeams: b.PushWhitelistTeams, PushDeployKeys: b.PushWhitelistDeployKeys,
		SignedOnly: b.RequireSignedCommits, ProtectedFiles: b.ProtectedFilePatterns, UnprotectedFile: b.UnprotectedFilePatterns, MergeOnlyListed: b.EnableMergeWhitelist,
		MergeUsers: b.MergeWhitelistUsernames, MergeTeams: b.MergeWhitelistTeams, Approvals: b.RequiredApprovals, ApprovalsOnlyListed: b.EnableApprovalsWhitelist,
		ApprovalUsers: b.ApprovalsWhitelistUsername, ApprovalTeams: b.ApprovalsWhitelistTeams, DismissStale: b.DismissStaleApprovals, IgnoreStale: b.IgnoreStaleApprovals,
		BlockRejected: b.BlockOnRejectedReviews, BlockOfficialAsked: b.BlockOnOfficialReviewRequests, BlockOutdated: b.BlockOnOutdatedBranch, StatusChecks: b.StatusCheckContexts,
		Checks: b.EnableStatusCheck, ApplyAdmins: b.ApplyToAdmins, Updated: when(b.UpdatedAt),
	}
}

// tagRule is a tag protection rule: who may make and delete the tags whose names match it.
type tagRule struct {
	ID      int64    `json:"id"                jsonschema:"its number, which tag_protection_set and tag_protection_delete take"`
	Pattern string   `json:"pattern"           jsonschema:"the tag names it covers: a name, a glob as v*, or a regular expression between slashes"`
	Users   []string `json:"users,omitempty"   jsonschema:"the users who may make and delete those tags"`
	Teams   []string `json:"teams,omitempty"`
	Updated string   `json:"updated,omitempty"`
}

func tagRuleOf(t *forgejo.TagProtection) tagRule {
	return tagRule{ID: t.Id, Pattern: t.NamePattern, Users: t.WhitelistUsernames, Teams: t.WhitelistTeams, Updated: when(t.UpdatedAt)}
}

// ruleChangeOut is what a tool that sets or deletes a protection rule answers.
type ruleChangeOut struct {
	Rule    any      `json:"rule,omitempty"    jsonschema:"the rule as Forgejo has it now, read back"`
	Changes []string `json:"changes"`
	DryRun  bool     `json:"dry_run,omitempty"`
	Note    string   `json:"note,omitempty"`
}

// branchRuleSet is every setting of a branch protection rule; each left out is kept as it is, or for a new rule left as Forgejo starts it.
type branchRuleSet struct {
	Push                *bool     `json:"push,omitempty"                  jsonschema:"let anyone who can write push to it; false lets changes in only by pull request"`
	PushOnlyListed      *bool     `json:"push_only_listed,omitempty"      jsonschema:"let only the users, teams and deploy keys listed push"`
	PushUsers           *[]string `json:"push_users,omitempty"`
	PushTeams           *[]string `json:"push_teams,omitempty"`
	PushDeployKeys      *bool     `json:"push_deploy_keys,omitempty"      jsonschema:"let deploy keys that can write push"`
	SignedOnly          *bool     `json:"signed_only,omitempty"           jsonschema:"take only signed commits"`
	ProtectedFiles      *string   `json:"protected_files,omitempty"       jsonschema:"files nobody may change by pushing, as patterns split by ;"`
	UnprotectedFiles    *string   `json:"unprotected_files,omitempty"     jsonschema:"files anyone who can write may push changes to, even where pushing is limited"`
	MergeOnlyListed     *bool     `json:"merge_only_listed,omitempty"     jsonschema:"let only the users and teams listed merge"`
	MergeUsers          *[]string `json:"merge_users,omitempty"`
	MergeTeams          *[]string `json:"merge_teams,omitempty"`
	Approvals           *int64    `json:"approvals,omitempty"             jsonschema:"how many approving reviews a pull request needs"`
	ApprovalsOnlyListed *bool     `json:"approvals_only_listed,omitempty" jsonschema:"count only the listed users' and teams' approvals"`
	ApprovalUsers       *[]string `json:"approval_users,omitempty"`
	ApprovalTeams       *[]string `json:"approval_teams,omitempty"`
	DismissStale        *bool     `json:"dismiss_stale,omitempty"         jsonschema:"withdraw an approval when new commits are pushed"`
	IgnoreStale         *bool     `json:"ignore_stale,omitempty"          jsonschema:"do not count an approval of older commits"`
	BlockRejected       *bool     `json:"block_rejected,omitempty"        jsonschema:"block the merge while a review asks for changes"`
	BlockOfficialAsked  *bool     `json:"block_official_asked,omitempty"  jsonschema:"block the merge while a review asked of an official reviewer is not given"`
	BlockOutdated       *bool     `json:"block_outdated,omitempty"        jsonschema:"block the merge while the pull request's branch is behind"`
	Checks              *bool     `json:"checks,omitempty"                jsonschema:"have statuses pass before a merge"`
	StatusChecks        *[]string `json:"status_checks,omitempty"         jsonschema:"the statuses that have to pass, by name or pattern"`
	ApplyAdmins         *bool     `json:"apply_to_admins,omitempty"       jsonschema:"hold administrators to it too"`
}

// edit is the change a rule is sent for the settings given, each weighed against the rule as it is, with every change said in c.
func (s branchRuleSet) edit(now branchRule, c *changes) forgejo.EditBranchProtectionOption {
	body := forgejo.EditBranchProtectionOption{}
	for _, f := range []struct {
		what string
		now  bool
		want *bool
		into **bool
	}{
		{"pushing", now.Push, s.Push, &body.EnablePush},
		{"pushing only by those listed", now.PushOnlyListed, s.PushOnlyListed, &body.EnablePushWhitelist},
		{"pushing by deploy keys", now.PushDeployKeys, s.PushDeployKeys, &body.PushWhitelistDeployKeys},
		{"signed commits only", now.SignedOnly, s.SignedOnly, &body.RequireSignedCommits},
		{"merging only by those listed", now.MergeOnlyListed, s.MergeOnlyListed, &body.EnableMergeWhitelist},
		{"counting only the listed approvals", now.ApprovalsOnlyListed, s.ApprovalsOnlyListed, &body.EnableApprovalsWhitelist},
		{"withdrawing approvals on a new push", now.DismissStale, s.DismissStale, &body.DismissStaleApprovals},
		{"not counting approvals of older commits", now.IgnoreStale, s.IgnoreStale, &body.IgnoreStaleApprovals},
		{"blocking on a review asking for changes", now.BlockRejected, s.BlockRejected, &body.BlockOnRejectedReviews},
		{"blocking on an official review not given", now.BlockOfficialAsked, s.BlockOfficialAsked, &body.BlockOnOfficialReviewRequests},
		{"blocking a branch that is behind", now.BlockOutdated, s.BlockOutdated, &body.BlockOnOutdatedBranch},
		{"status checks", now.Checks, s.Checks, &body.EnableStatusCheck},
		{"holding administrators to it", now.ApplyAdmins, s.ApplyAdmins, &body.ApplyToAdmins},
	} {
		if c.flag(f.what, f.now, f.want) {
			*f.into = f.want
		}
	}
	for _, f := range []struct {
		what string
		now  []string
		want *[]string
		into *[]string
	}{
		{"who may push", now.PushUsers, s.PushUsers, &body.PushWhitelistUsernames},
		{"the teams that may push", now.PushTeams, s.PushTeams, &body.PushWhitelistTeams},
		{"who may merge", now.MergeUsers, s.MergeUsers, &body.MergeWhitelistUsernames},
		{"the teams that may merge", now.MergeTeams, s.MergeTeams, &body.MergeWhitelistTeams},
		{"whose approvals count", now.ApprovalUsers, s.ApprovalUsers, &body.ApprovalsWhitelistUsername},
		{"the teams whose approvals count", now.ApprovalTeams, s.ApprovalTeams, &body.ApprovalsWhitelistTeams},
		{"the statuses that have to pass", now.StatusChecks, s.StatusChecks, &body.StatusCheckContexts},
	} {
		if f.want != nil && c.listed(f.what, f.now, *f.want) {
			*f.into = append([]string{}, *f.want...)
		}
	}
	if c.count("the approvals needed", now.Approvals, s.Approvals) {
		body.RequiredApprovals = s.Approvals
	}
	if c.text("the protected files", now.ProtectedFiles, s.ProtectedFiles) {
		body.ProtectedFilePatterns = new(strings.TrimSpace(*s.ProtectedFiles))
	}
	if c.text("the unprotected files", now.UnprotectedFile, s.UnprotectedFiles) {
		body.UnprotectedFilePatterns = new(strings.TrimSpace(*s.UnprotectedFiles))
	}

	return body
}

// create is a new rule with the settings given; the rest are as Forgejo starts a rule.
func (s branchRuleSet) create(rule string) forgejo.CreateBranchProtectionOption {
	list := func(p *[]string) []string {
		if p == nil {
			return nil
		}

		return *p
	}

	return forgejo.CreateBranchProtectionOption{
		RuleName: rule, EnablePush: s.Push, EnablePushWhitelist: s.PushOnlyListed, PushWhitelistUsernames: list(s.PushUsers), PushWhitelistTeams: list(s.PushTeams),
		PushWhitelistDeployKeys: s.PushDeployKeys, RequireSignedCommits: s.SignedOnly, ProtectedFilePatterns: strings.TrimSpace(deref(s.ProtectedFiles)),
		UnprotectedFilePatterns: strings.TrimSpace(deref(s.UnprotectedFiles)), EnableMergeWhitelist: s.MergeOnlyListed, MergeWhitelistUsernames: list(s.MergeUsers),
		MergeWhitelistTeams: list(s.MergeTeams), RequiredApprovals: deref(s.Approvals), EnableApprovalsWhitelist: s.ApprovalsOnlyListed, ApprovalsWhitelistUsername: list(s.ApprovalUsers),
		ApprovalsWhitelistTeams: list(s.ApprovalTeams), DismissStaleApprovals: s.DismissStale, IgnoreStaleApprovals: s.IgnoreStale, BlockOnRejectedReviews: s.BlockRejected,
		BlockOnOfficialReviewRequests: s.BlockOfficialAsked, BlockOnOutdatedBranch: s.BlockOutdated, EnableStatusCheck: s.Checks, StatusCheckContexts: list(s.StatusChecks),
		ApplyToAdmins: s.ApplyAdmins,
	}
}

// leftOut is who was asked for and is not in what Forgejo kept.
func leftOut(asked *[]string, kept []string) []string {
	if asked == nil {
		return nil
	}
	var out []string
	for _, name := range *asked {
		if !slices.ContainsFunc(kept, func(k string) bool { return strings.EqualFold(k, name) }) {
			out = append(out, name)
		}
	}

	return out
}

// leftOutNote says who Forgejo dropped from a protection rule without a word, which it does to users and teams that cannot write to the repository.
func leftOutNote(lists ...[]string) string {
	var all []string
	for _, l := range lists {
		for _, name := range l {
			if !slices.Contains(all, name) {
				all = append(all, name)
			}
		}
	}
	if len(all) == 0 {
		return ""
	}

	return "Forgejo left out " + strings.Join(all, ", ") + ": it keeps only users and teams that can write to the repository"
}

// branchRuleGet reads one branch protection rule, or nothing when there is none by that name.
func (r *registry) branchRuleGet(ctx context.Context, repo repoRef, rule string) (*forgejo.BranchProtection, error) {
	got, err := r.fj.RepoGetBranchProtection(ctx, repo.Owner, repo.Name, rule)
	switch {
	case client.IsNotFound(err):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("the branch protection rule %s of %s could not be read: %w", rule, repo, refusal(err))
	}

	return got.Answer, nil
}

// tagRuleFind is the tag protection rule a number or a pattern names, or nothing for a pattern no rule has.
func (r *registry) tagRuleFind(ctx context.Context, repo repoRef, id int64, pattern string) (*forgejo.TagProtection, error) {
	if id > 0 {
		got, err := r.fj.RepoGetTagProtection(ctx, repo.Owner, repo.Name, id)
		if err != nil {
			return nil, fmt.Errorf("tag protection rule %d of %s could not be read: %w", id, repo, refusal(err))
		}

		return got.Answer, nil
	}
	got, err := r.fj.RepoListTagProtection(ctx, repo.Owner, repo.Name)
	if err != nil {
		return nil, fmt.Errorf("the tag protection rules of %s could not be listed: %w", repo, refusal(err))
	}
	for i := range got.Answer {
		if got.Answer[i].NamePattern == pattern {
			return &got.Answer[i], nil
		}
	}

	return nil, nil
}

//nolint:gocyclo,maintidx // six tools registered in one function, each a handler of its own: the count is theirs added up
func registerProtectionTools(r *registry) {
	type branchRulesOut struct {
		Rules []branchRule `json:"rules"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "branch_protections",
		Description: "List a repository's branch protection rules, or read one by name: who may push to the branches each covers, who may merge into them, the reviews and checks a pull request needs, and the files nobody may change by pushing.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg

		Rule string `json:"rule,omitempty" jsonschema:"only the rule with this name"`
	},
	) (*mcp.CallToolResult, branchRulesOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, branchRulesOut{}, err
		}
		out := branchRulesOut{Rules: []branchRule{}}
		if rule := strings.TrimSpace(in.Rule); rule != "" {
			got, gerr := r.branchRuleGet(ctx, repo, rule)
			switch {
			case gerr != nil:
				return nil, out, gerr
			case got == nil:
				return nil, out, fmt.Errorf("%s has no branch protection rule %s: branch_protections lists them", repo, rule)
			}
			out.Rules = append(out.Rules, branchRuleOf(got))

			return nil, out, nil
		}
		got, err := r.fj.RepoListBranchProtection(ctx, repo.Owner, repo.Name)
		if err != nil {
			return nil, out, fmt.Errorf("the branch protection rules of %s could not be listed: %w", repo, refusal(err))
		}
		for i := range got.Answer {
			out.Rules = append(out.Rules, branchRuleOf(&got.Answer[i]))
		}

		return nil, out, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "branch_protection_set",
		Description: "Protect branches, or change how: a rule for a branch's name or a pattern as release/*, saying who may push, who may merge, the reviews and status checks a pull request needs, and the files nobody may change by pushing. A rule there already is changed in what is given and the rest kept; a new one starts as Forgejo starts one. It is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		dryRunArg
		branchRuleSet

		Rule string `json:"rule" jsonschema:"the rule's name: a branch's name, or a pattern as release/*"`
	},
	) (*mcp.CallToolResult, ruleChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, ruleChangeOut{}, err
		}
		rule, err := required(in.Rule, "rule", "a branch's name, or a pattern as release/*")
		if err != nil {
			return nil, ruleChangeOut{}, err
		}
		now, err := r.branchRuleGet(ctx, repo, rule)
		if err != nil {
			return nil, ruleChangeOut{}, err
		}
		c := &changes{dryRun: in.DryRun}
		out := ruleChangeOut{DryRun: in.DryRun}
		if now == nil {
			c.line("protect %s", rule)
			out.Changes = c.list()
			if in.DryRun {
				return nil, out, nil
			}
			if _, err := r.fj.RepoCreateBranchProtection(ctx, repo.Owner, repo.Name, in.create(rule)); err != nil {
				return nil, ruleChangeOut{Changes: []string{}}, fmt.Errorf("%s was not protected in %s: %w", rule, repo, refusal(err))
			}
		} else {
			was := branchRuleOf(now)
			out.Rule = was
			body := in.edit(was, c)
			out.Changes = c.list()
			if !c.any() {
				if !givenBeyond(in.branchRuleSet) {
					return nil, out, errNothingToChange
				}
				out.Note = "nothing to do: it is that way already"

				return nil, out, nil
			}
			if in.DryRun {
				return nil, out, nil
			}
			if _, err := r.fj.RepoEditBranchProtection(ctx, repo.Owner, repo.Name, rule, body); err != nil {
				return nil, ruleChangeOut{Changes: []string{}}, fmt.Errorf("the rule %s of %s was not changed: %w", rule, repo, refusal(err))
			}
		}
		got, err := r.branchRuleGet(ctx, repo, rule)
		if err != nil || got == nil {
			out.Note = "it was done, and could not be read back"

			return nil, out, nil //nolint:nilerr // the change was made: only reading it back failed, which the note says
		}
		back := branchRuleOf(got)
		out.Rule = back
		out.Note = leftOutNote(
			leftOut(in.PushUsers, back.PushUsers), leftOut(in.PushTeams, back.PushTeams), leftOut(in.MergeUsers, back.MergeUsers), leftOut(in.MergeTeams, back.MergeTeams),
			leftOut(in.ApprovalUsers, back.ApprovalUsers), leftOut(in.ApprovalTeams, back.ApprovalTeams),
		)

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "branch_protection_delete",
		Description: "Take a branch protection rule away: the branches it covered can be pushed to by anyone who can write, and pull requests into them merged without its reviews and checks. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		confirmArg

		Rule string `json:"rule" jsonschema:"the rule's name, as branch_protections gives it"`
	},
	) (*mcp.CallToolResult, ruleChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, ruleChangeOut{}, err
		}
		rule, err := required(in.Rule, "rule", "the rule's name, as branch_protections gives it")
		if err != nil {
			return nil, ruleChangeOut{}, err
		}
		now, err := r.branchRuleGet(ctx, repo, rule)
		switch {
		case err != nil:
			return nil, ruleChangeOut{}, err
		case now == nil:
			return nil, ruleChangeOut{}, fmt.Errorf("%s has no branch protection rule %s: branch_protections lists them", repo, rule)
		}
		out := ruleChangeOut{Rule: branchRuleOf(now), Changes: []string{}, DryRun: !in.Confirm}
		if !in.Confirm {
			out.Changes = append(out.Changes, "would stop protecting "+rule)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.RepoDeleteBranchProtection(ctx, repo.Owner, repo.Name, rule); err != nil {
			return nil, out, fmt.Errorf("the rule %s of %s was not taken away: %w", rule, repo, refusal(err))
		}
		out.Changes, out.Rule = append(out.Changes, "stopped protecting "+rule), nil

		return nil, out, nil
	})

	type tagRulesOut struct {
		Rules []tagRule `json:"rules"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "tag_protections",
		Description: "List a repository's tag protection rules, or read one by its number: the tag names each covers, and who alone may make and delete those tags.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg

		ID int64 `json:"id,omitempty" jsonschema:"only the rule with this number"`
	},
	) (*mcp.CallToolResult, tagRulesOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, tagRulesOut{}, err
		}
		out := tagRulesOut{Rules: []tagRule{}}
		if in.ID > 0 {
			got, gerr := r.tagRuleFind(ctx, repo, in.ID, "")
			if gerr != nil {
				return nil, out, gerr
			}
			out.Rules = append(out.Rules, tagRuleOf(got))

			return nil, out, nil
		}
		got, err := r.fj.RepoListTagProtection(ctx, repo.Owner, repo.Name)
		if err != nil {
			return nil, out, fmt.Errorf("the tag protection rules of %s could not be listed: %w", repo, refusal(err))
		}
		for i := range got.Answer {
			out.Rules = append(out.Rules, tagRuleOf(&got.Answer[i]))
		}

		return nil, out, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "tag_protection_set",
		Description: "Protect tags, or change how: a rule for the tag names that match a pattern, saying who alone may make and delete them. A rule is found by its number, or by its pattern; one not there is made. It is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		dryRunArg

		ID      int64     `json:"id,omitempty"      jsonschema:"the rule to change, by its number; left out, the rule with this pattern, made if there is none"`
		Pattern *string   `json:"pattern,omitempty" jsonschema:"the tag names it covers: a name, a glob as v*, or a regular expression between slashes"`
		Users   *[]string `json:"users,omitempty"   jsonschema:"the users who alone may make and delete those tags"`
		Teams   *[]string `json:"teams,omitempty"   jsonschema:"the teams whose members may"`
	},
	) (*mcp.CallToolResult, ruleChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, ruleChangeOut{}, err
		}
		if in.ID <= 0 && (in.Pattern == nil || strings.TrimSpace(*in.Pattern) == "") {
			return nil, ruleChangeOut{}, errors.New("pattern is required, or id: the tag names the rule covers, or the rule to change")
		}
		now, err := r.tagRuleFind(ctx, repo, in.ID, strings.TrimSpace(deref(in.Pattern)))
		if err != nil {
			return nil, ruleChangeOut{}, err
		}
		c := &changes{dryRun: in.DryRun}
		out := ruleChangeOut{DryRun: in.DryRun}
		var id int64
		if now == nil {
			pattern := strings.TrimSpace(*in.Pattern)
			c.line("protect the tags %s", pattern)
			out.Changes = c.list()
			if in.DryRun {
				return nil, out, nil
			}
			body := forgejo.CreateTagProtectionOption{NamePattern: pattern}
			if in.Users != nil {
				body.WhitelistUsernames = *in.Users
			}
			if in.Teams != nil {
				body.WhitelistTeams = *in.Teams
			}
			made, gerr := r.fj.RepoCreateTagProtection(ctx, repo.Owner, repo.Name, body)
			if gerr != nil {
				return nil, ruleChangeOut{Changes: []string{}}, fmt.Errorf("the tags %s were not protected in %s: %w", pattern, repo, refusal(gerr))
			}
			id = made.Answer.Id
		} else {
			was := tagRuleOf(now)
			out.Rule, id = was, was.ID
			body := forgejo.EditTagProtectionOption{}
			if c.text("the pattern", was.Pattern, in.Pattern) {
				body.NamePattern = new(strings.TrimSpace(*in.Pattern))
			}
			if in.Users != nil && c.listed("who may make and delete them", was.Users, *in.Users) {
				body.WhitelistUsernames = append([]string{}, *in.Users...)
			}
			if in.Teams != nil && c.listed("the teams that may", was.Teams, *in.Teams) {
				body.WhitelistTeams = append([]string{}, *in.Teams...)
			}
			out.Changes = c.list()
			if !c.any() {
				out.Note = "nothing to do: it is that way already"

				return nil, out, nil
			}
			if in.DryRun {
				return nil, out, nil
			}
			if _, err := r.fj.RepoEditTagProtection(ctx, repo.Owner, repo.Name, id, body); err != nil {
				return nil, ruleChangeOut{Changes: []string{}}, fmt.Errorf("tag protection rule %d of %s was not changed: %w", id, repo, refusal(err))
			}
		}
		got, err := r.tagRuleFind(ctx, repo, id, "")
		if err != nil {
			out.Note = "it was done, and could not be read back: " + err.Error()

			return nil, out, nil //nolint:nilerr // the change was made: only reading it back failed, which the note says
		}
		back := tagRuleOf(got)
		out.Rule = back
		out.Note = leftOutNote(leftOut(in.Users, back.Users), leftOut(in.Teams, back.Teams))

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "tag_protection_delete",
		Description: "Take a tag protection rule away: anyone who can write may make and delete the tags it covered. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		confirmArg

		ID int64 `json:"id" jsonschema:"the rule's number, as tag_protections gives it"`
	},
	) (*mcp.CallToolResult, ruleChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, ruleChangeOut{}, err
		}
		id, err := number(in.ID, "id")
		if err != nil {
			return nil, ruleChangeOut{}, err
		}
		now, err := r.tagRuleFind(ctx, repo, id, "")
		if err != nil {
			return nil, ruleChangeOut{}, err
		}
		out := ruleChangeOut{Rule: tagRuleOf(now), Changes: []string{}, DryRun: !in.Confirm}
		if !in.Confirm {
			out.Changes = append(out.Changes, "would stop protecting the tags "+now.NamePattern)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.RepoDeleteTagProtection(ctx, repo.Owner, repo.Name, id); err != nil {
			return nil, out, fmt.Errorf("tag protection rule %d of %s was not taken away: %w", id, repo, refusal(err))
		}
		out.Changes, out.Rule = append(out.Changes, "stopped protecting the tags "+now.NamePattern), nil

		return nil, out, nil
	})
}
