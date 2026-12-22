// Package forgejotest is a canned Forgejo for tests: it answers the API calls a test tells it to and records what it was asked. Every request it gets is
// also held against the definitions sdk/forgejo is generated from - the call must be one the API has, and every query parameter sent must be one that
// call takes - so a test that only meant to check an answer also proves the request was one the real server takes.
//
// The live suites are what prove the canned answers match a real server.
package forgejotest

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/forgejo-mcp/sdk/pandorest/workarounds"
	"github.com/katbyte/pandorest/config"
	"github.com/katbyte/pandorest/definitions"
)

// Token is the access token the canned server expects, in the shape Forgejo mints them: forty hexadecimal digits.
const Token = "0123456789abcdef0123456789abcdef01234567"

// contentJSON is what the API's own answers are sent as.
const contentJSON = "application/json"

// prefix is where Forgejo's API sits under its address.
const prefix = "/api/v1"

// Request is one call the canned server was sent.
type Request struct {
	Method string
	// Path is the call's path as sent, without /api/v1: /repos/kt/notes/issues
	Path  string
	Query url.Values
	// Body is what was sent with it, as it came
	Body string
	// ContentType is what the body was sent as
	ContentType string
}

// Server is a canned Forgejo.
type Server struct {
	// URL is the address to give a client
	URL string

	tb   testing.TB
	defs *definitions.Service

	mu      sync.Mutex
	answers map[string]answer
	then    map[string]func(Request)
	seen    []Request
}

// answer is what a call is answered with.
type answer struct {
	status      int
	contentType string
	body        string
	// total is sent as X-Total-Count, as Forgejo sends the size of a whole list beside one page of it; negative sends none
	total int
}

// loaded reads the definitions once for every canned server in a test binary.
var loaded = sync.OnceValues(func() (*definitions.Service, error) {
	_, here, _, ok := runtime.Caller(0)
	if !ok {
		return nil, errors.New("where this package is on disk could not be told")
	}

	svc, _ := config.Find(workarounds.Services, workarounds.Service)
	svc, err := svc.In(filepath.Join(filepath.Dir(here), "..", "..")).Resolve()
	if err != nil {
		return nil, err
	}

	return definitions.Load(svc.Path(svc.Definitions))
})

// New starts a canned Forgejo, closed when the test ends. It answers nothing until told to (Answer, Fail): a call with no answer fails the test.
func New(tb testing.TB) *Server {
	tb.Helper()

	defs, err := loaded()
	if err != nil {
		tb.Fatalf("reading the API definitions: %v", err)
	}
	s := &Server{tb: tb, defs: defs, answers: map[string]answer{}}
	srv := httptest.NewServer(http.HandlerFunc(s.serve))
	tb.Cleanup(srv.Close)
	s.URL = srv.URL

	return s
}

// Client is a client for the canned server, with its token.
func (s *Server) Client() *forgejo.Client {
	s.tb.Helper()

	c, err := forgejo.Connect(s.URL, Token)
	if err != nil {
		s.tb.Fatal(err)
	}

	return c
}

// Answer makes a call - a method and a path without /api/v1, "GET /repos/{owner}/{repo}" as sent, "GET /repos/kt/notes" - answer 200 with the JSON
// given.
func (s *Server) Answer(call, body string) {
	s.set(call, answer{status: http.StatusOK, contentType: contentJSON, body: body, total: -1})
}

// AnswerMade is Answer for a call that answers 201, as the ones that make something do.
func (s *Server) AnswerMade(call, body string) {
	s.set(call, answer{status: http.StatusCreated, contentType: contentJSON, body: body, total: -1})
}

// AnswerAccepted is Answer for a call that answers 202, as Forgejo answers what it goes on doing after it answers: a fork, a transfer.
func (s *Server) AnswerAccepted(call, body string) {
	s.set(call, answer{status: http.StatusAccepted, contentType: contentJSON, body: body, total: -1})
}

// AnswerStatus is Answer with a status of its own, for a success Forgejo answers otherwise: marking notifications read answers 205, with them.
func (s *Server) AnswerStatus(call string, status int, body string) {
	s.set(call, answer{status: status, contentType: contentJSON, body: body, total: -1})
}

// AnswerNothing makes a call answer 204 with no body, as Forgejo answers a change that has nothing to say and a question whose answer is yes.
func (s *Server) AnswerNothing(call string) {
	s.set(call, answer{status: http.StatusNoContent, total: -1})
}

// AnswerList is Answer for a list: the JSON is the page, and total the size of the whole list, sent as X-Total-Count.
func (s *Server) AnswerList(call, body string, total int) {
	s.set(call, answer{status: http.StatusOK, contentType: contentJSON, body: body, total: total})
}

// AnswerListWhen is AnswerList for a call sent a query parameter with a value: page 2 of a list, where page 1 is another answer.
func (s *Server) AnswerListWhen(call, param, value, body string, total int) {
	s.set(call+"\x00"+param+"="+value, answer{status: http.StatusOK, contentType: contentJSON, body: body, total: total})
}

// AnswerWhen is Answer for a call sent a query parameter with a value. A call that matches no such answer falls back to the call's own.
func (s *Server) AnswerWhen(call, param, value, body string) {
	s.set(call+"\x00"+param+"="+value, answer{status: http.StatusOK, contentType: contentJSON, body: body, total: -1})
}

// AnswerText makes a call answer 200 with something that is not JSON: a diff, a file.
func (s *Server) AnswerText(call, contentType, body string) {
	s.set(call, answer{status: http.StatusOK, contentType: contentType, body: body, total: -1})
}

// Fail makes a call answer as Forgejo does when it refuses one: the status, and its reason as {"message": ...}.
func (s *Server) Fail(call string, status int, message string) {
	s.set(call, answer{status: status, contentType: contentJSON, body: refusal(message), total: -1})
}

// FailWhen is Fail for a call sent a query parameter with a value.
func (s *Server) FailWhen(call, param, value string, status int, message string) {
	s.set(call+"\x00"+param+"="+value, answer{status: status, contentType: contentJSON, body: refusal(message), total: -1})
}

// NotFound makes a call answer as Forgejo does for a thing that is not there: a 404 naming where in its code it looked, and why in errors.
func (s *Server) NotFound(call, why string) {
	s.set(call, answer{status: http.StatusNotFound, contentType: contentJSON, body: fmt.Sprintf(`{"message":"GetByName","url":"http://forgejo/api/swagger","errors":[%q]}`, why), total: -1})
}

// Unauthorized makes every call answer as Forgejo does to a token it does not take, whatever was set for it.
func (s *Server) Unauthorized() {
	s.set("*", answer{status: http.StatusUnauthorized, contentType: contentJSON, body: refusal("access token does not exist"), total: -1})
}

// refusal is a body of Forgejo's for a call it refused.
func refusal(message string) string {
	return fmt.Sprintf(`{"message":%q,"url":"http://forgejo/api/swagger"}`, message)
}

func (s *Server) set(key string, a answer) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.answers[key] = a
}

// Then has the canned server do something when a call is made, before it answers: change what another call answers from then on, which is how a write
// comes to be read back. A nil do is nothing more to be done.
func (s *Server) Then(call string, do func(Request)) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.then == nil {
		s.then = map[string]func(Request){}
	}
	s.then[call] = do
}

// Requests are the calls made of one kind, in order.
func (s *Server) Requests(call string) []Request {
	s.mu.Lock()
	defer s.mu.Unlock()

	var out []Request
	for _, r := range s.seen {
		if r.Method+" "+r.Path == call {
			out = append(out, r)
		}
	}

	return out
}

// Last is the most recent call made of one kind; it fails the test when there was none.
func (s *Server) Last(call string) Request {
	s.tb.Helper()

	made := s.Requests(call)
	if len(made) == 0 {
		s.tb.Fatalf("%s was never called", call)
	}

	return made[len(made)-1]
}

// Calls is every call made, in order, as "METHOD /path".
func (s *Server) Calls() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := make([]string, 0, len(s.seen))
	for _, r := range s.seen {
		out = append(out, r.Method+" "+r.Path)
	}

	return out
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		s.tb.Errorf("%s %s: its body could not be read: %v", r.Method, r.URL.Path, err)
	}
	path, inAPI := strings.CutPrefix(r.URL.Path, prefix)
	if !inAPI {
		s.tb.Errorf("%s %s: the client called outside %s", r.Method, r.URL.Path, prefix)
	}
	req := Request{Method: r.Method, Path: path, Query: r.URL.Query(), Body: string(body), ContentType: r.Header.Get("Content-Type")}
	call := req.Method + " " + req.Path
	s.check(r, req)

	s.mu.Lock()
	do := s.then[call]
	s.mu.Unlock()
	if do != nil {
		do(req)
	}

	s.mu.Lock()
	s.seen = append(s.seen, req)
	a, answered := s.answers[call]
	specific := false
	// an answer for what this call was sent comes before the call's own; when two parameters each have one, the first by name does, so a test gets
	// the same answer every run
	names := make([]string, 0, len(req.Query))
	for param := range req.Query {
		names = append(names, param)
	}
	slices.Sort(names)
	for _, param := range slices.Backward(names) {
		for _, value := range req.Query[param] {
			if given, ok := s.answers[call+"\x00"+param+"="+value]; ok {
				a, answered, specific = given, true, true
			}
		}
	}
	if everything, ok := s.answers["*"]; ok {
		a, answered, specific = everything, true, true
	}
	s.mu.Unlock()

	// a list's canned answer is its first page: a later one the test gave no answer of its own is past the end, which Forgejo answers empty
	if !specific && a.status == http.StatusOK && laterPage(req.Query) {
		a.body = emptied(a.body)
	}

	if !answered {
		s.tb.Errorf("the client called %s, which this test gave the canned server no answer for", call)
		http.NotFound(w, r)

		return
	}
	if a.contentType != "" {
		w.Header().Set("Content-Type", a.contentType)
	}
	if a.total >= 0 {
		w.Header().Set("X-Total-Count", strconv.Itoa(a.total))
	}
	w.WriteHeader(a.status)
	_, _ = w.Write([]byte(a.body))
}

// check holds a request against the API's definitions and the rules a client keeps.
func (s *Server) check(r *http.Request, req Request) {
	call := req.Method + " " + req.Path

	if got := r.Header.Get("Authorization"); got != "Bearer "+Token {
		s.tb.Errorf("%s: the token is sent as a bearer header, and Authorization was %q", call, got)
	}
	if strings.Contains(r.URL.RawQuery, Token) {
		s.tb.Errorf("%s: the token was sent in the address, which puts it in logs", call)
	}

	// matched as sent, so a parameter holding a slash, which the client sends as %2F, is one segment as Forgejo reads it
	escaped, _ := strings.CutPrefix(r.URL.EscapedPath(), prefix)
	op := s.operation(req.Method, prefix+escaped)
	if op == nil {
		s.tb.Errorf("the client called %s, which the API definitions (Forgejo %s) do not have", call, s.defs.APIVersion)

		return
	}
	takes := make([]string, 0, len(op.Options))
	for i := range op.Options {
		if op.Options[i].In == definitions.InQuery {
			takes = append(takes, op.Options[i].Name)
		}
	}
	for name := range req.Query {
		if !slices.Contains(takes, name) {
			s.tb.Errorf("%s was sent the query parameter %q, which the API definitions do not give it (it takes %s)", call, name, strings.Join(takes, ", "))
		}
	}
}

// operation is the API operation a method and a path as sent belong to: the one whose path matches segment for segment, a placeholder standing for
// any one segment, and the one with the fewest placeholders when several do. A segment that is a placeholder with something after it ({index}.diff)
// matches a segment that ends the same way.
func (s *Server) operation(method, path string) *definitions.Operation {
	sent := strings.Split(strings.Trim(path, "/"), "/")

	var (
		found *definitions.Operation
		fewer = -1
	)
	for _, op := range s.defs.Operations() {
		if op.Method != method {
			continue
		}
		template := strings.Split(strings.Trim(op.Path, "/"), "/")
		if len(template) != len(sent) {
			continue
		}

		placeholders, matches := 0, true
		for i, segment := range template {
			switch {
			case strings.HasPrefix(segment, "{") && strings.HasSuffix(segment, "}") && !strings.Contains(segment, "}."):
				placeholders++
			case strings.HasPrefix(segment, "{") && strings.Contains(segment, "}."):
				// {sha}.{diffType}: any text, a dot, and any text
				placeholders++
				if !strings.Contains(sent[i], ".") {
					matches = false
				}
			case segment != sent[i]:
				matches = false
			default:
			}
		}
		if matches && (fewer < 0 || placeholders < fewer) {
			found, fewer = op, placeholders
		}
	}

	return found
}

// laterPage says whether a call asked for a page of a list past the first.
func laterPage(query url.Values) bool {
	page, err := strconv.Atoi(query.Get("page"))

	return err == nil && page > 1
}

// emptied is a list's answer with nothing in it: an empty list, or an object whose lists are each empty, as Forgejo answers a page past the end.
func emptied(body string) string {
	if strings.HasPrefix(strings.TrimSpace(body), "[") {
		return "[]"
	}

	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(body), &fields) != nil {
		return body
	}
	for name, value := range fields {
		if strings.HasPrefix(strings.TrimSpace(string(value)), "[") {
			fields[name] = json.RawMessage("[]")
		}
	}
	out, err := json.Marshal(fields)
	if err != nil {
		return body
	}

	return string(out)
}
