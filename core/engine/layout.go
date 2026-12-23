package engine

import (
	"cmp"
	"slices"
	"time"
)

// Segment is the part of an event on one day: minutes from that day's midnight on the clock,
// and its lane among events at the same time.
type Segment struct {
	Event
	Color    string `json:"color"`
	Calendar string `json:"calendar_name"`
	StartMin int    `json:"start_min"`
	EndMin   int    `json:"end_min"`
	Lane     int    `json:"lane"`
	Lanes    int    `json:"lanes"`
	Before   bool   `json:"before,omitempty"` // it began on an earlier day
	After    bool   `json:"after,omitempty"`  // it goes on to a later day
}

// Day is one day of a view.
type Day struct {
	Date   string    `json:"date"`
	AllDay []Segment `json:"all_day"`
	Timed  []Segment `json:"timed"`
}

// layoutDays places events on count days from first (a date in viewer). A timed event of a day
// or longer sits with the all-day ones. minMinutes is the shortest block a view draws, so short
// events that would cover each other get their own lanes.
func layoutDays(events []Event, first time.Time, count, minMinutes int, viewer *time.Location, info func(*Event) (color, name string)) []Day {
	days := make([]Day, count)
	for i := range days {
		days[i] = Day{Date: first.AddDate(0, 0, i).Format(time.DateOnly), AllDay: []Segment{}, Timed: []Segment{}}
	}
	for i := range events {
		e := &events[i]
		start, end, ok := e.span(viewer)
		if !ok {
			continue
		}
		color, name := info(e)
		long := !e.AllDay && end.Sub(start) >= 24*time.Hour
		for d := range days {
			day := first.AddDate(0, 0, d)
			next := first.AddDate(0, 0, d+1)
			if !start.Before(next) || end.Before(day) || end.Equal(day) && !start.Equal(end) {
				continue
			}
			seg := Segment{Event: *e, Color: color, Calendar: name, Lanes: 1, EndMin: 24 * 60,
				Before: start.Before(day), After: end.After(next)}
			if e.AllDay || long {
				days[d].AllDay = append(days[d].AllDay, seg)
				continue
			}
			if !seg.Before {
				seg.StartMin = start.Hour()*60 + start.Minute()
			}
			if end.Before(next) {
				seg.EndMin = end.Hour()*60 + end.Minute()
			}
			// A clock that goes back can end an event at an earlier reading than it began.
			seg.EndMin = max(seg.EndMin, seg.StartMin)
			days[d].Timed = append(days[d].Timed, seg)
		}
	}
	for d := range days {
		slices.SortStableFunc(days[d].AllDay, func(a, b Segment) int {
			return cmp.Or(cmp.Compare(a.Start, b.Start), cmp.Compare(b.End, a.End), cmp.Compare(a.Title, b.Title), cmp.Compare(a.UID, b.UID))
		})
		slices.SortStableFunc(days[d].Timed, func(a, b Segment) int {
			return cmp.Or(cmp.Compare(a.StartMin, b.StartMin), cmp.Compare(b.EndMin, a.EndMin), cmp.Compare(a.Title, b.Title), cmp.Compare(a.UID, b.UID))
		})
		assignLanes(days[d].Timed, minMinutes)
	}
	return days
}

// assignLanes puts overlapping events side by side: each takes the first free lane, and a run
// of events that touch shares one lane count.
func assignLanes(segs []Segment, minMinutes int) {
	drawnEnd := func(s *Segment) int { return max(s.EndMin, s.StartMin+minMinutes) }
	for i := 0; i < len(segs); {
		var laneEnds []int
		groupEnd, j := 0, i
		for ; j < len(segs) && (j == i || segs[j].StartMin < groupEnd); j++ {
			lane := slices.IndexFunc(laneEnds, func(end int) bool { return end <= segs[j].StartMin })
			if lane < 0 {
				lane = len(laneEnds)
				laneEnds = append(laneEnds, 0)
			}
			laneEnds[lane] = drawnEnd(&segs[j])
			segs[j].Lane = lane
			groupEnd = max(groupEnd, laneEnds[lane])
		}
		for ; i < j; i++ {
			segs[i].Lanes = len(laneEnds)
		}
	}
}
