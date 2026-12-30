package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

const (
	windowBack  = 92 * 24 * time.Hour
	windowAhead = 300 * 24 * time.Hour
	maxTries    = 3
	maxExtra    = 24
)

// api is a client for the signed-in session, or nil when nothing is open.
func (e *Engine) api() *client {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed() {
		return nil
	}
	return e.client()
}

// client is a client for the session, also while the server is still being asked about it. The caller holds mu.
func (e *Engine) client() *client {
	if e.session == nil || e.expired {
		return nil
	}
	s := *e.session
	return &client{http: e.http, origin: s.Origin, session: &s, renewed: func(csrf string) {
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.session != nil && e.session.Cookie == s.Cookie {
			e.session.CSRF = csrf
		}
	}}
}

// speaksFor reports whether api's session is still the signed-in one. The caller holds mu.
func (e *Engine) speaksFor(api *client) bool {
	return e.session != nil && e.state != nil && e.session.Cookie == api.session.Cookie
}

// within bounds a request of the signed-in session, which ends with the session.
func (e *Engine) within(d time.Duration) (context.Context, context.CancelFunc) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return context.WithTimeout(e.life, d)
}

// sync sends the queued changes in order, then reads the server's calendars, events and tasks.
// A second call while one runs returns at once.
func (e *Engine) sync(none) (any, error) {
	if !e.syncing.TryLock() {
		return e.status(), nil
	}
	return e.synced()
}

// syncAfter waits for a running sync to end, then syncs: one that began before a change may have
// read the server before it.
func (e *Engine) syncAfter() (any, error) {
	e.syncing.Lock()
	return e.synced()
}

// synced is sync with syncing held, which it lets go.
func (e *Engine) synced() (any, error) {
	defer e.syncing.Unlock()
	e.mu.Lock()
	api, asking := e.client(), e.asking
	if e.expired && e.lost {
		e.refuse() // the disk may take it now
	}
	e.mu.Unlock()
	if api == nil {
		return e.status(), nil
	}
	ctx, cancel := e.within(5 * time.Minute)
	defer cancel()
	var err error
	if asking {
		err = e.ask(ctx, api)
	}
	if err == nil {
		err = e.lookAgain(ctx, api)
	}
	if err == nil {
		err = e.push(ctx, api)
	}
	if full := err; err == nil || codeOf(err) == "quota" { // a full server can still be read
		err = cmp.Or(e.pull(ctx, api), full)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.heard(ctx, err); err != nil {
		return nil, err
	}
	return e.statusLocked(), nil
}

// ask opens a kept account when the server says yes to its session, and that it is this account's.
func (e *Engine) ask(ctx context.Context, api *client) error {
	if _, err := api.sameUser(ctx); err != nil {
		return err
	}
	if _, _, err := e.readCalendars(ctx, api); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.speaksFor(api) {
		return errSignedOut
	}
	e.confirm()
	return nil
}

// heard records what a failed request says about the connection, and passes on only an error
// the person must see. A request that ended with its session (ctx) says nothing about the connection.
// The caller holds mu.
func (e *Engine) heard(ctx context.Context, err error) error {
	switch {
	case err == nil:
		e.offline = false
		return nil
	case ctx.Err() == context.Canceled:
		return errSignedOut
	case statusOf(err) == http.StatusUnauthorized, codeOf(err) == "password_change_required":
		// The answer is the same for every reason a session can end, so none is given. It is written
		// down: after a restart nothing opens either. The work that waits stays.
		e.refuse()
		return nil
	case codeOf(err) == "quota": // it was reached, and only the person can make room
		e.offline = false
		return err
	case retryable(err):
		e.offline = true
		return nil
	}
	return err
}

// push sends what waits. A change the server has no room for stays in the queue for the next time, and does not
// hold up the others: one of them may be the delete that makes room.
func (e *Engine) push(ctx context.Context, api *client) error {
	var full error
	later := map[int64]bool{}
	for {
		op, err := e.next(api, later)
		if op == nil {
			return cmp.Or(err, full)
		}
		uid, etag, err := e.send(ctx, api, op)
		if err := e.settle(api, *op, uid, etag, err); codeOf(err) == "quota" {
			full, later[op.ID] = err, true
		} else if err != nil {
			return err
		}
	}
}

// settleTime is how long a request without an answer may still be at work on the server. Only after that
// does "it is not there" mean that it was not stored.
const settleTime = time.Minute

// next is a copy of the outbox's first change that can be sent, or nil when there is none. A new item whose
// first try is unclear waits, as do those in later, and with it whatever builds on it; the rest goes on.
func (e *Engine) next(api *client, later map[int64]bool) (*Op, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.speaksFor(api) {
		return nil, errSignedOut
	}
	now, held := e.now(), map[[2]string]bool{}
	for _, op := range e.state.Outbox {
		since := now.Sub(op.Sent)
		waits := later[op.ID] || op.Ask != nil || op.creates() && op.Uncertain && op.Done == nil && since >= 0 && since < settleTime
		if op.Task != nil && op.Task.Parent != nil {
			waits = waits || held[[2]string{op.Calendar, *op.Task.Parent}]
		}
		if item := [2]string{op.Calendar, op.UID}; waits || held[item] {
			held[item] = true
			continue
		}
		e.sending = op.ID
		return &op, nil
	}
	return nil, nil
}

// settle records the outcome of a change that was sent and reports why sending must stop.
func (e *Engine) settle(api *client, op Op, uid, etag string, err error) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.sending = 0
	at := slices.IndexFunc(e.stateOutbox(), func(o Op) bool { return o.ID == op.ID })
	if !e.speaksFor(api) || at < 0 {
		return errSignedOut
	}
	switch {
	case err == nil:
		if err := e.stored(op, saved{uid, etag}); err != nil {
			// The server has it and this device cannot write that down. It stays in the queue as sent,
			// so it is not sent again; on the disk it is marked as maybe sent.
			e.state.Outbox[at].Done = &saved{uid, etag}
			return errNoRoom
		}
	case codeOf(err) == "ask":
		e.state.Outbox[at] = op
		e.save()
	case !refused(err):
		e.state.Outbox[at] = op // keeps what sending learned: a merge, a new version, an unanswered create
		e.save()
		return err
	default:
		if e.change(func() {
			rest := slices.Delete(e.state.Outbox, at, at+1)
			e.state.Outbox = rest
			if codeOf(err) != "not_found" || !strings.HasSuffix(op.Kind, ".delete") {
				e.state.Problems = append(e.state.Problems, e.problem(op, rest, err))
			}
			if strings.HasSuffix(op.Kind, ".create") {
				// Later changes to an item that was never made are part of the problem now.
				e.state.Outbox = slices.DeleteFunc(rest, func(o Op) bool { return o.Calendar == op.Calendar && o.UID == op.UID })
			}
		}) != nil {
			e.state.Outbox[at] = op // it is sent again, and refused again
			return errNoRoom
		}
	}
	return nil
}

var errNoRoom = fail("not_saved", "This device cannot save right now. Check the free space.")

// stateOutbox is the queue, empty while signed out. The caller holds mu.
func (e *Engine) stateOutbox() []Op {
	if e.state == nil {
		return nil
	}
	return e.state.Outbox
}

// remember writes down what is about to be sent, and answers nil only when that will last. The caller does not
// hold mu.
func (e *Engine) remember(api *client, op Op) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	at := slices.IndexFunc(e.stateOutbox(), func(o Op) bool { return o.ID == op.ID })
	if !e.speaksFor(api) || at < 0 {
		return errSignedOut
	}
	before := e.state.Outbox[at]
	e.state.Outbox[at] = op
	if e.save() == written {
		return nil
	}
	// When the disk has the mark after all, it says "maybe sent" of something that was not: that is only looked
	// up once more.
	e.state.Outbox[at] = before
	return errNoRoom
}

// stored takes a change that the server has out of the queue, and moves what was made on top of it on. The
// caller holds mu.
func (e *Engine) stored(op Op, now saved) error {
	uid, etag := now.UID, now.ETag
	err := e.change(func() {
		rest := slices.DeleteFunc(e.state.Outbox, func(o Op) bool { return o.ID == op.ID })
		e.state.Outbox = rest
		e.absorb(op, uid, etag)
		for i := range rest {
			o := &rest[i]
			if o.Calendar != op.Calendar {
				continue
			}
			if o.UID == op.UID {
				// Only a change made on top of this one moves on with it. One made from an older version
				// keeps that, so the server's answer to it leads to a merge.
				if o.ETag == op.ETag {
					o.ETag = cmp.Or(etag, o.ETag)
				}
				o.UID = cmp.Or(uid, o.UID)
			}
			if uid != "" && o.Task != nil && o.Task.Parent != nil && *o.Task.Parent == op.UID {
				step := *o.Task // the state before keeps its own
				step.Parent = &uid
				o.Task = &step
			}
		}
	})
	if err == nil {
		e.replaced(version{op.Calendar, op.UID, op.ETag}, cmp.Or(uid, op.UID), etag)
		if strings.HasPrefix(op.Kind, "event.") {
			e.extra = nil
		}
	}
	return err
}

// problem gives a refused change back to the person, with the later changes to an item that was
// never made. The caller holds mu.
func (e *Engine) problem(op Op, rest []Op, err error) Problem {
	message := fail("internal", "Something went wrong.")
	_ = errors.As(err, &message)
	p := Problem{ID: e.state.id(), Kind: op.Kind, Title: op.Title, Message: message.Msg, Calendar: op.Calendar,
		Fields: op.Fields, Guests: op.Attendees, Task: op.Task}
	if code := codeOf(err); (code == "conflict" || code == "unclear") && strings.HasSuffix(op.Kind, ".update") {
		p.UID, p.RID, p.Scope, p.Base = op.UID, op.RID, op.Scope, op.Base
	}
	p.Unclear = codeOf(err) == "unclear"
	if strings.HasSuffix(op.Kind, ".create") {
		for _, o := range rest {
			if o.Calendar != op.Calendar || o.UID != op.UID || !strings.HasSuffix(o.Kind, ".update") {
				continue
			}
			if o.Fields != nil && o.Scope != "this" {
				p.Fields, p.Title = o.Fields, o.Title
				if o.Attendees != nil {
					p.Guests = o.Attendees
				}
			}
			if o.Task != nil {
				p.Task = p.Task.with(o.Task)
				p.Title = *p.Task.Title
			}
		}
	}
	return p
}

// absorb writes a sent change into the offline copy, so it does not flicker away before the
// next read. The caller holds mu.
func (e *Engine) absorb(op Op, uid, etag string) {
	op.UID = cmp.Or(uid, op.UID)
	if strings.HasPrefix(op.Kind, "task.") {
		e.state.Tasks = overlayTasks(e.state.Tasks, []Op{op})
		for i := range e.state.Tasks {
			if t := &e.state.Tasks[i]; t.UID == op.UID && t.CalendarID == op.Calendar {
				t.ETag, t.Pending = cmp.Or(etag, t.ETag), false
			}
		}
		return
	}
	from, to := e.state.WindowFrom, e.state.WindowTo
	if from.IsZero() {
		return
	}
	e.state.Events = overlay(e.state.Events, []Op{op}, e.state.Email, from, to, e.viewer, e.now())
	for i := range e.state.Events {
		if ev := &e.state.Events[i]; ev.UID == op.UID && ev.CalendarID == op.Calendar {
			ev.ETag, ev.Pending = cmp.Or(etag, ev.ETag), false
		}
	}
}

type eventBody struct {
	Fields
	Scope        string    `json:"scope,omitempty"`
	RecurrenceID string    `json:"recurrence_id,omitempty"`
	Attendees    *[]string `json:"attendees,omitempty"`
}

func (e *Engine) zoneQuery() url.Values {
	e.mu.Lock()
	defer e.mu.Unlock()
	return url.Values{"tz": {e.viewer.String()}}
}

// send makes one queued change on the server, merging with a change made elsewhere. op is the
// caller's copy; what send learns stays in it.
func (e *Engine) send(ctx context.Context, api *client, op *Op) (uid, etag string, err error) {
	if op.Done != nil { // only this device's own note of it is missing
		return op.Done.UID, op.Done.ETag, nil
	}
	switch op.Kind {
	case "event.create", "task.create":
		return e.sendCreate(ctx, api, op)
	}
	path := "/api/events/"
	if strings.HasPrefix(op.Kind, "task.") {
		path = "/api/tasks/"
	}
	path += url.PathEscape(op.Calendar) + "/" + url.PathEscape(op.UID)
	// It may be there already, from a try whose answer never came or could not be written down.
	again := op.Uncertain
	if again {
		if done, etag, err := e.landed(ctx, api, op, false); done || err != nil {
			return "", etag, err
		}
	}
	for {
		var out saved
		unsent := *op
		op.Uncertain, op.Sent = true, e.clock()
		if err := e.remember(api, *op); err != nil {
			*op = unsent
			return "", "", err
		}
		switch op.Kind {
		case "event.update":
			_, err = api.do(ctx, http.MethodPut, path, nil, op.ETag, eventBody{Fields: *op.Fields, Scope: op.Scope, RecurrenceID: op.RID, Attendees: op.Attendees}, &out)
		case "event.rsvp":
			_, err = api.do(ctx, http.MethodPost, path+"/rsvp", nil, op.ETag, map[string]string{"partstat": op.Partstat, "recurrence_id": op.RID}, &out)
		case "task.update":
			_, err = api.do(ctx, http.MethodPatch, path, e.zoneQuery(), op.ETag, op.Task, &out)
		case "event.delete":
			var q url.Values
			if op.Scope == "this" {
				q = url.Values{"scope": {"this"}, "recurrence_id": {op.RID}}
				_, err = api.do(ctx, http.MethodDelete, path, q, op.ETag, nil, nil)
			} else {
				_, err = api.do(ctx, http.MethodDelete, path, nil, op.ETag, nil, nil)
			}
		case "task.delete":
			_, err = api.do(ctx, http.MethodDelete, path, nil, op.ETag, nil, nil)
		default:
			return "", "", fail("internal", "This change cannot be sent.")
		}
		if known, ok := err.(*Error); ok && !known.sent { // it was refused, or never left this device
			op.Uncertain = again
		}
		if s := statusOf(err); s != http.StatusPreconditionFailed && s != http.StatusPreconditionRequired {
			return "", out.ETag, err
		}
		op.Uncertain = false
		if again { // the first try may have changed it
			done, etag, err := e.landed(ctx, api, op, true)
			if err == nil && !done {
				err = errUnknown
			}
			return "", etag, err
		}
		// It changed elsewhere since the person saw it.
		if op.Tries++; op.Tries > maxTries {
			return "", "", fail("conflict", "It keeps changing on another device. Your change was not saved.")
		}
		if err := e.rebase(ctx, api, op); err != nil {
			return "", "", err
		}
	}
}

var errUnknown = fail("unclear", "The server did not say whether it saved this change, and the entry looks different now. Look at it, and make the change again if you still want it.")

// landed looks whether an earlier try of op, whose answer nobody has, reached the server. done: it did. Otherwise
// nil means that the server still has the version op was made from, or that this list does not show the item:
// then the version in the request decides, which the server takes only once. refused: the server just said
// that it has another version.
func (e *Engine) landed(ctx context.Context, api *client, op *Op, refused bool) (done bool, etag string, err error) {
	still := fail("conflict", "It changed on another device, so it was not deleted. Look at it and delete it again if you still want to.")
	if strings.HasPrefix(op.Kind, "task.") {
		list, _, err := e.readTasks(ctx, api)
		if err != nil {
			return false, "", err
		}
		i := slices.IndexFunc(list, func(t Task) bool { return t.CalendarID == op.Calendar && t.UID == op.UID })
		switch {
		case i < 0:
			return false, "", nil
		case op.Kind == "task.update" && op.Task.in(&list[i]):
			return true, list[i].ETag, nil
		case list[i].ETag == op.ETag && !refused:
			return false, "", nil
		case op.Kind == "task.delete":
			return false, "", still
		}
		return false, "", errUnknown
	}
	found, hidden, err := e.findOnServer(ctx, api, op)
	if err != nil {
		return false, "", err
	}
	if found == nil {
		// One occurrence of a series that is there and in another version is gone.
		return refused && !hidden && op.Kind == "event.delete" && op.Scope == "this", "", nil
	}
	e.mu.Lock()
	viewer, guests := e.viewer, []string{}
	if e.state != nil {
		guests = e.guests(found)
	}
	e.mu.Unlock()
	switch {
	case op.Kind == "event.update" && op.in(found, guests, viewer), op.Kind == "event.rsvp" && found.MyStatus == op.Partstat:
		return true, found.ETag, nil
	case found.ETag == op.ETag && !refused:
		return false, "", nil
	case op.Kind == "event.delete":
		return false, "", still
	}
	return false, "", errUnknown
}

var errUnreadable = fail("conflict", "The server's copy of it could not be read, so nothing was overwritten.")

var errBothChanged = fail("conflict", "The same part was changed on another device, so nothing was overwritten.")

// rebase puts op on top of the server's present version. A deletion is not carried over to a
// version the person has not seen.
func (e *Engine) rebase(ctx context.Context, api *client, op *Op) error {
	if op.Kind == "event.delete" && op.Scope != "this" || op.Kind == "task.delete" {
		return fail("conflict", "It changed on another device, so it was not deleted. Look at it and delete it again if you still want to.")
	}
	if op.Kind == "task.update" {
		list, lost, err := e.readTasks(ctx, api)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(list, func(t Task) bool { return t.CalendarID == op.Calendar && t.UID == op.UID })
		if i < 0 && lost.may([3]string{op.Calendar, op.UID, ""}) {
			return errUnreadable
		}
		if i < 0 {
			return fail("not_found", "This task was deleted on another device.")
		}
		theirs := list[i]
		if op.TaskBase != nil && clashTask(op.TaskBase, op.Task, &theirs) {
			return errBothChanged
		}
		// Only the edited fields are sent, so the rest stays the server's.
		op.ETag, op.TaskBase = theirs.ETag, &theirs
		return nil
	}
	e.mu.Lock()
	viewer := e.viewer
	e.mu.Unlock()
	found, hidden, err := e.findOnServer(ctx, api, op)
	if err != nil {
		return err
	}
	if found == nil && hidden {
		return errUnreadable
	}
	if found == nil {
		return fail("not_found", "This event was deleted or moved on another device.")
	}
	op.ETag = found.ETag
	if op.Kind == "event.rsvp" && op.Base != nil && !op.Base.sameTimes(found.fields(op.Scope, viewer)) {
		return fail("conflict", "Its time was changed meanwhile, so your answer was not sent. Look at it and answer again.")
	}
	if op.Kind == "event.update" {
		theirs := found.fields(op.Scope, viewer)
		if op.Scope == "this" {
			theirs.Repeat = Repeat{}
		}
		merged := merge(*op.Base, *op.Fields, theirs)
		both := clash(*op.Base, *op.Fields, theirs)
		op.Fields, op.Base = &merged, &theirs
		if op.Attendees != nil {
			e.mu.Lock()
			now := e.guests(found)
			e.mu.Unlock()
			list := mergeGuests(op.Guests, *op.Attendees, now)
			op.Attendees, op.Guests = &list, now
		}
		if both {
			return errBothChanged
		}
	}
	return nil
}

// findOnServer is the event op is about as the server has it now, or nil. hidden: an entry nobody can read may
// be it.
func (e *Engine) findOnServer(ctx context.Context, api *client, op *Op) (found *Event, hidden bool, err error) {
	near := e.clock()
	if op.Base != nil {
		if s, _, ok := spanOf(op.Base.Start, op.Base.End, op.Base.AllDay, time.UTC); ok {
			near = s
		}
	}
	for _, at := range []time.Time{near, e.clock()} {
		events, lost, err := e.readEvents(ctx, api, at.Add(-maxRange/2), at.Add(maxRange/2), op.Calendar)
		if err != nil {
			return nil, false, err
		}
		hidden = hidden || lost.mayItem(op.Calendar, op.UID)
		for i := range events {
			if events[i].UID == op.UID && (op.RID == "" || events[i].RecurrenceID == op.RID) {
				return &events[i], hidden, nil
			}
		}
	}
	return nil, hidden, nil
}

// sendCreate makes a new item. The server names items itself and takes no name or key from the app, so
// sending again after an unclear answer could make a second one. So the try is written down before it
// goes out, and after an unclear one nothing is sent again before the person says so: the server's list only
// tells what to ask. It may be old, the item may have been changed or moved since, and one that looks the
// same may come from another device.
func (e *Engine) sendCreate(ctx context.Context, api *client, op *Op) (uid, etag string, err error) {
	if op.Uncertain {
		like, hidden, err := e.lookAlikes(ctx, api, op)
		if err != nil {
			return "", "", err
		}
		op.Ask = &Ask{Like: like, Hidden: hidden}
		return "", "", fail("ask", "Is it there already?")
	} else {
		e.mu.Lock()
		known := e.knownUIDs(op.Calendar)
		e.mu.Unlock()
		for _, uid := range op.Known { // and what the person said is another one
			if !slices.Contains(known, uid) {
				known = append(known, uid)
			}
		}
		op.Known = known
	}
	unsent := *op
	op.Uncertain, op.Sent = true, e.clock()
	if err := e.remember(api, *op); err != nil {
		*op = unsent
		return "", "", err
	}
	var out saved
	path := "/api/calendars/" + url.PathEscape(op.Calendar)
	if op.Kind == "task.create" {
		_, err = api.do(ctx, http.MethodPost, path+"/tasks", nil, "", op.Task, &out)
	} else {
		_, err = api.do(ctx, http.MethodPost, path+"/events", nil, "", eventBody{Fields: *op.Fields, Attendees: op.Attendees}, &out)
	}
	if err == nil && out.UID == "" {
		err = &Error{Status: http.StatusOK, Code: "bad_response", Msg: "The server's answer was not understood.", sent: true}
	}
	if known, ok := err.(*Error); ok && !known.sent { // it was refused, or never left this device
		op.Uncertain = false
	}
	return out.UID, out.ETag, err
}

// lookAgain looks once more for the items a question is open about: what can be said about them may have
// changed.
func (e *Engine) lookAgain(ctx context.Context, api *client) error {
	e.mu.Lock()
	ops := slices.Clone(e.stateOutbox())
	e.mu.Unlock()
	for _, op := range ops {
		if op.Ask == nil {
			continue
		}
		like, hidden, err := e.lookAlikes(ctx, api, &op)
		if err != nil {
			return err
		}
		e.mu.Lock()
		at := slices.IndexFunc(e.stateOutbox(), func(o Op) bool { return o.ID == op.ID && o.Ask != nil })
		if e.speaksFor(api) && at >= 0 {
			e.state.Outbox[at].Ask = &Ask{Like: like, Hidden: hidden}
		}
		e.mu.Unlock()
	}
	return nil
}

func (e *Engine) clock() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.now()
}

func (e *Engine) knownUIDs(calendar string) []string {
	seen := map[string]bool{}
	for _, ev := range e.state.Events {
		if ev.CalendarID == calendar {
			seen[ev.UID] = true
		}
	}
	for _, t := range e.state.Tasks {
		if t.CalendarID == calendar {
			seen[t.UID] = true
		}
	}
	out := make([]string, 0, len(seen))
	for uid := range seen {
		out = append(out, uid)
	}
	slices.Sort(out)
	return out
}

// lookAlikes lists what is new in the calendar since op was first sent and has its title or its time. hidden:
// an entry that cannot be read may be it.
func (e *Engine) lookAlikes(ctx context.Context, api *client, op *Op) (like []Alike, hidden bool, err error) {
	if op.Kind == "task.create" {
		list, lost, err := e.readTasks(ctx, api)
		if err != nil {
			return nil, false, err
		}
		for _, t := range list {
			if t.CalendarID == op.Calendar && t.Title == *op.Task.Title && !slices.Contains(op.Known, t.UID) {
				like = append(like, Alike{saved: saved{t.UID, t.ETag}, Title: t.Title, Start: t.Due, AllDay: len(t.Due) == len(time.DateOnly)})
			}
		}
		return like, lost.mayBeNew(op.Calendar, op.Known), nil
	}
	s, end, ok := spanOf(op.Fields.Start, op.Fields.End, op.Fields.AllDay, time.UTC)
	if !ok {
		return nil, true, nil
	}
	var events []Event
	var lost unread
	// It may have been moved on another device since. A full calendar is searched nearer by.
	for _, near := range []time.Duration{maxRange / 3, 24 * time.Hour} {
		events, lost, err = e.readEvents(ctx, api, s.Add(-near), s.Add(min(end.Sub(s), maxRange/3)+near), op.Calendar)
		if code := codeOf(err); code != "too_many_instances" && code != "too_large" {
			break
		}
	}
	if err != nil {
		return nil, false, err
	}
	seen := slices.Clone(op.Known)
	mine := Fields{Start: op.Fields.Start, End: op.Fields.End, AllDay: op.Fields.AllDay}
	for _, ev := range events {
		times := Fields{Start: ev.SeriesStart, End: ev.SeriesEnd, AllDay: ev.AllDay}
		if (ev.Title == op.Fields.Title || times.sameTimes(mine)) && !slices.Contains(seen, ev.UID) {
			seen = append(seen, ev.UID)
			like = append(like, Alike{saved: saved{ev.UID, ev.ETag}, Title: ev.Title, Start: ev.Start, AllDay: ev.AllDay})
		}
	}
	return like, lost.mayBeNew(op.Calendar, op.Known), nil
}

// readEvents lists occurrences in [from, to), at most the server's 400 days. Entries with
// times that do not read are left out and counted.
func (e *Engine) readEvents(ctx context.Context, api *client, from, to time.Time, calendar string) (events []Event, lost unread, err error) {
	q := e.zoneQuery()
	q.Set("start", from.UTC().Format(time.RFC3339))
	q.Set("end", to.UTC().Format(time.RFC3339))
	if calendar != "" {
		q.Set("calendar", calendar)
	}
	var list []json.RawMessage
	if err := api.get(ctx, "/api/events", q, &list); err != nil {
		return nil, lost, err
	}
	return readable(list, func(ev *Event) bool {
		_, _, ok := ev.span(time.UTC)
		return ok && ev.UID != "" && ev.CalendarID != ""
	})
}

func eventName(ev *Event) [3]string { return [3]string{ev.CalendarID, ev.UID, ev.RecurrenceID} }
func taskName(t *Task) [3]string    { return [3]string{t.CalendarID, t.UID, ""} }
func calendarName(c *Calendar) [3]string {
	return [3]string{"", c.ID, ""}
}

// maxListed bounds how many entries one answer may hold. The server's own limits are 5000 events and
// 5000 tasks.
const maxListed = 10_000

// unread is what a list held and nobody can read: how many entries, the names (calendar, item, occurrence)
// of those that still have one, and how many have none.
type unread struct {
	count    int
	names    map[[3]string]bool
	nameless int
}

// may reports whether an item missing from the list may be one of the unread ones.
func (u unread) may(name [3]string) bool { return u.nameless > 0 || u.names[name] }

// mayItem is may for any occurrence of an item.
func (u unread) mayItem(calendar, uid string) bool {
	for name := range u.names {
		if name[0] == calendar && name[1] == uid {
			return true
		}
	}
	return u.nameless > 0
}

// mayBeNew reports whether one of the unread entries may be an item that was not there before.
func (u unread) mayBeNew(calendar string, known []string) bool {
	for name := range u.names {
		if name[0] == calendar && !slices.Contains(known, name[1]) {
			return true
		}
	}
	return u.nameless > 0
}

// readable decodes a list entry by entry, so that a bad one never hides the rest. lost says what is left out.
func readable[T any](list []json.RawMessage, valid func(*T) bool) (out []T, lost unread, err error) {
	if len(list) > maxListed {
		return nil, lost, &Error{Status: http.StatusOK, Code: "too_large", Msg: "The server's answer is too large."}
	}
	out, lost.names = make([]T, 0, len(list)), map[[3]string]bool{}
	for _, raw := range list {
		var v T
		if json.Unmarshal(raw, &v) == nil && valid(&v) {
			out = append(out, v)
			continue
		}
		lost.count++
		if name, ok := nameIn(raw); ok {
			lost.names[name] = true
		} else {
			lost.nameless++
		}
	}
	return out, lost, nil
}

// nameIn reads only the name of an entry, whatever else is wrong with it.
func nameIn(raw json.RawMessage) (name [3]string, ok bool) {
	var parts map[string]json.RawMessage
	if json.Unmarshal(raw, &parts) != nil {
		return name, false
	}
	for i, key := range []string{"calendar_id", "uid", "recurrence_id"} {
		if text, there := parts[key]; there && json.Unmarshal(text, &name[i]) != nil {
			return name, false
		}
	}
	if id, there := parts["id"]; there && name[1] == "" && json.Unmarshal(id, &name[1]) != nil {
		return name, false
	}
	return name, name[1] != ""
}

// keep adds to a list just read what was there before and may be among its unread entries: an entry that
// cannot be read is not a deleted one.
func keep[T any](before, now []T, lost unread, name func(*T) [3]string, stale func(*T)) []T {
	if lost.count == 0 {
		return now
	}
	read := map[[3]string]bool{}
	for i := range now {
		read[name(&now[i])] = true
	}
	for _, old := range before {
		if n := name(&old); !read[n] && lost.may(n) {
			stale(&old)
			now = append(now, old)
		}
	}
	return now
}

func staleEvent(ev *Event) { ev.Stale = true }

func (e *Engine) readTasks(ctx context.Context, api *client) ([]Task, unread, error) {
	q := e.zoneQuery()
	q.Set("status", "needs-action,in-process,completed")
	var out struct {
		Tasks []json.RawMessage `json:"tasks"`
	}
	if err := api.get(ctx, "/api/tasks", q, &out); err != nil {
		return nil, unread{}, err
	}
	listed := map[version]bool{} // a name listed twice would multiply its steps
	return readable(out.Tasks, func(t *Task) bool {
		v := version{t.CalendarID, t.UID, ""}
		ok := t.UID != "" && t.CalendarID != "" && !listed[v]
		listed[v] = true
		return ok
	})
}

// readWindow reads the offline window, narrowing it when the server says it holds too many
// events to list at once.
func (e *Engine) readWindow(ctx context.Context, api *client) (events []Event, lost unread, from, to time.Time, err error) {
	e.mu.Lock()
	n := e.now().In(e.viewer)
	e.mu.Unlock()
	today := midnight(n.Year(), n.Month(), n.Day(), n.Location())
	back, ahead := windowBack, windowAhead
	for {
		from, to = today.Add(-back), today.Add(ahead)
		events, lost, err = e.readEvents(ctx, api, from, to, "")
		if code := codeOf(err); code != "too_many_instances" && code != "too_large" || ahead < 14*24*time.Hour {
			return events, lost, from, to, err
		}
		back, ahead = back/2, ahead/2
	}
}

func (e *Engine) pull(ctx context.Context, api *client) error {
	calendars, lostCalendars, err := e.readCalendars(ctx, api)
	if err != nil {
		return err
	}
	events, lostEvents, from, to, err := e.readWindow(ctx, api)
	if err != nil {
		return err
	}
	tasks, lostTasks, err := e.readTasks(ctx, api)
	if err != nil {
		return err
	}
	var settings struct {
		Scheduling bool `json:"scheduling"`
	}
	if err := api.get(ctx, "/api/settings", nil, &settings); err != nil {
		return err
	}
	// Calendars sealed on another device are listed only by the sealed API. This app cannot
	// open them yet, and says how many there are instead of leaving them out silently.
	var sealed struct {
		Calendars []struct {
			Metadata []byte `json:"sealed_metadata"`
		} `json:"calendars"`
	}
	sealedCount := 0
	if err := api.get(ctx, "/api/e2ee/v1/calendars", nil, &sealed); err == nil {
		for _, c := range sealed.Calendars {
			if len(c.Metadata) > 0 {
				sealedCount++
			}
		}
	} else if !refused(err) {
		return err
	} else if codeOf(err) != "not_found" { // an older server has none; any other no leaves it open
		sealedCount = -1
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.speaksFor(api) {
		return errSignedOut
	}
	st := e.state
	st.Calendars = keep(st.Calendars, calendars, lostCalendars, calendarName, func(*Calendar) {})
	st.Events = keep(st.Events, events, lostEvents, eventName, staleEvent)
	st.Tasks = keep(st.Tasks, tasks, lostTasks, taskName, func(t *Task) { t.Stale = true })
	st.WindowFrom, st.WindowTo = from, to
	st.Scheduling, st.Sealed, st.Unread, st.LastSync = settings.Scheduling, sealedCount, lostCalendars.count+lostEvents.count+lostTasks.count, e.now()
	e.extra = nil
	e.confirm()
	return nil
}

func (e *Engine) readCalendars(ctx context.Context, api *client) ([]Calendar, unread, error) {
	var list []json.RawMessage
	if err := api.get(ctx, "/api/calendars", nil, &list); err != nil {
		return nil, unread{}, err
	}
	return readable(list, func(c *Calendar) bool {
		if c.Subscription != nil && c.Subscription.Error != "" {
			c.Subscription.Error = "The link could not be read. Your server will try again."
		}
		return c.ID != ""
	})
}

// fetchRange reads days outside the offline window while online. They stay in memory only.
func (e *Engine) fetchRange(p struct {
	From string `json:"from"`
	Days int    `json:"days"`
}) (any, error) {
	e.mu.Lock()
	viewer, demo := e.viewer, e.demo != nil
	e.mu.Unlock()
	api := e.api()
	first, err := dayStart(p.From, viewer)
	if err != nil || p.Days < 1 || p.Days > 100 {
		return nil, fail("bad_request", "The dates were not understood.")
	}
	if demo || api == nil {
		return map[string]bool{"covered": demo}, nil
	}
	to := nextDay(first, p.Days)
	ctx, cancel := e.within(time.Minute)
	defer cancel()
	events, lost, err := e.readEvents(ctx, api, first, to, "")
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.speaksFor(api) { // another account's days, or its ended session, are none of this one's
		return nil, errSignedOut
	}
	if err != nil {
		if err := e.heard(ctx, err); err != nil {
			return nil, err
		}
		return map[string]bool{"covered": false}, nil
	}
	name := rangeKey(first, to)
	events = keep(e.extra[name].Events, events, lost, eventName, staleEvent)
	held := len(events)
	for _, m := range e.extra {
		held += len(m.Events)
	}
	if e.extra == nil || len(e.extra) >= maxExtra || held > maxListed {
		e.extra = map[string]Month{}
	}
	e.extra[name] = Month{events, lost.count}
	return map[string]bool{"covered": true}, nil
}
