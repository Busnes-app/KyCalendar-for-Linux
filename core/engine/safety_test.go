package engine

// Work a person did is never lost without a word: a full disk, a copy that does not open, a server whose
// answer is lost, a second copy of the app.

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// full makes the folder refuse new files, as a full disk does, until the returned function is called.
func full(t *testing.T, dir string) (free func()) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root writes anywhere")
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	free = func() { _ = os.Chmod(dir, 0o700) }
	t.Cleanup(free)
	return free
}

// restart is the same device after the app was closed or killed.
func restart(t *testing.T, e *Engine) *Engine {
	t.Helper()
	e.mu.Lock()
	secret := Secret{Session: e.session, StoreKey: bytes.Clone(e.key)}
	e.release()
	e.mu.Unlock()
	again := New()
	again.http, again.signIn, again.now = e.http, e.signIn, e.now
	call[any](t, again, "init", obj{"dir": e.dir, "zone": "UTC"})
	call[any](t, again, "resume", obj{"secret": secret})
	return again
}

// copies lists what is kept of any account.
func copies(t *testing.T, dir string) (names []string) {
	t.Helper()
	list, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range list {
		if strings.Contains(f.Name(), ".store") && !strings.HasSuffix(f.Name(), permitMark) {
			names = append(names, f.Name())
		}
	}
	return names
}

// sayOf is what the person says to a question, seeing all that it shows: the first one is it, or none is.
func sayOf(t *testing.T, e *Engine, u Unclear, same bool) {
	t.Helper()
	p := obj{"id": u.ID, "same": same}
	seen := []string{}
	for _, like := range u.Like {
		seen = append(seen, like.UID)
	}
	if p["seen"] = seen; same && len(seen) > 0 {
		p["uid"] = seen[0]
	}
	call[any](t, e, "unclear.answer", p)
}

func onDisk(t *testing.T, e *Engine) *State {
	t.Helper()
	st, err := e.store.load()
	if err != nil || st == nil {
		t.Fatalf("the copy does not open: %v", err)
	}
	return st
}

// Every change a person makes is on the disk before the answer, or the answer is no and nothing changed.
func TestYesMeansOnTheDisk(t *testing.T) {
	e := accountEngine(t, fake{})
	writable(e)
	day := func(title string) Event {
		return Event{CalendarID: "c", UID: title, ETag: "1", Title: title, Editable: true, MyStatus: "NEEDS-ACTION", Zone: "UTC",
			Start: dateIn(1) + "T09:00:00Z", End: dateIn(1) + "T10:00:00Z"}
	}
	e.state.WindowFrom, e.state.WindowTo = e.now().Add(-windowBack), e.now().Add(windowAhead)
	e.state.Events = []Event{day("a"), day("b")}
	e.state.Tasks = []Task{{CalendarID: "c", UID: "t", ETag: "1", Title: "Task", Editable: true}}
	e.state.Problems = []Problem{{ID: 900, Kind: "event.create", Title: "Refused"}, {ID: 901, Kind: "event.create"}}
	draft := call[map[string]string](t, e, "event.save", obj{"calendar": "c", "fields": timed("Waits", 1, 9)})["uid"]
	ref := obj{"calendar": "c", "uid": "a", "scope": "all"}
	form := call[Form](t, e, "event.edit", ref)
	for _, c := range []struct {
		method string
		p      obj
	}{
		{"event.save", obj{"calendar": "c", "fields": timed("New", 1, 9), "problem": 900}},
		{"event.save", with(ref, "fields", timed("Changed", 1, 9), "base", form)},
		{"event.delete", with(ref, "etag", "1")},
		{"event.delete", obj{"calendar": "c", "uid": draft, "scope": "all"}},
		{"event.rsvp", obj{"calendar": "c", "uid": "b", "etag": "1", "answer": "ACCEPTED"}},
		{"task.save", obj{"calendar": "c", "fields": obj{"title": "New"}}},
		{"task.save", obj{"calendar": "c", "uid": "t", "fields": obj{"notes": "x"}, "base": e.state.Tasks[0]}},
		{"task.delete", obj{"calendar": "c", "uid": "t", "etag": "1"}},
		{"problem.dismiss", obj{"id": 901}},
		{"calendar.show", obj{"id": "c", "visible": false}},
	} {
		was := string(mustJSON(e.state))
		free := full(t, e.dir)
		_, err := try[any](e, c.method, c.p)
		if codeOf(err) != "not_saved" || string(mustJSON(e.state)) != was || !e.status().SaveFailed {
			t.Errorf("%s on a full disk: %v", c.method, err)
		}
		free()
		if _, err := try[any](e, c.method, c.p); err != nil || string(mustJSON(onDisk(t, e))) != string(mustJSON(e.state)) || string(mustJSON(e.state)) == was {
			t.Errorf("%s with room again: %v", c.method, err)
		}
		if e.status().SaveFailed {
			t.Errorf("%s: the warning stays", c.method)
		}
	}
}

// The edit that answers a refused change takes its place in one step.
func TestARefusedChangeGoesOnlyWithItsSuccessor(t *testing.T) {
	e := accountEngine(t, fake{})
	writable(e)
	e.state.Problems = []Problem{{ID: 900, Kind: "event.create"}, {ID: 901, Kind: "task.create"}}
	call[any](t, e, "event.save", obj{"calendar": "c", "fields": timed("New", 1, 9), "problem": 900})
	call[any](t, e, "task.save", obj{"calendar": "c", "fields": obj{"title": "New"}, "problem": 901})
	if st := onDisk(t, e); len(st.Problems) != 0 || len(st.Outbox) != 2 {
		t.Errorf("%+v", st)
	}
}

// The server's yes and no take a change out of the queue only when that can be written down.
func TestAnAnswerCountsWhenItIsWrittenDown(t *testing.T) {
	for _, no := range []bool{false, true} {
		var free func()
		posts := 0
		var e *Engine
		e = accountEngine(t, fake{"POST /api/calendars/c/events": func(r *http.Request) (*http.Response, error) {
			posts++
			if posts == 1 {
				free = full(t, e.dir) // the disk fills up while the request is on its way
			}
			if no {
				return reply(r, 403, "{}"), nil
			}
			return reply(r, 201, `{"uid":"srv","etag":"1"}`), nil
		}})
		writable(e)
		call[any](t, e, "event.save", obj{"calendar": "c", "fields": timed("Once", 1, 9)})
		if _, err := try[any](e, "sync", nil); codeOf(err) != "not_saved" {
			t.Errorf("no=%v: %v", no, err)
		}
		if len(e.state.Outbox) != 1 || len(e.state.Problems) != 0 {
			t.Fatalf("no=%v: %+v", no, e.state)
		}
		free()
		if st := onDisk(t, e); len(st.Outbox) != 1 || !st.Outbox[0].Uncertain {
			t.Errorf("no=%v: a kill now would send it again: %+v", no, st.Outbox)
		}
		call[any](t, e, "sync", nil)
		if want := map[bool]int{false: 1, true: 2}[no]; posts != want {
			t.Errorf("no=%v: sent %d times", no, posts)
		}
		if st := onDisk(t, e); len(st.Outbox) != 0 || len(st.Problems) == 1 != no {
			t.Errorf("no=%v: %+v", no, st)
		}
	}
}

// A new item is never sent before the try is written down.
func TestATryIsWrittenDownFirst(t *testing.T) {
	posts := 0
	var e *Engine
	e = accountEngine(t, fake{"POST /api/calendars/c/events": func(r *http.Request) (*http.Response, error) {
		posts++
		if st := onDisk(t, e); !st.Outbox[0].Uncertain || st.Outbox[0].Sent.IsZero() {
			t.Error("a kill now would send it again")
		}
		return reply(r, 201, `{"uid":"srv","etag":"1"}`), nil
	}})
	writable(e)
	call[any](t, e, "event.save", obj{"calendar": "c", "fields": timed("Once", 1, 9)})
	free := full(t, e.dir)
	if _, err := try[any](e, "sync", nil); codeOf(err) != "not_saved" || posts != 0 {
		t.Errorf("on a full disk: %v, sent %d times", err, posts)
	}
	free()
	call[any](t, e, "sync", nil)
	if posts != 1 || len(e.state.Outbox) != 0 {
		t.Errorf("sent %d times, %d wait", posts, len(e.state.Outbox))
	}
}

// A copy that does not open is never written over. Damage and another key put it aside; an error that may
// pass changes nothing.
func TestAnUnreadableCopyIsNeverWrittenOver(t *testing.T) {
	small(t)
	fresh := func() (*Engine, []byte) {
		e := accountEngine(t, fake{})
		writable(e)
		call[any](t, e, "event.save", obj{"calendar": "c", "fields": timed("Never sent", 1, 9)})
		raw, err := os.ReadFile(e.store.path)
		if err != nil {
			t.Fatal(err)
		}
		return e, raw
	}
	resume := func(e *Engine, key []byte) (*Engine, error) {
		e.release()
		again := New()
		call[any](t, again, "init", obj{"dir": e.dir, "zone": "UTC"})
		_, err := try[any](again, "resume", obj{"secret": Secret{Session: e.session, StoreKey: key}})
		return again, err
	}
	for name, spoil := range map[string]func(e *Engine, key []byte){
		"another key": func(_ *Engine, key []byte) { key[0] ^= 1 },
		"damage":      func(e *Engine, _ []byte) { flip(t, e.store.path) },
		"cut short":   func(e *Engine, _ []byte) { _ = os.Truncate(e.store.path, 30) },
		"far too big": func(e *Engine, _ []byte) { _ = os.Truncate(e.store.path, maxStore+1) },
	} {
		e, _ := fresh()
		key := bytes.Clone(e.key)
		spoil(e, key)
		before, _ := os.Stat(e.store.path)
		again, err := resume(e, key)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		files := again.store.aside()
		if len(files) != 1 || again.status().Aside != 1 {
			t.Fatalf("%s: put aside %v, told %d", name, files, again.status().Aside)
		}
		if after, err := os.Stat(files[0]); err != nil || !os.SameFile(before, after) || after.Size() != before.Size() {
			t.Errorf("%s: the file is another one: %v", name, err)
		}
		// It is said until the person has seen it, also after a restart.
		if again = restart(t, again); again.status().Aside != 1 {
			t.Errorf("%s: forgotten after a restart", name)
		}
		call[any](t, again, "aside.seen", nil)
		if again = restart(t, again); again.status().Aside != 0 || len(again.store.aside()) != 1 {
			t.Errorf("%s: %d said again, %d kept", name, again.status().Aside, len(again.store.aside()))
		}
		call[any](t, again, "signout", nil)
		call[any](t, again, "leaving", obj{"on": false})
		if left, _ := os.ReadDir(e.dir); len(left) != 0 {
			t.Errorf("%s: signing out left %v", name, left)
		}
	}

	e, raw := fresh()
	real := readFile
	t.Cleanup(func() { readFile = real })
	tries := 0
	readFile = func(*os.File) ([]byte, error) { tries++; return nil, syscall.EIO }
	again, err := resume(e, e.key)
	if codeOf(err) != "store" || tries != 3 || again.status().SignedIn {
		t.Errorf("a read error: %v after %d tries", err, tries)
	}
	if now, _ := os.ReadFile(e.store.path); !bytes.Equal(now, raw) || len(e.store.aside()) != 0 {
		t.Error("a read error changed the copy")
	}
	readFile = func(f *os.File) ([]byte, error) { // it passes
		if tries++; tries < 6 {
			return nil, syscall.EIO
		}
		return real(f)
	}
	if again, err = resume(again.with(e), e.key); err != nil || len(again.state.Outbox) != 1 {
		t.Errorf("when it passes: %v", err)
	}

	// No room for another name: nothing goes on.
	e, _ = fresh()
	flip(t, e.store.path)
	raw, _ = os.ReadFile(e.store.path)
	free := full(t, e.dir)
	readFile = real
	if again, err = resume(e, e.key); codeOf(err) != "store" && codeOf(err) != "folder" || again.status().SignedIn {
		t.Errorf("it could not be put aside: %v", err)
	}
	free()
	if now, _ := os.ReadFile(e.store.path); !bytes.Equal(now, raw) {
		t.Error("it was written over")
	}
}

// with lends the account of another engine to one that did not get in.
func (e *Engine) with(o *Engine) *Engine { e.session = o.session; return e }

func flip(t *testing.T, path string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)-1] ^= 1
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestTheFolderIsOneProcesssOwn(t *testing.T) {
	base := t.TempDir()
	first, second := New(), New()
	call[any](t, first, "init", obj{"dir": filepath.Join(base, "a"), "zone": "UTC"})
	call[any](t, first, "init", obj{"dir": filepath.Join(base, "a"), "zone": "UTC"}) // its own does not stand in its way
	if _, err := try[any](second, "init", obj{"dir": filepath.Join(base, "a"), "zone": "UTC"}); codeOf(err) != "running" {
		t.Errorf("a second copy of the app: %v", err)
	}
	first.release()
	call[any](t, second, "init", obj{"dir": filepath.Join(base, "a"), "zone": "UTC"})
	open := filepath.Join(base, "open")
	if err := errors.Join(os.Mkdir(open, 0o700), os.Chmod(open, 0o777)); err != nil {
		t.Fatal(err)
	}
	if _, err := try[any](New(), "init", obj{"dir": filepath.Join(open, "data"), "zone": "UTC"}); codeOf(err) != "folder" {
		t.Errorf("a folder in one that everybody may write to: %v", err)
	}
}

// proxied stores what is posted and then answers as told.
func proxied(answer func(r *http.Request) (*http.Response, error), stored *[]string, item func(uid string) string) fake {
	return fake{
		"GET /api/calendars": says(200, `[{"id":"c","name":"Mine","role":"owner","components":["VEVENT","VTODO"]}]`),
		"GET /api/events": func(r *http.Request) (*http.Response, error) {
			var out []string
			for _, uid := range *stored {
				out = append(out, item(uid))
			}
			return reply(r, 200, "["+strings.Join(out, ",")+"]"), nil
		},
		"POST /api/calendars/c/events": func(r *http.Request) (*http.Response, error) {
			httptrace.ContextClientTrace(r.Context()).GotConn(httptrace.GotConnInfo{})
			return answer(r)
		},
	}
}

func alike(title string) func(string) string {
	return func(uid string) string {
		at := dateIn(1)
		return `{"calendar_id":"c","uid":"` + uid + `","etag":"7","title":"` + title + `","editable":true,"zone":"UTC","start":"` + at + `T09:00:00Z","end":"` + at + `T09:30:00Z","series_start":"` + at + `T09:00:00Z","series_end":"` + at + `T09:30:00Z"}`
	}
}

// The server gives no way to know an own item again. So after an unclear answer nothing is sent twice and
// nothing is taken for ours: the person says which it is.
func TestAnUnclearAnswerIsAskedAbout(t *testing.T) {
	for name, answer := range map[string]func(*http.Request) (*http.Response, error){
		"a proxy's 502":   says(502, "<html>"),
		"a 500":           says(500, "{}"),
		"a 503":           says(503, "{}"),
		"a lost answer":   func(*http.Request) (*http.Response, error) { return nil, io.ErrUnexpectedEOF },
		"a page":          says(200, "<html>"),
		"an empty answer": says(200, "{}"),
	} {
		for _, same := range []bool{true, false} {
			var stored []string
			posts := 0
			lost := answer
			e := accountEngine(t, proxied(func(r *http.Request) (*http.Response, error) {
				posts++
				if stored = append(stored, "srv"+string(rune('0'+posts))); posts > 1 {
					return reply(r, 201, `{"uid":"srv2","etag":"8"}`), nil
				}
				return lost(r)
			}, &stored, alike("Lunch")))
			now := time.Now()
			e.now = func() time.Time { return now }
			writable(e)
			uid := call[map[string]string](t, e, "event.save", obj{"calendar": "c", "fields": timed("Lunch", 1, 9)})["uid"]
			save(t, e, obj{"calendar": "c", "uid": uid, "scope": "all"}, func(f *Fields) { f.Location = "Later" })
			call[any](t, e, "event.save", obj{"calendar": "c", "fields": timed("Lunch", 1, 9)}) // another one, which the person meant
			e.state.Outbox = e.state.Outbox[:2]
			_, _ = try[any](e, "sync", nil)
			_, _ = try[any](e, "sync", nil) // the first request may still be at work: it waits
			if posts != 1 || len(e.status().Unclear) != 0 {
				t.Fatalf("%s: at once: sent %d times, asks %+v", name, posts, e.status().Unclear)
			}
			e = restart(t, e)
			now = now.Add(settleTime + time.Second)
			_, _ = try[any](e, "sync", nil)
			asks := e.status().Unclear
			if posts != 1 || len(asks) != 1 || len(asks[0].Like) != 1 || asks[0].Like[0].UID != "srv1" || e.status().Pending != 2 {
				t.Fatalf("%s: sent %d times, asks %+v", name, posts, asks)
			}
			if e = restart(t, e); len(e.status().Unclear) != 1 {
				t.Fatalf("%s: the question is gone after a restart", name)
			}
			free := full(t, e.dir)
			if _, err := try[any](e, "unclear.answer", obj{"id": asks[0].ID, "same": same, "uid": map[bool]string{true: "srv1"}[same], "seen": []string{"srv1"}}); codeOf(err) != "not_saved" || len(e.status().Unclear) != 1 {
				t.Errorf("%s: answered on a full disk: %v", name, err)
			}
			free()
			sayOf(t, e, asks[0], same)
			var put string
			f := e.http.Transport.(fake)
			for _, uid := range []string{"srv1", "srv2"} {
				f["PUT /api/events/c/"+uid] = func(r *http.Request) (*http.Response, error) {
					put = uid + r.Header.Get("If-Match")
					return reply(r, 200, `{"etag":"9"}`), nil
				}
			}
			call[any](t, e, "sync", nil)
			want, sent := `srv1"7"`, 1
			if !same {
				want, sent = `srv2"8"`, 2
			}
			if posts != sent || put != want || len(e.state.Outbox) != 0 {
				t.Errorf("%s, same=%v: sent %d times, the later change went to %s, %d wait", name, same, posts, put, len(e.state.Outbox))
			}
		}
	}
}

// Two unclear answers in a row, for an event outside the days kept offline: the one the person said no to is not
// asked about again.
func TestANoIsRemembered(t *testing.T) {
	var stored []string
	e := accountEngine(t, proxied(func(r *http.Request) (*http.Response, error) {
		stored = append(stored, "srv"+string(rune('1'+len(stored))))
		return reply(r, 502, ""), nil
	}, &stored, alike("Lunch")))
	now := time.Now()
	e.now = func() time.Time { return now }
	writable(e)
	call[any](t, e, "event.save", obj{"calendar": "c", "fields": timed("Lunch", 1, 9)})
	for _, want := range []string{"srv1", "srv2"} {
		_, _ = try[any](e, "sync", nil)
		now = now.Add(settleTime + time.Second)
		_, _ = try[any](e, "sync", nil)
		asks := e.status().Unclear
		if len(asks) != 1 || len(asks[0].Like) != 1 || asks[0].Like[0].UID != want {
			t.Fatalf("asked %+v, want %s", asks, want)
		}
		e.state.Events = nil
		sayOf(t, e, asks[0], false)
	}
}

// While one new item waits for its answer, everything that does not build on it is sent.
func TestAQuestionHoldsUpNothingElse(t *testing.T) {
	stored := []string{}
	posts := 0
	e := accountEngine(t, proxied(func(r *http.Request) (*http.Response, error) {
		posts++
		stored = append(stored, "srv")
		return reply(r, 502, ""), nil
	}, &stored, alike("Lunch")))
	f := e.http.Transport.(fake)
	var tasks []string
	f["POST /api/calendars/c/tasks"] = func(r *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(r.Body)
		tasks = append(tasks, string(raw))
		if len(tasks) == 1 {
			return reply(r, 502, ""), nil
		}
		return reply(r, 201, `{"uid":"t2","etag":"1"}`), nil
	}
	f["GET /api/tasks"] = says(200, `{"tasks":[{"calendar_id":"c","uid":"t1","title":"Trip"}]}`)
	now := time.Now()
	e.now = func() time.Time { return now }
	writable(e)
	call[any](t, e, "event.save", obj{"calendar": "c", "fields": timed("Lunch", 1, 9)})
	trip := call[map[string]string](t, e, "task.save", obj{"calendar": "c", "fields": obj{"title": "Trip"}})["uid"]
	call[any](t, e, "task.save", obj{"calendar": "c", "fields": obj{"title": "Step", "parent": trip}})
	call[any](t, e, "task.save", obj{"calendar": "c", "fields": obj{"title": "Shopping"}})
	for range 4 {
		_, _ = try[any](e, "sync", nil)
		now = now.Add(2 * time.Minute)
	}
	if posts != 1 || len(tasks) != 2 || !strings.Contains(tasks[1], "Shopping") || len(e.status().Unclear) != 2 || len(e.state.Outbox) != 3 {
		t.Fatalf("events %d, tasks %v, asks %+v", posts, tasks, e.status().Unclear)
	}
	for _, u := range e.status().Unclear {
		sayOf(t, e, u, true)
	}
	call[any](t, e, "sync", nil)
	if len(tasks) != 3 || !strings.Contains(tasks[2], `"parent":"t1"`) || len(e.state.Outbox) != 0 {
		t.Errorf("the step: %v, %d wait", tasks, len(e.state.Outbox))
	}
}

// After an unclear answer nothing is sent again without the person's word, also when the server's list has
// nothing like it: the list may be old. What never left the device is sent at once.
func TestNothingIsSentAgainWithoutAYes(t *testing.T) {
	for name, left := range map[string]bool{"unclear": true, "never reached": false} {
		for _, kind := range []string{"event", "task"} {
			posts := 0
			post := func(r *http.Request) (*http.Response, error) {
				if posts++; posts > 1 {
					return reply(r, 201, `{"uid":"srv","etag":"1"}`), nil
				}
				if left {
					return reply(r, 502, ""), nil
				}
				return nil, errors.New("no route")
			}
			e := accountEngine(t, fake{"POST /api/calendars/c/events": post, "POST /api/calendars/c/tasks": post,
				"GET /api/calendars": says(200, `[{"id":"c","name":"Mine","role":"owner","components":["VEVENT","VTODO"]}]`)})
			now := time.Now()
			e.now = func() time.Time { return now }
			writable(e)
			fields := timed("Lunch", 1, 9)
			if kind == "task" {
				fields = obj{"title": "Lunch"}
			}
			call[any](t, e, kind+".save", obj{"calendar": "c", "fields": fields})
			_, _ = try[any](e, "sync", nil)
			if !left {
				call[any](t, e, "sync", nil)
				if posts != 2 || len(e.state.Outbox) != 0 {
					t.Errorf("%s %s: sent %d times, %d wait", name, kind, posts, len(e.state.Outbox))
				}
				continue
			}
			for range 3 {
				now = now.Add(24 * time.Hour)
				call[any](t, e, "sync", nil)
				e = restart(t, e)
			}
			asks := e.status().Unclear
			if posts != 1 || len(asks) != 1 || len(asks[0].Like) != 0 || asks[0].Hidden || asks[0].Title != "Lunch" || len(e.state.Outbox) != 1 {
				t.Fatalf("%s: sent %d times, asks %+v", kind, posts, asks)
			}
			sayOf(t, e, asks[0], false)
			call[any](t, e, "sync", nil)
			if posts != 2 || len(e.state.Outbox) != 0 {
				t.Errorf("%s: after the yes: sent %d times, %d wait", kind, posts, len(e.state.Outbox))
			}
		}
	}
	// An entry that cannot be read may be the one: the person is asked.
	posts := 0
	e := accountEngine(t, fake{"POST /api/calendars/c/events": func(r *http.Request) (*http.Response, error) { posts++; return reply(r, 502, ""), nil },
		"GET /api/events": says(200, `[{"calendar_id":"c","uid":"new","start":"soon"}]`)})
	now := time.Now()
	e.now = func() time.Time { return now }
	writable(e)
	uid := call[map[string]string](t, e, "event.save", obj{"calendar": "c", "fields": timed("Lunch", 1, 9)})["uid"]
	save(t, e, obj{"calendar": "c", "uid": uid, "scope": "all"}, func(f *Fields) { f.Location = "Later" })
	_, _ = try[any](e, "sync", nil)
	now = now.Add(settleTime + time.Second)
	_, _ = try[any](e, "sync", nil)
	asks := e.status().Unclear
	if posts != 1 || len(asks) != 1 || len(asks[0].Like) != 0 || !asks[0].Hidden {
		t.Fatalf("sent %d times, asks %+v", posts, asks)
	}
	sayOf(t, e, asks[0], true)
	if len(e.state.Outbox) != 0 || len(e.state.Problems) != 1 || e.state.Problems[0].Fields.Location != "Later" {
		t.Errorf("the later change is gone without a word: %+v", e.state.Problems)
	}
}

// What the server's list shows is looked up again as long as the question is open, and an answer counts only for
// what the person has seen.
func TestAQuestionKeepsUpWithTheServer(t *testing.T) {
	stored := []string{}
	posts := 0
	e := accountEngine(t, proxied(func(r *http.Request) (*http.Response, error) { posts++; return reply(r, 502, ""), nil }, &stored, alike("Lunch")))
	now := time.Now()
	e.now = func() time.Time { return now }
	writable(e)
	call[any](t, e, "event.save", obj{"calendar": "c", "fields": timed("Lunch", 1, 9)})
	_, _ = try[any](e, "sync", nil)
	now = now.Add(2 * settleTime)
	call[any](t, e, "sync", nil)
	before := e.status().Unclear[0]
	stored = append(stored, "late")
	call[any](t, e, "sync", nil)
	if like := e.status().Unclear[0].Like; len(before.Like) != 0 || len(like) != 1 || like[0].UID != "late" {
		t.Fatalf("shows %+v", like)
	}
	if _, err := try[any](e, "unclear.answer", obj{"id": before.ID, "same": false, "seen": []string{}}); codeOf(err) != "look_again" || len(e.status().Unclear) != 1 {
		t.Errorf("a no to a list nobody has seen: %v", err)
	}
	if _, err := try[any](e, "unclear.answer", obj{"id": before.ID, "same": true, "uid": "gone"}); codeOf(err) != "look_again" || posts != 1 {
		t.Errorf("a yes to one that is not there: %v", err)
	}
	sayOf(t, e, e.status().Unclear[0], true)
	if len(e.state.Outbox) != 0 {
		t.Error("it still waits")
	}
}

// An entry that cannot be read is counted, and what was known of it stays. One that is simply not listed
// any more was deleted elsewhere.
func TestAnUnreadableEntryKeepsItsOlderCopy(t *testing.T) {
	event := func(uid, rid string) string {
		return `{"calendar_id":"c","uid":"` + uid + `","recurrence_id":"` + rid + `","title":"` + uid + rid + `","start":"` + dateIn(1) + `T09:00:00Z","end":"` + dateIn(1) + `T10:00:00Z"}`
	}
	task := func(uid string) string { return `{"calendar_id":"c","uid":"` + uid + `","title":"` + uid + `"}` }
	cal := func(id string) string { return `{"id":"` + id + `","name":"` + id + `"}` }
	for name, c := range map[string]struct {
		events, tasks, cals string
		unread              int
		want                string
	}{
		"named": {event("a", "") + `,{"calendar_id":"c","uid":"b","start":"soon"},{"calendar_id":"c","uid":"s","recurrence_id":"1","end":7}`,
			task("t1") + `,{"calendar_id":"c","uid":"t2","title":7}`, cal("c") + `,{"id":"d","name":7}`, 4, "a b* s1* | t1 t2* | c d"},
		"nameless": {event("a", "") + `,null`, task("t1") + `,{"uid":7}`, cal("c") + `,7`, 3, "a b* s1* s2* | t1 t2* | c d"},
		"deleted":  {event("a", ""), task("t1"), cal("c"), 0, "a | t1 | c"},
	} {
		f := fake{
			"GET /api/events":    says(200, "["+strings.Join([]string{event("a", ""), event("b", ""), event("s", "1"), event("s", "2")}, ",")+"]"),
			"GET /api/tasks":     says(200, `{"tasks":[`+task("t1")+","+task("t2")+`]}`),
			"GET /api/calendars": says(200, "["+cal("c")+","+cal("d")+"]"),
		}
		e := accountEngine(t, f)
		call[any](t, e, "sync", nil)
		call[any](t, e, "fetch", obj{"from": dateIn(500), "days": 7})
		f["GET /api/events"], f["GET /api/tasks"], f["GET /api/calendars"] = says(200, "["+c.events+"]"), says(200, `{"tasks":[`+c.tasks+`]}`), says(200, "["+c.cals+"]")
		month := func() (n int) {
			for _, m := range e.extra {
				n += len(m.Events)
			}
			return n
		}
		call[any](t, e, "fetch", obj{"from": dateIn(500), "days": 7})
		if want := strings.Count(strings.Split(c.want, "|")[0], " "); month() != max(1, want) {
			t.Errorf("%s: %d in the fetched days", name, month())
		}
		for range 2 { // and not only once
			call[any](t, e, "sync", nil)
			mark := func(stale bool) string { return map[bool]string{true: "* ", false: " "}[stale] }
			got := ""
			for _, ev := range e.state.Events {
				got += ev.Title + mark(ev.Stale)
			}
			got += "| "
			for _, x := range e.state.Tasks {
				got += x.Title + mark(x.Stale)
			}
			got += "| "
			for _, x := range e.state.Calendars {
				got += x.ID + " "
			}
			if strings.TrimSpace(got) != c.want || e.status().Unread != c.unread {
				t.Errorf("%s: %q, %d unread; want %q, %d", name, got, e.status().Unread, c.want, c.unread)
			}
		}
	}
}

// A change never goes over a server's version that cannot be read.
func TestNothingGoesOverAnUnreadableVersion(t *testing.T) {
	writes := 0
	counts := func(status int) func(*http.Request) (*http.Response, error) {
		return func(r *http.Request) (*http.Response, error) { writes++; return reply(r, status, "{}"), nil }
	}
	e := accountEngine(t, fake{
		"GET /api/events": says(200, `[{"calendar_id":"c","uid":"a","start":"soon"}]`), "PUT /api/events/c/a": counts(412),
		"GET /api/tasks": says(200, `{"tasks":[{"calendar_id":"c","uid":"t","title":7}]}`), "PATCH /api/tasks/c/t": counts(412),
		"GET /api/calendars": says(200, `[{"id":"c","name":7}]`), "PATCH /api/calendars/c": counts(200)})
	writable(e)
	e.state.WindowFrom, e.state.WindowTo = e.now().Add(-windowBack), e.now().Add(windowAhead)
	e.state.Events = []Event{{CalendarID: "c", UID: "a", ETag: "1", Title: "a", Editable: true, Start: dateIn(1) + "T09:00:00Z", End: dateIn(1) + "T10:00:00Z"}}
	e.state.Tasks = []Task{{CalendarID: "c", UID: "t", ETag: "1", Title: "t", Editable: true}}
	if _, err := try[any](e, "calendar.update", obj{"id": "c", "name": "New", "was": obj{"name": "Mine"}}); codeOf(err) != "conflict" || writes != 0 {
		t.Errorf("a calendar: %v, %d writes", err, writes)
	}
	save(t, e, obj{"calendar": "c", "uid": "a", "scope": "all"}, func(f *Fields) { f.Title = "Mine" })
	call[any](t, e, "task.save", obj{"calendar": "c", "uid": "t", "fields": obj{"title": "Mine"}, "base": e.state.Tasks[0]})
	call[any](t, e, "sync", nil)
	if p := e.state.Problems; writes != 2 || len(p) != 2 || p[0].UID != "a" || p[1].UID != "t" || !strings.Contains(p[0].Message+p[1].Message, "could not be read") {
		t.Errorf("%d writes, %+v", writes, p)
	}
}

// An ended session closes the account until the next sign-in, on the disk too, whatever ended it. Unsent
// work stays, and no reason is claimed.
func TestARefusalHoldsAfterARestart(t *testing.T) {
	status := 401
	stored := []string{}
	posts := 0
	f := proxied(func(r *http.Request) (*http.Response, error) {
		if status != 200 {
			return reply(r, status, `{"error":"account disabled by admin"}`), nil
		}
		posts++
		return reply(r, 201, `{"uid":"srv","etag":"1"}`), nil
	}, &stored, alike("x"))
	e := accountEngine(t, f)
	writable(e)
	e.state.Events = []Event{{CalendarID: "c", UID: "a", Title: "SECRET", Start: dateIn(1) + "T09:00:00Z", End: dateIn(1) + "T10:00:00Z"}}
	e.state.Problems = []Problem{{ID: 900, Kind: "event.create", Title: "SECRET", Message: "No."}}
	call[any](t, e, "event.save", obj{"calendar": "c", "fields": timed("Unsent", 1, 9)})
	call[any](t, e, "sync", nil)
	for range 2 {
		s := e.status()
		if !s.Expired || s.Pending != 2 || s.Username != "sam" || strings.Contains(string(mustJSON(s)), "SECRET") || len(s.Calendars) != 0 {
			t.Errorf("%+v", s)
		}
		for method, p := range map[string]obj{"view": {"from": dateIn(1), "days": 1}, "tasks": nil, "invitations": nil, "event.edit": {"calendar": "c", "uid": "a"},
			"event.save": {"calendar": "c", "fields": timed("More", 1, 9)}, "task.save": {"calendar": "c", "fields": obj{"title": "More"}}, "calendar.show": {"id": "c"},
			"problem.dismiss": {"id": 900}, "event.delete": {"calendar": "c", "uid": "a"}, "calendar.update": {"id": "c", "name": "x"}} {
			if _, err := try[any](e, method, p); codeOf(err) != "signed_out" || strings.Contains(err.Error(), "admin") {
				t.Errorf("%s: %v", method, err)
			}
		}
		if a := call[[]Alert](t, e, "reminders", obj{"lead": 10_000}); len(a) != 0 {
			t.Errorf("reminders: %+v", a)
		}
		if !onDisk(t, e).Ended {
			t.Error("the refusal is not on the disk")
		}
		status = 200 // the old session would do again: it is not even tried
		e = restart(t, e)
		call[any](t, e, "sync", nil)
	}
	if posts != 0 {
		t.Error("something was sent with the ended session")
	}
	enter(t, e, "sam")
	call[any](t, e, "sync", nil)
	if posts != 1 || e.status().Expired || len(e.status().Problems) != 1 || onDisk(t, e).Ended {
		t.Errorf("after signing in: sent %d times, %+v", posts, e.status())
	}
}

// A kept account opens, and its waiting changes go out, only when the server names that account's own user.
func TestARecoveredSessionIsCheckedForItsAccount(t *testing.T) {
	const me = `{"authenticated":true,"user":{"id":"%s"}}`
	for name, c := range map[string]struct {
		me    string
		opens bool
		ends  bool
	}{
		"the same user": {fmt.Sprintf(me, "id-sam"), true, false},
		"another user":  {fmt.Sprintf(me, "id-alex"), false, true},
		"nobody":        {`{"authenticated":false}`, false, true},
		"no name":       {`{"authenticated":true}`, false, false},
	} {
		for _, asking := range []bool{true, false} { // before the copy opens, and after a lost CSRF token
			var reads, posts int
			read := func(r *http.Request) (*http.Response, error) { reads++; return reply(r, 200, "[]"), nil }
			e := accountEngine(t, fake{
				"GET /api/auth/me":   func(r *http.Request) (*http.Response, error) { return reply(r, 200, c.me, "ky_csrf=new; Path=/"), nil },
				"GET /api/calendars": read, "GET /api/events": read,
				"POST /api/calendars/c/events": func(r *http.Request) (*http.Response, error) {
					if r.Header.Get(csrfHeader) != "new" {
						return reply(r, 403, `{"code":"csrf_failed"}`), nil
					}
					posts++
					return reply(r, 201, `{"uid":"srv","etag":"1"}`), nil
				}})
			writable(e)
			e.state.Events = []Event{{CalendarID: "c", UID: "a", Title: "KEPT", Start: dateIn(1) + "T09:00:00Z", End: dateIn(1) + "T10:00:00Z"}}
			call[any](t, e, "event.save", obj{"calendar": "c", "fields": timed("Unsent", 1, 9)})
			if asking {
				if err := e.store.forbid(); err != nil {
					t.Fatal(err)
				}
				if e = restart(t, e); !e.status().Unconfirmed {
					t.Fatal("the copy opened without being asked about")
				}
			}
			_, _ = try[any](e, "sync", nil)
			s := e.status()
			if posts == 1 != c.opens || reads > 0 != c.opens || (s.Expired && !s.Unconfirmed) != c.ends || s.Pending == 0 != c.opens {
				t.Errorf("%s, asking %v: sent %d, read %d, %+v", name, asking, posts, reads, s)
			}
			if !c.opens && (asking || c.ends) {
				if _, err := try[any](e, "view", obj{"from": dateIn(1), "days": 1}); codeOf(err) != "signed_out" {
					t.Errorf("%s, asking %v: the copy is open: %v", name, asking, err)
				}
			}
			if !c.opens && len(onDisk(t, e).Outbox) != 1 {
				t.Errorf("%s, asking %v: the unsent change is gone", name, asking)
			}
			if e = restart(t, e); c.ends && (!e.status().Expired || e.status().Unconfirmed) {
				t.Errorf("%s, asking %v: open again after a restart", name, asking)
			}
		}
	}
}

// A change a full server has no room for stays, the person hears why, and what makes room still goes out.
func TestAFullServerHoldsUpNothingElse(t *testing.T) {
	full, reads, puts, deletes := true, 0, 0, 0
	at := dateIn(1)
	list := `{"calendar_id":"c","uid":"%s","etag":"1","title":"%s","editable":true,"zone":"UTC","start":"` + at + `T09:00:00Z","end":"` + at + `T09:30:00Z","series_start":"` + at + `T09:00:00Z","series_end":"` + at + `T09:30:00Z"}`
	e := accountEngine(t, fake{
		"GET /api/events": func(r *http.Request) (*http.Response, error) {
			reads++
			return reply(r, 200, "["+fmt.Sprintf(list, "a", "Notes")+","+fmt.Sprintf(list, "b", "Old")+"]"), nil
		},
		"GET /api/calendars": says(200, `[{"id":"c","name":"Mine","role":"owner","components":["VEVENT"]}]`),
		"PUT /api/events/c/a": func(r *http.Request) (*http.Response, error) {
			if puts++; full {
				return reply(r, 507, `{"code":"quota"}`), nil
			}
			return reply(r, 200, `{"etag":"2"}`), nil
		},
		"DELETE /api/events/c/b": func(r *http.Request) (*http.Response, error) { deletes++; return reply(r, 204, ""), nil },
	})
	call[any](t, e, "sync", nil)
	save(t, e, obj{"calendar": "c", "uid": "a", "scope": "all"}, func(f *Fields) { f.Title = "Longer notes" })
	call[any](t, e, "event.delete", obj{"calendar": "c", "uid": "b", "etag": "1"})
	reads = 0
	_, err := try[any](e, "sync", nil)
	if s := e.status(); codeOf(err) != "quota" || puts != 1 || deletes != 1 || reads == 0 || s.Pending != 1 || s.Offline || len(s.Problems) != 0 {
		t.Errorf("full: %v, %d puts, %d deletes, %d reads, %+v", err, puts, deletes, reads, s)
	}
	full = false
	if call[any](t, e, "sync", nil); puts != 2 || e.status().Pending != 0 {
		t.Errorf("with room again: %d puts, %+v", puts, e.status())
	}
}

// Another person's sign-in does not take the place of an account whose changes were not sent.
func TestUnsentWorkIsNotReplacedByAnotherAccount(t *testing.T) {
	e := accountEngine(t, fake{})
	writable(e)
	call[any](t, e, "event.save", obj{"calendar": "c", "fields": timed("Unsent", 1, 9)})
	if _, err := try[any](e, "signin", obj{"username": "alex", "persist": true}); codeOf(err) != "unsent" || e.status().Username != "sam" || len(onDisk(t, e).Outbox) != 1 {
		t.Errorf("%v", err)
	}
	// The same person's new sign-in that finds no safe folder loses nothing either.
	link := e.dir + "-gone"
	if err := os.Rename(e.dir, link); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(e.dir, nil, 0o600)
	if _, err := try[any](e, "signin", obj{"username": "sam", "persist": true}); codeOf(err) != "store" || e.status().Pending != 1 {
		t.Errorf("%v %+v", err, e.status())
	}
	_ = errors.Join(os.Remove(e.dir), os.Rename(link, e.dir))
}

// The note that somebody is signing out is on the disk or the answer is no, and the sign-out goes on after
// a restart, also without the account's key.
func TestSigningOutGoesOnAfterAKill(t *testing.T) {
	e := accountEngine(t, fake{})
	free := full(t, e.dir)
	if _, err := try[any](e, "leaving", obj{"on": true}); codeOf(err) != "not_saved" || e.status().Leaving {
		t.Errorf("on a full disk: %v", err)
	}
	free()
	call[any](t, e, "leaving", obj{"on": true})
	secret := Secret{Session: e.session, StoreKey: bytes.Clone(e.key)}
	e.release()
	again := New()
	again.http = e.http
	if s := call[Status](t, again, "init", obj{"dir": e.dir, "zone": "UTC"}); !s.Leaving {
		t.Fatal("forgotten")
	}
	if s := call[Status](t, again, "resume", obj{"secret": secret}); !s.Leaving || s.SignedIn {
		t.Fatalf("opened again: %+v", s)
	}
	call[any](t, again, "signout", nil)
	call[any](t, again, "leaving", obj{"on": false})
	if left, _ := os.ReadDir(e.dir); len(left) != 0 || again.status().Leaving {
		t.Errorf("left %v", left)
	}
	// Without the note, nothing is deleted for an account that is not open.
	e = accountEngine(t, fake{})
	e.release()
	again = New()
	call[any](t, again, "init", obj{"dir": e.dir, "zone": "UTC"})
	call[any](t, again, "signout", nil)
	if left := copies(t, e.dir); len(left) != 1 {
		t.Errorf("deleted without being asked: %v", left)
	}
}

// Changing the password takes two requests. When only the second fails, the person hears what happened.
func TestAHalfDonePasswordChangeIsSaid(t *testing.T) {
	for code, change := range map[string]func(*http.Request) (*http.Response, error){
		"password_changed": says(200, "{}"),
		"password_unclear": says(502, ""),
	} {
		logins := 0
		e := New()
		e.http = &http.Client{Transport: fake{
			"POST /api/auth/change-password": change,
			"POST /api/auth/login": func(r *http.Request) (*http.Response, error) {
				if logins++; logins > 1 {
					return nil, errors.New("offline")
				}
				return reply(r, 200, `{"authenticated":true,"user":{"id":"1","must_change_password":true}}`, "ky_session=a", "ky_csrf=b"), nil
			}}}
		if _, err := try[any](e, "signin", obj{"origin": "cal.example", "username": "sam", "password": "old", "new_password": "new"}); codeOf(err) != code {
			t.Errorf("want %s: %v", code, err)
		}
	}
}

// A calendar change during a running sync reads the calendars again once that sync has ended.
func TestACalendarChangeIsReadBackAfterARunningSync(t *testing.T) {
	var made, readAfter atomic.Int32
	e := accountEngine(t, fake{
		"POST /api/calendars": func(r *http.Request) (*http.Response, error) { made.Add(1); return reply(r, 200, "{}"), nil },
		"GET /api/calendars": func(r *http.Request) (*http.Response, error) {
			if made.Load() > 0 {
				readAfter.Add(1)
			}
			return reply(r, 200, "[]"), nil
		}})
	e.syncing.Lock() // a background sync is running
	done := make(chan struct{})
	go func() { defer close(done); _, _ = try[any](e, "calendar.create", obj{"name": "New"}) }()
	select {
	case <-done:
		t.Fatal("the change ended while a sync that began before it was still running")
	case <-time.After(200 * time.Millisecond):
	}
	e.syncing.Unlock()
	<-done
	if readAfter.Load() == 0 {
		t.Error("the calendars were not read after the change")
	}
}

// A calendar change the server refuses for the session closes the account, as a sync does.
func TestARefusedCalendarChangeClosesTheAccount(t *testing.T) {
	e := accountEngine(t, fake{"POST /api/calendars": says(401, "")})
	if _, err := try[any](e, "calendar.create", obj{"name": "New"}); codeOf(err) != "signed_out" {
		t.Errorf("%v", err)
	}
	if !e.status().Expired {
		t.Error("the account stays open")
	}
	if _, err := try[any](e, "view", obj{"from": "2026-12-21", "days": 14}); err == nil {
		t.Error("the calendars are still shown")
	}
}

// The same person signs in again while a calendar change is on its way: they stay signed in, hear that it is
// unclear, and the next start does not say that the app was closed.
func TestACalendarChangeCutOffBySigningInAgainIsUnclear(t *testing.T) {
	asked := make(chan struct{})
	e := accountEngine(t, fake{"POST /api/calendars": func(r *http.Request) (*http.Response, error) {
		close(asked)
		<-r.Context().Done()
		return nil, r.Context().Err()
	}})
	done := make(chan error)
	go func() { _, err := try[any](e, "calendar.create", obj{"name": "New"}); done <- err }()
	<-asked
	enter(t, e, "sam")
	if err := <-done; codeOf(err) != "unclear" {
		t.Errorf("%v", err)
	}
	if !e.status().SignedIn {
		t.Error("signed out")
	}
	if st := onDisk(t, e); len(st.Doing) != 0 {
		t.Errorf("still noted: %v", st.Doing)
	}
}

// A calendar made, linked or deleted without a clear answer is said to be unclear, not undone.
func TestAnUnclearCalendarChangeIsSaid(t *testing.T) {
	e := accountEngine(t, fake{"POST /api/calendars": says(502, "")})
	if _, err := try[any](e, "calendar.create", obj{"name": "New"}); codeOf(err) != "unclear" {
		t.Errorf("%v", err)
	}
}
