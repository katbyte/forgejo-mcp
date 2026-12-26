package tools

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/forgejo-mcp/sdk/forgejotest"
	"github.com/katbyte/go-kt/mcp/acctest"
	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/go-kt/mcp/server"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The tools end to end against a canned Forgejo: the requests a handler makes and the answer it projects, without a container. The canned server
// holds every request against the API's definitions; the acceptance suite proves the canned answers match a server that is running.

// everything is the options that register every tool: the ones that change something, and the ones that delete.
var everything = Options{EnableWrite: true, EnableDelete: true}

// answered is every tool some test here saw answer, across every session the tests open.
var (
	answeredMu sync.Mutex
	answered   = map[string]bool{}
)

// TestMain fails a whole run in which some tool never answered, as the live suite does: a tool without a test of its own is a tool nothing shows works.
func TestMain(m *testing.M) {
	code := m.Run()
	if code == 0 && acctest.WholeRun() {
		if missing := untested(); len(missing) > 0 {
			fmt.Fprintf(os.Stderr, "\n%d tools no test here saw answer; every tool needs one:\n  %s\n", len(missing), strings.Join(missing, "\n  "))
			code = 1
		}
	}
	os.Exit(code)
}

// untested is every tool no session saw answer, by name.
func untested() []string {
	all, err := Describe(Options{Toolsets: []string{mcpregistry.All}, EnableWrite: true, EnableDelete: true})
	if err != nil {
		return []string{"(the tools could not be listed: " + err.Error() + ")"}
	}

	answeredMu.Lock()
	defer answeredMu.Unlock()

	var missing []string
	for _, tool := range all {
		if !answered[tool.Name] {
			missing = append(missing, tool.Name)
		}
	}
	slices.Sort(missing)

	return missing
}

// session connects an in-memory MCP client to a server registering every tool against a canned Forgejo, with the given options.
func session(t *testing.T, fj *forgejotest.Server, opts Options) *acctest.Suite {
	t.Helper()

	srv := newServer()
	opts.Toolsets = []string{mcpregistry.All}
	if _, err := RegisterAll(srv, fj.Client(), opts); err != nil {
		t.Fatal(err)
	}

	return connect(t, srv)
}

// newServer is an MCP server made as serve makes one, so a tool built on its first call tells no client the list changed.
func newServer() *mcp.Server {
	return mcp.NewServer(&mcp.Implementation{Name: "t", Version: "0"}, &mcp.ServerOptions{Capabilities: server.FixedTools()})
}

// unreachable is a client for a Forgejo that is never called, for the tests of which tools are registered.
func unreachable(t *testing.T) *forgejo.Client {
	t.Helper()

	fj, err := forgejo.Connect("http://127.0.0.1:1", forgejotest.Token)
	if err != nil {
		t.Fatal(err)
	}

	return fj
}

// register is the names RegisterAll registers for the options.
func register(t *testing.T, opts Options) []string {
	t.Helper()

	names, err := RegisterAll(newServer(), unreachable(t), opts)
	if err != nil {
		t.Fatal(err)
	}

	return names
}

// refused is what RegisterAll refuses the options with.
func refused(t *testing.T, opts Options) string {
	t.Helper()

	_, err := RegisterAll(newServer(), unreachable(t), opts)
	if err == nil {
		t.Errorf("%+v was accepted", opts)

		return ""
	}

	return err.Error()
}

// hostRegistry registers the tools queued on a registry the test built by hand, for what RegisterAll does not reach: a tool of the test's own.
func hostRegistry(t *testing.T, r *registry) *acctest.Suite {
	t.Helper()

	srv := newServer()
	if _, err := r.queued().Register(srv, mcpregistry.Selection{EnableWrite: true, EnableDelete: true}); err != nil {
		t.Fatal(err)
	}

	return connect(t, srv)
}

// connect opens an in-memory MCP client on a server, as go-kt's suite: every call goes through the protocol, as a client's does.
func connect(t *testing.T, srv *mcp.Server) *acctest.Suite {
	t.Helper()

	suite, err := acctest.Connect(t.Context(), srv)
	if err != nil {
		t.Fatal(err)
	}
	suite.Ready = true
	t.Cleanup(func() {
		names, err := Describe(Options{Toolsets: []string{mcpregistry.All}, EnableWrite: true, EnableDelete: true})
		if err == nil {
			answeredMu.Lock()
			for _, tool := range names {
				if suite.Calls(tool.Name).Answered > 0 {
					answered[tool.Name] = true
				}
			}
			answeredMu.Unlock()
		}
		_ = suite.Session.Close()
	})

	return suite
}

// listed is every tool a session was given, as a client sees them.
func listed(t *testing.T, suite *acctest.Suite) []*mcp.Tool {
	t.Helper()

	res, err := suite.Session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}

	return res.Tools
}
