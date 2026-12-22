package workarounds

import (
	"errors"

	pandorest "github.com/katbyte/pandorest/importer/workarounds"
	"github.com/katbyte/pandorest/openapi"
)

// transferPending gives a transfer the answer it has when it waits for its recipient: the repository, as when it is done at once, under a 201.
type transferPending struct{}

func (transferPending) Name() string    { return Service + "-transfer-pending" }
func (transferPending) Service() string { return Service }
func (transferPending) Bug() string {
	return "POST /repos/{owner}/{repo}/transfer answers 201 with the repository when the transfer waits for its recipient to accept it, and 202 when it is done at once; the document declares the 202 alone."
}

func (transferPending) Apply(spec *openapi.Spec) error {
	op, err := pandorest.Operation(spec, "POST", "/api/v1/repos/{owner}/{repo}/transfer")
	if err != nil {
		return err
	}
	done := op.Responses["202"]
	if done == nil || op.Responses["201"] != nil {
		return errors.New("it no longer documents a 202 and no 201")
	}
	op.Responses["201"] = &openapi.Response{Description: "the transfer waits for its recipient to accept it", Content: done.Content}

	return nil
}
