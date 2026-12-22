package forgejo

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/pandorest/client"
)

// This file is written by hand, beside the generated ones: it tests what is Forgejo's own about being talked to (service.go).

// aToken is an access token in the shape Forgejo mints them, and no real one.
const aToken = "0123456789abcdef0123456789abcdef01234567"

// answering is a server that answers every request with one status and body, and keeps the Authorization header of each, closed when the test ends.
func answering(t *testing.T, status int, body string) (server *httptest.Server, auths *[]string) {
	t.Helper()

	var sent []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent = append(sent, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)

	return srv, &sent
}

// A token is sent as a bearer token, and a password as a user's sign-in, which an error never repeats.
func TestHowACallerIsSent(t *testing.T) {
	t.Parallel()

	srv, sent := answering(t, http.StatusOK, `{"version":"15.0.14"}`)
	c, err := Connect(srv.URL, " "+aToken+" ")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.GetVersion(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := Connect(srv.URL, " "); err == nil {
		t.Error("a client with no token was made")
	}

	refusing, _ := answering(t, http.StatusUnauthorized, `{"message":"user's password is invalid [uid: 1, name: alice, password: hunter2-hunter2]"}`)
	basic, err := WithBasicAuth(refusing.URL, "alice", "hunter2-hunter2")
	if err != nil {
		t.Fatal(err)
	}
	_, err = basic.UserGetCurrent(context.Background())
	if err == nil || strings.Contains(err.Error(), "hunter2-hunter2") {
		t.Errorf("a wrong password = %v, wants it refused without the password in it", err)
	}

	if len(*sent) != 1 || (*sent)[0] != "Bearer "+aToken {
		t.Errorf("sent %q, want the token as a bearer token with no spaces", *sent)
	}
}

// What Forgejo says went wrong is read from its message and its reasons, and its own wording for something that is not there is said plainly,
// wherever it puts it.
func TestErrorMessages(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		body string
		want []string
	}{
		"a user that is not there":           {`{"message":"user redirect does not exist [name: bob]","url":"x"}`, []string{"no user or organization is named bob"}},
		"an organization that is not there":  {`{"message":"GetOrgByName","url":"x","errors":["user redirect does not exist [name: acme]"]}`, []string{"no user or organization is named acme"}},
		"a repository that is not there":     {`{"message":"GetRepositoryByName","errors":["repository does not exist [id: 0, uid: 3, owner_name: acme, name: tools]"]}`, []string{"no repository is named tools"}},
		"a message and a reason":             {`{"message":"Validation failed","errors":["name is too long"]}`, []string{"Validation failed", "name is too long"}},
		"a reason it says no more of":        {`{"message":"The target couldn't be found.","errors":[]}`, []string{"The target couldn't be found."}},
		"something else that does not exist": {`{"message":"label does not exist [id: 4]"}`, []string{"label does not exist [id: 4]"}},
		"no refusal of Forgejo's":            {`not json`, nil},
	} {
		if got := errorMessages([]byte(tc.body)); !slices.Equal(got, tc.want) {
			t.Errorf("%s = %q, want %q", name, got, tc.want)
		}
	}
}

// A refusal says whose fault it is only where that is sure: a 401 is the token's when it says so, since Forgejo answers one for a mirror address it
// will not push to as well.
func TestNote(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		failure client.Failure
		want    string
	}{
		"a token it does not have":         {client.Failure{StatusCode: http.StatusUnauthorized, Credentialed: true, Body: []byte(`{"message":"access token does not exist"}`)}, "it is wrong, or was deleted"},
		"no token":                         {client.Failure{StatusCode: http.StatusUnauthorized, Body: []byte(`{"message":"token is required"}`)}, "this needs an access token"},
		"a mirror address it will not use": {client.Failure{StatusCode: http.StatusUnauthorized, Credentialed: true, Body: []byte(`{"message":"Permission denied"}`)}, ""},
		"a scope the token lacks":          {client.Failure{StatusCode: http.StatusForbidden, Body: []byte(`{"message":"token does not have at least one of required scope(s): [write:repository]"}`)}, "does not have the scope"},
		"what the user may not do":         {client.Failure{StatusCode: http.StatusForbidden, Body: []byte(`{"message":"must be an admin"}`)}, "may not do this"},
		"a path it does not answer":        {client.Failure{StatusCode: http.StatusNotFound, Body: []byte("404 page not found")}, "may not be a Forgejo"},
		"a thing that is not there":        {client.Failure{StatusCode: http.StatusNotFound, Body: []byte(`{"message":"GetUserByName"}`)}, ""},
	} {
		got := note(tc.failure)
		if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
			t.Errorf("%s = %q, want %q", name, got, tc.want)
		}
	}
}
