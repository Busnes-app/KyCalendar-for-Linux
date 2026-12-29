package engine

import (
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Repeat is KyCalendar's repeat preset: "", daily, weekly, monthly, yearly, or custom (a rule
// made elsewhere, which an edit keeps).
type Repeat struct {
	Freq     string   `json:"freq"`
	Weekdays []string `json:"weekdays,omitempty"`
}

func (r Repeat) equal(o Repeat) bool {
	return r.Freq == o.Freq && slices.Equal(r.Weekdays, o.Weekdays)
}

// Fields is one event edit in KyCalendar's own shape (calendar.EventFields): times are RFC 3339,
// or dates with an exclusive end for an all-day event.
type Fields struct {
	Title       string `json:"title"`
	Location    string `json:"location"`
	Description string `json:"description"`
	Start       string `json:"start"`
	End         string `json:"end"`
	AllDay      bool   `json:"all_day"`
	Zone        string `json:"zone"`
	Repeat      Repeat `json:"repeat"`
}

type Attendee struct {
	Email  string `json:"email"`
	Status string `json:"status"`
}

type Link struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// Event is one occurrence, as GET /api/events lists it. Pending marks a change not sent yet.
type Event struct {
	CalendarID   string     `json:"calendar_id"`
	UID          string     `json:"uid"`
	RecurrenceID string     `json:"recurrence_id,omitempty"`
	ETag         string     `json:"etag"`
	Title        string     `json:"title"`
	Location     string     `json:"location,omitempty"`
	Description  string     `json:"description,omitempty"`
	Start        string     `json:"start"`
	End          string     `json:"end"`
	SeriesStart  string     `json:"series_start"`
	SeriesEnd    string     `json:"series_end"`
	AllDay       bool       `json:"all_day"`
	Recurring    bool       `json:"recurring"`
	Override     bool       `json:"override,omitempty"`
	Repeat       Repeat     `json:"repeat"`
	UnknownZone  bool       `json:"unknown_zone,omitempty"`
	Partial      bool       `json:"partial,omitempty"`
	Zone         string     `json:"zone,omitempty"`
	Editable     bool       `json:"editable"`
	Organizer    string     `json:"organizer,omitempty"`
	Attendees    []Attendee `json:"attendees,omitempty"`
	MyStatus     string     `json:"my_status,omitempty"`
	Cancelled    bool       `json:"cancelled,omitempty"`
	MeetingURL   string     `json:"meeting_url,omitempty"`
	Files        []Link     `json:"files,omitempty"`
	Pending      bool       `json:"pending,omitempty"`
	// Stale: the server's newer entry could not be read, or it may be the one that could not.
	Stale bool `json:"stale,omitempty"`
}

// span is the occurrence's absolute time; an all-day one covers its days in viewer.
func (e *Event) span(viewer *time.Location) (start, end time.Time, ok bool) {
	return spanOf(e.Start, e.End, e.AllDay, viewer)
}

func spanOf(start, end string, allDay bool, viewer *time.Location) (s, e time.Time, ok bool) {
	var err1, err2 error
	if allDay {
		s, err1 = dayStart(start, viewer)
		e, err2 = dayStart(end, viewer)
	} else {
		s, err1 = time.Parse(time.RFC3339, start)
		e, err2 = time.Parse(time.RFC3339, end)
	}
	return s.In(viewer), e.In(viewer), err1 == nil && err2 == nil && !e.Before(s)
}

// fields is the edit that would leave the event as it is: the whole series (scope "all", from
// the series' first start) or this occurrence.
func (e *Event) fields(scope string, viewer *time.Location) Fields {
	f := Fields{Title: e.Title, Location: e.Location, Description: e.Description,
		Start: e.Start, End: e.End, AllDay: e.AllDay, Zone: e.Zone, Repeat: e.Repeat}
	if scope == "all" && e.SeriesStart != "" {
		f.Start, f.End = e.SeriesStart, e.SeriesEnd
	}
	if _, err := time.LoadLocation(f.Zone); f.Zone == "" || f.Zone == "Local" || err != nil {
		f.Zone = viewer.String()
	}
	return f
}

// Form is what an editor starts from. The editor gives it back with the edit: ETag names the version
// the person saw, so a newer one that arrived meanwhile is merged and not overwritten.
type Form struct {
	Fields
	ETag   string   `json:"etag"`
	Guests []string `json:"guests"` // everyone invited but the person
}

type Subscription struct {
	Host        string `json:"host"`
	RefreshedAt string `json:"refreshed_at,omitempty"`
	Error       string `json:"error,omitempty"` // this app's words, not the server's
}

type Calendar struct {
	ID           string        `json:"id"`
	Name         string        `json:"name"`
	Color        string        `json:"color"`
	Description  string        `json:"description"`
	Kind         string        `json:"kind"`
	Role         string        `json:"role"`
	Components   []string      `json:"components"`
	Subscription *Subscription `json:"subscription,omitempty"`
}

func (c *Calendar) holds(component string) bool { return slices.Contains(c.Components, component) }

func (c *Calendar) writable() bool {
	return c.Subscription == nil && (c.Role == "owner" || c.Role == "manager" || c.Role == "editor")
}

var hexColor = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

// Reminder is a task's alarm: minutes before it is due, or a time.
type Reminder struct {
	BeforeMin *int   `json:"before_min,omitempty"`
	At        string `json:"at,omitempty"`
}

// Task is one to-do, as GET /api/tasks lists it.
type Task struct {
	CalendarID   string     `json:"calendar_id"`
	UID          string     `json:"uid"`
	ETag         string     `json:"etag"`
	Title        string     `json:"title"`
	Notes        string     `json:"notes,omitempty"`
	Status       string     `json:"status"`
	CompletedAt  string     `json:"completed_at,omitempty"`
	Priority     int        `json:"priority,omitempty"`
	Due          string     `json:"due,omitempty"`
	Start        string     `json:"start,omitempty"`
	Tags         []string   `json:"tags,omitempty"`
	Parent       string     `json:"parent,omitempty"`
	RRule        string     `json:"rrule,omitempty"`
	Reminders    []Reminder `json:"reminders,omitempty"`
	Editable     bool       `json:"editable"`
	Subtasks     int        `json:"subtasks,omitempty"`
	SubtasksDone int        `json:"subtasks_done,omitempty"`
	Pending      bool       `json:"pending,omitempty"`
	Stale        bool       `json:"stale,omitempty"` // as for an event
}

// TaskFields is one task edit (tasks.Fields): an absent field keeps its value, an empty one
// removes it.
type TaskFields struct {
	Title     *string     `json:"title,omitempty"`
	Notes     *string     `json:"notes,omitempty"`
	Status    *string     `json:"status,omitempty"`
	Priority  *int        `json:"priority,omitempty"`
	Due       *string     `json:"due,omitempty"`
	Start     *string     `json:"start,omitempty"`
	Zone      *string     `json:"zone,omitempty"`
	Tags      *[]string   `json:"tags,omitempty"`
	Parent    *string     `json:"parent,omitempty"`
	RRule     *string     `json:"rrule,omitempty"`
	Reminders *[]Reminder `json:"reminders,omitempty"`
}

func (f *TaskFields) apply(t *Task) {
	set := func(dst *string, v *string) {
		if v != nil {
			*dst = *v
		}
	}
	set(&t.Title, f.Title)
	set(&t.Notes, f.Notes)
	set(&t.Status, f.Status)
	set(&t.Due, f.Due)
	set(&t.Start, f.Start)
	set(&t.Parent, f.Parent)
	set(&t.RRule, f.RRule)
	if f.Priority != nil {
		t.Priority = *f.Priority
	}
	if f.Tags != nil {
		t.Tags = *f.Tags
	}
	if f.Reminders != nil {
		t.Reminders = *f.Reminders
	}
}

// with is these fields and then later ones on top.
func (f *TaskFields) with(later *TaskFields) *TaskFields {
	var out TaskFields
	_ = json.Unmarshal(mustJSON(f), &out)
	_ = json.Unmarshal(mustJSON(later), &out) // absent fields keep their value
	return &out
}

// Op is one change waiting for the server, replayed strictly in order.
type Op struct {
	ID       int64  `json:"id"`
	Kind     string `json:"kind"` // event.create, event.update, event.delete, event.rsvp, task.create, task.update, task.delete
	Calendar string `json:"calendar"`
	UID      string `json:"uid"`
	ETag     string `json:"etag,omitempty"`
	Scope    string `json:"scope,omitempty"`
	RID      string `json:"rid,omitempty"`
	Partstat string `json:"partstat,omitempty"`
	// Fields is the edit and Base what the person started from, so a change made elsewhere
	// meanwhile is merged instead of overwritten.
	Fields    *Fields     `json:"fields,omitempty"`
	Base      *Fields     `json:"base,omitempty"`
	Attendees *[]string   `json:"attendees,omitempty"`
	Guests    []string    `json:"guests,omitempty"` // the guests the person started from
	Task      *TaskFields `json:"task,omitempty"`
	TaskBase  *Task       `json:"task_base,omitempty"`
	Title     string      `json:"title"`
	Tries     int         `json:"tries,omitempty"`
	// Uncertain: it may have reached the server at Sent, and nobody knows whether it was stored. This is on
	// the disk before the request goes out. For a new item Known are those that were there before.
	Uncertain bool      `json:"uncertain,omitempty"`
	Sent      time.Time `json:"sent,omitzero"`
	Known     []string  `json:"known,omitempty"`
	// Ask: something on the server may be this item. Only the person can tell, so it waits for them.
	Ask *Ask `json:"ask,omitempty"`
	// Done is the server's yes, kept while this device cannot write down that the change is sent.
	Done *saved `json:"done,omitempty"`
}

// creates: the server gives the item its name, and a second try would make a second one.
func (op *Op) creates() bool { return strings.HasSuffix(op.Kind, ".create") }

// saved is what the server answers to a change it stored.
type saved struct {
	UID  string `json:"uid"`
	ETag string `json:"etag"`
}

// Ask is a question about a create without an answer, and what the server's list had to say about it at the
// last look: items that may be it, and whether it holds a new entry nobody can read.
type Ask struct {
	Like   []Alike `json:"like,omitempty"`
	Hidden bool    `json:"hidden,omitempty"`
}

// Alike is an item on the server that may be the one that was sent.
type Alike struct {
	saved
	Title  string `json:"title"`
	Start  string `json:"start,omitempty"`
	AllDay bool   `json:"all_day,omitempty"`
}

// Problem is a change the server refused for good; the person decides what happens to it. UID is set
// when the item is still there, changed elsewhere: then the edit can be made again on top of it.
type Problem struct {
	ID       int64       `json:"id"`
	Kind     string      `json:"kind"`
	Title    string      `json:"title"`
	Message  string      `json:"message"`
	Calendar string      `json:"calendar"`
	Fields   *Fields     `json:"fields,omitempty"`
	Base     *Fields     `json:"base,omitempty"` // of a change to an event: what it was before
	Guests   *[]string   `json:"guests,omitempty"`
	Task     *TaskFields `json:"task,omitempty"`
	UID      string      `json:"uid,omitempty"`
	RID      string      `json:"rid,omitempty"`
	Scope    string      `json:"scope,omitempty"`
	// Unclear: nobody knows whether it was done.
	Unclear bool `json:"unclear,omitempty"`
}

// State is everything kept for one account. It is written to disk only sealed (store.go).
type State struct {
	Version    int             `json:"version"`
	Origin     string          `json:"origin"`
	UserID     string          `json:"user_id"`
	Username   string          `json:"username"`
	Email      string          `json:"email"`
	Calendars  []Calendar      `json:"calendars"`
	Events     []Event         `json:"events"`
	WindowFrom time.Time       `json:"window_from"`
	WindowTo   time.Time       `json:"window_to"`
	Tasks      []Task          `json:"tasks"`
	Outbox     []Op            `json:"outbox"`
	Problems   []Problem       `json:"problems"`
	Hidden     map[string]bool `json:"hidden"`
	Scheduling bool            `json:"scheduling"`
	Sealed     int             `json:"sealed"` // -1: the server did not say
	Unread     int             `json:"unread"` // entries of the last sync that could not be read
	LastSync   time.Time       `json:"last_sync"`
	NextID     int64           `json:"next_id"`
	Ended      bool            `json:"ended,omitempty"`      // the server ended the session: closed until the next sign-in
	AsideSeen  int             `json:"aside_seen,omitempty"` // how many copies put aside the person has been told of
	Good       time.Time       `json:"good,omitzero"`        // when the server last said yes to this session
	Doing      []string        `json:"doing,omitempty"`      // what was asked of the server at once and has no answer yet
}

func newState() *State { return &State{Version: stateVersion, Hidden: map[string]bool{}, NextID: 1} }

// copy is the state as it is now. Lists read from the server are replaced and never changed in place, so
// both may share those.
func (s *State) copy() *State {
	out := *s
	out.Outbox, out.Problems, out.Hidden, out.Doing = slices.Clone(s.Outbox), slices.Clone(s.Problems), maps.Clone(s.Hidden), slices.Clone(s.Doing)
	return &out
}

func (s *State) id() int64 {
	s.NextID++
	return s.NextID - 1
}

func (s *State) calendar(id string) *Calendar {
	for i := range s.Calendars {
		if s.Calendars[i].ID == id {
			return &s.Calendars[i]
		}
	}
	return nil
}

// midnight is the first moment of a date in a zone. Where the clock jumps at midnight, 0:00 does not
// exist and the day begins at 1:00.
func midnight(year int, month time.Month, day int, zone *time.Location) time.Time {
	t := time.Date(year, month, day, 0, 0, 0, 0, zone)
	want := time.Date(year, month, day, 0, 0, 0, 0, time.UTC).Day()
	for range 8 {
		if t.Day() == want {
			break
		}
		t = t.Add(30 * time.Minute)
	}
	return t
}

// dayStart reads a date as the first moment of that day in a zone.
func dayStart(date string, zone *time.Location) (time.Time, error) {
	d, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return d, err
	}
	return midnight(d.Year(), d.Month(), d.Day(), zone), nil
}

// nextDay is the first moment of the day n days after t's.
func nextDay(t time.Time, n int) time.Time {
	return midnight(t.Year(), t.Month(), t.Day()+n, t.Location())
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // only this package's own plain types come here
	}
	return b
}
