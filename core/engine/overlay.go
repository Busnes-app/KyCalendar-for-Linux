package engine

import (
	"slices"
	"time"
)

// overlay applies the changes still waiting to be sent to the server's occurrences, so the
// calendar shows what the person did. The server's own answer replaces it after the next sync.
func overlay(events []Event, ops []Op, email string, from, to time.Time, viewer *time.Location, now time.Time) []Event {
	events = slices.Clone(events)
	for i := range ops {
		op := &ops[i]
		mine := func(e Event) bool { return e.CalendarID == op.Calendar && e.UID == op.UID }
		switch op.Kind {
		case "event.create":
			events = append(events, pendingObject(op, *op.Fields, from, to, viewer, now)...)
		case "event.delete":
			events = slices.DeleteFunc(events, func(e Event) bool {
				return mine(e) && (op.Scope != "this" || e.RecurrenceID == op.RID)
			})
		case "event.rsvp":
			for j := range events {
				if mine(events[j]) && (op.RID == "" || events[j].RecurrenceID == op.RID) {
					events[j].answer(email, op.Partstat)
					events[j].Pending = true
				}
			}
		case "event.update":
			events = overlayUpdate(events, op, mine, from, to, viewer, now)
		}
	}
	return slices.DeleteFunc(events, func(e Event) bool {
		s, end, ok := e.span(viewer)
		return !ok || !s.Before(to) || (end.Before(from) || end.Equal(from) && !s.Equal(end))
	})
}

func (e *Event) answer(email, partstat string) {
	e.MyStatus = partstat
	e.Attendees = slices.Clone(e.Attendees)
	for i := range e.Attendees {
		if e.Attendees[i].Email == email {
			e.Attendees[i].Status = partstat
		}
	}
}

func pendingObject(op *Op, f Fields, from, to time.Time, viewer *time.Location, now time.Time) []Event {
	l, err := newLocal(op.Calendar, op.UID, f, now)
	if err != nil {
		return nil
	}
	l.event.Pending, l.event.ETag = true, op.ETag
	if op.Attendees != nil {
		for _, a := range *op.Attendees {
			l.event.Attendees = append(l.event.Attendees, Attendee{Email: a, Status: "NEEDS-ACTION"})
		}
	}
	out, err := l.expand(from, to, viewer)
	if err != nil {
		return nil
	}
	return out
}

func overlayUpdate(events []Event, op *Op, mine func(Event) bool, from, to time.Time, viewer *time.Location, now time.Time) []Event {
	f := op.Fields
	if op.Scope == "this" {
		for i := range events {
			if e := &events[i]; mine(*e) && e.RecurrenceID == op.RID {
				e.Title, e.Location, e.Description = f.Title, f.Location, f.Description
				e.Start, e.End, e.AllDay, e.Override, e.Pending = f.Start, f.End, f.AllDay, true, true
			}
		}
		return events
	}
	sameShape := op.Base != nil && f.Repeat.equal(op.Base.Repeat) && f.AllDay == op.Base.AllDay && f.Zone == op.Base.Zone
	if !sameShape {
		// A new rule: ask the Calendar core for its occurrences.
		var keep Event
		if i := slices.IndexFunc(events, mine); i >= 0 {
			keep = events[i]
		}
		events = slices.DeleteFunc(events, mine)
		fresh := pendingObject(op, *f, from, to, viewer, now)
		for i := range fresh {
			fresh[i].Organizer, fresh[i].MyStatus = keep.Organizer, keep.MyStatus
			if op.Attendees == nil {
				fresh[i].Attendees = keep.Attendees
			}
		}
		return append(events, fresh...)
	}
	for i := range events {
		e := &events[i]
		if !mine(*e) {
			continue
		}
		e.Pending = true
		if op.Attendees != nil {
			e.Attendees = attendeesAfter(e.Attendees, *op.Attendees)
		}
		if e.Override {
			continue // an occurrence changed by itself keeps its own words and times
		}
		e.Title, e.Location, e.Description = f.Title, f.Location, f.Description
		e.shift(op.Base, f, viewer)
	}
	return events
}

// attendeesAfter is the list after an edit: people who stay keep their answer.
func attendeesAfter(old []Attendee, emails []string) []Attendee {
	out := make([]Attendee, 0, len(emails))
	for _, m := range emails {
		a := Attendee{Email: m, Status: "NEEDS-ACTION"}
		if i := slices.IndexFunc(old, func(o Attendee) bool { return o.Email == m }); i >= 0 {
			a = old[i]
		}
		out = append(out, a)
	}
	return out
}

// shift moves one occurrence as the series moved: by the same wall-clock step in the event's
// zone, with the new length.
func (e *Event) shift(base, f *Fields, viewer *time.Location) {
	zone, err := time.LoadLocation(f.Zone)
	if err != nil || f.AllDay {
		zone = viewer
	}
	oldStart, _, ok1 := spanOf(base.Start, base.End, base.AllDay, zone)
	newStart, newEnd, ok2 := spanOf(f.Start, f.End, f.AllDay, zone)
	start, _, ok3 := spanOf(e.Start, e.End, e.AllDay, zone)
	if !ok1 || !ok2 || !ok3 {
		return
	}
	step := wall(newStart).Sub(wall(oldStart))
	length := wall(newEnd).Sub(wall(newStart))
	s := inZone(wall(start).Add(step), zone)
	if f.AllDay {
		e.Start, e.End = s.Format(time.DateOnly), inZone(wall(s).Add(length), zone).Format(time.DateOnly)
	} else {
		end := s.Add(newEnd.Sub(newStart))
		e.Start, e.End = s.In(viewer).Format(time.RFC3339), end.In(viewer).Format(time.RFC3339)
	}
	e.SeriesStart, e.SeriesEnd = f.Start, f.End
}

// wall is t's clock reading as if in UTC, so steps count wall-clock time, not elapsed time.
func wall(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.UTC)
}

func inZone(w time.Time, zone *time.Location) time.Time {
	return time.Date(w.Year(), w.Month(), w.Day(), w.Hour(), w.Minute(), w.Second(), 0, zone)
}

// overlayTasks is overlay for to-dos.
func overlayTasks(list []Task, ops []Op) []Task {
	list = slices.Clone(list)
	for i := range ops {
		op := &ops[i]
		at := slices.IndexFunc(list, func(t Task) bool { return t.CalendarID == op.Calendar && t.UID == op.UID })
		switch {
		case op.Kind == "task.create":
			t := Task{CalendarID: op.Calendar, UID: op.UID, Status: "NEEDS-ACTION", Editable: true, Pending: true}
			op.Task.apply(&t)
			list = append(list, t)
		case op.Kind == "task.update" && at >= 0:
			op.Task.apply(&list[at])
			list[at].Pending = true
		case op.Kind == "task.delete" && at >= 0:
			list = slices.Delete(list, at, at+1)
		}
	}
	return list
}

// merge is a three-way merge of one event edit: what the person changed wins, what they left
// alone follows the server. The times, all-day switch and zone are one choice.
func merge(base, mine, theirs Fields) Fields {
	out := theirs
	if mine.Title != base.Title {
		out.Title = mine.Title
	}
	if mine.Location != base.Location {
		out.Location = mine.Location
	}
	if mine.Description != base.Description {
		out.Description = mine.Description
	}
	if !mine.sameTimes(base) {
		out.Start, out.End, out.AllDay, out.Zone = mine.Start, mine.End, mine.AllDay, mine.Zone
	}
	if !mine.Repeat.equal(base.Repeat) {
		out.Repeat = mine.Repeat
	}
	return out
}

func (f Fields) sameTimes(o Fields) bool {
	s1, e1, ok1 := spanOf(f.Start, f.End, f.AllDay, time.UTC)
	s2, e2, ok2 := spanOf(o.Start, o.End, o.AllDay, time.UTC)
	return ok1 && ok2 && f.AllDay == o.AllDay && f.Zone == o.Zone && s1.Equal(s2) && e1.Equal(e2)
}
