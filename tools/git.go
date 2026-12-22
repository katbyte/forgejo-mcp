package tools

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// blobRow is one git blob: a file's content as git keeps it, by its own name.
type blobRow struct {
	SHA     string `json:"sha"`
	Size    int64  `json:"size"`
	Content string `json:"content,omitempty" jsonschema:"its text"`
	Base64  string `json:"base64,omitempty"  jsonschema:"for one that is not text, what it holds in base64"`
}

func blobRowOf(b *forgejo.GitBlob) blobRow {
	row := blobRow{SHA: b.Sha, Size: b.Size}
	raw, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(b.Content, "\n", ""))
	switch {
	case b.Encoding != "base64" || err != nil:
		row.Content = b.Content
	case utf8.Valid(raw) && !bytes.ContainsRune(raw, 0):
		row.Content = string(raw)
	default:
		row.Base64 = b.Content
	}

	return row
}

func registerGitTools(r *registry) {
	type refRow struct {
		Ref    string `json:"ref"    jsonschema:"its full name: refs/heads/main, refs/tags/v1.0, refs/pull/3/head"`
		Object string `json:"object" jsonschema:"what it points at"`
		Kind   string `json:"kind"   jsonschema:"commit, or tag for an annotated tag"`
	}
	type refsOut struct {
		Refs []refRow `json:"refs"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "git_refs",
		Description: "List a repository's git refs: every branch, tag and pull request head with what it points at, or only those under a prefix such as heads/ or tags/v1.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg

		Prefix string `json:"prefix,omitempty" jsonschema:"only refs under this, after refs/: heads, tags, pull, or tags/v1"`
	},
	) (*mcp.CallToolResult, refsOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, refsOut{}, err
		}
		var refs []forgejo.Reference
		if prefix := strings.Trim(strings.TrimPrefix(strings.TrimSpace(in.Prefix), "refs/"), "/"); prefix != "" {
			got, err := r.fj.RepoListGitRefs(ctx, repo.Owner, repo.Name, prefix)
			if err != nil {
				return nil, refsOut{}, fmt.Errorf("the refs of %s under %s could not be listed: %w", repo, prefix, refusal(err))
			}
			refs = got.Answer
		} else {
			got, err := r.fj.RepoListAllGitRefs(ctx, repo.Owner, repo.Name)
			if err != nil {
				return nil, refsOut{}, fmt.Errorf("the refs of %s could not be listed: %w", repo, refusal(err))
			}
			refs = got.Answer
		}
		out := refsOut{Refs: make([]refRow, 0, len(refs))}
		for _, ref := range refs {
			row := refRow{Ref: ref.Ref}
			if ref.Object != nil {
				row.Object, row.Kind = ref.Object.Sha, ref.Object.Type
			}
			out.Refs = append(out.Refs, row)
		}

		return nil, out, nil
	})

	type treeRow struct {
		Path string `json:"path"`
		Kind string `json:"kind"           jsonschema:"blob for a file, tree for a folder, commit for a submodule"`
		Mode string `json:"mode"           jsonschema:"git's mode: 100644 a file, 100755 one that runs, 120000 a link, 040000 a folder"`
		SHA  string `json:"sha"`
		Size int64  `json:"size,omitempty"`
	}
	type treeOut struct {
		Tree      string    `json:"tree"                jsonschema:"the tree read"`
		Entries   []treeRow `json:"entries"`
		Truncated bool      `json:"truncated,omitempty" jsonschema:"Forgejo stopped short of the whole tree"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "git_tree",
		Description: "Read a git tree: what a folder holds as git keeps it, by name, mode and object, or with recursive everything under it. The tree is a commit, a branch or a tag for the top of the repository, or ref:path for a folder, as main:cmd.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg

		Tree      string `json:"tree"                jsonschema:"a tree's or a commit's sha, a branch or tag, or ref:path for a folder"`
		Recursive bool   `json:"recursive,omitempty" jsonschema:"everything under it, not only what it holds itself"`
		pageArg
	},
	) (*mcp.CallToolResult, treeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, treeOut{}, err
		}
		tree, err := required(in.Tree, "tree", "a tree's or a commit's sha, a branch or tag, or ref:path")
		if err != nil {
			return nil, treeOut{}, err
		}
		limit, offset := in.Args()
		// Forgejo pages a tree by page and per_page like any list, and counts it in total_count rather than a header
		perPage := min(max(limit, 1), forgejoPage)
		page := offset/perPage + 1
		skip := offset % perPage
		out := treeOut{Tree: tree, Entries: []treeRow{}}
		total := 0
		for len(out.Entries) < limit {
			got, err := r.fj.GetTree(ctx, repo.Owner, repo.Name, tree, forgejo.GetTreeOptions{Recursive: new(in.Recursive), Page: &page, PerPage: &perPage})
			if err != nil {
				return nil, treeOut{}, fmt.Errorf("the tree %s of %s could not be read: %w", tree, repo, refusal(err))
			}
			total, out.Truncated = int(got.Answer.TotalCount), got.Answer.Truncated
			entries := got.Answer.Tree[min(skip, len(got.Answer.Tree)):]
			skip = 0
			for _, e := range entries[:min(len(entries), limit-len(out.Entries))] {
				out.Entries = append(out.Entries, treeRow{Path: e.Path, Kind: e.Type, Mode: e.Mode, SHA: e.Sha, Size: e.Size})
			}
			if len(got.Answer.Tree) < perPage || page*perPage >= total {
				break
			}
			page++
		}
		out.pageOut = mcpregistry.Paged(offset, len(out.Entries), max(total, offset+len(out.Entries)))

		return nil, out, nil
	})

	type blobsOut struct {
		Blobs []blobRow `json:"blobs"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "git_blob",
		Description: "Read git blobs, a file's content as git keeps it, by their sha as git_tree gives them: as text, or for one that is not text in base64. Several are read at once.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg

		SHAs []string `json:"shas" jsonschema:"the blobs' shas"`
	},
	) (*mcp.CallToolResult, blobsOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, blobsOut{}, err
		}
		var shas []string
		for _, sha := range in.SHAs {
			if sha = strings.TrimSpace(sha); sha != "" {
				shas = append(shas, sha)
			}
		}
		out := blobsOut{Blobs: []blobRow{}}
		switch len(shas) {
		case 0:
			return nil, out, errors.New("shas is required: the blobs to read, as git_tree gives them")
		case 1:
			got, gerr := r.fj.GetBlob(ctx, repo.Owner, repo.Name, shas[0])
			if gerr != nil {
				return nil, out, fmt.Errorf("the blob %s of %s could not be read: %w", shas[0], repo, refusal(gerr))
			}
			out.Blobs = append(out.Blobs, blobRowOf(got.Answer))

			return nil, out, nil
		}
		got, err := r.fj.GetBlobs(ctx, repo.Owner, repo.Name, forgejo.GetBlobsOptions{Shas: strings.Join(shas, ",")})
		if err != nil {
			return nil, out, fmt.Errorf("the blobs of %s could not be read: %w", repo, refusal(err))
		}
		for i := range got.Answer {
			out.Blobs = append(out.Blobs, blobRowOf(&got.Answer[i]))
		}

		return nil, out, nil
	})
}
