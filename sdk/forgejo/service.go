package forgejo

import (
	"bytes"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"

	"github.com/katbyte/go-kt/version"
	"github.com/katbyte/pandorest/client"
)

// service is what is Forgejo's own about being talked to. This file is written by hand, beside the generated ones.
var service = client.Service{
	Name:           "Forgejo",
	UserAgent:      "forgejo-mcp/" + version.Version,
	Example:        "forgejo:3000",
	RedirectAdvice: "set the server url to the address Forgejo itself answers on, with its sub-path if it is served under one",
	// the one-time code a login with two factors is sent with
	SecretHeaders: []string{"X-Forgejo-OTP", "X-Gitea-OTP"},
	// what Forgejo is sent or answers that a trace would otherwise show: a new access token comes back as sha1, a webhook's header is sent as it is,
	// and an Actions secret's value is its data. Passwords, secrets and tokens are hidden unasked
	SecretNames: []string{"sha1", "authorization_header", "data"},
	Messages:    errorMessages,
	Note:        note,
}

// Connect returns a client for a Forgejo that sends the access token it is given. A token is made in Forgejo under Settings, Applications.
func Connect(baseURL, token string, opts ...client.Option) (*Client, error) {
	return New(baseURL, strings.TrimSpace(token), opts...)
}

// WithBasicAuth returns a client that signs in with a user's name and password, which is how a first token is come by: Forgejo makes access tokens
// only for a caller that signed in that way.
func WithBasicAuth(baseURL, username, password string, opts ...client.Option) (*Client, error) {
	basic := client.AuthorizerFunc(func(req *http.Request) { req.SetBasicAuth(username, password) })
	c, err := service.New(baseURL, basic, append(opts, client.WithSecrets(password))...)
	if err != nil {
		return nil, err
	}

	return &Client{Client: c}, nil
}

// refusal is how Forgejo says a call went wrong: what in message, and why in errors when it has more to say.
type refusal struct {
	Message string   `json:"message"`
	Errors  []string `json:"errors"`
}

// errorMessages reads what Forgejo said went wrong out of a refusal's body, or nothing when the body is not one of its refusals. A not-found names the
// place in Forgejo's code it was raised in its message (GetUserByName) and the reason in errors, so a one-word message beside reasons is left out.
func errorMessages(body []byte) []string {
	var said refusal
	if err := json.Unmarshal(body, &said); err != nil {
		return nil
	}

	var out []string
	for _, reason := range said.Errors {
		if reason = strings.TrimSpace(reason); reason != "" {
			out = append(out, plainly(reason))
		}
	}
	// a user that is not there is said in the message itself, an organization in the reasons
	message := strings.TrimSpace(said.Message)
	if message != "" && (len(out) == 0 || strings.ContainsRune(message, ' ')) {
		out = append([]string{plainly(message)}, out...)
	}

	return out
}

// notThere is Forgejo's own wording for a record it looked for and did not find, with how it looked: "user redirect does not exist [name: bob]".
var notThere = regexp.MustCompile(`^([a-z ]+?) does not exist \[(?:.*, )?name: ([^,\]]*)[,\]]`)

// plainly is a reason Forgejo gives said plainly, where it is its own wording for something that is not there.
func plainly(reason string) string {
	m := notThere.FindStringSubmatch(reason)
	if len(m) < 3 || strings.TrimSpace(m[2]) == "" {
		return reason
	}
	switch thing := strings.TrimSuffix(m[1], " redirect"); thing {
	case "user":
		return "no user or organization is named " + m[2]
	default:
		return "no " + thing + " is named " + m[2]
	}
}

// missingScope is what Forgejo says to a token that it takes and that may not do what was asked.
const missingScope = "token does not have at least one of required scope"

// note says what is known of a refusal on a Forgejo: who is being turned away, and what a path it does not have looks like beside a thing that is not
// there. A 401 is the token's fault only where Forgejo says so: it answers one for an address it will not push a mirror to, too.
func note(f client.Failure) string {
	switch {
	case f.StatusCode == http.StatusUnauthorized && f.Credentialed && bytes.Contains(f.Body, []byte("token")):
		return "the access token was refused: it is wrong, or was deleted"
	case f.StatusCode == http.StatusUnauthorized && !f.Credentialed:
		return "this needs an access token: make one in Forgejo under Settings, Applications"
	case f.StatusCode == http.StatusForbidden && bytes.Contains(f.Body, []byte(missingScope)):
		return "the access token does not have the scope this needs: make one that has it, under Settings, Applications"
	case f.StatusCode == http.StatusForbidden:
		return "the account the access token belongs to may not do this"
	case f.StatusCode == http.StatusNotFound && !looksLikeJSON(f.Body):
		return "this server does not answer this call: it may be an older Forgejo than this client was written against, or the server url may not be a Forgejo"
	default:
		return ""
	}
}

// looksLikeJSON reports whether a body starts as a JSON object or list does, which is how Forgejo's own refusals are told from a path it does not
// answer: its API says "not found" in JSON, and a path it has no route for in text.
func looksLikeJSON(body []byte) bool {
	trimmed := bytes.TrimSpace(body)

	return len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[')
}
