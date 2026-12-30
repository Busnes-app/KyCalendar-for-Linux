package engine

import (
	"cmp"
	"context"
	"encoding/base64"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Calendar management needs the server at once: a calendar made offline could not hold events
// other changes name. Each call syncs afterwards. what names the change for the person: it is on the disk before
// anything is sent, so that a kill before the answer is not passed over in silence. "" changes nothing of theirs.
func (e *Engine) online(timeout time.Duration, what string, f func(context.Context, *client) error) (any, error) {
	api := e.api()
	if api == nil {
		return nil, errSignedOut
	}
	ctx, cancel := e.within(timeout)
	defer cancel()
	if err := e.doing(api, what, true); err != nil {
		return nil, err
	}
	err := f(ctx, api)
	if ctx.Err() == context.Canceled { // the session ended or was renewed, also when the server had said yes
		if context.Cause(ctx) != errRenewed || !e.forget(api, what) {
			return nil, errSignedOut
		}
		_, _ = e.syncAfter() // so that the person can look
		return nil, errUnclear
	}
	// The person hears the answer now, so the note goes. When it cannot, they are asked to look at the next start.
	_ = e.doing(api, what, false)
	if statusOf(err) == http.StatusUnauthorized || codeOf(err) == "password_change_required" {
		// The server has ended the session: the account closes here as it does in a sync.
		e.mu.Lock()
		if e.speaksFor(api) {
			e.refuse()
		}
		e.mu.Unlock()
		return nil, errSignedOut
	}
	if err != nil {
		if known, ok := err.(*Error); ok && known.sent {
			_, _ = e.syncAfter() // so that the person can look
			return nil, errUnclear
		}
		if codeOf(err) == "offline" {
			return nil, fail("offline", "This needs a connection to the server.")
		}
		return nil, err
	}
	return e.syncAfter()
}

var errUnclear = fail("unclear", "The server's answer was lost, so it is not known whether this was done. Look before you try again.")

// forget ends the note on what when the account api was for is still open, also in a newer session of the same
// person, and reports whether it is.
func (e *Engine) forget(api *client, what string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.session == nil || e.state == nil || e.closed() || e.state.Origin != api.session.Origin || e.state.UserID != api.session.UserID {
		return false
	}
	if at := slices.Index(e.state.Doing, what); what != "" && at >= 0 {
		e.state.Doing = slices.Delete(slices.Clone(e.state.Doing), at, at+1)
		_ = e.save() // when it cannot, the next start asks the person to look, which is also true
	}
	return true
}

// doing writes down what is asked of the server now, or that the answer is here.
func (e *Engine) doing(api *client, what string, on bool) error {
	if what == "" {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.speaksFor(api) {
		return errSignedOut
	}
	before := e.state.Doing
	if on {
		e.state.Doing = append(slices.Clone(before), what)
	} else if at := slices.Index(before, what); at >= 0 {
		e.state.Doing = slices.Delete(slices.Clone(before), at, at+1)
	}
	if e.save() != written && on {
		e.state.Doing = before
		return errNotSaved
	}
	return nil
}

type calendarBody struct {
	Name       string   `json:"name"`
	Color      string   `json:"color,omitempty"`
	Components []string `json:"components,omitempty"`
}

func (b *calendarBody) check() error {
	b.Name = strings.TrimSpace(b.Name)
	if b.Name == "" || len(b.Name) > 255 {
		return fail("invalid", "Give it a name.")
	}
	if b.Color != "" && !hexColor.MatchString(b.Color) {
		return fail("invalid", "Choose a colour.")
	}
	return nil
}

func (e *Engine) createCalendar(p struct {
	calendarBody
	Tasks bool `json:"tasks"`
}) (any, error) {
	if err := p.check(); err != nil {
		return nil, err
	}
	p.Components = []string{"VEVENT"}
	if p.Tasks {
		p.Components = []string{"VTODO"}
	}
	e.mu.Lock()
	if e.demo != nil {
		defer e.mu.Unlock()
		e.state.Calendars = append(e.state.Calendars, Calendar{ID: localUID(e.state.id()), Name: p.Name, Color: p.Color,
			Kind: "personal", Role: "owner", Components: p.Components})
		return e.statusLocked(), nil
	}
	e.mu.Unlock()
	return e.online(time.Minute, p.Name, func(ctx context.Context, api *client) error {
		_, err := api.do(ctx, http.MethodPost, "/api/calendars", nil, "", p.calendarBody, nil)
		return err
	})
}

func (e *Engine) updateCalendar(p struct {
	ID string `json:"id"`
	calendarBody
	Was calendarBody `json:"was"` // the name and colour the person started from
}) (any, error) {
	if err := p.check(); err != nil {
		return nil, err
	}
	// Only what the person changed is sent. A calendar has no version on the server, so it is read
	// first: a name or colour given on another device meanwhile is not overwritten.
	edit := map[string]string{}
	if p.Name != p.Was.Name {
		edit["name"] = p.Name
	}
	if p.Color != p.Was.Color {
		edit["color"] = p.Color
	}
	e.mu.Lock()
	if e.demo != nil {
		defer e.mu.Unlock()
		if c := e.state.calendar(p.ID); c != nil {
			c.Name, c.Color = p.Name, p.Color
		}
		return e.statusLocked(), nil
	}
	err := e.mayChange(p.ID, "owner", "manager")
	e.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return e.online(time.Minute, p.Name, func(ctx context.Context, api *client) error {
		if len(edit) == 0 {
			return nil
		}
		list, lost, err := e.readCalendars(ctx, api)
		if err != nil {
			return err
		}
		if lost.may([3]string{"", p.ID, ""}) {
			return errUnreadable
		}
		for _, c := range list {
			_, name := edit["name"]
			_, color := edit["color"]
			if c.ID == p.ID && (name && c.Name != p.Was.Name || color && c.Color != p.Was.Color) {
				return errChanged
			}
		}
		_, err = api.do(ctx, http.MethodPatch, "/api/calendars/"+url.PathEscape(p.ID), nil, "", edit, nil)
		return err
	})
}

// mayChange refuses, before anything is sent, what the server allows only these roles. The caller
// holds mu.
func (e *Engine) mayChange(id string, roles ...string) error {
	if err := e.open(); err != nil {
		return err
	}
	if c := e.state.calendar(id); c == nil || !slices.Contains(roles, c.Role) {
		return fail("read_only", "This calendar is not yours to change.")
	}
	return nil
}

type idParam struct {
	ID string `json:"id"`
}

func (e *Engine) deleteCalendar(p idParam) (any, error) {
	e.mu.Lock()
	if e.demo != nil {
		defer e.mu.Unlock()
		e.demo.dropCalendar(p.ID)
		e.state.Calendars = slices.DeleteFunc(e.state.Calendars, func(c Calendar) bool { return c.ID == p.ID })
		return e.statusLocked(), nil
	}
	err := e.mayChange(p.ID, "owner")
	name := ""
	if err == nil {
		name = e.state.calendar(p.ID).Name
	}
	e.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return e.online(2*time.Minute, cmp.Or(name, "?"), func(ctx context.Context, api *client) error {
		if _, err := api.do(ctx, http.MethodDelete, "/api/calendars/"+url.PathEscape(p.ID), nil, "", nil, nil); err != nil {
			return err
		}
		e.mu.Lock()
		defer e.mu.Unlock()
		if !e.speaksFor(api) {
			return errSignedOut
		}
		// When this cannot be written down, the changes are sent, and the server says that the calendar is gone.
		_ = e.change(func() {
			e.state.Outbox = slices.DeleteFunc(e.state.Outbox, func(op Op) bool { return op.Calendar == p.ID && op.ID != e.sending })
			delete(e.state.Hidden, p.ID)
		})
		return nil
	})
}

// subscribe adds an outside calendar. The server fetches the link; this app never does.
func (e *Engine) subscribe(p struct {
	calendarBody
	URL string `json:"url"`
}) (any, error) {
	if err := p.check(); err != nil {
		return nil, err
	}
	link := strings.TrimSpace(p.URL)
	if u, err := url.Parse(link); err != nil || u.Host == "" || !slices.Contains([]string{"https", "http", "webcal"}, strings.ToLower(u.Scheme)) {
		return nil, fail("invalid", "Paste the calendar's link. It starts with https:// or webcal://.")
	}
	return e.online(150*time.Second, p.Name, func(ctx context.Context, api *client) error {
		long := *api
		h := *api.http
		h.Timeout = 150 * time.Second // the server may wait on a slow feed
		long.http = &h
		_, err := long.do(ctx, http.MethodPost, "/api/subscriptions", nil, "",
			map[string]string{"url": link, "name": p.Name, "color": p.Color}, nil)
		return badLink(err)
	})
}

func (e *Engine) refreshSubscription(p idParam) (any, error) {
	return e.online(150*time.Second, "", func(ctx context.Context, api *client) error {
		_, err := api.do(ctx, http.MethodPost, "/api/calendars/"+url.PathEscape(p.ID)+"/refresh", nil, "", nil, nil)
		return badLink(err)
	})
}

// badLink says in this app's words that the server could not use a calendar's link.
func badLink(err error) error {
	if codeOf(err) == "invalid" {
		return fail("bad_link", "The server could not read a calendar at this link. Check that it is a public https:// link to a calendar.")
	}
	return err
}

// ImportReport is what the server did with a CSV file.
type ImportReport struct {
	Imported     int    `json:"imported"`
	Duplicates   int    `json:"duplicates"`
	SkippedCount int    `json:"skipped_count"`
	Stopped      string `json:"stopped,omitempty"`
}

const maxImport = 1 << 20

// importCSV sends an Outlook or Google Calendar CSV file to the server, which reads it.
func (e *Engine) importCSV(p struct {
	ID       string `json:"id"`
	Data     string `json:"data"` // base64
	DayFirst bool   `json:"day_first"`
}) (any, error) {
	raw, err := base64.StdEncoding.DecodeString(p.Data)
	if err != nil || len(raw) == 0 {
		return nil, fail("invalid", "The file is empty.")
	}
	if len(raw) > maxImport {
		return nil, fail("too_large", "The file is too large; the limit is 1 MiB.")
	}
	e.mu.Lock()
	refused, name := e.state != nil, "?"
	if refused {
		c := e.state.calendar(p.ID)
		if refused = c == nil || !c.writable() || !c.holds("VEVENT"); c != nil {
			name = cmp.Or(c.Name, name)
		}
	}
	e.mu.Unlock()
	if refused { // the file stays here when the server is certain to refuse it
		return nil, fail("read_only", "Choose a calendar you can add events to.")
	}
	q := e.zoneQuery()
	q.Set("date_order", "mdy")
	if p.DayFirst {
		q.Set("date_order", "dmy")
	}
	var report ImportReport
	if _, err := e.online(5*time.Minute, name, func(ctx context.Context, api *client) error {
		long := *api
		h := *api.http
		h.Timeout = 5 * time.Minute
		long.http = &h
		_, err := long.do(ctx, http.MethodPost, "/api/calendars/"+url.PathEscape(p.ID)+"/import", q, "", raw, &report)
		return err
	}); codeOf(err) == "invalid" {
		return nil, fail("bad_file", "This is not a calendar CSV file from Outlook or Google Calendar, or it has too many rows.")
	} else if err != nil {
		return nil, err
	}
	if report.Stopped != "" {
		report.Stopped = "The server stopped before the end. Import the file again to finish; nothing is added twice."
	}
	return report, nil
}
