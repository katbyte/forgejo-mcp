package workarounds

import (
	"errors"

	pandorest "github.com/katbyte/pandorest/importer/workarounds"
	"github.com/katbyte/pandorest/openapi"
)

// mergeScheduled gives a merge the answer it has when it is put off until the pull request's checks pass: nothing, as when it is merged now, under a
// 201.
type mergeScheduled struct{}

func (mergeScheduled) Name() string    { return Service + "-merge-scheduled" }
func (mergeScheduled) Service() string { return Service }
func (mergeScheduled) Bug() string {
	return "POST /repos/{owner}/{repo}/pulls/{index}/merge answers 201 when merge_when_checks_succeed puts the merge off until the checks pass, and 200 when it merges now; the document declares the 200 alone, so a merge that was put off reads as refused."
}

func (mergeScheduled) Apply(spec *openapi.Spec) error {
	op, err := pandorest.Operation(spec, "POST", "/api/v1/repos/{owner}/{repo}/pulls/{index}/merge")
	if err != nil {
		return err
	}
	now := op.Responses["200"]
	if now == nil || op.Responses["201"] != nil {
		return errors.New("it no longer documents a 200 and no 201")
	}
	op.Responses["201"] = &openapi.Response{Description: "the merge waits for the pull request's checks to pass", Content: now.Content}

	return nil
}
