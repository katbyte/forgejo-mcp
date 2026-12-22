package tools

import (
	"errors"
	"strings"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
)

// repoEditFields is every setting repo_edit changes; each left out is kept as it is.
type repoEditFields struct {
	Name                *string `json:"name,omitempty"                        jsonschema:"a new name: the old address redirects to the new one until something else takes it"`
	Description         *string `json:"description,omitempty"`
	Website             *string `json:"website,omitempty"`
	Private             *bool   `json:"private,omitempty"                     jsonschema:"true to make it private, false to make it public; making a private repository public needs confirm, since what it holds cannot be unseen"`
	Template            *bool   `json:"template,omitempty"                    jsonschema:"mark it as a template that others can be made from"`
	Archived            *bool   `json:"archived,omitempty"                    jsonschema:"true to archive it, which makes it read-only; false to take it out of the archive"`
	DefaultBranch       *string `json:"default_branch,omitempty"`
	Issues              *bool   `json:"issues,omitempty"                      jsonschema:"switch its issues on or off"`
	Pulls               *bool   `json:"pulls,omitempty"                       jsonschema:"switch its pull requests on or off"`
	Wiki                *bool   `json:"wiki,omitempty"`
	Releases            *bool   `json:"releases,omitempty"`
	Packages            *bool   `json:"packages,omitempty"`
	Projects            *bool   `json:"projects,omitempty"`
	Actions             *bool   `json:"actions,omitempty"`
	MergeCommits        *bool   `json:"allow_merge,omitempty"                 jsonschema:"allow merging a pull request with a merge commit"`
	Rebase              *bool   `json:"allow_rebase,omitempty"                jsonschema:"allow rebasing a pull request onto its base"`
	RebaseMerge         *bool   `json:"allow_rebase_merge,omitempty"          jsonschema:"allow rebasing and then a merge commit"`
	Squash              *bool   `json:"allow_squash,omitempty"                jsonschema:"allow squashing a pull request into one commit"`
	FastForward         *bool   `json:"allow_fast_forward_only,omitempty"     jsonschema:"allow merging only by fast-forward"`
	ManualMerge         *bool   `json:"allow_manual_merge,omitempty"          jsonschema:"allow marking a pull request merged by hand"`
	AutodetectManual    *bool   `json:"autodetect_manual_merge,omitempty"     jsonschema:"mark a pull request merged when its commits are found on its base"`
	RebaseUpdate        *bool   `json:"allow_rebase_update,omitempty"         jsonschema:"allow bringing a pull request's branch up to date by rebase"`
	DefaultMergeStyle   *string `json:"default_merge_style,omitempty"         jsonschema:"merge, rebase, rebase-merge, squash, fast-forward-only, manually-merged or rebase-update-only"`
	DefaultUpdateStyle  *string `json:"default_update_style,omitempty"        jsonschema:"merge or rebase"`
	DeleteBranchOnMerge *bool   `json:"delete_branch_after_merge,omitempty"`
	MaintainerEdit      *bool   `json:"maintainer_edit,omitempty"             jsonschema:"let maintainers push to a pull request's branch, unless its author says otherwise"`
	IgnoreWhitespace    *bool   `json:"ignore_whitespace_conflicts,omitempty"`
	TimeTracking        *bool   `json:"time_tracking,omitempty"`
	ContributorsTime    *bool   `json:"only_contributors_time,omitempty"      jsonschema:"let only contributors track time"`
	Dependencies        *bool   `json:"dependencies,omitempty"                jsonschema:"let issues wait on one another"`
	ExternalTracker     *string `json:"external_tracker,omitempty"            jsonschema:"the address of an issue tracker outside Forgejo to use in place of its own; empty to use its own"`
	TrackerFormat       *string `json:"external_tracker_format,omitempty"     jsonschema:"how to link an issue there, with {user}, {repo} and {index}"`
	TrackerStyle        *string `json:"external_tracker_style,omitempty"      jsonschema:"numeric, alphanumeric or regexp"`
	TrackerPattern      *string `json:"external_tracker_pattern,omitempty"    jsonschema:"with style regexp, the pattern an issue's reference matches"`
	ExternalWiki        *string `json:"external_wiki,omitempty"               jsonschema:"the address of a wiki outside Forgejo to use in place of its own; empty to use its own"`
	WikiBranch          *string `json:"wiki_branch,omitempty"`
	WikiEveryone        *bool   `json:"wiki_editable_by_all,omitempty"        jsonschema:"let anyone signed in edit its wiki"`
	MirrorInterval      *string `json:"mirror_interval,omitempty"             jsonschema:"for a pull mirror, how often it is brought up to date, as 8h0m0s; 0 stops it being brought up to date by itself"`
	Prune               *bool   `json:"mirror_prune,omitempty"                jsonschema:"for a pull mirror, remove branches that are gone from where it is mirrored from"`
}

// repoEditBody is the edit Forgejo is sent for the settings given, each weighed against how the repository is now and said in c. It keeps to
// Forgejo's rules: a unit's settings hold only while the unit is on, its own issue tracker's three settings go together or the ones left out are
// switched off, and an outside tracker or wiki is let go by switching the unit on again.
//
//nolint:gocyclo,maintidx // one setting after another, each a branch of its own
func repoEditBody(now *forgejo.Repository, was *repoDetail, f repoEditFields, c *changes) (forgejo.EditRepoOption, error) {
	body := forgejo.EditRepoOption{}
	on := func(now bool, want *bool) bool {
		if want != nil {
			return *want
		}

		return now
	}

	for _, t := range []struct {
		what  string
		now   string
		want  *string
		into  **string
		empty bool
	}{
		{"its name", now.Name, f.Name, &body.Name, false},
		{"its description", now.Description, f.Description, &body.Description, true},
		{"its website", now.Website, f.Website, &body.Website, true},
		{"its default branch", now.DefaultBranch, f.DefaultBranch, &body.DefaultBranch, false},
		{"its wiki branch", now.WikiBranch, f.WikiBranch, &body.WikiBranch, false},
	} {
		if t.want != nil && !t.empty && strings.TrimSpace(*t.want) == "" {
			return body, errors.New(strings.TrimPrefix(t.what, "its ") + " cannot be made empty")
		}
		if c.text(t.what, t.now, t.want) {
			*t.into = new(strings.TrimSpace(*t.want))
		}
	}

	c.choice(now.Private, f.Private, "make it private", "make it public")
	body.Private = changed(now.Private, f.Private)
	c.choice(now.Template, f.Template, "make it a template", "make it no longer a template")
	body.Template = changed(now.Template, f.Template)
	c.choice(now.Archived, f.Archived, "archive it", "take it out of the archive")
	body.Archived = changed(now.Archived, f.Archived)
	for _, t := range []struct {
		what string
		now  bool
		want *bool
		into **bool
	}{
		{"issues", now.HasIssues, f.Issues, &body.HasIssues},
		{"pull requests", now.HasPullRequests, f.Pulls, &body.HasPullRequests},
		{"the wiki", now.HasWiki, f.Wiki, &body.HasWiki},
		{"releases", now.HasReleases, f.Releases, &body.HasReleases},
		{"packages", now.HasPackages, f.Packages, &body.HasPackages},
		{"projects", now.HasProjects, f.Projects, &body.HasProjects},
		{"actions", now.HasActions, f.Actions, &body.HasActions},
	} {
		if c.flag(t.what, t.now, t.want) {
			*t.into = t.want
		}
	}

	if err := repoEditPulls(now, f, c, &body, on(now.HasPullRequests, f.Pulls)); err != nil {
		return body, err
	}
	if err := repoEditIssues(now, was, f, c, &body, on(now.HasIssues, f.Issues)); err != nil {
		return body, err
	}
	if err := repoEditWiki(now, f, c, &body, on(now.HasWiki, f.Wiki)); err != nil {
		return body, err
	}

	if f.MirrorInterval != nil || f.Prune != nil {
		if !now.Mirror {
			return body, errors.New("mirror_interval and mirror_prune are for a pull mirror, and it is none")
		}
		if c.text("how often the mirror is brought up to date", now.MirrorInterval, f.MirrorInterval) {
			body.MirrorInterval = new(strings.TrimSpace(*f.MirrorInterval))
		}
		// Forgejo does not say whether pruning is on, so what is given is sent
		if f.Prune != nil {
			c.choice(!*f.Prune, f.Prune, "remove branches gone from where it is mirrored from", "keep branches gone from where it is mirrored from")
			body.EnablePrune = f.Prune
		}
	}

	return body, nil
}

// repoEditPulls weighs how pull requests are merged, which Forgejo keeps only while they are on. Switched on in the same edit, everything given is
// sent, since what Forgejo answers for pull requests that are off is not what they come back with.
func repoEditPulls(now *forgejo.Repository, f repoEditFields, c *changes, body *forgejo.EditRepoOption, pullsAfter bool) error {
	given := f.MergeCommits != nil || f.Rebase != nil || f.RebaseMerge != nil || f.Squash != nil || f.FastForward != nil || f.RebaseUpdate != nil || f.ManualMerge != nil ||
		f.AutodetectManual != nil || f.DefaultMergeStyle != nil || f.DefaultUpdateStyle != nil || f.DeleteBranchOnMerge != nil || f.MaintainerEdit != nil || f.IgnoreWhitespace != nil
	if !given {
		return nil
	}
	if !pullsAfter {
		return errors.New("how pull requests are merged is kept only while pull requests are on, and they are off: give pulls true with it")
	}
	fresh := !now.HasPullRequests
	was := func(now bool, want *bool) bool {
		if fresh && want != nil {
			return !*want
		}

		return now
	}

	for _, t := range []struct {
		what string
		now  bool
		want *bool
		into **bool
	}{
		{"merging with a merge commit", now.AllowMergeCommits, f.MergeCommits, &body.AllowMergeCommits},
		{"merging by rebase", now.AllowRebase, f.Rebase, &body.AllowRebase},
		{"rebasing and then a merge commit", now.AllowRebaseExplicit, f.RebaseMerge, &body.AllowRebaseExplicit},
		{"squash merging", now.AllowSquashMerge, f.Squash, &body.AllowSquashMerge},
		{"merging by fast-forward only", now.AllowFastForwardOnlyMerge, f.FastForward, &body.AllowFastForwardOnlyMerge},
		{"bringing a branch up to date by rebase", now.AllowRebaseUpdate, f.RebaseUpdate, &body.AllowRebaseUpdate},
	} {
		if c.choice(was(t.now, t.want), t.want, "allow "+t.what, "stop allowing "+t.what) {
			*t.into = t.want
		}
	}
	for _, t := range []struct {
		what string
		now  bool
		want *bool
		into **bool
	}{
		{"deleting a branch when it is merged", now.DefaultDeleteBranchAfterMerge, f.DeleteBranchOnMerge, &body.DefaultDeleteBranchAfterMerge},
		{"maintainers pushing to a pull request's branch", now.DefaultAllowMaintainerEdit, f.MaintainerEdit, &body.DefaultAllowMaintainerEdit},
		{"ignoring whitespace in conflicts", now.IgnoreWhitespaceConflicts, f.IgnoreWhitespace, &body.IgnoreWhitespaceConflicts},
	} {
		if c.flag(t.what, was(t.now, t.want), t.want) {
			*t.into = t.want
		}
	}
	for _, t := range []struct {
		what string
		now  string
		want *string
		into **string
	}{
		{"its default merge style", now.DefaultMergeStyle, f.DefaultMergeStyle, &body.DefaultMergeStyle}, {"its default update style", now.DefaultUpdateStyle, f.DefaultUpdateStyle, &body.DefaultUpdateStyle},
	} {
		base := t.now
		if fresh {
			base = ""
		}
		if c.text(t.what, base, t.want) {
			*t.into = new(strings.TrimSpace(*t.want))
		}
	}

	// Forgejo does not say whether these two are on, so what is given is sent
	if f.ManualMerge != nil {
		c.choice(!*f.ManualMerge, f.ManualMerge, "allow marking a pull request merged by hand", "stop allowing marking a pull request merged by hand")
		body.AllowManualMerge = f.ManualMerge
	}
	if f.AutodetectManual != nil {
		c.choice(!*f.AutodetectManual, f.AutodetectManual, "mark a pull request merged when its commits are found on its base", "stop marking a pull request merged when its commits are found on its base")
		body.AutodetectManualMerge = f.AutodetectManual
	}

	return nil
}

// repoEditIssues weighs the issue tracker: Forgejo's own, whose three settings are sent together since one left out is switched off, or one outside
// Forgejo, which is let go by switching issues on without it.
func repoEditIssues(now *forgejo.Repository, was *repoDetail, f repoEditFields, c *changes, body *forgejo.EditRepoOption, issuesAfter bool) error {
	outsideNow := now.HasIssues && now.ExternalTracker != nil
	outsideGiven := f.ExternalTracker != nil || f.TrackerFormat != nil || f.TrackerStyle != nil || f.TrackerPattern != nil
	ownGiven := f.TimeTracking != nil || f.ContributorsTime != nil || f.Dependencies != nil
	if (outsideGiven || ownGiven) && !issuesAfter {
		return errors.New("the issue tracker's settings are kept only while issues are on, and they are off: give issues true with them")
	}

	outsideAfter := outsideNow && now.HasIssues == issuesAfter
	switch {
	case f.ExternalTracker != nil && strings.TrimSpace(*f.ExternalTracker) == "":
		if f.TrackerFormat != nil || f.TrackerStyle != nil || f.TrackerPattern != nil {
			return errors.New("external_tracker is given empty, which stops using an outside tracker, and its format, style and pattern with it are for one")
		}
		if outsideNow {
			c.line("stop using the issue tracker at %s and use its own", now.ExternalTracker.ExternalTrackerUrl)
			body.HasIssues, outsideAfter = new(true), false
		}
	case outsideGiven:
		ext := forgejo.ExternalTracker{}
		if outsideNow {
			ext = *now.ExternalTracker
		}
		changed := c.text("the outside issue tracker", ext.ExternalTrackerUrl, f.ExternalTracker)
		changed = c.text("the outside tracker's link format", ext.ExternalTrackerFormat, f.TrackerFormat) || changed
		changed = c.text("the outside tracker's style", ext.ExternalTrackerStyle, f.TrackerStyle) || changed
		changed = c.text("the outside tracker's pattern", ext.ExternalTrackerRegexpPattern, f.TrackerPattern) || changed
		for _, t := range []struct {
			given *string
			into  *string
		}{{f.ExternalTracker, &ext.ExternalTrackerUrl}, {f.TrackerFormat, &ext.ExternalTrackerFormat}, {f.TrackerStyle, &ext.ExternalTrackerStyle}, {f.TrackerPattern, &ext.ExternalTrackerRegexpPattern}} {
			if t.given != nil {
				*t.into = strings.TrimSpace(*t.given)
			}
		}
		if ext.ExternalTrackerUrl == "" {
			return errors.New("external_tracker is needed with its format, style or pattern: the address of the issue tracker outside Forgejo")
		}
		if changed {
			body.ExternalTracker, outsideAfter = &ext, true
		}
	}
	if !ownGiven {
		return nil
	}
	if outsideAfter {
		return errors.New("it uses an issue tracker outside Forgejo, so its own tracker's settings do not apply: give external_tracker empty with them to use its own")
	}

	// the tracker Forgejo starts a repository with has all three on, and so does one switched on here
	own := now.HasIssues && now.ExternalTracker == nil && now.InternalTracker != nil
	tracker := forgejo.InternalTracker{}
	sent := false
	for _, t := range []struct {
		what string
		now  bool
		want *bool
		into **bool
	}{
		{"time tracking", was.TimeTracking, f.TimeTracking, &tracker.EnableTimeTracker},
		{"time tracked by contributors only", was.ContributorsTime, f.ContributorsTime, &tracker.AllowOnlyContributorsToTrackTime},
		{"issues depending on one another", was.Dependencies, f.Dependencies, &tracker.EnableIssueDependencies},
	} {
		base := t.now
		if !own {
			base = true
		}
		*t.into = new(base)
		if c.flag(t.what, base, t.want) {
			*t.into, sent = t.want, true
		}
	}
	if sent || !own {
		body.InternalTracker = &tracker
	}

	return nil
}

// repoEditWiki weighs the wiki: Forgejo's own, which anyone signed in may be let edit, or one outside Forgejo, which is let go by switching the wiki
// on without it.
func repoEditWiki(now *forgejo.Repository, f repoEditFields, c *changes, body *forgejo.EditRepoOption, wikiAfter bool) error {
	if (f.ExternalWiki != nil || f.WikiEveryone != nil) && !wikiAfter {
		return errors.New("the wiki's settings are kept only while the wiki is on, and it is off: give wiki true with them")
	}
	outsideNow := now.HasWiki && now.ExternalWiki != nil
	outsideAfter := outsideNow && now.HasWiki == wikiAfter
	if f.ExternalWiki != nil {
		url := strings.TrimSpace(*f.ExternalWiki)
		switch {
		case url == "" && outsideNow:
			c.line("stop using the wiki at %s and use its own", now.ExternalWiki.ExternalWikiUrl)
			body.HasWiki, outsideAfter = new(true), false
		case url != "":
			nowURL := ""
			if outsideNow {
				nowURL = now.ExternalWiki.ExternalWikiUrl
			}
			if c.text("the outside wiki", nowURL, f.ExternalWiki) {
				body.ExternalWiki, outsideAfter = &forgejo.ExternalWiki{ExternalWikiUrl: url}, true
			}
		}
	}
	if f.WikiEveryone != nil {
		if outsideAfter {
			return errors.New("it uses a wiki outside Forgejo, so who may edit its own does not apply: give external_wiki empty with it to use its own")
		}
		if c.choice(now.GloballyEditableWiki, f.WikiEveryone, "let anyone signed in edit the wiki", "let only those who can write to it edit the wiki") {
			body.GloballyEditableWiki = f.WikiEveryone
		}
	}

	return nil
}

// changed is a switch to send: the one wanted when it differs from how it is, and nothing otherwise.
func changed(now bool, want *bool) *bool {
	if want == nil || *want == now {
		return nil
	}

	return want
}
