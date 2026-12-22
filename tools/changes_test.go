package tools

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Every change a write says it made reads as done: the verb each one starts with is one past knows, or "would delete x" would come back "delete x" once done.
func TestEveryChangeReadsAsDone(t *testing.T) {
	t.Parallel()

	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	starts := []*regexp.Regexp{
		regexp.MustCompile(`c\.line\("([a-z]+)[ "]`),
		regexp.MustCompile(`said :?= fmt\.Sprintf\("([a-z]+) `),
		regexp.MustCompile(`^\s*"repo_\w+", ".*", "([a-z]+)[a-z ]*", "([a-z]+)[a-z ]*",$`),
	}
	choice := regexp.MustCompile(`"([a-z]+) `)
	seen := map[string]bool{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f) //nolint:gosec // G304: the package's own source files
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.SplitSeq(string(src), "\n") {
			for _, re := range starts {
				for _, m := range re.FindAllStringSubmatch(line, -1) {
					for _, verb := range m[1:] {
						seen[verb] = true
					}
				}
			}
			if _, rest, ok := strings.Cut(line, "c.choice("); ok {
				for _, m := range choice.FindAllStringSubmatch(rest, -1) {
					seen[m[1]] = true
				}
			}
		}
	}
	if len(seen) < 10 {
		t.Fatalf("only %d verbs found: the patterns no longer match the code", len(seen))
	}
	for verb := range seen {
		if _, ok := pastOf[verb]; !ok {
			t.Errorf("a change starts with %q, which past does not know: add it to pastOf", verb)
		}
	}
}

func TestPast(t *testing.T) {
	t.Parallel()

	for said, want := range map[string]string{
		"delete the tag v1":       "deleted the tag v1",
		"set the note to \"x\"":   "set the note to \"x\"",
		"switch on status checks": "switched on status checks",
		"take away the topic go":  "took away the topic go",
		"frobnicate it":           "frobnicate it",
	} {
		if got := past(said); got != want {
			t.Errorf("past(%q) = %q, want %q", said, got, want)
		}
	}
}
