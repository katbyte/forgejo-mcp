package tools

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
)

const (
	sshKeyJSON   = `{"id":5,"title":"laptop","key":"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIJQllc0lXLQnqZ+EFqv9tXAHOrbj8xrzNZGo2MvPZnV6 alice@laptop","fingerprint":"SHA256:vFFUJ6HuBWJC7mA","created_at":"2026-12-01T00:00:00Z"}`
	gpgKeyJSON   = `{"id":8,"key_id":"ABCDEF0123456789","verified":false,"emails":[{"email":"alice@example.com","verified":true}],"can_sign":true,"can_certify":true,"can_encrypt_storage":true,"subkeys":[{"key_id":"1111222233334444"}],"created_at":"2026-12-01T00:00:00Z"}`
	provedGPG    = `{"id":9,"key_id":"9999888877776666","verified":true,"can_sign":true}`
	emailsJSON   = `[{"email":"alice@example.com","primary":true,"verified":true},{"email":"a@work.example","verified":false}]`
	oauthAppJSON = `{"id":5,"name":"ci","client_id":"cid","confidential_client":true,"redirect_uris":["https://ci.example.com/back"],"created":"2026-12-01T00:00:00Z"}`
	settingsJSON = `{"full_name":"Alice","language":"en-US","theme":"forgejo-auto","diff_view_style":"unified","hide_email":true,"enable_repo_unit_hints":true}`
)

func TestSSHKeys(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.AnswerList("GET /user/keys", list(sshKeyJSON), 1)
	fj.AnswerList("GET /users/bob/keys", list(sshKeyJSON), 1)
	fj.NotFound("GET /users/nobody/keys", "")
	fj.Answer("GET /user/keys/5", sshKeyJSON)
	fj.NotFound("GET /user/keys/99", "")
	fj.AnswerNothing("DELETE /user/keys/5")
	suite := session(t, fj, everything)

	rows := acctest.Rows(t, suite.Call(t, "ssh_key_list", nil)["keys"], "keys")
	if len(rows) != 1 || rows[0]["title"] != "laptop" || rows[0]["key"] != nil {
		t.Errorf("the key itself only when asked; the keys = %v", rows)
	}
	rows = acctest.Rows(t, suite.Call(t, "ssh_key_list", map[string]any{"user": "bob", "fingerprint": "SHA256:vFFUJ6HuBWJC7mA", "read_key": true})["keys"], "keys")
	if len(rows) != 1 || !strings.HasPrefix(acctest.Str(rows[0]["key"]), "ssh-ed25519 ") {
		t.Errorf("bob's, whole = %v", rows)
	}
	if q := fj.Last("GET /users/bob/keys").Query; q.Get("fingerprint") != "SHA256:vFFUJ6HuBWJC7mA" {
		t.Errorf("asked %v", q)
	}
	if got := names(t, suite.Call(t, "ssh_key_list", map[string]any{"id": 5}), "keys", "title"); len(got) != 1 {
		t.Errorf("one = %v", got)
	}
	holds(t, "id and user", suite.CallErr(t, "ssh_key_list", map[string]any{"id": 5, "user": "bob"}), "id reads a key of the token's own user only")
	holds(t, "no such key", suite.CallErr(t, "ssh_key_list", map[string]any{"id": 99}), "the token's user has no SSH key 99")
	holds(t, "no such user", suite.CallErr(t, "ssh_key_list", map[string]any{"user": "nobody"}), "there is no user nobody")

	if out := suite.Call(t, "ssh_key_delete", map[string]any{"id": 5}); changesOf(t, out) != "would delete the SSH key laptop, SHA256:vFFUJ6HuBWJC7mA" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /user/keys/5")
	if out := suite.Call(t, "ssh_key_delete", map[string]any{"id": 5, "confirm": true}); changesOf(t, out) != "deleted the SSH key laptop, SHA256:vFFUJ6HuBWJC7mA" || out["ssh"] != nil {
		t.Errorf("with confirm = %v", out)
	}
	holds(t, "no such key", suite.CallErr(t, "ssh_key_delete", map[string]any{"id": 99, "confirm": true}), "the token's user has no SSH key 99")
	holds(t, "no number", suite.CallErr(t, "ssh_key_delete", map[string]any{"id": 0, "confirm": true}), "id is required")
}

// Forgejo cannot prove a key whose id starts with 0 once it is added, so it is not asked to: the answer says to add it again with its signature.
func TestGPGKeyLeadingZero(t *testing.T) {
	t.Parallel()

	zero := strings.ReplaceAll(gpgKeyJSON, "ABCDEF0123456789", "0BCDEF0123456789")
	fj := withUser(t)
	fj.AnswerList("GET /user/gpg_keys", list(zero), 1)
	fj.Answer("GET /user/gpg_keys/8", zero)
	fj.AnswerText("GET /user/gpg_key_token", "text/plain", "a1b2c3\n")
	fj.AnswerMade("POST /user/gpg_keys", zero)
	suite := session(t, fj, everything)

	if out := suite.Call(t, "gpg_key_add", map[string]any{"key": "-----BEGIN PGP PUBLIC KEY BLOCK-----"}); out["sign"] == nil || !strings.Contains(acctest.Str(out["note"]), "gpg_key_add it again with what sign prints as signature") {
		t.Errorf("added = %v", out)
	}
	if out := suite.Call(t, "gpg_key_verify", map[string]any{"key_id": "0bcdef0123456789"}); out["sign"] == nil || !strings.HasPrefix(acctest.Str(out["note"]), "nothing was done: Forgejo cannot prove a key whose id starts with 0") {
		t.Errorf("without a signature = %v", out)
	}
	holds(t, "with a signature", suite.CallErr(t, "gpg_key_verify", map[string]any{"key_id": "0BCDEF0123456789", "signature": "-----BEGIN PGP SIGNATURE-----"}), "the GPG key 0BCDEF0123456789 was not proved: Forgejo cannot prove")
	none(t, fj, "POST /user/gpg_key_verify")
}

func TestGPGKeys(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.AnswerList("GET /user/gpg_keys", list(gpgKeyJSON, provedGPG), 2)
	fj.AnswerList("GET /users/bob/gpg_keys", list(provedGPG), 1)
	fj.Answer("GET /user/gpg_keys/8", gpgKeyJSON)
	fj.NotFound("GET /user/gpg_keys/99", "")
	fj.AnswerText("GET /user/gpg_key_token", "text/plain", "a1b2c3\n")
	fj.AnswerMade("POST /user/gpg_keys", gpgKeyJSON)
	fj.Answer("POST /user/gpg_key_verify", strings.Replace(gpgKeyJSON, `"verified":false`, `"verified":true`, 1))
	fj.AnswerNothing("DELETE /user/gpg_keys/8")
	suite := session(t, fj, everything)

	rows := acctest.Rows(t, suite.Call(t, "gpg_key_list", nil)["keys"], "keys")
	if len(rows) != 2 || strings.Join(acctest.Strs(t, rows[0]["can"], "can"), ",") != "certify,encrypt,sign" || !acctest.BoolOf(acctest.Object(t, rows[0]["emails"], "emails")["alice@example.com"]) {
		t.Errorf("the keys = %v", rows)
	}
	if got := names(t, suite.Call(t, "gpg_key_list", map[string]any{"user": "bob"}), "keys", "key_id"); strings.Join(got, ",") != "9999888877776666" {
		t.Errorf("bob's = %v", got)
	}
	suite.Call(t, "gpg_key_list", map[string]any{"id": 8})
	holds(t, "id and user", suite.CallErr(t, "gpg_key_list", map[string]any{"id": 8, "user": "bob"}), "id reads a key of the token's own user only")
	holds(t, "no such key", suite.CallErr(t, "gpg_key_list", map[string]any{"id": 99}), "the token's user has no GPG key 99")

	if out := suite.Call(t, "gpg_key_add", map[string]any{"key": "-----BEGIN PGP PUBLIC KEY BLOCK-----", "dry_run": true}); changesOf(t, out) != "would add the GPG key" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /user/gpg_keys")
	out := suite.Call(t, "gpg_key_add", map[string]any{"key": "-----BEGIN PGP PUBLIC KEY BLOCK-----"})
	if changesOf(t, out) != "added the GPG key ABCDEF0123456789" || out["sign"] != "printf %s 'a1b2c3' | gpg --armor --default-key ABCDEF0123456789 --detach-sig" {
		t.Errorf("a key not proved says how to prove it = %v", out)
	}
	if sent := body(t, fj.Last("POST /user/gpg_keys")); sent["armored_public_key"] != "-----BEGIN PGP PUBLIC KEY BLOCK-----" {
		t.Errorf("sent %v", sent)
	}
	holds(t, "no key", suite.CallErr(t, "gpg_key_add", map[string]any{"key": " "}), "key is required")

	out = suite.Call(t, "gpg_key_verify", map[string]any{"key_id": "abcdef0123456789"})
	if out["sign"] == nil || out["note"] != "nothing was done: run sign where the key is, and call again with what it prints as signature" {
		t.Errorf("without a signature = %v", out)
	}
	none(t, fj, "POST /user/gpg_key_verify")
	out = suite.Call(t, "gpg_key_verify", map[string]any{"key_id": "ABCDEF0123456789", "signature": "-----BEGIN PGP SIGNATURE-----"})
	if changesOf(t, out) != "proved the GPG key ABCDEF0123456789" || !acctest.BoolOf(acctest.Object(t, out["gpg"], "gpg")["verified"]) {
		t.Errorf("proved = %v", out)
	}
	if sent := body(t, fj.Last("POST /user/gpg_key_verify")); sent["key_id"] != "ABCDEF0123456789" || sent["armored_signature"] != "-----BEGIN PGP SIGNATURE-----" {
		t.Errorf("sent %v", sent)
	}
	if out := suite.Call(t, "gpg_key_verify", map[string]any{"key_id": "9999888877776666"}); out["note"] != "nothing to do: it is proved already" {
		t.Errorf("proved already = %v", out)
	}
	holds(t, "no such key", suite.CallErr(t, "gpg_key_verify", map[string]any{"key_id": "0000"}), "the token's user has no GPG key 0000")

	if out := suite.Call(t, "gpg_key_delete", map[string]any{"id": 8}); changesOf(t, out) != "would delete the GPG key ABCDEF0123456789" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /user/gpg_keys/8")
	if out := suite.Call(t, "gpg_key_delete", map[string]any{"id": 8, "confirm": true}); changesOf(t, out) != "deleted the GPG key ABCDEF0123456789" || out["gpg"] != nil {
		t.Errorf("with confirm = %v", out)
	}
}

func TestEmails(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.Answer("GET /user/emails", emailsJSON)
	fj.AnswerMade("POST /user/emails", `[{"email":"new@example.com","verified":false}]`)
	fj.AnswerNothing("DELETE /user/emails")
	suite := session(t, fj, everything)

	if rows := acctest.Rows(t, suite.Call(t, "email_list", nil)["emails"], "emails"); len(rows) != 2 || !acctest.BoolOf(rows[0]["primary"]) || !acctest.IsBool(rows[1]["verified"], false) {
		t.Errorf("the addresses = %v", rows)
	}

	out := suite.Call(t, "email_add", map[string]any{"emails": []string{"new@example.com", "A@WORK.example", " ", "new@example.com"}, "dry_run": true})
	if changesOf(t, out) != "would add new@example.com" || out["note"] != "already theirs: A@WORK.example" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /user/emails")
	suite.Call(t, "email_add", map[string]any{"emails": []string{"new@example.com", "a@work.example"}})
	if sent := body(t, fj.Last("POST /user/emails")); strings.Join(acctest.Strs(t, sent["emails"], "emails"), ",") != "new@example.com" {
		t.Errorf("only what is not theirs is sent; sent %v", sent)
	}
	if out := suite.Call(t, "email_add", map[string]any{"emails": []string{"a@work.example"}}); out["note"] != "already theirs: a@work.example" || len(fj.Requests("POST /user/emails")) != 1 {
		t.Errorf("all theirs already = %v", out)
	}
	holds(t, "none given", suite.CallErr(t, "email_add", map[string]any{"emails": []string{" "}}), "emails is required")

	if out := suite.Call(t, "email_delete", map[string]any{"emails": []string{"a@work.example"}}); changesOf(t, out) != "would take off a@work.example" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /user/emails")
	if out := suite.Call(t, "email_delete", map[string]any{"emails": []string{"a@work.example"}, "confirm": true}); changesOf(t, out) != "took off a@work.example" {
		t.Errorf("with confirm = %v", out)
	}
	if sent := body(t, fj.Last("DELETE /user/emails")); strings.Join(acctest.Strs(t, sent["emails"], "emails"), ",") != "a@work.example" {
		t.Errorf("sent %v", sent)
	}
	holds(t, "the main one", suite.CallErr(t, "email_delete", map[string]any{"emails": []string{"alice@example.com"}, "confirm": true}), "is the address Forgejo writes to")
	holds(t, "not theirs", suite.CallErr(t, "email_delete", map[string]any{"emails": []string{"bob@example.com"}, "confirm": true}), "bob@example.com is not one of their addresses")
}

func TestTokenList(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.AnswerList("GET /users/alice/tokens", `[{"id":3,"name":"ci","scopes":["read:repository","write:issue"],"token_last_eight":"abcd1234","repositories":[{"full_name":"acme/tools"}]}]`, 1)
	fj.AnswerList("GET /users/bob/tokens", list(), 0)
	fj.NotFound("GET /users/nobody/tokens", "")
	suite := session(t, fj, Options{})

	rows := acctest.Rows(t, suite.Call(t, "token_list", nil)["tokens"], "tokens")
	if len(rows) != 1 || rows[0]["ends_in"] != "abcd1234" || strings.Join(acctest.Strs(t, rows[0]["repos"], "repos"), ",") != "acme/tools" || len(acctest.Strs(t, rows[0]["scopes"], "scopes")) != 2 {
		t.Errorf("the token's user's own = %v", rows)
	}
	suite.Call(t, "token_list", map[string]any{"user": "bob"})
	holds(t, "no such user", suite.CallErr(t, "token_list", map[string]any{"user": "nobody"}), "there is no user nobody")
}

func TestOAuthApps(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.AnswerList("GET /user/applications/oauth2", list(oauthAppJSON), 1)
	fj.Answer("GET /user/applications/oauth2/5", oauthAppJSON)
	fj.NotFound("GET /user/applications/oauth2/99", "")
	fj.AnswerMade("POST /user/applications/oauth2", strings.Replace(oauthAppJSON, `"id":5`, `"id":5,"client_secret":"s3cret"`, 1))
	fj.Answer("PATCH /user/applications/oauth2/5", strings.Replace(oauthAppJSON, `"id":5`, `"id":5,"client_secret":"n3w"`, 1))
	fj.AnswerNothing("DELETE /user/applications/oauth2/5")
	suite := session(t, fj, everything)

	if rows := acctest.Rows(t, suite.Call(t, "oauth_app_list", nil)["apps"], "apps"); len(rows) != 1 || rows[0]["client_id"] != "cid" || rows[0]["client_secret"] != nil {
		t.Errorf("the applications = %v", rows)
	}
	suite.Call(t, "oauth_app_list", map[string]any{"id": 5})
	holds(t, "no such one", suite.CallErr(t, "oauth_app_list", map[string]any{"id": 99}), "the token's user has no application 99")

	back := []string{"https://ci.example.com/back"}
	if out := suite.Call(t, "oauth_app_create", map[string]any{"name": "ci", "redirects": back, "dry_run": true}); changesOf(t, out) != "would make the application ci" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /user/applications/oauth2")
	out := suite.Call(t, "oauth_app_create", map[string]any{"name": "ci", "redirects": back})
	if acctest.Object(t, out["app"], "app")["client_secret"] != "s3cret" || out["note"] != "keep client_secret: it cannot be read again" {
		t.Errorf("made = %v", out)
	}
	if sent := body(t, fj.Last("POST /user/applications/oauth2")); !acctest.BoolOf(sent["confidential_client"]) {
		t.Errorf("one that keeps its secret unless told; sent %v", sent)
	}
	suite.Call(t, "oauth_app_create", map[string]any{"name": "cli", "redirects": back, "confidential": false})
	if sent := body(t, fj.Last("POST /user/applications/oauth2")); !acctest.IsBool(sent["confidential_client"], false) {
		t.Errorf("sent %v", sent)
	}
	holds(t, "nowhere to go back to", suite.CallErr(t, "oauth_app_create", map[string]any{"name": "ci", "redirects": []string{" "}}), "redirects is required")

	out = suite.Call(t, "oauth_app_edit", map[string]any{"id": 5, "name": "ci2", "redirects": []string{"https://ci2.example.com/back"}, "confidential": false, "dry_run": true})
	want := `would change the name from "ci" to "ci2"; would set the return addresses to [https://ci2.example.com/back], which was [https://ci.example.com/back]; would switch off keeping its secret on a server`
	if got := strings.Join(acctest.Strs(t, out["changes"], "changes"), "; "); got != want || out["note"] != "the change would also give it a new client secret" {
		t.Errorf("a dry run = %q, %v", got, out["note"])
	}
	none(t, fj, "PATCH /user/applications/oauth2/5")
	out = suite.Call(t, "oauth_app_edit", map[string]any{"id": 5, "name": "ci2"})
	if acctest.Object(t, out["app"], "app")["client_secret"] != "n3w" || !strings.HasPrefix(acctest.Str(out["note"]), "it has a new client secret") {
		t.Errorf("changed = %v", out)
	}
	sent := body(t, fj.Last("PATCH /user/applications/oauth2/5"))
	if sent["name"] != "ci2" || !acctest.BoolOf(sent["confidential_client"]) || len(acctest.Strs(t, sent["redirect_uris"], "redirect_uris")) != 1 {
		t.Errorf("what is not changed is sent as it is; sent %v", sent)
	}
	if out := suite.Call(t, "oauth_app_edit", map[string]any{"id": 5, "name": "ci", "redirects": back}); out["note"] != "nothing to do: it is that way already" {
		t.Errorf("as it is = %v", out)
	}
	holds(t, "nothing given", suite.CallErr(t, "oauth_app_edit", map[string]any{"id": 5}), "nothing to change")
	holds(t, "an empty name", suite.CallErr(t, "oauth_app_edit", map[string]any{"id": 5, "name": " "}), "an application has to have a name")
	holds(t, "no addresses", suite.CallErr(t, "oauth_app_edit", map[string]any{"id": 5, "redirects": []string{}}), "an application needs one address or more")
	holds(t, "no such one", suite.CallErr(t, "oauth_app_edit", map[string]any{"id": 99, "name": "x"}), "the token's user has no application 99")

	if out := suite.Call(t, "oauth_app_delete", map[string]any{"id": 5}); changesOf(t, out) != "would delete the application ci" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /user/applications/oauth2/5")
	if out := suite.Call(t, "oauth_app_delete", map[string]any{"id": 5, "confirm": true}); changesOf(t, out) != "deleted the application ci" || out["app"] != nil {
		t.Errorf("with confirm = %v", out)
	}
}

func TestAccountSettings(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.Answer("GET /user/settings", settingsJSON)
	fj.Answer("PATCH /user/settings", strings.Replace(settingsJSON, `"hide_email":true`, `"hide_email":false,"pronouns":"they/them"`, 1))
	suite := session(t, fj, everything)

	if out := suite.Call(t, "account_settings", nil); out["theme"] != "forgejo-auto" || !acctest.BoolOf(out["hide_email"]) || out["pronouns"] != "" {
		t.Errorf("the settings = %v", out)
	}

	out := suite.Call(t, "account_settings_edit", map[string]any{"pronouns": "they/them", "diff_style": "Unified", "hide_email": false, "dry_run": true})
	if got := strings.Join(acctest.Strs(t, out["changes"], "changes"), "; "); got != `would set the pronouns to "they/them"; would switch off hiding their email address` {
		t.Errorf("a dry run = %q", got)
	}
	none(t, fj, "PATCH /user/settings")
	out = suite.Call(t, "account_settings_edit", map[string]any{"pronouns": "they/them", "diff_style": "Split", "hide_email": false})
	if settings := acctest.Object(t, out["settings"], "settings"); settings["pronouns"] != "they/them" || !acctest.IsBool(settings["hide_email"], false) {
		t.Errorf("read back = %v", out)
	}
	sent := body(t, fj.Last("PATCH /user/settings"))
	if len(sent) != 3 || sent["diff_view_style"] != "split" || sent["pronouns"] != "they/them" || !acctest.IsBool(sent["hide_email"], false) {
		t.Errorf("only what changes is sent; sent %v", sent)
	}

	if out := suite.Call(t, "account_settings_edit", map[string]any{"theme": "forgejo-auto", "hide_email": true}); out["note"] != "nothing to do: it is that way already" {
		t.Errorf("as it is = %v", out)
	}
	holds(t, "nothing given", suite.CallErr(t, "account_settings_edit", nil), "nothing to change")
	holds(t, "an unknown style", suite.CallErr(t, "account_settings_edit", map[string]any{"diff_style": "wide"}), `diff_style is "wide": it is unified or split`)
}

func TestAccountAvatar(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.AnswerNothing("POST /user/avatar")
	fj.AnswerNothing("DELETE /user/avatar")
	suite := session(t, fj, everything)
	file := picture(t)

	if out := suite.Call(t, "account_avatar_set", map[string]any{"from": file, "dry_run": true}); changesOf(t, out) != "would set the picture to "+file+", 33 bytes" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /user/avatar")
	suite.Call(t, "account_avatar_set", map[string]any{"from": file})
	if sent := body(t, fj.Last("POST /user/avatar")); sent["image"] != base64.StdEncoding.EncodeToString(pngHeader) {
		t.Errorf("sent %v", sent)
	}
	holds(t, "not a picture", suite.CallErr(t, "account_avatar_set", map[string]any{"from": notPicture(t)}), "no PNG, JPEG, GIF or WebP")
	holds(t, "a path from here", suite.CallErr(t, "account_avatar_set", map[string]any{"from": "logo.png"}), "by its full path")

	if out := suite.Call(t, "account_avatar_delete", nil); changesOf(t, out) != "would take the picture away" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /user/avatar")
	if out := suite.Call(t, "account_avatar_delete", map[string]any{"confirm": true}); changesOf(t, out) != "took the picture away" {
		t.Errorf("with confirm = %v", out)
	}
	if len(fj.Requests("POST /user/avatar")) != 1 || len(fj.Requests("DELETE /user/avatar")) != 1 {
		t.Errorf("the calls were %v", fj.Calls())
	}
}
