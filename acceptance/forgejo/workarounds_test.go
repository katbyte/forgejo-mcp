//go:build acceptance

package forgejo_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/katbyte/forgejo-mcp/lib/testenv"
	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/pandorest/client"
)

// Each test here is one of sdk/pandorest/workarounds, proven on the server: the document says one thing, the server does another, and the client does
// what the server does. When a release of Forgejo fixes one, its test here fails and names it, and the workaround goes.

// repoWithFiles is a repository of the administrator's for one test, with a file in a folder on its main branch, deleted when the test ends.
func repoWithFiles(t *testing.T, c *forgejo.Client, what string) string {
	t.Helper()

	name := named(t, what)
	if _, err := c.CreateCurrentUserRepo(t.Context(), forgejo.CreateRepoOption{Name: name, AutoInit: new(true), DefaultBranch: "main"}); err != nil {
		t.Fatal(err)
	}
	ctx := noCancel(t)
	t.Cleanup(func() { _, _ = c.RepoDelete(ctx, world.User, name) })
	if _, err := c.RepoChangeFiles(t.Context(), world.User, name, forgejo.ChangeFilesOptions{Message: "a guide", Branch: "main", Files: []forgejo.ChangeFileOperation{{Operation: "create", Path: "docs/guide.md", Content: b64("# Guide\n\nline one\n")}}}); err != nil {
		t.Fatal(err)
	}

	return name
}

// A path's contents are one entry for a file and the folder's entries for a folder, where the document declares the one alone.
func TestWorkaroundContentsAnswers(t *testing.T) {
	c := fj(t)
	repo := repoWithFiles(t, c, "contents")

	file, err := c.RepoGetContents(t.Context(), world.User, repo, "docs/guide.md")
	if err != nil {
		t.Fatal(err)
	}
	var one forgejo.ContentsResponse
	if err := json.Unmarshal(file.Answer, &one); err != nil || one.Type != "file" || one.Path != "docs/guide.md" {
		t.Errorf("a file's contents = %+v, %v", one, err)
	}

	folder, err := c.RepoGetContents(t.Context(), world.User, repo, "docs")
	if err != nil {
		t.Fatal(err)
	}
	var entries []forgejo.ContentsResponse
	if err := json.Unmarshal(folder.Answer, &entries); err != nil || len(entries) != 1 || entries[0].Name != "guide.md" {
		t.Errorf("a folder's contents = %s, %v", folder.Answer, err)
	}
}

// A repository is downloaded as the file its name asks for, where the document says nothing of what it answers.
func TestWorkaroundArchiveFile(t *testing.T) {
	c := fj(t)
	repo := repoWithFiles(t, c, "archive")

	for archive, starts := range map[string][]byte{"main.zip": []byte("PK"), "main.tar.gz": {0x1f, 0x8b}, "main.bundle": []byte("# v2 git bundle")} {
		got, err := c.RepoGetArchive(t.Context(), world.User, repo, archive)
		if err != nil {
			t.Errorf("%s: %v", archive, err)

			continue
		}
		body, _ := got.Reader()
		head := make([]byte, len(starts))
		_, err = io.ReadFull(body, head)
		_ = body.Close()
		if err != nil || !bytes.Equal(head, starts) {
			t.Errorf("%s starts %q, %v", archive, head, err)
		}
	}
}

// A diff applied and two issues unlinked answer 201, where the document declares 200.
func TestWorkaroundCreatedStatus(t *testing.T) {
	c := fj(t)
	repo := repoWithFiles(t, c, "created")

	head, err := c.RepoGetBranch(t.Context(), world.User, repo, "main")
	if err != nil {
		t.Fatal(err)
	}
	diff := "diff --git a/docs/guide.md b/docs/guide.md\n--- a/docs/guide.md\n+++ b/docs/guide.md\n@@ -1,3 +1,3 @@\n # Guide\n \n-line one\n+line two\n"
	if _, err := c.RepoApplyDiffPatch(t.Context(), world.User, repo, forgejo.UpdateFileOptions{Content: diff, Sha: head.Answer.Commit.Id, Message: "a diff", Branch: "main"}); err != nil {
		t.Errorf("a diff applied: %v", err)
	}

	var issues [2]int64
	for i := range issues {
		made, err := c.IssueCreateIssue(t.Context(), world.User, repo, forgejo.CreateIssueOption{Title: "linked"})
		if err != nil {
			t.Fatal(err)
		}
		issues[i] = made.Answer.Number
	}
	other := forgejo.IssueMeta{Owner: world.User, Repo: repo, Index: issues[0]}
	if _, err := c.IssueCreateIssueDependencies(t.Context(), world.User, repo, issues[1], other); err != nil {
		t.Fatal(err)
	}
	if _, err := c.IssueRemoveIssueDependencies(t.Context(), world.User, repo, issues[1], other); err != nil {
		t.Errorf("a dependency removed: %v", err)
	}
	if _, err := c.IssueCreateIssueBlocking(t.Context(), world.User, repo, issues[1], other); err != nil {
		t.Fatal(err)
	}
	if _, err := c.IssueRemoveIssueBlocking(t.Context(), world.User, repo, issues[1], other); err != nil {
		t.Errorf("a block removed: %v", err)
	}
}

// A package unlinked and a rule taken out of a quota group answer 204, and a GPG key verified answers 200, where the document declares 201.
func TestWorkaroundNotCreatedStatus(t *testing.T) {
	c := fj(t)
	repo := repoWithFiles(t, c, "notcreated")

	pkg := named(t, "pkg")
	putPackage(t, world.User, pkg, "1.0.0")
	if _, err := c.LinkPackage(t.Context(), world.User, "generic", pkg, repo); err != nil {
		t.Fatal(err)
	}
	if _, err := c.UnlinkPackage(t.Context(), world.User, "generic", pkg); err != nil {
		t.Errorf("a package unlinked: %v", err)
	}

	rule, group := named(t, "rule"), named(t, "group")
	if _, err := c.AdminCreateQuotaRule(t.Context(), forgejo.CreateQuotaRuleOptions{Name: rule, Limit: new(int64(1 << 20)), Subjects: []string{"size:repos:all"}}); err != nil {
		t.Fatal(err)
	}
	ctx := noCancel(t)
	t.Cleanup(func() { _, _ = c.AdminDeleteQuotaRule(ctx, rule) })
	if _, err := c.AdminCreateQuotaGroup(t.Context(), forgejo.CreateQuotaGroupOptions{Name: group}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = c.AdminDeleteQuotaGroup(ctx, group) })
	if _, err := c.AdminAddRuleToQuotaGroup(t.Context(), group, rule); err != nil {
		t.Fatal(err)
	}
	if _, err := c.AdminRemoveRuleFromQuotaGroup(t.Context(), group, rule); err != nil {
		t.Errorf("a rule taken out of a group: %v", err)
	}

	// a key is taken unproven only for an email of the account's own
	email := world.User + "@example.com"
	armored, id, err := world.GPG(t.Context(), email, false)
	if err != nil {
		t.Fatal(err)
	}
	added, err := c.UserCurrentPostGPGKey(t.Context(), forgejo.CreateGPGKeyOption{ArmoredPublicKey: armored})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = c.UserCurrentDeleteGPGKey(ctx, added.Answer.Id) })
	token, err := c.GetVerificationToken(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	text, err := token.Bytes(1 << 10)
	if err != nil {
		t.Fatal(err)
	}
	signature, err := world.Sign(t.Context(), email, strings.TrimSpace(string(text)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.UserVerifyGPGKey(t.Context(), forgejo.VerifyGPGKeyOption{KeyId: id, ArmoredSignature: signature}); err != nil {
		t.Errorf("a GPG key verified: %v", err)
	}
}

// A merge put off until the pull request's checks pass answers 201, beside the 200 the document declares for one merged now.
func TestWorkaroundMergeScheduled(t *testing.T) {
	c := fj(t)
	repo := repoWithFiles(t, c, "scheduled")

	// a check main needs, which nothing has reported, so the merge waits
	if _, err := c.RepoCreateBranchProtection(t.Context(), world.User, repo, forgejo.CreateBranchProtectionOption{RuleName: "main", EnableStatusCheck: new(true), StatusCheckContexts: []string{"ci/never"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.RepoChangeFiles(t.Context(), world.User, repo, forgejo.ChangeFilesOptions{Message: "more", Branch: "main", NewBranch: "work", Files: []forgejo.ChangeFileOperation{{Operation: "create", Path: "more.md", Content: b64("more\n")}}}); err != nil {
		t.Fatal(err)
	}
	pull, err := c.RepoCreatePullRequest(t.Context(), world.User, repo, forgejo.CreatePullRequestOption{Title: "more", Head: "work", Base: "main"})
	if err != nil {
		t.Fatal(err)
	}

	merge := forgejo.MergePullRequestOption{Do: "merge", MergeWhenChecksSucceed: new(true)}
	for range 20 {
		// a merge is refused for a moment after a push, as the branch is looked at
		if _, err = c.RepoMergePullRequest(t.Context(), world.User, repo, pull.Answer.Number, merge); client.StatusCode(err) != http.StatusMethodNotAllowed {
			break
		}
		time.Sleep(time.Second)
	}
	if err != nil {
		t.Fatalf("a merge put off: %v", err)
	}
	if got, err := c.RepoGetPullRequest(t.Context(), world.User, repo, pull.Answer.Number); err != nil || got.Answer.Merged {
		t.Errorf("merged with its check not passed: %v", err)
	}
	if _, err := c.RepoCancelScheduledAutoMerge(t.Context(), world.User, repo, pull.Answer.Number); err != nil {
		t.Errorf("the merge put off is not there to cancel: %v", err)
	}
}

// A transfer to someone who has to accept it waits for them, and answers the repository under a 201 beside the 202 the document declares for one
// done at once. An administrator's is always done at once, so it is someone else's that waits.
func TestWorkaroundTransferPending(t *testing.T) {
	c := fj(t)
	bob, err := world.Another(t.Context(), "sdk-bob")
	if err != nil {
		t.Fatal(err)
	}
	repo := named(t, "transfer")
	if _, err := bob.Forgejo.CreateCurrentUserRepo(t.Context(), forgejo.CreateRepoOption{Name: repo}); err != nil {
		t.Fatal(err)
	}
	ctx := noCancel(t)
	t.Cleanup(func() {
		_, _ = c.RepoDelete(ctx, bob.Name, repo)
		_, _ = c.RepoDelete(ctx, world.User, repo)
	})

	pending, err := bob.Forgejo.RepoTransfer(t.Context(), bob.Name, repo, forgejo.TransferRepoOption{NewOwner: world.User})
	if err != nil {
		t.Fatalf("a transfer that waits: %v", err)
	}
	if pending.Answer.Name != repo || pending.Answer.Owner.Login != bob.Name {
		t.Errorf("a transfer that waits answered %+v, owned by %+v", pending.Answer.Name, pending.Answer.Owner)
	}
	if _, err := c.AcceptRepoTransfer(t.Context(), bob.Name, repo); err != nil {
		t.Fatal(err)
	}
	if got, err := c.RepoGet(t.Context(), world.User, repo); err != nil || got.Answer.Owner.Login != world.User {
		t.Errorf("once accepted = %+v, %v", got.Answer.Owner, err)
	}
}

// The repositories on disk that Forgejo does not know of are filtered by the name the server reads, query, where the document says pattern: an owner
// and a name, each of which may hold a *.
func TestWorkaroundUnadoptedQuery(t *testing.T) {
	c := fj(t)

	name := named(t, "disk")
	if _, err := world.InServer(t.Context(), "git", "init", "-q", "--bare", testenv.GitPath(world.User, name)); err != nil {
		t.Fatal(err)
	}
	ctx := noCancel(t)
	t.Cleanup(func() { _, _ = c.AdminDeleteUnadoptedRepository(ctx, world.User, name) })

	got, err := c.AdminUnadoptedList(t.Context(), forgejo.AdminUnadoptedListOptions{Query: world.User + "/" + name})
	if err != nil {
		t.Fatal(err)
	}
	if want := world.User + "/" + name; !slices.Contains(got.Answer, want) || len(got.Answer) != 1 {
		t.Errorf("filtered by %s = %v", name, got.Answer)
	}
}

// The server's own ActivityPub actor is handed back as it came: @context a list of addresses, which the one field declared for it cannot hold, and the
// actor beside it.
func TestWorkaroundActivityPubAnswers(t *testing.T) {
	c := fj(t)

	got, err := c.ActivitypubInstanceActor(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var actor struct {
		Context []string `json:"@context"`
		Type    string   `json:"type"`
		Inbox   string   `json:"inbox"`
	}
	if err := json.Unmarshal(got.Answer, &actor); err != nil {
		t.Fatalf("the actor = %s: %v", got.Answer, err)
	}
	if !slices.Contains(actor.Context, "https://www.w3.org/ns/activitystreams") || actor.Type != "Application" || !strings.HasSuffix(actor.Inbox, "/activitypub/actor/inbox") {
		t.Errorf("the actor = %s", got.Answer)
	}
}

// The runs and tasks of a repository take two statuses or events as the name sent once for each, where the document says once, joined by commas,
// which the server refuses.
func TestWorkaroundRepeatedLists(t *testing.T) {
	c := fj(t)
	repo := repoWithFiles(t, c, "lists")

	if _, err := c.ListActionRuns(t.Context(), world.User, repo, forgejo.ListActionRunsOptions{Status: []string{"success", "failure"}, Event: []string{"push", "workflow_dispatch"}}); err != nil {
		t.Errorf("runs with two statuses and two events: %v", err)
	}
	if _, err := c.ListActionTasks(t.Context(), world.User, repo, forgejo.ListActionTasksOptions{Status: []string{"success", "failure"}}); err != nil {
		t.Errorf("tasks with two statuses: %v", err)
	}
}

// putPackage publishes a generic package of one small file, as a person does with curl: the package registry is not part of the API the client is
// generated from.
func putPackage(t *testing.T, owner, name, version string) {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPut, world.Server+"/api/packages/"+owner+"/generic/"+name+"/"+version+"/notes.txt", strings.NewReader("packaged\n"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "token "+world.Token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("publishing %s %s: %s", name, version, resp.Status)
	}
	ctx := noCancel(t)
	t.Cleanup(func() { _, _ = world.Forgejo.DeletePackage(ctx, owner, "generic", name, version) })
}
