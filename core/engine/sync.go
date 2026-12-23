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

// api is a client for the signed-in session, or nil.
func (e *Engine) api() *client {
	e.mu.Lock()
	defer e.mu.Unlock()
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
	defer e.syncing.Unlock()
	api := e.api()
	if api == nil {
		return e.status(), nil
	}
	ctx, cancel := e.within(5 * time.Minute)
	defer cancel()
	err := e.push(ctx, api)
	if err == nil {
		err = e.pull(ctx, api)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.note(ctx, err); err != nil {
		return nil, err
	}
	return e.statusLocked(), nil
}

// note records what a failed request says about the connection, and passes on only an error
// the person must see. A request that ended with its session (ctx) says nothing about the connection.
// The caller holds mu.
func (e *Engine) note(ctx context.Context, err error) error {
	switch {
	case err == nil:
		e.offline = false
		return nil
	case ctx.Err() == context.Canceled:
		return errSignedOut
	case statusOf(err) == http.StatusUnauthorized, codeOf(err) == "password_change_required":
		e.expired = true
		return nil
	case retryable(err):
		e.offline = true
		return nil
	}
	return err
}

func (e *Engine) push(ctx context.Context, api *client) error {
	for {
		op, err := e.next(api)
		if op == nil {
			return err
		}
		uid, etag, err := e.send(ctx, api, op)
		if e.settle(api, *op, uid, etag, err) {
			return err
		}
	}
}

// next is a copy of the outbox's first change, or nil when nothing waits.
func (e *Engine) next(api *client) (*Op, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.speaksFor(api) {
		return nil, errSignedOut
	}
	if len(e.state.Outbox) == 0 {
		return nil, nil
	}
	op := e.state.Outbox[0]
	e.sending = op.ID
	return &op, nil
}

// settle records the outcome of the outbox's first change and reports whether to stop sending.
func (e *Engine) settle(api *client, op Op, uid, etag string, err error) (stop bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.sending = 0
	if !e.speaksFor(api) || len(e.state.Outbox) == 0 || e.state.Outbox[0].ID != op.ID {
		return true
	}
	defer e.save()
	if err != nil && !refused(err) {
		e.state.Outbox[0] = op // keeps what sending learned: a merge, a new version, an unanswered create
		return true
	}
	rest := slices.Delete(e.state.Outbox, 0, 1)
	e.state.Outbox = rest
	if err != nil {
		if codeOf(err) != "not_found" || !strings.HasSuffix(op.Kind, ".delete") {
			e.state.Problems = append(e.state.Problems, e.problem(op, rest, err))
		}
		if strings.HasSuffix(op.Kind, ".create") {
			// Later changes to an item that was never made are part of the problem now.
			e.state.Outbox = slices.DeleteFunc(rest, func(o Op) bool { return o.UID == op.UID })
		}
		return false
	}
	e.absorb(op, uid, etag)
	e.replaced(version{op.Calendar, op.UID, op.ETag}, cmp.Or(uid, op.UID), etag)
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
			o.Task.Parent = &uid
		}
	}
	return false
}

// problem gives a refused change back to the person, with the later changes to an item that was
// never made. The caller holds mu.
func (e *Engine) problem(op Op, rest []Op, err error) Problem {
	message := fail("internal", "Something went wrong.")
	_ = errors.As(err, &message)
	p := Problem{ID: e.state.id(), Kind: op.Kind, Title: op.Title, Message: message.Msg, Calendar: op.Calendar,
		Fields: op.Fields, Guests: op.Attendees, Task: op.Task}
	if codeOf(err) == "conflict" && strings.HasSuffix(op.Kind, ".update") {
		p.UID, p.RID, p.Scope = op.UID, op.RID, op.Scope
	}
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
	e.extra = nil
}

type saved struct {
	UID  string `json:"uid"`
	ETag string `json:"etag"`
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
	switch op.Kind {
	case "event.create", "task.create":
		return e.sendCreate(ctx, api, op)
	}
	path := "/api/events/"
	if strings.HasPrefix(op.Kind, "task.") {
		path = "/api/tasks/"
	}
	path += url.PathEscape(op.Calendar) + "/" + url.PathEscape(op.UID)
	for {
		var out saved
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
		if s := statusOf(err); s != http.StatusPreconditionFailed && s != http.StatusPreconditionRequired {
			return "", out.ETag, err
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

var errBothChanged = fail("conflict", "The same part was changed on another device, so nothing was overwritten.")

// rebase puts op on top of the server's present version. A deletion is not carried over to a
// version the person has not seen.
func (e *Engine) rebase(ctx context.Context, api *client, op *Op) error {
	if op.Kind == "event.delete" && op.Scope != "this" || op.Kind == "task.delete" {
		return fail("conflict", "It changed on another device, so it was not deleted. Look at it and delete it again if you still want to.")
	}
	if op.Kind == "task.update" {
		list, _, err := e.readTasks(ctx, api)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(list, func(t Task) bool { return t.CalendarID == op.Calendar && t.UID == op.UID })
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
	near := e.now()
	if op.Base != nil {
		if s, _, ok := spanOf(op.Base.Start, op.Base.End, op.Base.AllDay, time.UTC); ok {
			near = s
		}
	}
	e.mu.Lock()
	viewer := e.viewer
	e.mu.Unlock()
	var found *Event
	for _, at := range []time.Time{near, e.now()} {
		events, _, err := e.readEvents(ctx, api, at.Add(-maxRange/2), at.Add(maxRange/2), op.Calendar)
		if err != nil {
			return err
		}
		for i := range events {
			if events[i].UID == op.UID && (op.RID == "" || events[i].RecurrenceID == op.RID) {
				found = &events[i]
				break
			}
		}
		if found != nil {
			break
		}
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

// sendCreate makes a new item. When an earlier try got no answer, the item is looked for
// first: the server names items itself, so sending again would make a second one.
func (e *Engine) sendCreate(ctx context.Context, api *client, op *Op) (uid, etag string, err error) {
	if op.Uncertain {
		s, err := e.lookForCreated(ctx, api, op)
		if err != nil || s.UID != "" {
			return s.UID, s.ETag, err
		}
		op.Uncertain = false
	}
	e.mu.Lock()
	op.Known = e.knownUIDs(op.Calendar)
	e.mu.Unlock()
	var out saved
	path := "/api/calendars/" + url.PathEscape(op.Calendar)
	if op.Kind == "task.create" {
		_, err = api.do(ctx, http.MethodPost, path+"/tasks", nil, "", op.Task, &out)
	} else {
		_, err = api.do(ctx, http.MethodPost, path+"/events", nil, "", eventBody{Fields: *op.Fields, Attendees: op.Attendees}, &out)
	}
	if known, ok := err.(*Error); ok && known.sent {
		op.Uncertain = true
	}
	if err == nil && out.UID == "" {
		return "", "", fail("bad_response", "The server's answer was not understood.")
	}
	return out.UID, out.ETag, err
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

func (e *Engine) lookForCreated(ctx context.Context, api *client, op *Op) (saved, error) {
	if op.Kind == "task.create" {
		list, _, err := e.readTasks(ctx, api)
		if err != nil {
			return saved{}, err
		}
		for _, t := range list {
			if t.CalendarID == op.Calendar && t.Title == *op.Task.Title && !slices.Contains(op.Known, t.UID) {
				return saved{t.UID, t.ETag}, nil
			}
		}
		return saved{}, nil
	}
	s, end, ok := spanOf(op.Fields.Start, op.Fields.End, op.Fields.AllDay, time.UTC)
	if !ok {
		return saved{}, nil
	}
	events, _, err := e.readEvents(ctx, api, s.Add(-24*time.Hour), later(end, s).Add(24*time.Hour), op.Calendar)
	if err != nil {
		return saved{}, err
	}
	for _, ev := range events {
		f := Fields{Start: ev.SeriesStart, End: ev.SeriesEnd, AllDay: ev.AllDay}
		mine := Fields{Start: op.Fields.Start, End: op.Fields.End, AllDay: op.Fields.AllDay}
		if ev.Title == op.Fields.Title && f.sameTimes(mine) && !slices.Contains(op.Known, ev.UID) {
			return saved{ev.UID, ev.ETag}, nil
		}
	}
	return saved{}, nil
}

// readEvents lists occurrences in [from, to), at most the server's 400 days. Entries with
// times that do not read are left out and counted.
func (e *Engine) readEvents(ctx context.Context, api *client, from, to time.Time, calendar string) (events []Event, unread int, err error) {
	q := e.zoneQuery()
	q.Set("start", from.UTC().Format(time.RFC3339))
	q.Set("end", to.UTC().Format(time.RFC3339))
	if calendar != "" {
		q.Set("calendar", calendar)
	}
	var list []json.RawMessage
	if err := api.get(ctx, "/api/events", q, &list); err != nil {
		return nil, 0, err
	}
	return readable(list, func(ev *Event) bool {
		_, _, ok := ev.span(time.UTC)
		return ok && ev.UID != "" && ev.CalendarID != ""
	})
}

// maxListed bounds how many entries one answer may hold. The server's own limits are 5000 events and
// 5000 tasks.
const maxListed = 10_000

// readable decodes a list entry by entry, so that a bad one never hides the rest. unread counts what
// is left out.
func readable[T any](list []json.RawMessage, valid func(*T) bool) (out []T, unread int, err error) {
	if len(list) > maxListed {
		return nil, 0, &Error{Status: http.StatusOK, Code: "too_large", Msg: "The server's answer is too large."}
	}
	out = make([]T, 0, len(list))
	for _, raw := range list {
		var v T
		if json.Unmarshal(raw, &v) != nil || !valid(&v) {
			unread++
			continue
		}
		out = append(out, v)
	}
	return out, unread, nil
}

func (e *Engine) readTasks(ctx context.Context, api *client) ([]Task, int, error) {
	q := e.zoneQuery()
	q.Set("status", "needs-action,in-process,completed")
	var out struct {
		Tasks []json.RawMessage `json:"tasks"`
	}
	if err := api.get(ctx, "/api/tasks", q, &out); err != nil {
		return nil, 0, err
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
func (e *Engine) readWindow(ctx context.Context, api *client) (events []Event, unread int, from, to time.Time, err error) {
	e.mu.Lock()
	n := e.now().In(e.viewer)
	e.mu.Unlock()
	today := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, n.Location())
	back, ahead := windowBack, windowAhead
	for {
		from, to = today.Add(-back), today.Add(ahead)
		events, unread, err = e.readEvents(ctx, api, from, to, "")
		if code := codeOf(err); code != "too_many_instances" && code != "too_large" || ahead < 14*24*time.Hour {
			return events, unread, from, to, err
		}
		back, ahead = back/2, ahead/2
	}
}

func (e *Engine) pull(ctx context.Context, api *client) error {
	calendars, unread, err := e.readCalendars(ctx, api)
	if err != nil {
		return err
	}
	events, more, from, to, err := e.readWindow(ctx, api)
	if err != nil {
		return err
	}
	unread += more
	tasks, more, err := e.readTasks(ctx, api)
	if err != nil {
		return err
	}
	unread += more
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
	st.Calendars, st.Events, st.Tasks = calendars, events, tasks
	st.WindowFrom, st.WindowTo = from, to
	st.Scheduling, st.Sealed, st.Unread, st.LastSync = settings.Scheduling, sealedCount, unread, e.now()
	e.extra = nil
	e.save()
	return nil
}

func (e *Engine) readCalendars(ctx context.Context, api *client) ([]Calendar, int, error) {
	var list []json.RawMessage
	if err := api.get(ctx, "/api/calendars", nil, &list); err != nil {
		return nil, 0, err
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
	first, err := time.ParseInLocation(time.DateOnly, p.From, viewer)
	if err != nil || p.Days < 1 || p.Days > 100 {
		return nil, fail("bad_request", "The dates were not understood.")
	}
	if demo || api == nil {
		return map[string]bool{"covered": demo}, nil
	}
	to := first.AddDate(0, 0, p.Days)
	ctx, cancel := e.within(time.Minute)
	defer cancel()
	events, unread, err := e.readEvents(ctx, api, first, to, "")
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.speaksFor(api) { // another account's days, or its ended session, are none of this one's
		return nil, errSignedOut
	}
	if err != nil {
		if err := e.note(ctx, err); err != nil {
			return nil, err
		}
		return map[string]bool{"covered": false}, nil
	}
	held := len(events)
	for _, m := range e.extra {
		held += len(m.Events)
	}
	if e.extra == nil || len(e.extra) >= maxExtra || held > maxListed {
		e.extra = map[string]Month{}
	}
	e.extra[rangeKey(first, to)] = Month{events, unread}
	return map[string]bool{"covered": true}, nil
}
