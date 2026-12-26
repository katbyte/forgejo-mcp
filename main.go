// Package main implements forgejo-mcp, an MCP server and CLI for a Forgejo: its repositories, issues, pull requests, organizations and users.
package main

import (
	"os"

	c "github.com/gookit/color"
	"github.com/katbyte/forgejo-mcp/cli"
	"github.com/katbyte/go-kt/clog"
)

func main() {
	// the log level comes from FORGEJO_LOG; read it once here, before anything logs
	clog.SetLevelFromEnv("FORGEJO_LOG")

	if err := cli.Make().Execute(); err != nil {
		clog.Log.Error(c.Sprintf("<red>forgejo-mcp:</> %v", err))

		os.Exit(1)
	}

	os.Exit(0)
}
