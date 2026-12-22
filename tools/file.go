package tools

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/pandorest/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// fileMost is the most of a file file_read answers as text; a bigger one, or one that is not text, is written to a file with file_download.
const fileMost = 256 << 10

// entryRow is one thing in a folder of a repository.
type entryRow struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	Kind       string `json:"kind"                  jsonschema:"file, dir, symlink or submodule"`
	Size       int64  `json:"size,omitempty"`
	SHA        string `json:"sha"                   jsonschema:"its git object"`
	LastCommit string `json:"last_commit,omitempty" jsonschema:"the last commit that changed it"`
	Changed    string `json:"changed,omitempty"     jsonschema:"when that was"`
	Target     string `json:"target,omitempty"      jsonschema:"where a symlink points"`
	Submodule  string `json:"submodule,omitempty"   jsonschema:"where a submodule comes from"`
}

func entryRowOf(c *forgejo.ContentsResponse) entryRow {
	return entryRow{
		Name: c.Name, Path: c.Path, Kind: c.Type, Size: c.Size, SHA: c.Sha, LastCommit: c.LastCommitSha, Changed: when(c.LastCommitWhen), Target: c.Target, Submodule: c.SubmoduleGitUrl,
	}
}

// nothingAtError is a path a repository holds nothing at, at that ref.
type nothingAtError struct{ said string }

func (n nothingAtError) Error() string { return n.said }

// contentsAt is what a path holds at a ref: one entry for a file, the folder's entries for a folder, which Forgejo answers in two shapes.
func (r *registry) contentsAt(ctx context.Context, repo repoRef, path, ref string) (file *forgejo.ContentsResponse, entries []forgejo.ContentsResponse, err error) {
	if path == "" {
		got, gerr := r.fj.RepoGetContentsList(ctx, repo.Owner, repo.Name, forgejo.RepoGetContentsListOptions{Ref: ref})
		if gerr != nil {
			return nil, nil, fmt.Errorf("the top of %s could not be read: %w", repo, refusal(gerr))
		}

		return nil, got.Answer, nil
	}
	got, err := r.fj.RepoGetContents(ctx, repo.Owner, repo.Name, path, forgejo.RepoGetContentsOptions{Ref: ref})
	switch {
	case client.IsNotFound(err):
		return nil, nil, nothingAtError{fmt.Sprintf("%s has nothing at %s%s: file_list lists what a folder holds", repo, path, atRef(ref))}
	case err != nil:
		return nil, nil, fmt.Errorf("%s of %s could not be read: %w", path, repo, refusal(err))
	}
	if trimmed := bytes.TrimSpace(got.Answer); len(trimmed) > 0 && trimmed[0] == '[' {
		var list []forgejo.ContentsResponse
		if err := json.Unmarshal(got.Answer, &list); err != nil {
			return nil, nil, fmt.Errorf("what Forgejo answered for %s could not be read: %w", path, err)
		}

		return nil, list, nil
	}
	var one forgejo.ContentsResponse
	if err := json.Unmarshal(got.Answer, &one); err != nil {
		return nil, nil, fmt.Errorf("what Forgejo answered for %s could not be read: %w", path, err)
	}

	return &one, nil, nil
}

// atRef is a ref said after a path: " at v1.0", or nothing for the default branch.
func atRef(ref string) string {
	if ref == "" {
		return ""
	}

	return " at " + ref
}

// cleanPath is a path in a repository as Forgejo takes it: no slash at either end.
func cleanPath(path string) string { return strings.Trim(strings.TrimSpace(path), "/") }

// commitArgs are what every tool that commits a change takes: the branch it goes on, a new branch to put it on instead, and who it is from.
type commitArgs struct {
	Message     string `json:"message,omitempty"      jsonschema:"the commit's message; one is made from what changes unless given"`
	Branch      string `json:"branch,omitempty"       jsonschema:"the branch to commit to; the default branch unless given"`
	NewBranch   string `json:"new_branch,omitempty"   jsonschema:"make this branch from branch and commit to it instead, as for a pull request"`
	AuthorName  string `json:"author_name,omitempty"  jsonschema:"who the commit says wrote it; the token's user unless given"`
	AuthorEmail string `json:"author_email,omitempty"`
	Signoff     bool   `json:"signoff,omitempty"      jsonschema:"add a Signed-off-by line for the token's user"`
}

// author is who a commit says wrote it, or nothing for the token's user.
func (a commitArgs) author() *forgejo.Identity {
	if strings.TrimSpace(a.AuthorName) == "" && strings.TrimSpace(a.AuthorEmail) == "" {
		return nil
	}

	return &forgejo.Identity{Name: strings.TrimSpace(a.AuthorName), Email: strings.TrimSpace(a.AuthorEmail)}
}

// where is the branch a commit lands on, said for an answer.
func (a commitArgs) where(defaultBranch string) string {
	if b := strings.TrimSpace(a.NewBranch); b != "" {
		return "the new branch " + b + " from " + cmp.Or(strings.TrimSpace(a.Branch), defaultBranch)
	}

	return cmp.Or(strings.TrimSpace(a.Branch), defaultBranch)
}

// committedOut is what a tool that commits answers: the commit made, and what it changed.
type committedOut struct {
	Commit  string   `json:"commit,omitempty"  jsonschema:"the commit made"`
	Branch  string   `json:"branch,omitempty"  jsonschema:"the branch it is on"`
	Changes []string `json:"changes"`
	DryRun  bool     `json:"dry_run,omitempty"`
	Note    string   `json:"note,omitempty"`
}

// contentOf is the text or the file a write is given, as Forgejo takes it: base64.
func contentOf(text *string, from string) (encoded string, size int, err error) {
	switch {
	case text != nil && strings.TrimSpace(from) != "":
		return "", 0, errors.New("give content or from, not both")
	case text != nil:
		return base64.StdEncoding.EncodeToString([]byte(*text)), len(*text), nil
	case strings.TrimSpace(from) == "":
		return "", 0, errors.New("content is required: the file's text, or from, a file on the machine this server runs on")
	}
	raw, err := readFrom(from)
	if err != nil {
		return "", 0, err
	}

	return base64.StdEncoding.EncodeToString(raw), len(raw), nil
}

//nolint:gocyclo,maintidx // a dozen tools registered in one function, each a handler of its own: the count is theirs added up
func registerFileTools(r *registry) {
	type fileListOut struct {
		Path    string     `json:"path"`
		Entries []entryRow `json:"entries"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "file_list",
		Description: "List what a folder of a repository holds, at a branch, tag or commit: its files, folders, links and submodules, each with its size and the last commit that changed it. The top of the repository unless a path is given.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg

		Path string `json:"path,omitempty" jsonschema:"the folder; the top of the repository unless given"`
		Ref  string `json:"ref,omitempty"  jsonschema:"the branch, tag or commit; the default branch unless given"`
	},
	) (*mcp.CallToolResult, fileListOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, fileListOut{}, err
		}
		path := cleanPath(in.Path)
		one, list, err := r.contentsAt(ctx, repo, path, strings.TrimSpace(in.Ref))
		if err != nil {
			return nil, fileListOut{}, err
		}
		out := fileListOut{Path: path, Entries: []entryRow{}}
		if one != nil {
			out.Entries = append(out.Entries, entryRowOf(one))

			return nil, out, nil
		}
		for i := range list {
			out.Entries = append(out.Entries, entryRowOf(&list[i]))
		}

		return nil, out, nil
	})

	type fileReadOut struct {
		entryRow

		Content   string `json:"content,omitempty"   jsonschema:"the file's text"`
		Truncated bool   `json:"truncated,omitempty" jsonschema:"the file is longer than one answer holds: file_download writes it whole"`
		Binary    bool   `json:"binary,omitempty"    jsonschema:"the file is not text, so it is not answered: file_download writes it"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "file_read",
		Description: "Read a file of a repository, at a branch, tag or commit: its text, with its size and the last commit that changed it. A file that is not text, or longer than one answer holds, is said to be and file_download writes it whole. sha in the answer is what file_write and file_delete check against.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg

		Path string `json:"path"          jsonschema:"the file's path in the repository: cmd/main.go"`
		Ref  string `json:"ref,omitempty" jsonschema:"the branch, tag or commit; the default branch unless given"`
	},
	) (*mcp.CallToolResult, fileReadOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, fileReadOut{}, err
		}
		path, err := required(cleanPath(in.Path), "path", "the file's path in the repository")
		if err != nil {
			return nil, fileReadOut{}, err
		}
		ref := strings.TrimSpace(in.Ref)
		one, _, err := r.contentsAt(ctx, repo, path, ref)
		if err != nil {
			return nil, fileReadOut{}, err
		}
		if one == nil {
			return nil, fileReadOut{}, fmt.Errorf("%s of %s is a folder: file_list lists what it holds", path, repo)
		}
		out := fileReadOut{entryRow: entryRowOf(one)}
		if one.Type != "file" {
			return nil, out, nil
		}
		got, err := r.fj.RepoGetRawFile(ctx, repo.Owner, repo.Name, path, forgejo.RepoGetRawFileOptions{Ref: ref})
		if err != nil {
			return nil, out, fmt.Errorf("%s of %s could not be read: %w", path, repo, refusal(err))
		}
		body, _ := got.Reader()
		text, more, err := readStart(body, fileMost)
		if err != nil {
			return nil, out, fmt.Errorf("%s of %s was cut off: %w", path, repo, err)
		}
		if !utf8.ValidString(strings.ToValidUTF8(text, "")) || strings.ContainsRune(text, 0) {
			out.Binary = true

			return nil, out, nil
		}
		out.Content, out.Truncated = text, more

		return nil, out, nil
	})

	type fileDownloadOut struct {
		Saved string `json:"saved" jsonschema:"where it was written"`
		Bytes int64  `json:"bytes"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "file_download",
		Description: "Download a file of a repository, at a branch, tag or commit, whole, and write it on the machine this server runs on. A large file kept with git LFS is fetched as itself, unless pointer asks for the small file git keeps in its place. A file already there is not written over.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg

		Path    string `json:"path"              jsonschema:"the file's path in the repository"`
		Ref     string `json:"ref,omitempty"     jsonschema:"the branch, tag or commit; the default branch unless given"`
		To      string `json:"to"                jsonschema:"where to write it: a full path, or a folder to write it in under its own name"`
		Pointer bool   `json:"pointer,omitempty" jsonschema:"for a file kept with git LFS, fetch the small pointer file git keeps rather than the file itself"`
	},
	) (*mcp.CallToolResult, fileDownloadOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, fileDownloadOut{}, err
		}
		path, err := required(cleanPath(in.Path), "path", "the file's path in the repository")
		if err != nil {
			return nil, fileDownloadOut{}, err
		}
		if err := canSaveTo(in.To); err != nil {
			return nil, fileDownloadOut{}, err
		}
		ref := strings.TrimSpace(in.Ref)
		var body interface {
			Read([]byte) (int, error)
			Close() error
		}
		if in.Pointer {
			got, gerr := r.fj.RepoGetRawFile(ctx, repo.Owner, repo.Name, path, forgejo.RepoGetRawFileOptions{Ref: ref})
			if gerr != nil {
				return nil, fileDownloadOut{}, fmt.Errorf("%s of %s could not be downloaded: %w", path, repo, refusal(gerr))
			}
			body, _ = got.Reader()
		} else {
			got, gerr := r.fj.RepoGetRawFileOrLFS(ctx, repo.Owner, repo.Name, path, forgejo.RepoGetRawFileOrLFSOptions{Ref: ref})
			if gerr != nil {
				return nil, fileDownloadOut{}, fmt.Errorf("%s of %s could not be downloaded: %w", path, repo, refusal(gerr))
			}
			body, _ = got.Reader()
		}
		defer func() { _ = body.Close() }()
		to, err := saveTo(in.To, path[strings.LastIndex(path, "/")+1:])
		if err != nil {
			return nil, fileDownloadOut{}, err
		}
		size, err := savedHere(to, body)
		if err != nil {
			return nil, fileDownloadOut{}, err
		}

		return nil, fileDownloadOut{Saved: to, Bytes: size}, nil
	})

	type fileWriteIn struct {
		repoArg
		dryRunArg
		commitArgs

		Path    string  `json:"path"              jsonschema:"the file's path in the repository; folders it needs are made"`
		Content *string `json:"content,omitempty" jsonschema:"the file's whole text"`
		From    string  `json:"from,omitempty"    jsonschema:"in place of content, a file on the machine this server runs on, by its full path, to send as it is, as for a picture"`
		SHA     string  `json:"sha,omitempty"     jsonschema:"for a file that is there, the sha file_read gave: the write is refused if the file has changed since"`
		Rename  string  `json:"rename,omitempty"  jsonschema:"move the file from this path to path in the same commit"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "file_write",
		Description: "Write a file of a repository, as one commit: make it, or replace what it holds, and with rename move it at the same time. Given sha, as file_read answered it, it is refused if the file changed since. A file that holds that already is left as it is, with no commit.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in fileWriteIn) (*mcp.CallToolResult, committedOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, committedOut{}, err
		}
		path, err := required(cleanPath(in.Path), "path", "the file's path in the repository")
		if err != nil {
			return nil, committedOut{}, err
		}
		content, size, err := contentOf(in.Content, in.From)
		if err != nil {
			return nil, committedOut{}, err
		}
		now, err := r.repoGet(ctx, repo)
		if err != nil {
			return nil, committedOut{}, err
		}
		branch := cmp.Or(strings.TrimSpace(in.Branch), now.DefaultBranch)
		from := cleanPath(cmp.Or(in.Rename, path))
		var there *forgejo.ContentsResponse
		if !now.Empty {
			one, list, err := r.contentsAt(ctx, repo, from, branch)
			switch {
			case err != nil && !errors.As(err, new(nothingAtError)):
				return nil, committedOut{}, err
			case list != nil:
				return nil, committedOut{}, fmt.Errorf("%s of %s is a folder, and a file cannot be written over it", from, repo)
			}
			there = one
		}
		if in.Rename != "" && there == nil {
			return nil, committedOut{}, fmt.Errorf("there is no %s on %s to move", from, branch)
		}
		if sha := strings.TrimSpace(in.SHA); sha != "" && there != nil && sha != there.Sha {
			return nil, committedOut{}, fmt.Errorf("%s has changed since sha %s was read: it is %s now. Read it again with file_read and decide again", from, short(sha), short(there.Sha))
		}
		out := committedOut{Branch: cmp.Or(strings.TrimSpace(in.NewBranch), branch), Changes: []string{}, DryRun: in.DryRun}
		if there != nil && in.Rename == "" {
			raw, err := r.fj.RepoGetRawFile(ctx, repo.Owner, repo.Name, path, forgejo.RepoGetRawFileOptions{Ref: branch})
			if err == nil {
				if was, err := raw.Bytes(int64(size) + 1); err == nil && base64.StdEncoding.EncodeToString(was) == content {
					out.Note = "nothing to do: " + path + " holds that already"

					return nil, out, nil
				}
			}
		}

		var said string
		switch {
		case in.Rename != "":
			said = fmt.Sprintf("move %s to %s, %d bytes, on %s", from, path, size, in.where(now.DefaultBranch))
		case there != nil:
			said = fmt.Sprintf("replace %s, %d bytes, on %s", path, size, in.where(now.DefaultBranch))
		default:
			said = fmt.Sprintf("make %s, %d bytes, on %s", path, size, in.where(now.DefaultBranch))
		}
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)

			return nil, out, nil
		}
		message := cmp.Or(strings.TrimSpace(in.Message), strings.ToUpper(said[:1])+said[1:strings.Index(said, ",")])
		fromPath := ""
		if in.Rename != "" {
			fromPath = from
		}
		var made *forgejo.FileResponse
		if there == nil {
			got, err := r.fj.RepoCreateFile(ctx, repo.Owner, repo.Name, path, forgejo.CreateFileOptions{
				Content: content, Message: message, Branch: strings.TrimSpace(in.Branch), NewBranch: strings.TrimSpace(in.NewBranch), Author: in.author(), Signoff: new(in.Signoff),
			})
			if err != nil {
				return nil, out, fmt.Errorf("%s was not made in %s: %w", path, repo, refusal(err))
			}
			made = got.Answer
		} else {
			got, err := r.fj.RepoUpdateFile(ctx, repo.Owner, repo.Name, path, forgejo.UpdateFileOptions{
				Content: content, Message: message, Branch: strings.TrimSpace(in.Branch), NewBranch: strings.TrimSpace(in.NewBranch), Author: in.author(), Signoff: new(in.Signoff),
				Sha: there.Sha, FromPath: fromPath,
			})
			if err != nil {
				return nil, out, fmt.Errorf("%s was not written in %s: %w", path, repo, refusal(err))
			}
			made = got.Answer
		}
		out.Changes = append(out.Changes, past(said))
		if made != nil && made.Commit != nil {
			out.Commit = made.Commit.Sha
		}

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "file_delete",
		Description: "Delete a file of a repository, as one commit. Its history stays in the commits before. Given sha, as file_read answered it, it is refused if the file changed since. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		confirmArg
		commitArgs

		Path string `json:"path"          jsonschema:"the file's path in the repository"`
		SHA  string `json:"sha,omitempty" jsonschema:"the sha file_read gave: the delete is refused if the file has changed since"`
	},
	) (*mcp.CallToolResult, committedOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, committedOut{}, err
		}
		path, err := required(cleanPath(in.Path), "path", "the file's path in the repository")
		if err != nil {
			return nil, committedOut{}, err
		}
		now, err := r.repoGet(ctx, repo)
		if err != nil {
			return nil, committedOut{}, err
		}
		branch := cmp.Or(strings.TrimSpace(in.Branch), now.DefaultBranch)
		one, _, err := r.contentsAt(ctx, repo, path, branch)
		if err != nil {
			return nil, committedOut{}, err
		}
		if one == nil {
			return nil, committedOut{}, fmt.Errorf("%s of %s is a folder: delete the files in it, with file_commit for all at once", path, repo)
		}
		if sha := strings.TrimSpace(in.SHA); sha != "" && sha != one.Sha {
			return nil, committedOut{}, fmt.Errorf("%s has changed since sha %s was read: it is %s now. Read it again with file_read and decide again", path, short(sha), short(one.Sha))
		}
		said := fmt.Sprintf("delete %s, %d bytes, on %s", path, one.Size, in.where(now.DefaultBranch))
		out := committedOut{Branch: cmp.Or(strings.TrimSpace(in.NewBranch), branch), Changes: []string{}, DryRun: !in.Confirm}
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		got, err := r.fj.RepoDeleteFile(ctx, repo.Owner, repo.Name, path, forgejo.DeleteFileOptions{
			Sha: one.Sha, Message: cmp.Or(strings.TrimSpace(in.Message), "Delete "+path), Branch: strings.TrimSpace(in.Branch), NewBranch: strings.TrimSpace(in.NewBranch),
			Author: in.author(), Signoff: new(in.Signoff),
		})
		if err != nil {
			return nil, out, fmt.Errorf("%s was not deleted from %s: %w", path, repo, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))
		if got.Answer != nil && got.Answer.Commit != nil {
			out.Commit = got.Answer.Commit.Sha
		}

		return nil, out, nil
	})

	type fileOp struct {
		Op      string  `json:"op"                jsonschema:"create, update or delete"`
		Path    string  `json:"path"`
		Content *string `json:"content,omitempty" jsonschema:"for create and update, the file's whole text"`
		From    string  `json:"from,omitempty"    jsonschema:"for update, move the file from this path to path"`
		SHA     string  `json:"sha,omitempty"     jsonschema:"for update and delete, the sha file_read gave, to refuse it if the file changed since; read from the branch unless given"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "file_commit",
		Description: "Make, change, move and delete several files of a repository as one commit, all or none: what a change across files needs to stay whole. Each file's sha is read from the branch unless given.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		dryRunArg
		commitArgs

		Files []fileOp `json:"files" jsonschema:"what to do to each file"`
	},
	) (*mcp.CallToolResult, committedOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, committedOut{}, err
		}
		if len(in.Files) == 0 {
			return nil, committedOut{}, errors.New("files is required: what to do to each file")
		}
		now, err := r.repoGet(ctx, repo)
		if err != nil {
			return nil, committedOut{}, err
		}
		branch := cmp.Or(strings.TrimSpace(in.Branch), now.DefaultBranch)
		out := committedOut{Branch: cmp.Or(strings.TrimSpace(in.NewBranch), branch), Changes: []string{}, DryRun: in.DryRun}
		ops := make([]forgejo.ChangeFileOperation, 0, len(in.Files))
		for _, f := range in.Files {
			path, gerr := required(cleanPath(f.Path), "path", "each file's path in the repository")
			if gerr != nil {
				return nil, out, gerr
			}
			op := forgejo.ChangeFileOperation{Operation: strings.ToLower(strings.TrimSpace(f.Op)), Path: path, FromPath: cleanPath(f.From), Sha: strings.TrimSpace(f.SHA)}
			switch op.Operation {
			case "create", "update":
				if f.Content == nil {
					return nil, out, fmt.Errorf("%s: content is required to %s it", path, op.Operation)
				}
				op.Content = base64.StdEncoding.EncodeToString([]byte(*f.Content))
			case "delete":
			default:
				return nil, out, fmt.Errorf("%s: op is %q: it is create, update or delete", path, f.Op)
			}
			if op.Operation != "create" && op.Sha == "" {
				one, _, gerr := r.contentsAt(ctx, repo, cmp.Or(op.FromPath, path), branch)
				if gerr != nil {
					return nil, out, gerr
				}
				if one == nil {
					return nil, out, fmt.Errorf("%s of %s is a folder, and only files are changed", cmp.Or(op.FromPath, path), repo)
				}
				op.Sha = one.Sha
			}
			ops = append(ops, op)
			switch {
			case op.FromPath != "":
				out.Changes = append(out.Changes, fmt.Sprintf("%s %s from %s", op.Operation, path, op.FromPath))
			default:
				out.Changes = append(out.Changes, op.Operation+" "+path)
			}
		}
		if in.DryRun {
			for i := range out.Changes {
				out.Changes[i] = "would " + out.Changes[i]
			}
			out.Note = "on " + in.where(now.DefaultBranch)

			return nil, out, nil
		}
		message := cmp.Or(strings.TrimSpace(in.Message), "Change "+several(len(ops), "file"))
		got, err := r.fj.RepoChangeFiles(ctx, repo.Owner, repo.Name, forgejo.ChangeFilesOptions{
			Files: ops, Message: message, Branch: strings.TrimSpace(in.Branch), NewBranch: strings.TrimSpace(in.NewBranch), Author: in.author(), Signoff: new(in.Signoff),
		})
		if err != nil {
			return nil, committedOut{Changes: []string{}}, fmt.Errorf("the files of %s were not changed, none of them: %w", repo, refusal(err))
		}
		for i := range out.Changes {
			out.Changes[i] = past(out.Changes[i])
		}
		if got.Answer != nil && got.Answer.Commit != nil {
			out.Commit = got.Answer.Commit.Sha
		}

		return nil, out, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "file_patch",
		Description: "Apply a diff to a repository as one commit, as git apply would: every file it touches is changed, or none if any part does not fit.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		dryRunArg
		commitArgs

		Diff string `json:"diff"         jsonschema:"the diff, as git diff writes it"`
		At   string `json:"at,omitempty" jsonschema:"the commit the branch is at, as branch_get gives it: the diff is refused if the branch has moved on since. Read from the branch unless given"`
	},
	) (*mcp.CallToolResult, committedOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, committedOut{}, err
		}
		if strings.TrimSpace(in.Diff) == "" {
			return nil, committedOut{}, errors.New("diff is required: the change, as git diff writes it")
		}
		now, err := r.repoGet(ctx, repo)
		if err != nil {
			return nil, committedOut{}, err
		}
		files := strings.Count("\n"+in.Diff, "\ndiff --git ")
		said := fmt.Sprintf("apply a diff touching %s on %s", several(max(files, 1), "file"), in.where(now.DefaultBranch))
		out := committedOut{Branch: cmp.Or(strings.TrimSpace(in.NewBranch), strings.TrimSpace(in.Branch), now.DefaultBranch), Changes: []string{}, DryRun: in.DryRun}
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)

			return nil, out, nil
		}
		at := strings.TrimSpace(in.At)
		if at == "" {
			b, gerr := r.branchGet(ctx, repo, cmp.Or(strings.TrimSpace(in.Branch), now.DefaultBranch))
			if gerr != nil {
				return nil, out, gerr
			}
			at = b.Commit.Id
		}
		diff := in.Diff
		if !strings.HasSuffix(diff, "\n") {
			diff += "\n"
		}
		got, err := r.fj.RepoApplyDiffPatch(ctx, repo.Owner, repo.Name, forgejo.UpdateFileOptions{
			Content: diff, Sha: at, Message: cmp.Or(strings.TrimSpace(in.Message), "Apply a diff"), Branch: strings.TrimSpace(in.Branch), NewBranch: strings.TrimSpace(in.NewBranch),
			Author: in.author(), Signoff: new(in.Signoff),
		})
		if err != nil {
			return nil, out, fmt.Errorf("the diff was not applied to %s: %w", repo, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))
		if got.Answer != nil && got.Answer.Commit != nil {
			out.Commit = got.Answer.Commit.Sha
		}

		return nil, out, nil
	})
}
