package tools

import (
	"net/http"
	"strings"
	"testing"

	"github.com/katbyte/forgejo-mcp/sdk/forgejotest"
	"github.com/katbyte/go-kt/mcp/acctest"
)

// withSettings is a canned Forgejo 15.0.14 with its settings as a fresh one has them, with LFS off.
func withSettings(t *testing.T) *forgejotest.Server {
	t.Helper()

	fj := withUser(t)
	fj.Answer("GET /version", `{"version":"15.0.14+gitea-1.22.0"}`)
	fj.Answer("GET /settings/api", `{"max_response_items":50,"default_paging_num":30,"default_git_trees_per_page":1000,"default_max_blob_size":10485760}`)
	fj.Answer("GET /settings/repository", `{"lfs_disabled":true,"mirrors_disabled":false,"stars_disabled":false}`)
	fj.Answer("GET /settings/ui", `{"default_theme":"forgejo-auto","allowed_reactions":["+1","-1","laugh"],"custom_emojis":["git"]}`)
	fj.Answer("GET /settings/attachment", `{"enabled":true,"allowed_types":".zip,.png","max_size":2048,"max_files":5}`)

	return fj
}

func TestServerInfo(t *testing.T) {
	t.Parallel()

	fj := withSettings(t)
	fj.Answer("GET /nodeinfo", `{"version":"2.1","openRegistrations":true,"usage":{"users":{"total":12,"activeMonth":3,"activeHalfyear":7},"localPosts":40,"localComments":95}}`)
	suite := session(t, fj, Options{})

	out := suite.Call(t, "server_info", nil)
	if out["version"] != "15.0.14+gitea-1.22.0" || out["user"] != "alice" || !acctest.BoolOf(out["admin"]) || out["url"] != fj.URL {
		t.Errorf("who and what = %v", out)
	}
	if acctest.Num(t, out["max_page"], "max_page") != 50 || acctest.Num(t, out["max_blob_size"], "max_blob_size") != 10485760 || acctest.Num(t, out["attachment_max_mb"], "attachment_max_mb") != 2048 {
		t.Errorf("the limits = %v", out)
	}
	if strings.Join(acctest.Strs(t, out["disabled"], "disabled"), ",") != "lfs" || strings.Join(acctest.Strs(t, out["reactions"], "reactions"), ",") != "+1,-1,laugh" {
		t.Errorf("what is off and the reactions = %v", out)
	}
	usage := acctest.Object(t, out["usage"], "usage")
	if acctest.Num(t, usage["users"], "users") != 12 || acctest.Num(t, usage["posts"], "posts") != 40 || !acctest.BoolOf(usage["open_sign_up"]) {
		t.Errorf("the usage = %v", usage)
	}
}

// A server that does not federate has no usage to give, and says so with a 404, which leaves usage out rather than failing the call.
func TestServerInfoWithoutFederation(t *testing.T) {
	t.Parallel()

	fj := withSettings(t)
	fj.NotFound("GET /nodeinfo", "")
	out := session(t, fj, Options{}).Call(t, "server_info", nil)
	if _, has := out["usage"]; has {
		t.Errorf("usage on a server that does not federate = %v", out["usage"])
	}
}

// A token the server does not take fails the first call, with what to set.
func TestServerInfoRefusedToken(t *testing.T) {
	t.Parallel()

	fj := forgejotest.New(t)
	fj.Fail("GET /version", http.StatusUnauthorized, "token is required")
	holds(t, "a refused token", session(t, fj, Options{}).CallErr(t, "server_info", nil), "could not be asked its version", "FORGEJO_TOKEN")
}
