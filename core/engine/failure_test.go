package engine

// Every step on the disk can fail before it, or after it worked, or be the last one before the process ends, and
// a disk can stay bad from there on. Each chain below runs once for each of its steps and each of these ways, and
// then the next start must find what the person was told.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

var ways = []string{"fails", "works and says no", "is killed", "fails from here on", "works and says no from here on"}

// breakDisk lets step n go wrong, until the returned function is called. dead: the process has ended there.
func breakDisk(n int, way string) (repair func() (steps int, dead bool)) {
	steps, dead, whole := 0, false, disk
	broke = nil
	disk = func(step, path string, do func() error) error {
		if dead {
			return syscall.EIO
		}
		steps++
		on := steps == n || steps > n && strings.HasSuffix(way, "from here on")
		if on {
			broke = append(broke, step)
		}
		switch {
		case !on:
			return whole(step, path, do)
		case strings.HasPrefix(way, "works"):
			_ = do()
		case way == "is killed":
			dead = true
		}
		return syscall.EIO
	}
	return func() (int, bool) {
		disk = whole
		return steps, dead
	}
}

var broke []string // the steps that went wrong

// everyStep runs a chain for each of its steps and ways.
func everyStep(t *testing.T, chain func(t *testing.T, name string, n int, way string) (steps int)) {
	t.Helper()
	real := disk
	defer func() { disk = real }()
	disk = func(step, _ string, do func() error) error { // thousands of steps, and no power cut to wait for
		if strings.HasPrefix(step, "sync") {
			return nil
		}
		return do()
	}
	for _, way := range ways {
		for n := 1; ; n++ {
			// The chain ends early when a step fails: it is through when no step is left to go wrong.
			if steps := chain(t, fmt.Sprintf("step %d %s", n, way), n, way); steps < n {
				if n < 3 {
					t.Errorf("only %d steps", steps)
				}
				break
			}
		}
	}
}

func secretOf(e *Engine) Secret { // as the keyring holds it
	var s Secret
	_ = json.Unmarshal(mustJSON(Secret{Session: e.session, StoreKey: e.key}), &s)
	return s
}

// next is the next start of the app, with what the keyring has.
func next(t *testing.T, e *Engine, secret Secret) *Engine {
	t.Helper()
	e.mu.Lock()
	e.release()
	e.mu.Unlock()
	again := New()
	again.http, again.signIn, again.now = e.http, e.signIn, e.now
	call[any](t, again, "init", obj{"dir": e.dir, "zone": "UTC"})
	call[any](t, again, "resume", obj{"secret": secret})
	return again
}

// finishLeaving is what the app does when it starts with a note about the account.
func finishLeaving(t *testing.T, name string, e *Engine, stay ...string) {
	t.Helper()
	if e.status().SignedIn {
		t.Errorf("%s: an account that is being left opens", name)
	}
	call[any](t, e, "signout", nil)
	call[any](t, e, "leaving", obj{"on": false})
	left, _ := os.ReadDir(e.dir)
	for _, f := range left {
		if raw, _ := os.ReadFile(filepath.Join(e.dir, f.Name())); !slices.Contains(stay, string(raw)) {
			t.Errorf("%s: after the next start there is still %v", name, f)
		}
	}
	if len(left) < len(stay) {
		t.Errorf("%s: what the person was never told of is gone", name)
	}
}

func waits(e *Engine) string {
	out := ""
	if e.state != nil {
		for _, op := range e.state.Outbox {
			out += op.Title + " "
		}
	}
	return out
}

// putAside gives the account a copy that did not open.
func putAside(t *testing.T, e *Engine) string {
	t.Helper()
	path := e.store.path + asideMark + "20261223-100000"
	if err := os.WriteFile(path, []byte("unreadable"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestASaveAtEveryStep(t *testing.T) {
	everyStep(t, func(t *testing.T, name string, n int, way string) int {
		e := accountEngine(t, fake{})
		writable(e)
		call[any](t, e, "event.save", obj{"calendar": "c", "fields": timed("One", 1, 9)})
		secret := secretOf(e)
		repair := breakDisk(n, way)
		_, err := try[any](e, "event.save", obj{"calendar": "c", "fields": timed("Two", 1, 9)})
		status, memory := e.status(), waits(e)
		steps, dead := repair()
		again := next(t, e, secret)
		kept := waits(again)
		switch {
		case dead:
			if kept != "One " && kept != "One Two " {
				t.Errorf("%s: %q is there", name, kept)
			}
		case err == nil:
			if kept != "One Two " || memory != kept || status.SaveFailed {
				t.Errorf("%s: said yes, %q in memory, %q on the disk", name, memory, kept)
			}
			if status.SaveUnsure != slices.Contains(broke, "sync folder") {
				t.Errorf("%s: the person hears of an error of the disk: %v", name, status.SaveUnsure)
			}
		default:
			if codeOf(err) != "not_saved" || kept != "One " || memory != kept || !status.SaveFailed {
				t.Errorf("%s: said %v, %q in memory, %q on the disk", name, err, memory, kept)
			}
		}
		return steps
	})
}

// After the disk reported an error with something it has, nothing is written before a look at the disk went well.
func TestNothingIsWrittenToADiskInDoubt(t *testing.T) {
	e := accountEngine(t, fake{})
	writable(e)
	syncs := func(err error, log *[]string) func() {
		disk = func(step, _ string, do func() error) error {
			*log = append(*log, step)
			if step == "sync folder" && err != nil {
				return err
			}
			return do()
		}
		return func() { disk = func(_, _ string, do func() error) error { return do() } }
	}
	var log []string
	back := syncs(syscall.EIO, &log)
	defer back()
	save := func(title string) error {
		_, err := try[any](e, "event.save", obj{"calendar": "c", "fields": timed(title, 1, 9)})
		return err
	}
	if err := save("One"); err != nil || !e.status().SaveUnsure || waits(e) != "One " {
		t.Fatalf("%v %+v", err, e.status())
	}
	log = nil
	if err := save("Two"); codeOf(err) != "not_saved" || waits(e) != "One " || !slices.Equal(log, []string{"sync folder"}) || !e.status().SaveUnsure {
		t.Errorf("%v, %q waits, the disk did %v", err, waits(e), log)
	}
	back()
	flip(t, e.store.path) // the look finds something else than what was written
	if err := save("Two"); codeOf(err) != "not_saved" {
		t.Errorf("written over a copy that does not open: %v", err)
	}
	flip(t, e.store.path)
	if err := save("Two"); err != nil || waits(e) != "One Two " || e.status().SaveUnsure || e.status().SaveFailed {
		t.Errorf("when the disk is well again: %v %+v", err, e.status())
	}
}

func TestSigningOutAtEveryStep(t *testing.T) {
	everyStep(t, func(t *testing.T, name string, n int, way string) int {
		loggedOut := false
		e := accountEngine(t, fake{"POST /api/auth/logout": func(r *http.Request) (*http.Response, error) {
			loggedOut = true
			return reply(r, 200, "{}"), nil
		}})
		writable(e)
		call[any](t, e, "event.save", obj{"calendar": "c", "fields": timed("Unsent", 1, 9)})
		aside, secret := putAside(t, e), secretOf(e)
		repair := breakDisk(n, way)
		_, err := try[any](e, "leaving", obj{"on": true})
		noted := err == nil
		if noted {
			_, err = try[any](e, "signout", nil)
		}
		open := e.status().SignedIn
		if err == nil { // the keyring has deleted the secret
			_, offErr := try[any](e, "leaving", obj{"on": false})
			if _, there, _ := readLeaving(e.dir); offErr == nil && there {
				t.Errorf("%s: the note is still there and nobody was told", name)
			}
		}
		steps, dead := repair()
		_, there := os.Stat(filepath.Join(e.dir, storeName("https://cal.example", "id-sam")))
		_, kept := os.Stat(aside)
		if !dead && err == nil && (open || len(copies(t, e.dir)) != 0 || !loggedOut) {
			t.Errorf("%s: signed out, and %v is left, the server was told: %v", name, copies(t, e.dir), loggedOut)
		}
		if !dead && err != nil && loggedOut {
			t.Errorf("%s: %v, and the session is over", name, err)
		}
		if there != nil && kept == nil {
			t.Errorf("%s: the work is gone and the copy put aside is not", name)
		}
		lines, _, _ := readLeaving(e.dir)
		named := slices.Contains(lines, nameOf(secret.Session))
		switch code := codeOf(err); {
		case dead, err == nil:
		case code == "store" || code == "not_saved":
			if !open || waits(e) != "Unsent " || there != nil || named {
				t.Errorf("%s: %v; open %v, %q waits, on the disk: %v, named: %v", name, err, open, waits(e), there, named)
			}
		case code != "unfinished" || open:
			t.Errorf("%s: %v, open: %v", name, err, open)
		}
		// The next start, when the keyring still has the secret.
		again := next(t, e, secret)
		if named {
			if there != nil && !again.status().Leaving {
				t.Errorf("%s: forgotten", name)
			}
			finishLeaving(t, name, again)
		} else if there == nil && waits(again) != "Unsent " {
			t.Errorf("%s: the next start has %q", name, waits(again))
		} else if there != nil && !again.status().Expired {
			t.Errorf("%s: a left account opens without the server's word", name)
		}
		return steps
	})
}

func TestAnotherAccountAtEveryStep(t *testing.T) {
	everyStep(t, func(t *testing.T, name string, n int, way string) int {
		e := accountEngine(t, fake{"POST /api/auth/logout": says(200, "{}")})
		writable(e)
		putAside(t, e)
		call[any](t, e, "aside.seen", nil)
		sam := secretOf(e)
		repair := breakDisk(n, way)
		_, err := try[any](e, "signin", obj{"username": "alex", "persist": true})
		s := e.status()
		steps, dead := repair()
		sams := slices.DeleteFunc(copies(t, e.dir), func(f string) bool { return !strings.HasPrefix(f, storeName("https://cal.example", "id-sam")) })
		lines, _, _ := readLeaving(e.dir)
		switch code := codeOf(err); {
		case dead:
		case err == nil:
			if s.Username != "alex" || len(sams) != 0 || !slices.Contains(lines, nameOf(e.session)+arrivingMark) || !slices.Contains(lines, nameOf(sam.Session)) {
				t.Errorf("%s: %s is in, of sam there is %v, the note has %v", name, s.Username, sams, lines)
			}
			// Killed before the keyring had it, before the note went, and after.
			alex := secretOf(e)
			finishLeaving(t, name+", alex's secret", next(t, e, alex))
			return steps
		case code == "unfinished":
			if s.SignedIn {
				t.Errorf("%s: %v, and somebody is in", name, err)
			}
		default:
			if s.Username != "sam" || slices.Contains(lines, nameOf(sam.Session)) {
				t.Errorf("%s: %v, and %q is in, the note has %v", name, err, s.Username, lines)
			}
		}
		again := next(t, e, sam)
		if slices.Contains(lines, nameOf(sam.Session)) {
			finishLeaving(t, name+", sam's secret", again)
			return steps
		}
		if s := again.status(); s.Username != "sam" {
			t.Errorf("%s: the next start has %+v", name, s)
		}
		for _, f := range copies(t, e.dir) {
			if strings.HasPrefix(f, storeName("https://cal.example", "id-alex")) {
				t.Errorf("%s: alex never came in and has a copy here", name)
			}
		}
		if there := onDisk(t, again); there.Username != "sam" {
			t.Errorf("%s: sam's copy is gone", name)
		}
		return steps
	})
}

// A person who signs in is in when the keyring has the secret and the note is gone. Before that the next start
// begins from nothing.
func TestSigningInAtEveryStep(t *testing.T) {
	everyStep(t, func(t *testing.T, name string, n int, way string) int {
		e := New()
		e.http, e.signIn = &http.Client{Transport: fake{"POST /api/auth/logout": says(200, "{}")}}, signInAs{}
		call[any](t, e, "init", obj{"dir": t.TempDir(), "zone": "UTC"})
		// A copy of the same person's whose key is gone is there. Until they hear of it, it stays.
		const older = "older work"
		path := filepath.Join(e.dir, storeName("https://cal.example", "id-sam"))
		if err := os.WriteFile(path, []byte(older), 0o600); err != nil {
			t.Fatal(err)
		}
		repair := breakDisk(n, way)
		_, err := try[any](e, "signin", obj{"username": "sam", "persist": true})
		in := err == nil
		var secret Secret
		if in {
			secret = secretOf(e)
			_, err = try[any](e, "leaving", obj{"on": false})
		}
		steps, dead := repair()
		if !dead && !in && (codeOf(err) != "not_saved" && codeOf(err) != "store" || e.status().SignedIn) {
			t.Errorf("%s: %v, in: %v", name, err, e.status().SignedIn)
		}
		if !in {
			// Whatever the next start leaves is named.
			e.release()
			call[any](t, New(), "init", obj{"dir": e.dir})
			kept := 0
			for _, f := range copies(t, e.dir) {
				lines, _, _ := readLeaving(e.dir)
				_, arriving := storesOf(lines)
				if raw, _ := os.ReadFile(filepath.Join(e.dir, f)); string(raw) == older {
					kept++
				} else if !slices.Contains(arriving, f) {
					t.Errorf("%s: %s is left and nothing names it", name, f)
				}
			}
			if kept != 1 {
				t.Errorf("%s: the older copy is there %d times", name, kept)
			}
			return steps
		}
		again := next(t, e, secret)
		if _, there, _ := readLeaving(e.dir); there {
			finishLeaving(t, name, again, older)
		} else if s := again.status(); s.Username != "sam" || s.Aside != 1 || err == nil && !dead && n > steps && s.Expired {
			t.Errorf("%s: the next start has %+v", name, s)
		}
		return steps
	})
}

// The server ends the session. Whatever the disk does, the next start does not open the account: the disk says so,
// or the keyring has to, or the server is asked first.
func TestARefusalAtEveryStep(t *testing.T) {
	everyStep(t, func(t *testing.T, name string, n int, way string) int {
		status := 200
		e := accountEngine(t, fake{"GET /api/calendars": func(r *http.Request) (*http.Response, error) { return reply(r, status, "[]"), nil }})
		writable(e)
		call[any](t, e, "event.save", obj{"calendar": "c", "fields": timed("Unsent", 1, 9)})
		if e.state.Outbox[0].Calendar = "none"; e.save() != written {
			t.Fatal("not saved")
		}
		secret := secretOf(e)
		status = 401
		e.state.Outbox = nil // only the reading is refused here
		repair := breakDisk(n, way)
		call[any](t, e, "sync", nil)
		s := e.status()
		steps, dead := repair()
		if !dead && !s.Expired {
			t.Errorf("%s: still open", name)
		}
		if s.Lost && way == "fails" {
			t.Errorf("%s: one failure, and neither the permission nor the state is written", name)
		}
		if s.Lost {
			secret = call[Secret](t, e, "refusal", nil)
		} else if _, err := try[any](e, "refusal", nil); err == nil {
			t.Errorf("%s: the secret is given out without a need", name)
		}
		again := next(t, e, secret).status()
		// Killed before its first step, the app has heard nothing yet.
		if !again.Expired && !(dead && n == 1) {
			t.Errorf("%s: the next start opens it (lost: %v)", name, s.Lost)
		}
		return steps
	})
}

// When the disk takes neither way at first, it is tried again, and the keyring is not needed any more.
func TestARefusalIsWrittenDownLater(t *testing.T) {
	e := accountEngine(t, fake{"GET /api/calendars": says(401, "")})
	repair := breakDisk(1, "fails from here on")
	call[any](t, e, "sync", nil)
	lost := e.status().Lost
	repair()
	call[any](t, e, "sync", nil)
	if s := e.status(); !lost || s.Lost || !onDisk(t, e).Ended {
		t.Errorf("lost: %v, then %+v", lost, s)
	}
}

// A kept account opens without the server only on its recent yes.
func TestAKeptAccountNeedsARecentYes(t *testing.T) {
	online := true
	posts := 0
	f := fake{"POST /api/calendars/c/events": func(r *http.Request) (*http.Response, error) {
		posts++
		return reply(r, 201, `{"uid":"srv","etag":"1"}`), nil
	}}
	rt := roundTrip(func(r *http.Request) (*http.Response, error) {
		if !online {
			return nil, errors.New("offline")
		}
		return f.RoundTrip(r)
	})
	now := time.Now()
	fresh := func() *Engine {
		online = true
		e := accountEngine(t, rt)
		e.now = func() time.Time { return now }
		f["GET /api/calendars"] = says(200, `[{"id":"c","name":"Mine","role":"owner","components":["VEVENT"]}]`)
		call[any](t, e, "sync", nil)
		call[any](t, e, "event.save", obj{"calendar": "c", "fields": timed("SECRET", 1, 9)})
		return e
	}
	for name, c := range map[string]struct {
		change func(e *Engine)
		opens  bool
	}{
		"healthy":              {func(*Engine) {}, true},
		"three weeks offline":  {func(*Engine) { now = now.Add(21 * 24 * time.Hour) }, true},
		"two months offline":   {func(*Engine) { now = now.Add(60 * 24 * time.Hour) }, false},
		"a clock set back":     {func(*Engine) { now = now.Add(-60 * 24 * time.Hour) }, false},
		"no permission":        {func(e *Engine) { _ = os.Remove(e.store.path + permitMark) }, false},
		"an emptied one":       {func(e *Engine) { _ = os.Truncate(e.store.path+permitMark, 0) }, false},
		"a disk without write": {func(e *Engine) { full(t, e.dir) }, false},
		"no copy at all":       {func(e *Engine) { _ = os.Remove(e.store.path) }, false},
	} {
		e := fresh()
		secret := secretOf(e)
		posts, online = 0, false
		c.change(e)
		e = next(t, e, secret)
		s := e.status()
		if s.Expired == c.opens || s.Unconfirmed == c.opens || strings.Contains(string(mustJSON(s)), "SECRET") {
			t.Errorf("%s: %+v", name, s)
		}
		if _, err := try[any](e, "view", obj{"from": dateIn(1), "days": 1}); (err == nil) != c.opens {
			t.Errorf("%s: %v", name, err)
		}
		call[any](t, e, "sync", nil)
		if s := e.status(); s.Expired == c.opens || !s.Offline {
			t.Errorf("%s, asked while offline: %+v", name, s)
		}
		_ = os.Chmod(e.dir, 0o700)
		online = true
		call[any](t, e, "sync", nil)
		if s := e.status(); s.Expired || s.Unconfirmed || !e.store.allowed() {
			t.Errorf("%s, after the server's yes: %+v", name, s)
		}
		if name != "no copy at all" && posts != 1 {
			t.Errorf("%s: sent %d times", name, posts)
		}
		// The server's no, before anything is sent or shown.
		e = fresh()
		c.change(e)
		_ = os.Chmod(e.dir, 0o700)
		_ = os.Remove(e.store.path + permitMark)
		f["GET /api/calendars"] = says(401, "")
		posts = 0
		e = next(t, e, secretOf(e))
		call[any](t, e, "sync", nil)
		if s := e.status(); !s.Expired || s.Unconfirmed || posts != 0 {
			t.Errorf("%s, after the server's no: %+v, sent %d", name, s, posts)
		}
	}
}

func TestPuttingAsideAtEveryStep(t *testing.T) {
	everyStep(t, func(t *testing.T, name string, n int, way string) int {
		e := accountEngine(t, fake{})
		writable(e)
		call[any](t, e, "event.save", obj{"calendar": "c", "fields": timed("Unsent", 1, 9)})
		flip(t, e.store.path)
		raw, _ := os.ReadFile(e.store.path)
		secret := secretOf(e)
		e.release()
		again := New()
		again.http = e.http
		call[any](t, again, "init", obj{"dir": e.dir, "zone": "UTC"})
		repair := breakDisk(n, way)
		_, err := try[any](again, "resume", obj{"secret": secret})
		if err != nil && (codeOf(err) != "store" || again.status().SignedIn) {
			t.Errorf("%s: %v", name, err)
		}
		steps, _ := repair()
		found := func() (n int) {
			for _, f := range copies(t, e.dir) {
				if now, _ := os.ReadFile(filepath.Join(e.dir, f)); bytes.Equal(now, raw) {
					n++
				}
			}
			return n
		}
		if found() != 1 {
			t.Errorf("%s: the copy is gone", name)
		}
		if s := next(t, again, secret).status(); found() != 1 || s.Aside != 1 {
			t.Errorf("%s: after the next start: %d copies, told of %d", name, found(), s.Aside)
		}
		return steps
	})
}

// shelf is a server that keeps one event and one task, with versions, and counts what it took.
type shelf struct {
	title, answer string
	event, task   bool
	taskTitle     string
	version, took int
	tries         int // changes that were sent, also those that did not arrive
	made          int
	meanwhile     func() // what another device does just before a change arrives
	lose          string // "before" or "after": the next change does not get through, or its answer does not
}

func (s *shelf) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method != http.MethodGet && s.meanwhile != nil {
		s.meanwhile()
	}
	tag := fmt.Sprint(s.version)
	at := dateIn(1)
	event := func(uid, title string) string {
		return `{"calendar_id":"c","uid":"` + uid + `","etag":"` + tag + `","title":"` + title + `","my_status":"` + s.answer + `","editable":true,"zone":"UTC","start":"` + at + `T09:00:00Z","end":"` + at + `T09:30:00Z","series_start":"` + at + `T09:00:00Z","series_end":"` + at + `T09:30:00Z"}`
	}
	if r.Method == http.MethodGet {
		switch r.URL.Path {
		case "/api/calendars":
			return reply(r, 200, `[{"id":"c","name":"Mine","role":"owner","components":["VEVENT","VTODO"]}]`), nil
		case "/api/events":
			list := []string{}
			if s.event {
				list = append(list, event("a", s.title))
			}
			for i := range s.made {
				list = append(list, event(fmt.Sprint("made", i), "New"))
			}
			return reply(r, 200, "["+strings.Join(list, ",")+"]"), nil
		case "/api/tasks":
			if !s.task {
				return reply(r, 200, `{"tasks":[]}`), nil
			}
			return reply(r, 200, `{"tasks":[{"calendar_id":"c","uid":"t","etag":"`+tag+`","title":"`+s.taskTitle+`","editable":true}]}`), nil
		}
		return reply(r, 200, "{}"), nil
	}
	httptrace.ContextClientTrace(r.Context()).GotConn(httptrace.GotConnInfo{})
	s.tries++
	lose := s.lose
	s.lose = ""
	if lose == "before" {
		return nil, io.ErrUnexpectedEOF
	}
	var body struct{ Title, Partstat string }
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	there := strings.HasPrefix(r.URL.Path, "/api/events/") && s.event || strings.HasPrefix(r.URL.Path, "/api/tasks/") && s.task
	switch {
	case strings.HasPrefix(r.URL.Path, "/api/calendars/"):
		s.made++
	case !there:
		return reply(r, 404, "{}"), nil
	case r.Header.Get("If-Match") != `"`+tag+`"`:
		return reply(r, 412, "{}"), nil
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/events/"):
		s.event = false
	case r.Method == http.MethodDelete:
		s.task = false
	case strings.HasSuffix(r.URL.Path, "/rsvp"):
		s.answer = body.Partstat
	case r.Method == http.MethodPut:
		s.title = body.Title
	case r.Method == http.MethodPatch:
		s.taskTitle = body.Title
	}
	s.took++
	s.version++
	if lose == "after" {
		return nil, io.ErrUnexpectedEOF
	}
	return reply(r, 200, fmt.Sprintf(`{"uid":"made0","etag":"%d"}`, s.version)), nil
}

var changes = map[string]func(t *testing.T, e *Engine){
	"event.update": func(t *testing.T, e *Engine) {
		save(t, e, obj{"calendar": "c", "uid": "a", "scope": "all"}, func(f *Fields) { f.Title = "Mine" })
	},
	"event.delete": func(t *testing.T, e *Engine) {
		call[any](t, e, "event.delete", obj{"calendar": "c", "uid": "a", "etag": "1", "scope": "all"})
	},
	"event.rsvp": func(t *testing.T, e *Engine) {
		call[any](t, e, "event.rsvp", obj{"calendar": "c", "uid": "a", "etag": "1", "answer": "ACCEPTED"})
	},
	"task.update": func(t *testing.T, e *Engine) {
		call[any](t, e, "task.save", obj{"calendar": "c", "uid": "t", "fields": obj{"title": "Mine"}, "base": e.state.Tasks[0]})
	},
	"task.delete": func(t *testing.T, e *Engine) {
		call[any](t, e, "task.delete", obj{"calendar": "c", "uid": "t", "etag": "1"})
	},
	"event.create": func(t *testing.T, e *Engine) {
		call[any](t, e, "event.save", obj{"calendar": "c", "fields": timed("New", 1, 9)})
	},
}

func shelfEngine(t *testing.T) (*Engine, *shelf) {
	s := &shelf{title: "Old", answer: "NEEDS-ACTION", event: true, task: true, taskTitle: "Old", version: 1}
	e := accountEngine(t, s)
	call[any](t, e, "sync", nil)
	return e, s
}

// A change goes to the server. Whatever fails on the way there and back, the server takes it once, and nobody hears
// that it was not saved. Only a new item may need the person's word.
func TestSendingAtEveryStep(t *testing.T) {
	for kind, change := range changes {
		for _, lose := range []string{"", "before", "after"} {
			everyStep(t, func(t *testing.T, name string, n int, way string) int {
				name = kind + ", answer lost: " + lose + ", " + name
				e, s := shelfEngine(t)
				change(t, e)
				secret := secretOf(e)
				s.lose = lose
				repair := breakDisk(n, way)
				e.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
					_ = disk("request", "", func() error { return nil }) // a kill can come between two steps too
					return s.RoundTrip(r)
				})
				if r := onDiskNow(e); r != nil && len(r.Outbox) != 1 {
					t.Fatalf("%s: %d wait", name, len(r.Outbox))
				}
				func() {
					tx := e.http.Transport
					e.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
						if r.Method != http.MethodGet {
							if e.status().SaveUnsure {
								t.Errorf("%s: sent while the disk is in doubt", name)
							}
							if st := onDiskNow(e); st == nil || len(st.Outbox) != 1 || !st.Outbox[0].Uncertain {
								t.Errorf("%s: sent without a mark on the disk", name)
							}
						}
						return tx.RoundTrip(r)
					})
					_, _ = try[any](e, "sync", nil)
				}()
				steps, _ := repair()
				e.http.Transport, s.lose = s, ""
				e = next(t, e, secret)
				later := time.Now().Add(2 * settleTime)
				e.now = func() time.Time { return later }
				call[any](t, e, "sync", nil)
				if u := e.status().Unclear; len(u) == 1 && kind == "event.create" {
					if len(u[0].Like) != s.made {
						t.Errorf("%s: %d are there, shown %+v", name, s.made, u[0].Like)
					}
					sayOf(t, e, u[0], s.made > 0)
					call[any](t, e, "sync", nil)
				} else if len(u) != 0 {
					t.Errorf("%s: asks %+v", name, u)
				}
				// A second deletion with the version it was made from finds nothing: that is no harm.
				if lost := s.tries - s.took; !strings.HasSuffix(kind, ".delete") && (lost > 1 || lost == 1 && lose != "before") {
					t.Errorf("%s: sent %d times, without a look at what the server has", name, s.tries)
				}
				if s.took != 1 || len(e.state.Outbox) != 0 || len(e.state.Problems) != 0 {
					t.Errorf("%s: the server took it %d times, %d wait, problems %+v", name, s.took, len(e.state.Outbox), e.state.Problems)
				}
				return steps
			})
		}
	}
}

func onDiskNow(e *Engine) *State {
	st, _ := e.store.load()
	return st
}

// The first try's answer is lost, and then somebody else changes the item. The app cannot know what became of the
// change: it says that, and overwrites nothing.
func TestAnUnclearChangeOfSomethingChangedSince(t *testing.T) {
	for kind, change := range changes {
		if kind == "event.create" {
			continue
		}
		for _, lose := range []string{"before", "after"} {
			if lose == "after" && strings.HasSuffix(kind, ".delete") {
				continue // it is gone
			}
			e, s := shelfEngine(t)
			change(t, e)
			s.lose = lose
			_, _ = try[any](e, "sync", nil)
			s.title, s.taskTitle, s.answer, s.version = "Theirs", "Theirs", "TENTATIVE", s.version+1
			took := s.took
			call[any](t, e, "sync", nil)
			p := e.state.Problems
			if s.took != took || len(e.state.Outbox) != 0 || len(p) != 1 || p[0].Unclear == strings.HasSuffix(kind, ".delete") {
				t.Errorf("%s, lost %s: the server took %d more, problems %+v", kind, lose, s.took-took, p)
			}
		}
	}
}

// The same, when somebody else changes it between the look and the second try.
func TestAnUnclearChangeOvertakenAtTheLastMoment(t *testing.T) {
	for _, kind := range []string{"event.update", "event.rsvp", "task.update"} {
		e, s := shelfEngine(t)
		changes[kind](t, e)
		s.lose = "before"
		_, _ = try[any](e, "sync", nil)
		s.meanwhile = func() {
			s.title, s.taskTitle, s.answer, s.version = "Theirs", "Theirs", "TENTATIVE", s.version+1
			s.meanwhile = nil
		}
		call[any](t, e, "sync", nil)
		if p := e.state.Problems; s.took != 0 || len(e.state.Outbox) != 0 || len(p) != 1 || !p[0].Unclear {
			t.Errorf("%s: the server took %d, problems %+v", kind, s.took, p)
		}
	}
}

// A folder that takes no change may still let the permission be emptied.
func TestThePermissionGoesFromAFolderThatIsShut(t *testing.T) {
	e := accountEngine(t, fake{})
	free := full(t, e.dir)
	err := e.store.forbid()
	free()
	if err != nil || e.store.allowed() {
		t.Errorf("%v, allowed: %v", err, e.store.allowed())
	}
}

// The person signed in again and the keyring kept the older sign-in. Signing out names that one too.
func TestSigningOutNamesWhatTheKeyringMayHold(t *testing.T) {
	for _, answered := range []bool{false, true} {
		for _, how := range []string{"signout", "signin"} {
			e := accountEngine(t, fake{"POST /api/auth/logout": says(200, "{}")})
			older := secretOf(e)
			renewed := *older.Session
			renewed.Cookie = "renewed"
			e.mu.Lock()
			err := e.again(&renewed)
			e.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			if answered { // the keyring took the new one
				call[any](t, e, "leaving", obj{"on": false})
			}
			if how == "signout" {
				call[any](t, e, "leaving", obj{"on": true})
				call[any](t, e, "signout", nil)
			} else {
				call[any](t, e, "signin", obj{"username": "alex", "persist": true})
			}
			lines, _, _ := readLeaving(e.dir)
			if !slices.Contains(lines, nameOf(&renewed)) || slices.Contains(lines, nameOf(older.Session)) == answered {
				t.Errorf("%s, answered %v: the note has %v", how, answered, lines)
			}
			if !answered {
				finishLeaving(t, how, next(t, e, older))
			}
		}
	}
}

// A change to a calendar itself is asked of the server at once. After a kill before the answer the person is told.
func TestAKillWhileACalendarChanges(t *testing.T) {
	for method, p := range map[string]obj{
		"calendar.create":    {"name": "New"},
		"calendar.update":    {"id": "c", "name": "New", "was": obj{"name": "Mine"}},
		"calendar.delete":    {"id": "c"},
		"calendar.subscribe": {"name": "New", "url": "https://example.com/a.ics"},
		"calendar.import":    {"id": "c", "data": "eA=="},
	} {
		var e *Engine
		var after *Engine
		secret := Secret{}
		s := &shelf{version: 1}
		e = accountEngine(t, roundTrip(func(r *http.Request) (*http.Response, error) {
			if r.Method != http.MethodGet && after == nil { // the process ends here
				copied := t.TempDir()
				for _, f := range []string{e.store.path, e.store.path + permitMark} {
					raw, _ := os.ReadFile(f)
					_ = os.WriteFile(filepath.Join(copied, filepath.Base(f)), raw, 0o600)
				}
				after = New()
				after.http = &http.Client{Transport: s}
				call[any](t, after, "init", obj{"dir": copied, "zone": "UTC"})
				call[any](t, after, "resume", obj{"secret": secret})
			}
			if r.Method != http.MethodGet {
				return reply(r, 200, "{}"), nil
			}
			return s.RoundTrip(r)
		}))
		call[any](t, e, "sync", nil)
		secret = secretOf(e)
		call[any](t, e, method, p)
		if after == nil {
			t.Fatalf("%s: nothing was sent", method)
		}
		if got := after.status().Problems; len(got) != 1 || !got[0].Unclear || got[0].Title == "" {
			t.Errorf("%s: after a kill: %+v", method, got)
		}
		if st := onDisk(t, e); len(st.Doing) != 0 || len(st.Problems) != 0 {
			t.Errorf("%s: after the answer: %+v", method, st)
		}
		free := full(t, e.dir)
		if _, err := try[any](e, "calendar.create", obj{"name": "x"}); codeOf(err) != "not_saved" {
			t.Errorf("without a mark on the disk: %v", err)
		}
		free()
	}
}

// A copy from a newer version of the app is whole: it stays where it is, and the person is told what to do.
func TestACopyFromANewerVersionIsLeftAlone(t *testing.T) {
	for name, spoil := range map[string]func(e *Engine){
		"inside": func(e *Engine) {
			e.state.Version = stateVersion + 1
			if _, err := e.store.save(e.state); err != nil {
				t.Fatal(err)
			}
		},
		"the file's format": func(e *Engine) {
			raw, _ := os.ReadFile(e.store.path)
			raw[len(storeMagic)-2] = '2'
			_ = os.WriteFile(e.store.path, raw, 0o600)
		},
	} {
		e := accountEngine(t, fake{})
		spoil(e)
		raw, _ := os.ReadFile(e.store.path)
		secret := secretOf(e)
		e.release()
		again := New()
		call[any](t, again, "init", obj{"dir": e.dir, "zone": "UTC"})
		if _, err := try[any](again, "resume", obj{"secret": secret}); codeOf(err) != "newer" || again.status().SignedIn {
			t.Errorf("%s: %v", name, err)
		}
		again.http, again.signIn = e.http, e.signIn
		if _, err := try[any](again, "signin", obj{"username": "sam", "persist": true}); name != "inside" && codeOf(err) != "newer" || again.status().SignedIn && name != "inside" {
			t.Errorf("%s, signing in over it: %v", name, err)
		}
		if name != "inside" {
			if now, _ := os.ReadFile(e.store.path); !bytes.Equal(now, raw) || len(copies(t, e.dir)) != 1 {
				t.Errorf("%s: it was changed", name)
			}
		}
	}
}

// The folder is taken by its identity. When another one is put in its place, nothing is written there, and a
// second copy of the app does not get in through it.
func TestAnotherFolderInThePlaceOfOurs(t *testing.T) {
	base := t.TempDir()
	lock, dir := filepath.Join(base, "lock"), filepath.Join(base, "data")
	start := func(e *Engine) error {
		_, err := try[any](e, "init", obj{"dir": dir, "lock": lock, "zone": "UTC"})
		return err
	}
	e := New()
	e.http, e.signIn = &http.Client{Transport: fake{"POST /api/auth/logout": says(200, "{}")}}, signInAs{}
	if err := start(e); err != nil {
		t.Fatal(err)
	}
	enter(t, e, "sam")
	writable(e)
	if err := errors.Join(os.Rename(dir, dir+"-moved"), os.Mkdir(dir, 0o700)); err != nil {
		t.Fatal(err)
	}
	if err := start(New()); codeOf(err) != "running" {
		t.Errorf("a second copy of the app: %v", err)
	}
	for method, p := range map[string]obj{
		"event.save": {"calendar": "c", "fields": timed("x", 1, 9)}, "signout": nil, "leaving": {"on": true},
		"signin": {"username": "alex", "persist": true},
	} {
		if _, err := try[any](e, method, p); err == nil || !e.status().SignedIn || e.status().Username != "sam" {
			t.Errorf("%s: %v", method, err)
		}
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Errorf("written to a folder that is not ours: %v", left)
	}
	if err := errors.Join(os.Remove(dir), os.Rename(dir+"-moved", dir)); err != nil {
		t.Fatal(err)
	}
	call[any](t, e, "event.save", obj{"calendar": "c", "fields": timed("x", 1, 9)})
	// Nor is anything deleted in another folder, when a sign-out goes on.
	call[any](t, e, "leaving", obj{"on": true})
	secret := secretOf(e)
	call[any](t, e, "resume", obj{"secret": secret})
	note, _ := os.ReadFile(filepath.Join(dir, leavingFile))
	if err := errors.Join(os.Rename(dir, dir+"-moved"), os.Mkdir(dir, 0o700), os.WriteFile(filepath.Join(dir, leavingFile), note, 0o600),
		os.WriteFile(filepath.Join(dir, storeName(secret.Session.Origin, secret.Session.UserID)), nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	if _, err := try[any](e, "signout", nil); codeOf(err) != "unfinished" || len(copies(t, dir)) != 1 {
		t.Errorf("%v, %v", err, copies(t, dir))
	}
	if err := errors.Join(os.RemoveAll(dir), os.Rename(dir+"-moved", dir)); err != nil {
		t.Fatal(err)
	}
	e.release()
	if err := start(New()); err != nil {
		t.Errorf("after the first one ended: %v", err)
	}
}

// Somebody else signs in: every copy of the account before goes, the ones put aside too, but not before the person
// has been told of them.
func TestCopiesPutAsideGoWithTheirAccount(t *testing.T) {
	e := accountEngine(t, fake{"POST /api/auth/logout": says(200, "{}")})
	aside := putAside(t, e)
	if _, err := try[any](e, "signin", obj{"username": "alex", "persist": true}); codeOf(err) != "unsent" || e.status().Username != "sam" {
		t.Errorf("before the person was told: %v", err)
	}
	call[any](t, e, "aside.seen", nil)
	enter(t, e, "alex")
	if _, err := os.Stat(aside); !errors.Is(err, os.ErrNotExist) || len(copies(t, e.dir)) != 1 {
		t.Errorf("left: %v", copies(t, e.dir))
	}
}

// An old note about somebody else does nothing to the account that is here now.
func TestAnOldNoteIsNotForTheNextAccount(t *testing.T) {
	e := accountEngine(t, fake{})
	writable(e)
	call[any](t, e, "event.save", obj{"calendar": "c", "fields": timed("Unsent", 1, 9)})
	older := *e.session
	older.Cookie = "of an older sign-in"
	other := Session{Origin: "https://cal.example", UserID: "gone", Cookie: "x"}
	orphan := filepath.Join(e.dir, storeName(other.Origin, other.UserID))
	if _, err := writeLeaving(e.dir, []string{nameOf(&older), nameOf(&other)}); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(orphan, nil, 0o600)
	e = restart(t, e)
	if s := e.status(); s.Leaving || s.Expired || waits(e) != "Unsent " {
		t.Errorf("%+v", s)
	}
	if _, there, _ := readLeaving(e.dir); there || len(copies(t, e.dir)) != 1 {
		t.Errorf("the note: %v, left %v", there, copies(t, e.dir))
	}
	// One that nobody can read could be about this account: it stays closed, and nothing is deleted.
	_ = os.WriteFile(filepath.Join(e.dir, leavingFile), []byte("?\n"), 0o600)
	if e = restart(t, e); !e.status().Expired || e.status().Pending != 1 {
		t.Errorf("an unreadable note: %+v", e.status())
	}
	enter(t, e, "sam")
	if e = restart(t, e); e.status().Expired || waits(e) != "Unsent " {
		t.Errorf("after signing in: %+v", e.status())
	}
}

// When a power cut may bring back what was deleted, the note stays, so that the next start deletes it again.
func TestTheNoteGoesLast(t *testing.T) {
	e := accountEngine(t, fake{"POST /api/auth/logout": says(200, "{}")})
	secret := secretOf(e)
	half := filepath.Join(e.dir, strings.Replace(tempName, "*", "1", 1))
	_ = os.WriteFile(half, []byte("a whole copy, sealed"), 0o600)
	call[any](t, e, "leaving", obj{"on": true})
	real := disk
	defer func() { disk = real }()
	disk = func(step, path string, do func() error) error {
		if step == "sync folder" {
			return syscall.EIO
		}
		return do()
	}
	if _, err := try[any](e, "signout", nil); err == nil {
		if _, err = try[any](e, "leaving", obj{"on": false}); codeOf(err) != "store" {
			t.Errorf("the note went: %v", err)
		}
	}
	disk = real
	if lines, _, _ := readLeaving(e.dir); !slices.Contains(lines, nameOf(secret.Session)) {
		t.Errorf("the note says %v", lines)
	}
	if e = next(t, e, secret); !e.status().Leaving {
		t.Error("forgotten")
	}
	_ = os.WriteFile(half, []byte("a whole copy, sealed"), 0o600)
	finishLeaving(t, "after the power cut", e)
}

// What another account left and cannot be deleted stays named, whoever signs in meanwhile.
func TestAnotherAccountsRestIsNotForgotten(t *testing.T) {
	e := accountEngine(t, fake{})
	other := Session{Origin: "https://cal.example", UserID: "gone", Cookie: "x"}
	rest := filepath.Join(e.dir, storeName(other.Origin, other.UserID))
	if err := os.MkdirAll(filepath.Join(rest, "x"), 0o700); err != nil { // no file: it does not go
		t.Fatal(err)
	}
	if _, err := writeLeaving(e.dir, []string{nameOf(&other)}); err != nil {
		t.Fatal(err)
	}
	enter(t, e, "sam")
	e = restart(t, e)
	if lines, _, _ := readLeaving(e.dir); !slices.Equal(lines, []string{nameOf(&other)}) || e.status().Username != "sam" || e.status().Expired {
		t.Errorf("the note has %v, %+v", lines, e.status())
	}
	_ = os.Remove(filepath.Join(rest, "x"))
	e = restart(t, e)
	if _, there, _ := readLeaving(e.dir); there || len(copies(t, e.dir)) != 1 || e.status().Username != "sam" {
		t.Errorf("the note: %v, left %v", there, copies(t, e.dir))
	}
}
