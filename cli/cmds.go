// Package cli implements the forgejo-mcp command line interface: the cobra commands, flag and config handling, and the MCP server exposing
// Forgejo's tools to AI clients.
package cli

import (
	"fmt"
	"strings"

	"github.com/katbyte/forgejo-mcp/tools"
	"github.com/katbyte/go-kt/version"
	"github.com/katbyte/pandorest/client"
	"github.com/spf13/cobra"
)

// firstSentence trims a tool description to its opening sentence, so the list stays one line per tool. A full stop that ends an abbreviation ends no
// sentence.
func firstSentence(s string) string {
	for from := 0; ; {
		i := strings.Index(s[from:], ". ")
		if i < 0 {
			return s
		}
		end := from + i
		if !endsInAbbreviation(s[:end+1]) {
			return s[:end+1]
		}
		from = end + 2
	}
}

// endsInAbbreviation reports whether a stretch of text ends in a dotted abbreviation rather than a sentence.
func endsInAbbreviation(s string) bool {
	lower := strings.ToLower(s)
	for _, abbr := range []string{"e.g.", "i.e.", "etc.", "vs."} {
		if strings.HasSuffix(lower, abbr) {
			return true
		}
	}

	return false
}

func Make() (*cobra.Command, error) {
	root := &cobra.Command{
		Use:   "forgejo-mcp [command]",
		Short: "forgejo-mcp is an MCP server and CLI for a Forgejo: its repositories, issues, pull requests, organizations and users",
		Long: `An MCP server (and CLI) for Forgejo: read and change its repositories, code, issues,
pull requests, releases, organizations, users and settings, and find what is wrong, from
an AI client such as Claude Code. One process works on one Forgejo, as the user its
access token belongs to.
Complete documentation is available at https://github.com/katbyte/forgejo-mcp`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Run \"forgejo-mcp help\" for more information about available forgejo-mcp commands.")

			return nil
		},
	}

	root.AddCommand(&cobra.Command{
		Use:           "version",
		Short:         "Print the version number of forgejo-mcp",
		Long:          `Print the version number of forgejo-mcp`,
		Args:          cobra.NoArgs,
		SilenceErrors: true,
		Run: func(cmd *cobra.Command, _ []string) {
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "forgejo-mcp "+version.Version)
		},
	})

	root.AddCommand(toolsCmd())
	root.AddCommand(infoCmd())
	root.AddCommand(serveCmd())

	if err := configureFlags(root); err != nil {
		return nil, fmt.Errorf("unable to configure flags: %w", err)
	}

	return root, nil
}

func toolsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "tools",
		Short: "List the tools and toolsets, and what the current flags would register",
		Long: `Lists every tool forgejo-mcp would register with the current flags, grouped by toolset,
with its kind (read, write or delete) and what it does.

Needs no server: it reports what would be registered, not what a Forgejo accepts.

  forgejo-mcp tools                               # the default sets (core and audit), reads only
  forgejo-mcp tools --toolsets all                # every tool that only reads
  forgejo-mcp tools --toolsets all --enable-write # and the ones that change something
  forgejo-mcp tools --toolsets all --enable-write --ask # those, each asking first
  forgejo-mcp tools -q                            # names only`,
		Args:          cobra.NoArgs,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cmd.SilenceUsage = true
			out := cmd.OutOrStdout()
			quiet, _ := cmd.Flags().GetBool("quiet")

			f := GetFlags()
			opts, err := f.ToolOptions()
			if err != nil {
				return err
			}
			list, err := tools.Describe(opts)
			if err != nil {
				return err
			}

			if quiet {
				for _, t := range list {
					_, _ = fmt.Fprintln(out, t.Name)
				}

				return nil
			}

			byset := map[string][]tools.ToolInfo{}
			counts := map[string]int{}
			asks := 0
			for _, t := range list {
				byset[t.Toolset] = append(byset[t.Toolset], t)
				counts[t.Kind]++
				if t.Asks {
					asks++
				}
			}

			// a tool that asks the person first says so beside its kind
			width := 6
			if asks > 0 {
				width = 12
			}

			for _, set := range tools.ToolsetOrder {
				in := byset[set]
				if len(in) == 0 {
					continue
				}
				_, _ = fmt.Fprintf(out, "\n%s (%d)\n", set, len(in))
				for _, t := range in {
					kind := t.Kind
					if t.Asks {
						kind += ", asks"
					}
					_, _ = fmt.Fprintf(out, "  %-32s %-*s %s\n", t.Name, width, kind, firstSentence(t.Description))
				}
			}
			_, _ = fmt.Fprintf(out, "\n%d tools: %d read, %d write, %d delete\n", len(list), counts["read"], counts["write"], counts["delete"])
			if asks > 0 {
				_, _ = fmt.Fprintf(out, "%d ask the person at the client before each call (--ask)\n", asks)
			}
			switch {
			case !f.EnableWrite:
				_, _ = fmt.Fprintln(out, "only tools that read are listed; --enable-write registers the ones that change something, and --enable-delete beside it the ones that delete; --ask beside them has each ask the person at the client first")
			case !f.EnableDelete:
				_, _ = fmt.Fprintln(out, "delete tools are hidden; --enable-delete registers them")
			default:
			}
			_, _ = fmt.Fprintf(out, "\ntoolsets: all, %s\n", strings.Join(tools.ToolsetNames(), ", "))
			_, _ = fmt.Fprintf(out, "families: %s\n", strings.Join(tools.FamilyNames(), ", "))
			_, _ = fmt.Fprintf(out, "select with --toolsets / FORGEJO_TOOLSETS; core is always included. Default is %s - use --toolsets all for every tool. --allow-tools adds tools to the sets by name, and with no --toolsets registers only the tools it names; --deny-tools takes tools away.\n", strings.Join(DefaultToolsets, ","))

			return nil
		},
	}
	cmd.Flags().BoolP("quiet", "q", false, "print tool names only")

	return cmd
}

func infoCmd() *cobra.Command {
	return &cobra.Command{
		Use:           "info",
		Short:         "Check connectivity and print the Forgejo's version and who the access token is",
		Long:          `Connects to the configured Forgejo and prints its address and version, and the user the access token belongs to, whom every tool acts as. A Forgejo that cannot be asked, or that refuses the access token, fails the command with the reason.`,
		Args:          cobra.NoArgs,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cmd.SilenceUsage = true
			out := cmd.OutOrStdout()

			fj, err := GetFlags().NewClient()
			if err != nil {
				return err
			}

			// the one call a server answers whoever asks, unless the token it is sent is wrong: Forgejo checks a token before anything else
			v, err := fj.GetVersion(cmd.Context())
			if client.IsUnauthorized(err) {
				return fmt.Errorf("the Forgejo at %s answers, and will not take the access token: %w", fj.Client.BaseURL, err)
			}
			if err != nil {
				return fmt.Errorf("the Forgejo at %s could not be asked: %w", fj.Client.BaseURL, err)
			}
			me, err := fj.UserGetCurrent(cmd.Context())
			if err != nil {
				return fmt.Errorf("the Forgejo %s at %s answers, and would not say whom the access token belongs to: %w", v.Answer.Version, fj.Client.BaseURL, err)
			}

			role := "a user"
			if me.Answer.IsAdmin {
				role = "an administrator"
			}
			_, _ = fmt.Fprintf(out, "Forgejo %s at %s, as %s, %s\n", v.Answer.Version, fj.Client.BaseURL, me.Answer.Login, role)

			return nil
		},
	}
}
