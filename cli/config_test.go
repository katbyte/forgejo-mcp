package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/forgejo-mcp/tools"
	"github.com/spf13/cobra"
)

const (
	testServer = "http://forgejo:3000"
	// a pattern for tools
	repoGlob = "repo_*"
)

// load reads a command line as the binary does and fills the rest of the settings from the environment given and the settings file in home.
// Reading the settings is go-kt's and tested there; what is tested here is that every setting of this tool is read that way.
func load(t *testing.T, home string, env map[string]string, args ...string) (*FlagData, error) {
	t.Helper()

	root := &cobra.Command{Use: toolName}
	f := configureFlags(root)
	f.from.Home = home
	f.from.Getenv = func(name string) (string, bool) {
		value, set := env[name]

		return value, set
	}
	if err := root.ParseFlags(args); err != nil {
		t.Fatalf("ParseFlags: %v", err)
	}
	err := f.load(root)

	return f, err
}

// loaded is load with nothing in the environment or the home folder, failing the test when the command line is refused.
func loaded(t *testing.T, args ...string) *FlagData {
	t.Helper()

	f, err := load(t, t.TempDir(), nil, args...)
	if err != nil {
		t.Fatalf("%v: %v", args, err)
	}

	return f
}

func write(t *testing.T, dir, name, body string) string {
	t.Helper()

	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

// A flag beats the environment, and the environment the settings file, for this tool's own settings and the ones every server shares.
func TestSettingsComeFromFlagsTheEnvironmentAndTheHomeFile(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	write(t, home, ".forgejo-mcp", "SERVER=http://from-file:3000\nTOKEN=from-file\nENABLE_WRITE=true\nTOOLSETS=wiki, audit\nLISTEN=:1\nAUTH_TOKEN=from-file\n")

	f, err := load(t, home, map[string]string{"FORGEJO_SERVER": "http://from-env:3000", "FORGEJO_AUTH_TOKEN": "from-env", "FORGEJO_ENABLE_DELETE": "true", "FORGEJO_DENY_TOOLS": "zzyzx_*"}, flagServer, testServer, "--allow-tools", "zzyzx")
	if err != nil {
		t.Fatal(err)
	}
	if f.Server != testServer || f.Token != "from-file" {
		t.Errorf("this tool's settings: server %q, token from the file %t", f.Server, f.Token == "from-file")
	}
	if !f.Tools.EnableWrite || !f.Tools.EnableDelete || f.Tools.Ask || !slices.Equal(f.Tools.Toolsets, []string{"wiki", "audit"}) || !slices.Equal(f.Tools.Allow, []string{"zzyzx"}) || !slices.Equal(f.Tools.Deny, []string{"zzyzx_*"}) {
		t.Errorf("which tools = %+v", f.Tools)
	}
	if f.Serve.Listen != ":1" || f.Serve.AuthToken != "from-env" || f.Serve.AllowNoAuth || f.Serve.Name != toolName || f.Serve.EnvPrefix != envPrefix {
		t.Errorf("how it serves = %+v", f.Serve)
	}

	// with nothing anywhere, nothing is set: the tool only reads, over stdio
	if f := loaded(t); f.Server != "" || f.Token != "" || f.Tools.EnableWrite || f.Tools.EnableDelete || f.Tools.Ask || f.Serve.Listen != "" || f.Serve.AllowNoAuth {
		t.Errorf("with nothing given = %+v", f)
	}
}

// --config names a settings file to read in place of the one in home, and a name in either that is no setting stops the start. --read-only was a
// setting once: a file that still holds it is told so, and not quietly left to do nothing.
func TestTheSettingsFile(t *testing.T) {
	t.Parallel()

	home, elsewhere := t.TempDir(), t.TempDir()
	write(t, home, ".forgejo-mcp", "SERVER=http://from-home:3000\nTOKEN=from-home\n")
	named := write(t, elsewhere, "work", "SERVER=http://from-named:3000\n")

	for name, how := range map[string]struct {
		env  map[string]string
		args []string
	}{
		"the flag":     {nil, []string{"--config", named}},
		"the variable": {map[string]string{"FORGEJO_CONFIG": named}, nil},
	} {
		if f, err := load(t, home, how.env, how.args...); err != nil || f.Server != "http://from-named:3000" || f.Token != "" {
			t.Errorf("a file named by %s: server %q, token set %t, %v; want the named file alone", name, f.Server, f.Token != "", err)
		}
	}

	const token = "a-token-no-error-may-hold"
	for name, body := range map[string]string{"READ_ONLY": "SERVER=" + testServer + "\nREAD_ONLY=true\n", "ENABLE_WRITES": "ENABLE_WRITES=true\nTOKEN=" + token + "\n"} {
		wrong := t.TempDir()
		path := write(t, wrong, ".forgejo-mcp", body)
		if _, err := load(t, wrong, nil); err == nil || !strings.Contains(err.Error(), name+" in "+path+" names no setting") || strings.Contains(err.Error(), token) {
			t.Errorf("a file holding %s: %v, want the start stopped naming it and the file", name, err)
		}
	}
}

// The client is made only with a server and a token, as every Forgejo call this tool makes needs one, and an address that will not do is refused before
// anything is asked of it.
func TestNewClient(t *testing.T) {
	t.Parallel()

	if _, err := loaded(t).NewClient(); err == nil || !strings.Contains(err.Error(), "no server is configured") || !strings.Contains(err.Error(), "FORGEJO_SERVER") {
		t.Errorf("no server = %v", err)
	}
	if _, err := loaded(t, flagServer, testServer, flagToken, "  ").NewClient(); err == nil || !strings.Contains(err.Error(), "no access token is configured") || !strings.Contains(err.Error(), "FORGEJO_TOKEN") {
		t.Errorf("a server and no token = %v", err)
	}

	fj, err := loaded(t, flagServer, testServer+"/", flagToken, " a-token ").NewClient()
	if err != nil || fj.Client.BaseURL != testServer {
		t.Errorf("a server and a token = %v, %v", fj, err)
	}

	if _, err := loaded(t, flagServer, "ftp://forgejo", flagToken, "a-token").NewClient(); err == nil || !strings.Contains(err.Error(), "must be the address") {
		t.Errorf("an address that is none = %v", err)
	}
}

// options is the tool options the flags given come to; it fails the test when they are refused.
func options(t *testing.T, args ...string) tools.Options {
	t.Helper()

	opts, err := loaded(t, args...).ToolOptions()
	if err != nil {
		t.Fatalf("%v: %v", args, err)
	}

	return opts
}

// The binary registers core and the audits unless told otherwise, with nothing that changes anything, and an allow list given with no toolsets chooses
// from every tool.
func TestToolOptions(t *testing.T) {
	t.Parallel()

	opts := options(t)
	if !slices.Equal(opts.Toolsets, DefaultToolsets) || !slices.Equal(DefaultToolsets, []string{"core", "audit"}) || opts.EnableWrite || opts.EnableDelete || len(opts.Allow) != 0 {
		t.Errorf("with nothing asked for = %+v", opts)
	}

	opts = options(t, "--allow-tools", repoGlob)
	if len(opts.Toolsets) != 0 || !slices.Equal(opts.Allow, []string{repoGlob}) {
		t.Errorf("an allow list alone = %+v, want it to choose from every tool", opts)
	}

	opts = options(t, "--toolsets", "wiki,all", "--allow-tools", repoGlob, "--deny-tools", "*_get", "--enable-write", flagDelete)
	if !slices.Equal(opts.Toolsets, []string{"wiki", "all"}) || !slices.Equal(opts.Allow, []string{repoGlob}) || !slices.Equal(opts.Deny, []string{"*_get"}) || !opts.EnableWrite || !opts.EnableDelete {
		t.Errorf("everything asked for = %+v", opts)
	}
}

// A session only reads unless writes are enabled, and deletes and asking are changes: each is refused with writes off, naming this tool's variable.
func TestTheWriteSwitch(t *testing.T) {
	t.Parallel()

	if opts := options(t, "--enable-write"); !opts.EnableWrite || opts.EnableDelete {
		t.Errorf("--enable-write = %+v, want writes and no deletes", opts)
	}

	for _, alone := range []string{flagDelete, "--ask"} {
		if _, err := loaded(t, alone).ToolOptions(); err == nil || !strings.Contains(err.Error(), alone+" needs --enable-write (FORGEJO_ENABLE_WRITE=true)") {
			t.Errorf("%s with writes off = %v", alone, err)
		}
	}
}
