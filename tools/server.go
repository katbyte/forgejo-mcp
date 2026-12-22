package tools

import (
	"context"
	"fmt"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/go-kt/version"
	"github.com/katbyte/pandorest/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// whoami is the user the access token belongs to, which is who every tool acts as.
func (r *registry) whoami(ctx context.Context) (*forgejo.User, error) {
	me, err := r.fj.UserGetCurrent(ctx)
	if err != nil {
		return nil, fmt.Errorf("the user the access token belongs to could not be read: %w", refusal(err))
	}

	return me.Answer, nil
}

func registerServerTools(r *registry) {
	// serverInfoOut names this binary's version beside the server's, because both change what a caller can rely on: the server's decides what the API
	// answers, and this binary's decides which tools are in play.
	type serverInfoOut struct {
		ForgejoMCPVersion string `json:"forgejo_mcp_version" jsonschema:"the build of this MCP server answering"`
		SDKAPIVersion     string `json:"sdk_api_version"     jsonschema:"the Forgejo version whose API this MCP server's client was generated from; a server ahead of it may answer with fields the client does not read"`
		URL               string `json:"url"                 jsonschema:"the address the Forgejo is asked at"`
		Version           string `json:"version"             jsonschema:"the server's own version, with the Gitea version it is compatible with after the +"`
		User              string `json:"user"                jsonschema:"the user the access token belongs to, whom every tool acts as"`
		Admin             bool   `json:"admin"               jsonschema:"that user is an administrator of the whole server, which opens the admin_ tools"`
		Restricted        bool   `json:"restricted"          jsonschema:"that user is restricted: it sees only what it was given access to"`
		// the server's own settings, which say what a tool can do there
		MaxPage        int          `json:"max_page"                jsonschema:"the most rows Forgejo answers in one page; the tools read as many pages as a limit asks for"`
		MaxBlobSize    int          `json:"max_blob_size"           jsonschema:"the largest file, in bytes, the server answers whole when asked for a file's content"`
		Disabled       []string     `json:"disabled,omitempty"      jsonschema:"what this server has switched off for everyone: forks, http git, lfs, migrations, mirrors, stars, time tracking"`
		Reactions      []string     `json:"reactions"               jsonschema:"the reactions the server takes on an issue or a comment"`
		Attachments    bool         `json:"attachments"             jsonschema:"whether files can be attached to issues, comments and releases"`
		AttachmentMax  int          `json:"attachment_max_mb"       jsonschema:"the largest attachment, in megabytes"`
		AttachmentKind string       `json:"attachment_types"        jsonschema:"the kinds of file an attachment may be, as the server lists them"`
		DefaultTheme   string       `json:"default_theme,omitempty"`
		Usage          *serverUsage `json:"usage,omitempty"         jsonschema:"how many users, issues and comments the server has, and whether anyone may sign up; shown when it federates with other servers"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "server_info",
		Description: "Check the connection and describe the Forgejo: its version, the user the access token belongs to and whether it is an administrator, and the server's own settings that decide what the tools can do there - the largest page and file it answers, what it has switched off, the reactions it takes and whether files can be attached. Call it first: a refusal here means every other tool will be refused too, and says why.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, serverInfoOut, error) {
		out := serverInfoOut{ForgejoMCPVersion: version.Version, SDKAPIVersion: forgejo.APIVersion, URL: r.fj.Client.BaseURL}

		v, err := r.fj.GetVersion(ctx)
		if err != nil {
			return nil, out, fmt.Errorf("the Forgejo at %s could not be asked its version: %w", r.fj.Client.BaseURL, refusal(err))
		}
		out.Version = v.Answer.Version

		me, err := r.whoami(ctx)
		if err != nil {
			return nil, out, err
		}
		out.User, out.Admin, out.Restricted = me.Login, me.IsAdmin, me.Restricted

		api, err := r.fj.GetGeneralAPISettings(ctx)
		if err != nil {
			return nil, out, fmt.Errorf("the API settings could not be read: %w", refusal(err))
		}
		out.MaxPage, out.MaxBlobSize = int(api.Answer.MaxResponseItems), int(api.Answer.DefaultMaxBlobSize)

		repo, err := r.fj.GetGeneralRepositorySettings(ctx)
		if err != nil {
			return nil, out, fmt.Errorf("the repository settings could not be read: %w", refusal(err))
		}
		for _, off := range []struct {
			is   bool
			what string
		}{
			{repo.Answer.ForksDisabled, "forks"},
			{repo.Answer.HttpGitDisabled, "http git"},
			{repo.Answer.LfsDisabled, "lfs"},
			{repo.Answer.MigrationsDisabled, "migrations"},
			{repo.Answer.MirrorsDisabled, "mirrors"},
			{repo.Answer.StarsDisabled, "stars"},
			{repo.Answer.TimeTrackingDisabled, "time tracking"},
		} {
			if off.is {
				out.Disabled = append(out.Disabled, off.what)
			}
		}

		ui, err := r.fj.GetGeneralUISettings(ctx)
		if err != nil {
			return nil, out, fmt.Errorf("the interface settings could not be read: %w", refusal(err))
		}
		out.Reactions, out.DefaultTheme = ui.Answer.AllowedReactions, ui.Answer.DefaultTheme

		attach, err := r.fj.GetGeneralAttachmentSettings(ctx)
		if err != nil {
			return nil, out, fmt.Errorf("the attachment settings could not be read: %w", refusal(err))
		}
		out.Attachments, out.AttachmentMax, out.AttachmentKind = attach.Answer.Enabled, int(attach.Answer.MaxSize), attach.Answer.AllowedTypes

		// Forgejo answers these only when it federates, and is not there otherwise
		node, err := r.fj.GetNodeInfo(ctx)
		switch {
		case client.IsNotFound(err):
		case err != nil:
			return nil, out, fmt.Errorf("the server's usage could not be read: %w", refusal(err))
		default:
			out.Usage = &serverUsage{OpenSignUp: node.Answer.OpenRegistrations}
			if u := node.Answer.Usage; u != nil {
				out.Usage.Posts, out.Usage.Comments = u.LocalPosts, u.LocalComments
				if u.Users != nil {
					out.Usage.Users, out.Usage.ActiveMonth, out.Usage.ActiveHalfYear = u.Users.Total, u.Users.ActiveMonth, u.Users.ActiveHalfyear
				}
			}
		}

		return nil, out, nil
	})
}

// serverUsage is how much a server holds, as it tells other servers it federates with.
type serverUsage struct {
	Users          int64 `json:"users"`
	ActiveMonth    int64 `json:"active_month,omitempty"     jsonschema:"users active in the last month"`
	ActiveHalfYear int64 `json:"active_half_year,omitempty" jsonschema:"users active in the last half year"`
	Posts          int64 `json:"posts"                      jsonschema:"issues and pull requests"`
	Comments       int64 `json:"comments"`
	OpenSignUp     bool  `json:"open_sign_up"               jsonschema:"anyone may make an account"`
}
