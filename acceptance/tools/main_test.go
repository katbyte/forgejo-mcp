//go:build acceptance

// Package tools_test covers every tool against a throwaway Forgejo in Docker, so the shapes the tools read, the arguments they send and what they say
// are checked against the thing forgejo-mcp actually talks to rather than a stub.
//
// The suite refuses to run on any server but the one .scripts/testenv.sh started for it. Its first journey is the one a fresh server takes: an
// organization and a second user made through the tools, on which the rest stand. Every test makes what else it needs, named for itself, and removes
// it when it ends.
//
// A whole run fails when a registered tool was never seen to answer, or when a tool said a secret the suite gave it.
//
//	make testacc-tools                      # a server started and torn down
//
//	eval "$(.scripts/testenv.sh up)"         # or drive it by hand
//	go test -tags acceptance ./acceptance/tools/...
//	.scripts/testenv.sh down
package tools_test

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) { os.Exit(runSuite(m)) }
