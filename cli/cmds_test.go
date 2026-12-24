package cli

import (
	"bytes"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/forgejo-mcp/sdk/forgejotest"
	"github.com/katbyte/forgejo-mcp/tools"
	"github.com/spf13/viper"
)

// viper is global, so none of these can run in parallel.
const (
	coreTool   = "repo_list"
	cmdServe   = "serve"
	flagServer = "--server"
	flagToken  = "--token"
)

// isolate keeps a developer's own settings out of a run: with a real server configured in ~/.forgejo-mcp or the environment, info would connect to it.
func isolate(t *testing.T) {
	t.Helper()

	viper.Reset()
	t.Cleanup(viper.Reset)
	t.Setenv("HOME", t.TempDir())
	t.Chdir(t.TempDir())
	for _, env := range envNames {
		t.Setenv(env, "")
	}
}

// run executes the command tree the binary builds and returns what it printed.
func run(t *testing.T, args ...string) (string, error) {
	t.Helper()

	isolate(t)

	root, err := Make()
	if err != nil {
		t.Fatalf("Make: %v", err)
	}
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)
	err = root.Execute()

	return out.String(), err
}

//nolint:paralleltest // viper is global state; Make mutates it
func TestMakeBuildsTheCommands(t *testing.T) {
	out, err := run(t, "--help")
	if err != nil {
		t.Fatalf("--help: %v", err)
	}
	for _, want := range []string{cmdServe, "info", "version", "tools"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q is missing from --help:\n%s", want, out)
		}
	}

	out, err = run(t)
	if err != nil || !strings.Contains(out, "forgejo-mcp help") {
		t.Errorf("bare invocation = %q, %v", out, err)
	}
}

//nolint:paralleltest // viper is global state; Make mutates it
func TestVersionCommand(t *testing.T) {
	out, err := run(t, "version")
	if err != nil || !strings.HasPrefix(out, "forgejo-mcp ") {
		t.Errorf("version = %q, %v", out, err)
	}
}

// A command that talks to the Forgejo refuses to start without one and a token for it, before any connection is attempted, and says what is missing;
// and one that could only serve what it should not is refused as well.
//
//nolint:paralleltest // viper is global state; Make mutates it
func TestCommandsNeedAServer(t *testing.T) {
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"info with nothing":              {[]string{"info"}, "no server is configured"},
		"serve with nothing":             {[]string{cmdServe}, "no server is configured"},
		"serve with no token":            {[]string{cmdServe, flagServer, testServer}, "no access token is configured"},
		"serve with no address in it":    {[]string{cmdServe, flagServer, "forgejo", flagToken, forgejotest.Token}, "must be the address"},
		"serve with a password in it":    {[]string{cmdServe, flagServer, "http://admin:hunter2@forgejo:3000", flagToken, forgejotest.Token}, "must not contain credentials"},
		"serve over http with no bearer": {[]string{cmdServe, flagServer, testServer, flagToken, forgejotest.Token, "--listen", "127.0.0.1:0"}, "FORGEJO_AUTH_TOKEN"},
		"serve with an unknown toolset":  {[]string{cmdServe, flagServer, testServer, flagToken, forgejotest.Token, "--toolsets", "nope"}, `unknown toolset "nope"`},
		"serve deleting without writing": {[]string{cmdServe, flagServer, testServer, flagToken, forgejotest.Token, "--enable-delete"}, "--enable-delete needs --enable-write"},
		"serve read-only and writing":    {[]string{cmdServe, flagServer, testServer, flagToken, forgejotest.Token, "--read-only", "--enable-write"}, "contradict"},
	} {
		_, err := run(t, tc.args...)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s = %v, want an error saying %q", name, err, tc.want)
		}
		if err != nil && (strings.Contains(err.Error(), "hunter2") || strings.Contains(err.Error(), forgejotest.Token)) {
			t.Errorf("%s repeats a secret given: %v", name, err)
		}
	}
}

// info asks the Forgejo its version and whom the token belongs to, and tells a server that is not there from one that will not take the token.
//
//nolint:paralleltest // viper is global state; Make mutates it
func TestInfoCommand(t *testing.T) {
	const version = `{"version":"15.0.14+gitea-1.22.0"}`

	fj := forgejotest.New(t)
	fj.Answer("GET /version", version)
	fj.Answer("GET /user", `{"id":1,"login":"alice","is_admin":true}`)

	info := func() (string, error) { return run(t, "info", flagServer, fj.URL, flagToken, forgejotest.Token) }
	out, err := info()
	if err != nil {
		t.Fatalf("info: %v\n%s", err, out)
	}
	if want := "Forgejo 15.0.14+gitea-1.22.0 at " + fj.URL + ", as alice, an administrator"; !strings.Contains(out, want) {
		t.Errorf("%q missing from info:\n%s", want, out)
	}
	if strings.Contains(out, forgejotest.Token) {
		t.Errorf("info printed the token:\n%s", out)
	}

	fj.Answer("GET /user", `{"id":2,"login":"bob","is_admin":false}`)
	if out, err = info(); err != nil || !strings.Contains(out, "as bob, a user") {
		t.Errorf("info as someone who is no administrator = %q, %v", out, err)
	}

	// one that answers and will not say who the token is says so, with its version
	fj.Fail("GET /user", http.StatusForbidden, "token does not have at least one of required scope(s): [read:user]")
	if _, err = info(); err == nil || !strings.Contains(err.Error(), "the Forgejo 15.0.14+gitea-1.22.0 at "+fj.URL+" answers, and would not say whom") {
		t.Errorf("info with the user unreadable = %v", err)
	}

	// one that is not there is told from one that will not take the token
	fj.Fail("GET /version", http.StatusBadGateway, "Bad Gateway")
	if _, err = info(); err == nil || !strings.Contains(err.Error(), "could not be asked") {
		t.Errorf("info of a Forgejo that does not answer = %v", err)
	}
	fj.Unauthorized()
	if _, err = info(); err == nil || !strings.Contains(err.Error(), "answers, and will not take the access token") || !strings.Contains(err.Error(), "it is wrong, or was deleted") {
		t.Errorf("info with the token refused = %v", err)
	}
}

// `forgejo-mcp tools` needs no server, so it has to work with nothing configured.
//
//nolint:paralleltest // viper is global state; Make mutates it
func TestToolsCommand(t *testing.T) {
	out, err := run(t, "tools")
	if err != nil {
		t.Fatalf("tools: %v", err)
	}

	// the default is core and the audits, so their tools are listed, every one a read, and counted
	core, audits := tools.Toolsets["core"], tools.Toolsets["audit"]
	listed := len(core) + len(audits)
	for _, want := range slices.Concat([]string{fmt.Sprintf("core (%d)", len(core)), fmt.Sprintf("audit (%d)", len(audits)), fmt.Sprintf("%d tools: %d read, 0 write, 0 delete", listed, listed)}, core, audits) {
		if !strings.Contains(out, want) {
			t.Errorf("%q missing from `tools`:\n%s", want, out)
		}
	}
	// and it says how to get more
	for _, want := range []string{"toolsets: all, ", "families: ", "--toolsets all", "only tools that read are listed; --enable-write registers the ones that change something", "--enable-delete", "FORGEJO_TOOLSETS", "Default is core,audit"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q missing from the footer:\n%s", want, out)
		}
	}
	for line := range strings.SplitSeq(out, "\n") {
		if strings.HasPrefix(line, "families: ") && (!strings.Contains(line, "server") || !strings.Contains(line, "repo")) {
			t.Errorf("the families listed = %q", line)
		}
	}
	// one line a tool: its name, its kind and its first sentence
	for line := range strings.SplitSeq(out, "\n") {
		if strings.Contains(line, coreTool) && (!strings.Contains(line, " read ") || strings.Count(line, ". ") > 0) {
			t.Errorf("the line for %s is not its name, kind and one sentence: %q", coreTool, line)
		}
	}
}

//nolint:paralleltest // viper is global state; Make mutates it
func TestToolsCommandSelections(t *testing.T) {
	out, err := run(t, "tools", "--toolsets", "wiki", "-q")
	if err != nil {
		t.Fatalf("tools --toolsets wiki: %v", err)
	}
	// -q prints names only: the set asked for, and core beside it
	listed := strings.Fields(out)
	for _, name := range listed {
		if !strings.HasPrefix(name, "wiki_") && !slices.Contains(tools.Toolsets["core"], name) {
			t.Errorf("tools --toolsets wiki -q lists %s, which is neither a wiki tool nor core's", name)
		}
	}
	if !slices.Contains(listed, coreTool) || !slices.Contains(listed, "wiki_read") || slices.Contains(listed, "wiki_write") || strings.Contains(out, " read ") {
		t.Errorf("tools --toolsets wiki -q = %q", out)
	}

	// an allow list with no toolsets chooses from every tool
	out, err = run(t, "tools", "--allow-tools", "repo_l*,server_info", "--deny-tools", "server_*,repo_languages", "-q")
	if err != nil || strings.TrimSpace(out) != coreTool {
		t.Errorf("tools --allow-tools repo_l*,server_info --deny-tools server_*,repo_languages -q = %q, %v", out, err)
	}

	// beside a toolset it adds what it names to the set, and core comes with the set
	out, err = run(t, "tools", "--toolsets", "wiki", "--allow-tools", "label_create", "--enable-write", "-q")
	if listed = strings.Fields(out); err != nil || !slices.Contains(listed, "label_create") || !slices.Contains(listed, "wiki_write") || !slices.Contains(listed, coreTool) || slices.Contains(listed, "label_edit") || slices.Contains(listed, "wiki_delete") {
		t.Errorf("tools --toolsets wiki --allow-tools label_create --enable-write -q = %q, %v", out, err)
	}

	// what the listing says is held back follows what was enabled
	out, err = run(t, "tools", "--toolsets", "all", "--enable-write")
	if err != nil || !strings.Contains(out, "delete tools are hidden; --enable-delete registers them") || strings.Contains(out, "only tools that read") {
		t.Errorf("with --enable-write: %v\n%s", err, out)
	}
	out, err = run(t, "tools", "--toolsets", "all", "--enable-write", "--enable-delete")
	if err != nil || strings.Contains(out, "hidden") || strings.Contains(out, "only tools that read") {
		t.Errorf("with everything enabled the listing still says something is held back: %v\n%s", err, out)
	}
	// --ask marks each tool that changes, loads none itself, and needs --enable-write
	out, err = run(t, "tools", "--toolsets", "all", "--enable-write", "--ask")
	if err != nil || !strings.Contains(out, "write, asks") || strings.Contains(out, "read, asks") || strings.Contains(out, "delete, asks") || !strings.Contains(out, "ask the person at the client before each call (--ask)") || !strings.Contains(out, "delete tools are hidden") {
		t.Errorf("with --enable-write --ask: %v\n%s", err, out)
	}
	if _, err = run(t, "tools", "--ask"); err == nil || !strings.Contains(err.Error(), "--ask needs --enable-write") {
		t.Errorf("tools --ask alone = %v", err)
	}
	if _, err = run(t, "tools", "--read-only", "--ask"); err == nil || !strings.Contains(err.Error(), "--read-only and --ask contradict") {
		t.Errorf("tools --read-only --ask = %v", err)
	}
	// a delete is a change, and --read-only is the opposite of --enable-write
	if _, err = run(t, "tools", "--enable-delete"); err == nil || !strings.Contains(err.Error(), "--enable-delete needs --enable-write") {
		t.Errorf("tools --enable-delete alone = %v", err)
	}
	if _, err = run(t, "tools", "--read-only", "--enable-write"); err == nil || !strings.Contains(err.Error(), "contradict") {
		t.Errorf("tools --read-only --enable-write = %v", err)
	}

	if _, err = run(t, "tools", "--toolsets", "nope"); err == nil || !strings.Contains(err.Error(), "core") || !strings.Contains(err.Error(), "repo") {
		t.Errorf("an unknown toolset = %v, want an error naming the sets and families", err)
	}
}

func TestFirstSentence(t *testing.T) {
	t.Parallel()

	for _, c := range []struct{ in, want string }{
		{"One thing. And then another.", "One thing."},
		{"No full stop at all", "No full stop at all"},
		{"Trailing full stop.", "Trailing full stop."},
		{"A branch, e.g. main. Then more.", "A branch, e.g. main."},
		{"Ends in etc. and goes on", "Ends in etc. and goes on"},
		{"", ""},
	} {
		if got := firstSentence(c.in); got != c.want {
			t.Errorf("firstSentence(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
