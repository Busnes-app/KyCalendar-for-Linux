package engine

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

var testNow = time.Date(2026, 12, 22, 9, 30, 0, 0, time.UTC)

func call[T any](t *testing.T, e *Engine, method string, params any) T {
	t.Helper()
	out, err := try[T](e, method, params)
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	return out
}

func try[T any](e *Engine, method string, params any) (T, error) {
	var a struct {
		OK    T      `json:"ok"`
		Error *Error `json:"error"`
	}
	raw := e.Call(method, mustJSON(params))
	if err := json.Unmarshal(raw, &a); err != nil {
		return a.OK, err
	}
	if a.Error != nil {
		return a.OK, a.Error
	}
	return a.OK, nil
}

type obj = map[string]any

type viewAnswer struct {
	Days    []Day  `json:"days"`
	Covered bool   `json:"covered"`
	Today   string `json:"today"`
}

// with is an obj with more in it.
func with(o obj, more ...any) obj {
	out := obj{}
	for k, v := range o {
		out[k] = v
	}
	for i := 0; i < len(more); i += 2 {
		out[more[i].(string)] = more[i+1]
	}
	return out
}

// shown is ref with the version a page would show for it now.
func shown(t *testing.T, e *Engine, ref obj) obj {
	t.Helper()
	return with(ref, "etag", call[Form](t, e, "event.edit", ref).ETag)
}

// save opens the event's form, changes it and saves it, as the editor does.
func save(t *testing.T, e *Engine, ref obj, change func(*Fields)) {
	t.Helper()
	base := call[Form](t, e, "event.edit", ref)
	f := base.Fields
	change(&f)
	call[any](t, e, "event.save", with(ref, "fields", f, "base", base))
}

func demoEngine(t *testing.T) *Engine {
	t.Helper()
	e := New()
	e.now = func() time.Time { return testNow }
	call[Status](t, e, "init", obj{"dir": t.TempDir(), "zone": "Europe/London"})
	call[Status](t, e, "demo", obj{})
	return e
}

func titles(days []Day) []string {
	var out []string
	for _, d := range days {
		for _, s := range append(append([]Segment{}, d.AllDay...), d.Timed...) {
			out = append(out, d.Date+" "+s.Title)
		}
	}
	return out
}

func has(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func TestDemoShowsSamplesAndTouchesNoDisk(t *testing.T) {
	e := New()
	e.now = func() time.Time { return testNow }
	e.http = &http.Client{Transport: refuse{t}}
	dir := t.TempDir()
	call[Status](t, e, "init", obj{"dir": dir, "zone": "Europe/London"})
	s := call[Status](t, e, "demo", obj{})
	if !s.Demo || !s.SignedIn || s.Invitations != 1 {
		t.Fatalf("status %+v", s)
	}
	v := call[viewAnswer](t, e, "view", obj{"from": "2026-12-21", "days": 14})
	got := titles(v.Days)
	for _, want := range []string{"2026-12-22 Team sync", "2026-12-29 Team sync", "2026-12-24 Public holiday", "2026-12-30 Conference", "2027-01-01 Conference"} {
		if !has(got, want) {
			t.Errorf("no %q in %v", want, got)
		}
	}
	call[Status](t, e, "sync", obj{})
	call[any](t, e, "event.save", obj{"calendar": "demo-work", "fields": obj{"title": "X", "start": "2026-12-23T09:00:00Z", "end": "2026-12-23T10:00:00Z", "zone": "Europe/London"}})
	if files, _ := os.ReadDir(dir); len(files) != 0 {
		t.Fatalf("the demo wrote %v", files)
	}
	call[any](t, e, "signout", obj{})
	if call[Status](t, e, "status", obj{}).SignedIn {
		t.Fatal("still signed in after the demo ended")
	}
}

type refuse struct{ t *testing.T }

func (r refuse) RoundTrip(q *http.Request) (*http.Response, error) {
	r.t.Errorf("the demo made a request to %s", q.URL)
	return nil, http.ErrHandlerTimeout
}

func TestDemoRecurringEdits(t *testing.T) {
	e := demoEngine(t)
	ref := obj{"calendar": "demo-work", "uid": "demo-0", "scope": "this", "rid": "20261229T100000Z"}
	base := call[Form](t, e, "event.edit", ref)
	f := base.Fields
	if f.Title != "Team sync" || f.Start != "2026-12-29T10:00:00Z" {
		t.Fatalf("form %+v", f)
	}
	f.Title, f.Start, f.End = "Team sync (moved)", "2026-12-30T11:00:00Z", "2026-12-30T11:30:00Z"
	call[any](t, e, "event.save", obj{"calendar": "demo-work", "uid": "demo-0", "scope": "this", "rid": "20261229T100000Z", "fields": f, "base": base})
	call[any](t, e, "event.delete", obj{"calendar": "demo-work", "uid": "demo-0", "scope": "this", "rid": "20270105T100000Z"})
	got := titles(call[viewAnswer](t, e, "view", obj{"from": "2026-12-21", "days": 28}).Days)
	for want, there := range map[string]bool{
		"2026-12-22 Team sync": true, "2026-12-29 Team sync": false, "2026-12-30 Team sync (moved)": true,
		"2027-01-05 Team sync": false, "2027-01-12 Team sync": true,
	} {
		if has(got, want) != there {
			t.Errorf("%q there=%v, want %v (%v)", want, !there, there, got)
		}
	}
	all := call[Fields](t, e, "event.edit", obj{"calendar": "demo-work", "uid": "demo-0", "scope": "all"})
	if all.Start != "2026-12-22T10:00:00Z" {
		t.Fatalf("the series form starts at %s", all.Start)
	}
	call[any](t, e, "event.delete", obj{"calendar": "demo-work", "uid": "demo-0", "scope": "all"})
	for _, s := range titles(call[viewAnswer](t, e, "view", obj{"from": "2026-12-21", "days": 28}).Days) {
		if strings.Contains(s, "Team sync") {
			t.Errorf("%q survived deleting the series", s)
		}
	}
}

func TestDemoRefusesBadEventsAndReadOnlyCalendars(t *testing.T) {
	e := demoEngine(t)
	good := obj{"title": "X", "start": "2026-12-23T09:00:00Z", "end": "2026-12-23T10:00:00Z", "zone": "Europe/London"}
	with := func(k string, v any) obj { return with(good, k, v) }
	for name, p := range map[string]obj{
		"no title":      {"calendar": "demo-work", "fields": with("title", "  ")},
		"end first":     {"calendar": "demo-work", "fields": with("end", "2026-12-22T10:00:00Z")},
		"bad zone":      {"calendar": "demo-work", "fields": with("zone", "Mars/Base")},
		"custom repeat": {"calendar": "demo-work", "fields": with("repeat", obj{"freq": "custom"})},
		"read-only":     {"calendar": "demo-holidays", "fields": good},
		"task list":     {"calendar": "demo-tasks", "fields": good},
		"bad guest":     {"calendar": "demo-work", "fields": good, "attendees": []string{"nobody"}},
	} {
		if _, err := try[any](e, "event.save", p); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, err := try[any](e, "event.delete", obj{"calendar": "demo-holidays", "uid": "demo-4", "scope": "all"}); codeOf(err) != "read_only" {
		t.Errorf("deleting from a read-only calendar: %v", err)
	}
}

func TestDemoInvitationAndTasks(t *testing.T) {
	e := demoEngine(t)
	inv := call[[]Event](t, e, "invitations", obj{})
	if len(inv) != 1 || inv[0].MyStatus != "NEEDS-ACTION" {
		t.Fatalf("invitations %+v", inv)
	}
	call[any](t, e, "event.rsvp", obj{"calendar": inv[0].CalendarID, "uid": inv[0].UID, "answer": "ACCEPTED"})
	if got := call[[]Event](t, e, "invitations", obj{}); got[0].MyStatus != "ACCEPTED" {
		t.Fatalf("answer not kept: %+v", got[0])
	}
	if s := call[Status](t, e, "status", obj{}); s.Invitations != 0 {
		t.Fatalf("%d still waiting", s.Invitations)
	}

	type list struct{ Open, Done []TaskView }
	l := call[list](t, e, "tasks", obj{})
	var trip int
	for i, v := range l.Open {
		if v.UID == "demo-t3" {
			trip = i
		}
	}
	if l.Open[trip+1].UID != "demo-t4" || l.Open[trip+1].Depth != 1 || l.Open[trip].Subtasks != 1 {
		t.Fatalf("subtask not under its parent: %+v", l.Open)
	}
	call[any](t, e, "task.save", obj{"calendar": "demo-tasks", "uid": "demo-t4", "fields": obj{"status": "COMPLETED"}, "base": l.Open[trip+1]})
	call[any](t, e, "task.save", obj{"calendar": "demo-tasks", "fields": obj{"title": "New", "due": "2026-12-20"}})
	l = call[list](t, e, "tasks", obj{})
	if l.Open[0].Title != "New" || !l.Open[0].Overdue || l.Open[0].Pending {
		t.Fatalf("new task: %+v", l.Open[0])
	}
	if len(l.Done) != 2 || l.Done[0].UID != "demo-t4" || l.Done[0].CompletedAt == "" {
		t.Fatalf("done: %+v", l.Done)
	}
	if _, err := try[any](e, "task.save", obj{"calendar": "demo-tasks", "fields": obj{"title": "Bad", "due": "soon"}}); err == nil {
		t.Fatal("a bad due date was accepted")
	}
}

func TestRemindersFireOnce(t *testing.T) {
	e := demoEngine(t)
	now := testNow
	e.now = func() time.Time { return now }
	e.demo.now = e.now
	alerts := func(lead int) []Alert { return call[[]Alert](t, e, "reminders", obj{"lead": lead}) }
	if a := alerts(10); len(a) != 0 {
		t.Fatalf("too early: %+v", a)
	}
	now = time.Date(2026, 12, 22, 9, 50, 20, 0, time.UTC)
	if a := alerts(10); len(a) != 1 || a[0].Title != "Team sync" {
		t.Fatalf("ten minutes before: %+v", a)
	}
	if a := alerts(10); len(a) != 0 {
		t.Fatalf("again: %+v", a)
	}
	// A task brings its own reminder, in the demo too: due at 18:00, an hour before.
	now = time.Date(2026, 12, 23, 17, 0, 10, 0, time.UTC)
	if a := alerts(-1); len(a) != 1 || a[0].Kind != "task" || a[0].Title != "Water the plants" {
		t.Fatalf("an hour before the task: %+v", a)
	}
	if a := alerts(-1); len(a) != 0 {
		t.Fatalf("the task again: %+v", a)
	}
	now = time.Date(2026, 12, 24, 9, 0, 10, 0, time.UTC)
	if a := alerts(10); len(a) != 1 || a[0].Title != "Public holiday" {
		t.Fatalf("all-day morning: %+v", a)
	}
	now = time.Date(2026, 12, 29, 9, 55, 0, 0, time.UTC)
	if a := alerts(-1); len(a) != 0 {
		t.Fatalf("event reminders are off: %+v", a)
	}
}

// 9:00 is 9:00 on the clock, also on the days it changes: an all-day event, and a task due that day. In
// Santiago the clock jumps at midnight, so that day has no 0:00.
func TestNineIsNineWhenTheClockChanges(t *testing.T) {
	for _, c := range []struct{ zone, date string }{
		{"America/New_York", "2027-03-14"}, {"America/New_York", "2027-11-07"},
		{"Australia/Sydney", "2027-10-03"}, {"Australia/Sydney", "2027-04-04"},
		{"America/Santiago", "2027-09-05"}, {"America/Santiago", "2027-04-04"}, {"America/New_York", "2027-06-01"},
	} {
		zone, err := time.LoadLocation(c.zone)
		if err != nil {
			t.Fatal(err)
		}
		d, _ := time.Parse(time.DateOnly, c.date)
		nine := time.Date(d.Year(), d.Month(), d.Day(), 9, 0, 0, 0, zone)
		now := nine.Add(-20 * time.Second)
		e := New()
		e.now, e.viewer, e.state, e.seen = func() time.Time { return now }, zone, newState(), now.Add(-10*time.Hour)
		zero := 0
		e.state.Events = []Event{{UID: "e", CalendarID: "c", Title: "Holiday", AllDay: true, Start: c.date, End: d.AddDate(0, 0, 1).Format(time.DateOnly)}}
		e.state.Tasks = []Task{{UID: "t", CalendarID: "c", Title: "Due", Status: "NEEDS-ACTION", Due: c.date, Reminders: []Reminder{{BeforeMin: &zero}}}}
		early := call[[]Alert](t, e, "reminders", obj{"lead": 10})
		now = nine.Add(20 * time.Second)
		if due := call[[]Alert](t, e, "reminders", obj{"lead": 10}); len(early) != 0 || len(due) != 2 {
			t.Errorf("%s %s: %d before 9:00, %d at 9:00", c.zone, c.date, len(early), len(due))
		}
		v := call[viewAnswer](t, e, "view", obj{"from": d.AddDate(0, 0, -1).Format(time.DateOnly), "days": 3})
		if got := titles(v.Days); len(got) != 1 || got[0] != c.date+" Holiday" {
			t.Errorf("%s %s: shown on %v", c.zone, c.date, got)
		}
		if list := call[taskList](t, e, "tasks", nil); list.Open[0].Overdue {
			t.Errorf("%s %s: overdue on its own day", c.zone, c.date)
		}
		now = time.Date(d.Year(), d.Month(), d.Day()+1, 1, 30, 0, 0, zone)
		if list := call[taskList](t, e, "tasks", nil); !list.Open[0].Overdue {
			t.Errorf("%s %s: not overdue the day after", c.zone, c.date)
		}
	}
}

func TestLanesSeparateOverlaps(t *testing.T) {
	at := func(title, from, to string) Event {
		return Event{UID: title, Title: title, Start: "2026-12-22T" + from + ":00Z", End: "2026-12-22T" + to + ":00Z"}
	}
	first := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	days := layoutDays([]Event{at("a", "09:00", "11:00"), at("b", "10:00", "10:30"), at("c", "10:30", "11:30"), at("d", "12:00", "13:00"), at("e", "12:05", "12:10")},
		first, 1, 30, time.UTC, func(*Event) (string, string) { return "", "" })
	want := map[string][2]int{"a": {0, 2}, "b": {1, 2}, "c": {1, 2}, "d": {0, 2}, "e": {1, 2}}
	for _, s := range days[0].Timed {
		if w := want[s.Title]; s.Lane != w[0] || s.Lanes != w[1] {
			t.Errorf("%s: lane %d of %d, want %v", s.Title, s.Lane, s.Lanes, w)
		}
	}
}

func TestLayoutSplitsAcrossMidnightAndClockChange(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/London")
	first := time.Date(2026, 10, 24, 0, 0, 0, 0, loc)
	days := layoutDays([]Event{
		{UID: "n", Title: "night", Start: "2026-10-24T22:00:00+01:00", End: "2026-10-25T03:00:00Z"},
		{UID: "m", Title: "to midnight", Start: "2026-10-25T20:00:00Z", End: "2026-10-26T00:00:00Z"},
		{UID: "w", Title: "weekend", AllDay: true, Start: "2026-10-24", End: "2026-10-26"},
	}, first, 3, 0, loc, func(*Event) (string, string) { return "", "" })
	if len(days[0].Timed) != 1 || days[0].Timed[0].StartMin != 22*60 || days[0].Timed[0].EndMin != 24*60 || !days[0].Timed[0].After {
		t.Errorf("saturday %+v", days[0].Timed)
	}
	if len(days[1].Timed) != 2 || days[1].Timed[0].EndMin != 3*60 || !days[1].Timed[0].Before {
		t.Errorf("sunday %+v", days[1].Timed)
	}
	if len(days[2].Timed) != 0 || len(days[2].AllDay) != 0 || len(days[1].AllDay) != 1 {
		t.Errorf("monday %+v", days[2])
	}
}

func signedIn(t *testing.T, dir string, key []byte) *Engine {
	t.Helper()
	e := New()
	e.now = func() time.Time { return testNow }
	e.dir = dir
	e.session = &Session{Origin: "https://cal.example", UserID: "u1", Username: "sam", Cookie: "c", CSRF: "x"}
	call[any](t, e, "resume", obj{"secret": Secret{Session: e.session, StoreKey: key}})
	e.asking = false
	return e
}

func seriesEngine(t *testing.T) *Engine {
	e := signedIn(t, t.TempDir(), newStoreKey())
	e.viewer, _ = time.LoadLocation("Europe/London")
	e.state.WindowFrom, e.state.WindowTo = testNow.Add(-windowBack), testNow.Add(windowAhead)
	e.state.Calendars = []Calendar{{ID: "c", Name: "Mine", Role: "owner", Components: []string{"VEVENT"}}}
	for _, d := range []string{"22", "23", "25"} { // the 24th was deleted on the server
		start := "2026-12-" + d + "T09:00:00Z"
		e.state.Events = append(e.state.Events, Event{CalendarID: "c", UID: "s", ETag: "1", RecurrenceID: "202612" + d + "T090000Z",
			Title: "Daily", Start: start, End: strings.Replace(start, "09:", "10:", 1), SeriesStart: "2026-12-22T09:00:00Z", SeriesEnd: "2026-12-22T10:00:00Z",
			Recurring: true, Repeat: Repeat{Freq: "daily"}, Zone: "Europe/London", Editable: true})
	}
	return e
}

func TestUnsentEditsShowAtOnce(t *testing.T) {
	e := seriesEngine(t)
	ref := obj{"calendar": "c", "uid": "s", "scope": "all"}
	base := call[Form](t, e, "event.edit", ref)
	f := base.Fields
	f.Title, f.Start, f.End = "Later", "2026-12-22T11:00:00Z", "2026-12-22T11:30:00Z"
	call[any](t, e, "event.save", with(ref, "fields", f, "base", base))
	v := call[viewAnswer](t, e, "view", obj{"from": "2026-12-22", "days": 4})
	if got := titles(v.Days); len(got) != 3 || has(got, "2026-12-24 Later") {
		t.Fatalf("a deleted occurrence came back: %v", got)
	}
	if s := v.Days[1].Timed[0]; s.StartMin != 11*60 || s.EndMin != 11*60+30 || !s.Pending {
		t.Fatalf("moved occurrence %+v", s)
	}
	// Now a new rule: the Calendar core expands it.
	f.Repeat = Repeat{Freq: "weekly", Weekdays: []string{"TU", "TH"}}
	call[any](t, e, "event.save", with(ref, "fields", f, "base", call[Form](t, e, "event.edit", ref)))
	got := titles(call[viewAnswer](t, e, "view", obj{"from": "2026-12-22", "days": 8}).Days)
	if strings.Join(got, ",") != "2026-12-22 Later,2026-12-24 Later,2026-12-29 Later" {
		t.Fatalf("new rule: %v", got)
	}
	if s := call[Status](t, e, "status", obj{}); s.Pending != 2 {
		t.Fatalf("%d waiting", s.Pending)
	}
}

func TestCustomRepeatIsKept(t *testing.T) {
	e := seriesEngine(t)
	for i := range e.state.Events {
		e.state.Events[i].Repeat = Repeat{Freq: "custom"}
	}
	ref := obj{"calendar": "c", "uid": "s", "scope": "all"}
	base := call[Form](t, e, "event.edit", ref)
	f := base.Fields
	f.Title = "Renamed"
	call[any](t, e, "event.save", with(ref, "fields", f, "base", base))
	f.AllDay, f.Start, f.End = true, "2026-12-22", "2026-12-23"
	if _, err := try[any](e, "event.save", with(ref, "fields", f, "base", base)); codeOf(err) != "custom_repeat" {
		t.Fatalf("all-day switch on a custom rule: %v", err)
	}
}

// Of a rule that the editor cannot show, this app knows only that it is there. Another change must leave it as
// it was written, and another repeat takes its place.
func TestARuleThatCannotBeShownStays(t *testing.T) {
	e := demoEngine(t)
	f := obj{"title": "Board", "start": "2026-12-22T09:00:00Z", "end": "2026-12-22T10:00:00Z", "zone": "Europe/London", "repeat": obj{"freq": "monthly"}}
	uid := call[map[string]string](t, e, "event.save", obj{"calendar": "demo-work", "fields": f})["uid"]
	l, err := e.demo.get(eventRef{Calendar: "demo-work", UID: uid})
	if err != nil {
		t.Fatal(err)
	}
	const rule = "BYDAY=4TU;FREQ=MONTHLY;COUNT=7"
	l.skeleton, l.master.Repeat = bytes.Replace(l.skeleton, []byte("RRULE:FREQ=MONTHLY"), []byte("RRULE:"+rule), 1), Repeat{Freq: "custom"}
	if got := rules(l.skeleton); len(got) != 1 || got[0] != rule {
		t.Fatalf("the rule was not put in: %q", got)
	}
	ref := obj{"calendar": "demo-work", "uid": uid, "scope": "all"}
	save(t, e, ref, func(f *Fields) { f.Title, f.Location = "Board meeting", "Room 2" })
	if got := rules(l.skeleton); len(got) != 1 || got[0] != rule {
		t.Errorf("after another title: %q", got)
	}
	if got := titles(call[viewAnswer](t, e, "view", obj{"from": "2027-01-26", "days": 1}).Days); !has(got, "2027-01-26 Board meeting") {
		t.Errorf("the fourth Tuesday in January: %v", got)
	}
	save(t, e, ref, func(f *Fields) { f.Repeat = Repeat{Freq: "yearly"} })
	if got := rules(l.skeleton); len(got) != 1 || got[0] != "FREQ=YEARLY" {
		t.Errorf("after another repeat: %q", got)
	}
}

// rules are the repeat rules in an iCalendar text, as written.
func rules(ics []byte) (out []string) {
	for _, m := range regexp.MustCompile(`(?m)^RRULE:(.*?)\r?$`).FindAllSubmatch(ics, -1) {
		out = append(out, string(m[1]))
	}
	return out
}

func TestDeletingAnUnsentEventSendsNothing(t *testing.T) {
	e := seriesEngine(t)
	f := obj{"title": "New", "start": "2026-12-23T12:00:00Z", "end": "2026-12-23T13:00:00Z", "zone": "Europe/London"}
	uid := call[map[string]string](t, e, "event.save", obj{"calendar": "c", "fields": f})["uid"]
	ref := obj{"calendar": "c", "uid": uid, "scope": "all"}
	save(t, e, ref, func(f *Fields) { f.Title = "Newer" })
	if got := titles(call[viewAnswer](t, e, "view", obj{"from": "2026-12-23", "days": 1}).Days); !has(got, "2026-12-23 Newer") {
		t.Fatalf("view %v", got)
	}
	call[any](t, e, "event.delete", ref)
	if n := len(e.state.Outbox); n != 0 {
		t.Fatalf("%d changes left", n)
	}
}

func TestMergeKeepsBothSides(t *testing.T) {
	base := Fields{Title: "A", Location: "L", Start: "2026-12-22T09:00:00Z", End: "2026-12-22T10:00:00Z", Zone: "UTC"}
	mine, theirs := base, base
	mine.Title = "Mine"
	theirs.Location, theirs.Start = "Theirs", "2026-12-22T09:30:00Z"
	got := merge(base, mine, theirs)
	if got.Title != "Mine" || got.Location != "Theirs" || got.Start != theirs.Start {
		t.Fatalf("%+v", got)
	}
	base.Start = "2026-12-22T09:00:00+00:00" // the same moment, spelled another way
	if got := merge(base, mine, theirs); got.Start != theirs.Start {
		t.Fatalf("an unchanged time won: %+v", got)
	}
}

func TestShiftKeepsWallClockAcrossClockChange(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/London")
	e := Event{Start: "2027-03-29T09:00:00+01:00", End: "2027-03-29T10:00:00+01:00"}
	base := Fields{Start: "2027-03-22T09:00:00Z", End: "2027-03-22T10:00:00Z", Zone: "Europe/London"}
	f := base
	f.Start, f.End = "2027-03-22T11:00:00Z", "2027-03-22T12:30:00Z"
	e.shift(&base, &f, loc)
	if e.Start != "2027-03-29T11:00:00+01:00" || e.End != "2027-03-29T12:30:00+01:00" {
		t.Fatalf("%s to %s", e.Start, e.End)
	}
}

func TestCallNeverPanics(t *testing.T) {
	e := New()
	for name := range methods {
		if name == "sync" || name == "init" {
			continue
		}
		for _, in := range []string{"", "null", "[]", "{}", `{"secret":{"session":{}}}`, "nope"} {
			var a map[string]json.RawMessage
			if err := json.Unmarshal(e.Call(name, []byte(in)), &a); err != nil || len(a) != 1 {
				t.Errorf("%s(%s): %v %v", name, in, a, err)
			}
			if strings.Contains(string(a["error"]), `"internal"`) {
				t.Errorf("%s(%s) hit an internal error", name, in)
			}
		}
	}
}

// A guest the server spells with capitals is the same guest: an edit that leaves the list alone does not send it.
func TestAnUntouchedGuestListInCapitalsIsNotSent(t *testing.T) {
	e := seriesEngine(t)
	for i := range e.state.Events {
		e.state.Events[i].Attendees = []Attendee{{"Bob@Example.com", "ACCEPTED"}}
	}
	ref := obj{"calendar": "c", "uid": "s", "scope": "all"}
	base := call[Form](t, e, "event.edit", ref)
	f := base.Fields
	f.Title = "Later"
	call[any](t, e, "event.save", with(ref, "fields", f, "base", base, "attendees", base.Guests))
	if op := e.state.Outbox[len(e.state.Outbox)-1]; op.Attendees != nil {
		t.Errorf("the guests are sent again: %v", *op.Attendees)
	}
}
