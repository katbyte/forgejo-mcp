package tools

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/pandorest/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// packageTypes is each kind of package Forgejo keeps, as its registries name them.
var packageTypes = []string{
	"alpine", "cargo", "chef", "composer", "conan", "conda", "container", "cran", "debian", "generic", "go", "helm", "maven", "npm", "nuget", "pub", "pypi", "rpm",
	"rubygems", "swift", "vagrant",
}

// packageType is the kind a call names, checked.
func packageType(given string, need bool) (string, error) {
	kind := strings.ToLower(strings.TrimSpace(given))
	switch {
	case kind == "" && !need:
		return "", nil
	case kind == "":
		return "", fmt.Errorf("type is required: one of %s", strings.Join(packageTypes, ", "))
	case !slices.Contains(packageTypes, kind):
		return "", fmt.Errorf("type is %q: it is one of %s", given, strings.Join(packageTypes, ", "))
	}

	return kind, nil
}

// packageRow is one version of a package.
type packageRow struct {
	Type    string `json:"type"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Repo    string `json:"repo,omitempty"    jsonschema:"the repository it is linked to, shown on its page"`
	By      string `json:"by,omitempty"      jsonschema:"who published it"`
	Created string `json:"created,omitempty"`
	URL     string `json:"url"`
}

func packageRowOf(p *forgejo.Package) packageRow {
	row := packageRow{Type: p.Type, Name: p.Name, Version: p.Version, Created: when(p.CreatedAt), URL: p.HtmlUrl}
	if p.Repository != nil {
		row.Repo = p.Repository.FullName
	}
	if p.Creator != nil {
		row.By = p.Creator.Login
	}

	return row
}

// packageFileRow is one file of a version of a package.
type packageFileRow struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256,omitempty"`
}

// packageArg names one package of an owner.
type packageArg struct {
	Owner string `json:"owner" jsonschema:"the user or organization it belongs to"`
	Type  string `json:"type"  jsonschema:"what kind it is, as npm, container, pypi or generic"`
	Name  string `json:"name"`
}

func (p packageArg) checked() (packageArg, error) {
	kind, err := packageType(p.Type, true)
	if err != nil {
		return p, err
	}
	p.Type = kind
	if p.Owner = strings.TrimSpace(p.Owner); p.Owner == "" {
		return p, errors.New("owner is required: the user or organization the package belongs to")
	}
	if p.Name = strings.TrimSpace(p.Name); p.Name == "" {
		return p, errors.New("name is required: the package's name")
	}

	return p, nil
}

func (p packageArg) String() string {
	return fmt.Sprintf("the %s package %s of %s", p.Type, p.Name, p.Owner)
}

// packageVersions is every version of one package, newest first: Forgejo finds them by a search on the name, so others whose name holds it are left out.
func (r *registry) packageVersions(ctx context.Context, p packageArg) ([]forgejo.Package, error) {
	all, err := everyRow(5000, r.fj.ListPackagesEach(ctx, p.Owner, forgejo.ListPackagesOptions{Type: p.Type, Q: p.Name}))
	if err != nil {
		return nil, fmt.Errorf("the packages of %s could not be listed: %w", p.Owner, refusal(err))
	}

	return slices.DeleteFunc(all, func(q forgejo.Package) bool { return q.Name != p.Name }), nil
}

//nolint:gocyclo // four tools registered in one function, each a handler of its own: the count is theirs added up
func registerPackageTools(r *registry) {
	type packagesOut struct {
		Packages []packageRow `json:"packages"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "package_list",
		Description: "List the packages a user or an organization has published, one row a version, newest first: their kind, the repository each is linked to, and who published it.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		Owner  string `json:"owner"            jsonschema:"the user or organization"`
		Type   string `json:"type,omitempty"   jsonschema:"only those of this kind, as npm, container, pypi or generic"`
		Search string `json:"search,omitempty" jsonschema:"only those whose name has this in it"`
		pageArg
	},
	) (*mcp.CallToolResult, packagesOut, error) {
		owner, err := required(in.Owner, "owner", "the user or organization")
		if err != nil {
			return nil, packagesOut{}, err
		}
		kind, err := packageType(in.Type, false)
		if err != nil {
			return nil, packagesOut{}, err
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.Package, int, error) {
			got, gerr := r.fj.ListPackagesWindow(ctx, owner, offset, limit, forgejo.ListPackagesOptions{Type: kind, Q: strings.TrimSpace(in.Search)})

			return got.Items, got.Total, gerr
		})
		if err != nil {
			return nil, packagesOut{}, fmt.Errorf("the packages of %s could not be listed: %w", owner, refusal(err))
		}
		out := packagesOut{Packages: make([]packageRow, 0, len(rows)), pageOut: page}
		for i := range rows {
			out.Packages = append(out.Packages, packageRowOf(&rows[i]))
		}

		return nil, out, nil
	})

	type packageOut struct {
		packageRow

		Files []packageFileRow `json:"files"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "package_get",
		Description: "Read one version of a package: who published it, the repository it is linked to, and its files with their sizes and checksums.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		packageArg

		Version string `json:"version" jsonschema:"the version"`
	},
	) (*mcp.CallToolResult, packageOut, error) {
		p, err := in.checked()
		if err != nil {
			return nil, packageOut{}, err
		}
		version, err := required(in.Version, "version", "the version of the package")
		if err != nil {
			return nil, packageOut{}, err
		}
		got, err := r.fj.GetPackage(ctx, p.Owner, p.Type, p.Name, version)
		switch {
		case client.IsNotFound(err):
			return nil, packageOut{}, fmt.Errorf("%s has no version %s: package_list lists them", p, version)
		case err != nil:
			return nil, packageOut{}, fmt.Errorf("%s %s could not be read: %w", p, version, refusal(err))
		}
		out := packageOut{packageRow: packageRowOf(got.Answer), Files: []packageFileRow{}}
		files, err := r.fj.ListPackageFiles(ctx, p.Owner, p.Type, p.Name, version)
		if err != nil {
			return nil, out, fmt.Errorf("the files of %s %s could not be listed: %w", p, version, refusal(err))
		}
		for _, f := range files.Answer {
			out.Files = append(out.Files, packageFileRow{Name: f.Name, Size: f.Size, SHA256: f.Sha256})
		}

		return nil, out, nil
	})

	type packageChangeOut struct {
		Package string   `json:"package"`
		Repo    string   `json:"repo,omitempty"    jsonschema:"the repository it is linked to now"`
		Changes []string `json:"changes"`
		DryRun  bool     `json:"dry_run,omitempty"`
		Note    string   `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "package_link",
		Description: "Link a package, every version of it, to one of its owner's repositories, so it shows there; or with repo empty, unlink it.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		packageArg
		dryRunArg

		Repo string `json:"repo" jsonschema:"the repository's name, under the package's owner; empty unlinks it"`
	},
	) (*mcp.CallToolResult, packageChangeOut, error) {
		p, err := in.checked()
		if err != nil {
			return nil, packageChangeOut{}, err
		}
		versions, err := r.packageVersions(ctx, p)
		if err != nil {
			return nil, packageChangeOut{}, err
		}
		if len(versions) == 0 {
			return nil, packageChangeOut{}, fmt.Errorf("%s has no %s package %s: package_list lists them", p.Owner, p.Type, p.Name)
		}
		now := packageRowOf(&versions[0]).Repo
		want := strings.TrimSpace(in.Repo)
		if i := strings.LastIndex(want, "/"); i >= 0 {
			if !strings.EqualFold(want[:i], p.Owner) {
				return nil, packageChangeOut{}, fmt.Errorf("repo %s is not %s's: a package links only to a repository of its own owner", want, p.Owner)
			}
			want = want[i+1:]
		}
		out := packageChangeOut{Package: p.String(), Repo: now, Changes: []string{}, DryRun: in.DryRun}
		var said string
		switch {
		case want == "" && now == "":
			out.Note = "nothing to do: it is linked to no repository"

			return nil, out, nil
		case want == "":
			said = fmt.Sprintf("unlink %s from %s", p, now)
		case strings.EqualFold(p.Owner+"/"+want, now):
			out.Note = "nothing to do: it is linked to " + now

			return nil, out, nil
		default:
			said = fmt.Sprintf("link %s to %s/%s", p, p.Owner, want)
			if now != "" {
				said += ", which was linked to " + now
			}
		}
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)

			return nil, out, nil
		}
		if want == "" {
			_, err = r.fj.UnlinkPackage(ctx, p.Owner, p.Type, p.Name)
		} else {
			_, err = r.fj.LinkPackage(ctx, p.Owner, p.Type, p.Name, want)
		}
		switch {
		case client.IsNotFound(err) && want != "":
			return nil, out, fmt.Errorf("%s has no repository %s", p.Owner, want)
		case err != nil:
			return nil, out, fmt.Errorf("%s was not changed: %w", p, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))
		if back, err := r.packageVersions(ctx, p); err == nil && len(back) > 0 {
			out.Repo = packageRowOf(&back[0]).Repo
		}

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "package_delete",
		Description: "Delete one version of a package, with its files. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		packageArg
		confirmArg

		Version string `json:"version" jsonschema:"the version to delete"`
	},
	) (*mcp.CallToolResult, packageChangeOut, error) {
		p, err := in.checked()
		if err != nil {
			return nil, packageChangeOut{}, err
		}
		version, err := required(in.Version, "version", "the version of the package")
		if err != nil {
			return nil, packageChangeOut{}, err
		}
		got, err := r.fj.ListPackageFiles(ctx, p.Owner, p.Type, p.Name, version)
		switch {
		case client.IsNotFound(err):
			return nil, packageChangeOut{}, fmt.Errorf("%s has no version %s: package_list lists them", p, version)
		case err != nil:
			return nil, packageChangeOut{}, fmt.Errorf("%s %s could not be read: %w", p, version, refusal(err))
		}
		var size int64
		for _, f := range got.Answer {
			size += f.Size
		}
		out := packageChangeOut{Package: p.String(), Changes: []string{}, DryRun: !in.Confirm}
		said := fmt.Sprintf("delete version %s of %s, %s of %d bytes", version, p, several(len(got.Answer), "file"), size)
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.DeletePackage(ctx, p.Owner, p.Type, p.Name, version); err != nil {
			return nil, out, fmt.Errorf("%s %s was not deleted: %w", p, version, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))

		return nil, out, nil
	})
}
