// Package engine is Krotri Calendar's UI-free core on Linux: sign-in, the encrypted offline
// store, the queue of unsent changes, sync, demo data and view layout. Calendar's own formats
// and recurrence rules come from KyCalendar's exported client core (mobile), never from here.
package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/mail"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
	_ "time/tzdata" // zone rules never depend on the machine's copy
)

const maxRange = 400 * 24 * time.Hour // the server's own limit on one events request

// Engine is one running app. Its methods may be called from any thread.
type Engine struct {
	mu      sync.Mutex
	syncing sync.Mutex

	now    func() time.Time
	http   *http.Client
	signIn SignIn

	dir     string
	held    *os.File // this process's lock on dir
	viewer  *time.Location
	state   *State // nil while signed out
	session *Session
	store   *store // nil: the session is kept in memory only
	key     []byte
	demo    *demo
	expired bool // the server ended the session: nothing opens before the next sign-in
	offline bool
	saveErr bool
	extra   map[string]Month    // months outside the window, kept in memory only
	own     map[version]version // what this device's own changes made of each version
	sending int64               // the queued change on the wire, 0 for none
	seen    time.Time           // reminders are answered up to here
	left    int                 // counts accounts left behind: a late answer for one is dropped
	life    context.Context     // of every request made for the signed-in session
	stop    context.CancelFunc  // ends them
}

// Month is a range of days read outside the window.
type Month struct {
	Events []Event
	Unread int
}

func New() *Engine {
	e := &Engine{now: time.Now, http: newHTTPClient(nil), signIn: passwordSignIn{}, viewer: time.UTC}
	e.life, e.stop = context.WithCancel(context.Background())
	return e
}

// Call runs one method on JSON and answers {"ok": …} or {"error": {code, message}}.
func (e *Engine) Call(method string, params []byte) (answer []byte) {
	defer func() {
		if recover() != nil { // a bug must not take the app down, nor leak detail
			answer = mustJSON(map[string]any{"error": fail("internal", "Something went wrong.")})
		}
	}()
	h, ok := methods[method]
	if !ok {
		return mustJSON(map[string]any{"error": fail("internal", "Unknown method.")})
	}
	if len(params) == 0 {
		params = []byte("{}")
	}
	out, err := h(e, params)
	if err != nil {
		var known *Error
		if !errors.As(err, &known) {
			known = fail("internal", "Something went wrong.")
		}
		return mustJSON(map[string]any{"error": known})
	}
	return mustJSON(map[string]any{"ok": out})
}

type handler func(*Engine, []byte) (any, error)

// method adapts a typed function: its parameters are decoded once, here at the boundary.
func method[P any](f func(*Engine, P) (any, error)) handler {
	return func(e *Engine, raw []byte) (any, error) {
		var p P
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, fail("bad_request", "The request was not understood.")
		}
		return f(e, p)
	}
}

type none struct{}

var methods map[string]handler

func init() {
	methods = map[string]handler{
		"init":               method((*Engine).start),
		"status":             method(func(e *Engine, _ none) (any, error) { return e.status(), nil }),
		"signin":             method((*Engine).doSignIn),
		"server.check":       method((*Engine).checkServer),
		"resume":             method((*Engine).resume),
		"signout":            method((*Engine).signOut),
		"memory_only":        method((*Engine).keepInMemory),
		"demo":               method((*Engine).startDemo),
		"zone":               method((*Engine).setZone),
		"sync":               method((*Engine).sync),
		"view":               method((*Engine).view),
		"fetch":              method((*Engine).fetchRange),
		"calendar.show":      method((*Engine).showCalendar),
		"calendar.create":    method((*Engine).createCalendar),
		"calendar.update":    method((*Engine).updateCalendar),
		"calendar.delete":    method((*Engine).deleteCalendar),
		"calendar.subscribe": method((*Engine).subscribe),
		"calendar.refresh":   method((*Engine).refreshSubscription),
		"calendar.import":    method((*Engine).importCSV),
		"event.edit":         method((*Engine).editForm),
		"event.save":         method((*Engine).saveEvent),
		"event.delete":       method((*Engine).deleteEvent),
		"event.rsvp":         method((*Engine).rsvp),
		"invitations":        method((*Engine).invitations),
		"tasks":              method((*Engine).tasks),
		"task.save":          method((*Engine).saveTask),
		"task.delete":        method((*Engine).deleteTask),
		"problem.dismiss":    method((*Engine).dismissProblem),
		"unclear.answer":     method((*Engine).answerUnclear),
		"aside.seen":         method((*Engine).seeAside),
		"leaving":            method((*Engine).leaving),
		"reminders":          method((*Engine).reminders),
	}
}

func (e *Engine) start(p struct {
	Dir  string `json:"dir"`
	Zone string `json:"zone"`
}) (any, error) {
	if err := e.take(p.Dir); err != nil {
		return nil, err
	}
	free := e.quiet()
	e.mu.Lock()
	e.reset() // a start knows no account
	e.mu.Unlock()
	free()
	if _, err := e.setZone(zoneParam{p.Zone}); err != nil {
		return nil, err
	}
	return e.status(), nil
}

// take makes dir this process's own before anything in it is read. Two copies of the app would undo each
// other's work.
func (e *Engine) take(dir string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if dir == "" || e.held != nil && dir == e.dir {
		e.dir = dir
		return nil
	}
	held, busy, err := lockFolder(dir)
	if busy {
		return fail("running", "The app is already open on this device. Go to its window, or close it first.")
	}
	if err != nil {
		return fail("folder", "The app's folder cannot be used safely: it is not there, or others may write to it or to a folder above it. Nothing was opened.")
	}
	e.release()
	e.dir, e.held = dir, held
	return nil
}

// release gives the folder up. The caller holds mu.
func (e *Engine) release() {
	if e.held != nil {
		e.held.Close()
		e.held = nil
	}
}

type zoneParam struct {
	Zone string `json:"zone"`
}

func (e *Engine) setZone(p zoneParam) (any, error) {
	loc, err := time.LoadLocation(p.Zone)
	if err != nil || p.Zone == "" || p.Zone == "Local" {
		loc = time.UTC
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.viewer = loc
	return map[string]string{"zone": loc.String()}, nil
}

// Status is what every screen needs to know at once.
type Status struct {
	SignedIn    bool           `json:"signed_in"`
	Demo        bool           `json:"demo"`
	Hosted      bool           `json:"hosted"`
	Expired     bool           `json:"expired"`
	Offline     bool           `json:"offline"`
	MemoryOnly  bool           `json:"memory_only"`
	SaveFailed  bool           `json:"save_failed"`
	Aside       int            `json:"aside"`   // copies that did not open, put aside and not yet told of
	Leaving     bool           `json:"leaving"` // a sign-out has not finished
	Scheduling  bool           `json:"scheduling"`
	Origin      string         `json:"origin"`
	Username    string         `json:"username"`
	Email       string         `json:"email"`
	Zone        string         `json:"zone"`
	LastSync    string         `json:"last_sync"`
	Pending     int            `json:"pending"`
	Sealed      int            `json:"sealed"`
	Unread      int            `json:"unread"`
	Invitations int            `json:"invitations"`
	Calendars   []CalendarView `json:"calendars"`
	Problems    []Problem      `json:"problems"`
	Unclear     []Unclear      `json:"unclear"`
}

// Unclear is a new item of which nobody knows whether the server stored it, and the item there that may
// be it, if one was seen.
type Unclear struct {
	ID    int64  `json:"id"`
	Kind  string `json:"kind"`
	Title string `json:"title"`
	Like  *Alike `json:"like,omitempty"`
}

type CalendarView struct {
	Calendar
	Visible  bool `json:"visible"`
	Writable bool `json:"writable"`
	Events   bool `json:"events"`
	Tasks    bool `json:"tasks"`
}

func (e *Engine) status() Status {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.statusLocked()
}

func (e *Engine) statusLocked() Status {
	s := Status{Hosted: hosted, Zone: e.viewer.String(), Calendars: []CalendarView{}, Problems: []Problem{}, Unclear: []Unclear{}}
	s.Leaving = e.dir != "" && isLeaving(e.dir)
	st := e.state
	if st == nil {
		return s
	}
	s.SignedIn, s.Demo, s.Expired, s.Offline = true, e.demo != nil, e.expired, e.offline
	s.MemoryOnly, s.SaveFailed = e.demo == nil && e.store == nil, e.saveErr
	s.Origin, s.Username, s.Pending = st.Origin, st.Username, len(st.Outbox)
	if e.store != nil {
		s.Aside = max(0, len(e.store.aside())-st.AsideSeen)
	}
	if e.expired { // who may sign in again and how much waits, and nothing of what is in the calendar
		s.Pending += len(st.Problems)
		return s
	}
	s.Email, s.Scheduling, s.Sealed, s.Unread = st.Email, st.Scheduling, st.Sealed, st.Unread
	for _, m := range e.extra {
		s.Unread += m.Unread
	}
	if !st.LastSync.IsZero() {
		s.LastSync = st.LastSync.In(e.viewer).Format(time.RFC3339)
	}
	for _, c := range st.Calendars {
		s.Calendars = append(s.Calendars, CalendarView{Calendar: c, Visible: !st.Hidden[c.ID],
			Writable: c.writable(), Events: c.holds("VEVENT"), Tasks: c.holds("VTODO")})
	}
	s.Problems = append(s.Problems, st.Problems...)
	for _, op := range st.Outbox {
		if op.Ask != nil {
			u := Unclear{ID: op.ID, Kind: op.Kind, Title: op.Title}
			if len(op.Ask.Like) > 0 {
				u.Like = &op.Ask.Like[0]
			}
			s.Unclear = append(s.Unclear, u)
		}
	}
	for _, ev := range e.invitationsLocked() {
		if ev.MyStatus == "NEEDS-ACTION" {
			s.Invitations++
		}
	}
	return s
}

// Secret is what the UI keeps in the Secret Service: the session and the offline store's key.
type Secret struct {
	Session  *Session `json:"session"`
	StoreKey []byte   `json:"store_key"`
}

// doSignIn signs in and answers the secret to keep. persist is false when there is no Secret
// Service: then nothing is written to disk.
func (e *Engine) doSignIn(p struct {
	Credentials
	Persist bool `json:"persist"`
}) (any, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	e.mu.Lock()
	left := e.left
	e.mu.Unlock()
	s, err := e.signIn.SignIn(ctx, e.http, p.Credentials)
	if err != nil {
		return nil, err
	}
	defer e.quiet()()
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.left != left { // signed out, or in as someone else, while this was on its way
		go e.logOut(*s)
		return nil, errSignedOut
	}
	same := e.demo == nil && e.state != nil && e.state.Origin == s.Origin && e.state.UserID == s.UserID
	if !same && e.demo == nil && e.state != nil && len(e.state.Outbox)+len(e.state.Problems) > 0 {
		go e.logOut(*s)
		return nil, fail("unsent", "This is another account than the one before, which has changes that have not been sent. Nothing was changed. Sign out first if those changes may go.")
	}
	if !same && e.store != nil {
		if err := e.store.remove(); err != nil {
			go e.logOut(*s)
			return nil, fail("store", "The offline copy of the last account could not be deleted, so nobody else was signed in.")
		}
	}
	if !same && e.session != nil && !e.expired {
		go e.logOut(*e.session)
	}
	if !same {
		e.reset()
		e.key = newStoreKey()
	}
	before, ended, offline := e.session, e.expired, e.offline
	e.session, e.expired, e.offline = s, false, false
	if err := e.attach(p.Persist, false); err != nil {
		if same { // what waits to be sent stays, here and on the disk
			e.session, e.expired, e.offline = before, ended, offline
		} else {
			e.reset()
		}
		go e.logOut(*s)
		return nil, err
	}
	if same && before != nil && before.Cookie != s.Cookie && !ended {
		go e.logOut(*before)
	}
	// A copy: signing out wipes the engine's own key while this answer may still be on its way.
	kept := *s
	return map[string]any{"changed": !same, "secret": Secret{Session: &kept, StoreKey: slices.Clone(e.key)}}, nil
}

// checkServer looks at an address while it is being typed, before any password is.
func (e *Engine) checkServer(p struct {
	Origin string `json:"origin"`
}) (any, error) {
	origin, err := normalizeOrigin(p.Origin)
	if err != nil {
		return nil, err
	}
	return map[string]string{"origin": origin}, nil
}

// attach opens the account's store and loads its offline copy. resumed: with the session kept from before,
// and not a new sign-in.
func (e *Engine) attach(persist, resumed bool) error {
	s := e.session
	if persist && e.dir != "" {
		st, err := openStore(e.dir, s.Origin, s.UserID, e.key)
		if err != nil {
			return fail("store", "The offline copy could not be opened.")
		}
		if e.state == nil {
			loaded, err := st.loadPatiently()
			if errors.Is(err, errStore) {
				// Another key, or damage. The file may hold changes that were never sent, so it is kept
				// under another name, and the status says so. Nothing is written before that.
				if st.setAside(e.now()) != nil {
					return fail("store", "The copy on this device could not be read, and it could not be put aside either. Nothing was changed. Check the free space, then try again.")
				}
			} else if err != nil {
				return fail("store", "The copy on this device could not be read just now. Nothing was changed. Try again.")
			}
			e.state = loaded
		}
		e.store = st
	}
	if e.state == nil {
		e.state = newState()
	}
	if resumed {
		e.expired = e.state.Ended // a refusal holds until somebody signs in, also after a restart
	} else {
		e.state.Ended = false
	}
	e.state.Origin, e.state.UserID, e.state.Username, e.state.Email = s.Origin, s.UserID, s.Username, s.Email
	e.seen = e.now()
	e.save()
	return nil
}

func (e *Engine) resume(p struct {
	Secret Secret `json:"secret"`
}) (any, error) {
	s := p.Secret.Session
	if s == nil || s.Cookie == "" || s.UserID == "" || len(p.Secret.StoreKey) != storeKeySize {
		return nil, fail("signed_out", "Sign in to continue.")
	}
	// What was checked is what is used: an address in another spelling is not this app's own.
	if origin, err := normalizeOrigin(s.Origin); err != nil || origin != s.Origin {
		return nil, fail("signed_out", "Sign in to continue.")
	}
	defer e.quiet()()
	e.mu.Lock()
	defer e.mu.Unlock()
	e.reset()
	e.session, e.key = s, slices.Clone(p.Secret.StoreKey)
	if err := e.attach(true, true); err != nil {
		e.reset()
		return nil, err
	}
	return e.statusLocked(), nil
}

// reset forgets everything in memory, and closes the connections made for it. The caller holds mu.
func (e *Engine) reset() {
	clear(e.key)
	e.left++
	e.state, e.session, e.store, e.key, e.demo, e.extra, e.own = nil, nil, nil, nil, nil, nil, nil
	e.expired, e.offline, e.saveErr = false, false, false
	e.http.CloseIdleConnections()
}

// quiet ends every request on its way for the session, waits for a running sync to stop, and keeps
// the next one from starting until the returned function is called: a sync writes to the account it
// started with.
func (e *Engine) quiet() (release func()) {
	for {
		e.mu.Lock()
		e.stop()
		e.life, e.stop = context.WithCancel(context.Background())
		e.mu.Unlock()
		if e.syncing.TryLock() {
			return e.syncing.Unlock
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// logOut ends a session on the server, and reports whether it is over there.
func (e *Engine) logOut(s Session) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_, err := (&client{http: e.http, origin: s.Origin, session: &s}).do(ctx, http.MethodPost, "/api/auth/logout", nil, "", nil, nil)
	return err == nil || statusOf(err) == http.StatusUnauthorized
}

// signOut ends the server's session when it can be reached, then deletes the offline copy.
func (e *Engine) signOut(none) (any, error) {
	defer e.quiet()() // a running sync must not write the store back
	e.mu.Lock()
	var s Session
	if e.session != nil {
		s = *e.session
	}
	e.mu.Unlock()
	ended := s.Cookie == "" || e.logOut(s)
	e.mu.Lock()
	defer e.mu.Unlock()
	var err error
	if e.store != nil {
		err = e.store.removeAll()
	} else if e.state == nil && e.dir != "" && isLeaving(e.dir) { // a sign-out goes on after a restart
		err = removeFiles(everyCopy(e.dir)...)
	}
	if err != nil {
		if e.state == nil {
			return nil, fail("store", "The copy on this device could not be deleted, so signing out did not finish. The app tries again when it starts.")
		}
		// Still signed in, so work done from now on must not go at the next start.
		e.expired = e.expired || ended
		if e.dir != "" {
			_ = setLeaving(e.dir, false)
		}
		return nil, fail("store", "The copy on this device could not be deleted, so you are still signed in here.")
	}
	e.reset()
	return map[string]bool{"server_session_ended": ended}, nil
}

// leaving writes down that an account is being left, before anything of it is touched, or that this is over.
func (e *Engine) leaving(p struct {
	On bool `json:"on"`
}) (any, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.dir == "" {
		return none{}, nil
	}
	if err := setLeaving(e.dir, p.On); err != nil && p.On {
		return nil, fail("not_saved", "This device could not write down that you are signing out, so nothing was changed. Check the free space, then try again.")
	} else if err != nil {
		return nil, fail("store", "Signing out finished, but its note could not be deleted. The app may sign you out once more when it starts.")
	}
	return none{}, nil
}

// keepInMemory drops the offline copy but not the session: its key could not be kept safely.
func (e *Engine) keepInMemory(none) (any, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.store != nil {
		err := e.store.remove()
		e.store, e.saveErr = nil, false // also when that failed: nothing more is written
		if err != nil {
			return nil, fail("store", "This device has no working keyring, and an encrypted copy without its key could not be deleted.")
		}
	}
	return e.statusLocked(), nil
}

// save writes the state down and reports whether it is on the disk, or meant to be in memory only.
func (e *Engine) save() bool {
	if e.store != nil {
		e.saveErr = e.store.save(e.state) != nil
	}
	return !e.saveErr
}

var errNotSaved = fail("not_saved", "This device could not save it, so nothing was changed. Check the free space, then try again.")

// change makes a change to the state and answers nil once that is on the disk. Otherwise the state is
// what it was, in memory as on the disk. The caller holds mu.
func (e *Engine) change(f func()) error {
	before := e.state.copy()
	f()
	if !e.save() {
		e.state = before
		return errNotSaved
	}
	return nil
}

// open reports why nothing of the account may be shown or changed. The caller holds mu.
func (e *Engine) open() error {
	if e.state == nil || e.expired {
		return errSignedOut
	}
	return nil
}

var errSignedOut = fail("signed_out", "Sign in to continue.")

// between lists occurrences in [from, to) with unsent changes applied. The caller holds mu.
func (e *Engine) between(from, to time.Time) []Event {
	if e.demo != nil {
		return e.demo.expand(from, to, e.viewer)
	}
	events := slices.Clone(e.state.Events)
	seen := map[[4]string]bool{}
	key := func(ev *Event) [4]string { return [4]string{ev.CalendarID, ev.UID, ev.RecurrenceID, ev.Start} }
	for i := range events {
		seen[key(&events[i])] = true
	}
	for _, month := range e.extra {
		for i := range month.Events {
			if k := key(&month.Events[i]); !seen[k] {
				seen[k] = true
				events = append(events, month.Events[i])
			}
		}
	}
	return overlay(events, e.state.Outbox, e.state.Email, from, to, e.viewer, e.now())
}

func (e *Engine) view(p struct {
	From       string `json:"from"`
	Days       int    `json:"days"`
	MinMinutes int    `json:"min_minutes"`
}) (any, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.open(); err != nil {
		return nil, err
	}
	first, err := dayStart(p.From, e.viewer)
	if err != nil || p.Days < 1 || p.Days > 100 {
		return nil, fail("bad_request", "The dates were not understood.")
	}
	to := nextDay(first, p.Days)
	events := slices.DeleteFunc(e.between(first, to), func(ev Event) bool { return e.state.Hidden[ev.CalendarID] })
	days := layoutDays(events, first, p.Days, p.MinMinutes, e.viewer, func(ev *Event) (string, string) {
		c := e.state.calendar(ev.CalendarID)
		if c == nil {
			return "", ""
		}
		if !hexColor.MatchString(c.Color) {
			return "", c.Name
		}
		return c.Color, c.Name
	})
	return map[string]any{"days": days, "covered": e.covers(first, to), "today": e.now().In(e.viewer).Format(time.DateOnly)}, nil
}

// covers reports whether [from, to) has been read from the server.
func (e *Engine) covers(from, to time.Time) bool {
	if e.demo != nil {
		return true
	}
	if !from.Before(e.state.WindowFrom) && !to.After(e.state.WindowTo) {
		return true
	}
	_, ok := e.extra[rangeKey(from, to)]
	return ok
}

func rangeKey(from, to time.Time) string {
	return from.Format(time.DateOnly) + "/" + to.Format(time.DateOnly)
}

func (e *Engine) showCalendar(p struct {
	ID      string `json:"id"`
	Visible bool   `json:"visible"`
}) (any, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.open(); err != nil {
		return nil, err
	}
	if err := e.change(func() {
		if p.Visible {
			delete(e.state.Hidden, p.ID)
		} else {
			e.state.Hidden[p.ID] = true
		}
	}); err != nil {
		return nil, err
	}
	return e.statusLocked(), nil
}

// queue adds a change to the outbox, in place of the problem it was made from, if any. The caller holds mu.
func (e *Engine) queue(op Op, problem int64) error {
	return e.change(func() {
		op.ID = e.state.id()
		e.state.Outbox = append(e.state.Outbox, op)
		e.state.dropProblem(problem)
	})
}

func (s *State) dropProblem(id int64) {
	s.Problems = slices.DeleteFunc(s.Problems, func(p Problem) bool { return p.ID == id })
}

func localUID(id int64) string { return "local:" + time.Unix(id, 0).UTC().Format("20060102150405") }

func isLocal(uid string) bool { return strings.HasPrefix(uid, "local:") }

// find is the occurrence rid of an event, or its first known one when rid is not there. It looks
// through the offline window, then where fetched months and unsent changes place the event.
func (e *Engine) find(calendar, uid, rid string) *Event {
	type span struct{ from, to time.Time }
	spans := []span{{e.state.WindowFrom, e.state.WindowTo}}
	if e.demo != nil || e.state.WindowFrom.IsZero() {
		spans[0] = span{e.now().Add(-maxRange / 2), e.now().Add(maxRange/2 - time.Hour)}
	}
	add := func(from, to time.Time, ok bool) {
		if ok {
			spans = append(spans, span{from, to.Add(time.Second)})
		}
	}
	for _, month := range e.extra {
		for i := range month.Events {
			if ev := &month.Events[i]; ev.UID == uid && ev.CalendarID == calendar {
				add(ev.span(e.viewer))
			}
		}
	}
	for i := range e.state.Outbox {
		if op := &e.state.Outbox[i]; op.Fields != nil && op.UID == uid {
			add(spanOf(op.Fields.Start, op.Fields.End, op.Fields.AllDay, e.viewer))
		}
	}
	var first *Event
	for _, s := range spans {
		for _, ev := range e.between(s.from, s.to) {
			if ev.CalendarID != calendar || ev.UID != uid {
				continue
			}
			if rid == ev.RecurrenceID {
				return &ev
			}
			if first == nil {
				first = &ev
			}
		}
	}
	return first
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

type eventRef struct {
	Calendar string `json:"calendar"`
	UID      string `json:"uid"`
	RID      string `json:"rid"`
	Scope    string `json:"scope"`
	// ETag is the version the page showed when the person chose to change it.
	ETag string `json:"etag"`
}

var errGone = fail("not_found", "This event is no longer there.")

// writableEvent loads the event an edit names. The caller holds mu.
func (e *Engine) writableEvent(r eventRef) (*Event, error) {
	if err := e.open(); err != nil {
		return nil, err
	}
	ev := e.find(r.Calendar, e.name(r.Calendar, r.UID), r.RID)
	if ev == nil || r.Scope == "this" && ev.RecurrenceID != r.RID {
		return nil, errGone
	}
	if !ev.Editable {
		return nil, fail("read_only", "This calendar is read-only for you.")
	}
	return ev, nil
}

// guests is everyone invited but the person.
func (e *Engine) guests(ev *Event) []string {
	out := []string{}
	for _, a := range ev.Attendees {
		if !strings.EqualFold(a.Email, e.state.Email) {
			out = append(out, a.Email)
		}
	}
	return out
}

// editForm is what the editor starts from, and gives back to saveEvent.
func (e *Engine) editForm(r eventRef) (any, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	ev, err := e.writableEvent(r)
	if err != nil {
		return nil, err
	}
	return Form{Fields: ev.fields(r.Scope, e.viewer), ETag: ev.ETag, Guests: e.guests(ev)}, nil
}

func (e *Engine) saveEvent(p struct {
	eventRef
	Fields    Fields    `json:"fields"`
	Attendees *[]string `json:"attendees"`
	Base      *Form     `json:"base"`    // what event.edit gave; required for a change
	Problem   int64     `json:"problem"` // the refused change this one takes the place of
}) (any, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.open(); err != nil {
		return nil, err
	}
	p.Fields.Title = strings.TrimSpace(p.Fields.Title)
	if p.Fields.Title == "" {
		return nil, fail("invalid", "Give the event a title.")
	}
	if p.Attendees != nil {
		clean := []string{}
		for _, a := range *p.Attendees {
			a = strings.ToLower(strings.TrimSpace(a))
			if m, err := mail.ParseAddress(a); err != nil || m.Address != a {
				return nil, fail("invalid", "“"+a+"” is not an email address.")
			}
			if !slices.Contains(clean, a) {
				clean = append(clean, a)
			}
		}
		p.Attendees = &clean
	}
	if s, end, ok := spanOf(p.Fields.Start, p.Fields.End, p.Fields.AllDay, e.viewer); !ok || p.Fields.AllDay && !end.After(s) {
		return nil, fail("invalid", "The end must not be before the start.")
	}
	if p.UID == "" {
		return e.createEvent(p.Calendar, p.Fields, p.Attendees, p.Problem)
	}
	if p.Scope != "this" {
		p.Scope, p.RID = "all", ""
	}
	ev, err := e.writableEvent(p.eventRef)
	if err != nil {
		return nil, err
	}
	if p.Base == nil {
		return nil, fail("bad_request", "The request was not understood.")
	}
	base, etag := p.Base.Fields, e.started(p.Calendar, p.UID, p.Base.ETag)
	p.UID = ev.UID
	if p.Attendees != nil && sameGuests(*p.Attendees, p.Base.Guests) {
		p.Attendees = nil // an absent list stays as it is on the server
	}
	if p.Scope == "this" {
		p.Fields.Repeat = base.Repeat
		p.Attendees = nil // the guest list belongs to the whole series
	}
	if p.Fields.Repeat.Freq == "custom" {
		if base.Repeat.Freq != "custom" || p.Scope == "all" && p.Fields.AllDay != base.AllDay {
			return nil, fail("custom_repeat", "This event repeats in its own way, which only stays while “All day” is unchanged.")
		}
	} else if _, err := newLocal(p.Calendar, p.UID, p.Fields, e.now()); err != nil {
		return nil, err // the Calendar core refuses it, so the server would too
	}
	if p.Scope == "this" {
		p.Fields.Repeat = Repeat{}
		base.Repeat = Repeat{}
	}
	if e.demo != nil {
		return map[string]string{"uid": p.UID}, e.demo.update(p.eventRef, p.Fields, p.Attendees, e.now())
	}
	if err := e.queue(Op{Kind: "event.update", Calendar: p.Calendar, UID: p.UID, ETag: etag, Scope: p.Scope, RID: p.RID,
		Fields: &p.Fields, Base: &base, Attendees: p.Attendees, Guests: p.Base.Guests, Title: p.Fields.Title}, p.Problem); err != nil {
		return nil, err
	}
	return map[string]string{"uid": p.UID}, nil
}

func (e *Engine) createEvent(calendar string, f Fields, attendees *[]string, problem int64) (any, error) {
	c := e.state.calendar(calendar)
	if c == nil || !c.writable() || !c.holds("VEVENT") {
		return nil, fail("read_only", "Choose a calendar you can add events to.")
	}
	uid := localUID(e.state.NextID)
	l, err := newLocal(calendar, uid, f, e.now())
	if err != nil {
		return nil, err
	}
	if attendees != nil && len(*attendees) == 0 {
		attendees = nil
	}
	if e.demo != nil {
		e.state.id()
		e.demo.add(l, attendees)
		return map[string]string{"uid": uid}, nil
	}
	if err := e.queue(Op{Kind: "event.create", Calendar: calendar, UID: uid, Fields: &f, Attendees: attendees, Title: f.Title}, problem); err != nil {
		return nil, err
	}
	return map[string]string{"uid": uid}, nil
}

// dropUnsent removes every queued change to an item the server has never seen. It reports false
// when the item's create is on the wire or may already have arrived.
func (e *Engine) dropUnsent(uid string) (bool, error) {
	if !isLocal(uid) {
		return false, nil
	}
	for _, op := range e.state.Outbox {
		if op.UID == uid && (op.ID == e.sending || op.Uncertain || op.Done != nil) {
			return false, nil
		}
	}
	return true, e.change(func() {
		e.state.Outbox = slices.DeleteFunc(e.state.Outbox, func(op Op) bool { return op.UID == uid })
	})
}

func (e *Engine) deleteEvent(r eventRef) (any, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if r.Scope != "this" {
		r.Scope, r.RID = "all", ""
	}
	ev, err := e.writableEvent(r)
	if err != nil {
		return nil, err
	}
	if e.demo != nil {
		return none{}, e.demo.delete(r, e.now())
	}
	if err := e.stale(r.Calendar, r.UID, r.ETag, ev.ETag); err != nil {
		return nil, err
	}
	r.UID = ev.UID
	if r.Scope == "all" {
		if gone, err := e.dropUnsent(r.UID); gone || err != nil {
			return none{}, err
		}
	}
	return none{}, e.queue(Op{Kind: "event.delete", Calendar: r.Calendar, UID: r.UID, ETag: ev.ETag, Scope: r.Scope, RID: r.RID, Title: ev.Title}, 0)
}

func (e *Engine) rsvp(p struct {
	eventRef
	Answer string `json:"answer"`
}) (any, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !slices.Contains([]string{"ACCEPTED", "TENTATIVE", "DECLINED"}, p.Answer) {
		return nil, fail("bad_request", "Answer yes, maybe or no.")
	}
	if p.Scope != "this" {
		p.Scope, p.RID = "all", ""
	}
	ev, err := e.writableEvent(p.eventRef)
	if err != nil {
		return nil, err
	}
	if ev.MyStatus == "" {
		return nil, fail("not_invited", "You are not invited to this event.")
	}
	if e.demo != nil {
		return none{}, e.demo.answer(p.eventRef, e.state.Email, p.Answer)
	}
	if err := e.stale(p.Calendar, p.UID, p.ETag, ev.ETag); err != nil {
		return nil, err
	}
	asked := ev.fields(p.Scope, e.viewer) // the times this answers
	return none{}, e.queue(Op{Kind: "event.rsvp", Calendar: p.Calendar, UID: ev.UID, ETag: ev.ETag, Scope: p.Scope, RID: p.RID, Base: &asked, Partstat: p.Answer, Title: ev.Title}, 0)
}

// invitationsLocked lists each meeting someone else invited the person to once, by its next
// occurrence, unanswered ones first.
func (e *Engine) invitationsLocked() []Event {
	from := e.now()
	seen := map[string]bool{}
	out := []Event{}
	events := e.between(from, from.Add(300*24*time.Hour))
	slices.SortStableFunc(events, func(a, b Event) int { return cmp.Compare(sortKey(&a, e.viewer), sortKey(&b, e.viewer)) })
	for _, ev := range events {
		if k := ev.CalendarID + "/" + ev.UID; ev.MyStatus != "" && !seen[k] {
			seen[k] = true
			out = append(out, ev)
		}
	}
	slices.SortStableFunc(out, func(a, b Event) int {
		return cmp.Compare(boolInt(a.MyStatus != "NEEDS-ACTION"), boolInt(b.MyStatus != "NEEDS-ACTION"))
	})
	return out
}

func sortKey(e *Event, viewer *time.Location) int64 {
	s, _, _ := e.span(viewer)
	return s.Unix()
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (e *Engine) invitations(none) (any, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.open(); err != nil {
		return nil, err
	}
	return e.invitationsLocked(), nil
}

func (e *Engine) dismissProblem(p struct {
	ID int64 `json:"id"`
}) (any, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.open(); err != nil {
		return nil, err
	}
	if err := e.change(func() { e.state.dropProblem(p.ID) }); err != nil {
		return nil, err
	}
	return e.statusLocked(), nil
}

// answerUnclear takes the person's word on a new item whose first try had no clear answer: the one on the
// server is it, or it is not and this one is sent.
func (e *Engine) answerUnclear(p struct {
	ID   int64 `json:"id"`
	Same bool  `json:"same"`
}) (any, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.open(); err != nil {
		return nil, err
	}
	i := slices.IndexFunc(e.state.Outbox, func(op Op) bool { return op.ID == p.ID && op.Ask != nil })
	if i < 0 {
		return e.statusLocked(), nil
	}
	op := e.state.Outbox[i]
	like := op.Ask.Like
	var err error
	switch {
	case p.Same && len(like) > 0:
		err = e.stored(op, like[0].saved)
	case p.Same: // it is among the entries nobody can read, so later changes to it go back to the person
		err = e.change(func() {
			e.state.Outbox = slices.DeleteFunc(e.state.Outbox, func(o Op) bool {
				if o.Calendar != op.Calendar || o.UID != op.UID {
					return false
				}
				if o.ID != op.ID && !strings.HasSuffix(o.Kind, ".delete") {
					e.state.Problems = append(e.state.Problems, e.problem(o, nil, fail("unreadable", "The server's copy of it cannot be read, so this later change was not sent.")))
				}
				return true
			})
		})
	default:
		err = e.change(func() {
			o := &e.state.Outbox[i]
			if len(like) > 0 {
				o.Known = append(slices.Clone(o.Known), like[0].UID)
				like = like[1:]
			}
			o.Ask = &Ask{Like: like}
			if len(like) == 0 {
				o.Ask, o.Uncertain = nil, false
			}
		})
	}
	if err != nil {
		return nil, err
	}
	return e.statusLocked(), nil
}

// seeAside remembers that the person was told of the copies put aside.
func (e *Engine) seeAside(none) (any, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.state != nil && e.store != nil {
		if err := e.change(func() { e.state.AsideSeen = len(e.store.aside()) }); err != nil {
			return nil, err
		}
	}
	return e.statusLocked(), nil
}

// Alert is one desktop notification to show now.
type Alert struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"` // event or task
	Title string `json:"title"`
	Start string `json:"start"`
	// AllDay: Start is a date.
	AllDay   bool   `json:"all_day"`
	Location string `json:"location,omitempty"`
}

// maxCatchUp bounds how far back a reminder is still worth showing, for example after sleep.
const maxCatchUp = time.Hour

// reminders answers what came due since the last call. lead is minutes before a timed event; an
// all-day event is announced at 9:00 on its first day. A task brings its own reminders.
func (e *Engine) reminders(p struct {
	Lead int `json:"lead"`
}) (any, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := []Alert{}
	if e.open() != nil {
		return out, nil
	}
	now := e.now()
	since := later(e.seen, now.Add(-maxCatchUp))
	e.seen = now
	due := func(at time.Time) bool { return at.After(since) && !at.After(now) }
	if p.Lead >= 0 {
		lead := time.Duration(min(p.Lead, 7*24*60)) * time.Minute
		for _, ev := range e.between(since.Add(-24*time.Hour), now.Add(lead+time.Minute)) {
			start, _, ok := ev.span(e.viewer)
			if !ok || ev.Cancelled || ev.MyStatus == "DECLINED" || e.state.Hidden[ev.CalendarID] {
				continue
			}
			at := start.Add(-lead)
			if ev.AllDay {
				at, _ = taskTime(ev.Start, e.viewer)
			}
			if due(at) {
				out = append(out, Alert{ID: ev.UID + "/" + ev.Start, Kind: "event", Title: ev.Title, Start: ev.Start, AllDay: ev.AllDay, Location: ev.Location})
			}
		}
	}
	for _, t := range overlayTasks(e.state.Tasks, e.state.Outbox) {
		if t.Status == "COMPLETED" || t.Status == "CANCELLED" {
			continue
		}
		anchorText := cmp.Or(t.Due, t.Start)
		for _, r := range t.Reminders {
			var at time.Time
			var err error
			switch {
			case r.At != "":
				at, err = time.Parse(time.RFC3339, r.At)
			case r.BeforeMin != nil && anchorText != "":
				at, err = taskTime(anchorText, e.viewer)
				at = at.Add(-time.Duration(*r.BeforeMin) * time.Minute)
			default:
				continue
			}
			if err == nil && due(at) {
				out = append(out, Alert{ID: "task/" + t.UID, Kind: "task", Title: t.Title, Start: anchorText, AllDay: len(anchorText) == len(time.DateOnly)})
				break
			}
		}
	}
	return out, nil
}

// taskTime reads a due or start value; a date alone means 9:00 on the clock that day, also when the
// clock changed that night.
func taskTime(s string, viewer *time.Location) (time.Time, error) {
	if d, err := time.Parse(time.DateOnly, s); err == nil {
		return time.Date(d.Year(), d.Month(), d.Day(), 9, 0, 0, 0, viewer), nil
	}
	return time.Parse(time.RFC3339, s)
}
