package engine

import (
	"fmt"
	"slices"
	"time"
)

// demo is Try demo: sample data around today, in memory only. It makes no request and writes
// nothing to disk. The samples follow KyCalendar-for-Android's DemoCalendar.
type demo struct {
	events []*localObject
	tasks  []Task
	viewer *time.Location
	now    func() time.Time
}

const demoEmail = "you@example.com"

func (e *Engine) startDemo(none) (any, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.state != nil && e.demo == nil {
		return nil, fail("signed_in", "Sign out before you try the demo.")
	}
	e.reset()
	e.seen = e.now()
	st := newState()
	st.Username, st.Email, st.Scheduling = "Demo", demoEmail, true
	st.Calendars = []Calendar{
		{ID: "demo-work", Name: "Work", Color: "#3f6fb5", Kind: "personal", Role: "owner", Components: []string{"VEVENT"}},
		{ID: "demo-personal", Name: "Personal", Color: "#2f8f6b", Kind: "personal", Role: "owner", Components: []string{"VEVENT"}},
		{ID: "demo-holidays", Name: "Holidays", Color: "#b5622f", Kind: "group", Role: "reader", Components: []string{"VEVENT"}},
		{ID: "demo-tasks", Name: "Tasks", Color: "#8a5bb0", Kind: "personal", Role: "owner", Components: []string{"VTODO"}},
	}
	d := &demo{viewer: e.viewer, now: e.now}
	if err := d.fill(); err != nil {
		return nil, err
	}
	e.state, e.demo = st, d
	return e.statusLocked(), nil
}

func (d *demo) fill() error {
	n := d.now().In(d.viewer)
	today := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, d.viewer)
	at := func(day, hour, min int) time.Time {
		return time.Date(today.Year(), today.Month(), today.Day()+day, hour, min, 0, 0, d.viewer)
	}
	type sample struct {
		title, calendar, location string
		day, hour, min, minutes   int
		days                      int // all day when set
		repeat                    Repeat
		organizer                 string
	}
	for i, s := range []sample{
		{title: "Team sync", calendar: "demo-work", hour: 10, minutes: 30, repeat: Repeat{Freq: "weekly"}, location: "Room 2"},
		{title: "Lunch with Sam", calendar: "demo-personal", hour: 12, min: 30, minutes: 60, location: "Corner Café"},
		{title: "Code review", calendar: "demo-work", hour: 12, minutes: 90},
		{title: "Design review", calendar: "demo-work", day: 1, hour: 15, minutes: 60, organizer: "sam@example.com"},
		{title: "Public holiday", calendar: "demo-holidays", day: 2, days: 1},
		{title: "Dentist", calendar: "demo-personal", day: 3, hour: 9, minutes: 45},
		{title: "Quarterly planning", calendar: "demo-work", day: 4, hour: 13, minutes: 120},
		{title: "Swimming", calendar: "demo-personal", day: 6, hour: 7, min: 30, minutes: 60, repeat: Repeat{Freq: "weekly"}},
		{title: "Conference", calendar: "demo-work", day: 8, days: 3},
		{title: "Book club", calendar: "demo-personal", day: 12, hour: 19, minutes: 90, repeat: Repeat{Freq: "monthly"}},
	} {
		f := Fields{Title: s.title, Location: s.location, Zone: d.viewer.String(), Repeat: s.repeat}
		if s.days > 0 {
			f.AllDay = true
			f.Start, f.End = today.AddDate(0, 0, s.day).Format(time.DateOnly), today.AddDate(0, 0, s.day+s.days).Format(time.DateOnly)
		} else {
			start := at(s.day, s.hour, s.min)
			f.Start, f.End = start.Format(time.RFC3339), start.Add(time.Duration(s.minutes)*time.Minute).Format(time.RFC3339)
		}
		l, err := newLocal(s.calendar, fmt.Sprintf("demo-%d", i), f, d.now())
		if err != nil {
			return err
		}
		l.event.Editable = s.calendar != "demo-holidays"
		if s.organizer != "" {
			l.event.Organizer, l.event.MyStatus = s.organizer, "NEEDS-ACTION"
			l.event.Attendees = []Attendee{{demoEmail, "NEEDS-ACTION"}, {"alex@example.com", "ACCEPTED"}}
		}
		d.events = append(d.events, l)
	}
	day := func(n int) string { return today.AddDate(0, 0, n).Format(time.DateOnly) }
	hour := 60
	d.tasks = []Task{
		{UID: "demo-t1", Title: "Send the planning notes", Due: day(0), Priority: 1},
		{UID: "demo-t2", Title: "Book the dentist", Due: day(-1), Status: "COMPLETED", CompletedAt: at(0, 8, 0).Format(time.RFC3339)},
		{UID: "demo-t3", Title: "Plan the summer trip", Due: day(5), Notes: "Trains first, then somewhere to stay."},
		{UID: "demo-t4", Title: "Compare train times", Parent: "demo-t3", Due: day(3)},
		{UID: "demo-t5", Title: "Water the plants", Due: at(1, 18, 0).Format(time.RFC3339), RRule: "FREQ=WEEKLY", Reminders: []Reminder{{BeforeMin: &hour}}},
		{UID: "demo-t6", Title: "Read the book club book"},
	}
	for i := range d.tasks {
		t := &d.tasks[i]
		t.CalendarID, t.Editable = "demo-tasks", true
		if t.Status == "" {
			t.Status = "NEEDS-ACTION"
		}
	}
	d.settle()
	return nil
}

func (d *demo) expand(from, to time.Time, viewer *time.Location) []Event {
	var out []Event
	for _, l := range d.events {
		if evs, err := l.expand(from, to, viewer); err == nil {
			out = append(out, evs...)
		}
	}
	return out
}

func (d *demo) get(r eventRef) (*localObject, error) {
	i := slices.IndexFunc(d.events, func(l *localObject) bool { return l.calendar == r.Calendar && l.uid == r.UID })
	if i < 0 {
		return nil, errGone
	}
	return d.events[i], nil
}

func (d *demo) add(l *localObject, attendees *[]string) {
	d.invite(l, attendees)
	d.events = append(d.events, l)
}

func (d *demo) invite(l *localObject, attendees *[]string) {
	if attendees == nil {
		return
	}
	l.event.Organizer, l.event.Attendees = "", attendeesAfter(l.event.Attendees, *attendees)
	if len(*attendees) > 0 {
		l.event.Organizer = demoEmail
	}
}

func (d *demo) update(r eventRef, f Fields, attendees *[]string, now time.Time) error {
	l, err := d.get(r)
	if err != nil {
		return err
	}
	if err := l.edit(r.Scope, r.RID, f, now); err != nil {
		return err
	}
	d.invite(l, attendees)
	return nil
}

func (d *demo) delete(r eventRef, now time.Time) error {
	l, err := d.get(r)
	if err != nil {
		return err
	}
	gone := r.Scope != "this"
	if !gone {
		if gone, err = l.remove(r.RID, now); err != nil {
			return err
		}
	}
	if gone {
		d.events = slices.DeleteFunc(d.events, func(o *localObject) bool { return o == l })
	}
	return nil
}

func (d *demo) answer(r eventRef, email, partstat string) error {
	l, err := d.get(r)
	if err != nil {
		return err
	}
	l.event.answer(email, partstat)
	return nil
}

func (d *demo) dropCalendar(id string) {
	d.events = slices.DeleteFunc(d.events, func(l *localObject) bool { return l.calendar == id })
	d.tasks = slices.DeleteFunc(d.tasks, func(t Task) bool { return t.CalendarID == id })
}

// settle keeps what a server would: completion times, subtask counts and no waiting marks.
func (d *demo) settle() {
	for i := range d.tasks {
		t := &d.tasks[i]
		t.Pending = false
		switch {
		case t.Status != "COMPLETED":
			t.CompletedAt = ""
		case t.CompletedAt == "":
			t.CompletedAt = d.now().In(d.viewer).Format(time.RFC3339)
		}
		t.Subtasks, t.SubtasksDone = 0, 0
		for _, c := range d.tasks {
			if c.Parent == t.UID && c.CalendarID == t.CalendarID {
				t.Subtasks++
				if c.Status == "COMPLETED" {
					t.SubtasksDone++
				}
			}
		}
	}
}
