// Package testenv is what the two live suites share: the throwaway Forgejo .scripts/testenv.sh started for them, the check that it is that server, a
// token for its administrator, and more users when a test needs someone else. The machinery for reading the environment is go-kt's (test/env).
//
// The SDK suite (../../acceptance/forgejo) drives the client in sdk/forgejo and the tool suite (../../acceptance/tools) drives the tools over MCP.
//
// It is also where something is done inside the server's container (InServer, SQL): a repository on disk that Forgejo does not know of, or a date
// moved back, is something no API of Forgejo's makes, and some of the audits look for exactly that.
package testenv

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/go-kt/test/env"
	"github.com/katbyte/pandorest/client"
)

const (
	// NotConfigured is why a live test skips when the environment names no throwaway server.
	NotConfigured = `FORGEJO_SERVER and FORGEJO_TEST_MARKER are not set: run "make testacc", or eval "$(.scripts/testenv.sh up)" first`

	// mintedAs is what the tokens a run mints are called on the server
	mintedAs = "forgejo-mcp-test"
	// execPatience is how long something run in the server's container is given
	execPatience = 2 * time.Minute
)

// environment is what .scripts/testenv.sh writes, every variable of which begins FORGEJO_.
var environment = env.New("FORGEJO")

// Configured reports whether the environment names a throwaway server: an address alone may be a real Forgejo a person works with, so the marker the
// script made has to be there too.
func Configured() bool {
	return environment.Server() != "" && environment.Get("TEST_MARKER") != ""
}

// World is the Forgejo a live suite runs against.
type World struct {
	// Server is the address the Forgejo answers on
	Server string
	// User and Password are the administrator the script made, and Token the access token this run minted for them
	User     string
	Password string
	Token    string
	// Forgejo is a client for the server as the administrator, with the token
	Forgejo *forgejo.Client

	// container is the container the server runs in
	container string
	// opts are the options every client made here is made with
	opts []client.Option
}

// Open finds the Forgejo under test, makes sure it is the throwaway the script started, and mints a token for its administrator. The options are for
// every client made here, the administrator's and those Another makes: client.WithCalls, to hold a run to what it called.
func Open(ctx context.Context, opts ...client.Option) (*World, error) {
	w := &World{
		Server:    strings.TrimSuffix(environment.Server(), "/"),
		User:      environment.Get("TEST_USER"),
		Password:  environment.Get("TEST_PASSWORD"),
		container: environment.Container(),
		opts:      opts,
	}
	if err := w.isTheThrowaway(ctx, environment.Get("TEST_MARKER")); err != nil {
		return nil, err
	}

	token, err := mint(ctx, w.Server, w.User, w.Password, opts...)
	if err != nil {
		return nil, err
	}
	w.Token = token
	if w.Forgejo, err = forgejo.Connect(w.Server, token, opts...); err != nil {
		return nil, err
	}

	return w, nil
}

// title is a page's title, which Forgejo makes its name.
var title = regexp.MustCompile(`(?is)<title>(.*?)</title>`)

// isTheThrowaway refuses a server whose front page does not carry the marker the script named it with for this run, so the suites never write to a
// Forgejo of anyone's.
func (w *World) isTheThrowaway(ctx context.Context, marker string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, w.Server+"/", http.NoBody)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("the Forgejo under test could not be asked: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	page, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}

	got := title.FindSubmatch(page)
	if len(got) < 2 || !strings.Contains(string(got[1]), marker) {
		return fmt.Errorf("the server at %s does not show the name %s gives it, so it is not the throwaway .scripts/testenv.sh started: the suites run nowhere else", w.Server, environment.Var("TEST_MARKER"))
	}

	return nil
}

// mint makes an access token for a user that may do anything, signing in with their password as Forgejo asks, and revokes the ones earlier runs made
// for them, told by their name.
func mint(ctx context.Context, server, user, password string, opts ...client.Option) (string, error) {
	basic, err := forgejo.WithBasicAuth(server, user, password, opts...)
	if err != nil {
		return "", err
	}

	held, err := basic.UserGetTokens(ctx, user)
	if err != nil {
		return "", fmt.Errorf("signing in as %s: %w", user, err)
	}
	for _, token := range held.Answer {
		if strings.HasPrefix(token.Name, mintedAs+"-") {
			if _, err := basic.UserDeleteAccessToken(ctx, user, strconv.FormatInt(token.Id, 10)); err != nil {
				return "", fmt.Errorf("revoking %s: %w", token.Name, err)
			}
		}
	}

	name := mintedAs + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	minted, err := basic.UserCreateToken(ctx, user, forgejo.CreateAccessTokenOption{Name: name, Scopes: []string{"all"}})
	if err != nil {
		return "", fmt.Errorf("minting a token for %s: %w", user, err)
	}
	if minted.Answer.Sha1 == "" {
		return "", errors.New("the server said it made a token and sent none")
	}

	return minted.Answer.Sha1, nil
}

// Someone is another user of the server, no administrator.
type Someone struct {
	Name     string
	Password string
	Token    string
	// Forgejo is a client for the server as them
	Forgejo *forgejo.Client
}

// Another makes a user who is no administrator, when there is none by that name yet, and a token for them.
func (w *World) Another(ctx context.Context, name string) (*Someone, error) {
	s := &Someone{Name: name, Password: name + "-password-123"}
	_, err := w.Forgejo.AdminCreateUser(ctx, forgejo.CreateUserOption{Username: name, Email: name + "@example.com", Password: s.Password, MustChangePassword: new(false)})
	if err != nil && !strings.Contains(err.Error(), "already exists") {
		return nil, fmt.Errorf("making %s: %w", name, err)
	}

	if s.Token, err = mint(ctx, w.Server, name, s.Password, w.opts...); err != nil {
		return nil, err
	}
	if s.Forgejo, err = forgejo.Connect(w.Server, s.Token, w.opts...); err != nil {
		return nil, err
	}

	return s, nil
}

// InServer runs a command inside the server's container as the user Forgejo runs as, and returns what it printed.
func (w *World) InServer(ctx context.Context, args ...string) (string, error) {
	return w.fed(ctx, "", args...)
}

// fed runs a command inside the server's container as InServer does, with stdin handed to it.
func (w *World) fed(ctx context.Context, stdin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, execPatience)
	defer cancel()

	cmd := exec.CommandContext(ctx, "docker", append([]string{"exec", "-i", "-u", "git", w.container}, args...)...) //nolint:gosec // G204: the container the script named, in a test
	cmd.Stdin = strings.NewReader(stdin)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		return out.String(), fmt.Errorf("%s in %s: %w: %s", strings.Join(args, " "), w.container, err, out.String())
	}

	return out.String(), nil
}

// SQL runs a statement on the server's own database: for what no API does, such as moving a date back so an audit finds something old.
func (w *World) SQL(ctx context.Context, statement string) (string, error) {
	return w.fed(ctx, statement, "sqlite3", "/data/gitea/gitea.db")
}

// Download is what a file's address on the server holds, fetched as the administrator: an attachment or a release's file, which Forgejo serves
// outside its API but lets a token fetch. An address anywhere else is refused, so a test never fetches from a server of anyone's.
func (w *World) Download(ctx context.Context, address string) (string, error) {
	if !strings.HasPrefix(address, w.Server+"/") {
		return "", fmt.Errorf("%s is not on the server under test, %s", address, w.Server)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, http.NoBody)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "token "+w.Token)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s answered %s", address, resp.Status)
	}

	return string(body), nil
}

// GitPath is where the server keeps a repository on disk.
func GitPath(owner, name string) string {
	return "/data/git/repositories/" + strings.ToLower(owner) + "/" + strings.ToLower(name) + ".git"
}

// Inside is the address of a repository as the server itself reaches it, from inside its container: for a mirror of one repository into another.
func Inside(owner, name string) string {
	return "http://127.0.0.1:3000/" + owner + "/" + name + ".git"
}

// SSHKey is a public SSH key made for this run, as an authorized_keys line: the private half is thrown away, as nothing here signs in with it.
func SSHKey(comment string) (string, error) {
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}

	var wire bytes.Buffer
	for _, part := range [][]byte{[]byte("ssh-ed25519"), public} {
		_ = binary.Write(&wire, binary.BigEndian, uint32(len(part))) //nolint:gosec // G115: a key part is a few dozen bytes
		wire.Write(part)
	}

	return "ssh-ed25519 " + base64.StdEncoding.EncodeToString(wire.Bytes()) + " " + comment, nil
}

// RunnerLabel is what a job runs on to be taken by the runner Runner starts. It runs in the runner's own container, which has little but a shell.
const RunnerLabel = "suite"

// runnerImage is Forgejo's own runner.
const runnerImage = "data.forgejo.org/forgejo/runner:13"

// Runner starts Forgejo's runner beside the server, as the runner Forgejo registered with uuid and token, to take the jobs that run on RunnerLabel.
// It shares the server's network, publishes nothing and is given no Docker. Stop it with the function it answers, which is safe to call twice.
func (w *World) Runner(ctx context.Context, uuid, token string) (stop func(), err error) {
	name := w.container + "-runner"
	stop = func() {
		_ = exec.CommandContext(context.WithoutCancel(ctx), "docker", "rm", "-f", name).Run() //nolint:gosec // G204: named for the script's container, in a test
	}
	stop()

	config := fmt.Sprintf("runner:\n  fetch_interval: 1s\n  labels: [%q]\nserver:\n  connections:\n    suite:\n      url: http://127.0.0.1:3000/\n      uuid: %s\n      token: %s\n", RunnerLabel+":host", uuid, token)
	run := exec.CommandContext(ctx, "docker", "run", "-d", "--name", name, "--network", "container:"+w.container, "-e", "CONFIG="+config, runnerImage, "sh", "-c", `printf '%s\n' "$CONFIG" > /tmp/config.yml && exec forgejo-runner daemon --config /tmp/config.yml`) //nolint:gosec // G204: as above
	if out, rerr := run.CombinedOutput(); rerr != nil {
		stop()

		return nil, fmt.Errorf("starting the runner: %w: %s", rerr, out)
	}

	return stop, nil
}

// RunnerWorkflow is a workflow a person starts by hand, of as many jobs as asked, each of which the runner Runner starts takes and finishes at once.
func RunnerWorkflow(jobs int) string {
	var b strings.Builder
	b.WriteString("on: [workflow_dispatch]\ndefaults:\n  run:\n    shell: sh\njobs:\n")
	for i := range jobs {
		fmt.Fprintf(&b, "  job%d:\n    runs-on: %s\n    steps:\n      - run: echo %d\n", i+1, RunnerLabel, i+1)
	}

	return b.String()
}

// GPG makes a GPG key for the email on the server, where Sign can use it, and gives its public half as gpg --armor --export prints it and its key id.
// zero asks for a key whose id starts with 0, or one whose does not: Forgejo's API cannot prove such a key once it is added, as it drops the 0 and
// then cannot find it, so a test says which it gets rather than failing one time in sixteen.
func (w *World) GPG(ctx context.Context, email string, zero bool) (armored, id string, err error) {
	home := "/tmp/gpg-" + strings.ReplaceAll(email, "@", "-")
	// the agent the last key started is stopped first, and the folder removed again if it takes a socket away while the folder is being removed
	fresh := "gpgconf --homedir " + home + " --kill all 2>/dev/null; for i in 1 2 3 4 5; do rm -rf " + home + " && break; sleep 0.2; done; mkdir -m 700 " + home
	for range 300 {
		if _, err = w.InServer(ctx, "sh", "-c", fresh); err != nil {
			return "", "", err
		}
		if _, err = w.InServer(ctx, "gpg", "--homedir", home, "--batch", "--passphrase", "", "--quick-gen-key", "forgejo-mcp test <"+email+">", "ed25519", "sign", "never"); err != nil {
			return "", "", err
		}
		listed, lerr := w.InServer(ctx, "gpg", "--homedir", home, "--with-colons", "--list-keys", email)
		if lerr != nil {
			return "", "", lerr
		}
		id = ""
		for line := range strings.SplitSeq(listed, "\n") {
			if fields := strings.Split(line, ":"); len(fields) > 4 && fields[0] == "pub" {
				id = fields[4]
			}
		}
		if id == "" {
			return "", "", fmt.Errorf("gpg made no key for %s: %s", email, listed)
		}
		if strings.HasPrefix(id, "0") != zero {
			continue
		}
		armored, err = w.InServer(ctx, "gpg", "--homedir", home, "--armor", "--export", email)

		return armored, id, err
	}

	which := "does not start"
	if zero {
		which = "starts"
	}

	return "", "", fmt.Errorf("in 300 tries gpg made no key for %s whose id %s with 0", email, which)
}

// Sign is a detached, armored signature of text with the key GPG made for the email.
func (w *World) Sign(ctx context.Context, email, text string) (string, error) {
	return w.fed(ctx, text, "gpg", "--homedir", "/tmp/gpg-"+strings.ReplaceAll(email, "@", "-"), "--armor", "--detach-sign", "--batch", "--pinentry-mode", "loopback", "--passphrase", "")
}
