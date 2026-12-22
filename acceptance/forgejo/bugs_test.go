//go:build acceptance

package forgejo_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/pandorest/client"
)

// Forgejo's own faults that the tools step around, each shown as it is, so a release that fixes one fails here and the step can go.

// A GPG key whose id starts with 0 is not proved once it is added: Forgejo drops the 0 from the id it is sent, then cannot find the key, and answers
// 500. Added with its signature, it is proved as it is added, which is what gpg_key_verify says to do instead.
func TestBugGPGKeyLeadingZero(t *testing.T) {
	c := fj(t)
	ctx := context.WithoutCancel(t.Context())
	email := world.User + "@example.com"
	armored, id, err := world.GPG(t.Context(), email, true)
	if err != nil {
		t.Fatal(err)
	}
	signed := func() string {
		token, terr := c.GetVerificationToken(t.Context())
		if terr != nil {
			t.Fatal(terr)
		}
		text, terr := token.Bytes(1 << 10)
		if terr != nil {
			t.Fatal(terr)
		}
		signature, terr := world.Sign(t.Context(), email, strings.TrimSpace(string(text)))
		if terr != nil {
			t.Fatal(terr)
		}

		return signature
	}

	added, err := c.UserCurrentPostGPGKey(t.Context(), forgejo.CreateGPGKeyOption{ArmoredPublicKey: armored})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = c.UserCurrentDeleteGPGKey(ctx, added.Answer.Id) })
	if added.Answer.KeyId != id {
		t.Fatalf("Forgejo holds the key as %s, not %s", added.Answer.KeyId, id)
	}
	_, err = c.UserVerifyGPGKey(t.Context(), forgejo.VerifyGPGKeyOption{KeyId: id, ArmoredSignature: signed()})
	if client.StatusCode(err) != 500 || !slices.Contains(client.Messages(err), "public gpg key does not exist [id: 0]") {
		t.Errorf("proving %s once it is added: %v; if Forgejo now proves it, gpg_key_verify can stop refusing it", id, err)
	}

	if _, err := c.UserCurrentDeleteGPGKey(t.Context(), added.Answer.Id); err != nil {
		t.Fatal(err)
	}
	again, err := c.UserCurrentPostGPGKey(t.Context(), forgejo.CreateGPGKeyOption{ArmoredPublicKey: armored, ArmoredSignature: signed()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = c.UserCurrentDeleteGPGKey(ctx, again.Answer.Id) })
	if !again.Answer.Verified {
		t.Errorf("added with its signature, %s is not proved", id)
	}
}
