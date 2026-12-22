package workarounds

import (
	"errors"
	"slices"

	pandorest "github.com/katbyte/pandorest/importer/workarounds"
	"github.com/katbyte/pandorest/openapi"
)

// unadoptedQuery gives the list of repositories on disk that Forgejo does not know of the name its filter really goes by.
type unadoptedQuery struct{}

func (unadoptedQuery) Name() string    { return Service + "-unadopted-query" }
func (unadoptedQuery) Service() string { return Service }
func (unadoptedQuery) Bug() string {
	return "GET /admin/unadopted reads its filter from query, where the document names it pattern, so a filter sent as pattern is dropped and every repository comes back."
}

func (unadoptedQuery) Apply(spec *openapi.Spec) error {
	op, err := pandorest.Operation(spec, "GET", "/api/v1/admin/unadopted")
	if err != nil {
		return err
	}
	named := func(name string) func(*openapi.Parameter) bool {
		return func(p *openapi.Parameter) bool { return p.In == "query" && p.Name == name }
	}
	i := slices.IndexFunc(op.Parameters, named("pattern"))
	if i < 0 || slices.ContainsFunc(op.Parameters, named("query")) {
		return errors.New("it no longer documents a pattern filter, or documents query already")
	}
	renamed := *op.Parameters[i]
	renamed.Name = "query"
	op.Parameters[i] = &renamed

	return nil
}
