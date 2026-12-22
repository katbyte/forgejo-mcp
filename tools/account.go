package tools

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/pandorest/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// sshKeyRow is one SSH key a user signs in with.
type sshKeyRow struct {
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	Fingerprint string `json:"fingerprint"`
	Created     string `json:"created,omitempty"`
	Key         string `json:"key,omitempty"     jsonschema:"the public key, with read_key"`
}

func sshKeyRowOf(k *forgejo.PublicKey, withKey bool) sshKeyRow {
	row := sshKeyRow{ID: k.Id, Title: k.Title, Fingerprint: k.Fingerprint, Created: when(k.CreatedAt)}
	if withKey {
		row.Key = k.Key
	}

	return row
}

// gpgKeyRow is one GPG key a user signs commits with.
type gpgKeyRow struct {
	ID       int64           `json:"id"`
	KeyID    string          `json:"key_id"`
	Verified bool            `json:"verified"          jsonschema:"its owner proved they hold it, so commits it signs show as theirs"`
	Emails   map[string]bool `json:"emails,omitempty"  jsonschema:"the addresses on it, each with whether it is one of the user's checked addresses"`
	Can      []string        `json:"can,omitempty"     jsonschema:"what it is for: sign, certify, encrypt"`
	Subkeys  []string        `json:"subkeys,omitempty"`
	Created  string          `json:"created,omitempty"`
	Expires  string          `json:"expires,omitempty"`
}

func gpgKeyRowOf(k *forgejo.GPGKey) gpgKeyRow {
	row := gpgKeyRow{ID: k.Id, KeyID: k.KeyId, Verified: k.Verified, Created: when(k.CreatedAt), Expires: when(k.ExpiresAt)}
	if len(k.Emails) > 0 {
		row.Emails = map[string]bool{}
		for _, e := range k.Emails {
			row.Emails[e.Email] = e.Verified
		}
	}
	for can, does := range map[string]bool{"sign": k.CanSign, "certify": k.CanCertify, "encrypt": k.CanEncryptComms || k.CanEncryptStorage} {
		if does {
			row.Can = append(row.Can, can)
		}
	}
	slices.Sort(row.Can)
	for _, sub := range k.Subkeys {
		row.Subkeys = append(row.Subkeys, sub.KeyId)
	}

	return row
}

// tokenRow is one access token, without the token itself, which Forgejo shows only when it is made.
type tokenRow struct {
	ID     int64    `json:"id"`
	Name   string   `json:"name"`
	Scopes []string `json:"scopes"`
	EndsIn string   `json:"ends_in"         jsonschema:"its last eight characters, to tell it apart"`
	Repos  []string `json:"repos,omitempty" jsonschema:"the only repositories it reaches, when it is held to some"`
}

// oauthAppRow is one application that signs people in through Forgejo.
type oauthAppRow struct {
	ID           int64    `json:"id"`
	Name         string   `json:"name"`
	ClientID     string   `json:"client_id"`
	Secret       string   `json:"client_secret,omitempty" jsonschema:"shown only when it is made: keep it, it cannot be read again"`
	Confidential bool     `json:"confidential"            jsonschema:"it keeps its secret on a server, rather than in a program people run"`
	Redirects    []string `json:"redirects"`
	Created      string   `json:"created,omitempty"`
}

func oauthAppRowOf(a *forgejo.OAuth2Application) oauthAppRow {
	return oauthAppRow{ID: a.Id, Name: a.Name, ClientID: a.ClientId, Secret: a.ClientSecret, Confidential: a.ConfidentialClient, Redirects: append([]string{}, a.RedirectUris...), Created: when(a.Created)}
}

// accountSettings is what the token's user shows of themselves, and how Forgejo looks to them.
type accountSettings struct {
	FullName     *string `json:"full_name,omitempty"`
	Description  *string `json:"description,omitempty"`
	Website      *string `json:"website,omitempty"`
	Location     *string `json:"location,omitempty"`
	Pronouns     *string `json:"pronouns,omitempty"`
	Language     *string `json:"language,omitempty"      jsonschema:"the language Forgejo speaks to them, as en-US or de-DE"`
	Theme        *string `json:"theme,omitempty"         jsonschema:"how Forgejo looks to them, as forgejo-auto, forgejo-light or forgejo-dark"`
	DiffStyle    *string `json:"diff_style,omitempty"    jsonschema:"how changes are shown: unified, or split side by side"`
	HideEmail    *bool   `json:"hide_email,omitempty"    jsonschema:"keep their email address from others"`
	HidePronouns *bool   `json:"hide_pronouns,omitempty" jsonschema:"keep their pronouns from others"`
	HideActivity *bool   `json:"hide_activity,omitempty" jsonschema:"keep what they do from their profile page"`
	UnitHints    *bool   `json:"unit_hints,omitempty"    jsonschema:"show hints to switch on a repository's parts that are off"`
}

func accountSettingsOf(s *forgejo.UserSettings) accountSettings {
	return accountSettings{
		FullName: &s.FullName, Description: &s.Description, Website: &s.Website, Location: &s.Location, Pronouns: &s.Pronouns, Language: &s.Language, Theme: &s.Theme,
		DiffStyle: &s.DiffViewStyle, HideEmail: &s.HideEmail, HidePronouns: &s.HidePronouns, HideActivity: &s.HideActivity, UnitHints: &s.EnableRepoUnitHints,
	}
}

// zeroKeyID is what to do with a key whose id starts with 0, which Forgejo cannot prove once it is added: it drops the 0 and then cannot find the key.
const zeroKeyID = "Forgejo cannot prove a key whose id starts with 0 once it is added; run sign where the key is, then gpg_key_delete it and gpg_key_add it again with what sign prints as signature, which proves it as it is added"

// unprovable says Forgejo cannot prove a key with this id once it is added.
func unprovable(keyID string) bool { return strings.HasPrefix(keyID, "0") }

// gpgSignCommand is how a user signs the text Forgejo gives, to prove they hold a key.
func gpgSignCommand(text, keyID string) string {
	return fmt.Sprintf("printf %%s '%s' | gpg --armor --default-key %s --detach-sig", text, keyID)
}

//nolint:gocyclo,maintidx // a score of tools registered in one function, each a handler of its own: the count is theirs added up
func registerAccountTools(r *registry) {
	type sshKeysOut struct {
		Keys []sshKeyRow `json:"keys"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "ssh_key_list",
		Description: "List the SSH keys a user signs in with to push and pull. Left out, the token's own user, whose keys can also be read one by its number.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		User        string `json:"user,omitempty"        jsonschema:"the user; left out, the token's own"`
		ID          int64  `json:"id,omitempty"          jsonschema:"only this key of the token's own user, by its number"`
		Fingerprint string `json:"fingerprint,omitempty" jsonschema:"only the key with this fingerprint, as SHA256:..."`
		ReadKey     bool   `json:"read_key,omitempty"    jsonschema:"answer each public key whole"`
		pageArg
	},
	) (*mcp.CallToolResult, sshKeysOut, error) {
		user, fingerprint := strings.TrimSpace(in.User), strings.TrimSpace(in.Fingerprint)
		if in.ID != 0 {
			if user != "" {
				return nil, sshKeysOut{}, errors.New("id reads a key of the token's own user only: leave user out, or list theirs by fingerprint")
			}
			got, err := r.fj.UserCurrentGetKey(ctx, in.ID)
			switch {
			case client.IsNotFound(err):
				return nil, sshKeysOut{}, fmt.Errorf("the token's user has no SSH key %d", in.ID)
			case err != nil:
				return nil, sshKeysOut{}, fmt.Errorf("SSH key %d could not be read: %w", in.ID, refusal(err))
			}

			return nil, sshKeysOut{Keys: []sshKeyRow{sshKeyRowOf(got.Answer, in.ReadKey)}, Total: 1}, nil
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.PublicKey, int, error) {
			if user != "" {
				got, err := r.fj.UserListKeysWindow(ctx, user, offset, limit, forgejo.UserListKeysOptions{Fingerprint: fingerprint})

				return got.Items, got.Total, err
			}
			got, err := r.fj.UserCurrentListKeysWindow(ctx, offset, limit, forgejo.UserCurrentListKeysOptions{Fingerprint: fingerprint})

			return got.Items, got.Total, err
		})
		switch {
		case client.IsNotFound(err) && user != "":
			return nil, sshKeysOut{}, fmt.Errorf("there is no user %s", user)
		case err != nil:
			return nil, sshKeysOut{}, fmt.Errorf("the SSH keys could not be listed: %w", refusal(err))
		}
		out := sshKeysOut{Keys: make([]sshKeyRow, 0, len(rows)), pageOut: page}
		for i := range rows {
			out.Keys = append(out.Keys, sshKeyRowOf(&rows[i], in.ReadKey))
		}

		return nil, out, nil
	})

	type keyChangeOut struct {
		SSH     *sshKeyRow `json:"ssh,omitempty"     jsonschema:"the key as Forgejo has it now, read back"`
		GPG     *gpgKeyRow `json:"gpg,omitempty"     jsonschema:"the key as Forgejo has it now, read back"`
		Changes []string   `json:"changes"`
		DryRun  bool       `json:"dry_run,omitempty"`
		Note    string     `json:"note,omitempty"`
		Sign    string     `json:"sign,omitempty"    jsonschema:"to prove the key is theirs: run this where the key is, and give what it prints as signature to gpg_key_verify"`
	}
	add(r, deleteTool, &mcp.Tool{
		Name:        "ssh_key_delete",
		Description: "Take an SSH key off the token's user: the machine that holds it can no longer push or pull as them. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		confirmArg

		ID int64 `json:"id" jsonschema:"the key's number, as ssh_key_list gives it"`
	},
	) (*mcp.CallToolResult, keyChangeOut, error) {
		id, err := number(in.ID, "id")
		if err != nil {
			return nil, keyChangeOut{}, err
		}
		got, err := r.fj.UserCurrentGetKey(ctx, id)
		switch {
		case client.IsNotFound(err):
			return nil, keyChangeOut{}, fmt.Errorf("the token's user has no SSH key %d", id)
		case err != nil:
			return nil, keyChangeOut{}, fmt.Errorf("SSH key %d could not be read: %w", id, refusal(err))
		}
		row := sshKeyRowOf(got.Answer, false)
		out := keyChangeOut{SSH: &row, Changes: []string{}, DryRun: !in.Confirm}
		said := fmt.Sprintf("delete the SSH key %s, %s", row.Title, row.Fingerprint)
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.UserCurrentDeleteKey(ctx, id); err != nil {
			return nil, out, fmt.Errorf("the SSH key %s was not deleted: %w", row.Title, refusal(err))
		}
		out.Changes, out.SSH = append(out.Changes, past(said)), nil

		return nil, out, nil
	})

	type gpgKeysOut struct {
		Keys []gpgKeyRow `json:"keys"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "gpg_key_list",
		Description: "List the GPG keys a user signs commits with, and whether each is proved to be theirs. Left out, the token's own user, whose keys can also be read one by its number.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		User string `json:"user,omitempty" jsonschema:"the user; left out, the token's own"`
		ID   int64  `json:"id,omitempty"   jsonschema:"only this key of the token's own user, by its number"`
		pageArg
	},
	) (*mcp.CallToolResult, gpgKeysOut, error) {
		user := strings.TrimSpace(in.User)
		if in.ID != 0 {
			if user != "" {
				return nil, gpgKeysOut{}, errors.New("id reads a key of the token's own user only: leave user out")
			}
			got, err := r.fj.UserCurrentGetGPGKey(ctx, in.ID)
			switch {
			case client.IsNotFound(err):
				return nil, gpgKeysOut{}, fmt.Errorf("the token's user has no GPG key %d", in.ID)
			case err != nil:
				return nil, gpgKeysOut{}, fmt.Errorf("GPG key %d could not be read: %w", in.ID, refusal(err))
			}

			return nil, gpgKeysOut{Keys: []gpgKeyRow{gpgKeyRowOf(got.Answer)}, Total: 1}, nil
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.GPGKey, int, error) {
			if user != "" {
				got, err := r.fj.UserListGPGKeysWindow(ctx, user, offset, limit)

				return got.Items, got.Total, err
			}
			got, err := r.fj.UserCurrentListGPGKeysWindow(ctx, offset, limit)

			return got.Items, got.Total, err
		})
		switch {
		case client.IsNotFound(err) && user != "":
			return nil, gpgKeysOut{}, fmt.Errorf("there is no user %s", user)
		case err != nil:
			return nil, gpgKeysOut{}, fmt.Errorf("the GPG keys could not be listed: %w", refusal(err))
		}
		out := gpgKeysOut{Keys: make([]gpgKeyRow, 0, len(rows)), pageOut: page}
		for i := range rows {
			out.Keys = append(out.Keys, gpgKeyRowOf(&rows[i]))
		}

		return nil, out, nil
	})

	// signText is the text the token's user signs to prove they hold a GPG key.
	signText := func(ctx context.Context) (string, error) {
		got, err := r.fj.GetVerificationToken(ctx)
		if err != nil {
			return "", fmt.Errorf("the text to sign could not be read: %w", refusal(err))
		}
		body, _ := got.Reader()
		defer func() { _ = body.Close() }()
		raw, err := io.ReadAll(io.LimitReader(body, 1<<10))
		if err != nil {
			return "", fmt.Errorf("the text to sign could not be read: %w", err)
		}

		return strings.TrimSpace(string(raw)), nil
	}

	add(r, writeTool, &mcp.Tool{
		Name:        "gpg_key_add",
		Description: "Give the token's user a GPG key to sign commits with. With signature it is proved to be theirs at once; otherwise the answer says how to prove it. It is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		dryRunArg

		Key       string `json:"key"                 jsonschema:"the public key, as gpg --armor --export prints it"`
		Signature string `json:"signature,omitempty" jsonschema:"the text gpg_key_verify gives, signed with the key, to prove it is theirs"`
	},
	) (*mcp.CallToolResult, keyChangeOut, error) {
		key, err := required(in.Key, "key", "the public key, as gpg --armor --export prints it")
		if err != nil {
			return nil, keyChangeOut{}, err
		}
		out := keyChangeOut{Changes: []string{}, DryRun: in.DryRun}
		said := "add the GPG key"
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)

			return nil, out, nil
		}
		made, err := r.fj.UserCurrentPostGPGKey(ctx, forgejo.CreateGPGKeyOption{ArmoredPublicKey: key, ArmoredSignature: strings.TrimSpace(in.Signature)})
		if err != nil {
			return nil, out, fmt.Errorf("the GPG key was not added: %w", refusal(err))
		}
		out.Changes = append(out.Changes, fmt.Sprintf("%s %s", past(said), made.Answer.KeyId))
		got, err := r.fj.UserCurrentGetGPGKey(ctx, made.Answer.Id)
		if err != nil {
			return nil, out, fmt.Errorf("it was done, and could not be read back: %w", refusal(err))
		}
		row := gpgKeyRowOf(got.Answer)
		out.GPG = &row
		if !row.Verified {
			if text, err := signText(ctx); err == nil {
				out.Sign = gpgSignCommand(text, row.KeyID)
			}
			if unprovable(row.KeyID) {
				out.Note = zeroKeyID
			}
		}

		return nil, out, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "gpg_key_verify",
		Description: "Prove a GPG key of the token's user is theirs, so commits it signs show as theirs. Without signature, the answer is the command to sign with; run it where the key is, and call again with what it prints.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		KeyID     string `json:"key_id"              jsonschema:"the key, by its key id as gpg_key_list gives it"`
		Signature string `json:"signature,omitempty" jsonschema:"what the command prints"`
	},
	) (*mcp.CallToolResult, keyChangeOut, error) {
		keyID, err := required(in.KeyID, "key_id", "the key's id, as gpg_key_list gives it")
		if err != nil {
			return nil, keyChangeOut{}, err
		}
		keyID = strings.ToUpper(keyID)
		keys, err := everyRow(5000, r.fj.UserCurrentListGPGKeysEach(ctx))
		if err != nil {
			return nil, keyChangeOut{}, fmt.Errorf("the GPG keys could not be listed: %w", refusal(err))
		}
		i := slices.IndexFunc(keys, func(k forgejo.GPGKey) bool { return strings.EqualFold(k.KeyId, keyID) })
		if i < 0 {
			return nil, keyChangeOut{}, fmt.Errorf("the token's user has no GPG key %s", keyID)
		}
		row := gpgKeyRowOf(&keys[i])
		out := keyChangeOut{GPG: &row, Changes: []string{}}
		if row.Verified {
			out.Note = "nothing to do: it is proved already"

			return nil, out, nil
		}
		if strings.TrimSpace(in.Signature) == "" {
			text, gerr := signText(ctx)
			if gerr != nil {
				return nil, out, gerr
			}
			out.Sign = gpgSignCommand(text, row.KeyID)
			out.Note = "nothing was done: run sign where the key is, and call again with what it prints as signature"
			if unprovable(row.KeyID) {
				out.Note = "nothing was done: " + zeroKeyID
			}

			return nil, out, nil
		}
		if unprovable(row.KeyID) {
			return nil, out, fmt.Errorf("the GPG key %s was not proved: %s", row.KeyID, zeroKeyID)
		}
		got, err := r.fj.UserVerifyGPGKey(ctx, forgejo.VerifyGPGKeyOption{KeyId: row.KeyID, ArmoredSignature: strings.TrimSpace(in.Signature)})
		if err != nil {
			return nil, out, fmt.Errorf("the GPG key %s was not proved: %w", row.KeyID, refusal(err))
		}
		out.Changes = append(out.Changes, past("prove the GPG key "+row.KeyID))
		row = gpgKeyRowOf(got.Answer)
		out.GPG = &row

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "gpg_key_delete",
		Description: "Take a GPG key off the token's user: commits it signed no longer show as theirs. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		confirmArg

		ID int64 `json:"id" jsonschema:"the key's number, as gpg_key_list gives it"`
	},
	) (*mcp.CallToolResult, keyChangeOut, error) {
		id, err := number(in.ID, "id")
		if err != nil {
			return nil, keyChangeOut{}, err
		}
		got, err := r.fj.UserCurrentGetGPGKey(ctx, id)
		switch {
		case client.IsNotFound(err):
			return nil, keyChangeOut{}, fmt.Errorf("the token's user has no GPG key %d", id)
		case err != nil:
			return nil, keyChangeOut{}, fmt.Errorf("GPG key %d could not be read: %w", id, refusal(err))
		}
		row := gpgKeyRowOf(got.Answer)
		out := keyChangeOut{GPG: &row, Changes: []string{}, DryRun: !in.Confirm}
		said := "delete the GPG key " + row.KeyID
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.UserCurrentDeleteGPGKey(ctx, id); err != nil {
			return nil, out, fmt.Errorf("the GPG key %s was not deleted: %w", row.KeyID, refusal(err))
		}
		out.Changes, out.GPG = append(out.Changes, past(said)), nil

		return nil, out, nil
	})

	type emailRow struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary,omitempty"`
		Verified bool   `json:"verified"`
	}
	type emailsOut struct {
		Emails  []emailRow `json:"emails"`
		Changes []string   `json:"changes,omitempty"`
		DryRun  bool       `json:"dry_run,omitempty"`
		Note    string     `json:"note,omitempty"`
	}
	emails := func(ctx context.Context) ([]emailRow, error) {
		got, err := r.fj.UserListEmails(ctx)
		if err != nil {
			return nil, fmt.Errorf("the email addresses could not be listed: %w", refusal(err))
		}
		rows := make([]emailRow, 0, len(got.Answer))
		for _, e := range got.Answer {
			rows = append(rows, emailRow{Email: e.Email, Primary: e.Primary, Verified: e.Verified})
		}

		return rows, nil
	}
	addresses := func(given []string) ([]string, error) {
		var out []string
		for _, e := range given {
			if e = strings.TrimSpace(e); e != "" && !slices.Contains(out, e) {
				out = append(out, e)
			}
		}
		if len(out) == 0 {
			return nil, errors.New("emails is required: one address or more")
		}

		return out, nil
	}
	has := func(rows []emailRow, address string) *emailRow {
		for i := range rows {
			if strings.EqualFold(rows[i].Email, address) {
				return &rows[i]
			}
		}

		return nil
	}
	add(r, readTool, &mcp.Tool{
		Name:        "email_list",
		Description: "List the email addresses of the token's user: which is the one Forgejo writes to, and which are checked as theirs.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, emailsOut, error) {
		rows, err := emails(ctx)
		if err != nil {
			return nil, emailsOut{}, err
		}

		return nil, emailsOut{Emails: rows}, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "email_add",
		Description: "Give the token's user more email addresses, so commits written under them show as theirs. Forgejo may mail each one to check it first.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		dryRunArg

		Emails []string `json:"emails"`
	},
	) (*mcp.CallToolResult, emailsOut, error) {
		given, err := addresses(in.Emails)
		if err != nil {
			return nil, emailsOut{}, err
		}
		now, err := emails(ctx)
		if err != nil {
			return nil, emailsOut{}, err
		}
		out := emailsOut{Emails: now, Changes: []string{}, DryRun: in.DryRun}
		c := &changes{dryRun: in.DryRun}
		var send, there []string
		for _, e := range given {
			if has(now, e) != nil {
				there = append(there, e)
			} else {
				send = append(send, e)
				c.line("add %s", e)
			}
		}
		out.Changes = c.list()
		if len(there) > 0 {
			out.Note = "already theirs: " + strings.Join(there, ", ")
		}
		if len(send) == 0 || in.DryRun {
			return nil, out, nil
		}
		if _, err := r.fj.UserAddEmail(ctx, forgejo.CreateEmailOption{Emails: send}); err != nil {
			return nil, emailsOut{Emails: now, Changes: []string{}}, fmt.Errorf("the addresses were not added: %w", refusal(err))
		}
		if out.Emails, err = emails(ctx); err != nil {
			return nil, out, fmt.Errorf("it was done, and could not be read back: %w", err)
		}

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "email_delete",
		Description: "Take email addresses off the token's user. The one Forgejo writes to cannot go. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		confirmArg

		Emails []string `json:"emails"`
	},
	) (*mcp.CallToolResult, emailsOut, error) {
		given, err := addresses(in.Emails)
		if err != nil {
			return nil, emailsOut{}, err
		}
		now, err := emails(ctx)
		if err != nil {
			return nil, emailsOut{}, err
		}
		for _, e := range given {
			switch row := has(now, e); {
			case row == nil:
				return nil, emailsOut{Emails: now}, fmt.Errorf("%s is not one of their addresses", e)
			case row.Primary:
				return nil, emailsOut{Emails: now}, fmt.Errorf("%s is the address Forgejo writes to, which cannot be taken off; make another the main one first", e)
			}
		}
		out := emailsOut{Emails: now, Changes: []string{}, DryRun: !in.Confirm}
		said := "take off " + strings.Join(given, ", ")
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.UserDeleteEmail(ctx, forgejo.DeleteEmailOption{Emails: given}); err != nil {
			return nil, out, fmt.Errorf("the addresses were not taken off: %w", refusal(err))
		}
		out.Changes = append(out.Changes, past(said))
		if out.Emails, err = emails(ctx); err != nil {
			return nil, out, fmt.Errorf("it was done, and could not be read back: %w", err)
		}

		return nil, out, nil
	})

	type tokensOut struct {
		Tokens []tokenRow `json:"tokens"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "token_list",
		Description: "List the access tokens of the token's user, or as an administrator another user's: their names, what each may reach, and their last characters. The tokens themselves are never shown again once made.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		User string `json:"user,omitempty" jsonschema:"the user; left out, the token's own"`
		pageArg
	},
	) (*mcp.CallToolResult, tokensOut, error) {
		user := strings.TrimSpace(in.User)
		if user == "" {
			me, err := r.whoami(ctx)
			if err != nil {
				return nil, tokensOut{}, err
			}
			user = me.Login
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.AccessToken, int, error) {
			got, err := r.fj.UserGetTokensWindow(ctx, user, offset, limit)

			return got.Items, got.Total, err
		})
		switch {
		case client.IsNotFound(err):
			return nil, tokensOut{}, fmt.Errorf("there is no user %s", user)
		case err != nil:
			return nil, tokensOut{}, fmt.Errorf("the tokens of %s could not be listed: %w", user, refusal(err))
		}
		out := tokensOut{Tokens: make([]tokenRow, 0, len(rows)), pageOut: page}
		for _, t := range rows {
			row := tokenRow{ID: t.Id, Name: t.Name, Scopes: append([]string{}, t.Scopes...), EndsIn: t.TokenLastEight}
			for _, repo := range t.Repositories {
				row.Repos = append(row.Repos, repo.FullName)
			}
			out.Tokens = append(out.Tokens, row)
		}

		return nil, out, nil
	})

	type appsOut struct {
		Apps []oauthAppRow `json:"apps"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "oauth_app_list",
		Description: "List the applications of the token's user that sign people in through Forgejo; or with id, one of them.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		ID int64 `json:"id,omitempty" jsonschema:"only this application, by its number"`
		pageArg
	},
	) (*mcp.CallToolResult, appsOut, error) {
		if in.ID != 0 {
			got, err := r.fj.UserGetOAuth2Application(ctx, in.ID)
			switch {
			case client.IsNotFound(err):
				return nil, appsOut{}, fmt.Errorf("the token's user has no application %d", in.ID)
			case err != nil:
				return nil, appsOut{}, fmt.Errorf("application %d could not be read: %w", in.ID, refusal(err))
			}

			return nil, appsOut{Apps: []oauthAppRow{oauthAppRowOf(got.Answer)}, Total: 1}, nil
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.OAuth2Application, int, error) {
			got, err := r.fj.UserGetOAuth2ApplicationsWindow(ctx, offset, limit)

			return got.Items, got.Total, err
		})
		if err != nil {
			return nil, appsOut{}, fmt.Errorf("the applications could not be listed: %w", refusal(err))
		}
		out := appsOut{Apps: make([]oauthAppRow, 0, len(rows)), pageOut: page}
		for i := range rows {
			out.Apps = append(out.Apps, oauthAppRowOf(&rows[i]))
		}

		return nil, out, nil
	})

	type appChangeOut struct {
		App     *oauthAppRow `json:"app,omitempty"`
		Changes []string     `json:"changes"`
		DryRun  bool         `json:"dry_run,omitempty"`
		Note    string       `json:"note,omitempty"`
	}
	redirectsOf := func(given []string) []string {
		var out []string
		for _, u := range given {
			if u = strings.TrimSpace(u); u != "" {
				out = append(out, u)
			}
		}

		return out
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "oauth_app_create",
		Description: "Make an application that signs people in through Forgejo. The answer holds its client secret, shown this once: keep it.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		dryRunArg

		Name         string   `json:"name"`
		Redirects    []string `json:"redirects"              jsonschema:"the addresses Forgejo may send people back to once signed in"`
		Confidential *bool    `json:"confidential,omitempty" jsonschema:"it keeps its secret on a server; true unless given, false for a program people run themselves"`
	},
	) (*mcp.CallToolResult, appChangeOut, error) {
		name, err := required(in.Name, "name", "the application's name")
		if err != nil {
			return nil, appChangeOut{}, err
		}
		redirects := redirectsOf(in.Redirects)
		if len(redirects) == 0 {
			return nil, appChangeOut{}, errors.New("redirects is required: the addresses Forgejo may send people back to once signed in")
		}
		out := appChangeOut{Changes: []string{}, DryRun: in.DryRun}
		said := "make the application " + name
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)

			return nil, out, nil
		}
		got, err := r.fj.UserCreateOAuth2Application(ctx, forgejo.CreateOAuth2ApplicationOptions{Name: name, RedirectUris: redirects, ConfidentialClient: new(in.Confidential == nil || *in.Confidential)})
		if err != nil {
			return nil, out, fmt.Errorf("the application %s was not made: %w", name, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))
		row := oauthAppRowOf(got.Answer)
		out.App = &row
		out.Note = "keep client_secret: it cannot be read again"

		return nil, out, nil
	})

	add(r, writeTool, &mcp.Tool{
		Name:        "oauth_app_edit",
		Description: "Change an application that signs people in through Forgejo. Forgejo gives it a new client secret with every change, so the old one stops working: the answer holds the new one, shown this once.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		dryRunArg

		ID           int64    `json:"id"                     jsonschema:"the application, by its number"`
		Name         *string  `json:"name,omitempty"`
		Redirects    []string `json:"redirects,omitempty"    jsonschema:"in place of the addresses it has"`
		Confidential *bool    `json:"confidential,omitempty"`
	},
	) (*mcp.CallToolResult, appChangeOut, error) {
		id, err := number(in.ID, "id")
		if err != nil {
			return nil, appChangeOut{}, err
		}
		now, err := r.fj.UserGetOAuth2Application(ctx, id)
		switch {
		case client.IsNotFound(err):
			return nil, appChangeOut{}, fmt.Errorf("the token's user has no application %d", id)
		case err != nil:
			return nil, appChangeOut{}, fmt.Errorf("application %d could not be read: %w", id, refusal(err))
		}
		was := oauthAppRowOf(now.Answer)
		c := &changes{dryRun: in.DryRun}
		if in.Name != nil && strings.TrimSpace(*in.Name) == "" {
			return nil, appChangeOut{}, errors.New("name is empty: an application has to have a name")
		}
		// Forgejo replaces the whole application, so what is not given goes back as it is
		body := forgejo.CreateOAuth2ApplicationOptions{Name: was.Name, RedirectUris: was.Redirects, ConfidentialClient: new(was.Confidential)}
		if c.text("the name", was.Name, in.Name) {
			body.Name = strings.TrimSpace(*in.Name)
		}
		if in.Redirects != nil {
			want := redirectsOf(in.Redirects)
			if len(want) == 0 {
				return nil, appChangeOut{}, errors.New("redirects is empty: an application needs one address or more")
			}
			if c.listed("the return addresses", was.Redirects, want) {
				body.RedirectUris = want
			}
		}
		if c.flag("keeping its secret on a server", was.Confidential, in.Confidential) {
			body.ConfidentialClient = in.Confidential
		}
		out := appChangeOut{App: &was, Changes: c.list(), DryRun: in.DryRun}
		if !c.any() {
			if in.Name == nil && in.Redirects == nil && in.Confidential == nil {
				return nil, out, errNothingToChange
			}
			out.Note = "nothing to do: it is that way already"

			return nil, out, nil
		}
		if in.DryRun {
			out.Note = "the change would also give it a new client secret"

			return nil, out, nil
		}
		got, err := r.fj.UserUpdateOAuth2Application(ctx, id, body)
		if err != nil {
			return nil, appChangeOut{App: &was, Changes: []string{}}, fmt.Errorf("the application %s was not changed: %w", was.Name, refusal(err))
		}
		row := oauthAppRowOf(got.Answer)
		out.App = &row
		out.Note = "it has a new client secret, and the old one no longer works: keep client_secret, it cannot be read again"

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "oauth_app_delete",
		Description: "Delete an application that signs people in through Forgejo: it can sign no one in any more. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		confirmArg

		ID int64 `json:"id" jsonschema:"the application, by its number"`
	},
	) (*mcp.CallToolResult, appChangeOut, error) {
		id, err := number(in.ID, "id")
		if err != nil {
			return nil, appChangeOut{}, err
		}
		now, err := r.fj.UserGetOAuth2Application(ctx, id)
		switch {
		case client.IsNotFound(err):
			return nil, appChangeOut{}, fmt.Errorf("the token's user has no application %d", id)
		case err != nil:
			return nil, appChangeOut{}, fmt.Errorf("application %d could not be read: %w", id, refusal(err))
		}
		was := oauthAppRowOf(now.Answer)
		out := appChangeOut{App: &was, Changes: []string{}, DryRun: !in.Confirm}
		said := "delete the application " + was.Name
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.UserDeleteOAuth2Application(ctx, id); err != nil {
			return nil, out, fmt.Errorf("the application %s was not deleted: %w", was.Name, refusal(err))
		}
		out.Changes, out.App = append(out.Changes, past(said)), nil

		return nil, out, nil
	})

	add(r, readTool, &mcp.Tool{
		Name:        "account_settings",
		Description: "Read what the token's user shows of themselves and how Forgejo looks to them: names, pronouns, language, theme, and what they keep from others.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, accountSettings, error) {
		got, err := r.fj.GetUserSettings(ctx)
		if err != nil {
			return nil, accountSettings{}, fmt.Errorf("the settings could not be read: %w", refusal(err))
		}

		return nil, accountSettingsOf(got.Answer), nil
	})

	type settingsChangeOut struct {
		Settings accountSettings `json:"settings"          jsonschema:"as Forgejo has them now, read back"`
		Changes  []string        `json:"changes"`
		DryRun   bool            `json:"dry_run,omitempty"`
		Note     string          `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "account_settings_edit",
		Description: "Change what the token's user shows of themselves and how Forgejo looks to them. Only what is given changes. They are read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		accountSettings
		dryRunArg
	},
	) (*mcp.CallToolResult, settingsChangeOut, error) {
		got, err := r.fj.GetUserSettings(ctx)
		if err != nil {
			return nil, settingsChangeOut{}, fmt.Errorf("the settings could not be read: %w", refusal(err))
		}
		now := got.Answer
		if in.DiffStyle != nil {
			if style := strings.ToLower(strings.TrimSpace(*in.DiffStyle)); style != "unified" && style != "split" {
				return nil, settingsChangeOut{}, fmt.Errorf("diff_style is %q: it is unified or split", *in.DiffStyle)
			}
		}
		c := &changes{dryRun: in.DryRun}
		body := forgejo.UserSettingsOptions{}
		texts := []struct {
			what      string
			now       string
			want      *string
			into      **string
			lowercase bool
		}{
			{"the full name", now.FullName, in.FullName, &body.FullName, false},
			{"the description", now.Description, in.Description, &body.Description, false},
			{"the website", now.Website, in.Website, &body.Website, false},
			{"the location", now.Location, in.Location, &body.Location, false},
			{"the pronouns", now.Pronouns, in.Pronouns, &body.Pronouns, false},
			{"the language", now.Language, in.Language, &body.Language, false},
			{"the theme", now.Theme, in.Theme, &body.Theme, false},
			{"how changes are shown", now.DiffViewStyle, in.DiffStyle, &body.DiffViewStyle, true},
		}
		for _, t := range texts {
			want := t.want
			if want != nil && t.lowercase {
				want = new(strings.ToLower(strings.TrimSpace(*want)))
			}
			if c.text(t.what, t.now, want) {
				*t.into = new(strings.TrimSpace(*want))
			}
		}
		flags := []struct {
			what string
			now  bool
			want *bool
			into **bool
		}{
			{"hiding their email address", now.HideEmail, in.HideEmail, &body.HideEmail},
			{"hiding their pronouns", now.HidePronouns, in.HidePronouns, &body.HidePronouns},
			{"hiding what they do", now.HideActivity, in.HideActivity, &body.HideActivity},
			{"hints for a repository's parts that are off", now.EnableRepoUnitHints, in.UnitHints, &body.EnableRepoUnitHints},
		}
		for _, f := range flags {
			if c.flag(f.what, f.now, f.want) {
				*f.into = f.want
			}
		}
		out := settingsChangeOut{Settings: accountSettingsOf(now), Changes: c.list(), DryRun: in.DryRun}
		if !c.any() {
			if !givenBeyond(in.accountSettings) {
				return nil, out, errNothingToChange
			}
			out.Note = "nothing to do: it is that way already"

			return nil, out, nil
		}
		if in.DryRun {
			return nil, out, nil
		}
		back, err := r.fj.UpdateUserSettings(ctx, body)
		if err != nil {
			return nil, settingsChangeOut{Settings: accountSettingsOf(now), Changes: []string{}}, fmt.Errorf("the settings were not changed: %w", refusal(err))
		}
		out.Settings = accountSettingsOf(back.Answer)

		return nil, out, nil
	})

	type avatarOut struct {
		Changes []string `json:"changes"`
		DryRun  bool     `json:"dry_run,omitempty"`
		Note    string   `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "account_avatar_set",
		Description: "Give the token's user a picture, from a file on the machine this server runs on, in place of the one they have.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		dryRunArg

		From string `json:"from" jsonschema:"the picture to use, a file on the machine this server runs on, by its full path: PNG, JPEG, GIF or WebP"`
	},
	) (*mcp.CallToolResult, avatarOut, error) {
		image, err := readLocalFile(in.From, avatarMost)
		if err != nil {
			return nil, avatarOut{}, err
		}
		out := avatarOut{Changes: []string{}, DryRun: in.DryRun}
		said := fmt.Sprintf("set the picture to %s, %d bytes", in.From, len(image))
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)

			return nil, out, nil
		}
		if _, err := r.fj.UserUpdateAvatar(ctx, forgejo.UpdateUserAvatarOption{Image: base64.StdEncoding.EncodeToString(image)}); err != nil {
			return nil, out, fmt.Errorf("the picture was not set: %w", refusal(err))
		}
		out.Changes = append(out.Changes, past(said))

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "account_avatar_delete",
		Description: "Take the token's user's picture away; they are shown with a made-up one. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		confirmArg
	},
	) (*mcp.CallToolResult, avatarOut, error) {
		out := avatarOut{Changes: []string{}, DryRun: !in.Confirm}
		said := "take the picture away"
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		if _, err := r.fj.UserDeleteAvatar(ctx); err != nil {
			return nil, out, fmt.Errorf("the picture was not taken away: %w", refusal(err))
		}
		out.Changes = append(out.Changes, past(said))

		return nil, out, nil
	})
}
