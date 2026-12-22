//go:build acceptance

package tools_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/forgejo-mcp/lib/testenv"
	"github.com/katbyte/go-kt/mcp/acctest"
)

// Users are found, followed and blocked, and what they did is counted.
func TestUsers(t *testing.T) {
	if me := call(t, "user_get", nil); me["login"] != world.User || !acctest.BoolOf(me["admin"]) {
		t.Errorf("the token's user = %v", me)
	}
	if got := call(t, "user_get", map[string]any{"user": bob}); got["login"] != bob || acctest.BoolOf(got["admin"]) {
		t.Errorf("bob = %v", got)
	}
	holds(t, "one there is not", refused(t, "user_get", map[string]any{"user": "nobody-at-all"}), "there is no user nobody-at-all")
	if found := names(call(t, "user_search", map[string]any{"query": bob}), "users", "login"); !slices.Contains(found, bob) {
		t.Errorf("searched for = %v", found)
	}

	// what is done in a repository is forgotten when it is deleted, so something is done for these to count
	full := repoFor(t, "activity")
	call(t, "issue_create", map[string]any{"repo": full, "title": "something done"})
	if days := acctest.RowsOf(call(t, "user_heatmap", map[string]any{"user": world.User})["days"]); len(days) == 0 {
		t.Error("the administrator did nothing this year")
	}
	if done := names(call(t, "user_activity", map[string]any{"user": world.User, "limit": 3}), "activity", "repo"); !slices.Contains(done, full) {
		t.Errorf("activity = %v", done)
	}

	call(t, "user_follow", map[string]any{"user": bob, "following": false})
	for round := range 2 {
		out := call(t, "user_follow", map[string]any{"user": bob})
		if round == 1 && len(acctest.Texts(out["changes"])) != 0 {
			t.Errorf("followed twice = %v", out)
		}
	}
	if followers := names(call(t, "user_follows", map[string]any{"user": bob}), "users", "login"); !slices.Contains(followers, world.User) {
		t.Errorf("bob's followers = %v", followers)
	}
	if following := names(call(t, "user_follows", map[string]any{"following": true}), "users", "login"); !slices.Contains(following, bob) {
		t.Errorf("whom the administrator follows = %v", following)
	}
	if out := call(t, "user_follows", map[string]any{"target": bob}); !acctest.BoolOf(out["follows"]) {
		t.Errorf("whether they follow bob = %v", out)
	}
	call(t, "user_follow", map[string]any{"user": bob, "following": false})
	if out := call(t, "user_follows", map[string]any{"target": bob}); acctest.BoolOf(out["follows"]) {
		t.Errorf("after = %v", out)
	}

	call(t, "user_block", map[string]any{"user": bob})
	suite.PutBack(t, "user_block", map[string]any{"user": bob, "blocked": false})
	if blocked := names(call(t, "user_blocks", nil), "blocked", "user"); !slices.Contains(blocked, bob) {
		t.Errorf("blocked = %v", blocked)
	}
	call(t, "user_block", map[string]any{"user": bob, "blocked": false})
	if blocked := names(call(t, "user_blocks", nil), "blocked", "user"); slices.Contains(blocked, bob) {
		t.Errorf("blocked after = %v", blocked)
	}
}

// The token's user's own settings, picture and email addresses are changed and put back.
func TestAccount(t *testing.T) {
	before := call(t, "account_settings", nil)
	suite.PutBack(t, "account_settings_edit", map[string]any{"location": before["location"], "pronouns": before["pronouns"], "hide_email": before["hide_email"]})

	for round := range 2 {
		out := call(t, "account_settings_edit", map[string]any{"location": "somewhere", "pronouns": "they/them", "hide_email": true})
		if round == 1 && len(acctest.Texts(out["changes"])) != 0 {
			t.Errorf("changed again = %v", out)
		}
	}
	if now := call(t, "account_settings", nil); now["location"] != "somewhere" || now["pronouns"] != "they/them" || !acctest.BoolOf(now["hide_email"]) {
		t.Errorf("read back = %v", now)
	}

	png := filepath.Join(t.TempDir(), "dot.png")
	if err := os.WriteFile(png, dotPNG, 0o600); err != nil {
		t.Fatal(err)
	}
	call(t, "account_avatar_set", map[string]any{"from": png})
	call(t, "account_avatar_delete", map[string]any{"confirm": true})

	email := "it-account@example.com"
	_, _ = suite.Invoke("email_delete", map[string]any{"emails": []string{email}, "confirm": true})
	call(t, "email_add", map[string]any{"emails": []string{email}})
	suite.DeleteLaterIfThere(t, "email_delete", map[string]any{"emails": []string{email}, "confirm": true}, "is not one of their addresses")
	if emails := names(call(t, "email_list", nil), "emails", "email"); !slices.Contains(emails, email) {
		t.Errorf("its addresses = %v", emails)
	}
	if out := call(t, "email_delete", map[string]any{"emails": []string{email}}); !acctest.IsBool(out["dry_run"], true) {
		t.Errorf("without confirm = %v", out)
	}
	call(t, "email_delete", map[string]any{"emails": []string{email}, "confirm": true})
	if emails := names(call(t, "email_list", nil), "emails", "email"); slices.Contains(emails, email) {
		t.Errorf("its addresses after = %v", emails)
	}
}

// SSH and GPG keys are given to users, read, proved and taken away; access tokens are listed without being shown.
func TestKeysAndTokens(t *testing.T) {
	key, err := testenv.SSHKey("it")
	if err != nil {
		t.Fatal(err)
	}
	title := named(t, "ssh")
	added := acctest.Object(t, call(t, "admin_user_key_add", map[string]any{"user": bob, "title": title, "key": key})["key"], "key")
	if keys := names(call(t, "ssh_key_list", map[string]any{"user": bob}), "keys", "title"); !slices.Contains(keys, title) {
		t.Errorf("bob's keys = %v", keys)
	}
	if one := acctest.RowsOf(call(t, "ssh_key_list", map[string]any{"user": bob, "fingerprint": added["fingerprint"]})["keys"]); len(one) != 1 {
		t.Errorf("by its fingerprint = %v", one)
	}
	call(t, "admin_user_key_delete", map[string]any{"user": bob, "id": added["id"], "confirm": true})
	if keys := names(call(t, "ssh_key_list", map[string]any{"user": bob}), "keys", "title"); slices.Contains(keys, title) {
		t.Errorf("bob's keys after = %v", keys)
	}

	// the administrator's own, taken off by the tool for one's own keys
	mine := acctest.Object(t, call(t, "admin_user_key_add", map[string]any{"user": world.User, "title": title, "key": key})["key"], "key")
	if out := call(t, "ssh_key_delete", map[string]any{"id": mine["id"]}); !acctest.IsBool(out["dry_run"], true) {
		t.Errorf("without confirm = %v", out)
	}
	call(t, "ssh_key_delete", map[string]any{"id": mine["id"], "confirm": true})
	holds(t, "gone", refused(t, "ssh_key_delete", map[string]any{"id": mine["id"], "confirm": true}), "no SSH key")

	// a GPG key, proved by signing what Forgejo gives
	email := world.User + "@example.com"
	armored, _, err := world.GPG(t.Context(), email, false)
	if err != nil {
		t.Fatal(err)
	}
	gpg := acctest.Object(t, call(t, "gpg_key_add", map[string]any{"key": armored})["gpg"], "gpg")
	suite.DeleteLaterIfThere(t, "gpg_key_delete", map[string]any{"id": gpg["id"], "confirm": true}, "no GPG key")
	if acctest.BoolOf(gpg["verified"]) {
		t.Errorf("proved before it was signed = %v", gpg)
	}
	asked := call(t, "gpg_key_verify", map[string]any{"key_id": gpg["key_id"]})
	_, text, _ := strings.Cut(acctest.Str(asked["sign"]), "'")
	text, _, _ = strings.Cut(text, "'")
	if text == "" {
		t.Fatalf("nothing to sign = %v", asked)
	}
	signature, err := world.Sign(t.Context(), email, text)
	if err != nil {
		t.Fatal(err)
	}
	proved := call(t, "gpg_key_verify", map[string]any{"key_id": gpg["key_id"], "signature": signature})
	if !acctest.BoolOf(acctest.Object(t, proved["gpg"], "gpg")["verified"]) {
		t.Errorf("proved = %v", proved)
	}
	if out := call(t, "gpg_key_verify", map[string]any{"key_id": gpg["key_id"]}); out["note"] != "nothing to do: it is proved already" {
		t.Errorf("proved twice = %v", out)
	}
	if one := acctest.Rows(t, call(t, "gpg_key_list", map[string]any{"id": gpg["id"]})["keys"], "keys"); !acctest.BoolOf(one[0]["verified"]) {
		t.Errorf("listed = %v", one)
	}
	call(t, "gpg_key_delete", map[string]any{"id": gpg["id"], "confirm": true})
	refused(t, "gpg_key_list", map[string]any{"id": gpg["id"]})

	// one whose id starts with 0 Forgejo cannot prove once it is added, so it is added again with its signature, as the answer says
	armored, _, err = world.GPG(t.Context(), email, true)
	if err != nil {
		t.Fatal(err)
	}
	first := call(t, "gpg_key_add", map[string]any{"key": armored})
	zero := acctest.Object(t, first["gpg"], "gpg")
	suite.DeleteLaterIfThere(t, "gpg_key_delete", map[string]any{"id": zero["id"], "confirm": true}, "no GPG key")
	holds(t, "added", acctest.Str(first["note"]), "starts with 0", "gpg_key_add it again")
	_, text, _ = strings.Cut(acctest.Str(first["sign"]), "'")
	text, _, _ = strings.Cut(text, "'")
	if signature, err = world.Sign(t.Context(), email, text); err != nil {
		t.Fatal(err)
	}
	holds(t, "proved after", refused(t, "gpg_key_verify", map[string]any{"key_id": zero["key_id"], "signature": signature}), "starts with 0")
	call(t, "gpg_key_delete", map[string]any{"id": zero["id"], "confirm": true})
	again := acctest.Object(t, call(t, "gpg_key_add", map[string]any{"key": armored, "signature": signature})["gpg"], "gpg")
	suite.DeleteLaterIfThere(t, "gpg_key_delete", map[string]any{"id": again["id"], "confirm": true}, "no GPG key")
	if !acctest.BoolOf(again["verified"]) || again["key_id"] != zero["key_id"] {
		t.Errorf("added again with its signature = %v", again)
	}
	call(t, "gpg_key_delete", map[string]any{"id": again["id"], "confirm": true})

	// a token is listed by its last characters, never whole
	tokens := acctest.Rows(t, call(t, "token_list", nil)["tokens"], "tokens")
	if len(tokens) == 0 || strings.Contains(flat(map[string]any{"tokens": tokens}), world.Token) {
		t.Errorf("tokens = %v", tokens)
	}
	if ends := acctest.Str(tokens[0]["ends_in"]); len(ends) != 8 {
		t.Errorf("a token's end = %q", ends)
	}
	if bobs != nil {
		if theirs := names(call(t, "token_list", map[string]any{"user": bob}), "tokens", "name"); len(theirs) == 0 {
			t.Error("bob's tokens list nothing")
		}
	}
}

// An OAuth application is made with a secret shown once, changed, and deleted.
func TestOAuthApps(t *testing.T) {
	name := named(t, "app")
	made := call(t, "oauth_app_create", map[string]any{"name": name, "redirects": []string{"https://example.com/back"}, "confidential": true})
	app := acctest.Object(t, made["app"], "app")
	suite.DeleteLaterIfThere(t, "oauth_app_delete", map[string]any{"id": app["id"], "confirm": true}, "no application")
	if acctest.Str(app["client_secret"]) == "" || acctest.Str(app["client_id"]) == "" {
		t.Errorf("made = %v", made)
	}
	listed := acctest.Rows(t, call(t, "oauth_app_list", map[string]any{"id": app["id"]})["apps"], "apps")
	if listed[0]["name"] != name || listed[0]["client_secret"] != nil {
		t.Errorf("listed, with no secret = %v", listed)
	}

	edited := call(t, "oauth_app_edit", map[string]any{"id": app["id"], "name": name + "-2", "redirects": []string{"https://example.com/again"}})
	holds(t, "a new secret", acctest.Str(edited["note"]), "new client secret")
	if got := acctest.Rows(t, call(t, "oauth_app_list", map[string]any{"id": app["id"]})["apps"], "apps"); got[0]["name"] != name+"-2" {
		t.Errorf("edited = %v", got)
	}

	call(t, "oauth_app_delete", map[string]any{"id": app["id"], "confirm": true})
	holds(t, "gone", refused(t, "oauth_app_edit", map[string]any{"id": app["id"], "name": "x"}), "no application")
}
