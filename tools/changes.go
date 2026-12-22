package tools

import (
	"fmt"
	"strings"
)

// changes is what a write is going to change, said in words as each field is weighed: the ones asked for that differ from what is there, as they
// were made or, for a dry run, as they would be.
type changes struct {
	dryRun bool
	said   []string
}

// line adds a change in words, given as an order: "changed x to y" once done, or "would change x to y".
func (c *changes) line(format string, args ...any) {
	said := fmt.Sprintf(format, args...)
	if c.dryRun {
		said = "would " + said
	} else {
		said = past(said)
	}
	c.said = append(c.said, said)
}

// pastOf is each verb a change starts with, as it reads once done.
var pastOf = map[string]string{
	"accept": "accepted", "add": "added", "adopt": "adopted", "approve": "approved", "ask": "asked", "attach": "attached", "allow": "allowed", "apply": "applied", "archive": "archived", "block": "blocked", "follow": "followed", "begin": "began", "bring": "brought", "cancel": "cancelled", "change": "changed", "clear": "cleared", "close": "closed", "comment": "commented",
	"create": "created", "delete": "deleted", "give": "gave", "hide": "hid", "keep": "kept", "let": "let", "link": "linked", "make": "made", "mark": "marked", "merge": "merged", "move": "moved", "offer": "offered", "open": "opened", "pin": "pinned", "point": "pointed", "protect": "protected",
	"register": "registered", "reject": "rejected", "remove": "removed", "reopen": "reopened", "prove": "proved", "publish": "published", "put": "put", "review": "reviewed", "save": "saved", "send": "sent", "rename": "renamed", "replace": "replaced", "say": "said", "set": "set", "share": "shared", "show": "showed", "star": "starred", "start": "started", "stop": "stopped", "subscribe": "subscribed",
	"switch": "switched", "take": "took", "track": "tracked", "turn": "turned", "unblock": "unblocked", "unlink": "unlinked", "unpin": "unpinned", "unstar": "unstarred", "unsubscribe": "unsubscribed", "update": "updated", "use": "used", "watch": "watched",
}

// past is a change said as an order, "delete x", said as done: "deleted x". A verb it does not know is left as it is, and a test keeps that from happening.
func past(said string) string {
	verb, rest, _ := strings.Cut(said, " ")
	if done, ok := pastOf[verb]; ok {
		return strings.TrimSpace(done + " " + rest)
	}

	return said
}

// any reports whether anything is to change.
func (c *changes) any() bool { return len(c.said) > 0 }

// list is the changes, never nil: an answer says "none" as an empty list.
func (c *changes) list() []string {
	if c.said == nil {
		return []string{}
	}

	return c.said
}

// text weighs a text field: given and different from what is there, it is to change. An empty text given clears it.
func (c *changes) text(what, now string, want *string) bool {
	if want == nil {
		return false
	}
	to := strings.TrimSpace(*want)
	if to == now {
		return false
	}
	switch {
	case to == "":
		c.line("clear %s, which was %q", what, now)
	case now == "":
		c.line("set %s to %q", what, to)
	default:
		c.line("change %s from %q to %q", what, now, to)
	}

	return true
}

// flag weighs a switch: given and different from how it is, it is to change.
func (c *changes) flag(what string, now bool, want *bool) bool {
	return c.choice(now, want, "switch on "+what, "switch off "+what)
}

// choice weighs a switch said in words of its own, on and off: "make it private", "make it public".
func (c *changes) choice(now bool, want *bool, on, off string) bool {
	if want == nil || *want == now {
		return false
	}
	if *want {
		c.line("%s", on)
	} else {
		c.line("%s", off)
	}

	return true
}

// count weighs a number: given and different from what it is, it is to change.
func (c *changes) count(what string, now int64, want *int64) bool {
	if want == nil || *want == now {
		return false
	}
	c.line("change %s from %d to %d", what, now, *want)

	return true
}

// listed weighs a list as a whole, in any order: given and holding other things than now, it is to change.
func (c *changes) listed(what string, now, want []string) bool {
	if want == nil || sameSet(now, want) {
		return false
	}
	c.line("set %s to [%s], which was [%s]", what, strings.Join(want, ", "), strings.Join(now, ", "))

	return true
}

// sameSet reports whether two lists hold the same things, however ordered and however often each is named.
func sameSet(a, b []string) bool {
	in := func(list []string) map[string]bool {
		m := make(map[string]bool, len(list))
		for _, x := range list {
			m[x] = true
		}

		return m
	}
	ma, mb := in(a), in(b)
	if len(ma) != len(mb) {
		return false
	}
	for k := range ma {
		if !mb[k] {
			return false
		}
	}

	return true
}
