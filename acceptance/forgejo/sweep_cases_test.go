//go:build acceptance

package forgejo_test

import (
	"net/http"

	"github.com/katbyte/pandorest/sweep"
)

// Why a read cannot simply answer with something on the suite's server, for the reasons that are true of many.
const (
	// an artifact is a file a job keeps, sent with an action the runner fetches from the internet
	noArtifact = "the suite's jobs keep no artifact: one is sent with an action fetched from the internet, which the suite does not reach"
	// ActivityPub is how one server reads another, which signs what it asks with a key of its own
	federated = "an ActivityPub read must be signed by another server's key, and a token is refused"
	// an activity is one another server was sent, and the suite's server has no other to send to
	noActivity = "the suite's server has sent no activity, which is what it tells another server that follows one of its users, and is asked for the one it has not before the signature is looked at"
	// a server signs what it commits only with a key it is set up with
	noSigningKey = "the suite's server is not set up with a key to sign its own commits with, which is how Forgejo comes"
)

// nothing is the path of something of a kind the suite's server has none of: no one thing has this number.
const nothing = "999999"

// sweepCases are the reads that cannot simply answer with something on the sweep's fixtures, each with why, and the reads that share a path's name
// with another and so are given their own value.
func sweepCases(ids sweepIDs) map[string]sweep.Case {
	return map[string]sweep.Case{
		// an id under a name another read uses for another kind of thing
		"OrgGetLabel":                    {Path: map[string]string{"id": id(ids.orgLabel)}},
		"OrgGetHook":                     {Path: map[string]string{"id": id(ids.orgHook)}},
		"IssueGetIssueAttachment":        {Path: map[string]string{"attachment_id": id(ids.issueFile)}},
		"IssueGetIssueCommentAttachment": {Path: map[string]string{"attachment_id": id(ids.commentFile)}},
		"RepoPullRequestIsMerged":        {Path: map[string]string{"index": id(ids.merged)}},
		"RepoSyncForkBranchInfo":         {Path: map[string]string{"owner": ids.me, "repo": ids.fork}},
		"RepoSyncForkDefaultInfo":        {Path: map[string]string{"owner": ids.me, "repo": ids.fork}},
		"GetAdminRunner":                 {Path: map[string]string{"runner_id": id(ids.serverRunner)}},
		"GetOrgRunner":                   {Path: map[string]string{"runner_id": id(ids.orgRunner)}},
		"GetUserRunner":                  {Path: map[string]string{"runner_id": id(ids.userRunner)}},
		// reading a notification marks it read, and the lists hold only unread ones unless asked for all
		"NotifyGetList":     {Options: map[string]any{"All": true}},
		"NotifyGetRepoList": {Options: map[string]any{"All": true}},

		"ActivitypubPerson":             {Status: http.StatusBadRequest, Why: federated},
		"ActivitypubPersonFeed":         {Status: http.StatusBadRequest, Why: federated},
		"ActivitypubRepository":         {Status: http.StatusBadRequest, Why: federated},
		"ActivitypubPersonActivity":     {Path: map[string]string{"activity-id": nothing}, Status: http.StatusNotFound, Why: noActivity},
		"ActivitypubPersonActivityNote": {Path: map[string]string{"activity-id": nothing}, Status: http.StatusNotFound, Why: noActivity},

		"AdminListHooks": {Empty: "a hook the API makes here is a default one, copied to each repository made after it, and this lists only system hooks, which the API cannot make"},

		"UserSearchRunJobs": {Empty: "the sweep's job that waits for a runner is in its organization's repository, and this lists only those in the user's own"},

		"OrgListQuotaArtifacts":  {Empty: noArtifact},
		"UserListQuotaArtifacts": {Empty: noArtifact},

		"GetSigningKey":    {Empty: noSigningKey},
		"RepoSigningKey":   {Empty: noSigningKey},
		"GetSSHSigningKey": {Status: http.StatusNotFound, Why: noSigningKey},
	}
}
