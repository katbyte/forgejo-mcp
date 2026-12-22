package tools

import (
	"strings"
	"testing"

	"github.com/katbyte/forgejo-mcp/sdk/forgejotest"
	"github.com/katbyte/go-kt/mcp/acctest"
)

const (
	carolJSON = `{"id":9,"login":"carol","email":"carol@example.com","active":true,"created":"2026-12-01T00:00:00Z","visibility":"public"}`
	daveJSON  = `{"id":10,"login":"dave","email":"dave@example.com","active":true,"created":"2026-12-01T00:00:00Z","visibility":"public"}`
	bobsEmail = `[{"email":"bob@example.com","username":"bob","primary":true,"verified":true},{"email":"b@work.example","username":"bob"}]`
)

func TestAdminUserList(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.AnswerList("GET /admin/users", list(aliceJSON, strings.Replace(bobJSON, `"active":true`, `"active":true,"prohibit_login":true,"login_name":"bob.b","source_id":2`, 1)), 2)
	suite := session(t, fj, Options{})

	rows := acctest.Rows(t, suite.Call(t, "admin_user_list", map[string]any{"login_name": "bob.b", "source": 2, "sort": "newest"})["users"], "users")
	if len(rows) != 2 || rows[0]["email"] != "alice@example.com" || !acctest.BoolOf(rows[1]["sign_in_blocked"]) || rows[1]["login_name"] != "bob.b" || acctest.Num(t, rows[1]["source"], "source") != 2 {
		t.Errorf("the users = %v", rows)
	}
	if q := fj.Last("GET /admin/users").Query; q.Get("login_name") != "bob.b" || q.Get("source_id") != "2" || q.Get("sort") != "newest" {
		t.Errorf("asked %v", q)
	}
}

func TestAdminUserCreate(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.Answer("GET /users/bob", bobJSON)
	fj.NotFound("GET /users/carol", "")
	fj.NotFound("GET /users/dave", "")
	fj.AnswerMade("POST /admin/users", carolJSON)
	fj.Answer("PATCH /admin/users/carol", carolJSON)
	fj.Then("POST /admin/users", func(forgejotest.Request) { fj.Answer("GET /users/carol", carolJSON) })
	suite := session(t, fj, everything)

	out := suite.Call(t, "admin_user_create", map[string]any{"name": "carol", "email": "carol@example.com", "dry_run": true})
	if changesOf(t, out) != "would make the user carol, carol@example.com" || out["note"] != "a password would be made for them" || out["password"] != nil {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /admin/users")

	out = suite.Call(t, "admin_user_create", map[string]any{"name": "carol", "email": "carol@example.com", "visibility": "Limited", "pronouns": "she/her"})
	if changesOf(t, out) != "made the user carol, carol@example.com" || !strings.Contains(acctest.Str(out["password"]), "-") || acctest.Object(t, out["user"], "user")["login"] != "carol" {
		t.Errorf("made, with a password made for them, and read back = %v", out)
	}
	sent := body(t, fj.Last("POST /admin/users"))
	if sent["username"] != "carol" || sent["password"] != out["password"] || !acctest.BoolOf(sent["must_change_password"]) || !acctest.IsBool(sent["send_notify"], false) || sent["visibility"] != "limited" {
		t.Errorf("sent %v", sent)
	}
	if sent := body(t, fj.Last("PATCH /admin/users/carol")); sent["pronouns"] != "she/her" || len(sent) != 1 {
		t.Errorf("what making does not take is set after; sent %v", sent)
	}

	out = suite.Call(t, "admin_user_create", map[string]any{"name": "dave", "email": "dave@example.com", "password": "a long one", "must_change": false, "notify": true})
	if out["password"] != nil || len(fj.Requests("PATCH /admin/users/carol")) != 1 {
		t.Errorf("a password given is not shown back, and nothing more is set; %v", out)
	}
	if sent := body(t, fj.Last("POST /admin/users")); sent["password"] != "a long one" || !acctest.IsBool(sent["must_change_password"], false) || !acctest.BoolOf(sent["send_notify"]) {
		t.Errorf("sent %v", sent)
	}
	suite.Call(t, "admin_user_create", map[string]any{"name": "dave", "email": "dave@example.com", "source": 2, "login_name": "dave.d"})
	if sent := body(t, fj.Last("POST /admin/users")); sent["password"] != nil || sent["login_name"] != "dave.d" || acctest.Num(t, sent["source_id"], "source_id") != 2 {
		t.Errorf("one signed in elsewhere needs no password; sent %v", sent)
	}

	holds(t, "a name taken", suite.CallErr(t, "admin_user_create", map[string]any{"name": "bob", "email": "b@example.com"}), "the name bob is taken by a user or an organization")
	holds(t, "no address", suite.CallErr(t, "admin_user_create", map[string]any{"name": "dave"}), "email is required")
	holds(t, "an unknown visibility", suite.CallErr(t, "admin_user_create", map[string]any{"name": "dave", "email": "d@example.com", "visibility": "secret"}), `visibility is "secret"`)
}

func TestAdminUserEdit(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.Answer("GET /users/bob", bobJSON)
	fj.Answer("GET /users/rob", strings.Replace(bobJSON, `"login":"bob"`, `"login":"rob"`, 1))
	fj.Answer("GET /admin/users/bob/quota", `{"groups":[{"name":"small"}]}`)
	fj.Answer("PATCH /admin/users/bob", bobJSON)
	fj.AnswerNothing("POST /admin/users/bob/quota/groups")
	fj.AnswerNothing("POST /admin/users/bob/rename")
	suite := session(t, fj, everything)

	all := map[string]any{"user": "bob", "full_name": "Robert", "visibility": "limited", "admin": true, "sign_in_blocked": true, "make_orgs": false, "max_repos": 5, "password": "a new one", "quota_groups": []string{"big"}, "new_name": "rob"}
	all["dry_run"] = true
	want := []string{
		`would change the full name from "Bob" to "Robert"`, `would change who may see them from "public" to "limited"`, "would switch on being an administrator", "would switch on blocking them from signing in",
		"would stop them making organizations", "would set the most repositories they may own to 5", "would set a new password", "would put them in the quota groups big, in place of small", "would rename them from bob to rob",
	}
	if got := acctest.Strs(t, suite.Call(t, "admin_user_edit", all)["changes"], "changes"); strings.Join(got, "; ") != strings.Join(want, "; ") {
		t.Errorf("a dry run =\n%s", strings.Join(got, "\n"))
	}
	none(t, fj, "PATCH /admin/users/bob", "POST /admin/users/bob/quota/groups", "POST /admin/users/bob/rename")

	delete(all, "dry_run")
	out := suite.Call(t, "admin_user_edit", all)
	if acctest.Object(t, out["user"], "user")["login"] != "rob" || acctest.Strs(t, out["changes"], "changes")[8] != "renamed them from bob to rob" {
		t.Errorf("read back by the new name = %v", out)
	}
	sent := body(t, fj.Last("PATCH /admin/users/bob"))
	if sent["full_name"] != "Robert" || !acctest.BoolOf(sent["admin"]) || !acctest.BoolOf(sent["prohibit_login"]) || !acctest.IsBool(sent["allow_create_organization"], false) || acctest.Num(t, sent["max_repo_creation"], "max_repo_creation") != 5 || sent["password"] != "a new one" || sent["email"] != nil {
		t.Errorf("sent %v", sent)
	}
	if sent := body(t, fj.Last("POST /admin/users/bob/quota/groups")); strings.Join(acctest.Strs(t, sent["groups"], "groups"), ",") != "big" {
		t.Errorf("the quota groups sent %v", sent)
	}
	if sent := body(t, fj.Last("POST /admin/users/bob/rename")); sent["new_username"] != "rob" {
		t.Errorf("the rename sent %v", sent)
	}

	out = suite.Call(t, "admin_user_edit", map[string]any{"user": "bob", "quota_groups": []string{}})
	if changesOf(t, out) != "took them out of the quota groups small" || len(fj.Requests("PATCH /admin/users/bob")) != 1 {
		t.Errorf("only the quota groups change, so nothing else is sent = %v", out)
	}
	if sent := body(t, fj.Last("POST /admin/users/bob/quota/groups")); len(acctest.Strs(t, sent["groups"], "groups")) != 0 {
		t.Errorf("an empty list is sent as one; sent %v", sent)
	}

	if out := suite.Call(t, "admin_user_edit", map[string]any{"user": "bob", "full_name": "Bob", "active": true, "quota_groups": []string{"small"}, "new_name": "bob"}); out["note"] != "nothing to do: it is that way already" {
		t.Errorf("as it is = %v", out)
	}
	holds(t, "nothing given", suite.CallErr(t, "admin_user_edit", map[string]any{"user": "bob"}), "nothing to change")
	holds(t, "an empty name", suite.CallErr(t, "admin_user_edit", map[string]any{"user": "bob", "new_name": " "}), "a user has to have a name")
	holds(t, "an empty password", suite.CallErr(t, "admin_user_edit", map[string]any{"user": "bob", "password": ""}), "give the new password")
}

func TestAdminUserDelete(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	for login, u := range map[string]string{"bob": bobJSON, "carol": carolJSON, "dave": daveJSON} {
		fj.Answer("GET /users/"+login, u)
	}
	fj.AnswerList("GET /users/bob/repos", list(repoJSON("bob/site", 8, `"owner":{"id":2,"login":"bob"}`), repoJSON("acme/tools", 7)), 2)
	fj.AnswerList("GET /users/bob/orgs", list(acmeJSON), 1)
	fj.AnswerList("GET /users/carol/repos", list(), 0)
	fj.AnswerList("GET /users/carol/orgs", list(acmeJSON), 1)
	fj.AnswerList("GET /users/dave/repos", list(), 0)
	fj.AnswerList("GET /users/dave/orgs", list(), 0)
	fj.AnswerNothing("DELETE /admin/users/bob")
	fj.AnswerNothing("DELETE /admin/users/dave")
	suite := session(t, fj, everything)

	holds(t, "one with repositories", suite.CallErr(t, "admin_user_delete", map[string]any{"user": "bob", "confirm": true}), "bob owns 1 repository, so Forgejo would refuse")
	holds(t, "one in an organization", suite.CallErr(t, "admin_user_delete", map[string]any{"user": "carol", "confirm": true}), "carol is in acme, so Forgejo would refuse")

	if out := suite.Call(t, "admin_user_delete", map[string]any{"user": "bob", "purge": true}); changesOf(t, out) != "would delete the user bob, with 1 repository, taking them out of acme" {
		t.Errorf("only what they own goes; without confirm = %v", out)
	}
	none(t, fj, "DELETE /admin/users/bob")
	suite.Call(t, "admin_user_delete", map[string]any{"user": "bob", "purge": true, "confirm": true})
	if q := fj.Last("DELETE /admin/users/bob").Query; q.Get("purge") != "true" {
		t.Errorf("asked %v", q)
	}
	if out := suite.Call(t, "admin_user_delete", map[string]any{"user": "dave", "confirm": true}); changesOf(t, out) != "deleted the user dave" || out["user"] != nil {
		t.Errorf("with confirm = %v", out)
	}
}

func TestAdminUserKeys(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.Answer("GET /users/bob", bobJSON)
	fj.AnswerList("GET /users/bob/keys", list(sshKeyJSON), 1)
	fj.AnswerMade("POST /admin/users/bob/keys", sshKeyJSON)
	fj.AnswerNothing("DELETE /admin/users/bob/keys/5")
	suite := session(t, fj, everything)
	key := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIJQllc0lXLQnqZ+EFqv9tXAHOrbj8xrzNZGo2MvPZnV6 bob@laptop"

	if out := suite.Call(t, "admin_user_key_add", map[string]any{"user": "bob", "title": "laptop", "key": key, "dry_run": true}); changesOf(t, out) != "would give bob the SSH key laptop" {
		t.Errorf("a dry run = %v", out)
	}
	none(t, fj, "POST /admin/users/bob/keys")
	out := suite.Call(t, "admin_user_key_add", map[string]any{"user": "bob", "title": "laptop", "key": key})
	if changesOf(t, out) != "gave bob the SSH key laptop" || acctest.Object(t, out["key"], "key")["fingerprint"] != "SHA256:vFFUJ6HuBWJC7mA" {
		t.Errorf("read back = %v", out)
	}
	if sent := body(t, fj.Last("POST /admin/users/bob/keys")); sent["title"] != "laptop" || sent["key"] != key {
		t.Errorf("sent %v", sent)
	}
	holds(t, "no title", suite.CallErr(t, "admin_user_key_add", map[string]any{"user": "bob", "title": " ", "key": key}), "title is required")

	if out := suite.Call(t, "admin_user_key_delete", map[string]any{"user": "bob", "id": 5}); changesOf(t, out) != "would take the SSH key laptop, SHA256:vFFUJ6HuBWJC7mA, off bob" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /admin/users/bob/keys/5")
	if out := suite.Call(t, "admin_user_key_delete", map[string]any{"user": "bob", "id": 5, "confirm": true}); changesOf(t, out) != "took the SSH key laptop, SHA256:vFFUJ6HuBWJC7mA, off bob" || out["key"] != nil {
		t.Errorf("with confirm = %v", out)
	}
	holds(t, "no such key", suite.CallErr(t, "admin_user_key_delete", map[string]any{"user": "bob", "id": 99, "confirm": true}), "bob has no SSH key 99")
}

func TestAdminEmails(t *testing.T) {
	t.Parallel()

	fj := withUser(t)
	fj.AnswerList("GET /admin/emails", bobsEmail, 2)
	fj.AnswerList("GET /admin/emails/search", list(`{"email":"b@work.example","username":"bob"}`), 1)
	fj.Answer("GET /admin/users/bob/emails", strings.ReplaceAll(bobsEmail, `"username":"bob",`, ""))
	fj.NotFound("GET /admin/users/nobody/emails", "")
	fj.AnswerNothing("DELETE /admin/users/bob/emails")
	suite := session(t, fj, everything)

	if rows := acctest.Rows(t, suite.Call(t, "admin_emails", nil)["emails"], "emails"); len(rows) != 2 || rows[0]["user"] != "bob" || !acctest.BoolOf(rows[0]["primary"]) {
		t.Errorf("every address = %v", rows)
	}
	suite.Call(t, "admin_emails", map[string]any{"query": "work"})
	if q := fj.Last("GET /admin/emails/search").Query; q.Get("q") != "work" {
		t.Errorf("asked %v", q)
	}
	if rows := acctest.Rows(t, suite.Call(t, "admin_emails", map[string]any{"user": "bob"})["emails"], "emails"); len(rows) != 2 || rows[1]["user"] != "bob" {
		t.Errorf("one user's carry their name = %v", rows)
	}
	holds(t, "user and query", suite.CallErr(t, "admin_emails", map[string]any{"user": "bob", "query": "work"}), "give user or query, not both")
	holds(t, "no such user", suite.CallErr(t, "admin_emails", map[string]any{"user": "nobody"}), "there is no user nobody")

	if out := suite.Call(t, "admin_email_delete", map[string]any{"user": "bob", "emails": []string{"B@work.example"}}); changesOf(t, out) != "would take B@work.example off bob" {
		t.Errorf("without confirm = %v", out)
	}
	none(t, fj, "DELETE /admin/users/bob/emails")
	if out := suite.Call(t, "admin_email_delete", map[string]any{"user": "bob", "emails": []string{"b@work.example"}, "confirm": true}); changesOf(t, out) != "took b@work.example off bob" {
		t.Errorf("with confirm = %v", out)
	}
	if sent := body(t, fj.Last("DELETE /admin/users/bob/emails")); strings.Join(acctest.Strs(t, sent["emails"], "emails"), ",") != "b@work.example" {
		t.Errorf("sent %v", sent)
	}
	holds(t, "the main one", suite.CallErr(t, "admin_email_delete", map[string]any{"user": "bob", "emails": []string{"bob@example.com"}, "confirm": true}), "admin_user_edit with email gives them another first")
	holds(t, "not theirs", suite.CallErr(t, "admin_email_delete", map[string]any{"user": "bob", "emails": []string{"x@example.com"}, "confirm": true}), "x@example.com is not one of the addresses of bob")
	holds(t, "none given", suite.CallErr(t, "admin_email_delete", map[string]any{"user": "bob", "emails": []string{" "}}), "emails is required")
}
