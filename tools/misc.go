package tools

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/pandorest/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// renderMost is the most of a rendered page answered, in bytes.
const renderMost = 256 << 10

//nolint:gocyclo // three tools registered in one function, each a handler of its own: the count is theirs added up
func registerMiscTools(r *registry) {
	type templateRow struct {
		Name string `json:"name"`
		Text string `json:"text,omitempty" jsonschema:"the template whole, with name"`
		How  string `json:"how,omitempty"  jsonschema:"for a licence, where to put it"`
	}
	type templatesOut struct {
		Kind      string        `json:"kind"`
		Templates []templateRow `json:"templates"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "template_list",
		Description: "List the .gitignore files or licences a new repository can start with; or with name, one of them whole.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		Kind string `json:"kind"           jsonschema:"gitignore or license"`
		Name string `json:"name,omitempty" jsonschema:"only this one, whole, as Go or MIT"`
	},
	) (*mcp.CallToolResult, templatesOut, error) {
		kind := strings.ToLower(strings.TrimSpace(in.Kind))
		name := strings.TrimSpace(in.Name)
		out := templatesOut{Kind: kind, Templates: []templateRow{}}
		switch {
		case kind == "gitignore" && name != "":
			got, err := r.fj.GetGitignoreTemplateInfo(ctx, name)
			switch {
			case client.IsNotFound(err):
				return nil, out, fmt.Errorf("there is no .gitignore template %s", name)
			case err != nil:
				return nil, out, fmt.Errorf("the .gitignore template %s could not be read: %w", name, refusal(err))
			}
			out.Templates = append(out.Templates, templateRow{Name: got.Answer.Name, Text: got.Answer.Source})
		case kind == "gitignore":
			got, err := r.fj.ListGitignoresTemplates(ctx)
			if err != nil {
				return nil, out, fmt.Errorf("the .gitignore templates could not be listed: %w", refusal(err))
			}
			for _, n := range got.Answer {
				out.Templates = append(out.Templates, templateRow{Name: n})
			}
		case kind == "license" && name != "":
			got, err := r.fj.GetLicenseTemplateInfo(ctx, name)
			switch {
			case client.IsNotFound(err):
				return nil, out, fmt.Errorf("there is no licence %s", name)
			case err != nil:
				return nil, out, fmt.Errorf("the licence %s could not be read: %w", name, refusal(err))
			}
			out.Templates = append(out.Templates, templateRow{Name: got.Answer.Key, Text: got.Answer.Body, How: got.Answer.Implementation})
		case kind == "license":
			got, err := r.fj.ListLicenseTemplates(ctx)
			if err != nil {
				return nil, out, fmt.Errorf("the licences could not be listed: %w", refusal(err))
			}
			for _, l := range got.Answer {
				out.Templates = append(out.Templates, templateRow{Name: l.Key})
			}
		default:
			return nil, out, fmt.Errorf("kind is %q: it is gitignore or license", in.Kind)
		}

		return nil, out, nil
	})

	type signingKeyOut struct {
		Kind string `json:"kind"`
		Key  string `json:"key,omitempty"  jsonschema:"the public key; left out when the server has none of this kind"`
		Note string `json:"note,omitempty"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "commit_signing_key",
		Description: "Read the public key the server signs the commits it makes with, such as merges and edits made on its pages, to trust them with: a GPG key, for one repository or the whole server, or an SSH key.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		Kind string `json:"kind,omitempty" jsonschema:"gpg (the default) or ssh"`
		Repo any    `json:"repo,omitempty" jsonschema:"the repository whose GPG key to read, as owner/name or its number; left out, the server's"`
	},
	) (*mcp.CallToolResult, signingKeyOut, error) {
		kind := strings.ToLower(strings.TrimSpace(cmp.Or(in.Kind, "gpg")))
		if kind != "gpg" && kind != "ssh" {
			return nil, signingKeyOut{}, fmt.Errorf("kind is %q: it is gpg or ssh", in.Kind)
		}
		if kind == "ssh" && in.Repo != nil {
			return nil, signingKeyOut{}, errors.New("a repository has a GPG key of its own only: leave repo out for the SSH key")
		}
		var body interface {
			Reader() (io.ReadCloser, string)
		}
		var err error
		what := "the server"
		switch {
		case kind == "ssh":
			var got forgejo.GetSSHSigningKeyResponse
			got, err = r.fj.GetSSHSigningKey(ctx)
			body = got
		case in.Repo != nil:
			repo, rerr := r.repoOf(ctx, repoArg{Repo: in.Repo})
			if rerr != nil {
				return nil, signingKeyOut{}, rerr
			}
			what = repo.String()
			var got forgejo.RepoSigningKeyResponse
			got, err = r.fj.RepoSigningKey(ctx, repo.Owner, repo.Name)
			body = got
		default:
			var got forgejo.GetSigningKeyResponse
			got, err = r.fj.GetSigningKey(ctx)
			body = got
		}
		out := signingKeyOut{Kind: kind}
		switch {
		case client.IsNotFound(err):
			out.Note = fmt.Sprintf("%s has no %s signing key: commits it makes are not signed that way", what, strings.ToUpper(kind))

			return nil, out, nil
		case err != nil:
			return nil, out, fmt.Errorf("the %s signing key of %s could not be read: %w", strings.ToUpper(kind), what, refusal(err))
		}
		reader, _ := body.Reader()
		key, _, err := readStart(reader, 64<<10)
		if err != nil {
			return nil, out, fmt.Errorf("the %s signing key of %s could not be read: %w", strings.ToUpper(kind), what, err)
		}
		if out.Key = strings.TrimSpace(key); out.Key == "" {
			out.Note = fmt.Sprintf("%s has no %s signing key: commits it makes are not signed that way", what, strings.ToUpper(kind))
		}

		return nil, out, nil
	})

	type renderOut struct {
		HTML      string `json:"html"`
		Truncated bool   `json:"truncated,omitempty" jsonschema:"the page was longer, and is cut here"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "markup_render",
		Description: "Render Markdown to HTML as Forgejo shows it, to see how a comment, a wiki page or a file will look: mentions, emoji, and links relative to a repository. Nothing is saved.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		Text    string `json:"text"`
		Repo    any    `json:"repo,omitempty"    jsonschema:"the repository its links are relative to, as owner/name or its number"`
		Path    string `json:"path,omitempty"    jsonschema:"render it as this file of the repository would be, as docs/README.md; Forgejo makes its links relative to the top of the branch"`
		Ref     string `json:"ref,omitempty"     jsonschema:"with path, the branch the file is on; the default branch unless given"`
		Comment bool   `json:"comment,omitempty" jsonschema:"render it as a comment is, keeping single line breaks"`
		Wiki    bool   `json:"wiki,omitempty"    jsonschema:"render it as a wiki page is, its links to other pages of the wiki"`
	},
	) (*mcp.CallToolResult, renderOut, error) {
		if in.Text == "" {
			return nil, renderOut{}, errors.New("text is required: the Markdown to render")
		}
		path := strings.Trim(strings.TrimSpace(in.Path), "/")
		if (path != "" || strings.TrimSpace(in.Ref) != "") && in.Repo == nil {
			return nil, renderOut{}, errors.New("path and ref need repo: the repository the file is in")
		}
		var repo repoRef
		if in.Repo != nil {
			var err error
			if repo, err = r.repoOf(ctx, repoArg{Repo: in.Repo}); err != nil {
				return nil, renderOut{}, err
			}
		}
		if in.Comment && (path != "" || in.Wiki) {
			return nil, renderOut{}, errors.New("give comment, path or wiki, not more than one")
		}
		var wiki *bool
		if in.Wiki {
			wiki = new(true)
		}
		var answer interface {
			Reader() (io.ReadCloser, string)
		}
		var err error
		if path != "" {
			ref := strings.TrimSpace(in.Ref)
			if ref == "" {
				got, gerr := r.repoGet(ctx, repo)
				if gerr != nil {
					return nil, renderOut{}, gerr
				}
				ref = got.DefaultBranch
			}
			var got forgejo.RenderMarkupResponse
			got, err = r.fj.RenderMarkup(ctx, forgejo.MarkupOption{Text: in.Text, Mode: "file", FilePath: path, BranchPath: "branch/" + ref, Context: repo.String(), Wiki: wiki})
			answer = got
		} else {
			mode := "gfm"
			if in.Comment {
				mode = "comment"
			}
			var got forgejo.RenderMarkdownResponse
			got, err = r.fj.RenderMarkdown(ctx, forgejo.MarkdownOption{Text: in.Text, Mode: mode, Context: strings.Trim(repo.String(), "/"), Wiki: wiki})
			answer = got
		}
		if err != nil {
			return nil, renderOut{}, fmt.Errorf("the text could not be rendered: %w", refusal(err))
		}
		reader, _ := answer.Reader()
		html, more, err := readStart(reader, renderMost)
		if err != nil {
			return nil, renderOut{}, fmt.Errorf("the rendered page could not be read: %w", err)
		}

		return nil, renderOut{HTML: html, Truncated: more}, nil
	})
}
