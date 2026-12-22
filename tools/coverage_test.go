package tools

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
)

// unwrapped are the operations no tool calls, each with why: the bar is every call Forgejo has, so one left out is a decision, written down.
var unwrapped = map[string]string{
	// the same call as another, which a tool makes instead
	"CreateOrgRepoDeprecated":      "CreateOrgRepo is the same call",
	"IssueDeleteCommentDeprecated": "IssueDeleteComment is the same call",
	"IssueEditCommentDeprecated":   "IssueEditComment is the same call",
	"UserTrackedTimes":             "RepoTrackedTimes with a user is the same call",
	"AdminSearchRunJobs":           "AdminGetActionRunJobs is the same call",
	"AdminGetAllOrgs":              "OrgGetAll is the same call for an administrator",
	"RenderMarkdownRaw":            "RenderMarkdown is the same call",
	// Forgejo makes and deletes tokens, and adds SSH keys, only for a user signed in with their password, and this server holds a token
	"UserCreateToken":       "needs a password sign-in",
	"UserCurrentPostKey":    "needs a password sign-in",
	"UserDeleteAccessToken": "needs a password sign-in",
	// a token any number of runners could register with, which Forgejo has replaced with registering each runner and giving it a key of its own
	"AdminGetRunnerRegistrationToken": "RegisterAdminRunner replaces it",
	"AdminGetRegistrationToken":       "RegisterAdminRunner replaces it",
	"OrgGetRunnerRegistrationToken":   "RegisterOrgRunner replaces it",
	"RepoGetRunnerRegistrationToken":  "RegisterRepoRunner replaces it",
	"UserGetRunnerRegistrationToken":  "RegisterUserRunner replaces it",
	// where another server delivers what it has to say, signed with that server's key; nothing a person sends
	"ActivitypubInstanceActorInbox": "only another server, signing with its own key, sends to an inbox",
	"ActivitypubPersonInbox":        "only another server, signing with its own key, sends to an inbox",
	"ActivitypubRepositoryInbox":    "only another server, signing with its own key, sends to an inbox",
	// the rest of ActivityPub answers another server's signed request only, refusing a token, or is the server's identity for other servers
	"ActivitypubPerson":              "answers only another server's signed request",
	"ActivitypubPersonActivity":      "answers only another server's signed request",
	"ActivitypubPersonActivityNote":  "answers only another server's signed request",
	"ActivitypubPersonFeed":          "answers only another server's signed request",
	"ActivitypubRepository":          "answers only another server's signed request",
	"ActivitypubRepositoryOutbox":    "answers only another server's signed request",
	"ActivitypubInstanceActor":       "the server's identity, for other servers",
	"ActivitypubInstanceActorOutbox": "always empty",
}

// TestEveryOperationIsWrapped proves every call the client has is made by some tool, or named in unwrapped with why not.
func TestEveryOperationIsWrapped(t *testing.T) {
	t.Parallel()

	called := map[string]bool{}
	// a call read whole or in part, as XEach, XComplete or XWindow, is a call of X
	call := regexp.MustCompile(`\.fj\.([A-Z][A-Za-z0-9]*?)(?:Each|Complete|Window)?\(`)
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		src, err := os.ReadFile(file) //nolint:gosec // G304: the package's own source files
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range call.FindAllStringSubmatch(string(src), -1) {
			called[m[1]] = true
		}
	}

	var missing []string
	known := map[string]bool{}
	for _, op := range forgejo.Operations {
		known[op.Name] = true
		why, skipped := unwrapped[op.Name]
		switch {
		case called[op.Name] && skipped:
			t.Errorf("%s is called by a tool and named in unwrapped (%s): take it out of unwrapped", op.Name, why)
		case !called[op.Name] && !skipped:
			missing = append(missing, op.Name)
		}
	}
	for name := range unwrapped {
		if !known[name] {
			t.Errorf("unwrapped names %s, which the client does not have", name)
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		t.Errorf("%d of %d operations are called by no tool and not named in unwrapped:\n%s", len(missing), len(forgejo.Operations), strings.Join(missing, "\n"))
	}
}
