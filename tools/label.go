package tools

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// labelRow is one label.
type labelRow struct {
	ID          int64  `json:"id,omitempty"          jsonschema:"its number; a label in a set a repository can start with has none"`
	Name        string `json:"name"`
	Color       string `json:"color"`
	Description string `json:"description,omitempty"`
	Exclusive   bool   `json:"exclusive,omitempty"   jsonschema:"an issue has only one label of its scope at a time, the part of its name before the last /: setting one takes another off"`
	Archived    bool   `json:"archived,omitempty"    jsonschema:"kept for the issues that have it, and not offered for new ones"`
	Org         bool   `json:"org,omitempty"         jsonschema:"the organization's, which every repository it owns can use"`
}

func labelRowOf(l *forgejo.Label, org bool) labelRow {
	return labelRow{ID: l.Id, Name: l.Name, Color: "#" + strings.TrimPrefix(l.Color, "#"), Description: l.Description, Exclusive: l.Exclusive, Archived: l.IsArchived, Org: org}
}

// labelPlace is where labels are kept: a repository's own, or an organization's, which every repository it owns can use.
type labelPlace struct {
	Repo any    `json:"repo,omitempty" jsonschema:"the repository whose labels these are, as owner/name or its number"`
	Org  string `json:"org,omitempty"  jsonschema:"or the organization whose labels these are, which every repository it owns can use"`
}

// where is the place a call names, or why it names none.
func (r *registry) where(ctx context.Context, in labelPlace) (repoRef, string, error) {
	org := strings.TrimSpace(in.Org)
	switch {
	case in.Repo != nil && org != "":
		return repoRef{}, "", errors.New("give repo or org, not both")
	case org != "":
		return repoRef{}, org, nil
	case in.Repo == nil:
		return repoRef{}, "", errors.New("repo is required, or org: where the labels are kept")
	}
	repo, err := r.repoOf(ctx, repoArg{Repo: in.Repo})

	return repo, "", err
}

// labelsIn is every label kept in one place: an organization's when org is given, else the repository's own.
func (r *registry) labelsIn(ctx context.Context, repo repoRef, org string) ([]forgejo.Label, error) {
	if org != "" {
		all, err := everyRow(2000, r.fj.OrgListLabelsEach(ctx, org))
		if err != nil {
			return nil, fmt.Errorf("the labels of %s could not be listed: %w", org, refusal(err))
		}

		return all, nil
	}
	all, err := everyRow(2000, r.fj.IssueListLabelsEach(ctx, repo.Owner, repo.Name))
	if err != nil {
		return nil, fmt.Errorf("the labels of %s could not be listed: %w", repo, refusal(err))
	}

	return all, nil
}

// labelFind is the label a number or a name names, in one place.
func (r *registry) labelFind(ctx context.Context, repo repoRef, org string, given any) (*forgejo.Label, error) {
	text, err := named(given, "label")
	if err != nil {
		return nil, err
	}
	if text == "" {
		return nil, errors.New("label is required: its name, or its number as label_list gives it")
	}
	place := cmp.Or(org, repo.String())
	if id, err := parseID(text); err == nil {
		var got *forgejo.Label
		if org != "" {
			res, err := r.fj.OrgGetLabel(ctx, org, id)
			if err != nil {
				return nil, fmt.Errorf("label %d of %s could not be read: %w", id, place, refusal(err))
			}
			got = res.Answer
		} else {
			res, err := r.fj.IssueGetLabel(ctx, repo.Owner, repo.Name, id)
			if err != nil {
				return nil, fmt.Errorf("label %d of %s could not be read: %w", id, place, refusal(err))
			}
			got = res.Answer
		}

		return got, nil
	}
	all, err := r.labelsIn(ctx, repo, org)
	if err != nil {
		return nil, err
	}
	if i := slices.IndexFunc(all, func(l forgejo.Label) bool { return strings.EqualFold(l.Name, text) }); i >= 0 {
		return &all[i], nil
	}

	return nil, fmt.Errorf("%s has no label %s: label_list lists them", place, text)
}

// labelIDs is the labels an issue in repo can have, by name or number, as their numbers: the repository's own and, when an organization owns it,
// the organization's.
func (r *registry) labelIDs(ctx context.Context, repo repoRef, names []string) ([]int64, error) {
	if len(names) == 0 {
		return nil, nil
	}
	all, err := r.labelsIn(ctx, repo, "")
	if err != nil {
		return nil, err
	}
	org, err := r.isOrg(ctx, repo.Owner)
	if err != nil {
		return nil, err
	}
	if org {
		theirs, err := r.labelsIn(ctx, repo, repo.Owner)
		if err != nil {
			return nil, err
		}
		all = append(all, theirs...)
	}
	ids := make([]int64, 0, len(names))
	for _, name := range names {
		name = strings.TrimSpace(name)
		i := slices.IndexFunc(all, func(l forgejo.Label) bool {
			id, err := parseID(name)

			return strings.EqualFold(l.Name, name) || (err == nil && l.Id == id)
		})
		if i < 0 {
			return nil, fmt.Errorf("%s has no label %s: label_list lists them, and label_create makes one", repo, name)
		}
		ids = append(ids, all[i].Id)
	}

	return ids, nil
}

// milestoneRow is one milestone.
type milestoneRow struct {
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	State       string `json:"state"                 jsonschema:"open or closed"`
	Description string `json:"description,omitempty"`
	Due         string `json:"due,omitempty"`
	Open        int64  `json:"open_issues"`
	Closed      int64  `json:"closed_issues"`
	ClosedAt    string `json:"closed_at,omitempty"`
}

func milestoneRowOf(m *forgejo.Milestone) milestoneRow {
	return milestoneRow{ID: m.Id, Title: m.Title, State: m.State, Description: m.Description, Due: day(m.DueOn), Open: m.OpenIssues, Closed: m.ClosedIssues, ClosedAt: when(m.ClosedAt)}
}

// milestoneFind is the milestone of repo a number or a title names, open or closed.
func (r *registry) milestoneFind(ctx context.Context, repo repoRef, given any) (*forgejo.Milestone, error) {
	text, err := named(given, "milestone")
	if err != nil {
		return nil, err
	}
	if text == "" {
		return nil, errors.New("milestone is required: its title, or its number as milestone_list gives it")
	}
	if id, err := parseID(text); err == nil {
		got, err := r.fj.IssueGetMilestone(ctx, repo.Owner, repo.Name, id)
		if err != nil {
			return nil, fmt.Errorf("milestone %d of %s could not be read: %w", id, repo, refusal(err))
		}

		return got.Answer, nil
	}
	all, err := everyRow(2000, r.fj.IssueGetMilestonesListEach(ctx, repo.Owner, repo.Name, forgejo.IssueGetMilestonesListOptions{State: "all", Name: text}))
	if err != nil {
		return nil, fmt.Errorf("the milestones of %s could not be listed: %w", repo, refusal(err))
	}
	if i := slices.IndexFunc(all, func(m forgejo.Milestone) bool { return strings.EqualFold(m.Title, text) }); i >= 0 {
		return &all[i], nil
	}

	return nil, fmt.Errorf("%s has no milestone %s: milestone_list lists them", repo, text)
}

// color is a label's color as Forgejo takes it, #rrggbb, from one given with or without the #.
func color(given string) (string, error) {
	c := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(given), "#"))
	if len(c) == 3 {
		c = string([]byte{c[0], c[0], c[1], c[1], c[2], c[2]})
	}
	if len(c) != 6 || strings.Trim(c, "0123456789abcdef") != "" {
		return "", fmt.Errorf("color is %q: give it as #rrggbb, as #e11d21", given)
	}

	return "#" + c, nil
}

//nolint:gocyclo,maintidx // a dozen tools registered in one function, each a handler of its own: the count is theirs added up
func registerLabelTools(r *registry) {
	type labelListOut struct {
		Labels []labelRow `json:"labels"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "label_list",
		Description: "List the labels issues and pull requests can be given: a repository's own and, when an organization owns it, the organization's too; or only an organization's. With label, read one by its name or number.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		labelPlace

		Label any `json:"label,omitempty" jsonschema:"only this label, by its name or number"`
	},
	) (*mcp.CallToolResult, labelListOut, error) {
		repo, org, err := r.where(ctx, in.labelPlace)
		if err != nil {
			return nil, labelListOut{}, err
		}
		out := labelListOut{Labels: []labelRow{}}
		if in.Label != nil {
			got, gerr := r.labelFind(ctx, repo, org, in.Label)
			if gerr != nil {
				return nil, out, gerr
			}
			out.Labels = append(out.Labels, labelRowOf(got, org != ""))

			return nil, out, nil
		}
		own, err := r.labelsIn(ctx, repo, org)
		if err != nil {
			return nil, out, err
		}
		for i := range own {
			out.Labels = append(out.Labels, labelRowOf(&own[i], org != ""))
		}
		if org != "" {
			return nil, out, nil
		}
		isOrg, err := r.isOrg(ctx, repo.Owner)
		if err != nil || !isOrg {
			return nil, out, err
		}
		theirs, err := r.labelsIn(ctx, repo, repo.Owner)
		if err != nil {
			return nil, out, err
		}
		for i := range theirs {
			out.Labels = append(out.Labels, labelRowOf(&theirs[i], true))
		}

		return nil, out, nil
	})

	type labelChangeOut struct {
		Label   *labelRow `json:"label,omitempty"   jsonschema:"the label as Forgejo has it now, read back"`
		Changes []string  `json:"changes"`
		DryRun  bool      `json:"dry_run,omitempty"`
		Note    string    `json:"note,omitempty"`
	}
	type labelFields struct {
		Color       *string `json:"color,omitempty"       jsonschema:"its color, as #e11d21"`
		Description *string `json:"description,omitempty" jsonschema:"what it is for; empty clears it"`
		Exclusive   *bool   `json:"exclusive,omitempty"   jsonschema:"an issue has only one label of its scope at a time, the part of its name before the last /, as priority/high and priority/low"`
		Archived    *bool   `json:"archived,omitempty"    jsonschema:"keep it for the issues that have it, and stop offering it for new ones"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "label_create",
		Description: "Make a label for issues and pull requests, in a repository or in an organization, where every repository it owns can use it. A name in use there is refused. It is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		labelPlace
		dryRunArg
		labelFields

		Name string `json:"name" jsonschema:"its name; scope/name, as kind/bug, groups it with the others of that scope"`
	},
	) (*mcp.CallToolResult, labelChangeOut, error) {
		repo, org, err := r.where(ctx, in.labelPlace)
		if err != nil {
			return nil, labelChangeOut{}, err
		}
		name, err := required(in.Name, "name", "the label's name")
		if err != nil {
			return nil, labelChangeOut{}, err
		}
		if in.Color == nil {
			return nil, labelChangeOut{}, errors.New("color is required: the label's color, as #e11d21")
		}
		hex, err := color(*in.Color)
		if err != nil {
			return nil, labelChangeOut{}, err
		}
		place := cmp.Or(org, repo.String())
		if _, err := r.labelFind(ctx, repo, org, name); err == nil {
			return nil, labelChangeOut{}, fmt.Errorf("%s has a label %s already: label_edit changes it", place, name)
		}
		out := labelChangeOut{Changes: []string{}, DryRun: in.DryRun}
		if in.DryRun {
			out.Changes = append(out.Changes, fmt.Sprintf("would make the label %s in %s", name, place))

			return nil, out, nil
		}
		body := forgejo.CreateLabelOption{Name: name, Color: hex, Description: strings.TrimSpace(deref(in.Description)), Exclusive: in.Exclusive, IsArchived: in.Archived}
		var made *forgejo.Label
		if org != "" {
			got, err := r.fj.OrgCreateLabel(ctx, org, body)
			if err != nil {
				return nil, out, fmt.Errorf("the label %s was not made in %s: %w", name, place, refusal(err))
			}
			made = got.Answer
		} else {
			got, err := r.fj.IssueCreateLabel(ctx, repo.Owner, repo.Name, body)
			if err != nil {
				return nil, out, fmt.Errorf("the label %s was not made in %s: %w", name, place, refusal(err))
			}
			made = got.Answer
		}
		out.Changes = append(out.Changes, fmt.Sprintf("made the label %s in %s", name, place))
		row := labelRowOf(made, org != "")
		out.Label = &row

		return nil, out, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "label_edit",
		Description: "Change a label: its name, color, description, whether it is exclusive in its scope, and whether it is archived. The issues that have it keep it. It is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		labelPlace
		dryRunArg
		labelFields

		Label any     `json:"label"          jsonschema:"the label, by its name or number"`
		Name  *string `json:"name,omitempty" jsonschema:"a new name for it"`
	},
	) (*mcp.CallToolResult, labelChangeOut, error) {
		repo, org, err := r.where(ctx, in.labelPlace)
		if err != nil {
			return nil, labelChangeOut{}, err
		}
		now, err := r.labelFind(ctx, repo, org, in.Label)
		if err != nil {
			return nil, labelChangeOut{}, err
		}
		was := labelRowOf(now, org != "")
		c := &changes{dryRun: in.DryRun}
		body := forgejo.EditLabelOption{}
		if in.Name != nil && strings.TrimSpace(*in.Name) == "" {
			return nil, labelChangeOut{}, errors.New("name is empty: a label has to have one")
		}
		if c.text("the name", was.Name, in.Name) {
			body.Name = new(strings.TrimSpace(*in.Name))
		}
		if in.Color != nil {
			hex, err := color(*in.Color)
			if err != nil {
				return nil, labelChangeOut{}, err
			}
			if c.text("the color", was.Color, &hex) {
				body.Color = &hex
			}
		}
		if c.text("the description", was.Description, in.Description) {
			body.Description = new(strings.TrimSpace(*in.Description))
		}
		if c.choice(was.Exclusive, in.Exclusive, "make it exclusive in its scope", "make it no longer exclusive in its scope") {
			body.Exclusive = in.Exclusive
		}
		if c.choice(was.Archived, in.Archived, "archive it", "take it out of the archive") {
			body.IsArchived = in.Archived
		}
		out := labelChangeOut{Label: &was, Changes: c.list(), DryRun: in.DryRun}
		if !c.any() {
			if !givenBeyond(in.labelFields) && in.Name == nil {
				return nil, out, errNothingToChange
			}
			out.Note = "nothing to do: it is that way already"

			return nil, out, nil
		}
		if in.DryRun {
			return nil, out, nil
		}
		var got *forgejo.Label
		if org != "" {
			res, err := r.fj.OrgEditLabel(ctx, org, now.Id, body)
			if err != nil {
				return nil, labelChangeOut{Changes: []string{}}, fmt.Errorf("the label %s of %s was not changed: %w", was.Name, org, refusal(err))
			}
			got = res.Answer
		} else {
			res, err := r.fj.IssueEditLabel(ctx, repo.Owner, repo.Name, now.Id, body)
			if err != nil {
				return nil, labelChangeOut{Changes: []string{}}, fmt.Errorf("the label %s of %s was not changed: %w", was.Name, repo, refusal(err))
			}
			got = res.Answer
		}
		row := labelRowOf(got, org != "")
		out.Label = &row

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "label_delete",
		Description: "Delete a label: it comes off every issue and pull request that has it. Archiving it with label_edit keeps it on them. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		labelPlace
		confirmArg

		Label any `json:"label" jsonschema:"the label, by its name or number"`
	},
	) (*mcp.CallToolResult, labelChangeOut, error) {
		repo, org, err := r.where(ctx, in.labelPlace)
		if err != nil {
			return nil, labelChangeOut{}, err
		}
		now, err := r.labelFind(ctx, repo, org, in.Label)
		if err != nil {
			return nil, labelChangeOut{}, err
		}
		place := cmp.Or(org, repo.String())
		row := labelRowOf(now, org != "")
		out := labelChangeOut{Label: &row, Changes: []string{}, DryRun: !in.Confirm}
		said := fmt.Sprintf("delete the label %s of %s, taking it off every issue that has it", now.Name, place)
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if org != "" {
			_, err = r.fj.OrgDeleteLabel(ctx, org, now.Id)
		} else {
			_, err = r.fj.IssueDeleteLabel(ctx, repo.Owner, repo.Name, now.Id)
		}
		if err != nil {
			return nil, out, fmt.Errorf("the label %s of %s was not deleted: %w", now.Name, place, refusal(err))
		}
		out.Changes, out.Label = append(out.Changes, past(said)), nil

		return nil, out, nil
	})

	type templateOut struct {
		Templates []string   `json:"templates,omitempty" jsonschema:"the sets of labels a new repository can start with, by name"`
		Template  string     `json:"template,omitempty"`
		Labels    []labelRow `json:"labels,omitempty"    jsonschema:"the labels in the set"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "label_templates",
		Description: "List the sets of labels a new repository can start with; or with template, the labels in one.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		Template string `json:"template,omitempty" jsonschema:"read the labels in this set"`
	},
	) (*mcp.CallToolResult, templateOut, error) {
		name := strings.TrimSpace(in.Template)
		if name == "" {
			got, err := r.fj.ListLabelTemplates(ctx)
			if err != nil {
				return nil, templateOut{}, fmt.Errorf("the label sets could not be listed: %w", refusal(err))
			}

			return nil, templateOut{Templates: got.Answer}, nil
		}
		got, err := r.fj.GetLabelTemplateInfo(ctx, name)
		if err != nil {
			return nil, templateOut{}, fmt.Errorf("the label set %s could not be read: %w", name, refusal(err))
		}
		out := templateOut{Template: name, Labels: []labelRow{}}
		for _, l := range got.Answer {
			out.Labels = append(out.Labels, labelRow{Name: l.Name, Color: "#" + strings.TrimPrefix(l.Color, "#"), Description: l.Description, Exclusive: l.Exclusive})
		}

		return nil, out, nil
	})

	type milestoneListOut struct {
		Milestones []milestoneRow `json:"milestones"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "milestone_list",
		Description: "List a repository's milestones, each with its due date and how many of its issues are open and closed; or with milestone, read one by its title or number.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg

		State     string `json:"state,omitempty"     jsonschema:"open (the default), closed or all"`
		Search    string `json:"search,omitempty"    jsonschema:"only those whose title has this in it"`
		Milestone any    `json:"milestone,omitempty" jsonschema:"only this milestone, by its title or number"`
		pageArg
	},
	) (*mcp.CallToolResult, milestoneListOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, milestoneListOut{}, err
		}
		if in.Milestone != nil {
			got, gerr := r.milestoneFind(ctx, repo, in.Milestone)
			if gerr != nil {
				return nil, milestoneListOut{}, gerr
			}

			return nil, milestoneListOut{Milestones: []milestoneRow{milestoneRowOf(got)}, Total: 1}, nil
		}
		state, err := stateArg(in.State)
		if err != nil {
			return nil, milestoneListOut{}, err
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.Milestone, int, error) {
			got, gerr := r.fj.IssueGetMilestonesListWindow(ctx, repo.Owner, repo.Name, offset, limit, forgejo.IssueGetMilestonesListOptions{State: state, Name: strings.TrimSpace(in.Search)})

			return got.Items, got.Total, gerr
		})
		if err != nil {
			return nil, milestoneListOut{}, fmt.Errorf("the milestones of %s could not be listed: %w", repo, refusal(err))
		}
		out := milestoneListOut{Milestones: make([]milestoneRow, 0, len(rows)), pageOut: page}
		for i := range rows {
			out.Milestones = append(out.Milestones, milestoneRowOf(&rows[i]))
		}

		return nil, out, nil
	})

	type milestoneChangeOut struct {
		Milestone *milestoneRow `json:"milestone,omitempty" jsonschema:"the milestone as Forgejo has it now, read back"`
		Changes   []string      `json:"changes"`
		DryRun    bool          `json:"dry_run,omitempty"`
		Note      string        `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "milestone_create",
		Description: "Make a milestone in a repository: a goal issues and pull requests can be put toward, with a due date if given. A title in use is refused. It is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		dryRunArg

		Title       string `json:"title"                 jsonschema:"its title"`
		Description string `json:"description,omitempty"`
		Due         string `json:"due,omitempty"         jsonschema:"when it is due, as 2026-10-09"`
		Closed      bool   `json:"closed,omitempty"      jsonschema:"make it closed"`
	},
	) (*mcp.CallToolResult, milestoneChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, milestoneChangeOut{}, err
		}
		title, err := required(in.Title, "title", "the milestone's title")
		if err != nil {
			return nil, milestoneChangeOut{}, err
		}
		due, err := moment(in.Due, "due")
		if err != nil {
			return nil, milestoneChangeOut{}, err
		}
		if _, err := r.milestoneFind(ctx, repo, title); err == nil {
			return nil, milestoneChangeOut{}, fmt.Errorf("%s has a milestone %s already: milestone_edit changes it", repo, title)
		}
		out := milestoneChangeOut{Changes: []string{}, DryRun: in.DryRun}
		if in.DryRun {
			out.Changes = append(out.Changes, fmt.Sprintf("would make the milestone %s in %s", title, repo))

			return nil, out, nil
		}
		state := "open"
		if in.Closed {
			state = "closed"
		}
		got, err := r.fj.IssueCreateMilestone(ctx, repo.Owner, repo.Name, forgejo.CreateMilestoneOption{Title: title, Description: strings.TrimSpace(in.Description), DueOn: due, State: state})
		if err != nil {
			return nil, out, fmt.Errorf("the milestone %s was not made in %s: %w", title, repo, refusal(err))
		}
		out.Changes = append(out.Changes, fmt.Sprintf("made the milestone %s in %s", title, repo))
		row := milestoneRowOf(got.Answer)
		out.Milestone = &row

		return nil, out, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "milestone_edit",
		Description: "Change a milestone: its title, description and due date, or close or reopen it. Its issues stay in it. It is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		dryRunArg

		Milestone   any     `json:"milestone"             jsonschema:"the milestone, by its title or number"`
		Title       *string `json:"title,omitempty"       jsonschema:"a new title for it"`
		Description *string `json:"description,omitempty" jsonschema:"what it is for; empty clears it"`
		Due         *string `json:"due,omitempty"         jsonschema:"when it is due, as 2026-10-09; empty clears it"`
		Closed      *bool   `json:"closed,omitempty"      jsonschema:"true closes it, false reopens it"`
	},
	) (*mcp.CallToolResult, milestoneChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, milestoneChangeOut{}, err
		}
		now, err := r.milestoneFind(ctx, repo, in.Milestone)
		if err != nil {
			return nil, milestoneChangeOut{}, err
		}
		was := milestoneRowOf(now)
		c := &changes{dryRun: in.DryRun}
		body := forgejo.EditMilestoneOption{}
		if in.Title != nil && strings.TrimSpace(*in.Title) == "" {
			return nil, milestoneChangeOut{}, errors.New("title is empty: a milestone has to have one")
		}
		if c.text("the title", was.Title, in.Title) {
			body.Title = new(strings.TrimSpace(*in.Title))
		}
		if c.text("the description", was.Description, in.Description) {
			body.Description = new(strings.TrimSpace(*in.Description))
		}
		if in.Due != nil {
			due, gerr := moment(*in.Due, "due")
			if gerr != nil {
				return nil, milestoneChangeOut{}, gerr
			}
			if want := day(due); c.text("the due date", was.Due, &want) {
				body.DueOn = due
				if due.IsZero() {
					body.DueOn = never
				}
			}
		}
		if c.choice(was.State == "closed", in.Closed, "close it", "reopen it") {
			body.State = new("open")
			if *in.Closed {
				body.State = new("closed")
			}
		}
		out := milestoneChangeOut{Milestone: &was, Changes: c.list(), DryRun: in.DryRun}
		if !c.any() {
			if in.Title == nil && in.Description == nil && in.Due == nil && in.Closed == nil {
				return nil, out, errNothingToChange
			}
			out.Note = "nothing to do: it is that way already"

			return nil, out, nil
		}
		if in.DryRun {
			return nil, out, nil
		}
		if _, err := r.fj.IssueEditMilestone(ctx, repo.Owner, repo.Name, now.Id, body); err != nil {
			return nil, milestoneChangeOut{Changes: []string{}}, fmt.Errorf("the milestone %s of %s was not changed: %w", was.Title, repo, refusal(err))
		}
		got, err := r.fj.IssueGetMilestone(ctx, repo.Owner, repo.Name, now.Id)
		if err != nil {
			out.Note = "it was done, and could not be read back: " + refusal(err).Error()

			return nil, out, nil
		}
		row := milestoneRowOf(got.Answer)
		out.Milestone = &row

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "milestone_delete",
		Description: "Delete a milestone: its issues and pull requests stay, in no milestone. Closing it with milestone_edit keeps it. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		repoArg
		confirmArg

		Milestone any `json:"milestone" jsonschema:"the milestone, by its title or number"`
	},
	) (*mcp.CallToolResult, milestoneChangeOut, error) {
		repo, err := r.repoOf(ctx, in.repoArg)
		if err != nil {
			return nil, milestoneChangeOut{}, err
		}
		now, err := r.milestoneFind(ctx, repo, in.Milestone)
		if err != nil {
			return nil, milestoneChangeOut{}, err
		}
		row := milestoneRowOf(now)
		out := milestoneChangeOut{Milestone: &row, Changes: []string{}, DryRun: !in.Confirm}
		said := fmt.Sprintf("delete the milestone %s of %s, leaving its %s in none", now.Title, repo, several(int(now.OpenIssues+now.ClosedIssues), "issue"))
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.IssueDeleteMilestone(ctx, repo.Owner, repo.Name, now.Id); err != nil {
			return nil, out, fmt.Errorf("the milestone %s of %s was not deleted: %w", now.Title, repo, refusal(err))
		}
		out.Changes, out.Milestone = append(out.Changes, past(said)), nil

		return nil, out, nil
	})
}

// stateArg is an open, closed or all argument as Forgejo takes it: open unless given.
func stateArg(given string) (string, error) {
	switch s := strings.ToLower(strings.TrimSpace(given)); s {
	case "":
		return "open", nil
	case "open", "closed", "all":
		return s, nil
	default:
		return "", fmt.Errorf("state is %q: it is open, closed or all", given)
	}
}
