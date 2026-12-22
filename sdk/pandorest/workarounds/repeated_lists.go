package workarounds

import (
	"fmt"
	"slices"

	pandorest "github.com/katbyte/pandorest/importer/workarounds"
	"github.com/katbyte/pandorest/openapi"
)

// repeatedLists sends the lists Forgejo reads one value at a time as it reads them: the name again for each value.
type repeatedLists struct{}

// repeatedListsOf is each list, by the call it is a filter of.
var repeatedListsOf = map[string][]string{
	"/api/v1/repos/{owner}/{repo}/actions/runs":  {"event", "status"},
	"/api/v1/repos/{owner}/{repo}/actions/tasks": {"status"},
}

func (repeatedLists) Name() string    { return Service + "-repeated-lists" }
func (repeatedLists) Service() string { return Service }
func (repeatedLists) Bug() string {
	return "GET /repos/{owner}/{repo}/actions/runs (event, status) and /actions/tasks (status) read a list as the name repeated for each value, where the document says to send it once with the values joined by commas, so two values are refused as one unknown one."
}

func (repeatedLists) Apply(spec *openapi.Spec) error {
	for path, names := range repeatedListsOf {
		op, err := pandorest.Operation(spec, "GET", path)
		if err != nil {
			return err
		}
		for _, name := range names {
			i := slices.IndexFunc(op.Parameters, func(p *openapi.Parameter) bool { return p.In == "query" && p.Name == name })
			if i < 0 {
				return fmt.Errorf("GET %s no longer documents %s", path, name)
			}
			if op.Parameters[i].Exploded() {
				return fmt.Errorf("GET %s documents %s as sent once for each value already", path, name)
			}
			fixed := *op.Parameters[i]
			fixed.Style, fixed.Explode = "form", new(true)
			op.Parameters[i] = &fixed
		}
	}

	return nil
}
