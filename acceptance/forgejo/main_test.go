//go:build acceptance

// Package forgejo_test runs the client in sdk/forgejo against a throwaway Forgejo in Docker. It tests one thing: that every request the client builds
// is one a real server accepts, and that what the server answers decodes into the client's types without losing what it carries. The generated tests
// hold the client against its definitions; this holds it against the server, which the document behind those definitions only describes. Nothing
// here is about the tools; ../tools covers those.
//
// The suite refuses to run on any server but the one .scripts/testenv.sh started for it, told by the name the script gave it for this run.
//
//	make testacc-sdk                        # a server started and torn down
//
//	eval "$(.scripts/testenv.sh up)"         # or drive it by hand
//	go test -tags acceptance ./acceptance/forgejo/...
//	.scripts/testenv.sh down
package forgejo_test

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/katbyte/forgejo-mcp/lib/testenv"
	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/pandorest/client"
)

// world is the Forgejo under test, nil when the environment names none and every test skips.
var world *testenv.World

// calls is every request the suite's clients sent, for the count at the end of a whole run of the operations it never reached.
var calls client.Calls

func TestMain(m *testing.M) { os.Exit(runSuite(m)) }

// runSuite finds the Forgejo under test, makes sure it is the throwaway, and runs the tests, returning the code to exit with.
func runSuite(m *testing.M) int {
	if testenv.Configured() {
		var err error
		if world, err = testenv.Open(context.Background(), client.WithCalls(&calls)); err != nil {
			fmt.Fprintln(os.Stderr, "acceptance setup:", err)

			return 1
		}
	}

	// said once the tests are done
	defer func() {
		if world != nil && acctest.WholeRun() {
			fmt.Fprint(os.Stderr, testenv.Uncalled("the client's tests", calls.Seen(), testing.Verbose()))
		}
	}()

	return m.Run()
}

// fj is the client for the Forgejo under test, as its administrator. It skips the test when the environment names no server.
func fj(t *testing.T) *forgejo.Client {
	t.Helper()

	if world == nil {
		t.Skip(testenv.NotConfigured)
	}

	return world.Forgejo
}

// noCancel is a test's context for its clean-ups, which run after the test's own has been cancelled.
func noCancel(t *testing.T) context.Context {
	t.Helper()

	return context.WithoutCancel(t.Context())
}

// run tells this run's names from an earlier run's on a server kept between them.
var run = strconv.FormatInt(time.Now().Unix()%1_000_000, 36)

// named is a name for something a test makes, the test's own in the letters Forgejo takes for any name, and this run's.
func named(t *testing.T, what string) string {
	t.Helper()

	name := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			return r
		}

		return '-'
	}, strings.ToLower(strings.TrimPrefix(t.Name(), "Test")))

	return "it-" + name + "-" + what + "-" + run
}

// file is text as a file to upload, under its name.
func file(name, content string) client.File {
	return client.File{Name: name, Content: strings.NewReader(content)}
}

// b64 is text as Forgejo takes a file's content.
func b64(text string) string { return base64.StdEncoding.EncodeToString([]byte(text)) }
