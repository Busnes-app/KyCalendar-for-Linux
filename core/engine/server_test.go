package engine

// These tests run the real KyCalendar server (KYCAL_SERVER, a binary built from its repository)
// on loopback with a throwaway data folder, behind HTTPS, and drive the engine against it in
// either brand's build.

import (
	"archive/zip"
	"bytes"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/Busnes-app/kycalendar-for-linux/core/internal/tlsfront"
)

type server struct {
	origin  string
	backend string
	roots   *x509.CertPool
	cmd     *exec.Cmd
	env     []string
	bin     string
	dir     string // its data
}

const firstPassword, password = "First-Pass-Phrase-1", "Second-Pass-Phrase-2"

// privateDir is a throwaway folder in this user's cache and not in /tmp: nobody else may write near a
// server's data.
func privateDir(t *testing.T) string {
	t.Helper()
	base, err := os.UserCacheDir()
	if err == nil {
		err = os.MkdirAll(base, 0o700)
	}
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(base, "kycalendar-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	for d := dir; d != filepath.Dir(d); d = filepath.Dir(d) {
		if info, err := os.Stat(d); err != nil || info.Mode().Perm()&0o002 != 0 {
			t.Fatalf("others can write to %s (%v)", d, err)
		}
	}
	return dir
}

func startServer(t *testing.T, extraEnv ...string) *server {
	t.Helper()
	bin := os.Getenv("KYCAL_SERVER")
	if bin == "" {
		t.Skip("KYCAL_SERVER is not set: the real-server tests did not run")
	}
	t.Parallel() // each test has its own server, port and data folder
	// The server takes a port number, not a listener, so another one could take the port first. An
	// address of its own keeps it apart from every other test server on this machine.
	host := fmt.Sprintf("127.%d.%d.%d", 1+rand.IntN(254), rand.IntN(256), 1+rand.IntN(254))
	l, err := net.Listen("tcp", host+":0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	cert, err := tlsfront.Certificate(net.IPv4(127, 0, 0, 1))
	if err != nil {
		t.Fatal(err)
	}
	front, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &server{bin: bin, origin: "https://" + front.Addr().String(), backend: fmt.Sprintf("http://%s:%d", host, port), roots: x509.NewCertPool(), dir: privateDir(t)}
	s.roots.AddCert(cert.Leaf)
	target, _ := url.Parse(s.backend)
	go func() { _ = tlsfront.Serve(front, cert, target) }()
	t.Cleanup(func() { front.Close() })
	s.env = append([]string{"PATH=/usr/bin", "HOME=" + privateDir(t), "KY_DATA_DIR=" + s.dir, fmt.Sprintf("KY_PORT=%d", port),
		"KY_HOST=" + host, "KY_APP_URL=" + s.origin, "PUSH_RELAY_URL=", "APNS_RELAY_URL=", "KY_SSO_ENABLED=false"}, extraEnv...)
	for _, u := range []string{"sam", "alex"} {
		c := exec.Command(bin, "create-user", "-username", u)
		c.Env, c.Stdin = s.env, strings.NewReader(firstPassword+"\n")
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("create-user: %v\n%s", err, out)
		}
	}
	s.start(t)
	return s
}

func (s *server) start(t *testing.T) {
	t.Helper()
	var log bytes.Buffer
	s.cmd = exec.Command(s.bin)
	s.cmd.Env, s.cmd.Stdout, s.cmd.Stderr = s.env, &log, &log
	if err := s.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	cmd := s.cmd
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	for range 100 {
		if r, err := http.Get(s.backend + "/healthz"); err == nil {
			r.Body.Close()
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("the server did not start:\n%s", log.String())
}

// quit ends the server as a restart does: everything is in its database file afterwards.
func (s *server) quit(t *testing.T) {
	t.Helper()
	if err := s.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	_ = s.cmd.Wait()
}

func (s *server) stop() { _ = s.cmd.Process.Kill(); _ = s.cmd.Wait() }

// engine is a fresh app that trusts this server's certificate.
func (s *server) engine() *Engine {
	e := New()
	e.http = newHTTPClient(s.roots)
	return e
}

// device is one signed-in app with its own store.
func (s *server) device(t *testing.T, user string) *Engine {
	t.Helper()
	e := s.engine()
	call[Status](t, e, "init", obj{"dir": t.TempDir(), "zone": "Europe/London"})
	in := obj{"origin": s.origin, "username": user, "password": password, "persist": true}
	if _, err := try[any](e, "signin", in); err != nil {
		in["password"] = firstPassword
		if _, err := try[any](e, "signin", in); codeOf(err) != "password_change_required" {
			t.Fatalf("first sign-in: %v", err)
		}
		in["new_password"] = password
		call[any](t, e, "signin", in)
	}
	call[any](t, e, "leaving", obj{"on": false}) // the keyring has it
	if st := call[Status](t, e, "sync", obj{}); st.Offline || st.Expired || st.LastSync == "" || len(st.Calendars) == 0 {
		t.Fatalf("first sync: %+v", st)
	}
	return e
}

func calendarOf(t *testing.T, e *Engine, component string) string {
	t.Helper()
	for _, c := range e.status().Calendars {
		if c.Writable && (component == "VEVENT" && c.Events || component == "VTODO" && c.Tasks) {
			return c.ID
		}
	}
	t.Fatalf("no calendar for %s in %+v", component, e.status().Calendars)
	return ""
}

func synced(t *testing.T, e *Engine) Status {
	t.Helper()
	s := call[Status](t, e, "sync", obj{})
	if s.Offline || s.Expired || s.Pending != 0 {
		t.Fatalf("sync did not finish: %+v", s)
	}
	return s
}

func dateIn(days int) string { return time.Now().UTC().AddDate(0, 0, days).Format(time.DateOnly) }

func timed(title string, day, hour int) obj {
	return obj{"title": title, "start": fmt.Sprintf("%sT%02d:00:00Z", dateIn(day), hour), "end": fmt.Sprintf("%sT%02d:30:00Z", dateIn(day), hour), "zone": "UTC"}
}

func listed(t *testing.T, e *Engine) []string {
	t.Helper()
	return titles(call[viewAnswer](t, e, "view", obj{"from": dateIn(0), "days": 28}).Days)
}

func TestServerSignInRefusals(t *testing.T) {
	s := startServer(t)
	e := s.engine()
	call[Status](t, e, "init", obj{"dir": t.TempDir(), "zone": "UTC"})
	if _, err := try[any](e, "signin", obj{"origin": s.origin, "username": "sam", "password": "wrong"}); codeOf(err) != "wrong_password" {
		t.Errorf("wrong password: %v", err)
	}
	// The system's authorities do not know this server's certificate.
	stranger := New()
	call[Status](t, stranger, "init", obj{"dir": t.TempDir(), "zone": "UTC"})
	if _, err := try[any](stranger, "signin", obj{"origin": s.origin, "username": "sam", "password": firstPassword}); codeOf(err) != "bad_certificate" {
		t.Errorf("unknown certificate: %v", err)
	}
	if _, err := try[any](e, "signin", obj{"origin": s.backend, "username": "sam", "password": firstPassword}); codeOf(err) != "https_only" {
		t.Errorf("plain HTTP to this machine: %v", err)
	}
	if e.status().SignedIn || stranger.status().SignedIn {
		t.Error("signed in after a refusal")
	}
}

func TestServerNextAccountSeesNothingOfTheLast(t *testing.T) {
	s := startServer(t)
	alex := s.device(t, "alex") // gives alex the everyday password
	call[any](t, alex, "event.save", obj{"calendar": calendarOf(t, alex, "VEVENT"), "fields": timed("Alex's own", 1, 9)})
	synced(t, alex)
	e := s.device(t, "sam")
	call[any](t, e, "event.save", obj{"calendar": calendarOf(t, e, "VEVENT"), "fields": timed("Sam's secret", 1, 9)})
	synced(t, e)
	call[any](t, e, "signout", obj{})
	call[any](t, e, "signin", obj{"origin": s.origin, "username": "alex", "password": password, "persist": true})
	call[any](t, e, "leaving", obj{"on": false})
	synced(t, e)
	if got := listed(t, e); len(got) != 1 || !has(got, dateIn(1)+" Alex's own") {
		t.Errorf("alex sees %v", got)
	}
	nothingOfSam(t, e)
	if files := copies(t, e.dir); len(files) != 1 {
		t.Errorf("%d offline copies are kept", len(files))
	}
}

func TestServerEventsTwoDevices(t *testing.T) {
	s := startServer(t)
	a := s.device(t, "sam")
	b := s.device(t, "sam")
	cal := calendarOf(t, a, "VEVENT")

	f := timed("Standup", 1, 9)
	f["repeat"], f["location"] = obj{"freq": "daily"}, "Room 1"
	uid := call[map[string]string](t, a, "event.save", obj{"calendar": cal, "fields": f})["uid"]
	// Edits made before the first one is sent follow the event to its server name.
	save(t, a, obj{"calendar": cal, "uid": uid, "scope": "all"}, func(f *Fields) { f.Title = "Daily standup" })
	before := listed(t, a)
	synced(t, a)
	if after := listed(t, a); strings.Join(before, "|") != strings.Join(after, "|") {
		t.Fatalf("the unsent view and the server disagree:\n%v\n%v", before, after)
	}
	synced(t, b)
	if got := listed(t, b); !has(got, dateIn(5)+" Daily standup") {
		t.Fatalf("device b: %v", got)
	}

	// One occurrence moves, another goes.
	view := call[viewAnswer](t, b, "view", obj{"from": dateIn(2), "days": 2})
	move, drop := view.Days[0].Timed[0], view.Days[1].Timed[0]
	one := obj{"calendar": cal, "uid": move.UID, "rid": move.RecurrenceID, "scope": "this"}
	call[any](t, b, "event.save", with(one, "fields", timed("Moved", 2, 15), "base", call[Form](t, b, "event.edit", one)))
	call[any](t, b, "event.delete", obj{"calendar": cal, "uid": drop.UID, "rid": drop.RecurrenceID, "scope": "this", "etag": drop.ETag})
	before = listed(t, b)
	synced(t, b)
	if after := listed(t, b); strings.Join(before, "|") != strings.Join(after, "|") || !has(after, dateIn(2)+" Moved") || has(after, dateIn(3)+" Daily standup") {
		t.Fatalf("occurrence edits:\n%v\n%v", before, after)
	}

	// Device a still holds the old version and changes only the location: both edits live.
	ref := obj{"calendar": cal, "uid": move.UID, "scope": "all"}
	save(t, b, ref, func(f *Fields) { f.Title = "Renamed on b" })
	synced(t, b)
	save(t, a, ref, func(f *Fields) { f.Location = "Room 9" })
	if st := synced(t, a); len(st.Problems) != 0 {
		t.Fatalf("problems %+v", st.Problems)
	}
	if got := call[Fields](t, a, "event.edit", ref); got.Title != "Renamed on b" || got.Location != "Room 9" || got.Repeat.Freq != "daily" {
		t.Fatalf("merged event %+v", got)
	}

	// A deletion never removes a version its device has not seen.
	call[any](t, b, "event.delete", shown(t, b, ref))
	if st := synced(t, b); len(st.Problems) != 1 || !has(listed(t, b), dateIn(5)+" Renamed on b") {
		t.Fatalf("stale delete: %+v %v", st.Problems, listed(t, b))
	}
	call[any](t, b, "event.delete", shown(t, b, ref))
	synced(t, b)
	synced(t, a)
	if got := listed(t, a); len(got) != 0 {
		t.Fatalf("after the delete: %v", got)
	}
}

// cut passes requests on but loses the answer to the next POST that matches, or gives a proxy's instead.
type cut struct {
	path string
	left atomic.Int32
	code int // 0: the connection breaks
	next http.RoundTripper
}

func (c *cut) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := c.next.RoundTrip(r)
	if err == nil && r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, c.path) && c.left.Add(-1) >= 0 {
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if c.code != 0 {
			return reply(r, c.code, "<html>Bad gateway</html>"), nil
		}
		return nil, io.ErrUnexpectedEOF
	}
	return resp, err
}

// The server stored the event or the task and the answer did not arrive. Meanwhile another device made the same one.
// Nothing is sent twice, neither is taken for ours by its looks, and the person's answer decides.
func TestServerLostAnswerMakesNoDuplicate(t *testing.T) {
	s := startServer(t)
	for _, c := range []struct {
		code        int
		other, same bool
		listed      int
	}{{0, false, true, 1}, {502, false, true, 1}, {502, true, true, 2}, {502, true, false, 3}, {0, true, true, 2}} {
		name := fmt.Sprintf("answer %d, other device %v, same %v", c.code, c.other, c.same)
		e, b := s.device(t, "sam"), s.device(t, "sam")
		now := time.Now()
		e.now = func() time.Time { return now }
		cal := calendarOf(t, e, "VEVENT")
		title := "Once " + name
		lossy := &cut{path: "/events", code: c.code, next: e.http.Transport}
		lossy.left.Store(1)
		e.http.Transport = lossy
		uid := call[map[string]string](t, e, "event.save", obj{"calendar": cal, "fields": timed(title, 1, 9)})["uid"]
		if st := call[Status](t, e, "sync", obj{}); st.Pending != 1 {
			t.Fatalf("%s: after the lost answer: %+v", name, st)
		}
		save(t, e, obj{"calendar": cal, "uid": uid, "scope": "all"}, func(f *Fields) { f.Location = "Written later" })
		if c.other {
			call[any](t, b, "event.save", obj{"calendar": cal, "fields": timed(title, 1, 9)})
			synced(t, b)
		}
		count := func() (n int) {
			synced(t, b)
			for _, one := range listed(t, b) {
				if one == dateIn(1)+" "+title {
					n++
				}
			}
			return n
		}
		before := count()
		now = now.Add(settleTime + time.Second)
		st := call[Status](t, e, "sync", obj{})
		if count() != before || len(st.Unclear) != 1 || st.Pending != 2 {
			t.Fatalf("%s: %d before, %d after, asks %+v, %d wait", name, before, count(), st.Unclear, st.Pending)
		}
		if want := map[bool]int{false: 1, true: 2}[c.other]; len(st.Unclear[0].Like) != want {
			t.Fatalf("%s: shows %+v", name, st.Unclear[0].Like)
		}
		sayOf(t, e, st.Unclear[0], c.same)
		synced(t, e)
		if got := count(); got != c.listed {
			t.Errorf("%s: %d are there, want %d", name, got, c.listed)
		}
		written := 0
		for _, ev := range b.state.Events {
			if ev.Title == title && ev.Location == "Written later" {
				written++
			}
		}
		if written != 1 {
			t.Errorf("%s: the later change is on %d events", name, written)
		}
	}
}

func TestServerOfflineWorkSurvivesRestart(t *testing.T) {
	s := startServer(t)
	e := s.device(t, "sam")
	cal := calendarOf(t, e, "VEVENT")
	s.stop()
	call[any](t, e, "event.save", obj{"calendar": cal, "fields": timed("Written offline", 1, 9)})
	if st := call[Status](t, e, "sync", obj{}); !st.Offline || st.Pending != 1 {
		t.Fatalf("offline: %+v", st)
	}
	again := s.engine()
	e.release()
	call[Status](t, again, "init", obj{"dir": e.dir, "zone": "Europe/London"})
	call[Status](t, again, "resume", obj{"secret": Secret{Session: e.session, StoreKey: e.key}})
	if !has(listed(t, again), dateIn(1)+" Written offline") {
		t.Fatal("the offline event was lost with the restart")
	}
	s.start(t)
	// The proxy in front was there and answered 502, so the event may have arrived: the app waits, looks, and
	// asks, although nothing like it is there.
	if st := call[Status](t, again, "sync", obj{}); st.Pending != 1 {
		t.Fatalf("sent again at once: %+v", st)
	}
	again.now = func() time.Time { return time.Now().Add(settleTime + time.Second) }
	st := call[Status](t, again, "sync", obj{})
	if len(st.Unclear) != 1 || len(st.Unclear[0].Like) != 0 || st.Pending != 1 {
		t.Fatalf("not asked: %+v", st)
	}
	sayOf(t, again, st.Unclear[0], false)
	synced(t, again)
	if got := listed(t, again); len(got) != 1 {
		t.Fatalf("after reconnecting: %v", got)
	}
	call[any](t, again, "signout", obj{})
	call[any](t, again, "leaving", obj{"on": false})
	if left, _ := os.ReadDir(e.dir); len(left) != 0 {
		t.Fatalf("sign-out left %v", left)
	}
}

func TestServerEndedSessionKeepsUnsentWork(t *testing.T) {
	s := startServer(t)
	e := s.device(t, "sam")
	call[any](t, e, "event.save", obj{"calendar": calendarOf(t, e, "VEVENT"), "fields": timed("Keep me", 1, 9)})
	e.session.Cookie = strings.Repeat("0", 64)
	if st := call[Status](t, e, "sync", obj{}); !st.Expired || st.Pending != 1 {
		t.Fatalf("ended session: %+v", st)
	}
	call[any](t, e, "signin", obj{"origin": s.origin, "username": "sam", "password": password, "persist": true})
	synced(t, e)
	if !has(listed(t, e), dateIn(1)+" Keep me") {
		t.Fatal("the unsent event was lost")
	}
}

func TestServerTasksAndCalendars(t *testing.T) {
	s := startServer(t)
	e := s.device(t, "sam")
	call[Status](t, e, "calendar.create", obj{"name": "Errands", "color": "#3f6fb5", "tasks": true})
	list := calendarOf(t, e, "VTODO")
	parent := call[map[string]string](t, e, "task.save", obj{"calendar": list, "fields": obj{"title": "Trip", "due": dateIn(3), "priority": 1}})["uid"]
	synced(t, e)
	type tasks struct{ Open, Done []TaskView }
	got := call[tasks](t, e, "tasks", obj{})
	if len(got.Open) != 1 || got.Open[0].Pending || got.Open[0].UID == parent {
		t.Fatalf("created: %+v", got.Open)
	}
	call[any](t, e, "task.save", obj{"calendar": list, "fields": obj{"title": "Tickets", "parent": got.Open[0].UID}})
	call[any](t, e, "task.save", obj{"calendar": list, "uid": got.Open[0].UID, "fields": obj{"notes": "By train"}, "base": got.Open[0]})
	call[any](t, e, "task.save", obj{"calendar": list, "uid": got.Open[0].UID, "fields": obj{"priority": 5}, "base": got.Open[0]})
	synced(t, e)
	got = call[tasks](t, e, "tasks", obj{})
	if len(got.Open) != 2 || got.Open[1].Depth != 1 || got.Open[0].Notes != "By train" || got.Open[0].Priority != 5 {
		t.Fatalf("subtask and edits: %+v", got.Open)
	}
	call[any](t, e, "task.save", obj{"calendar": list, "uid": got.Open[1].UID, "fields": obj{"status": "COMPLETED"}, "base": got.Open[1]})
	call[any](t, e, "task.delete", obj{"calendar": list, "uid": got.Open[0].UID, "etag": got.Open[0].ETag})
	synced(t, e)
	if got = call[tasks](t, e, "tasks", obj{}); len(got.Done) != 1 {
		t.Fatalf("after completing: %+v", got)
	}
	call[Status](t, e, "calendar.update", obj{"id": list, "name": "Chores", "color": "#b5622f", "was": obj{"name": "Errands", "color": "#3f6fb5"}})
	if c := e.state.calendar(list); c.Name != "Chores" || c.Color != "#b5622f" {
		t.Fatalf("renamed: %+v", c)
	}
	call[Status](t, e, "calendar.delete", obj{"id": list})
	if e.state.calendar(list) != nil {
		t.Fatal("the list is still there")
	}
}

func TestServerImport(t *testing.T) {
	s := startServer(t)
	e := s.device(t, "sam")
	day := time.Now().UTC().AddDate(0, 0, 1).Format("01/02/2006")
	csv := "Subject,Start Date,Start Time,End Date,End Time\nImported," + day + ",9:00 AM," + day + ",10:00 AM\n"
	p := obj{"id": calendarOf(t, e, "VEVENT"), "data": base64.StdEncoding.EncodeToString([]byte(csv))}
	if r := call[ImportReport](t, e, "calendar.import", p); r.Imported != 1 {
		t.Fatalf("%+v", r)
	}
	if r := call[ImportReport](t, e, "calendar.import", p); r.Imported != 0 || r.Duplicates != 1 {
		t.Fatalf("again: %+v", r)
	}
	if !has(listed(t, e), dateIn(1)+" Imported") {
		t.Fatal("not shown")
	}
	// The server refuses to fetch a private address; the person sees its reason.
	if _, err := try[any](e, "calendar.subscribe", obj{"name": "Feed", "url": "https://127.0.0.1/a.ics"}); err == nil || codeOf(err) == "internal" {
		t.Fatalf("private feed: %v", err)
	}
}

func TestServerDaysOutsideTheWindow(t *testing.T) {
	s := startServer(t)
	e := s.device(t, "sam")
	far := timed("Far away", 500, 9)
	call[any](t, e, "event.save", obj{"calendar": calendarOf(t, e, "VEVENT"), "fields": far})
	synced(t, e)
	month := obj{"from": dateIn(490), "days": 42}
	if v := call[viewAnswer](t, e, "view", month); v.Covered || len(titles(v.Days)) != 0 {
		t.Fatalf("uncovered days claim to be known: %+v", v.Covered)
	}
	call[any](t, e, "fetch", month)
	v := call[viewAnswer](t, e, "view", month)
	if !v.Covered || !has(titles(v.Days), dateIn(500)+" Far away") {
		t.Fatalf("after fetching: %v %v", v.Covered, titles(v.Days))
	}
	ev := v.Days[10].Timed[0]
	save(t, e, obj{"calendar": ev.CalendarID, "uid": ev.UID, "scope": "all"}, func(f *Fields) { f.Title = "Far, renamed" })
	synced(t, e)
	call[any](t, e, "fetch", month)
	if got := titles(call[viewAnswer](t, e, "view", month).Days); !has(got, dateIn(500)+" Far, renamed") {
		t.Fatalf("renamed: %v", got)
	}
}

// The server gives no client the text of a repeat rule outside the presets, so the app cannot show it. It must still be
// there, as it was written, after another part of the event was changed.
func TestServerKeepsARuleThatCannotBeShown(t *testing.T) {
	s := startServer(t)
	e := s.device(t, "sam")
	f := timed("Board", 1, 9)
	f["repeat"] = obj{"freq": "weekly", "weekdays": []string{"MO", "TU", "WE", "TH", "FR"}}
	cal := calendarOf(t, e, "VEVENT")
	call[any](t, e, "event.save", obj{"calendar": cal, "fields": f})
	synced(t, e)
	// No way in takes such a rule from outside, so it is put into the server's file, in place of one just as long.
	const preset, rule = "RRULE:FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR", "RRULE:COUNT=100;FREQ=DAILY;INTERVAL=02"
	s.quit(t)
	file := filepath.Join(s.dir, "kycalendar.db")
	data, err := os.ReadFile(file)
	if err != nil || len(preset) != len(rule) || bytes.Count(data, []byte(preset)) != 1 {
		t.Fatalf("%v, %d and %d bytes, %d times in the file", err, len(preset), len(rule), bytes.Count(data, []byte(preset)))
	}
	if err := os.WriteFile(file, bytes.Replace(data, []byte(preset), []byte(rule), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	s.start(t)
	synced(t, e)
	stored := func() string { return strings.Join(rules(exported(t, e)), "|") }
	want := strings.TrimPrefix(rule, "RRULE:")
	if got := stored(); got != want {
		t.Fatalf("before the change: %q", got)
	}
	find := func() Segment {
		t.Helper()
		v := call[viewAnswer](t, e, "view", obj{"from": dateIn(1), "days": 1})
		if len(v.Days) != 1 || len(v.Days[0].Timed) != 1 {
			t.Fatalf("%+v", v.Days)
		}
		return v.Days[0].Timed[0]
	}
	ev := find()
	if ev.Repeat.Freq != "custom" {
		t.Fatalf("shown as %+v", ev.Repeat)
	}
	ref := obj{"calendar": cal, "uid": ev.UID, "scope": "all"}
	for _, change := range []func(*Fields){
		func(f *Fields) { f.Title = "Board meeting" },
		func(f *Fields) { f.Location, f.Description = "Room 2", "Bring the minutes" },
		func(f *Fields) { f.End = strings.Replace(f.End, ":30:", ":45:", 1) },
		func(f *Fields) { f.Start = strings.Replace(f.Start, ":00:00", ":15:00", 1) },
	} {
		save(t, e, ref, change)
		synced(t, e)
		if got := stored(); got != want {
			t.Fatalf("after %+v: %q", find(), got)
		}
	}
	if ev := find(); ev.Title != "Board meeting" || ev.Location != "Room 2" || ev.StartMin%60 != 15 || ev.EndMin%60 != 45 || ev.Repeat.Freq != "custom" {
		t.Fatalf("%+v", ev)
	}
	// Only another choice takes its place.
	save(t, e, ref, func(f *Fields) { f.Repeat = Repeat{Freq: "monthly"} })
	synced(t, e)
	if got := stored(); got != "FREQ=MONTHLY" {
		t.Fatalf("after another repeat: %q", got)
	}
}

// exported is what the server has stored for the signed-in account, as its own export writes it.
func exported(t *testing.T, e *Engine) []byte {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, e.session.Origin+"/api/export", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: e.session.Cookie})
	r, err := e.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	data, err := io.ReadAll(r.Body)
	if err != nil || r.StatusCode != http.StatusOK {
		t.Fatalf("%s: %v", r.Status, err)
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	var out []byte
	for _, f := range z.File {
		in, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		part, err := io.ReadAll(in)
		if err != nil {
			t.Fatal(err)
		}
		out = append(append(out, part...), '\n')
	}
	return out
}
