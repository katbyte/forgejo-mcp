package tools

import (
	"context"
	"fmt"
	"strings"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/pandorest/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// tagRow is one tag in a list.
type tagRow struct {
	Tag       string `json:"tag"`
	Commit    string `json:"commit"              jsonschema:"the commit it names"`
	Annotated bool   `json:"annotated,omitempty" jsonschema:"a tag of its own with a message and who made it, rather than a bare name for a commit"`
	Message   string `json:"message,omitempty"   jsonschema:"an annotated tag's message"`
	When      string `json:"when,omitempty"      jsonschema:"when the commit was made"`
}

func tagRowOf(t *forgejo.Tag) tagRow {
	row := tagRow{Tag: t.Name, Message: strings.TrimSpace(t.Message)}
	if t.Commit != nil {
		row.Commit, row.When = t.Commit.Sha, when(t.Commit.Created)
	}
	// a lightweight tag is its commit, and an annotated one an object of its own
	row.Annotated = t.Id != "" && t.Id != row.Commit

	return row
}

// tagDetail is one tag in full, and for an annotated one who made it and whether it is signed.
type tagDetail struct {
	tagRow

	Object   string `json:"object,omitempty"   jsonschema:"an annotated tag's own object, which tag_get takes as well as its name"`
	Tagger   string `json:"tagger,omitempty"   jsonschema:"who made an annotated tag"`
	Tagged   string `json:"tagged,omitempty"   jsonschema:"when an annotated tag was made"`
	Verified bool   `json:"verified,omitempty" jsonschema:"an annotated tag signed by a key Forgejo knows"`
	Signer   string `json:"signer,omitempty"`
	Reason   string `json:"reason,omitempty"   jsonschema:"why it is or is not counted as verified, as Forgejo says it"`
}

// tagGet reads one tag, and says plainly when there is none by that name.
func (r *registry) tagGet(ctx context.Context, repo repoRef, tag string) (*forgejo.Tag, error) {
	got, err := r.fj.RepoGetTag(ctx, repo.Owner, repo.Name, tag)
	switch {
	case client.IsNotFound(err):
		return nil, fmt.Errorf("%s has no tag %s: tag_list lists them", repo, tag)
	case err != nil:
		return nil, fmt.Errorf("the tag %s of %s could not be read: %w", tag, repo, refusal(err))
	}

	return got.Answer, nil
}

func registerTagTools(r *registry) {
	type tagListOut struct {
		Tags []tagRow `json:"tags"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "tag_list",
		Description: "List a repository's tags, newest first, each with the commit it names and, for an annotated tag, its message.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		pageArg
	},
	) (*mcp.CallToolResult, tagListOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, tagListOut{}, err
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.Tag, int, error) {
			got, gerr := r.fj.RepoListTagsWindow(ctx, repo.Owner, repo.Name, offset, limit)

			return got.Items, got.Total, gerr
		})
		if err != nil {
			return nil, tagListOut{}, fmt.Errorf("the tags of %s could not be listed: %w", repo, refusal(err))
		}
		out := tagListOut{Tags: make([]tagRow, 0, len(rows)), pageOut: page}
		for i := range rows {
			out.Tags = append(out.Tags, tagRowOf(&rows[i]))
		}

		return nil, out, nil
	})

	type tagArg struct {
		repoArg

		Tag string `json:"tag" jsonschema:"the tag's name"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "tag_get",
		Description: "Read one tag: the commit it names and, for an annotated tag, its message, who made it and when, and whether it is signed by a key Forgejo knows.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in tagArg) (*mcp.CallToolResult, tagDetail, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, tagDetail{}, err
		}
		name, err := required(in.Tag, "tag", "the tag's name")
		if err != nil {
			return nil, tagDetail{}, err
		}
		t, err := r.tagGet(ctx, repo, name)
		if err != nil {
			return nil, tagDetail{}, err
		}
		out := tagDetail{tagRow: tagRowOf(t)}
		if !out.Annotated {
			return nil, out, nil
		}
		got, err := r.fj.GetAnnotatedTag(ctx, repo.Owner, repo.Name, t.Id)
		if err != nil {
			return nil, out, fmt.Errorf("the annotated tag %s of %s could not be read: %w", name, repo, refusal(err))
		}
		a := got.Answer
		out.Object = a.Sha
		if a.Tagger != nil {
			out.Tagger, out.Tagged = a.Tagger.Name, a.Tagger.Date
		}
		if v := a.Verification; v != nil {
			out.Verified, out.Reason = v.Verified, signReason(v.Reason)
			if v.Signer != nil {
				out.Signer = v.Signer.Username
			}
		}

		return nil, out, nil
	})

	type tagChangeOut struct {
		Tag     *tagRow  `json:"tag,omitempty"     jsonschema:"the tag as Forgejo has it now, read back"`
		Changes []string `json:"changes"`
		DryRun  bool     `json:"dry_run,omitempty"`
		Note    string   `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "tag_create",
		Description: "Tag a commit, a branch's head or the default branch's. With a message it is an annotated tag, made by the token's user; without, a bare name for the commit. A name in use is refused. It is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		tagArg
		dryRunArg

		Target  string `json:"target,omitempty"  jsonschema:"the branch or commit to tag; the default branch unless given"`
		Message string `json:"message,omitempty" jsonschema:"make it an annotated tag with this message"`
	},
	) (*mcp.CallToolResult, tagChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, tagChangeOut{}, err
		}
		name, err := required(in.Tag, "tag", "the new tag's name")
		if err != nil {
			return nil, tagChangeOut{}, err
		}
		target := strings.TrimSpace(in.Target)
		if target == "" {
			now, gerr := r.repoGet(ctx, repo)
			if gerr != nil {
				return nil, tagChangeOut{}, gerr
			}
			target = now.DefaultBranch
		}
		out := tagChangeOut{Changes: []string{}, DryRun: in.DryRun}
		kind := "tag"
		if strings.TrimSpace(in.Message) != "" {
			kind = "annotated tag"
		}
		if in.DryRun {
			out.Changes = append(out.Changes, fmt.Sprintf("would make the %s %s at %s", kind, name, target))

			return nil, out, nil
		}
		if _, err := r.fj.RepoCreateTag(ctx, repo.Owner, repo.Name, forgejo.CreateTagOption{TagName: name, Target: target, Message: strings.TrimSpace(in.Message)}); err != nil {
			return nil, out, fmt.Errorf("the tag %s was not made in %s: %w", name, repo, refusal(err))
		}
		out.Changes = append(out.Changes, fmt.Sprintf("made the %s %s at %s", kind, name, target))
		t, err := r.tagGet(ctx, repo, name)
		if err != nil {
			out.Note = "it was done, and could not be read back: " + err.Error()

			return nil, out, nil //nolint:nilerr // the change was made: only reading it back failed, which the note says
		}
		row := tagRowOf(t)
		out.Tag = &row

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "tag_delete",
		Description: "Delete a tag. The commit it named stays, on whatever branches have it. A tag a release is made from is refused by Forgejo: delete the release first. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		tagArg
		confirmArg
	},
	) (*mcp.CallToolResult, tagChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, tagChangeOut{}, err
		}
		name, err := required(in.Tag, "tag", "the tag to delete")
		if err != nil {
			return nil, tagChangeOut{}, err
		}
		t, err := r.tagGet(ctx, repo, name)
		if err != nil {
			return nil, tagChangeOut{}, err
		}
		row := tagRowOf(t)
		out := tagChangeOut{Tag: &row, Changes: []string{}, DryRun: !in.Confirm}
		said := fmt.Sprintf("delete the tag %s, at %s", name, short(row.Commit))
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.RepoDeleteTag(ctx, repo.Owner, repo.Name, name); err != nil {
			return nil, out, fmt.Errorf("the tag %s of %s was not deleted: %w", name, repo, refusal(err))
		}
		out.Changes, out.Tag = append(out.Changes, past(said)), nil

		return nil, out, nil
	})
}
