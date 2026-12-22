package tools

import (
	"cmp"
	"context"
	"fmt"
	"iter"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/pandorest/client"
)

// auditMirrors finds pull mirrors that are not brought up to date and push mirrors whose last push failed.
func (r *registry) auditMirrors(ctx context.Context, s *survey, _ int) (auditOut, error) {
	repos, err := s.repositories(ctx)
	if err != nil {
		return auditOut{}, err
	}

	out := newAuditOut()
	var pushing []*forgejo.Repository
	unadministered := 0
	for _, repo := range repos {
		if repo.Mirror {
			out.Checked++
			if f, found := pullMirrorFlaw(repo, s.now); found {
				out.found(f)
			}
		}
		switch {
		case repo.Empty:
		case !administered(repo):
			unadministered++
		default:
			pushing = append(pushing, repo)
		}
	}

	answers, err := each(ctx, pushing, func(ctx context.Context, repo *forgejo.Repository) ([]forgejo.PushMirror, error) {
		owner, name := ownerName(repo)

		return everyRow(mostAudited, r.fj.RepoListPushMirrorsEach(ctx, owner, name))
	})
	if err != nil {
		return auditOut{}, err
	}
	for _, a := range answers {
		if a.Err != nil {
			out.failed(a.Of.FullName, a.Err)

			continue
		}
		for _, m := range a.Value {
			out.Checked++
			if m.LastError == "" {
				continue
			}
			tried := ""
			if set(m.LastUpdate) {
				tried = ", " + ago(m.LastUpdate.Time, s.now)
			}
			// Forgejo says the same once for each try, a line each
			said, _, _ := strings.Cut(strings.TrimSpace(m.LastError), "\n")
			out.found(auditFinding{Kind: "push_mirror", Repo: a.Of.FullName, Name: m.RemoteName, Check: "push_mirror_failing", Detail: fmt.Sprintf("its last push to %s failed%s, so what changes here is not reaching it", hookURL("", m.RemoteAddress), tried), Error: said})
		}
	}
	out.noted(passedOver(unadministered, "only a repository's administrators see its push mirrors"))

	return out, nil
}

// pullMirrorFlaw is what is wrong with a pull mirror, if anything: one that is never brought up to date by itself, or has not been for long.
func pullMirrorFlaw(repo *forgejo.Repository, now time.Time) (auditFinding, bool) {
	f := auditFinding{Kind: "mirror", Repo: repo.FullName, Name: repo.FullName}
	every, err := time.ParseDuration(repo.MirrorInterval)
	if err != nil || every <= 0 {
		f.Check, f.Detail = "mirror_sync_off", fmt.Sprintf("it is set never to be brought up to date by itself (its interval is %q), so it stays as it was when last brought up to date by hand", repo.MirrorInterval)

		return f, true
	}

	late := max(3*every, 24*time.Hour)
	switch {
	case !set(repo.MirrorUpdated):
		if !set(repo.CreatedAt) || now.Sub(repo.CreatedAt.Time) < late {
			return f, false
		}
		f.Check, f.Detail = "mirror_behind", fmt.Sprintf("it has never been brought up to date since it was made, %s, though it is set to be every %s: most likely its address or sign-in does not work", ago(repo.CreatedAt.Time, now), every)
	case now.Sub(repo.MirrorUpdated.Time) > late:
		f.Check, f.Detail = "mirror_behind", fmt.Sprintf("it was last brought up to date %s, though it is set to be every %s: the tries since failed, most likely because its address or sign-in no longer works", ago(repo.MirrorUpdated.Time, now), every)
	default:
		return f, false
	}

	return f, true
}

// auditActions finds failing workflows, runs nothing takes, and runners that are not connected.
func (r *registry) auditActions(ctx context.Context, s *survey, _ int) (auditOut, error) {
	repos, err := s.repositories(ctx)
	if err != nil {
		return auditOut{}, err
	}

	var running []*forgejo.Repository
	for _, repo := range repos {
		if repo.HasActions && !repo.Archived && !repo.Empty {
			running = append(running, repo)
		}
	}
	type runs struct{ onDefault, waiting []forgejo.ActionRun }
	answers, err := each(ctx, running, func(ctx context.Context, repo *forgejo.Repository) (runs, error) {
		owner, name := ownerName(repo)
		page, size := 1, forgejoPage
		latest, gerr := r.fj.ListActionRuns(ctx, owner, name, forgejo.ListActionRunsOptions{Ref: "refs/heads/" + repo.DefaultBranch, Page: &page, Limit: &size})
		if gerr != nil {
			return runs{}, gerr
		}
		waiting, gerr := r.fj.ListActionRuns(ctx, owner, name, forgejo.ListActionRunsOptions{Status: []string{"waiting", "blocked"}, Page: &page, Limit: &size})
		if gerr != nil {
			return runs{}, gerr
		}
		var got runs
		if latest.Answer != nil {
			got.onDefault = latest.Answer.WorkflowRuns
		}
		if waiting.Answer != nil {
			got.waiting = waiting.Answer.WorkflowRuns
		}

		return got, nil
	})
	if err != nil {
		return auditOut{}, err
	}

	out := newAuditOut()
	for _, a := range answers {
		if a.Err != nil {
			out.failed(a.Of.FullName, a.Err)

			continue
		}
		// the runs come newest first, so the first of each workflow is its latest
		seen := map[string]bool{}
		for _, run := range a.Value.onDefault {
			if seen[run.WorkflowId] {
				continue
			}
			seen[run.WorkflowId] = true
			out.Checked++
			if run.Status == "failure" {
				out.found(auditFinding{Kind: "run", Repo: a.Of.FullName, Name: run.WorkflowId, ID: run.IndexInRepo, Check: "workflow_failing", Detail: fmt.Sprintf("its latest run on %s, number %d, made %s, failed", a.Of.DefaultBranch, run.IndexInRepo, ago(run.Created.Time, s.now))})
			}
		}
		for _, run := range a.Value.waiting {
			out.Checked++
			if !set(run.Created) || s.now.Sub(run.Created.Time) < time.Hour {
				continue
			}
			f := auditFinding{Kind: "run", Repo: a.Of.FullName, Name: run.WorkflowId, ID: run.IndexInRepo}
			if run.NeedApproval {
				f.Check, f.Detail = "run_needs_approval", fmt.Sprintf("run %d, from a fork's pull request, has waited %s for someone who may write to the repository to approve it", run.IndexInRepo, span(s.now.Sub(run.Created.Time)))
			} else {
				f.Check, f.Detail = "run_waiting", fmt.Sprintf("run %d has waited %s for a runner to take it: most likely no runner online takes its labels", run.IndexInRepo, span(s.now.Sub(run.Created.Time)))
			}
			out.found(f)
		}
	}

	runners, of, err := r.auditedRunners(ctx, s)
	switch {
	case client.IsForbidden(err):
		out.noted(fmt.Sprintf("the runners of %s were not looked at: the token's user may not see them", of))
	case err != nil:
		out.failed("the runners of "+of, err)
	}
	for _, runner := range runners {
		out.Checked++
		if runner.Status == "offline" {
			takes := "it has no labels"
			if len(runner.Labels) > 0 {
				takes = "it takes " + strings.Join(runner.Labels, ", ")
			}
			f := auditFinding{Kind: "runner", Name: runner.Name, ID: runner.Id, Check: "runner_offline", Detail: "it is not connected, so the jobs only it would take wait; " + takes}
			// one of the server's or the token's user's is named by its id alone, which action_runner_delete takes with instance or mine
			switch {
			case s.repo != nil:
				f.Repo = of
			case s.owner != "":
				f.Owner = of
			}
			out.found(f)
		}
	}

	return out, nil
}

// auditedRunners is the runners an Actions audit looks at, and whose they are: the repository's or the owner's asked about, or with neither every
// one of the server for an administrator and the token's user's own otherwise. Another user's runners only that user sees, so none are read.
func (r *registry) auditedRunners(ctx context.Context, s *survey) ([]forgejo.ActionRunner, string, error) {
	var fetch iter.Seq2[forgejo.ActionRunner, error]
	var of string
	switch {
	case s.repo != nil:
		of = s.repo.String()
		fetch = r.fj.GetRepoRunnersEach(ctx, s.repo.Owner, s.repo.Name)
	case s.owner != "":
		of = s.owner
		org, err := s.isOrg(ctx, s.owner)
		if err != nil {
			return nil, of, err
		}
		me, err := s.user(ctx)
		if err != nil {
			return nil, of, err
		}
		switch {
		case org:
			fetch = r.fj.GetOrgRunnersEach(ctx, s.owner)
		case strings.EqualFold(me.Login, s.owner):
			fetch = r.fj.GetUserRunnersEach(ctx)
		default:
			return nil, of, nil
		}
	default:
		admin, err := s.admin(ctx)
		if err != nil {
			return nil, "the server", err
		}
		of = "the token's user"
		fetch = r.fj.GetUserRunnersEach(ctx)
		if admin {
			of = "the server"
			fetch = r.fj.GetAdminRunnersEach(ctx)
		}
	}
	runners, err := everyRow(mostAudited, fetch)

	return runners, of, err
}

// hookSource is somewhere besides a repository that has webhooks: a user, an organization, or the server.
type hookSource struct {
	of    string
	owner string
	list  func(ctx context.Context) iter.Seq2[forgejo.Hook, error]
}

// auditHooks finds webhooks that are switched off or send over plain http.
func (r *registry) auditHooks(ctx context.Context, s *survey, _ int) (auditOut, error) {
	repos, err := s.repositories(ctx)
	if err != nil {
		return auditOut{}, err
	}

	out := newAuditOut()
	var mine []*forgejo.Repository
	unadministered := 0
	for _, repo := range repos {
		if administered(repo) {
			mine = append(mine, repo)
		} else {
			unadministered++
		}
	}
	answers, err := each(ctx, mine, func(ctx context.Context, repo *forgejo.Repository) ([]forgejo.Hook, error) {
		owner, name := ownerName(repo)

		return everyRow(mostAudited, r.fj.RepoListHooksEach(ctx, owner, name))
	})
	if err != nil {
		return auditOut{}, err
	}
	for _, a := range answers {
		if a.Err != nil {
			out.failed(a.Of.FullName, a.Err)

			continue
		}
		for i := range a.Value {
			out.Checked++
			hookFlaws(&out, &a.Value[i], auditFinding{Kind: "hook", Repo: a.Of.FullName})
		}
	}
	out.noted(passedOver(unadministered, "only a repository's administrators see its hooks"))

	places, err := r.hookSources(ctx, s)
	if err != nil {
		out.failed("the hooks of the owners", err)

		return out, nil
	}
	found, err := each(ctx, places, func(ctx context.Context, p hookSource) ([]forgejo.Hook, error) {
		return everyRow(mostAudited, p.list(ctx))
	})
	if err != nil {
		return auditOut{}, err
	}
	unseen := 0
	for _, a := range found {
		switch {
		case client.IsForbidden(a.Err):
			unseen++
		case a.Err != nil:
			out.failed("the hooks of "+a.Of.of, a.Err)
		default:
			for i := range a.Value {
				out.Checked++
				hookFlaws(&out, &a.Value[i], auditFinding{Kind: "hook", Owner: a.Of.owner})
			}
		}
	}
	if unseen > 0 {
		out.noted(fmt.Sprintf("the hooks of %s were not looked at: only an organization's owners see them", several(unseen, "organization")))
	}

	return out, nil
}

// hookSources is where else an audit of hooks looks: the owner asked about, or with neither the token's user, its organizations and for an
// administrator every organization and the server.
func (r *registry) hookSources(ctx context.Context, s *survey) ([]hookSource, error) {
	orgPlace := func(org string) hookSource {
		return hookSource{of: org, owner: org, list: func(ctx context.Context) iter.Seq2[forgejo.Hook, error] {
			return r.fj.OrgListHooksEach(ctx, org)
		}}
	}
	if s.repo != nil {
		return nil, nil
	}
	me, err := s.user(ctx)
	if err != nil {
		return nil, err
	}
	minePlace := hookSource{of: me.Login, owner: me.Login, list: func(ctx context.Context) iter.Seq2[forgejo.Hook, error] {
		return r.fj.UserListHooksEach(ctx)
	}}
	if s.owner != "" {
		org, gerr := s.isOrg(ctx, s.owner)
		switch {
		case gerr != nil:
			return nil, gerr
		case org:
			return []hookSource{orgPlace(s.owner)}, nil
		case strings.EqualFold(me.Login, s.owner):
			return []hookSource{minePlace}, nil
		}

		return nil, nil
	}

	places := []hookSource{minePlace}
	orgs, err := everyRow(mostAudited, r.orgsOf(ctx, me))
	if err != nil {
		return nil, fmt.Errorf("the organizations could not be listed: %w", err)
	}
	for i := range orgs {
		places = append(places, orgPlace(orgs[i].Name))
	}
	if me.IsAdmin {
		places = append(places, hookSource{of: "the server", list: func(ctx context.Context) iter.Seq2[forgejo.Hook, error] {
			return r.fj.AdminListHooksEach(ctx)
		}})
	}

	return places, nil
}

// hookFlaws adds what is wrong with a webhook to an audit: switched off, or sending over plain http to another machine.
func hookFlaws(out *auditOut, h *forgejo.Hook, where auditFinding) {
	where.Name, where.ID = hookURL(h.Type, h.Url), h.Id
	if where.Repo == "" && where.Owner == "" {
		where.Detail = "a hook of the server's own: "
	}
	if !h.Active {
		f := where
		f.Check, f.Detail = "hook_off", f.Detail+"it is switched off, so nothing is sent to it"
		out.found(f)
	}
	if u, err := url.Parse(h.Url); err == nil && strings.EqualFold(u.Scheme, "http") && !loopback(u.Hostname()) {
		f := where
		f.Check, f.Detail = "hook_plain_http", f.Detail+fmt.Sprintf("it sends to %s over plain http, so what it sends, and anything it is signed with, can be read on the way", u.Hostname())
		out.found(f)
	}
}

// loopback says a host is this machine itself, which plain http to does not leave.
func loopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)

	return ip != nil && ip.IsLoopback()
}

// quotaParent is the kind of storage each kind counts towards, as Forgejo goes up them to find a rule that holds it.
var quotaParent = map[string]string{
	"size:git:all": "size:all", "size:git:lfs": "size:git:all", "size:repos:all": "size:git:all", "size:repos:public": "size:repos:all", "size:repos:private": "size:repos:all",
	"size:assets:all": "size:all", "size:assets:attachments:all": "size:assets:all", "size:assets:attachments:issues": "size:assets:attachments:all",
	"size:assets:attachments:releases": "size:assets:attachments:all", "size:assets:artifacts": "size:assets:all", "size:assets:packages:all": "size:assets:all", "size:assets:wiki": "size:assets:all",
}

// quotaUse is how much of a kind of storage is used, added up as Forgejo adds it up; it counts nothing for a wiki.
func quotaUse(used *forgejo.QuotaUsed, subject string) int64 {
	var size forgejo.QuotaUsedSize
	if used != nil && used.Size != nil {
		size = *used.Size
	}
	repos := deref(size.Repos)
	var lfs, artifacts, packages, issues, releases int64
	if size.Git != nil {
		lfs = size.Git.LFS
	}
	if a := size.Assets; a != nil {
		artifacts = a.Artifacts
		if a.Packages != nil {
			packages = a.Packages.All
		}
		if a.Attachments != nil {
			issues, releases = a.Attachments.Issues, a.Attachments.Releases
		}
	}
	attachments := issues + releases
	assets := attachments + artifacts + packages
	git := lfs + repos.Public + repos.Private

	return map[string]int64{
		"size:all": git + assets, "size:repos:all": repos.Public + repos.Private, "size:repos:public": repos.Public, "size:repos:private": repos.Private, "size:git:all": git, "size:git:lfs": lfs,
		"size:assets:all": assets, "size:assets:attachments:all": attachments, "size:assets:attachments:issues": issues, "size:assets:attachments:releases": releases,
		"size:assets:artifacts": artifacts, "size:assets:packages:all": packages,
	}[subject]
}

// ruleSum is what a rule counts: the storage of each of its kinds, added up.
func ruleSum(rule *forgejo.QuotaRuleInfo, used *forgejo.QuotaUsed) int64 {
	var sum int64
	for _, subject := range rule.Subjects {
		sum += quotaUse(used, subject)
	}

	return sum
}

// quotaAllows says whether Forgejo lets more of a kind of storage in: a group whose rules speak for it, or for a kind it counts towards, has to let
// it in by every one of those rules, and one such group is enough. It is Forgejo's own reckoning, so an audit finds what Forgejo would refuse.
func quotaAllows(groups []forgejo.QuotaGroup, used *forgejo.QuotaUsed, subject string) bool {
	for _, g := range groups {
		speaks, lets := false, true
		for i := range g.Rules {
			rule := &g.Rules[i]
			for kind := subject; kind != ""; kind = quotaParent[kind] {
				if slices.Contains(rule.Subjects, kind) {
					speaks = true
					lets = lets && (rule.Limit == -1 || ruleSum(rule, used) < rule.Limit)

					break
				}
			}
		}
		if speaks && lets {
			return true
		}
	}

	return false
}

// quotaSubject is a user or organization whose storage an audit reads.
type quotaSubject struct {
	name string
	read func(ctx context.Context) (*forgejo.QuotaInfo, error)
}

// auditQuota finds users and organizations whose storage is at or near a quota rule's limit.
func (r *registry) auditQuota(ctx context.Context, s *survey, _ int) (auditOut, error) {
	out := newAuditOut()
	if _, err := r.fj.UserGetQuota(ctx); client.IsNotFound(err) {
		out.Note = "quotas are not switched on in this server's settings, so nothing holds anyone's storage"

		return out, nil
	} else if err != nil {
		return auditOut{}, fmt.Errorf("the token's user's storage could not be read: %w", refusal(err))
	}

	subjects, err := r.quotaSubjects(ctx, s)
	if err != nil {
		return auditOut{}, err
	}
	answers, err := each(ctx, subjects, func(ctx context.Context, q quotaSubject) (*forgejo.QuotaInfo, error) { return q.read(ctx) })
	if err != nil {
		return auditOut{}, err
	}
	ungrouped := 0
	for _, a := range answers {
		if a.Err != nil {
			out.failed(a.Of.name, a.Err)

			continue
		}
		out.Checked++
		if a.Value == nil || len(a.Value.Groups) == 0 {
			ungrouped++

			continue
		}
		quotaFlaws(&out, a.Of.name, a.Value)
	}
	if ungrouped > 0 {
		them := fmt.Sprintf("%d of them are", ungrouped)
		if ungrouped == 1 {
			them = "1 of them is"
		}
		out.noted(them + " in no quota group, so the server's default limit holds them, which Forgejo does not show")
	}

	return out, nil
}

// quotaFlaws adds each of a user's or organization's quota rules that is at its limit, or near it, to an audit.
func quotaFlaws(out *auditOut, name string, q *forgejo.QuotaInfo) {
	seen := map[string]bool{}
	for _, g := range q.Groups {
		for i := range g.Rules {
			rule := &g.Rules[i]
			// Forgejo names rules only to an administrator; an unnamed one is told apart by what it holds
			key := rule.Name
			if key == "" {
				key = fmt.Sprint(rule.Limit, rule.Subjects)
			}
			if seen[key] || rule.Limit < 0 {
				continue
			}
			seen[key] = true
			sum := ruleSum(rule, q.Used)
			kinds := strings.Join(rule.Subjects, ", ")
			which := "a rule of one of its quota groups"
			if rule.Name != "" {
				which = fmt.Sprintf("the rule %s of the group %s", rule.Name, g.Name)
			}
			f := auditFinding{Kind: "quota", Owner: name, Name: cmp.Or(rule.Name, kinds)}
			switch {
			case sum >= rule.Limit && slices.ContainsFunc(rule.Subjects, func(s string) bool { return !quotaAllows(q.Groups, q.Used, s) }):
				f.Check, f.Detail = "over_quota", fmt.Sprintf("it uses %s of %s, where %s allows %s: Forgejo refuses whatever would add to it", bytesWords(sum), kinds, which, bytesWords(rule.Limit))
			case rule.Limit > 0 && sum < rule.Limit && sum*10 >= rule.Limit*9:
				f.Check, f.Detail = "near_quota", fmt.Sprintf("it uses %s of %s, %d%% of the %s %s allows", bytesWords(sum), kinds, sum*100/rule.Limit, bytesWords(rule.Limit), which)
			default:
				continue
			}
			out.found(f)
		}
	}
}

// quotaSubjects is whose storage an audit of quotas reads: the owner asked about or the owner of the repository asked about, or with neither every
// user and organization for an administrator and the token's user and its organizations otherwise.
func (r *registry) quotaSubjects(ctx context.Context, s *survey) ([]quotaSubject, error) {
	me, err := s.user(ctx)
	if err != nil {
		return nil, err
	}
	orgSubject := func(org string) quotaSubject {
		return quotaSubject{name: org, read: func(ctx context.Context) (*forgejo.QuotaInfo, error) {
			got, gerr := r.fj.OrgGetQuota(ctx, org)

			return got.Answer, gerr
		}}
	}
	userSubject := func(user string) quotaSubject {
		return quotaSubject{name: user, read: func(ctx context.Context) (*forgejo.QuotaInfo, error) {
			// a user's own quota leaves out the names of its rules and groups, which an administrator sees by asking for it as anyone else's
			if strings.EqualFold(user, me.Login) && !me.IsAdmin {
				got, gerr := r.fj.UserGetQuota(ctx)

				return got.Answer, gerr
			}
			got, gerr := r.fj.AdminGetUserQuota(ctx, user)

			return got.Answer, gerr
		}}
	}

	owner := s.owner
	if s.repo != nil {
		owner = s.repo.Owner
	}
	if owner != "" {
		org, gerr := s.isOrg(ctx, owner)
		if gerr != nil {
			return nil, gerr
		}
		if org {
			return []quotaSubject{orgSubject(owner)}, nil
		}

		return []quotaSubject{userSubject(owner)}, nil
	}

	subjects := []quotaSubject{userSubject(me.Login)}
	if me.IsAdmin {
		users, lerr := everyRow(mostAudited, r.fj.AdminSearchUsersEach(ctx))
		if lerr != nil {
			return nil, fmt.Errorf("the users could not be listed: %w", refusal(lerr))
		}
		for i := range users {
			if !strings.EqualFold(users[i].Login, me.Login) {
				subjects = append(subjects, userSubject(users[i].Login))
			}
		}
	}
	orgs, err := everyRow(mostAudited, r.orgsOf(ctx, me))
	if err != nil {
		return nil, fmt.Errorf("the organizations could not be listed: %w", refusal(err))
	}
	for i := range orgs {
		subjects = append(subjects, orgSubject(orgs[i].Name))
	}

	return subjects, nil
}

// auditPulls finds open pull requests that cannot be merged, or that nobody has touched for days.
func (r *registry) auditPulls(ctx context.Context, s *survey, days int) (auditOut, error) {
	repos, err := s.repositories(ctx)
	if err != nil {
		return auditOut{}, err
	}

	var open []*forgejo.Repository
	for _, repo := range repos {
		if repo.HasPullRequests && repo.OpenPrCounter > 0 && !repo.Archived {
			open = append(open, repo)
		}
	}
	answers, err := each(ctx, open, func(ctx context.Context, repo *forgejo.Repository) ([]forgejo.PullRequest, error) {
		owner, name := ownerName(repo)

		return everyRow(mostAudited, r.fj.RepoListPullRequestsEach(ctx, owner, name, forgejo.RepoListPullRequestsOptions{State: "open"}))
	})
	if err != nil {
		return auditOut{}, err
	}

	out := newAuditOut()
	for _, a := range answers {
		if a.Err != nil {
			out.failed(a.Of.FullName, a.Err)

			continue
		}
		for i := range a.Value {
			pull := &a.Value[i]
			out.Checked++
			f := auditFinding{Kind: "pull", Repo: a.Of.FullName, Name: fmt.Sprintf("#%d", pull.Number), ID: pull.Number}
			if !pull.Mergeable {
				g := f
				g.Check, g.Detail = "not_mergeable", fmt.Sprintf("%q cannot be merged as it is: its branch conflicts with the one it goes into, or has nothing left to merge", pull.Title)
				out.found(g)
			}
			if olderThan(pull.UpdatedAt, s.now, days) {
				g := f
				g.Check, g.Detail = "stale_pull", fmt.Sprintf("nothing has happened on %q for %s", pull.Title, span(s.now.Sub(pull.UpdatedAt.Time)))
				out.found(g)
			}
		}
	}

	return out, nil
}

// auditProtections finds repositories whose default branch no protection rule covers.
func (r *registry) auditProtections(ctx context.Context, s *survey, _ int) (auditOut, error) {
	repos, err := s.repositories(ctx)
	if err != nil {
		return auditOut{}, err
	}

	var guarded []*forgejo.Repository
	unadministered := 0
	for _, repo := range repos {
		switch {
		case repo.Archived || repo.Empty || repo.Fork || repo.Mirror:
		case !administered(repo):
			unadministered++
		default:
			guarded = append(guarded, repo)
		}
	}
	answers, err := each(ctx, guarded, func(ctx context.Context, repo *forgejo.Repository) ([]forgejo.BranchProtection, error) {
		owner, name := ownerName(repo)
		got, gerr := r.fj.RepoListBranchProtection(ctx, owner, name)

		return got.Answer, gerr
	})
	if err != nil {
		return auditOut{}, err
	}

	out := newAuditOut()
	for _, a := range answers {
		if a.Err != nil {
			out.failed(a.Of.FullName, a.Err)

			continue
		}
		out.Checked++
		branch := a.Of.DefaultBranch
		if slices.ContainsFunc(a.Value, func(p forgejo.BranchProtection) bool { return ruleCovers(p.RuleName, branch) }) {
			continue
		}
		out.found(auditFinding{Kind: "branch", Repo: a.Of.FullName, Name: branch, Check: "default_branch_unprotected", Detail: "no protection rule covers it, so anyone who can write may push to it, rewrite its history and delete it"})
	}
	out.noted(passedOver(unadministered, "only a repository's administrators see its protection rules"))

	return out, nil
}

// ruleCovers says a protection rule's name covers a branch, as Forgejo matches them: the branch's own name, or a pattern where * stops at a /, ** does
// not, ? is one character, [a-z] one of those and {a,b} either.
func ruleCovers(rule, branch string) bool {
	if rule == branch {
		return true
	}

	var re strings.Builder
	re.WriteString("^")
	chars, depth := []rune(rule), 0
	for i := 0; i < len(chars); i++ {
		switch c := chars[i]; {
		case c == '*' && i+1 < len(chars) && chars[i+1] == '*':
			re.WriteString(".*")
			i++
		case c == '*':
			re.WriteString("[^/]*")
		case c == '?':
			re.WriteString("[^/]")
		case c == '{':
			re.WriteString("(?:")
			depth++
		case c == '}' && depth > 0:
			re.WriteString(")")
			depth--
		case c == ',' && depth > 0:
			re.WriteString("|")
		case c == '\\' && i+1 < len(chars):
			i++
			re.WriteString(regexp.QuoteMeta(string(chars[i])))
		case c == '[' && slices.Index(chars[i+1:], ']') > 0:
			end := i + 1 + slices.Index(chars[i+1:], ']')
			class := string(chars[i+1 : end])
			if negated, found := strings.CutPrefix(class, "!"); found {
				class = "^" + regexp.QuoteMeta(negated)
			} else {
				class = regexp.QuoteMeta(class)
			}
			re.WriteString("[" + class + "]")
			i = end
		default:
			re.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	re.WriteString("$")

	matched, err := regexp.MatchString(re.String(), branch)

	return err == nil && matched
}

// access is who can reach a repository directly: its deploy keys, and its collaborators with what each may do.
type access struct {
	keys    []forgejo.DeployKey
	collabs []collaborator
}

type collaborator struct {
	login, permission string
	outside           bool
}

// auditAccess finds deploy keys that can push, collaborators who may administer, and collaborators from outside the owning organization.
func (r *registry) auditAccess(ctx context.Context, s *survey, _ int) (auditOut, error) {
	repos, err := s.repositories(ctx)
	if err != nil {
		return auditOut{}, err
	}

	var mine []*forgejo.Repository
	unadministered := 0
	for _, repo := range repos {
		if administered(repo) {
			mine = append(mine, repo)
		} else {
			unadministered++
		}
	}
	answers, err := each(ctx, mine, func(ctx context.Context, repo *forgejo.Repository) (access, error) {
		return r.accessOf(ctx, s, repo)
	})
	if err != nil {
		return auditOut{}, err
	}

	out := newAuditOut()
	for _, a := range answers {
		if a.Err != nil {
			out.failed(a.Of.FullName, a.Err)

			continue
		}
		for _, key := range a.Value.keys {
			out.Checked++
			if !key.ReadOnly {
				out.found(auditFinding{Kind: "key", Repo: a.Of.FullName, Name: key.Fingerprint, ID: key.Id, Check: "deploy_key_writes", Detail: fmt.Sprintf("the deploy key %q can push to it, so whoever holds the key can change its code", key.Title)})
			}
		}
		for _, c := range a.Value.collabs {
			out.Checked++
			f := auditFinding{Kind: "collaborator", Repo: a.Of.FullName, Name: c.login}
			if c.permission == "admin" {
				g := f
				g.Check, g.Detail = "collaborator_admin", "they may administer it: its settings, its hooks, and who else may reach it"
				out.found(g)
			}
			if c.outside {
				owner, _ := ownerName(a.Of)
				g := f
				g.Check, g.Detail = "outside_collaborator", fmt.Sprintf("they are not a member of %s, and were given %s access to it directly, outside its teams", owner, c.permission)
				out.found(g)
			}
		}
	}
	out.noted(passedOver(unadministered, "only a repository's administrators see its deploy keys and collaborators"))

	return out, nil
}

// accessOf reads a repository's deploy keys and collaborators.
func (r *registry) accessOf(ctx context.Context, s *survey, repo *forgejo.Repository) (access, error) {
	owner, name := ownerName(repo)
	keys, err := everyRow(mostAudited, r.fj.RepoListKeysEach(ctx, owner, name))
	if err != nil {
		return access{}, err
	}
	users, err := everyRow(mostAudited, r.fj.RepoListCollaboratorsEach(ctx, owner, name))
	if err != nil {
		return access{}, err
	}
	org := false
	if len(users) > 0 {
		if org, err = s.isOrg(ctx, owner); err != nil {
			return access{}, err
		}
	}

	got := access{keys: keys}
	for i := range users {
		login := users[i].Login
		perm, err := r.fj.RepoGetRepoPermissions(ctx, owner, name, login)
		if err != nil {
			return access{}, err
		}
		c := collaborator{login: login}
		if perm.Answer != nil {
			c.permission = perm.Answer.Permission
		}
		if org {
			member, err := s.inOrg(ctx, owner, login)
			if err != nil {
				return access{}, err
			}
			c.outside = !member
		}
		got.collabs = append(got.collabs, c)
	}

	return got, nil
}

// auditUsers finds the server's administrators, accounts not activated, and accounts nobody signs in to.
func (r *registry) auditUsers(ctx context.Context, s *survey, days int) (auditOut, error) {
	out := newAuditOut()
	admin, err := s.admin(ctx)
	if err != nil {
		return auditOut{}, err
	}
	if !admin {
		out.Note = "only an administrator's token sees every account, so nothing was looked at"

		return out, nil
	}

	users, err := everyRow(mostAudited, r.fj.AdminSearchUsersEach(ctx))
	if err != nil {
		return auditOut{}, fmt.Errorf("the users could not be listed: %w", refusal(err))
	}
	for i := range users {
		u := &users[i]
		out.Checked++
		f := auditFinding{Kind: "user", Name: u.Login, ID: u.Id}
		if u.IsAdmin {
			g := f
			g.Check, g.Detail = "admin", "an administrator, who can do anything on the server"
			out.found(g)
		}
		if !u.Active {
			g := f
			g.Check, g.Detail = "not_activated", "it cannot sign in until it is activated"
			out.found(g)
		}
		if u.ProhibitLogin {
			continue
		}
		switch {
		case !set(u.LastLogin) && olderThan(u.Created, s.now, days):
			g := f
			g.Check, g.Detail = "never_signed_in", fmt.Sprintf("it was made %s and has never signed in on the web", ago(u.Created.Time, s.now))
			out.found(g)
		case olderThan(u.LastLogin, s.now, days):
			g := f
			g.Check, g.Detail = "dormant", "it last signed in on the web "+ago(u.LastLogin.Time, s.now)
			out.found(g)
		}
	}

	return out, nil
}

// auditRepos finds repositories never pushed to, untouched for days, and, for an administrator, ones on disk Forgejo does not know of.
func (r *registry) auditRepos(ctx context.Context, s *survey, days int) (auditOut, error) {
	repos, err := s.repositories(ctx)
	if err != nil {
		return auditOut{}, err
	}

	out := newAuditOut()
	for _, repo := range repos {
		out.Checked++
		f := auditFinding{Kind: "repository", Repo: repo.FullName, Name: repo.FullName}
		switch {
		case repo.Empty && !repo.Mirror && olderThan(repo.CreatedAt, s.now, 7):
			f.Check, f.Detail = "empty", fmt.Sprintf("it was made %s and nothing has ever been pushed to it", ago(repo.CreatedAt.Time, s.now))
		case !repo.Empty && !repo.Archived && !repo.Mirror && olderThan(repo.UpdatedAt, s.now, days):
			f.Check, f.Detail = "untouched", "nothing has changed in it for "+span(s.now.Sub(repo.UpdatedAt.Time))
		default:
			continue
		}
		out.found(f)
	}

	admin, err := s.admin(ctx)
	if err != nil {
		return auditOut{}, err
	}
	if !admin || s.repo != nil {
		return out, nil
	}
	folders, err := everyRow(mostAudited, r.fj.AdminUnadoptedListEach(ctx))
	if err != nil {
		out.failed("the repositories on the server's disk", err)

		return out, nil
	}
	for _, folder := range folders {
		owner, _, _ := strings.Cut(folder, "/")
		if s.owner != "" && !strings.EqualFold(owner, s.owner) {
			continue
		}
		out.Checked++
		out.found(auditFinding{Kind: "folder", Owner: owner, Name: folder, Check: "unadopted", Detail: "a repository on the server's disk that Forgejo does not know of: nobody can reach it until it is taken on"})
	}

	return out, nil
}

// auditBranches finds branches whose last commit is more than days old.
func (r *registry) auditBranches(ctx context.Context, s *survey, days int) (auditOut, error) {
	repos, err := s.repositories(ctx)
	if err != nil {
		return auditOut{}, err
	}

	var live []*forgejo.Repository
	for _, repo := range repos {
		if !repo.Archived && !repo.Empty && !repo.Mirror {
			live = append(live, repo)
		}
	}
	answers, err := each(ctx, live, func(ctx context.Context, repo *forgejo.Repository) ([]forgejo.Branch, error) {
		owner, name := ownerName(repo)

		return everyRow(mostAudited, r.fj.RepoListBranchesEach(ctx, owner, name))
	})
	if err != nil {
		return auditOut{}, err
	}

	out := newAuditOut()
	for _, a := range answers {
		if a.Err != nil {
			out.failed(a.Of.FullName, a.Err)

			continue
		}
		for i := range a.Value {
			b := &a.Value[i]
			if b.Name == a.Of.DefaultBranch || b.Protected {
				continue
			}
			out.Checked++
			if b.Commit == nil || !olderThan(b.Commit.Timestamp, s.now, days) {
				continue
			}
			out.found(auditFinding{Kind: "branch", Repo: a.Of.FullName, Name: b.Name, Check: "stale_branch", Detail: fmt.Sprintf("its last commit is from %s, %s", day(b.Commit.Timestamp), ago(b.Commit.Timestamp.Time, s.now))})
		}
	}

	return out, nil
}

// orgsOf is the organizations an audit looks through: every one on the server for an administrator, and the token's user's own otherwise.
func (r *registry) orgsOf(ctx context.Context, me *forgejo.User) iter.Seq2[forgejo.Organization, error] {
	if me.IsAdmin {
		return r.fj.OrgGetAllEach(ctx)
	}

	return r.fj.OrgListCurrentUserOrgsEach(ctx)
}
