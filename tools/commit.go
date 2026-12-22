package tools

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/pandorest/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// diffMost is the most of a diff an answer holds; the rest is said to be there, and file_download or a narrower compare reads it.
const diffMost = 64 << 10

// commitRow is one commit in a list.
type commitRow struct {
	SHA       string `json:"sha"`
	Message   string `json:"message"             jsonschema:"its first line"`
	Author    string `json:"author,omitempty"    jsonschema:"who wrote it: their user here, or the name in the commit"`
	When      string `json:"when,omitempty"      jsonschema:"when it was written"`
	Additions int64  `json:"additions,omitempty" jsonschema:"lines added, with stat"`
	Deletions int64  `json:"deletions,omitempty" jsonschema:"lines taken away, with stat"`
}

func commitRowOf(c *forgejo.Commit) commitRow {
	row := commitRow{SHA: c.Sha, When: when(c.Created)}
	if c.Commit != nil {
		row.Message = firstLine(c.Commit.Message)
		if c.Commit.Author != nil {
			row.Author = c.Commit.Author.Name
		}
	}
	if c.Author != nil && c.Author.Login != "" {
		row.Author = c.Author.Login
	}
	if c.Stats != nil {
		row.Additions, row.Deletions = c.Stats.Additions, c.Stats.Deletions
	}

	return row
}

func commitRowsOf(all []forgejo.Commit) []commitRow {
	rows := make([]commitRow, 0, len(all))
	for i := range all {
		rows = append(rows, commitRowOf(&all[i]))
	}

	return rows
}

// fileChange is one file a commit or a comparison touches.
type fileChange struct {
	Path   string `json:"path"`
	Status string `json:"status" jsonschema:"added, modified, removed or renamed"`
}

func fileChangesOf(all []forgejo.CommitAffectedFiles) []fileChange {
	out := make([]fileChange, 0, len(all))
	for _, f := range all {
		out = append(out, fileChange{Path: f.Filename, Status: f.Status})
	}

	return out
}

// statusRow is one commit status: what a check, as CI, said of a commit.
type statusRow struct {
	Context     string `json:"context"               jsonschema:"what said it: the check's name"`
	State       string `json:"state"                 jsonschema:"pending, success, error, failure or warning"`
	Description string `json:"description,omitempty"`
	Link        string `json:"link,omitempty"        jsonschema:"where to see more, as the check gave it"`
	By          string `json:"by,omitempty"          jsonschema:"the user that set it"`
	When        string `json:"when,omitempty"`
}

func statusRowsOf(all []forgejo.CommitStatus) []statusRow {
	rows := make([]statusRow, 0, len(all))
	for _, s := range all {
		row := statusRow{Context: s.Context, State: s.Status, Description: s.Description, Link: s.TargetUrl, When: when(cmp.Or(s.UpdatedAt, s.CreatedAt))}
		if s.Creator != nil {
			row.By = s.Creator.Login
		}
		rows = append(rows, row)
	}

	return rows
}

// signReason is why Forgejo counts a signature as verified or not, in words: it answers its own message keys, as gpg.error.not_signed_commit.
func signReason(reason string) string {
	if key, ok := strings.CutPrefix(reason, "gpg.error."); ok {
		return strings.ReplaceAll(key, "_", " ")
	}

	return reason
}

// readStart is the start of an answer that is text, up to most bytes, and whether there was more.
func readStart(body io.ReadCloser, most int) (text string, more bool, err error) {
	defer func() { _ = body.Close() }()
	got, err := io.ReadAll(io.LimitReader(body, int64(most)+1))
	if err != nil {
		return "", false, err
	}
	if len(got) > most {
		return string(got[:most]), true, nil
	}

	return string(got), false, nil
}

//nolint:gocyclo,maintidx // a dozen tools registered in one function, each a handler of its own: the count is theirs added up
func registerCommitTools(r *registry) {
	type commitListOut struct {
		Commits []commitRow `json:"commits"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "commit_list",
		Description: "List a repository's commits, newest first: on a branch, from a tag or a commit, or on the default branch; only those that touch a path; leaving out those another branch has. With stat, how many lines each adds and takes away.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg

		Ref  string `json:"ref,omitempty"  jsonschema:"the branch, tag or commit to start from; the default branch unless given"`
		Path string `json:"path,omitempty" jsonschema:"only commits that touch this file or folder"`
		Not  string `json:"not,omitempty"  jsonschema:"leave out the commits this branch, tag or commit has: the commits on ref that are not on main"`
		Stat bool   `json:"stat,omitempty" jsonschema:"say how many lines each adds and takes away, which is slower"`
		pageArg
	},
	) (*mcp.CallToolResult, commitListOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, commitListOut{}, err
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.Commit, int, error) {
			got, gerr := r.fj.RepoGetAllCommitsWindow(ctx, repo.Owner, repo.Name, offset, limit, forgejo.RepoGetAllCommitsOptions{
				Sha: strings.TrimSpace(in.Ref), Path: strings.TrimSpace(in.Path), Not: strings.TrimSpace(in.Not), Stat: new(in.Stat), Verification: new(false), Files: new(false),
			})

			return got.Items, got.Total, gerr
		})
		switch {
		case client.IsConflict(err):
			// Forgejo's answer for a repository with no commits yet
			return nil, commitListOut{Commits: []commitRow{}, pageOut: pageOut{}}, nil
		case err != nil:
			return nil, commitListOut{}, fmt.Errorf("the commits of %s could not be listed: %w", repo, refusal(err))
		}

		return nil, commitListOut{Commits: commitRowsOf(rows), pageOut: page}, nil
	})

	type commitDetail struct {
		commitRow

		Full      string       `json:"full_message"           jsonschema:"its whole message"`
		Email     string       `json:"author_email,omitempty"`
		Committer string       `json:"committer,omitempty"    jsonschema:"who put it in, when not who wrote it"`
		Parents   []string     `json:"parents"                jsonschema:"the commits it follows: two or more for a merge"`
		Files     []fileChange `json:"files"`
		Verified  bool         `json:"verified"               jsonschema:"signed by a key Forgejo knows"`
		Signer    string       `json:"signer,omitempty"`
		Reason    string       `json:"reason,omitempty"       jsonschema:"why it is or is not counted as verified, as Forgejo says it"`
		Pull      int64        `json:"pull,omitempty"         jsonschema:"the pull request that brought it in, by its number"`
		Note      string       `json:"note,omitempty"         jsonschema:"the git note on it, as commit_note_set sets"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "commit_get",
		Description: "Read one commit: its whole message, who wrote it and put it in, the commits it follows, the files it touches with how many lines it adds and takes away, whether it is signed by a key Forgejo knows, the pull request that brought it in, and its git note.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg

		SHA string `json:"sha" jsonschema:"the commit, or a branch or tag to read the commit it is at"`
	},
	) (*mcp.CallToolResult, commitDetail, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, commitDetail{}, err
		}
		sha, err := required(in.SHA, "sha", "the commit, or a branch or tag")
		if err != nil {
			return nil, commitDetail{}, err
		}
		got, err := r.fj.RepoGetSingleCommit(ctx, repo.Owner, repo.Name, sha, forgejo.RepoGetSingleCommitOptions{Stat: new(true), Verification: new(true), Files: new(true)})
		if err != nil {
			return nil, commitDetail{}, fmt.Errorf("the commit %s of %s could not be read: %w", sha, repo, refusal(err))
		}
		c := got.Answer
		out := commitDetail{commitRow: commitRowOf(c), Parents: []string{}, Files: fileChangesOf(c.Files)}
		for _, p := range c.Parents {
			out.Parents = append(out.Parents, p.Sha)
		}
		if rc := c.Commit; rc != nil {
			out.Full = strings.TrimSpace(rc.Message)
			if rc.Author != nil {
				out.Email = rc.Author.Email
			}
			if rc.Committer != nil && rc.Author != nil && (rc.Committer.Name != rc.Author.Name || rc.Committer.Email != rc.Author.Email) {
				out.Committer = rc.Committer.Name
			}
			if v := rc.Verification; v != nil {
				out.Verified, out.Reason = v.Verified, signReason(v.Reason)
				if v.Signer != nil {
					out.Signer = cmp.Or(v.Signer.Username, v.Signer.Name)
				}
			}
		}

		pull, err := r.fj.RepoGetCommitPullRequest(ctx, repo.Owner, repo.Name, c.Sha)
		switch {
		case err == nil && pull.Answer != nil:
			out.Pull = pull.Answer.Number
		case err != nil && !client.IsNotFound(err):
			return nil, out, fmt.Errorf("the pull request that brought in %s could not be read: %w", short(c.Sha), refusal(err))
		}
		note, err := r.fj.RepoGetNote(ctx, repo.Owner, repo.Name, c.Sha, forgejo.RepoGetNoteOptions{Verification: new(false), Files: new(false)})
		switch {
		case err == nil && note.Answer != nil:
			out.Note = strings.TrimSpace(note.Answer.Message)
		case err != nil && !client.IsNotFound(err):
			return nil, out, fmt.Errorf("the note on %s could not be read: %w", short(c.Sha), refusal(err))
		}

		return nil, out, nil
	})

	type diffOut struct {
		SHA       string `json:"sha"`
		Kind      string `json:"kind"                jsonschema:"diff, or patch, which is the diff as a mail with the message and author"`
		Diff      string `json:"diff"`
		Truncated bool   `json:"truncated,omitempty" jsonschema:"there was more than one answer holds; commit_compare narrows it to fewer files"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "commit_diff",
		Description: "Read a commit's changes as a diff, or as a patch: the diff as a mail, with its message and author, which git am applies. A very large one is cut short and said to be.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg

		SHA   string `json:"sha"             jsonschema:"the commit"`
		Patch bool   `json:"patch,omitempty" jsonschema:"answer a patch rather than a diff"`
	},
	) (*mcp.CallToolResult, diffOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, diffOut{}, err
		}
		sha, err := required(in.SHA, "sha", "the commit")
		if err != nil {
			return nil, diffOut{}, err
		}
		out := diffOut{SHA: sha, Kind: "diff"}
		if in.Patch {
			out.Kind = "patch"
		}
		got, err := r.fj.RepoDownloadCommitDiffOrPatch(ctx, repo.Owner, repo.Name, sha, out.Kind)
		if err != nil {
			return nil, out, fmt.Errorf("the %s of %s could not be read: %w", out.Kind, sha, refusal(err))
		}
		body, _ := got.Reader()
		if out.Diff, out.Truncated, err = readStart(body, diffMost); err != nil {
			return nil, out, fmt.Errorf("the %s of %s was cut off: %w", out.Kind, sha, err)
		}

		return nil, out, nil
	})

	type compareOut struct {
		Base    string       `json:"base"`
		Head    string       `json:"head"`
		Ahead   int64        `json:"ahead"   jsonschema:"how many commits head has that base does not"`
		Commits []commitRow  `json:"commits" jsonschema:"those commits, oldest first"`
		Files   []fileChange `json:"files"   jsonschema:"the files they touch, taken together"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "commit_compare",
		Description: "Compare two branches, tags or commits: the commits head has that base does not, and the files they touch. This is what a pull request from head into base would bring.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg

		Base string `json:"base" jsonschema:"the branch, tag or commit to compare with"`
		Head string `json:"head" jsonschema:"the branch, tag or commit whose own commits to list; another repository's branch is owner:branch"`
	},
	) (*mcp.CallToolResult, compareOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, compareOut{}, err
		}
		base, err := required(in.Base, "base", "the branch, tag or commit to compare with")
		if err != nil {
			return nil, compareOut{}, err
		}
		head, err := required(in.Head, "head", "the branch, tag or commit whose own commits to list")
		if err != nil {
			return nil, compareOut{}, err
		}
		got, err := r.fj.RepoCompareDiff(ctx, repo.Owner, repo.Name, base+"..."+head)
		if err != nil {
			return nil, compareOut{}, fmt.Errorf("%s could not be compared with %s: %w", head, base, refusal(err))
		}
		c := got.Answer

		return nil, compareOut{Base: base, Head: head, Ahead: c.TotalCommits, Commits: commitRowsOf(c.Commits), Files: fileChangesOf(c.Files)}, nil
	})

	type noteOut struct {
		SHA     string   `json:"sha"`
		Text    string   `json:"text"              jsonschema:"the git note on it now, read back"`
		Changes []string `json:"changes"`
		DryRun  bool     `json:"dry_run,omitempty"`
		Note    string   `json:"note,omitempty"`
	}
	readNote := func(ctx context.Context, repo repoRef, sha string) (string, error) {
		got, err := r.fj.RepoGetNote(ctx, repo.Owner, repo.Name, sha, forgejo.RepoGetNoteOptions{Verification: new(false), Files: new(false)})
		switch {
		case client.IsNotFound(err):
			return "", nil
		case err != nil:
			return "", fmt.Errorf("the note on %s could not be read: %w", sha, refusal(err))
		}

		return strings.TrimSpace(got.Answer.Message), nil
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "commit_note_set",
		Description: "Set the git note on a commit: text kept beside it, outside its message, which changes nothing about the commit itself. A note it has is replaced. It is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		dryRunArg

		SHA  string `json:"sha"  jsonschema:"the commit"`
		Note string `json:"note" jsonschema:"the note's text"`
	},
	) (*mcp.CallToolResult, noteOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, noteOut{}, err
		}
		sha, err := required(in.SHA, "sha", "the commit")
		if err != nil {
			return nil, noteOut{}, err
		}
		text, err := required(in.Note, "note", "the note's text; commit_note_delete takes a note away")
		if err != nil {
			return nil, noteOut{}, err
		}
		now, err := readNote(ctx, repo, sha)
		if err != nil {
			return nil, noteOut{}, err
		}
		c := &changes{dryRun: in.DryRun}
		out := noteOut{SHA: sha, Text: now, DryRun: in.DryRun}
		if !c.text("the note", now, &text) || in.DryRun {
			out.Changes = c.list()

			return nil, out, nil
		}
		if _, err := r.fj.RepoSetNote(ctx, repo.Owner, repo.Name, sha, forgejo.NoteOptions{Message: text}); err != nil {
			return nil, out, fmt.Errorf("the note on %s was not set: %w", sha, refusal(err))
		}
		out.Changes = c.list()
		if out.Text, err = readNote(ctx, repo, sha); err != nil {
			out.Note = "it was done, and could not be read back: " + err.Error()
		}

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "commit_note_delete",
		Description: "Take the git note off a commit. The commit itself is untouched. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		confirmArg

		SHA string `json:"sha" jsonschema:"the commit"`
	},
	) (*mcp.CallToolResult, noteOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, noteOut{}, err
		}
		sha, err := required(in.SHA, "sha", "the commit")
		if err != nil {
			return nil, noteOut{}, err
		}
		now, err := readNote(ctx, repo, sha)
		if err != nil {
			return nil, noteOut{}, err
		}
		if now == "" {
			return nil, noteOut{}, fmt.Errorf("%s has no note to take off", sha)
		}
		out := noteOut{SHA: sha, Text: now, Changes: []string{}, DryRun: !in.Confirm}
		if !in.Confirm {
			out.Changes = append(out.Changes, fmt.Sprintf("would take the note %q off %s", now, short(sha)))
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.RepoRemoveNote(ctx, repo.Owner, repo.Name, sha); err != nil {
			return nil, out, fmt.Errorf("the note on %s was not taken off: %w", sha, refusal(err))
		}
		out.Changes, out.Text = append(out.Changes, fmt.Sprintf("took the note %q off %s", now, short(sha))), ""

		return nil, out, nil
	})

	type statusesOut struct {
		Ref      string      `json:"ref"`
		SHA      string      `json:"sha,omitempty"   jsonschema:"the commit the ref is at"`
		State    string      `json:"state,omitempty" jsonschema:"what they come to together, the latest of each check counted: pending, success, error, failure or warning"`
		Statuses []statusRow `json:"statuses"        jsonschema:"every status set, newest first; with latest, the latest of each check"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "commit_statuses",
		Description: "Read what checks, as CI, have said of a commit: what they come to together, and each status set, or with latest the latest of each check. A branch or tag reads the commit it is at.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg

		Ref    string `json:"ref"              jsonschema:"the commit, or a branch or tag"`
		Latest bool   `json:"latest,omitempty" jsonschema:"only the latest status of each check, which is what decides whether it passes"`
		State  string `json:"state,omitempty"  jsonschema:"only statuses in this state: pending, success, error, failure or warning"`
		pageArg
	},
	) (*mcp.CallToolResult, statusesOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, statusesOut{}, err
		}
		ref, err := required(in.Ref, "ref", "the commit, or a branch or tag")
		if err != nil {
			return nil, statusesOut{}, err
		}
		combined, err := r.fj.RepoGetCombinedStatusByRef(ctx, repo.Owner, repo.Name, ref, forgejo.RepoGetCombinedStatusByRefOptions{Limit: new(forgejoPage)})
		if err != nil {
			return nil, statusesOut{}, fmt.Errorf("the statuses of %s could not be read: %w", ref, refusal(err))
		}
		out := statusesOut{Ref: ref, SHA: combined.Answer.Sha, State: combined.Answer.State}
		if in.Latest {
			out.Statuses = statusRowsOf(combined.Answer.Statuses)
			if state := strings.TrimSpace(in.State); state != "" {
				out.Statuses = slices.DeleteFunc(out.Statuses, func(s statusRow) bool { return s.State != state })
			}
			limit, offset := in.Args()
			total := len(out.Statuses)
			out.Statuses = out.Statuses[min(offset, total):min(offset+limit, total)]
			out.pageOut = mcpregistry.Paged(offset, len(out.Statuses), total)

			return nil, out, nil
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.CommitStatus, int, error) {
			opts := forgejo.RepoListStatusesOptions{Sort: "newest", State: strings.TrimSpace(in.State)}
			if out.SHA != "" {
				got, gerr := r.fj.RepoListStatusesWindow(ctx, repo.Owner, repo.Name, out.SHA, offset, limit, opts)

				return got.Items, got.Total, gerr
			}
			got, gerr := r.fj.RepoListStatusesByRefWindow(ctx, repo.Owner, repo.Name, ref, offset, limit, forgejo.RepoListStatusesByRefOptions(opts))

			return got.Items, got.Total, gerr
		})
		if err != nil {
			return nil, out, fmt.Errorf("the statuses of %s could not be listed: %w", ref, refusal(err))
		}
		out.Statuses, out.pageOut = statusRowsOf(rows), page

		return nil, out, nil
	})

	type statusSetOut struct {
		Status  *statusRow `json:"status,omitempty"`
		State   string     `json:"state,omitempty"   jsonschema:"what the commit's checks come to together now"`
		Changes []string   `json:"changes"`
		DryRun  bool       `json:"dry_run,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "commit_status_set",
		Description: "Say what a check found on a commit, as CI does: pending, success, error, failure or warning, under the check's name. The latest status of each check is what counts, and a branch protection rule can require some to pass before a pull request is merged.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		dryRunArg

		SHA         string `json:"sha"                   jsonschema:"the commit, or a branch or tag for the commit it is at"`
		State       string `json:"state"                 jsonschema:"pending, success, error, failure or warning"`
		Context     string `json:"context,omitempty"     jsonschema:"the check's name, as ci/build; default unless given"`
		Description string `json:"description,omitempty" jsonschema:"a line saying what it found"`
		Link        string `json:"link,omitempty"        jsonschema:"where to see more"`
	},
	) (*mcp.CallToolResult, statusSetOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, statusSetOut{}, err
		}
		sha, err := required(in.SHA, "sha", "the commit, or a branch or tag")
		if err != nil {
			return nil, statusSetOut{}, err
		}
		state := strings.ToLower(strings.TrimSpace(in.State))
		if !slices.Contains([]string{"pending", "success", "error", "failure", "warning"}, state) {
			return nil, statusSetOut{}, fmt.Errorf("state is %q: it is pending, success, error, failure or warning", in.State)
		}
		name := cmp.Or(strings.TrimSpace(in.Context), "default")
		out := statusSetOut{Changes: []string{}, DryRun: in.DryRun}
		if in.DryRun {
			out.Changes = append(out.Changes, fmt.Sprintf("would say %s found %s on %s", name, state, short(sha)))

			return nil, out, nil
		}
		made, err := r.fj.RepoCreateStatus(ctx, repo.Owner, repo.Name, sha, forgejo.CreateStatusOption{State: state, Context: name, Description: strings.TrimSpace(in.Description), TargetUrl: strings.TrimSpace(in.Link)})
		if err != nil {
			return nil, out, fmt.Errorf("the status was not set on %s: %w", sha, refusal(err))
		}
		out.Changes = append(out.Changes, fmt.Sprintf("said %s found %s on %s", name, state, short(sha)))
		row := statusRowsOf([]forgejo.CommitStatus{*made.Answer})[0]
		out.Status = &row
		if combined, err := r.fj.RepoGetCombinedStatusByRef(ctx, repo.Owner, repo.Name, sha); err == nil {
			out.State = combined.Answer.State
		}

		return nil, out, nil
	})
}
