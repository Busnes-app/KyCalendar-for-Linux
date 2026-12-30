package engine

// An edit held across a sync, work that waits in the queue, and what cannot be read.

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type taskList struct{ Open, Done []TaskView }

func TestServerAnOpenFormNeverOverwritesANewerVersion(t *testing.T) {
	s := startServer(t)
	a := s.device(t, "sam")
	b := s.device(t, "sam")
	cal := calendarOf(t, a, "VEVENT")
	call[any](t, a, "event.save", obj{"calendar": cal, "fields": timed("Standup", 1, 9)})
	synced(t, a)
	synced(t, b)
	ref := obj{"calendar": cal, "uid": call[viewAnswer](t, a, "view", obj{"from": dateIn(1), "days": 1}).Days[0].Timed[0].UID, "scope": "all"}
	title := func(e *Engine) string { return call[Form](t, e, "event.edit", ref).Title }

	// The form is open on a. b changes the title, and a's own sync brings that in behind the form.
	form := call[Form](t, a, "event.edit", ref)
	stale := shown(t, a, ref)
	save(t, b, ref, func(f *Fields) { f.Title = "By b" })
	synced(t, b)
	synced(t, a)
	if title(a) != "By b" {
		t.Fatal("a did not read b's change")
	}
	mine := form.Fields
	mine.Location = "Room 9" // only this: both changes live
	call[any](t, a, "event.save", with(ref, "fields", mine, "base", form))
	if st := synced(t, a); len(st.Problems) != 0 || title(a) != "By b" || call[Form](t, a, "event.edit", ref).Location != "Room 9" {
		t.Fatalf("different parts: %+v %q", st.Problems, title(a))
	}
	mine = form.Fields
	mine.Title = "By a" // the same part: nothing is overwritten, and a is told
	call[any](t, a, "event.save", with(ref, "fields", mine, "base", form))
	st := synced(t, a)
	if len(st.Problems) != 1 || st.Problems[0].UID != ref["uid"] || st.Problems[0].Fields.Title != "By a" || st.Problems[0].Fields.Location != "Room 9" || title(a) != "By b" {
		t.Fatalf("the same part: %+v %q", st.Problems, title(a))
	}
	// What it was before comes back with it, so that the form can tell what the person changed.
	if b := st.Problems[0].Base; b == nil || b.Title != "By b" || b.Location != "Room 9" {
		t.Fatalf("before the change: %+v", b)
	}
	// Opened again, it is an edit of the version that is there now.
	call[any](t, a, "event.save", with(ref, "fields", st.Problems[0].Fields, "base", call[Form](t, a, "event.edit", ref)))
	synced(t, a)
	synced(t, b)
	if title(b) != "By a" {
		t.Fatalf("the second try: %q", title(b))
	}
	// A page that still shows the first version deletes nothing.
	if _, err := try[any](a, "event.delete", stale); codeOf(err) != "conflict" {
		t.Errorf("deleting an old version: %v", err)
	}
}

// Changes queued on one device, on top of a version that is no longer the server's.
func TestServerQueuedChangesMergeOneByOne(t *testing.T) {
	s := startServer(t)
	a := s.device(t, "sam")
	b := s.device(t, "sam")
	cal := calendarOf(t, a, "VEVENT")
	call[any](t, a, "event.save", obj{"calendar": cal, "fields": timed("Standup", 1, 9)})
	synced(t, a)
	synced(t, b)
	ref := obj{"calendar": cal, "uid": call[viewAnswer](t, a, "view", obj{"from": dateIn(1), "days": 1}).Days[0].Timed[0].UID, "scope": "all"}
	save(t, a, ref, func(f *Fields) { f.Location = "Room 9" })
	save(t, a, ref, func(f *Fields) { f.Description = "Bring the plan" })
	save(t, b, ref, func(f *Fields) { f.Title = "By b" })
	synced(t, b)
	if st := synced(t, a); len(st.Problems) != 0 {
		t.Fatalf("%+v", st.Problems)
	}
	if f := call[Form](t, a, "event.edit", ref); f.Title != "By b" || f.Location != "Room 9" || f.Description != "Bring the plan" {
		t.Errorf("one change is gone: %+v", f.Fields)
	}
}

func TestServerAnOpenTaskOrCalendarNeverOverwritesANewerVersion(t *testing.T) {
	s := startServer(t)
	a := s.device(t, "sam")
	call[Status](t, a, "calendar.create", obj{"name": "Errands", "color": "#3f6fb5", "tasks": true})
	b := s.device(t, "sam")
	list := calendarOf(t, a, "VTODO")
	call[any](t, a, "task.save", obj{"calendar": list, "fields": obj{"title": "Trip"}})
	synced(t, a)
	synced(t, b)
	form := call[taskList](t, a, "tasks", obj{}).Open[0]
	edit := func(e *Engine, base TaskView, fields obj) {
		t.Helper()
		call[any](t, e, "task.save", obj{"calendar": list, "uid": base.UID, "base": base, "fields": fields})
	}
	edit(b, call[taskList](t, b, "tasks", obj{}).Open[0], obj{"title": "By b"})
	synced(t, b)
	synced(t, a)
	edit(a, form, obj{"notes": "By train"})
	if st := synced(t, a); len(st.Problems) != 0 {
		t.Fatalf("different parts: %+v", st.Problems)
	}
	edit(a, form, obj{"title": "By a"})
	st := synced(t, a)
	got := call[taskList](t, a, "tasks", obj{}).Open[0]
	if len(st.Problems) != 1 || st.Problems[0].UID != form.UID || got.Title != "By b" || got.Notes != "By train" {
		t.Fatalf("the same part: %+v %+v", st.Problems, got)
	}
	if _, err := try[any](a, "task.delete", obj{"calendar": list, "uid": form.UID, "etag": form.ETag}); codeOf(err) != "conflict" {
		t.Errorf("deleting an old version: %v", err)
	}

	was := obj{"name": "Errands", "color": "#3f6fb5"}
	call[Status](t, b, "calendar.update", obj{"id": list, "name": "By b", "color": "#3f6fb5", "was": was})
	if _, err := try[any](a, "calendar.update", obj{"id": list, "name": "By a", "color": "#3f6fb5", "was": was}); codeOf(err) != "conflict" {
		t.Errorf("the same name: %v", err)
	}
	call[Status](t, a, "calendar.update", obj{"id": list, "name": "Errands", "color": "#b5622f", "was": was})
	if c := a.state.calendar(list); c.Name != "By b" || c.Color != "#b5622f" {
		t.Errorf("name and colour: %+v", c)
	}
	// b has not seen the new colour. Its new name leaves that alone.
	was["name"] = "By b"
	call[Status](t, b, "calendar.update", obj{"id": list, "name": "Again", "color": "#3f6fb5", "was": was})
	if c := b.state.calendar(list); c.Name != "Again" || c.Color != "#b5622f" {
		t.Errorf("a new name: %+v", c)
	}
}

// This device's own changes, sent behind an open page, are no one else's: the page goes on working.
func TestServerOwnChangesDoNotStandInTheWay(t *testing.T) {
	s := startServer(t)
	e := s.device(t, "sam")
	cal := calendarOf(t, e, "VEVENT")
	uid := call[map[string]string](t, e, "event.save", obj{"calendar": cal, "fields": timed("New", 1, 9)})["uid"]
	ref := obj{"calendar": cal, "uid": uid, "scope": "all"} // as the page knows it, before the server names it
	form := call[Form](t, e, "event.edit", ref)
	page := shown(t, e, ref)
	synced(t, e)
	f := form.Fields
	f.Title = "Newer"
	call[any](t, e, "event.save", with(ref, "fields", f, "base", form))
	if st := synced(t, e); len(st.Problems) != 0 || !has(listed(t, e), dateIn(1)+" Newer") || len(listed(t, e)) != 1 {
		t.Fatalf("the form from before the first sync: %+v %v", st.Problems, listed(t, e))
	}
	call[any](t, e, "event.delete", page)
	if st := synced(t, e); len(st.Problems) != 0 || len(listed(t, e)) != 0 {
		t.Errorf("the page from before the first sync: %+v %v", st.Problems, listed(t, e))
	}

	// A step added to a task the server has not named yet keeps its parent, queued or later.
	call[Status](t, e, "calendar.create", obj{"name": "Errands", "color": "#3f6fb5", "tasks": true})
	list := calendarOf(t, e, "VTODO")
	parent := call[map[string]string](t, e, "task.save", obj{"calendar": list, "fields": obj{"title": "Trip"}})["uid"]
	call[any](t, e, "task.save", obj{"calendar": list, "fields": obj{"title": "Tickets", "parent": parent}})
	synced(t, e)
	call[any](t, e, "task.save", obj{"calendar": list, "fields": obj{"title": "Hotel", "parent": parent}})
	st := synced(t, e)
	if got := call[taskList](t, e, "tasks", obj{}).Open; len(st.Problems) != 0 || len(got) != 3 || got[1].Depth != 1 || got[2].Depth != 1 {
		t.Errorf("steps: %+v %+v", st.Problems, got)
	}
}

func TestOwnVersionsNeverGoInCircles(t *testing.T) {
	e := New()
	v := func(etag string) version { return version{"c", "u", etag} }
	e.replaced(v("1"), "u", "2")
	e.replaced(v("2"), "u", "1") // the server's version may name the content, and that came back
	e.replaced(v("1"), "u", "1")
	if got := e.current(v("2")); got != v("1") {
		t.Errorf("%+v", got)
	}
}

func TestClash(t *testing.T) {
	base := Fields{Title: "A", Location: "L", Start: "2026-12-22T09:00:00Z", End: "2026-12-22T10:00:00Z", Zone: "UTC"}
	with := func(change func(*Fields)) Fields { f := base; change(&f); return f }
	title := func(s string) Fields { return with(func(f *Fields) { f.Title = s }) }
	later := func(h string) Fields {
		return with(func(f *Fields) { f.Start, f.End = "2026-12-22T"+h+":00:00Z", "2026-12-22T"+h+":30:00Z" })
	}
	for _, c := range []struct {
		name         string
		mine, theirs Fields
		want         bool
	}{
		{"nothing", base, base, false}, {"only mine", title("B"), base, false}, {"only theirs", base, title("B"), false}, {"the same", title("B"), title("B"), false},
		{"title", title("B"), title("C"), true}, {"title and time", title("B"), later("11"), false}, {"time", later("11"), later("12"), true},
	} {
		if clash(base, c.mine, c.theirs) != c.want {
			t.Errorf("%s: %v", c.name, !c.want)
		}
	}
	words := func(s string) *string { return &s }
	was := &Task{Title: "A", Tags: []string{"x"}}
	if !clashTask(was, &TaskFields{Due: words("2026-12-24")}, &Task{Title: "A", Due: "2026-12-25"}) {
		t.Error("two due dates")
	}
	if clashTask(was, &TaskFields{Due: words("2026-12-24"), Notes: words("")}, &Task{Title: "B", Due: "2026-12-24"}) {
		t.Error("the same due date, and another title")
	}
	if got := mergeGuests([]string{"a", "b"}, []string{"b", "c"}, []string{"a", "b", "d"}); !sameGuests(got, []string{"b", "c", "d"}) {
		t.Errorf("guests: %v", got)
	}
}

// fake is a server in this process: answer by path, or {} for the rest.
type fake map[string]func(*http.Request) (*http.Response, error)

func (f fake) RoundTrip(r *http.Request) (*http.Response, error) {
	if answer := f[r.Method+" "+r.URL.Path]; answer != nil {
		return answer(r)
	}
	switch r.URL.Path {
	case "/api/events", "/api/calendars":
		return reply(r, 200, "[]"), nil
	case "/api/auth/me": // the session's own user, as signInAs names it
		if c, err := r.Cookie(sessionCookie); err == nil {
			return reply(r, 200, `{"authenticated":true,"user":{"id":"id-`+strings.TrimPrefix(c.Value, "cookie-")+`"}}`, "ky_csrf=x; Path=/"), nil
		}
	}
	return reply(r, 200, "{}"), nil
}

func says(status int, body string) func(*http.Request) (*http.Response, error) {
	return func(r *http.Request) (*http.Response, error) { return reply(r, status, body), nil }
}

func writable(e *Engine) {
	e.state.Calendars = []Calendar{{ID: "c", Name: "Mine", Role: "owner", Components: []string{"VEVENT", "VTODO"}}}
}

// Whatever stands between the app and its server, a change leaves the queue only when it is stored
// or refused.
func TestOnlyADefiniteNoTakesAChangeOutOfTheQueue(t *testing.T) {
	broken := func(err error) func(*http.Request) (*http.Response, error) {
		return func(*http.Request) (*http.Response, error) { return nil, err }
	}
	for name, c := range map[string]struct {
		answer func(*http.Request) (*http.Response, error)
		waits  bool
	}{
		"no network":            {broken(errors.New("unreachable")), true},
		"a false certificate":   {broken(&tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}}), true},
		"a weak certificate":    {broken(errCertFloor), true},
		"a network's own page":  {says(302, "<html>"), true},
		"a page instead":        {says(200, "<html>Welcome"), true},
		"a busy server":         {says(503, "{}"), true},
		"too many requests":     {says(429, "{}"), true},
		"an ended session":      {says(401, "{}"), true},
		"a lost CSRF token":     {says(403, `{"code":"csrf_failed"}`), true},
		"no storage left":       {says(507, `{"code":"quota"}`), true},
		"too many calendars":    {says(409, `{"code":"quota"}`), false},
		"a calendar now closed": {says(403, `{"error":"<b>SERVER WORDS</b>"}`), false},
	} {
		e := accountEngine(t, fake{"POST /api/calendars/c/events": c.answer})
		writable(e)
		call[any](t, e, "event.save", obj{"calendar": "c", "fields": timed("Kept", 1, 9)})
		_, _ = try[any](e, "sync", nil)
		if waits := len(e.state.Outbox) == 1; waits != c.waits || len(e.state.Problems) == 1 == c.waits {
			t.Errorf("%s: %d wait, problems %+v", name, len(e.state.Outbox), e.state.Problems)
		}
		if strings.Contains(string(mustJSON(e.state)), "SERVER WORDS") {
			t.Errorf("%s: the server's own words were kept", name)
		}
	}
}

func TestAnUnmadeItemKeepsItsLaterWords(t *testing.T) {
	e := accountEngine(t, fake{"POST /api/calendars/c/events": says(403, ""), "POST /api/calendars/c/tasks": says(403, "")})
	writable(e)
	uid := call[map[string]string](t, e, "event.save", obj{"calendar": "c", "fields": timed("First", 1, 9)})["uid"]
	save(t, e, obj{"calendar": "c", "uid": uid, "scope": "all"}, func(f *Fields) { f.Title = "Second" })
	task := call[map[string]string](t, e, "task.save", obj{"calendar": "c", "fields": obj{"title": "Trip"}})["uid"]
	call[any](t, e, "task.save", obj{"calendar": "c", "uid": task, "base": obj{}, "fields": obj{"notes": "By train"}})
	call[any](t, e, "sync", nil)
	p := call[Status](t, e, "status", nil).Problems
	if len(p) != 2 || p[0].Fields.Title != "Second" || *p[1].Task.Title != "Trip" || p[1].Task.Notes == nil || *p[1].Task.Notes != "By train" {
		t.Errorf("%s", mustJSON(p))
	}
}

// One bad entry hides nothing else, and the person is told how many there are.
func TestUnreadableEntriesAreCounted(t *testing.T) {
	good := `{"calendar_id":"c","uid":"1","title":"Good","start":"` + dateIn(1) + `T10:00:00Z","end":"` + dateIn(1) + `T11:00:00Z"}`
	e := accountEngine(t, fake{
		"GET /api/events":                says(200, `[`+good+`,{"calendar_id":"c","uid":"2","start":"soon","end":"later"},{"uid":7},null]`),
		"GET /api/calendars":             says(200, `[{"id":"c","name":"Mine","role":"owner","components":["VEVENT"],"subscription":{"host":"h","error":"SERVER WORDS"}},{"name":"no id"}]`),
		"GET /api/tasks":                 says(200, `{"tasks":[{"calendar_id":"c","uid":"t","title":"Good"},{"calendar_id":"c","uid":"t","title":"Again"},{"title":"no name"}]}`),
		"GET /api/e2ee/v1/calendars":     says(403, `{"code":"enrollment_required"}`),
		"POST /api/calendars/c/import":   says(200, `{"imported":1,"stopped":"SERVER WORDS"}`),
		"POST /api/subscriptions":        says(422, `{"error":"SERVER WORDS"}`),
		"POST /api/calendars/c2/refresh": says(422, `{"error":"SERVER WORDS"}`),
	})
	s := call[Status](t, e, "sync", nil)
	if s.Unread != 3+1+2 || s.Sealed != -1 {
		t.Errorf("unread %d, sealed %d", s.Unread, s.Sealed)
	}
	if got := listed(t, e); len(got) != 1 || len(call[taskList](t, e, "tasks", nil).Open) != 1 {
		t.Errorf("the good ones: %v", got)
	}
	call[any](t, e, "fetch", obj{"from": dateIn(500), "days": 7})
	if s := e.status(); s.Unread != 2*3+1+2 {
		t.Errorf("with days outside the window: %d", s.Unread)
	}
	e.state.Calendars[0].Subscription = nil
	answers := string(mustJSON(call[any](t, e, "calendar.import", obj{"id": "c", "data": base64.StdEncoding.EncodeToString([]byte("x"))}))) + string(mustJSON(e.state))
	for method, p := range map[string]obj{"calendar.subscribe": {"name": "Feed", "url": "https://x.example/a.ics"}, "calendar.refresh": {"id": "c2"}} {
		_, err := try[any](e, method, p)
		if codeOf(err) != "bad_link" {
			t.Errorf("%s: %v", method, err)
		}
		answers += err.Error()
	}
	if strings.Contains(answers, "SERVER WORDS") {
		t.Error("the server's own words are shown or kept")
	}
}

func TestLongListsAreRefused(t *testing.T) {
	for _, path := range []string{"/api/calendars", "/api/events", "/api/tasks"} {
		body := "[" + strings.Repeat("{},", maxListed) + "{}]"
		if path == "/api/tasks" {
			body = `{"tasks":` + body + `}`
		}
		e := accountEngine(t, fake{"GET " + path: says(200, body)})
		if _, err := try[any](e, "sync", nil); codeOf(err) != "too_large" || len(e.state.Events)+len(e.state.Tasks)+len(e.state.Calendars) != 0 {
			t.Errorf("%s: %v", path, err)
		}
	}
}

// Signing out ends what is on its way, also a file import that would wait for minutes.
func TestSigningOutEndsRequestsOnTheirWay(t *testing.T) {
	asked := make(chan struct{})
	e := accountEngine(t, fake{"POST /api/calendars/c/import": func(r *http.Request) (*http.Response, error) {
		close(asked)
		<-r.Context().Done()
		return nil, r.Context().Err()
	}})
	writable(e)
	done := make(chan error, 1)
	go func() {
		_, err := try[any](e, "calendar.import", obj{"id": "c", "data": base64.StdEncoding.EncodeToString([]byte("x"))})
		done <- err
	}()
	<-asked
	call[any](t, e, "signout", nil)
	select {
	case err := <-done:
		if codeOf(err) != "signed_out" && codeOf(err) != "offline" {
			t.Errorf("%v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the import goes on after signing out")
	}
	if e.session != nil || e.key != nil || e.state != nil || e.store != nil {
		t.Error("something of the account is still held")
	}
}

func TestSomeoneElseEndsTheLastSession(t *testing.T) {
	ended := make(chan string, 1)
	e := accountEngine(t, fake{"POST /api/auth/logout": func(r *http.Request) (*http.Response, error) {
		c, _ := r.Cookie(sessionCookie)
		ended <- c.Value
		return reply(r, 200, "{}"), nil
	}})
	enter(t, e, "alex")
	select {
	case got := <-ended:
		if got != "cookie-sam" {
			t.Errorf("%s was ended", got)
		}
	case <-time.After(10 * time.Second):
		t.Error("sam's session goes on")
	}
}

// The address in the keyring passes the same rules as a typed one, in exactly the checked spelling.
func TestResumeChecksTheAddress(t *testing.T) {
	origins := []string{"http://cal.example", "https://Cal.example", "cal.example", "https://cal.example/", "https://x@cal.example", "https://ｃal.example"}
	if hosted {
		origins = append(origins, "https://krotri.app", "https://calendar.krotri.app")
	}
	for _, origin := range append(origins, "https://cal.example") {
		e := New()
		call[any](t, e, "init", obj{"dir": t.TempDir(), "zone": "UTC"})
		_, err := try[any](e, "resume", obj{"secret": Secret{Session: &Session{Origin: origin, UserID: "u", Cookie: "c", CSRF: "x"}, StoreKey: newStoreKey()}})
		if (err == nil) != (origin == "https://cal.example") {
			t.Errorf("%s: %v", origin, err)
		}
	}
}

// inTheWay puts a folder where the offline copy is, so that deleting it fails.
func inTheWay(t *testing.T, e *Engine) {
	t.Helper()
	if err := errors.Join(os.Remove(e.store.path), os.MkdirAll(filepath.Join(e.store.path, "x"), 0o700)); err != nil {
		t.Fatal(err)
	}
}

func TestACopyThatCannotBeDeletedIsReported(t *testing.T) {
	e := accountEngine(t, fake{})
	inTheWay(t, e)
	if _, err := try[any](e, "signin", obj{"username": "alex", "persist": true}); codeOf(err) != "store" || e.status().Username != "sam" {
		t.Errorf("the next account: %v, %s is signed in", err, e.status().Username)
	}
	if _, err := try[any](e, "signout", nil); codeOf(err) != "store" || !e.status().SignedIn || e.status().Expired || e.status().Leaving {
		t.Errorf("signing out: %v %+v", err, e.status())
	}
	if _, err := try[any](e, "memory_only", nil); codeOf(err) != "store" || !e.status().MemoryOnly {
		t.Errorf("keeping nothing: %v %+v", err, e.status())
	}
}

// An answer to an invitation is for the time the person saw.
func TestAnAnswerIsForTheTimeThatWasShown(t *testing.T) {
	event := func(etag, hour string) string {
		return `{"calendar_id":"c","uid":"m","etag":"` + etag + `","title":"Meeting","editable":true,"my_status":"NEEDS-ACTION","zone":"UTC","start":"` + dateIn(1) + `T` + hour + `:00:00Z","end":"` + dateIn(1) + `T` + hour + `:30:00Z","series_start":"` + dateIn(1) + `T` + hour + `:00:00Z","series_end":"` + dateIn(1) + `T` + hour + `:30:00Z"}`
	}
	for _, c := range []struct {
		hour string
		sent []string
	}{{"09", []string{`"1"`, `"2"`}}, {"15", []string{`"1"`}}} {
		var sent []string
		now := event("1", "09")
		f := fake{
			"GET /api/calendars": says(200, `[{"id":"c","name":"Mine","role":"owner","components":["VEVENT"]}]`),
			"GET /api/events":    func(r *http.Request) (*http.Response, error) { return reply(r, 200, "["+now+"]"), nil },
			"POST /api/events/c/m/rsvp": func(r *http.Request) (*http.Response, error) {
				sent = append(sent, r.Header.Get("If-Match"))
				if r.Header.Get("If-Match") == `"1"` {
					return reply(r, 412, `{"code":"conflict"}`), nil
				}
				return reply(r, 200, `{"etag":"3"}`), nil
			}}
		e := accountEngine(t, f)
		call[any](t, e, "sync", nil)
		if _, err := try[any](e, "event.rsvp", obj{"calendar": "c", "uid": "m", "answer": "ACCEPTED", "etag": "0"}); codeOf(err) != "conflict" {
			t.Errorf("an old page: %v", err)
		}
		call[any](t, e, "event.rsvp", obj{"calendar": "c", "uid": "m", "answer": "ACCEPTED", "etag": "1"})
		now = event("2", c.hour)
		call[any](t, e, "sync", nil)
		if !slices.Equal(sent, c.sent) || len(e.state.Problems) != 2-len(c.sent) {
			t.Errorf("now at %s: sent with %v, problems %+v", c.hour, sent, e.state.Problems)
		}
	}
}
