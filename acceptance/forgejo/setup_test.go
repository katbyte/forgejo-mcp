//go:build acceptance

package forgejo_test

import (
	"strconv"
	"strings"
	"testing"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/pandorest/client"
)

// The server is the release the client was built for, and the token this run minted is its administrator's, listed by its last eight characters and
// never whole. Tokens are made and revoked only with a password.
func TestTheServerAndTheToken(t *testing.T) {
	c := fj(t)

	v, err := c.GetVersion(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(v.Answer.Version, "15.") {
		t.Errorf("the server is %q, want the 15 release api-defs holds", v.Answer.Version)
	}

	me, err := c.UserGetCurrent(t.Context())
	if err != nil || me.Answer.Login != world.User || !me.Answer.IsAdmin {
		t.Fatalf("the token's user = %+v, %v", me.Answer, err)
	}

	tokens, err := c.UserGetTokens(t.Context(), world.User)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, token := range tokens.Answer {
		if token.Sha1 != "" {
			t.Errorf("%s is listed whole", token.Name)
		}
		found = found || strings.HasSuffix(world.Token, token.TokenLastEight)
	}
	if !found {
		t.Errorf("the token this run minted is not among the %d listed", len(tokens.Answer))
	}

	// a token is made and revoked only by a user signed in with their password, and once revoked it is refused
	basic, err := forgejo.WithBasicAuth(world.Server, world.User, world.Password, client.WithCalls(&calls))
	if err != nil {
		t.Fatal(err)
	}
	made, err := basic.UserCreateToken(t.Context(), world.User, forgejo.CreateAccessTokenOption{Name: named(t, "token"), Scopes: []string{"read:user"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.UserCreateToken(t.Context(), world.User, forgejo.CreateAccessTokenOption{Name: named(t, "refused"), Scopes: []string{"read:user"}}); client.StatusCode(err) != 401 {
		t.Errorf("made with a token = %v", err)
	}
	if _, err := basic.UserDeleteAccessToken(t.Context(), world.User, strconv.FormatInt(made.Answer.Id, 10)); err != nil {
		t.Fatal(err)
	}
	revoked, err := forgejo.Connect(world.Server, made.Answer.Sha1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := revoked.UserGetCurrent(t.Context()); client.StatusCode(err) != 401 {
		t.Errorf("a revoked token = %v", err)
	}
}

// A token the server never made is refused in words that say so and hold none of it, even for the version, which the server tells anyone who sends
// no token at all.
func TestATokenIsRefusedPlainly(t *testing.T) {
	fj(t)

	stranger, err := forgejo.Connect(world.Server, "0000000000000000000000000000000000000000")
	if err != nil {
		t.Fatal(err)
	}
	_, err = stranger.UserGetCurrent(t.Context())
	if !client.IsUnauthorized(err) || !strings.Contains(err.Error(), "the access token was refused: it is wrong, or was deleted") || strings.Contains(err.Error(), "0000000000") {
		t.Errorf("a token the server never made = %v", err)
	}

	if _, err = stranger.GetVersion(t.Context()); !client.IsUnauthorized(err) {
		t.Errorf("the version asked with a token the server never made = %v", err)
	}

	// a wrong password is refused, and not repeated
	basic, err := forgejo.WithBasicAuth(world.Server, world.User, "not-the-password-at-all")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = basic.UserGetCurrent(t.Context()); !client.IsUnauthorized(err) || strings.Contains(err.Error(), "not-the-password-at-all") {
		t.Errorf("a wrong password = %v", err)
	}
}

// What is not there is said plainly, in place of the name of the code in Forgejo that looked for it, and an address that is no Forgejo's API is told
// from a Forgejo that has nothing there.
func TestWhatIsNotThereIsSaidPlainly(t *testing.T) {
	c := fj(t)

	if _, err := c.UserGet(t.Context(), "nobody-is-called-this"); !client.IsNotFound(err) || !strings.Contains(err.Error(), "no user or organization is named nobody-is-called-this") {
		t.Errorf("a user who is not there = %v", err)
	}
	if _, err := c.OrgGet(t.Context(), "no-org-is-called-this"); !client.IsNotFound(err) || !strings.Contains(err.Error(), "no user or organization is named no-org-is-called-this") {
		t.Errorf("an organization that is not there = %v", err)
	}
	if _, err := c.RepoGet(t.Context(), world.User, "no-repository-is-called-this"); !client.IsNotFound(err) {
		t.Errorf("a repository that is not there = %v", err)
	}

	elsewhere, err := forgejo.Connect(world.Server+"/not-forgejo", world.Token)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := elsewhere.GetVersion(t.Context()); !client.IsNotFound(err) || !strings.Contains(err.Error(), "the server url may not be a Forgejo") {
		t.Errorf("an address that is no Forgejo's API = %v", err)
	}
}

// A list answers one page and says how long the whole list is in a header, which is the only place it does.
func TestAListSaysHowLongItIs(t *testing.T) {
	c := fj(t)

	for _, what := range []string{"one", "two"} {
		name := named(t, what)
		if _, err := c.CreateCurrentUserRepo(t.Context(), forgejo.CreateRepoOption{Name: name}); err != nil {
			t.Fatal(err)
		}
		ctx := noCancel(t)
		t.Cleanup(func() { _, _ = c.RepoDelete(ctx, world.User, name) })
	}

	got, err := c.UserCurrentListRepos(t.Context(), forgejo.UserCurrentListReposOptions{Page: new(1), Limit: new(1)})
	if err != nil {
		t.Fatal(err)
	}
	total, err := strconv.Atoi(got.HttpResponse.Header.Get("X-Total-Count"))
	if len(got.Answer) != 1 || err != nil || total < 2 {
		t.Errorf("one page of %d, of %q in all: want one of at least two", len(got.Answer), got.HttpResponse.Header.Get("X-Total-Count"))
	}
}
