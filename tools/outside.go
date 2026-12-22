package tools

import (
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/katbyte/go-kt/outside"
)

// answerLength is the longest any one piece of text in an answer is let be: a title or a comment is short, and one that is not is cut. A file's
// content and a diff are read whole by the tools that answer them, and are left as they are (handles).
const answerLength = 16 << 10

// handles are the answer fields a later call hands back, or that are a file as it is: they go back as they came, so they are left uncleaned.
var handles = []string{"repo", "owner", "name", "full_name", "login", "username", "path", "sha", "ref", "branch", "tag", "tag_name", "base", "head", "target", "content", "diff", "patch", "url", "html_url", "clone_url", "ssh_url", "key", "fingerprint", "email", "topics", "labels", "events", "scopes", "workflow"}

// serverSaid are the answer fields that carry Forgejo's own words for what went wrong, where an address may be quoted with a key on it.
var serverSaid = []string{"error", "last_error", "note", "message"}

// lined are the answer fields that hold text written in lines: an issue's or a release's Markdown, a whole commit message. go-kt's cleaning would
// make each one line, and a body read and written back would stay that way, so they are cleaned here instead, keeping their lines (keepLines).
var lined = []string{"body", "full_message", "text", "html"}

// linedLength is the longest text in lines is let be, more than answerLength since a long issue is still one piece of writing.
const linedLength = 64 << 10

// keepLines cleans the text in lines an answer holds, however deep, under the names in lined: what does not show is taken out as go-kt's cleaning
// takes it, and the line breaks and tabs stay.
func keepLines(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			keepLines(v.Elem())
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			keepLines(v.Index(i))
		}
	case reflect.Struct:
		for i := range v.NumField() {
			field, at := v.Type().Field(i), v.Field(i)
			if !field.IsExported() {
				continue
			}

			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			if at.Kind() == reflect.String && slices.Contains(lined, name) {
				at.SetString(cleanLines(at.String()))

				continue
			}
			keepLines(at)
		}
	default:
	}
}

// cleanLines is text from outside with what does not show taken out, each line and each run between tabs on its own so they stay, and cut to
// linedLength characters.
func cleanLines(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		runs := strings.Split(strings.TrimSuffix(line, "\r"), "\t")
		for j, run := range runs {
			runs[j] = outside.Text(run, 0)
		}
		lines[i] = strings.Join(runs, "\t")
	}
	out := strings.Join(lines, "\n")
	if utf8.RuneCountInString(out) <= linedLength {
		return out
	}

	return string([]rune(out)[:linedLength-1]) + "…"
}
