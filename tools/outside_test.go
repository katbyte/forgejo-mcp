package tools

import (
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCleanLines(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ name, in, want string }{
		{"lines and tabs stay", "# Title\n\n- one\n\tcode()\n", "# Title\n\n- one\n\tcode()\n"},
		{"a line ending as Windows writes it", "one\r\ntwo\r\n", "one\ntwo\n"},
		{"what does not show goes", "safe\u200b text\u202e\nnext\u2028line", "safe text\nnext line"},
		{"other text is as it came", "plain", "plain"},
	} {
		if got := cleanLines(tc.in); got != tc.want {
			t.Errorf("%s: cleanLines(%q) = %q, wants %q", tc.name, tc.in, got, tc.want)
		}
	}

	long := cleanLines(strings.Repeat("x\n", linedLength))
	if utf8.RuneCountInString(long) != linedLength || !strings.HasSuffix(long, "…") {
		t.Errorf("text past the most is cut, to %d characters ending %q", utf8.RuneCountInString(long), long[len(long)-5:])
	}
}

// An issue's text keeps its lines from Forgejo to the answer, through every row type that holds one.
func TestAnswersKeepLines(t *testing.T) {
	t.Parallel()

	type row struct {
		Body  string `json:"body"`
		Title string `json:"title"`
	}
	type answer struct {
		Rows []row  `json:"rows"`
		One  *row   `json:"one"`
		Any  any    `json:"any"`
		Text string `json:"text,omitempty"`
	}
	in := answer{Rows: []row{{Body: "a\u200b\nb", Title: "t"}}, One: &row{Body: "c\nd"}, Any: &row{Body: "e\u202e\nf"}, Text: "g\n\th"}
	keepLines(reflect.ValueOf(&in).Elem())
	held, ok := in.Any.(*row)
	if !ok || in.Rows[0].Body != "a\nb" || in.One.Body != "c\nd" || held.Body != "e\nf" || in.Text != "g\n\th" {
		t.Errorf("cleaned = %+v, %+v, %+v, %q", in.Rows, in.One, in.Any, in.Text)
	}
}
