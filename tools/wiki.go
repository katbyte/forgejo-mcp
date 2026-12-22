package tools

import (
	"cmp"
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/pandorest/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// wikiChange is one change made to a wiki page.
type wikiChange struct {
	SHA     string `json:"sha"`
	Message string `json:"message"`
	By      string `json:"by,omitempty"`
	When    string `json:"when,omitempty"`
}

func wikiChangeOf(c *forgejo.WikiCommit) *wikiChange {
	if c == nil {
		return nil
	}
	change := &wikiChange{SHA: c.Sha, Message: strings.TrimSpace(c.Message)}
	if c.Author != nil {
		change.By, change.When = c.Author.Name, c.Author.Date
	}

	return change
}

// wikiRow is one page of a wiki in a list.
type wikiRow struct {
	Title string      `json:"title"`
	Page  string      `json:"page"           jsonschema:"its name in its address, which the wiki tools also take"`
	Last  *wikiChange `json:"last,omitempty" jsonschema:"its latest change"`
}

// wikiRowOf is a page as a list shows it.
func wikiRowOf(title, sub string, last *forgejo.WikiCommit) wikiRow {
	return wikiRow{Title: title, Page: sub, Last: wikiChangeOf(last)}
}

// wikiPage is one page of a wiki, with its text.
type wikiPage struct {
	wikiRow

	Changed   int64  `json:"times_changed"       jsonschema:"how many times it was changed, its making included"`
	Content   string `json:"content,omitempty"   jsonschema:"its text, in Markdown"`
	Binary    bool   `json:"binary,omitempty"    jsonschema:"it is not text, so content is left out"`
	Truncated bool   `json:"truncated,omitempty" jsonschema:"content is only its start"`
	URL       string `json:"url"`
}

// wikiOff is why a repository's wiki is not there to read or write, when that is because it is turned off: Forgejo says only that it found nothing.
func (r *registry) wikiOff(ctx context.Context, repo repoRef) error {
	held, err := r.repoGet(ctx, repo)
	if err != nil {
		return err
	}
	if !held.HasWiki {
		return fmt.Errorf("%s has its wiki turned off: repo_edit with wiki true turns it on", repo)
	}

	return nil
}

// wikiGet reads one page of a wiki, by its title or the name in its address; a page not there is nil, not an error.
func (r *registry) wikiGet(ctx context.Context, repo repoRef, page string) (*forgejo.WikiPage, error) {
	got, err := r.fj.RepoGetWikiPage(ctx, repo.Owner, repo.Name, page)
	switch {
	case client.IsNotFound(err):
		return nil, nil //nolint:nilnil // no page by that name is an answer, not a failure
	case err != nil:
		return nil, fmt.Errorf("the wiki page %s of %s could not be read: %w", page, repo, refusal(err))
	}
	if !strings.Contains(page, " ") {
		return got.Answer, nil
	}
	// a page asked for by a title with spaces is found, but answers with that title as its name, which changing or deleting it does not take; its own
	// name is in the list of pages
	all, err := everyRow(5000, r.fj.RepoGetWikiPagesEach(ctx, repo.Owner, repo.Name))
	if err != nil {
		return nil, fmt.Errorf("the pages of the wiki of %s could not be listed: %w", repo, refusal(err))
	}
	for _, row := range all {
		if row.Title == got.Answer.Title {
			got.Answer.SubUrl, got.Answer.HtmlUrl = row.SubUrl, row.HtmlUrl

			break
		}
	}

	return got.Answer, nil
}

// wikiArg names one page of a repository's wiki.
type wikiArg struct {
	repoArg

	Page string `json:"page" jsonschema:"the page, by its title or the name in its address; _Sidebar and _Footer are the parts shown on every page"`
}

// wikiChangeOut is what a tool that changes a wiki page answers.
type wikiChangeOut struct {
	Page    *wikiRow `json:"page,omitempty"    jsonschema:"the page as Forgejo has it now"`
	Changes []string `json:"changes"`
	DryRun  bool     `json:"dry_run,omitempty"`
	Note    string   `json:"note,omitempty"`
}

//nolint:gocyclo,maintidx // five tools registered in one function, each a handler of its own: the count is theirs added up
func registerWikiTools(r *registry) {
	type wikiListOut struct {
		Pages []wikiRow `json:"pages"`
		pageOut
		Note string `json:"note,omitempty"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "wiki_list",
		Description: "List the pages of a repository's wiki, each with its latest change.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		pageArg
	},
	) (*mcp.CallToolResult, wikiListOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, wikiListOut{}, err
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.WikiPageMetaData, int, error) {
			got, gerr := r.fj.RepoGetWikiPagesWindow(ctx, repo.Owner, repo.Name, offset, limit)

			return got.Items, got.Total, gerr
		})
		switch {
		case client.IsNotFound(err):
			if off := r.wikiOff(ctx, repo); off != nil {
				return nil, wikiListOut{}, off
			}

			return nil, wikiListOut{Pages: []wikiRow{}, Note: "it has no wiki yet: wiki_write makes its first page"}, nil
		case err != nil:
			return nil, wikiListOut{}, fmt.Errorf("the wiki of %s could not be listed: %w", repo, refusal(err))
		}
		out := wikiListOut{Pages: make([]wikiRow, 0, len(rows)), pageOut: page}
		for i := range rows {
			out.Pages = append(out.Pages, wikiRowOf(rows[i].Title, rows[i].SubUrl, rows[i].LastCommit))
		}

		return nil, out, nil
	})

	add(r, readTool, &mcp.Tool{
		Name:        "wiki_read",
		Description: "Read one page of a repository's wiki: its text, and how often and when it was last changed.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in wikiArg) (*mcp.CallToolResult, wikiPage, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, wikiPage{}, err
		}
		name, err := required(in.Page, "page", "the page, by its title or the name in its address")
		if err != nil {
			return nil, wikiPage{}, err
		}
		got, err := r.wikiGet(ctx, repo, name)
		switch {
		case err != nil:
			return nil, wikiPage{}, err
		case got == nil:
			return nil, wikiPage{}, fmt.Errorf("the wiki of %s has no page %s: wiki_list lists them", repo, name)
		}
		out := wikiPage{wikiRow: wikiRowOf(got.Title, got.SubUrl, got.LastCommit), Changed: got.CommitCount, URL: got.HtmlUrl}
		raw, err := base64.StdEncoding.DecodeString(got.ContentBase64)
		switch {
		case err != nil || !utf8.Valid(raw):
			out.Binary = true
		case len(raw) > fileMost:
			out.Content, out.Truncated = strings.ToValidUTF8(string(raw[:fileMost]), ""), true
		default:
			out.Content = string(raw)
		}

		return nil, out, nil
	})

	type historyOut struct {
		Page  string       `json:"page"`
		Edits []wikiChange `json:"edits" jsonschema:"each change made to it, newest first"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "wiki_history",
		Description: "List the changes made to one page of a repository's wiki, newest first. Changes made before it was last renamed are not in it.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		wikiArg
		pageArg
	},
	) (*mcp.CallToolResult, historyOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, historyOut{}, err
		}
		name, err := required(in.Page, "page", "the page, by its title or the name in its address")
		if err != nil {
			return nil, historyOut{}, err
		}
		limit, offset := in.Args()
		out := historyOut{Page: name, Edits: []wikiChange{}}
		// Forgejo hands the history out in pages of a size of its own choosing, so they are read in turn until the ones asked for are in
		var all []forgejo.WikiCommit
		total := -1
		for page := 1; total < 0 || (len(all) < total && len(all) < offset+limit); page++ {
			got, err := r.fj.RepoGetWikiPageRevisions(ctx, repo.Owner, repo.Name, name, forgejo.RepoGetWikiPageRevisionsOptions{Page: new(page)})
			switch {
			case client.IsNotFound(err):
				return nil, out, fmt.Errorf("the wiki of %s has no page %s: wiki_list lists them", repo, name)
			case err != nil:
				return nil, out, fmt.Errorf("the history of the wiki page %s could not be read: %w", name, refusal(err))
			}
			total = int(got.Answer.Count)
			if len(got.Answer.Commits) == 0 {
				break
			}
			all = append(all, got.Answer.Commits...)
		}
		total = max(total, len(all))
		for i := min(offset, len(all)); i < min(offset+limit, len(all)); i++ {
			out.Edits = append(out.Edits, *wikiChangeOf(&all[i]))
		}
		out.pageOut = mcpregistry.Paged(offset, len(out.Edits), total)

		return nil, out, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "wiki_write",
		Description: "Write one page of a repository's wiki, making it if it is not there: its whole text, its title, or both. A page that already reads that way is left as it is.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		wikiArg
		dryRunArg

		Content *string `json:"content,omitempty" jsonschema:"its whole text, in Markdown"`
		From    string  `json:"from,omitempty"    jsonschema:"in place of content, a file on the machine this server runs on, by its full path, to send as it is"`
		Title   string  `json:"title,omitempty"   jsonschema:"rename it to this; a new page takes page as its title unless given"`
		Message string  `json:"message,omitempty" jsonschema:"what the change says it is; Forgejo words one unless given"`
	},
	) (*mcp.CallToolResult, wikiChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, wikiChangeOut{}, err
		}
		name, err := required(in.Page, "page", "the page, by its title or the name in its address")
		if err != nil {
			return nil, wikiChangeOut{}, err
		}
		now, err := r.wikiGet(ctx, repo, name)
		if err != nil {
			return nil, wikiChangeOut{}, err
		}
		title := strings.TrimSpace(in.Title)
		out := wikiChangeOut{Changes: []string{}, DryRun: in.DryRun}
		var content string
		var size int
		if now == nil || in.Content != nil || strings.TrimSpace(in.From) != "" {
			if content, size, err = contentOf(in.Content, in.From); err != nil {
				return nil, out, err
			}
		}
		var said string
		if now == nil {
			title = cmp.Or(title, name)
			said = fmt.Sprintf("make the wiki page %s, %d bytes", title, size)
		} else {
			out.Page = new(wikiRowOf(now.Title, now.SubUrl, now.LastCommit))
			// Forgejo renames a page it is not given a title for to "unnamed", and empties one it is not given text for, so both are always sent
			var did []string
			if title != "" && title != now.Title {
				did = append(did, fmt.Sprintf("rename it from %q to %q", now.Title, title))
			}
			if content != "" && content != now.ContentBase64 {
				did = append(did, fmt.Sprintf("set its text, %d bytes", size))
			}
			if len(did) == 0 {
				if title == "" && content == "" {
					return nil, out, errNothingToChange
				}
				out.Note = "nothing to do: it is that way already"

				return nil, out, nil
			}
			title, content = cmp.Or(title, now.Title), cmp.Or(content, now.ContentBase64)
			said = fmt.Sprintf("change the wiki page %s: %s", now.Title, strings.Join(did, ", "))
		}
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)

			return nil, out, nil
		}
		body := forgejo.CreateWikiPageOptions{Title: title, ContentBase64: content, Message: strings.TrimSpace(in.Message)}
		var got *forgejo.WikiPage
		if now == nil {
			res, err := r.fj.RepoCreateWikiPage(ctx, repo.Owner, repo.Name, body)
			if client.IsNotFound(err) {
				if off := r.wikiOff(ctx, repo); off != nil {
					return nil, out, off
				}
			}
			if err != nil {
				return nil, out, fmt.Errorf("the wiki page %s was not made in %s: %w", title, repo, refusal(err))
			}
			got = res.Answer
		} else {
			res, err := r.fj.RepoEditWikiPage(ctx, repo.Owner, repo.Name, now.SubUrl, body)
			if err != nil {
				return nil, out, fmt.Errorf("the wiki page %s of %s was not changed: %w", now.Title, repo, refusal(err))
			}
			got = res.Answer
		}
		out.Changes = append(out.Changes, past(said))
		out.Page = new(wikiRowOf(got.Title, got.SubUrl, got.LastCommit))

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "wiki_delete",
		Description: "Delete one page of a repository's wiki. Its history stays in the wiki's own repository. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		wikiArg
		confirmArg
	},
	) (*mcp.CallToolResult, wikiChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, wikiChangeOut{}, err
		}
		name, err := required(in.Page, "page", "the page, by its title or the name in its address")
		if err != nil {
			return nil, wikiChangeOut{}, err
		}
		now, err := r.wikiGet(ctx, repo, name)
		switch {
		case err != nil:
			return nil, wikiChangeOut{}, err
		case now == nil:
			return nil, wikiChangeOut{}, fmt.Errorf("the wiki of %s has no page %s: wiki_list lists them", repo, name)
		}
		out := wikiChangeOut{Page: new(wikiRowOf(now.Title, now.SubUrl, now.LastCommit)), Changes: []string{}, DryRun: !in.Confirm}
		said := fmt.Sprintf("delete the wiki page %s, with %s in its history", now.Title, several(int(now.CommitCount), "change"))
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.RepoDeleteWikiPage(ctx, repo.Owner, repo.Name, now.SubUrl); err != nil {
			return nil, out, fmt.Errorf("the wiki page %s of %s was not deleted: %w", now.Title, repo, refusal(err))
		}
		out.Changes, out.Page = append(out.Changes, past(said)), nil

		return nil, out, nil
	})
}
