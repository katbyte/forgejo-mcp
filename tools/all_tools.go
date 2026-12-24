// Package tools defines the MCP tools exposed by forgejo-mcp, split by the resource they act on (repo.go, issue.go, ...). Tools are named
// resource-first (repo_*, issue_*, pull_*, audit_*) so they group by what they act on.
//
// One process works on one Forgejo, as the user its access token belongs to. Every tool is registered through add with a kind: read tools never change
// what Forgejo holds, write tools do and are only registered with --enable-write, and delete tools remove what cannot be put back and are only
// registered with --enable-delete as well. A session reads until it is told it may do more. --toolsets picks the groups a session needs, and
// --allow-tools / --deny-tools narrow the set further.
package tools

import (
	"context"
	"errors"
	"reflect"
	"slices"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Options controls which tools are registered.
type Options struct {
	// EnableWrite registers the tools that change something. Off unless the operator opts in: with nothing said, a session can only read.
	EnableWrite bool
	// EnableDelete registers the tools that delete. A delete is a change, so it needs EnableWrite too, and is refused without it rather than quietly
	// registering nothing.
	EnableDelete bool
	// Ask has each call of a tool that changes or deletes, as EnableWrite and EnableDelete load them, wait for the person at the client to say yes
	// first. It needs EnableWrite: with nothing loaded that changes, there is nothing to ask about. A client that cannot ask its user is refused.
	Ask bool
	// Toolsets, when set, restricts registration to the named groups (see Toolsets). "core" is always included, so a set can be asked for on its own.
	// Allow adds to them and Deny takes away.
	Toolsets []string
	// Allow names tools to register: exact names, prefix/suffix globs (repo_*, *_delete) or the "essential" preset. Beside Toolsets it adds those
	// tools to the sets; with no Toolsets it is the whole choice. A name or pattern that matches no tool is refused rather than registering nothing.
	Allow []string
	// Deny removes matching tools from whatever the two above chose: it is how a set is narrowed.
	Deny []string
}

// The kinds a tool is added with, in go-kt's registry's terms: a read tool never changes what Forgejo holds, a write tool does, and a delete tool
// removes what cannot be put back.
const (
	readTool   = mcpregistry.Read
	writeTool  = mcpregistry.Write
	deleteTool = mcpregistry.Delete
)

// registry is this application's tools and what they share. Which of them a session gets, and what each tells a client about itself, is go-kt's
// registry's work, so the allow and deny patterns are checked against every tool before any is registered.
type registry struct {
	// fj is the client for the one Forgejo this process works on
	fj *forgejo.Client
	// tools holds every tool queued, made when the first is (see queued)
	tools *mcpregistry.Registry
	// errorLog is where a handler's panic is logged; nil is the process's log
	errorLog func(format string, args ...any)
}

// queued is every tool queued so far, in go-kt's registry, which is made when the first tool is.
func (r *registry) queued() *mcpregistry.Registry {
	if r.tools == nil {
		r.tools = mcpregistry.New(mcpregistry.Config{
			Toolsets:       Toolsets,
			Essential:      EssentialTools,
			Hints:          toolHints,
			LogError:       r.errorLog,
			CleanAnswers:   answerLength,
			LeaveAsIs:      append(slices.Clone(handles), lined...),
			BlankAddresses: serverSaid,
			// most tools are never called in a session, and a built schema is most of what an idle server holds; the server is made with
			// server.FixedTools, and TestCheckSchemas builds them all
			SchemasOnFirstCall: true,
			// a dry run, and a call without confirm of a tool that takes it, change nothing, so with --ask they are run without asking
			DryRun:  "dry_run",
			Confirm: "confirm",
		})
	}

	return r.tools
}

// add queues a typed tool for registration. go-kt's registry sets the MCP annotations from kind and the tool's hints so clients can tell read-only
// from destructive tools without parsing descriptions, turns a panic in the handler into an ordinary tool error, and sends empty collections as []
// rather than null. Text in lines, as an issue's, is cleaned here first, keeping its lines (keepLines).
func add[In, Out any](r *registry, kind mcpregistry.Kind, t *mcp.Tool, h mcp.ToolHandlerFor[In, Out]) {
	mcpregistry.Add(r.queued(), kind, t, func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
		res, out, err := h(ctx, req, in)
		keepLines(reflect.ValueOf(&out).Elem())

		return res, out, err
	})
}

// RegisterAll adds every tool permitted by opts to the MCP server and returns the names registered. It fails when an allow/deny pattern matches no
// tool, so a typo cannot silently hide one.
func RegisterAll(server *mcp.Server, fj *forgejo.Client, opts Options) ([]string, error) {
	if err := opts.check(); err != nil {
		return nil, err
	}
	r := &registry{fj: fj}
	queueTools(r)

	return r.queued().Register(server, opts.selection())
}

// check refuses options that contradict themselves.
func (o *Options) check() error {
	if o.EnableDelete && !o.EnableWrite {
		return errors.New("--enable-delete needs --enable-write (FORGEJO_ENABLE_WRITE=true) beside it: a delete is a change, and no change is made without that")
	}
	if o.Ask && !o.EnableWrite {
		return errors.New("--ask needs --enable-write (FORGEJO_ENABLE_WRITE=true) beside it: it asks before each change that loads, and with none there is nothing to ask about")
	}

	return nil
}

// selection is the part of the options that chooses tools, as go-kt's registry takes it: its read-only is this application's default, which enabling
// writes lifts.
func (o *Options) selection() mcpregistry.Selection {
	return mcpregistry.Selection{
		ReadOnly:     !o.EnableWrite,
		EnableDelete: o.EnableDelete,
		Ask:          o.Ask,
		Toolsets:     o.Toolsets,
		Allow:        o.Allow,
		Deny:         o.Deny,
	}
}

// ToolInfo describes a registered tool without a server to register it on.
type ToolInfo = mcpregistry.Info

// described is every tool queued with no Forgejo behind it, for the answers that need none: registration never calls a client, only the handlers do.
func described() (*mcpregistry.Registry, error) {
	fj, err := forgejo.Connect("https://describe.invalid", "describe")
	if err != nil {
		return nil, err
	}
	r := &registry{fj: fj}
	queueTools(r)

	return r.queued(), nil
}

// Describe lists the tools opts would register, for `forgejo-mcp tools`. It needs no connectivity, and makes the same choice RegisterAll does.
func Describe(opts Options) ([]ToolInfo, error) {
	if err := opts.check(); err != nil {
		return nil, err
	}
	reg, err := described()
	if err != nil {
		return nil, err
	}

	return reg.Describe(opts.selection())
}

// ToolsetNames lists the curated toolsets, for help output.
func ToolsetNames() []string {
	return mcpregistry.New(mcpregistry.Config{Toolsets: Toolsets}).ToolsetNames()
}

// FamilyNames lists the resource prefixes accepted by --toolsets, for help output.
func FamilyNames() []string {
	reg, err := described()
	if err != nil {
		return nil
	}

	return reg.FamilyNames()
}
