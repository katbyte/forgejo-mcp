package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/go-kt/httpc"
	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/pandorest/client"
)

// refusal is a failed call with what to do about it, where the failure is one a setting of this server's fixes or a name that has moved.
func refusal(err error) error {
	if to := movedTo(err); to != "" {
		return fmt.Errorf("it has moved to %s, renamed or given to another owner: use that name", to)
	}
	switch {
	case client.IsNotFound(err) && slices.Equal(client.Messages(err), []string{targetNotFound}):
		return notThereError{err}
	case client.IsUnauthorized(err) && slices.ContainsFunc(client.Messages(err), func(m string) bool { return strings.Contains(m, "token") }):
		return fmt.Errorf("%w (set --token, FORGEJO_TOKEN, to an access token of this Forgejo's)", err)
	case client.IsForbidden(err):
		return fmt.Errorf("%w (what these tools may do is what the access token's scopes and its user may do)", err)
	default:
		return err
	}
}

// targetNotFound is all Forgejo says of most things that are not there: of a thing the token's user may not see, too.
const targetNotFound = "The target couldn't be found."

// notThereError is a thing Forgejo said is not there in no more words than that, said plainly, without the call it was asked by.
type notThereError struct{ err error }

func (notThereError) Error() string { return "it is not there, or the token's user cannot see it" }

func (e notThereError) Unwrap() error { return e.err }

// movedTo is the new name of a repository, user or organization a call was sent away from, when Forgejo answered the old name with a redirect to
// it: a rename or a transfer leaves one behind. Any other redirect, as from a server url that points at something in front of Forgejo, is not.
func movedTo(err error) string {
	redirect, ok := errors.AsType[*httpc.RedirectError](err)
	if !ok {
		return ""
	}
	to, perr := url.Parse(redirect.To)
	if perr != nil {
		return ""
	}
	named := func(path string) string {
		_, rest, ok := strings.Cut(path, "/api/v1/")
		if !ok {
			return ""
		}
		parts := strings.Split(rest, "/")
		switch {
		case parts[0] == "repos" && len(parts) >= 3:
			return parts[1] + "/" + parts[2]
		case (parts[0] == "users" || parts[0] == "orgs") && len(parts) >= 2:
			return parts[1]
		default:
			return ""
		}
	}
	was, now := named(redirect.Path), named(to.Path)
	if was == "" || now == "" || was == now {
		return ""
	}

	return now
}

// dryRunArg is the argument every tool that changes something takes to say what it would do and do nothing.
type dryRunArg struct {
	DryRun bool `json:"dry_run,omitempty" jsonschema:"say what would be done and do nothing"`
}

// confirmArg is the argument every delete takes, and every write that cannot be undone: without it nothing is done and the answer says what would be.
type confirmArg struct {
	Confirm bool `json:"confirm,omitempty" jsonschema:"do it: without this the answer says what would be done and nothing is"`
}

// pageArg is the two arguments every list takes.
type pageArg = mcpregistry.PageIn

// pageOut is what every list answers beside its rows.
type pageOut = mcpregistry.PageOut

// forgejoPage is the most rows Forgejo answers in one page: it cuts a bigger limit to this without a word (GET /settings/api, max_response_items).
const forgejoPage = 50

// readWindow reads rows offset to offset+limit of a list, and how many it holds in all: one of the client's Window methods.
type readWindow[T any] func(ctx context.Context, offset, limit int) ([]T, int, error)

// windowOf is one page of a list, as every list here pages: limit and offset, whatever Forgejo's own page size.
func windowOf[T any](ctx context.Context, in pageArg, read readWindow[T]) (rows []T, paged pageOut, err error) {
	limit, offset := in.Args()
	rows, total, err := read(ctx, offset, limit)
	if err != nil {
		return nil, pageOut{}, loaded(err)
	}

	return rows, mcpregistry.Paged(offset, len(rows), total), nil
}

// loaded is an error from reading a list, in the server's words rather than wrapped in the client's own that it was loading results.
func loaded(err error) error {
	if inner := errors.Unwrap(err); inner != nil && strings.HasPrefix(err.Error(), "loading results: ") {
		return inner
	}

	return err
}

// everyRow reads the whole of a list, for a tool that has to look at all of it: an audit, a lookup by name. at most is the most rows read, which
// ends a list that runs on past what any one call should read; going past it is an error rather than an answer from part of the list.
func everyRow[T any](atMost int, rows iter.Seq2[T, error]) ([]T, error) {
	var all []T
	for row, err := range rows {
		if err != nil {
			return nil, loaded(err)
		}
		if len(all) == atMost {
			return nil, fmt.Errorf("the list runs past %d rows, more than one call reads: narrow it", atMost)
		}
		all = append(all, row)
	}

	return all, nil
}

// named is a thing an argument names, as text: a name as it came, a number as its digits, and nothing for an argument left out.
func named(given any, what string) (string, error) {
	switch given := given.(type) {
	case nil:
		return "", nil
	case string:
		return strings.TrimSpace(given), nil
	case float64:
		if given != float64(int64(given)) {
			return "", fmt.Errorf("%s is %v: its number is a whole one", what, given)
		}

		return strconv.FormatInt(int64(given), 10), nil
	default:
		return "", fmt.Errorf("%s is %v: it is a name or a number", what, given)
	}
}

// number is an argument that names a thing by its number, as a whole number: an issue's index, a comment's id.
func number(given int64, what string) (int64, error) {
	if given <= 0 {
		return 0, fmt.Errorf("%s is required: its number, which is above 0", what)
	}

	return given, nil
}

// required is a text argument that must be given, trimmed.
func required(given, what, says string) (string, error) {
	given = strings.TrimSpace(given)
	if given == "" {
		return "", fmt.Errorf("%s is required: %s", what, says)
	}

	return given, nil
}

// givenBeyond reports whether a call's arguments hold anything beside the ones named, by their JSON names: an edit with nothing in it to change is
// refused rather than answered as done.
func givenBeyond(in any, besides ...string) bool {
	raw, err := json.Marshal(in)
	if err != nil {
		return true
	}
	var all map[string]json.RawMessage
	if json.Unmarshal(raw, &all) != nil {
		return true
	}
	for _, name := range besides {
		delete(all, name)
	}

	return len(all) > 0
}

// errNothingToChange is a change asked for with nothing in it to change.
var errNothingToChange = errors.New("nothing to change was given")

// several counts things in words: 1 repository, 3 issues.
func several(n int, thing string) string {
	if n == 1 {
		return "1 " + thing
	}

	if strings.HasSuffix(thing, "y") && !strings.ContainsAny(thing[len(thing)-2:len(thing)-1], "aeiou") {
		return strconv.Itoa(n) + " " + thing[:len(thing)-1] + "ies"
	}

	return strconv.Itoa(n) + " " + thing + "s"
}

// moment is a time an argument gives, as 2026-10-09T14:00:00Z or a date as 2026-10-09, which is that day's start in UTC.
func moment(text, what string) (forgejo.Time, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return forgejo.Time{}, nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", time.DateOnly} {
		if t, err := time.Parse(layout, text); err == nil {
			return forgejo.Time{Time: t.UTC()}, nil
		}
	}

	return forgejo.Time{}, fmt.Errorf("%s is %q, which is no time: give it as 2026-10-09T14:00:00Z, or a date as 2026-10-09", what, text)
}

// day is a time said as its date, or nothing for one never set.
func day(t forgejo.Time) string {
	if t.IsZero() || t.Unix() == 0 {
		return ""
	}

	return t.UTC().Format(time.DateOnly)
}

// never is the time Forgejo reads as no time at all: it keeps a date not set as 0, and the zero time is not sent, so clearing one sends this.
var never = forgejo.Time{Time: time.Unix(0, 0).UTC()}

// parseID is a number an argument gives as text, as a label's or a milestone's, when it is one.
func parseID(text string) (int64, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(text), 10, 64)
	if err == nil && id <= 0 {
		return 0, fmt.Errorf("%d is no number of anything: they start at 1", id)
	}

	return id, err
}
