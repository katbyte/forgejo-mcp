package tools

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/katbyte/forgejo-mcp/sdk/forgejotest"
	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// askingSession is a session of every tool the options load, to a client that answers each question it is asked with reply. asked is what it has
// been asked so far.
func askingSession(t *testing.T, fj *forgejotest.Server, opts Options, reply string) (cs *mcp.ClientSession, asked func() []string) {
	t.Helper()

	srv := newServer()
	opts.Toolsets = []string{mcpregistry.All}
	if _, err := RegisterAll(srv, fj.Client(), opts); err != nil {
		t.Fatal(err)
	}

	st, ct := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(context.Background(), st, nil); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var questions []string
	answer := func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		mu.Lock()
		defer mu.Unlock()
		questions = append(questions, req.Params.Message)

		return &mcp.ElicitResult{Action: reply}, nil
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "0"}, &mcp.ClientOptions{ElicitationHandler: answer}).Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	return cs, func() []string {
		mu.Lock()
		defer mu.Unlock()

		return slices.Clone(questions)
	}
}

// called calls a tool and says whether it was refused.
func called(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (refused bool) {
	t.Helper()

	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}

	return res.IsError
}

// With Ask, each call of a tool that changes runs only once the person at the client says yes to it. A tool that only reads is not asked about,
// and neither is a call that only shows what it would do: a dry run, or a delete without confirm.
func TestAsk(t *testing.T) {
	t.Parallel()

	label := map[string]any{"repo": "acme/tools", "name": "kind/feature", "color": "0f0"}
	for _, reply := range []string{"accept", "decline", "cancel"} {
		t.Run(reply, func(t *testing.T) {
			t.Parallel()

			fj := withLabels(t)
			fj.AnswerMade("POST /repos/acme/tools/labels", `{"id":12,"name":"kind/feature","color":"00ff00"}`)
			fj.AnswerNothing("DELETE /repos/acme/tools/labels/11")
			cs, asked := askingSession(t, fj, Options{EnableWrite: true, EnableDelete: true, Ask: true}, reply)

			if called(t, cs, "label_list", map[string]any{"repo": "acme/tools"}) || called(t, cs, "label_create", map[string]any{"repo": "acme/tools", "name": "kind/feature", "color": "0f0", "dry_run": true}) || called(t, cs, "label_delete", map[string]any{"repo": "acme/tools", "label": "bug"}) {
				t.Error("a read, a dry run or a delete without confirm was refused")
			}
			if got := asked(); len(got) != 0 {
				t.Errorf("a call that changes nothing was asked about: %q", got)
			}

			refusedCreate := called(t, cs, "label_create", label)
			refusedDelete := called(t, cs, "label_delete", map[string]any{"repo": "acme/tools", "label": "bug", "confirm": true})
			got := asked()
			if len(got) != 2 || !strings.Contains(got[0], "run label_create?") || !strings.Contains(got[0], "name: kind/feature") || !strings.Contains(got[1], "run label_delete? It deletes.") || strings.Contains(got[1], "confirm") {
				t.Errorf("the questions = %q, want one for each call, naming the tool and what it was called with", got)
			}

			sent := len(fj.Requests("POST /repos/acme/tools/labels")) + len(fj.Requests("DELETE /repos/acme/tools/labels/11"))
			if reply == "accept" {
				if refusedCreate || refusedDelete || sent != 2 {
					t.Errorf("said yes: refused %v and %v, %d sent, want both done", refusedCreate, refusedDelete, sent)
				}

				return
			}
			if !refusedCreate || !refusedDelete || sent != 0 {
				t.Errorf("said %s: refused %v and %v, %d sent, want both refused and nothing sent", reply, refusedCreate, refusedDelete, sent)
			}
		})
	}
}

// A client that cannot ask its user is refused a tool that asks, and Ask without EnableWrite is refused, as nothing would be there to ask about.
func TestAskNeedsAClientThatAsksAndWrites(t *testing.T) {
	t.Parallel()

	fj := withLabels(t)
	suite := session(t, fj, Options{EnableWrite: true, Ask: true})
	holds(t, "a client that cannot ask", suite.CallErr(t, "label_create", map[string]any{"repo": "acme/tools", "name": "kind/feature", "color": "0f0"}), "cannot ask its user")
	none(t, fj, "POST /repos/acme/tools/labels")

	holds(t, "ask without writes", refused(t, Options{Ask: true}), "--ask needs --enable-write")
}
