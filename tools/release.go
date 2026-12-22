package tools

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/pandorest/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// releaseRow is one release in a list.
type releaseRow struct {
	ID         int64  `json:"id"`
	Tag        string `json:"tag"`
	Name       string `json:"name,omitempty"`
	Draft      bool   `json:"draft,omitempty"      jsonschema:"not published: only those who can write see it"`
	Prerelease bool   `json:"prerelease,omitempty" jsonschema:"marked as not ready for everyone"`
	Author     string `json:"author,omitempty"`
	Published  string `json:"published,omitempty"`
	Files      int    `json:"files,omitempty"      jsonschema:"how many files it offers"`
}

func releaseRowOf(r *forgejo.Release) releaseRow {
	row := releaseRow{ID: r.Id, Tag: r.TagName, Name: r.Name, Draft: r.Draft, Prerelease: r.Prerelease, Published: when(r.PublishedAt), Files: len(r.Assets)}
	if r.Author != nil {
		row.Author = r.Author.Login
	}
	if r.Draft {
		row.Published = ""
	}

	return row
}

// releaseDetail is one release in full.
type releaseDetail struct {
	releaseRow

	Body         string          `json:"body"`
	Target       string          `json:"target,omitempty"        jsonschema:"the branch or commit its tag was made at"`
	HideArchives bool            `json:"hide_archives,omitempty" jsonschema:"the source archives are not offered beside its files"`
	Assets       []attachmentRow `json:"assets"`
	URL          string          `json:"url"`
}

func releaseDetailOf(r *forgejo.Release) releaseDetail {
	return releaseDetail{releaseRow: releaseRowOf(r), Body: r.Body, Target: r.TargetCommitish, HideArchives: r.HideArchiveLinks, Assets: attachmentRowsOf(r.Assets), URL: r.HtmlUrl}
}

// releaseOf is the release a call names: by its tag as text, or by its number.
func (r *registry) releaseOf(ctx context.Context, repo repoRef, given any) (*forgejo.Release, error) {
	switch g := given.(type) {
	case float64:
		if g <= 0 || g != float64(int64(g)) {
			return nil, fmt.Errorf("release is %v: a release's number is a whole one above 0", g)
		}
		got, err := r.fj.RepoGetRelease(ctx, repo.Owner, repo.Name, int64(g))
		switch {
		case client.IsNotFound(err):
			return nil, fmt.Errorf("%s has no release %d: release_list lists them", repo, int64(g))
		case err != nil:
			return nil, fmt.Errorf("release %d of %s could not be read: %w", int64(g), repo, refusal(err))
		}

		return got.Answer, nil
	case string:
		tag := strings.TrimSpace(g)
		if tag == "" {
			break
		}
		got, err := r.fj.RepoGetReleaseByTag(ctx, repo.Owner, repo.Name, tag)
		switch {
		case client.IsNotFound(err):
			return nil, fmt.Errorf("%s has no release for the tag %s: release_list lists them", repo, tag)
		case err != nil:
			return nil, fmt.Errorf("the release %s of %s could not be read: %w", tag, repo, refusal(err))
		}

		return got.Answer, nil
	}

	return nil, errors.New("release is required: its tag, or its number as release_list gives it")
}

// releaseArg names one release of a repository.
type releaseArg struct {
	repoArg

	Release any `json:"release" jsonschema:"the release, by its tag or its number"`
}

// releaseChangeOut is what a tool that makes or changes a release answers.
type releaseChangeOut struct {
	Release *releaseDetail `json:"release,omitempty" jsonschema:"the release as Forgejo has it now, read back"`
	Changes []string       `json:"changes"`
	DryRun  bool           `json:"dry_run,omitempty"`
	Note    string         `json:"note,omitempty"`
}

//nolint:gocyclo,maintidx // a dozen tools registered in one function, each a handler of its own: the count is theirs added up
func registerReleaseTools(r *registry) {
	type releaseListOut struct {
		Releases []releaseRow `json:"releases"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "release_list",
		Description: "List a repository's releases, newest first: drafts, prereleases or neither, or those whose name or tag has given words in it.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg

		Draft      *bool  `json:"draft,omitempty"      jsonschema:"true for only drafts, false for none"`
		Prerelease *bool  `json:"prerelease,omitempty" jsonschema:"true for only prereleases, false for none"`
		Search     string `json:"search,omitempty"     jsonschema:"only those whose name or tag has this in it"`
		pageArg
	},
	) (*mcp.CallToolResult, releaseListOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, releaseListOut{}, err
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.Release, int, error) {
			got, gerr := r.fj.RepoListReleasesWindow(ctx, repo.Owner, repo.Name, offset, limit, forgejo.RepoListReleasesOptions{Draft: in.Draft, PreRelease: in.Prerelease, Q: strings.TrimSpace(in.Search)})

			return got.Items, got.Total, gerr
		})
		if err != nil {
			return nil, releaseListOut{}, fmt.Errorf("the releases of %s could not be listed: %w", repo, refusal(err))
		}
		out := releaseListOut{Releases: make([]releaseRow, 0, len(rows)), pageOut: page}
		for i := range rows {
			out.Releases = append(out.Releases, releaseRowOf(&rows[i]))
		}

		return nil, out, nil
	})

	add(r, readTool, &mcp.Tool{
		Name:        "release_get",
		Description: "Read one release, by its tag or number, or the latest one published that is not a prerelease: its notes, the commit it was made at, and the files it offers with where each is downloaded from.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg

		Release any  `json:"release,omitempty" jsonschema:"the release, by its tag or its number"`
		Latest  bool `json:"latest,omitempty"  jsonschema:"the latest release published that is not a prerelease, in place of release"`
	},
	) (*mcp.CallToolResult, releaseDetail, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, releaseDetail{}, err
		}
		if in.Latest {
			if in.Release != nil {
				return nil, releaseDetail{}, errors.New("give release or latest, not both")
			}
			got, gerr := r.fj.RepoGetLatestRelease(ctx, repo.Owner, repo.Name)
			switch {
			case client.IsNotFound(gerr):
				return nil, releaseDetail{}, fmt.Errorf("%s has no published release that is not a prerelease", repo)
			case gerr != nil:
				return nil, releaseDetail{}, fmt.Errorf("the latest release of %s could not be read: %w", repo, refusal(gerr))
			}

			return nil, releaseDetailOf(got.Answer), nil
		}
		got, err := r.releaseOf(ctx, repo, in.Release)
		if err != nil {
			return nil, releaseDetail{}, err
		}

		return nil, releaseDetailOf(got), nil
	})

	type releaseFields struct {
		Name         *string `json:"name,omitempty"          jsonschema:"its title"`
		Body         *string `json:"body,omitempty"          jsonschema:"its notes, in Markdown"`
		Draft        *bool   `json:"draft,omitempty"         jsonschema:"keep it unpublished, seen only by those who can write"`
		Prerelease   *bool   `json:"prerelease,omitempty"    jsonschema:"mark it as not ready for everyone"`
		HideArchives *bool   `json:"hide_archives,omitempty" jsonschema:"do not offer the source archives beside its files"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "release_create",
		Description: "Publish a release for a tag, or save it as a draft. A tag not there yet is made at target. A tag that has a release already is refused. It is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		dryRunArg
		releaseFields

		Tag    string `json:"tag"              jsonschema:"the tag it is for"`
		Target string `json:"target,omitempty" jsonschema:"for a tag not there yet, the branch or commit to make it at; the default branch unless given"`
	},
	) (*mcp.CallToolResult, releaseChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, releaseChangeOut{}, err
		}
		tag, err := required(in.Tag, "tag", "the tag the release is for")
		if err != nil {
			return nil, releaseChangeOut{}, err
		}
		if there, err := r.fj.RepoGetReleaseByTag(ctx, repo.Owner, repo.Name, tag); err == nil {
			return nil, releaseChangeOut{}, fmt.Errorf("the tag %s has a release already, number %d: release_edit changes it", tag, there.Answer.Id)
		}
		out := releaseChangeOut{Changes: []string{}, DryRun: in.DryRun}
		kind := "publish the release"
		if in.Draft != nil && *in.Draft {
			kind = "save the draft release"
		}
		said := fmt.Sprintf("%s %s of %s", kind, cmp.Or(strings.TrimSpace(deref(in.Name)), tag), repo)
		if _, err := r.fj.RepoGetTag(ctx, repo.Owner, repo.Name, tag); client.IsNotFound(err) {
			at := cmp.Or(strings.TrimSpace(in.Target), "the default branch")
			if in.Draft != nil && *in.Draft {
				said += fmt.Sprintf(", to make the tag %s at %s once it is published", tag, at)
			} else {
				said += fmt.Sprintf(", making the tag %s at %s", tag, at)
			}
		}
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)

			return nil, out, nil
		}
		got, err := r.fj.RepoCreateRelease(ctx, repo.Owner, repo.Name, forgejo.CreateReleaseOption{
			TagName: tag, TargetCommitish: strings.TrimSpace(in.Target), Name: strings.TrimSpace(deref(in.Name)), Body: deref(in.Body), Draft: in.Draft, Prerelease: in.Prerelease,
			HideArchiveLinks: in.HideArchives,
		})
		if err != nil {
			return nil, out, fmt.Errorf("the release %s was not made in %s: %w", tag, repo, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))
		detail := releaseDetailOf(got.Answer)
		out.Release = &detail

		return nil, out, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "release_edit",
		Description: "Change a release: its title, notes and tag, publish a draft or take it back to draft, or mark it a prerelease or not. Only what is given changes. It is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		releaseArg
		dryRunArg
		releaseFields

		Tag    *string `json:"tag,omitempty"    jsonschema:"move it to another tag"`
		Target *string `json:"target,omitempty" jsonschema:"for a new tag not there yet, the branch or commit to make it at"`
	},
	) (*mcp.CallToolResult, releaseChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, releaseChangeOut{}, err
		}
		now, err := r.releaseOf(ctx, repo, in.Release)
		if err != nil {
			return nil, releaseChangeOut{}, err
		}
		was := releaseDetailOf(now)
		c := &changes{dryRun: in.DryRun}
		body := forgejo.EditReleaseOption{}
		if c.text("the title", was.Name, in.Name) {
			body.Name = new(strings.TrimSpace(*in.Name))
		}
		if in.Body != nil && strings.TrimSpace(*in.Body) != strings.TrimSpace(was.Body) {
			c.line("change the notes")
			body.Body = in.Body
		}
		if in.Tag != nil && strings.TrimSpace(*in.Tag) == "" {
			return nil, releaseChangeOut{}, errors.New("tag is empty: a release is for a tag")
		}
		if c.text("the tag", was.Tag, in.Tag) {
			body.TagName = new(strings.TrimSpace(*in.Tag))
			if in.Target != nil {
				body.TargetCommitish = new(strings.TrimSpace(*in.Target))
			}
		}
		if c.choice(was.Draft, in.Draft, "take it back to draft", "publish it") {
			body.Draft = in.Draft
		}
		if c.choice(was.Prerelease, in.Prerelease, "mark it a prerelease", "mark it ready for everyone") {
			body.Prerelease = in.Prerelease
		}
		if c.choice(was.HideArchives, in.HideArchives, "stop offering the source archives", "offer the source archives") {
			body.HideArchiveLinks = in.HideArchives
		}
		out := releaseChangeOut{Release: &was, Changes: c.list(), DryRun: in.DryRun}
		if !c.any() {
			if !givenBeyond(in.releaseFields) && in.Tag == nil {
				return nil, out, errNothingToChange
			}
			out.Note = "nothing to do: it is that way already"

			return nil, out, nil
		}
		if in.DryRun {
			return nil, out, nil
		}
		got, err := r.fj.RepoEditRelease(ctx, repo.Owner, repo.Name, now.Id, body)
		if err != nil {
			return nil, releaseChangeOut{Changes: []string{}}, fmt.Errorf("the release %s of %s was not changed: %w", was.Tag, repo, refusal(err))
		}
		detail := releaseDetailOf(got.Answer)
		out.Release = &detail

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "release_delete",
		Description: "Delete a release, with the files uploaded to it. Its tag stays, with the commit it names. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		releaseArg
		confirmArg
	},
	) (*mcp.CallToolResult, releaseChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, releaseChangeOut{}, err
		}
		now, err := r.releaseOf(ctx, repo, in.Release)
		if err != nil {
			return nil, releaseChangeOut{}, err
		}
		was := releaseDetailOf(now)
		out := releaseChangeOut{Release: &was, Changes: []string{}, DryRun: !in.Confirm}
		said := "delete the release " + was.Tag
		if was.Name != "" && was.Name != was.Tag {
			said = fmt.Sprintf("delete the release %s, for the tag %s", was.Name, was.Tag)
		}
		if len(was.Assets) > 0 {
			said += ", with its " + several(len(was.Assets), "file")
		}
		if _, err := r.fj.RepoGetTag(ctx, repo.Owner, repo.Name, was.Tag); err == nil {
			said += ", keeping the tag"
		}
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, isTag := in.Release.(string); isTag {
			_, err = r.fj.RepoDeleteReleaseByTag(ctx, repo.Owner, repo.Name, now.TagName)
		} else {
			_, err = r.fj.RepoDeleteRelease(ctx, repo.Owner, repo.Name, now.Id)
		}
		if err != nil {
			return nil, out, fmt.Errorf("the release %s of %s was not deleted: %w", was.Tag, repo, refusal(err))
		}
		out.Changes, out.Release = append(out.Changes, past(said)), nil

		return nil, out, nil
	})

	type assetsOut struct {
		Release string          `json:"release"`
		Files   []attachmentRow `json:"files"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "release_assets",
		Description: "List the files a release offers, each with its size, how often it was downloaded and where from; or with id, read one.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		releaseArg

		ID int64 `json:"id,omitempty" jsonschema:"only this file, by its id"`
	},
	) (*mcp.CallToolResult, assetsOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, assetsOut{}, err
		}
		rel, err := r.releaseOf(ctx, repo, in.Release)
		if err != nil {
			return nil, assetsOut{}, err
		}
		out := assetsOut{Release: rel.TagName}
		if in.ID > 0 {
			got, gerr := r.fj.RepoGetReleaseAttachment(ctx, repo.Owner, repo.Name, rel.Id, in.ID)
			if gerr != nil {
				return nil, out, fmt.Errorf("file %d of the release %s could not be read: %w", in.ID, rel.TagName, refusal(gerr))
			}
			out.Files = []attachmentRow{attachmentRowOf(got.Answer)}

			return nil, out, nil
		}
		got, err := r.fj.RepoListReleaseAttachments(ctx, repo.Owner, repo.Name, rel.Id)
		if err != nil {
			return nil, out, fmt.Errorf("the files of the release %s could not be listed: %w", rel.TagName, refusal(err))
		}
		out.Files = attachmentRowsOf(got.Answer)

		return nil, out, nil
	})

	type assetChangeOut struct {
		Release string         `json:"release"`
		File    *attachmentRow `json:"file,omitempty"    jsonschema:"the file as Forgejo has it now"`
		Changes []string       `json:"changes"`
		DryRun  bool           `json:"dry_run,omitempty"`
		Note    string         `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "release_asset_add",
		Description: "Offer a file with a release: one on the machine this server runs on, uploaded; or with link, a file kept elsewhere that the release points to. Forgejo takes only the kinds and sizes its administrator allows.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		releaseArg
		dryRunArg

		From string `json:"from,omitempty" jsonschema:"the file, by its full path on the machine this server runs on"`
		Link string `json:"link,omitempty" jsonschema:"or the address of a file kept elsewhere, to point to"`
		Name string `json:"name,omitempty" jsonschema:"the name to give it; the file's own unless given, and required with link"`
	},
	) (*mcp.CallToolResult, assetChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, assetChangeOut{}, err
		}
		from, link, name := strings.TrimSpace(in.From), strings.TrimSpace(in.Link), strings.TrimSpace(in.Name)
		switch {
		case (from == "") == (link == ""):
			return nil, assetChangeOut{}, errors.New("give from or link, one of them: the file to upload, or the address of one kept elsewhere")
		case link != "" && name == "":
			return nil, assetChangeOut{}, errors.New("name is required with link: what to call the file")
		}
		rel, err := r.releaseOf(ctx, repo, in.Release)
		if err != nil {
			return nil, assetChangeOut{}, err
		}
		sent := forgejo.RepoCreateReleaseAttachmentOptions{Name: name, ExternalUrl: link}
		said := fmt.Sprintf("offer %s, kept at %s, with the release %s", name, link, rel.TagName)
		if from != "" {
			up, uerr := openUpload(from)
			if uerr != nil {
				return nil, assetChangeOut{}, uerr
			}
			defer func() { _ = up.Close() }()

			sent.Attachment = up.File
			said = fmt.Sprintf("offer %s, %d bytes, with the release %s", cmp.Or(name, up.Name), up.size, rel.TagName)
		}
		out := assetChangeOut{Release: rel.TagName, Changes: []string{}, DryRun: in.DryRun}
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)

			return nil, out, nil
		}
		got, err := r.fj.RepoCreateReleaseAttachment(ctx, repo.Owner, repo.Name, rel.Id, sent)
		if err != nil {
			return nil, out, fmt.Errorf("the file was not added to the release %s: %w", rel.TagName, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))
		row := attachmentRowOf(got.Answer)
		out.File = &row

		return nil, out, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "release_asset_edit",
		Description: "Rename a file a release offers, or for one kept elsewhere change where it points.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		releaseArg
		dryRunArg

		ID   int64   `json:"id"             jsonschema:"the file, by its id"`
		Name *string `json:"name,omitempty" jsonschema:"its new name"`
		Link *string `json:"link,omitempty" jsonschema:"for a file kept elsewhere, its new address"`
	},
	) (*mcp.CallToolResult, assetChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, assetChangeOut{}, err
		}
		id, err := number(in.ID, "id")
		if err != nil {
			return nil, assetChangeOut{}, err
		}
		rel, err := r.releaseOf(ctx, repo, in.Release)
		if err != nil {
			return nil, assetChangeOut{}, err
		}
		now, err := r.fj.RepoGetReleaseAttachment(ctx, repo.Owner, repo.Name, rel.Id, id)
		if err != nil {
			return nil, assetChangeOut{}, fmt.Errorf("file %d of the release %s could not be read: %w", id, rel.TagName, refusal(err))
		}
		was := attachmentRowOf(now.Answer)
		c := &changes{dryRun: in.DryRun}
		body := forgejo.EditAttachmentOptions{}
		if in.Name != nil && strings.TrimSpace(*in.Name) == "" {
			return nil, assetChangeOut{}, errors.New("name is empty: a file has to have one")
		}
		if c.text("the name", was.Name, in.Name) {
			body.Name = strings.TrimSpace(*in.Name)
		}
		if in.Link != nil && !was.Linked {
			return nil, assetChangeOut{Release: rel.TagName, File: &was}, fmt.Errorf("%s was uploaded, so it cannot point elsewhere: only a file the release links to can", was.Name)
		}
		if c.text("where it points", was.URL, in.Link) {
			body.BrowserDownloadUrl = strings.TrimSpace(*in.Link)
		}
		out := assetChangeOut{Release: rel.TagName, File: &was, Changes: c.list(), DryRun: in.DryRun}
		if !c.any() {
			if in.Name == nil && in.Link == nil {
				return nil, out, errNothingToChange
			}
			out.Note = "nothing to do: it is that way already"

			return nil, out, nil
		}
		if in.DryRun {
			return nil, out, nil
		}
		got, err := r.fj.RepoEditReleaseAttachment(ctx, repo.Owner, repo.Name, rel.Id, id, body)
		if err != nil {
			return nil, assetChangeOut{Release: rel.TagName, Changes: []string{}}, fmt.Errorf("file %d of the release %s was not changed: %w", id, rel.TagName, refusal(err))
		}
		row := attachmentRowOf(got.Answer)
		out.File = &row

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "release_asset_delete",
		Description: "Stop a release offering a file, deleting an uploaded one for good. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		releaseArg
		confirmArg

		ID int64 `json:"id" jsonschema:"the file, by its id"`
	},
	) (*mcp.CallToolResult, assetChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, assetChangeOut{}, err
		}
		id, err := number(in.ID, "id")
		if err != nil {
			return nil, assetChangeOut{}, err
		}
		rel, err := r.releaseOf(ctx, repo, in.Release)
		if err != nil {
			return nil, assetChangeOut{}, err
		}
		now, err := r.fj.RepoGetReleaseAttachment(ctx, repo.Owner, repo.Name, rel.Id, id)
		if err != nil {
			return nil, assetChangeOut{}, fmt.Errorf("file %d of the release %s could not be read: %w", id, rel.TagName, refusal(err))
		}
		was := attachmentRowOf(now.Answer)
		out := assetChangeOut{Release: rel.TagName, File: &was, Changes: []string{}, DryRun: !in.Confirm}
		said := fmt.Sprintf("delete %s, %d bytes, from the release %s", was.Name, was.Size, rel.TagName)
		if was.Linked {
			said = fmt.Sprintf("take %s, kept at %s, off the release %s", was.Name, was.URL, rel.TagName)
		}
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.RepoDeleteReleaseAttachment(ctx, repo.Owner, repo.Name, rel.Id, id); err != nil {
			return nil, out, fmt.Errorf("file %d of the release %s was not deleted: %w", id, rel.TagName, refusal(err))
		}
		out.Changes, out.File = append(out.Changes, past(said)), nil

		return nil, out, nil
	})
}
