package engine

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"time"
)

// version is one version of one item, as a page or an open form has seen it.
type version struct{ calendar, uid, etag string }

// replaced remembers that this device's own change turned version old into the next one. The server
// took it with If-Match, so nothing by anyone else lies between the two. The caller holds mu.
func (e *Engine) replaced(old version, uid, etag string) {
	next := version{old.calendar, uid, etag}
	if etag == "" || next == old {
		return
	}
	if e.own == nil {
		e.own = map[version]version{}
	}
	delete(e.own, next) // a version can come back; the chain must not close
	e.own[old] = next
}

// current follows this device's own changes from the version a page shows. The caller holds mu.
func (e *Engine) current(v version) version {
	for {
		next, ok := e.own[v]
		if !ok {
			return v
		}
		v = next
	}
}

// name is an item's name on the server, when it got one while a page still showed the local one. The
// caller holds mu.
func (e *Engine) name(calendar, uid string) string {
	if next, ok := e.own[version{calendar, uid, ""}]; ok && isLocal(uid) {
		return next.uid
	}
	return uid
}

var errChanged = fail("conflict", "It changed on another device meanwhile. Close it and look at it again.")

// stale refuses a change to a version the person has not seen. shown is the version their page shows,
// have the one known now. The caller holds mu.
func (e *Engine) stale(calendar, uid, shown, have string) error {
	if e.demo == nil && e.current(version{calendar, uid, shown}).etag != have {
		return errChanged
	}
	return nil
}

// started is the version an open form was made from. Only the server's name for a new item is
// followed: a later version, also one of this device, is merged field by field. The caller holds mu.
func (e *Engine) started(calendar, uid, etag string) string {
	if next, ok := e.own[version{calendar, uid, ""}]; ok && etag == "" {
		return next.etag
	}
	return etag
}

// clash reports that both sides changed the same part of an event to different things.
func clash(base, mine, theirs Fields) bool {
	both := func(b, m, t string) bool { return m != b && t != b && m != t }
	return both(base.Title, mine.Title, theirs.Title) || both(base.Location, mine.Location, theirs.Location) ||
		both(base.Description, mine.Description, theirs.Description) ||
		!mine.sameTimes(base) && !theirs.sameTimes(base) && !mine.sameTimes(theirs) ||
		!mine.Repeat.equal(base.Repeat) && !theirs.Repeat.equal(base.Repeat) && !mine.Repeat.equal(theirs.Repeat)
}

// clashTask is clash for a task: edit holds only what the person changed.
func clashTask(base *Task, edit *TaskFields, theirs *Task) bool {
	parts := func(v any) (out map[string]any) {
		_ = json.Unmarshal(mustJSON(v), &out)
		return out
	}
	b, m, t := parts(base), parts(edit), parts(theirs)
	for key, mine := range m {
		if key != "zone" && !same(b[key], t[key]) && !same(mine, t[key]) {
			return true
		}
	}
	return false
}

// in reports whether an event on the server has everything op changed.
func (op *Op) in(there *Event, guests []string, viewer *time.Location) bool {
	theirs, base := there.fields(op.Scope, viewer), *op.Base
	if op.Scope == "this" {
		theirs.Repeat, base.Repeat = Repeat{}, Repeat{}
	}
	want := merge(base, *op.Fields, theirs)
	text := func(a, b string) bool {
		clean := func(s string) string { return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n")) }
		return clean(a) == clean(b)
	}
	return text(want.Title, theirs.Title) && text(want.Location, theirs.Location) && text(want.Description, theirs.Description) &&
		want.sameTimes(theirs) && want.Repeat.equal(theirs.Repeat) && (op.Attendees == nil || sameGuests(*op.Attendees, lower(guests)))
}

func lower(list []string) []string {
	out := make([]string, 0, len(list))
	for _, s := range list {
		out = append(out, strings.ToLower(s))
	}
	return out
}

// in reports whether a task on the server has everything the edit changed.
func (f *TaskFields) in(there *Task) bool {
	var mine, theirs map[string]any
	_, _ = json.Unmarshal(mustJSON(f), &mine), json.Unmarshal(mustJSON(there), &theirs)
	for key, v := range mine {
		if key != "zone" && !same(v, theirs[key]) {
			return false
		}
	}
	return true
}

// same compares two JSON values; an absent one equals an empty one.
func same(a, b any) bool {
	empty := func(v any) bool {
		list, isList := v.([]any)
		return v == nil || v == "" || v == 0.0 || isList && len(list) == 0
	}
	return empty(a) && empty(b) || reflect.DeepEqual(a, b)
}

// mergeGuests applies what the person added and removed to the list as it is now.
func mergeGuests(base, mine, theirs []string) []string {
	out := []string{}
	for _, m := range theirs {
		if slices.Contains(mine, m) || !slices.Contains(base, m) {
			out = append(out, m)
		}
	}
	for _, m := range mine {
		if !slices.Contains(base, m) && !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	return out
}

func sameGuests(a, b []string) bool {
	a, b = slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b))
	return slices.Equal(a, b)
}
