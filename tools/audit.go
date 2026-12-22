package tools

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"iter"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/go-kt/parallel"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// mostAudited is the most rows of one list an audit reads: the repositories, the users, or the branches of one repository.
const mostAudited = 10000

// auditFinding is one thing an audit found.
type auditFinding struct {
	Kind   string `json:"kind"            jsonschema:"what it is: repository, mirror, push_mirror, run, runner, hook, quota, pull, branch, key, collaborator, user or folder"`
	Repo   string `json:"repo,omitempty"  jsonschema:"the repository it is in, as owner/name"`
	Owner  string `json:"owner,omitempty" jsonschema:"the user or organization it belongs to, for what is not in one repository"`
	Name   string `json:"name"            jsonschema:"which one: a branch, a user, a workflow file, a hook's address, a rule"`
	ID     int64  `json:"id,omitempty"    jsonschema:"its number, which the tools that deal with it take: a pull request's, a run's, a runner's, a hook's or a key's"`
	Check  string `json:"check"           jsonschema:"what was found, as one word that by_check counts"`
	Detail string `json:"detail"          jsonschema:"the same in a sentence, with what it means"`
	Error  string `json:"error,omitempty" jsonschema:"what Forgejo said went wrong, where it said anything"`
}

// auditFailure is something an audit could not read, so that nothing in it was checked.
type auditFailure struct {
	Of    string `json:"of"    jsonschema:"what could not be read: a repository as owner/name, a user or an organization"`
	Error string `json:"error"`
}

// auditOut is what every audit answers with.
type auditOut struct {
	Findings []auditFinding `json:"findings" jsonschema:"what was found, by repository and then by name; cut at limit"`
	pageOut
	ByCheck map[string]int `json:"by_check"         jsonschema:"how many of them are of each check"`
	Checked int            `json:"checked"          jsonschema:"how many things the audit looked at: a total of 0 beside a checked of 0 says nothing was there to look at, not that all is well"`
	Failed  []auditFailure `json:"failed,omitempty" jsonschema:"what could not be read, each with why; nothing in it was checked"`
	Note    string         `json:"note,omitempty"`
}

func newAuditOut() auditOut {
	return auditOut{Findings: []auditFinding{}, ByCheck: map[string]int{}}
}

// found adds a finding to what an audit answers with.
func (o *auditOut) found(f auditFinding) {
	o.Findings = append(o.Findings, f)
	o.ByCheck[f.Check]++
	o.Total++
}

// failed notes something the audit could not read.
func (o *auditOut) failed(of string, err error) {
	o.Failed = append(o.Failed, auditFailure{Of: of, Error: refusal(err).Error()})
}

// noted adds a sentence to the audit's note.
func (o *auditOut) noted(said string) {
	if said == "" {
		return
	}
	if o.Note != "" {
		o.Note += "; "
	}
	o.Note += said
}

// sorted puts the findings in the order every audit answers them in: by repository or owner, then by name.
func (o *auditOut) sorted() {
	slices.SortStableFunc(o.Findings, func(a, b auditFinding) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Repo+a.Owner), strings.ToLower(b.Repo+b.Owner)), strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)))
	})
}

// passedOver says how many repositories an audit could not look into, and why, for its note.
func passedOver(n int, why string) string {
	switch n {
	case 0:
		return ""
	case 1:
		return "1 repository was passed over: " + why
	}

	return fmt.Sprintf("%d repositories were passed over: %s", n, why)
}

// auditScope narrows an audit to one owner's repositories or to one repository.
type auditScope struct {
	Owner string `json:"owner,omitempty" jsonschema:"only the repositories of this user or organization"`
	Repo  any    `json:"repo,omitempty"  jsonschema:"only this repository, as owner/name or its number"`
}

// survey is one audit's question: which repositories, and when. What it reads once - the repositories, the token's user, whether an owner is an
// organization and who is in it - it keeps, so audit_all asks for each once however many audits look at it.
type survey struct {
	r     *registry
	owner string
	repo  *repoRef
	now   time.Time

	reposOnce sync.Once
	repos     []*forgejo.Repository
	reposErr  error

	meOnce sync.Once
	me     *forgejo.User
	meErr  error

	mu      sync.Mutex
	orgs    map[string]bool
	members map[string]map[string]bool
}

// surveyOf is the question a call asks, checked.
func (r *registry) surveyOf(ctx context.Context, in auditScope) (*survey, error) {
	s := &survey{r: r, owner: strings.TrimSpace(in.Owner), now: time.Now(), orgs: map[string]bool{}, members: map[string]map[string]bool{}}
	if in.Repo != nil {
		if s.owner != "" {
			return nil, errors.New("give owner or repo, not both")
		}
		repo, err := r.repoOf(ctx, repoArg{Repo: in.Repo})
		if err != nil {
			return nil, err
		}
		s.repo = &repo
	}

	return s, nil
}

// whole says the audit is of everything the token reaches, not narrowed to an owner or a repository.
func (s *survey) whole() bool { return s.owner == "" && s.repo == nil }

// user is the token's user.
func (s *survey) user(ctx context.Context) (*forgejo.User, error) {
	s.meOnce.Do(func() { s.me, s.meErr = s.r.whoami(ctx) })

	return s.me, s.meErr
}

// admin says the token's user is an administrator of the server.
func (s *survey) admin(ctx context.Context) (bool, error) {
	me, err := s.user(ctx)
	if err != nil {
		return false, err
	}

	return me.IsAdmin, nil
}

// repositories is every repository the audit looks at, by name: the one asked for, an owner's, or with neither every one on the server for an
// administrator and the ones the token's user owns or can reach otherwise.
func (s *survey) repositories(ctx context.Context) ([]*forgejo.Repository, error) {
	s.reposOnce.Do(func() { s.repos, s.reposErr = s.readRepositories(ctx) })

	return s.repos, s.reposErr
}

func (s *survey) readRepositories(ctx context.Context) ([]*forgejo.Repository, error) {
	if s.repo != nil {
		got, err := s.r.repoGet(ctx, *s.repo)
		if err != nil {
			return nil, err
		}

		return []*forgejo.Repository{got}, nil
	}

	var fetch iter.Seq2[forgejo.Repository, error]
	switch {
	case s.owner != "":
		org, err := s.isOrg(ctx, s.owner)
		if err != nil {
			return nil, err
		}
		fetch = s.r.fj.UserListReposEach(ctx, s.owner)
		if org {
			fetch = s.r.fj.OrgListReposEach(ctx, s.owner)
		}
	default:
		admin, err := s.admin(ctx)
		if err != nil {
			return nil, err
		}
		fetch = s.r.fj.UserCurrentListReposEach(ctx)
		if admin {
			fetch = s.r.fj.RepoSearchEach(ctx)
		}
	}
	all, err := everyRow(mostAudited, fetch)
	if err != nil {
		return nil, fmt.Errorf("the repositories could not be listed: %w", refusal(err))
	}

	repos := make([]*forgejo.Repository, 0, len(all))
	for i := range all {
		repos = append(repos, &all[i])
	}
	slices.SortFunc(repos, func(a, b *forgejo.Repository) int {
		return strings.Compare(strings.ToLower(a.FullName), strings.ToLower(b.FullName))
	})

	return repos, nil
}

// isOrg says whether an owner is an organization, asking Forgejo once for each.
func (s *survey) isOrg(ctx context.Context, owner string) (bool, error) {
	key := strings.ToLower(owner)
	s.mu.Lock()
	is, known := s.orgs[key]
	s.mu.Unlock()
	if known {
		return is, nil
	}

	is, err := s.r.isOrg(ctx, owner)
	if err != nil {
		return false, err
	}
	s.mu.Lock()
	s.orgs[key] = is
	s.mu.Unlock()

	return is, nil
}

// inOrg says whether a user is a member of an organization, reading its members once for each.
func (s *survey) inOrg(ctx context.Context, org, user string) (bool, error) {
	key := strings.ToLower(org)
	s.mu.Lock()
	members, known := s.members[key]
	s.mu.Unlock()
	if !known {
		all, err := everyRow(mostAudited, s.r.fj.OrgListMembersEach(ctx, org))
		if err != nil {
			return false, fmt.Errorf("the members of %s could not be listed: %w", org, refusal(err))
		}
		members = map[string]bool{}
		for i := range all {
			members[strings.ToLower(all[i].Login)] = true
		}
		s.mu.Lock()
		s.members[key] = members
		s.mu.Unlock()
	}

	return members[strings.ToLower(user)], nil
}

// answer is what one question about one thing got: its value, or why there is none.
type answer[T, V any] struct {
	Of    T
	Value V
	Err   error
}

// each puts one question to each of a list, a few at a time, and gives the answers in the list's order. One that fails is an answer with its error:
// the others are still asked. Only the call's own end, which leaves the rest unasked, fails the whole.
func each[T, V any](ctx context.Context, items []T, question func(ctx context.Context, item T) (V, error)) ([]answer[T, V], error) {
	answers := make([]answer[T, V], len(items))
	if err := parallel.Each(ctx, len(items), askAtOnce, func(ctx context.Context, i int) error {
		value, err := question(ctx, items[i])
		answers[i] = answer[T, V]{Of: items[i], Value: value, Err: err}

		return nil
	}); err != nil {
		return nil, fmt.Errorf("the audit was cut short: %w", err)
	}

	return answers, nil
}

// ownerName is a repository's owner and name, as Forgejo's paths take them.
func ownerName(repo *forgejo.Repository) (owner, name string) {
	owner, name, _ = strings.Cut(repo.FullName, "/")

	return owner, name
}

// administered says the token's user may administer a repository, which Forgejo asks of whoever reads its hooks, keys, mirrors and rules.
func administered(repo *forgejo.Repository) bool {
	return repo.Permissions != nil && repo.Permissions.Admin
}

// set says a time is one Forgejo has, rather than its empty value or the start of 1970.
func set(t forgejo.Time) bool { return !t.IsZero() && t.Unix() > 0 }

// ago says how long before now a time was, in words: 40 minutes ago, 5 hours ago, 12 days ago.
func ago(t, now time.Time) string {
	if now.Sub(t) < time.Minute {
		return "a moment ago"
	}

	return span(now.Sub(t)) + " ago"
}

// span says how long something lasted, in words: 40 minutes, 5 hours, 12 days.
func span(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "less than a minute"
	case d < time.Hour:
		return several(int(d.Minutes()), "minute")
	case d < 48*time.Hour:
		return several(int(d.Hours()), "hour")
	}

	return several(int(d.Hours()/24), "day")
}

// olderThan says a time is set and more than days before now.
func olderThan(t forgejo.Time, now time.Time, days int) bool {
	return set(t) && now.Sub(t.Time) > time.Duration(days)*24*time.Hour
}

// bytesWords says a size in words: 512 bytes, 1.5 KiB, 2.0 GiB.
func bytesWords(n int64) string {
	const unit = 1024
	if n < unit {
		return several(int(n), "byte")
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}

	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// audit is one audit: its tool, and how it is run.
type audit struct {
	name        string
	description string
	// scoped says it looks at repositories, and can be narrowed to one owner's or to one
	scoped bool
	// days is how many days is too long, unless a call says, for an audit that judges how long something has been left; 0 for one that does not
	days int
	run  func(ctx context.Context, s *survey, days int) (auditOut, error)
}

// audits is every audit, in the order audit_all runs and lists them: what is broken now first, then what is at risk, then what is only untidy.
func (r *registry) audits() []audit {
	return []audit{
		{name: "audit_mirrors", scoped: true, run: r.auditMirrors, description: "Find the mirrors that have stopped working: mirror_behind (a pull mirror not brought up to date for three of its intervals and at least a day, most likely because its address or sign-in no longer works), mirror_sync_off (a pull mirror set never to be brought up to date by itself) and push_mirror_failing (a push mirror whose last push failed, with what Forgejo said). Push mirrors are seen only in repositories the token's user administers. The mirrors toolset tries one again; repo_get shows what a pull mirror copies."},
		{name: "audit_actions", scoped: true, run: r.auditActions, description: "Find what is wrong with Actions: workflow_failing (the latest run of a workflow on the default branch failed), run_waiting (a run has waited more than an hour for a runner, most likely because none online takes its labels), run_needs_approval (a run from a fork's pull request waits more than an hour for someone to approve it) and runner_offline (a runner that is not connected). Runners are those of the repository or owner asked about, or with neither every runner of the server for an administrator and the token's user's own otherwise. The actions toolset lists runs and their jobs, and removes a runner."},
		{name: "audit_hooks", scoped: true, run: r.auditHooks, description: "Find the webhooks that send nothing or send it in the open: hook_off (switched off, so nothing is sent to it) and hook_plain_http (it sends over plain http to another machine, where what it sends can be read on the way). The hooks of the repositories the token's user administers are looked at, and of the owner asked about; with neither, also the token's user's own, its organizations' and for an administrator the server's. The hooks toolset switches one on, changes its address or removes it."},
		{name: "audit_quota", scoped: true, run: r.auditQuota, description: "Find who has run out of storage, or nearly has: over_quota (a quota rule's limit is reached and no other group allows more, so Forgejo refuses what would add to it, such as a push or an upload) and near_quota (90% of a rule's limit is used). It looks at the owner asked about, or the owner of the repository asked about; with neither, every user and organization for an administrator, and otherwise the token's user and its organizations. Nothing is found when quotas are off. The quota toolset lists what takes the space, and gives more."},
		{name: "audit_pulls", scoped: true, days: 90, run: r.auditPulls, description: "Find the open pull requests that are stuck: not_mergeable (it cannot be merged as it is: its branch conflicts with the one it goes into, or there is nothing left to merge) and stale_pull (nothing has happened on it for days, 90 unless given). Archived repositories are passed over. The pulls toolset brings a branch up to date, merges or closes one."},
		{name: "audit_protections", scoped: true, run: r.auditProtections, description: "Find the repositories whose default branch no protection rule covers: default_branch_unprotected, where anyone who can write may push to it, rewrite its history and delete it. Archived and empty repositories, forks and mirrors are passed over, and so are the repositories the token's user does not administer, as only their administrators see their rules. The protections toolset protects a branch."},
		{name: "audit_access", scoped: true, run: r.auditAccess, description: "Find access to repositories that is worth a second look: deploy_key_writes (a deploy key that can push, so whoever holds it can change the code), collaborator_admin (a collaborator who may administer the repository: its settings, hooks and who else may reach it) and outside_collaborator (someone who is not a member of the organization owning the repository, given access to it directly). Only the repositories the token's user administers are looked at. Each finding is something to have decided, not necessarily a fault. The repo-access toolset changes or removes access."},
		{name: "audit_users", days: 365, run: r.auditUsers, description: "Find the accounts of the server that are worth a second look, for an administrator's token: admin (an administrator, who can do anything on the server), not_activated (an account that cannot sign in until it is activated), never_signed_in (made more than days ago, 365 unless given, and never signed in on the web) and dormant (last signed in on the web more than days ago). An account used only with tokens, such as one for a build, never signs in on the web and is found too. Accounts barred from signing in are passed over for the last two. The admin toolset changes or removes an account."},
		{name: "audit_repos", scoped: true, days: 365, run: r.auditRepos, description: "Find repositories that look abandoned: empty (made more than a week ago and never pushed to), untouched (nothing has changed in it for days, 365 unless given; archived ones and mirrors are passed over) and, for an administrator, unadopted (a repository on the server's disk that Forgejo does not know of). The repos toolset archives or deletes a repository; the admin toolset takes on or removes an unadopted one."},
		{name: "audit_branches", scoped: true, days: 180, run: r.auditBranches, description: "Find branches that look forgotten: stale_branch, a branch other than the default whose last commit is more than days old, 180 unless given. Protected branches are passed over, and so are archived and empty repositories and mirrors. Whether its commits are already in the default branch is not checked: the code toolset compares the two, and deletes a branch."},
	}
}

// auditRow is one audit as audit_all answers with it.
type auditRow struct {
	Audit    string         `json:"audit"              jsonschema:"the audit's tool: call it for the findings behind the count"`
	Findings int            `json:"findings"`
	ByCheck  map[string]int `json:"by_check,omitempty" jsonschema:"how many of them are of each check"`
	Checked  int            `json:"checked"            jsonschema:"how many things the audit looked at"`
	Failed   int            `json:"failed,omitempty"   jsonschema:"how many things it could not read: its count is short by whatever is in them"`
	Took     float64        `json:"took_s"             jsonschema:"how long the audit took, in seconds"`
	Error    string         `json:"error,omitempty"    jsonschema:"why the audit could not be run at all"`
	Note     string         `json:"note,omitempty"`
}

func registerAuditTools(r *registry) {
	type auditIn struct {
		auditScope
		pageArg
	}
	type auditDaysIn struct {
		auditScope

		Days int `json:"days,omitempty" jsonschema:"how many days is too long, as the description says; its default is there too"`
		pageArg
	}
	type serverDaysIn struct {
		Days int `json:"days,omitempty" jsonschema:"how many days is too long, as the description says; its default is there too"`
		pageArg
	}

	all := r.audits()
	for i := range all {
		a := &all[i]
		asked := func(ctx context.Context, scope auditScope, days int, page pageArg) (auditOut, error) {
			if days < 0 {
				return auditOut{}, fmt.Errorf("days is %d: it is 1 or more, or left out for %d", days, a.days)
			}
			s, err := r.surveyOf(ctx, scope)
			if err != nil {
				return auditOut{}, err
			}
			out, err := a.run(ctx, s, cmp.Or(days, a.days))
			if err != nil {
				return auditOut{}, err
			}
			out.sorted()
			out.Findings, out.pageOut = mcpregistry.Page(out.Findings, page)
			if out.NextOffset > 0 {
				out.noted(fmt.Sprintf("%d of %d findings: offset %d has the next", len(out.Findings), out.Total, out.NextOffset))
			}

			return out, nil
		}

		switch {
		case a.scoped && a.days > 0:
			add(r, readTool, &mcp.Tool{Name: a.name, Description: a.description}, func(ctx context.Context, _ *mcp.CallToolRequest, in auditDaysIn) (*mcp.CallToolResult, auditOut, error) {
				out, err := asked(ctx, in.auditScope, in.Days, in.pageArg)

				return nil, out, err
			})
		case a.scoped:
			add(r, readTool, &mcp.Tool{Name: a.name, Description: a.description}, func(ctx context.Context, _ *mcp.CallToolRequest, in auditIn) (*mcp.CallToolResult, auditOut, error) {
				out, err := asked(ctx, in.auditScope, 0, in.pageArg)

				return nil, out, err
			})
		default:
			add(r, readTool, &mcp.Tool{Name: a.name, Description: a.description}, func(ctx context.Context, _ *mcp.CallToolRequest, in serverDaysIn) (*mcp.CallToolResult, auditOut, error) {
				out, err := asked(ctx, auditScope{}, in.Days, in.pageArg)

				return nil, out, err
			})
		}
	}

	type auditAllOut struct {
		Audits []auditRow `json:"audits"         jsonschema:"every audit with what it counted, what is broken now first"`
		Total  int        `json:"total"          jsonschema:"the findings of every audit added up"`
		Note   string     `json:"note,omitempty"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "audit_all",
		Description: "Run every audit over everything the token reaches, or over one owner's repositories or one repository, and give only the counts, so one call says where things need attention: start here, then call the audit whose count is not zero for its findings. The audits, what is broken now first: audit_mirrors, audit_actions, audit_hooks, audit_quota, audit_pulls, audit_protections, audit_access, audit_users, audit_repos and audit_branches, each with its own default for how long is too long. The repositories are listed once for all of them, and each repository is asked a few questions, so a server with many takes a while. It only reads.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in auditScope) (*mcp.CallToolResult, auditAllOut, error) {
		s, err := r.surveyOf(ctx, in)
		if err != nil {
			return nil, auditAllOut{}, err
		}

		out := auditAllOut{Audits: make([]auditRow, 0, len(all))}
		for i := range all {
			row := auditRow{Audit: all[i].name}
			if !all[i].scoped && !s.whole() {
				row.Note = "it looks at the whole server, so it is not run for one owner or repository"
				out.Audits = append(out.Audits, row)

				continue
			}

			began := time.Now()
			found, err := all[i].run(ctx, s, all[i].days)
			row.Took = math.Round(time.Since(began).Seconds()*100) / 100
			if err != nil {
				if ctx.Err() != nil {
					return nil, auditAllOut{}, err
				}
				row.Error = err.Error()
				out.Audits = append(out.Audits, row)

				continue
			}
			row.Findings, row.ByCheck, row.Checked, row.Failed, row.Note = found.Total, found.ByCheck, found.Checked, len(found.Failed), found.Note
			out.Audits = append(out.Audits, row)
			out.Total += found.Total
		}
		failed := 0
		for _, row := range out.Audits {
			if row.Error != "" || row.Failed > 0 {
				failed++
			}
		}
		if failed > 0 {
			out.Note = several(failed, "audit") + " could not look at everything: its count says nothing about what it could not read"
		}

		return nil, out, nil
	})
}
