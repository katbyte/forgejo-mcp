//go:build acceptance

package tools_test

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/katbyte/forgejo-mcp/lib/testenv"
	"github.com/katbyte/forgejo-mcp/tools"
	"github.com/katbyte/go-kt/mcp/acctest"
	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/go-kt/mcp/server"
	"github.com/katbyte/pandorest/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The fixtures every test stands on, made through the tools by the first journey: an organization, and a user who is not the administrator.
const (
	acme = "acme"
	bob  = "bob"
	// bobPassword is what testenv.Another signs bob in with to mint his token
	bobPassword = bob + "-password-123"
)

var (
	// world is the Forgejo under test
	world *testenv.World
	// suite is the one client session every test calls the tools through, and the record of what was called
	suite = &acctest.Suite{NotReady: testenv.NotConfigured}
	// bobs is bob, with a client of his own, for what someone else does
	bobs *testenv.Someone
	// calls is every request the tools and the tests sent, for the count at the end of a whole run of the operations they never reached
	calls client.Calls
)

// runSuite opens the throwaway, takes it on through the tools, runs the tests, and holds the run to having called every tool and leaked no secret,
// returning the code to exit with.
func runSuite(m *testing.M) int {
	if !testenv.Configured() {
		return m.Run() // every test skips
	}

	ctx := context.Background()
	var err error
	if world, err = testenv.Open(ctx, client.WithCalls(&calls)); err == nil {
		err = start(ctx)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "acceptance setup:", err)

		return 1
	}

	code := m.Run()
	removeBinary()

	if report := suite.LeakReport(); report != "" {
		fmt.Fprint(os.Stderr, report)
		code = 1
	}
	// every registered tool must have answered something above, not only refused it. Only a whole-suite run can say that, so a -run or -skip filter
	// skips the check. Which operations of the API the tools never sent a request to is said beside it, so what they leave untried is in view.
	if acctest.WholeRun() {
		fmt.Fprint(os.Stderr, testenv.Uncalled("the tools and their tests", calls.Seen(), testing.Verbose()))
		report, err := suite.CoverageReport()
		if err != nil {
			fmt.Fprintln(os.Stderr, "\n"+err.Error())
			code = 1
		}
		if report != "" {
			fmt.Fprint(os.Stderr, report)
			code = 1
		}
	}

	return code
}

// start connects the suite to an MCP server registering every tool for the Forgejo, and has the server take on its organization and second user
// through those tools.
func start(ctx context.Context) error {
	srv := mcp.NewServer(&mcp.Implementation{Name: "forgejo-mcp-acceptance", Version: "test"}, &mcp.ServerOptions{Capabilities: server.FixedTools()})
	if _, err := tools.RegisterAll(srv, world.Forgejo, tools.Options{Toolsets: []string{mcpregistry.All}, EnableWrite: true, EnableDelete: true}); err != nil {
		return err
	}
	connected, err := acctest.Connect(ctx, srv)
	if err != nil {
		return err
	}
	connected.Ready = true
	suite = connected
	suite.Secret(world.Token)
	suite.Secret(world.Password)

	return takeOn(ctx)
}

// takeOn makes the organization and bob through the tools, as the first journey of a fresh server, and leaves either as it is when it is there.
func takeOn(ctx context.Context) error {
	if _, err := suite.Invoke("org_get", map[string]any{"org": acme}); err != nil {
		if _, err := suite.Invoke("org_create", map[string]any{"name": acme, "full_name": "Acme", "description": "tools for everyone"}); err != nil {
			return fmt.Errorf("making %s: %w", acme, err)
		}
	}
	if _, err := suite.Invoke("user_get", map[string]any{"user": bob}); err != nil {
		if _, err := suite.Invoke("admin_user_create", map[string]any{"name": bob, "email": bob + "@example.com", "password": suite.Secret(bobPassword), "must_change": false}); err != nil {
			return fmt.Errorf("making %s: %w", bob, err)
		}
	}

	var err error
	bobs, err = world.Another(ctx, bob)
	if err == nil {
		suite.Secret(bobs.Token)
	}

	return err
}

// call invokes a tool that is to answer.
func call(t *testing.T, tool string, args map[string]any) map[string]any {
	t.Helper()

	return suite.Call(t, tool, args)
}

// refused invokes a tool that is to refuse, and gives what it said.
func refused(t *testing.T, tool string, args map[string]any) string {
	t.Helper()

	return suite.CallErr(t, tool, args)
}

// holds fails the test when text does not hold every one of the parts.
func holds(t *testing.T, what, text string, parts ...string) {
	t.Helper()

	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Errorf("%s = %q, wants %q in it", what, text, part)
		}
	}
}

// flat is an answer as one text, to look for something anywhere in it.
func flat(answer map[string]any) string {
	return fmt.Sprint(answer)
}

// changes is the changes a write answers, as one line.
func changes(t *testing.T, out map[string]any) string {
	t.Helper()

	return strings.Join(acctest.Texts(out["changes"]), "; ")
}

// names is one field of every row of a list in an answer.
func names(out map[string]any, list, field string) []string {
	rows := acctest.RowsOf(out[list])
	got := make([]string, 0, len(rows))
	for _, row := range rows {
		got = append(got, acctest.Str(row[field]))
	}

	return got
}

// named is a name for something a test makes, the test's own in the letters Forgejo takes for any name.
func named(t *testing.T, what string) string {
	t.Helper()

	name := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			return r
		}

		return '-'
	}, strings.ToLower(strings.TrimPrefix(t.Name(), "Test")))

	return "it-" + name + "-" + what
}

// noCancel is a test's context for its clean-ups, which run after the test's own has been cancelled.
func noCancel(t *testing.T) context.Context {
	t.Helper()

	return context.WithoutCancel(t.Context())
}

// repoFor makes a repository of acme's for one test, with a README on main, through the tools, and deletes it when the test ends. One a run cut short
// left behind is deleted first.
func repoFor(t *testing.T, what string) string {
	t.Helper()

	if world == nil {
		t.Skip(testenv.NotConfigured)
	}
	name := named(t, what)
	_, _ = world.Forgejo.RepoDelete(t.Context(), acme, name)
	call(t, "repo_create", map[string]any{"name": name, "owner": acme, "init": true, "default_branch": "main"})
	full := acme + "/" + name
	suite.DeleteLaterIfThere(t, "repo_delete", map[string]any{"repo": full, "confirm": true}, "no repository")

	return full
}

// write puts files on a branch of a repository through the tools, in one commit, and returns the commit.
func write(t *testing.T, repo, branch string, files map[string]string) string {
	t.Helper()

	ops := make([]any, 0, len(files))
	for path, content := range files {
		ops = append(ops, map[string]any{"op": "create", "path": path, "content": content})
	}

	return acctest.Str(call(t, "file_commit", map[string]any{"repo": repo, "branch": branch, "files": ops, "message": "files for the test"})["commit"])
}
