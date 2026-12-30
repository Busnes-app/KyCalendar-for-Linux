package engine

import (
	"encoding/json"
	"time"

	"github.com/Busnes-app/kycalendar/mobile"
)

// words are an event's texts. The Calendar core returns them only inside its sealed-content
// container, so a local object keeps them beside the skeleton.
type words struct{ Title, Location, Description string }

func wordsOf(f *Fields) words { return words{f.Title, f.Location, f.Description} }

// localObject is an event this app built and the server has not stored: a demo event, or a
// change still waiting. Its skeleton comes from, and is only read by, the Calendar client core.
type localObject struct {
	calendar string
	uid      string
	skeleton []byte
	master   Fields
	words    map[string]words // by occurrence; "" is the series
	event    Event            // organizer, attendees and flags shared by every occurrence
}

var errInvalid = fail("invalid", "Check the event's title, times and repeat.")

func newLocal(calendar, uid string, f Fields, now time.Time) (*localObject, error) {
	split, err := mobile.NewEvent(mustJSON(f), now.UnixMilli())
	if err != nil {
		return nil, errInvalid
	}
	defer split.Close()
	return &localObject{calendar: calendar, uid: uid, skeleton: split.Skeleton(), master: f,
		words: map[string]words{"": wordsOf(&f)}, event: Event{Editable: true}}, nil
}

func (l *localObject) edit(scope, rid string, f Fields, now time.Time) error {
	edit := struct {
		Fields       Fields `json:"fields"`
		Scope        string `json:"scope"`
		RecurrenceID string `json:"recurrence_id,omitempty"`
	}{f, scope, rid}
	split, err := mobile.EditEvent(l.skeleton, mustJSON(edit), now.UnixMilli())
	if err != nil {
		return errInvalid
	}
	defer split.Close()
	l.skeleton = split.Skeleton()
	if scope == "this" {
		l.words[rid] = wordsOf(&f)
	} else {
		l.master, l.words = f, map[string]words{"": wordsOf(&f)}
	}
	return nil
}

// remove drops one occurrence. gone means it was the last, so the whole event goes.
func (l *localObject) remove(rid string, now time.Time) (gone bool, err error) {
	split, err := mobile.DeleteOccurrence(l.skeleton, rid, now.UnixMilli())
	if err != nil {
		return false, fail("not_found", "This occurrence is no longer there.")
	}
	if split == nil {
		return true, nil
	}
	defer split.Close()
	l.skeleton = split.Skeleton()
	return false, nil
}

// expand lists the occurrences that touch [from, to) as the server would.
func (l *localObject) expand(from, to time.Time, viewer *time.Location) ([]Event, error) {
	raw, err := mobile.ExpandSkeleton(l.skeleton, from.UnixMilli(), to.UnixMilli(), viewer.String())
	if err != nil {
		return nil, errInvalid
	}
	var occ []struct {
		RecurrenceID string `json:"recurrence_id"`
		StartMillis  int64  `json:"start_ms"`
		EndMillis    int64  `json:"end_ms"`
		AllDay       bool   `json:"all_day"`
		FirstDate    string `json:"first_date"`
		EndDate      string `json:"end_date"`
		Partial      bool   `json:"partial"`
	}
	if err := json.Unmarshal(raw, &occ); err != nil {
		return nil, errInvalid
	}
	out := make([]Event, 0, len(occ))
	for _, o := range occ {
		w, override := l.words[o.RecurrenceID]
		if !override || o.RecurrenceID == "" {
			w, override = l.words[""], false
		}
		e := l.event
		e.CalendarID, e.UID, e.RecurrenceID = l.calendar, l.uid, o.RecurrenceID
		e.Title, e.Location, e.Description = w.Title, w.Location, w.Description
		e.SeriesStart, e.SeriesEnd, e.Zone = l.master.Start, l.master.End, l.master.Zone
		e.AllDay, e.Partial, e.Override = o.AllDay, o.Partial, override
		e.Repeat, e.Recurring = l.master.Repeat, l.master.Repeat.Freq != ""
		if o.AllDay {
			e.Start, e.End = o.FirstDate, o.EndDate
		} else {
			e.Start = time.UnixMilli(o.StartMillis).In(viewer).Format(time.RFC3339)
			e.End = time.UnixMilli(o.EndMillis).In(viewer).Format(time.RFC3339)
		}
		out = append(out, e)
	}
	return out, nil
}
