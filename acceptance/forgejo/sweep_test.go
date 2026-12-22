//go:build acceptance

package forgejo_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/katbyte/forgejo-mcp/lib/testenv"
	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/forgejo-mcp/sdk/pandorest/workarounds"
	"github.com/katbyte/pandorest/client"
	"github.com/katbyte/pandorest/config"
	"github.com/katbyte/pandorest/definitions"
	"github.com/katbyte/pandorest/sweep"
)

// loadDefinitions reads the definitions sdk/forgejo was generated from.
func loadDefinitions(t *testing.T) *definitions.Service {
	t.Helper()

	defs, err := definitionsOf()
	if err != nil {
		t.Fatal(err)
	}

	return defs
}

// definitionsOf reads the definitions sdk/forgejo was generated from.
func definitionsOf() (*definitions.Service, error) {
	svc, _ := config.Find(workarounds.Services, workarounds.Service)
	svc, err := svc.In("../..").Resolve()
	if err != nil {
		return nil, err
	}

	return definitions.Load(svc.Path(svc.Definitions))
}

// setupFailed is how must stops the sweep's set-up, which sweepFixtures turns back into the test's failure.
type setupFailed struct{ err error }

// must is a set-up call's answer, stopping the set-up when it failed: a call that answers two values can be handed to it whole.
func must[T any](got T, err error) T {
	if err != nil {
		panic(setupFailed{err})
	}

	return got
}

// id is a number as a path takes it.
func id(n int64) string { return strconv.FormatInt(n, 10) }

// The sweep's names, each this run's, so a server kept between runs does not refuse the second for a name the first took.
var (
	sweepOrg  = "sweep-" + run
	sweepRepo = "sweep"
	// a second repository, of the administrator's, for the mirror to push to and the fork to come from
	sweepTarget = "sweep-target-" + run
	sweepFork   = "sweep-fork-" + run
	sweepTeam   = "devs"
	sweepFlag   = "sweep-flag"
	sweepVar    = "SWEEP_VAR_" + strings.ToUpper(run)
	sweepRule   = "sweep-rule-" + run
	sweepGroup  = "sweep-group-" + run
	sweepPkg    = "sweep-pkg-" + run
)

// sweepWorkflow is a workflow a person can start by hand, which no runner on the suite's server ever picks up: its run is there to be read.
const sweepWorkflow = "on: [workflow_dispatch]\njobs:\n  sweep:\n    runs-on: nothing-has-this\n    steps:\n      - run: echo sweep\n" //nolint:gosec // G101: a workflow, which holds no credential

// sweepFixtures makes one of nearly everything a read can be asked about, through the client, and resolves each read's arguments to it: an
// organization with a team, a label, a hook and a variable; a repository in it with files on two branches, a pull request between them with a review,
// an issue with a comment, files, reactions and time, a release with a file, an annotated tag, a wiki page, protections, a deploy key, a hook, a
// mirror it pushes to and a run of a workflow; and the administrator's own hook, application, keys, variable and follow of another user.
func sweepFixtures(t *testing.T) (sweep.Fixtures, sweepIDs) {
	t.Helper()

	c, ctx := fj(t), t.Context()
	bob, eve := must(world.Another(ctx, "sweep-bob")), must(world.Another(ctx, "sweep-eve"))
	defer func() {
		if r := recover(); r != nil {
			failed, ok := r.(setupFailed)
			if !ok {
				panic(r)
			}
			t.Fatalf("setting the sweep up: %v", failed.err)
		}
	}()
	me := world.User
	off, on := new(false), new(true)
	hook := forgejo.CreateHookOption{Type: "forgejo", Active: on, Events: []string{"push"}, Config: map[string]string{"url": "http://127.0.0.1:9/hook", "content_type": "json"}}

	// the organization, its team with bob in it, its label, hook and variable
	must(c.OrgCreate(ctx, forgejo.CreateOrgOption{Username: sweepOrg, Visibility: "public"}))
	team := must(c.OrgCreateTeam(ctx, sweepOrg, forgejo.CreateTeamOption{Name: sweepTeam, Permission: "write", Units: []string{"repo.code", "repo.issues", "repo.pulls"}}))
	must(c.OrgAddTeamMember(ctx, team.Answer.Id, bob.Name))
	orgLabel := must(c.OrgCreateLabel(ctx, sweepOrg, forgejo.CreateLabelOption{Name: "org-wide", Color: "#00aabb"}))
	orgHook := must(c.OrgCreateHook(ctx, sweepOrg, hook))
	must(c.CreateOrgVariable(ctx, sweepOrg, sweepVar, forgejo.CreateVariableOption{Value: "org"}))

	// the repository, with what a person adds to one at the start
	repo := must(c.CreateOrgRepo(ctx, sweepOrg, forgejo.CreateRepoOption{Name: sweepRepo, AutoInit: on, DefaultBranch: "main", License: "MIT", Gitignores: "Go", Readme: "Default"}))
	files := must(c.RepoChangeFiles(ctx, sweepOrg, sweepRepo, forgejo.ChangeFilesOptions{Message: "the start", Branch: "main", Files: []forgejo.ChangeFileOperation{
		{Operation: "create", Path: ".editorconfig", Content: b64("root = true\n\n[*]\nindent_style = tab\n")},
		{Operation: "create", Path: "docs/guide.md", Content: b64("# Guide\n\nline one\nline two\n")},
		{Operation: "create", Path: "main.go", Content: b64("package main\n\nfunc main() {}\n")},
		{Operation: "create", Path: ".forgejo/workflows/sweep.yml", Content: b64(sweepWorkflow)},
		{Operation: "create", Path: ".forgejo/workflows/ran.yml", Content: b64(testenv.RunnerWorkflow(3))},
		{Operation: "create", Path: ".forgejo/issue_template/bug.md", Content: b64("---\nname: Bug\nabout: Something is wrong\n---\n\nWhat happened?\n")},
	}}))
	mainSHA := files.Answer.Commit.Sha
	var blobSHA string
	for _, f := range files.Answer.Files {
		if f.Path == "docs/guide.md" {
			blobSHA = f.Sha
		}
	}
	must(c.RepoChangeFiles(ctx, sweepOrg, sweepRepo, forgejo.ChangeFilesOptions{Message: "more of the guide", Branch: "main", NewBranch: "work", Files: []forgejo.ChangeFileOperation{
		{Operation: "update", Path: "docs/guide.md", Sha: blobSHA, Content: b64("# Guide\n\nline one\nline two\nline three\n")},
	}}))
	// a pull request merged, for the reads of one that is: a merge answers that it is busy for a moment after a push, so it is tried again
	must(c.RepoChangeFiles(ctx, sweepOrg, sweepRepo, forgejo.ChangeFilesOptions{Message: "done", Branch: "main", NewBranch: "done", Files: []forgejo.ChangeFileOperation{{Operation: "create", Path: "docs/done.md", Content: b64("done\n")}}}))
	merged := must(c.RepoCreatePullRequest(ctx, sweepOrg, sweepRepo, forgejo.CreatePullRequestOption{Title: "done", Head: "done", Base: "main"}))
	var err error
	for range 20 {
		if _, err = c.RepoMergePullRequest(ctx, sweepOrg, sweepRepo, merged.Answer.Number, forgejo.MergePullRequestOption{Do: "merge"}); err == nil {
			break
		}
		time.Sleep(time.Second)
	}
	must(0, err)
	mergeSHA := must(c.RepoGetPullRequest(ctx, sweepOrg, sweepRepo, merged.Answer.Number)).Answer.MergeCommitSha

	must(c.RepoCreateStatus(ctx, sweepOrg, sweepRepo, mainSHA, forgejo.CreateStatusOption{State: "success", Context: "ci/sweep", Description: "passed"}))
	must(c.RepoSetNote(ctx, sweepOrg, sweepRepo, mainSHA, forgejo.NoteOptions{Message: "a note"}))
	tag := must(c.RepoCreateTag(ctx, sweepOrg, sweepRepo, forgejo.CreateTagOption{TagName: "v0", Target: "main", Message: "an annotated tag"}))
	must(c.RepoUpdateTopics(ctx, sweepOrg, sweepRepo, forgejo.RepoTopicOptions{Topics: []string{"sweep"}}))
	must(c.UserCurrentPutStar(ctx, sweepOrg, sweepRepo))
	must(c.UserCurrentPutSubscription(ctx, sweepOrg, sweepRepo))

	// labels, a milestone, an issue with all that hangs on one, and bob's comment on it, which is a notification for its author
	label := must(c.IssueCreateLabel(ctx, sweepOrg, sweepRepo, forgejo.CreateLabelOption{Name: "bug", Color: "#ee0701"}))
	milestone := must(c.IssueCreateMilestone(ctx, sweepOrg, sweepRepo, forgejo.CreateMilestoneOption{Title: "v1"}))
	issue := must(c.IssueCreateIssue(ctx, sweepOrg, sweepRepo, forgejo.CreateIssueOption{Title: "broken", Body: "it is broken", Labels: []int64{label.Answer.Id}, Milestone: milestone.Answer.Id}))
	index := issue.Answer.Number
	comment := must(c.IssueCreateComment(ctx, sweepOrg, sweepRepo, index, forgejo.CreateIssueCommentOption{Body: "seen it"}))
	issueFile := must(c.IssueCreateIssueAttachment(ctx, sweepOrg, sweepRepo, index, forgejo.IssueCreateIssueAttachmentOptions{Attachment: file("trace.txt", "a trace\n")}))
	commentFile := must(c.IssueCreateIssueCommentAttachment(ctx, sweepOrg, sweepRepo, comment.Answer.Id, forgejo.IssueCreateIssueCommentAttachmentOptions{Attachment: file("log.txt", "a log\n")}))
	must(c.IssuePostIssueReaction(ctx, sweepOrg, sweepRepo, index, forgejo.EditReactionOption{Content: "+1"}))
	must(c.IssuePostCommentReaction(ctx, sweepOrg, sweepRepo, comment.Answer.Id, forgejo.EditReactionOption{Content: "heart"}))
	must(c.IssueAddTime(ctx, sweepOrg, sweepRepo, index, forgejo.AddTimeOption{Time: 3600}))
	must(c.IssueStartStopWatch(ctx, sweepOrg, sweepRepo, index))
	must(c.IssueCreateComment(ctx, sweepOrg, sweepRepo, index, forgejo.CreateIssueCommentOption{Body: "me too"}))
	// one who comments follows an issue without a record of it, and only a record is listed, so bob is subscribed before he says anything
	must(c.IssueAddSubscription(ctx, sweepOrg, sweepRepo, index, bob.Name))
	must(bob.Forgejo.IssueCreateComment(ctx, sweepOrg, sweepRepo, index, forgejo.CreateIssueCommentOption{Body: "and me"}))
	must(c.PinIssue(ctx, sweepOrg, sweepRepo, index))
	// it depends on one issue and blocks another
	for _, link := range []func(forgejo.IssueMeta) error{
		func(other forgejo.IssueMeta) error {
			_, lerr := c.IssueCreateIssueDependencies(ctx, sweepOrg, sweepRepo, index, other)
			return lerr
		},
		func(other forgejo.IssueMeta) error {
			_, lerr := c.IssueCreateIssueBlocking(ctx, sweepOrg, sweepRepo, index, other)
			return lerr
		},
	} {
		other := must(c.IssueCreateIssue(ctx, sweepOrg, sweepRepo, forgejo.CreateIssueOption{Title: "linked"}))
		must(0, link(forgejo.IssueMeta{Owner: sweepOrg, Repo: sweepRepo, Index: other.Answer.Number}))
	}

	// a pull request from work, reviewed with a comment on a line
	pull := must(c.RepoCreatePullRequest(ctx, sweepOrg, sweepRepo, forgejo.CreatePullRequestOption{Title: "more", Head: "work", Base: "main"}))
	review := must(bob.Forgejo.RepoCreatePullReview(ctx, sweepOrg, sweepRepo, pull.Answer.Number, forgejo.CreatePullReviewOptions{Event: "COMMENT", Body: "a look", Comments: []forgejo.CreatePullReviewComment{{Path: "docs/guide.md", NewPosition: 5, Body: "why?"}}}))
	must(c.PinIssue(ctx, sweepOrg, sweepRepo, pull.Answer.Number))
	reviewComments := must(c.RepoGetPullReviewComments(ctx, sweepOrg, sweepRepo, pull.Answer.Number, review.Answer.Id))
	if len(reviewComments.Answer) == 0 {
		t.Fatal("the review has no comment")
	}

	// a release of main with a file, and what else a repository holds
	release := must(c.RepoCreateRelease(ctx, sweepOrg, sweepRepo, forgejo.CreateReleaseOption{TagName: "v1", Name: "v1", Body: "the first", TargetCommitish: "main"}))
	asset := must(c.RepoCreateReleaseAttachment(ctx, sweepOrg, sweepRepo, release.Answer.Id, forgejo.RepoCreateReleaseAttachmentOptions{Attachment: file("tool.txt", "a tool\n")}))
	// each file sent comes back as it was sent
	for address, want := range map[string]string{issueFile.Answer.BrowserDownloadUrl: "a trace\n", commentFile.Answer.BrowserDownloadUrl: "a log\n", asset.Answer.BrowserDownloadUrl: "a tool\n"} {
		if got, derr := world.Download(ctx, address); derr != nil || got != want {
			t.Errorf("%s holds %q (%v), not %q", address, got, derr, want)
		}
	}
	repoHook := must(c.RepoCreateHook(ctx, sweepOrg, sweepRepo, hook))
	key := must(c.RepoCreateKey(ctx, sweepOrg, sweepRepo, forgejo.CreateKeyOption{Title: "deploy", Key: must(testenv.SSHKey("deploy")), ReadOnly: on}))
	must(c.RepoAddCollaborator(ctx, sweepOrg, sweepRepo, bob.Name, forgejo.AddCollaboratorOption{Permission: "read"}))
	must(c.RepoAddTeam(ctx, sweepOrg, sweepRepo, sweepTeam))
	must(c.RepoCreateBranchProtection(ctx, sweepOrg, sweepRepo, forgejo.CreateBranchProtectionOption{RuleName: "main", EnablePush: off}))
	tagRule := must(c.RepoCreateTagProtection(ctx, sweepOrg, sweepRepo, forgejo.CreateTagProtectionOption{NamePattern: "v*", WhitelistUsernames: []string{me}}))
	must(c.RepoAddFlag(ctx, sweepOrg, sweepRepo, sweepFlag))
	must(c.RepoCreateWikiPage(ctx, sweepOrg, sweepRepo, forgejo.CreateWikiPageOptions{Title: "Home", ContentBase64: b64("# Home\n"), Message: "the wiki"}))
	must(c.CreateRepoVariable(ctx, sweepOrg, sweepRepo, sweepVar, forgejo.CreateVariableOption{Value: "repo"}))
	must(c.UpdateRepoSecret(ctx, sweepOrg, sweepRepo, sweepVar, forgejo.CreateOrUpdateSecretOption{Data: "not-a-real-secret"}))
	must(c.UpdateOrgSecret(ctx, sweepOrg, sweepVar, forgejo.CreateOrUpdateSecretOption{Data: "not-a-real-secret"}))
	must(c.OrgPublicizeMember(ctx, sweepOrg, me))
	must(c.OrgBlockUser(ctx, sweepOrg, eve.Name))
	ran := must(c.DispatchWorkflow(ctx, sweepOrg, sweepRepo, "sweep.yml", forgejo.DispatchWorkflowOption{Ref: "main", ReturnRunInfo: on}))

	// a runner of the server's, the organization's and the administrator's own, registered and never run, and the repository's, run long enough to take
	// three jobs and left registered
	serverRunner := must(c.RegisterAdminRunner(ctx, forgejo.RegisterRunnerOptions{Name: "sweep"}))
	orgRunner := must(c.RegisterOrgRunner(ctx, sweepOrg, forgejo.RegisterRunnerOptions{Name: "sweep"}))
	userRunner := must(c.RegisterUserRunner(ctx, forgejo.RegisterRunnerOptions{Name: "sweep"}))
	runner := must(c.RegisterRepoRunner(ctx, sweepOrg, sweepRepo, forgejo.RegisterRunnerOptions{Name: "sweep"}))
	t.Cleanup(func() {
		_, _ = c.DeleteAdminRunner(noCancel(t), id(serverRunner.Answer.Id))
		_, _ = c.DeleteOrgRunner(noCancel(t), sweepOrg, id(orgRunner.Answer.Id))
		_, _ = c.DeleteUserRunner(noCancel(t), id(userRunner.Answer.Id))
		_, _ = c.DeleteRepoRunner(noCancel(t), sweepOrg, sweepRepo, id(runner.Answer.Id))
	})
	stop, err := world.Runner(ctx, runner.Answer.Uuid, runner.Answer.Token)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	must(c.DispatchWorkflow(ctx, sweepOrg, sweepRepo, "ran.yml", forgejo.DispatchWorkflowOption{Ref: "main"}))
	// the tasks are read two to a page, so the list is read past its first: Forgejo counts it only in the body, so a short page is what ends it
	want := []string{"job1 success", "job2 success", "job3 success"}
	var tasks []string
	for range 60 {
		tasks = nil
		for task, terr := range c.ListActionTasksEach(ctx, sweepOrg, sweepRepo, forgejo.ListActionTasksOptions{Limit: new(2)}) {
			must(0, terr)
			tasks = append(tasks, task.Name+" "+task.Status)
		}
		slices.Sort(tasks)
		if slices.Equal(tasks, want) {
			break
		}
		time.Sleep(time.Second)
	}
	if !slices.Equal(tasks, want) {
		t.Fatalf("the runner's tasks = %v", tasks)
	}
	stop()

	// a repository of the administrator's that the sweep's pushes its branches to, and a fork of the sweep's
	must(c.CreateCurrentUserRepo(ctx, forgejo.CreateRepoOption{Name: sweepTarget}))
	// a file of the administrator's own, on an issue in a repository of theirs, which their quota counts
	own := must(c.IssueCreateIssue(ctx, me, sweepTarget, forgejo.CreateIssueOption{Title: "a file"}))
	must(c.IssueCreateIssueAttachment(ctx, me, sweepTarget, own.Answer.Number, forgejo.IssueCreateIssueAttachmentOptions{Attachment: file("mine.txt", "mine\n")}))
	must(c.RepoAddPushMirror(ctx, sweepOrg, sweepRepo, forgejo.CreatePushMirrorOption{RemoteAddress: testenv.Inside(me, sweepTarget), RemoteUsername: me, RemotePassword: world.Password, Interval: "8h0m0s"}))
	mirrors := must(c.RepoListPushMirrors(ctx, sweepOrg, sweepRepo))
	if len(mirrors.Answer) == 0 {
		t.Fatal("the push mirror is not listed")
	}
	must(c.CreateFork(ctx, sweepOrg, sweepRepo, forgejo.CreateForkOption{Name: sweepFork}))

	// the administrator's own: a hook, an application, a GPG key, an SSH key, a variable, and a follow of bob
	userHook := must(c.UserCreateHook(ctx, hook))
	app := must(c.UserCreateOAuth2Application(ctx, forgejo.CreateOAuth2ApplicationOptions{Name: "sweep-" + run, RedirectUris: []string{"https://example.com/back"}}))
	armored, _, err := world.GPG(ctx, me+"@example.com", false)
	if err != nil {
		t.Fatal(err)
	}
	gpg := must(c.UserCurrentPostGPGKey(ctx, forgejo.CreateGPGKeyOption{ArmoredPublicKey: armored}))
	sshKey := must(c.AdminCreatePublicKey(ctx, me, forgejo.CreateKeyOption{Title: "sweep-" + run, Key: must(testenv.SSHKey("sweep"))}))
	must(c.CreateUserVariable(ctx, sweepVar, forgejo.CreateVariableOption{Value: "user"}))
	must(c.UserCurrentPutFollow(ctx, bob.Name))
	must(bob.Forgejo.UserCurrentPutFollow(ctx, me))
	must(c.UserBlockUser(ctx, eve.Name))

	// the server's: a hook for every repository, a quota rule in a group the administrator is in, and a package
	adminHook := must(c.AdminCreateHook(ctx, hook))
	must(c.AdminCreateQuotaRule(ctx, forgejo.CreateQuotaRuleOptions{Name: sweepRule, Limit: new(int64(1 << 30)), Subjects: []string{"size:all"}}))
	must(c.AdminCreateQuotaGroup(ctx, forgejo.CreateQuotaGroupOptions{Name: sweepGroup, Rules: []forgejo.CreateQuotaRuleOptions{{Name: sweepRule}}}))
	must(c.AdminAddUserToQuotaGroup(ctx, sweepGroup, me))
	// a group limits whoever is in it, so the administrator is not left in one for the tests after, and the hook would be copied to every repository
	// they make
	later := noCancel(t)
	t.Cleanup(func() {
		_, _ = c.AdminDeleteQuotaGroup(later, sweepGroup)
		_, _ = c.AdminDeleteQuotaRule(later, sweepRule)
		_, _ = c.AdminDeleteHook(later, adminHook.Answer.Id)
	})
	putPackage(t, me, sweepPkg, "1.0.0")
	putPackage(t, sweepOrg, sweepPkg, "1.0.0")

	// a repository on disk that Forgejo does not know of
	if _, err := world.InServer(ctx, "git", "init", "-q", "--bare", testenv.GitPath(me, "sweep-disk-"+run)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = c.AdminDeleteUnadoptedRepository(later, me, "sweep-disk-"+run) })

	// what languages a repository is in is worked out in the background after a push
	for range 30 {
		if len(must(c.RepoGetLanguages(ctx, sweepOrg, sweepRepo)).Answer) > 0 {
			break
		}
		time.Sleep(time.Second)
	}

	// bob's comment reaches the administrator's notifications in the background
	var thread int64
	for range 30 {
		got := must(c.NotifyGetList(ctx))
		if len(got.Answer) > 0 {
			thread = got.Answer[0].Id

			break
		}
		time.Sleep(time.Second)
	}
	if thread == 0 {
		t.Fatal("bob's comment never became a notification")
	}

	return sweep.Fixtures{
		Path: map[string]string{
			"repos/owner": sweepOrg, "repo": sweepRepo, "orgs/org": sweepOrg, "repos/org": sweepOrg,
			"users/username": me, "members/username": bob.Name, "following/target": bob.Name, "collaborators/collaborator": bob.Name, "times/user": me,
			"teams/id": id(team.Answer.Id), "teams/team": sweepTeam, "repositories/id": id(repo.Answer.Id),
			"issues/index": id(index), "pulls/index": id(pull.Answer.Number), "issues/comments/id": id(comment.Answer.Id),
			"assets/attachment_id": id(asset.Answer.Id), "reviews/id": id(review.Answer.Id), "comments/comment": id(reviewComments.Answer[0].Id),
			"labels/id": id(label.Answer.Id), "milestones/id": id(milestone.Answer.Id), "releases/id": id(release.Answer.Id), "releases/tags/tag": "v1", "tags/tag": "v0",
			"hooks/id": id(repoHook.Answer.Id), "hooks/git/id": "pre-receive", "keys/id": id(key.Answer.Id), "tag_protections/id": id(tagRule.Answer.Id),
			"branch_protections/name": "main", "push_mirrors/name": mirrors.Answer[0].RemoteName, "flags/flag": sweepFlag, "variables/variablename": sweepVar,
			"branches/branch": "main", "sync_fork/branch": "main", "archive/archive": "main.zip", "base": "main", "head": "work", "basehead": "main...work",
			"git/refs/ref": "heads/main", "commits/ref": mainSHA, "filepath": "docs/guide.md", "pageName": "Home",
			"git/blobs/sha": blobSHA, "git/commits/sha": mainSHA, "git/notes/sha": mainSHA, "git/trees/sha": mainSHA, "git/tags/sha": tag.Answer.Id, "statuses/sha": mainSHA,
			"diffType": "diff", "runs/run_id": id(ran.Answer.Id), "runners/runner_id": id(runner.Answer.Id),
			"user/hooks/id": id(userHook.Answer.Id), "admin/hooks/id": id(adminHook.Answer.Id), "user/applications/oauth2/id": id(app.Answer.Id),
			"commits/sha": mergeSHA, "public_members/username": me, "user/following/username": bob.Name, "starred/owner": sweepOrg,
			"user-id": id(repo.Answer.Owner.Id), "repository-id": id(repo.Answer.Id),
			"user/gpg_keys/id": id(gpg.Answer.Id), "user/keys/id": id(sshKey.Answer.Id), "notifications/threads/id": id(thread),
			"quota/groups/quotagroup": sweepGroup, "quota/rules/quotarule": sweepRule,
			"packages/owner": me, "type": "generic", "name": sweepPkg, "version": "1.0.0",
			"gitignore/templates/name": "Go", "label/templates/name": "Default", "licenses/name": "MIT",
		},
		Options: map[string]string{"q": "sweep", "query": "sweep", "sha": mainSHA, "ref": "main", "path": "docs/guide.md", "subject": "size:repos:all", "shas": blobSHA},
	}, sweepIDs{orgLabel: orgLabel.Answer.Id, orgHook: orgHook.Answer.Id, issueFile: issueFile.Answer.Id, commentFile: commentFile.Answer.Id, merged: merged.Answer.Number, fork: sweepFork, me: me, serverRunner: serverRunner.Answer.Id, orgRunner: orgRunner.Answer.Id, userRunner: userRunner.Answer.Id}
}

// sweepIDs are the ids two reads share a path's name for with another read, so the cases give them.
type sweepIDs struct {
	orgLabel, orgHook, issueFile, commentFile int64
	// the runners of the server, the organization and the administrator, beside the repository's, which the fixtures give
	serverRunner, orgRunner, userRunner int64
	// merged is the pull request that was merged, and fork the fork of the sweep's repository, owned by me
	merged   int64
	fork, me string
}

// Every read the API has is called against the server, and each answers with something that lands in its model, or has a case that says why not.
func TestReadSweep(t *testing.T) {
	c := fj(t)
	fixtures, ids := sweepFixtures(t)

	sweep.Sweep{
		Definitions: loadDefinitions(t),
		Client:      *c,
		StatusCode:  client.StatusCode,
		Fixtures:    fixtures,
		Cases:       sweepCases(ids),
	}.Run(t)
}
