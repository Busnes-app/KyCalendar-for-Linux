package engine

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/Busnes-app/kycalendar/mobile"
)

type taskRef struct {
	Calendar string `json:"calendar"`
	UID      string `json:"uid"`
	ETag     string `json:"etag"` // the version the page showed
}

// TaskView is a task with its list's name and what a row shows.
type TaskView struct {
	Task
	Color   string `json:"color"`
	List    string `json:"list_name"`
	Overdue bool   `json:"overdue"`
	Depth   int    `json:"depth"`
}

func (e *Engine) currentTasks() []Task {
	if e.demo != nil {
		return e.demo.tasks
	}
	return overlayTasks(e.state.Tasks, e.state.Outbox)
}

// tasks lists open tasks by due date with subtasks under their parent, then done ones, newest
// first.
func (e *Engine) tasks(none) (any, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.open(); err != nil {
		return nil, err
	}
	now := e.now()
	open, done := []TaskView{}, []TaskView{}
	for _, t := range e.currentTasks() {
		if e.state.Hidden[t.CalendarID] || t.Status == "CANCELLED" {
			continue
		}
		v := TaskView{Task: t}
		if c := e.state.calendar(t.CalendarID); c != nil {
			v.List = c.Name
			if hexColor.MatchString(c.Color) {
				v.Color = c.Color
			}
		}
		if t.Status == "COMPLETED" {
			done = append(done, v)
			continue
		}
		if d, err := dayStart(t.Due, e.viewer); err == nil {
			v.Overdue = !nextDay(d, 1).After(now)
		} else if at, err := time.Parse(time.RFC3339, t.Due); err == nil {
			v.Overdue = at.Before(now)
		}
		open = append(open, v)
	}
	slices.SortStableFunc(open, func(a, b TaskView) int {
		return cmp.Or(cmp.Compare(dueKey(&a, e.viewer), dueKey(&b, e.viewer)), cmp.Compare(priorityKey(a.Priority), priorityKey(b.Priority)),
			cmp.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)), cmp.Compare(a.UID, b.UID))
	})
	slices.SortStableFunc(done, func(a, b TaskView) int { return cmp.Compare(b.CompletedAt, a.CompletedAt) })
	return map[string]any{"open": nest(open), "done": done}, nil
}

func dueKey(t *TaskView, viewer *time.Location) int64 {
	if at, err := taskTime(t.Due, viewer); err == nil {
		return at.Unix()
	}
	return 1 << 60
}

func priorityKey(p int) int {
	if p == 0 {
		return 10
	}
	return p
}

// nest puts each subtask under its parent, at most two levels down as the server allows. A
// subtask whose parent is not listed stands on its own.
func nest(list []TaskView) []TaskView {
	out := make([]TaskView, 0, len(list))
	listed := func(cal, uid string) bool {
		return slices.ContainsFunc(list, func(t TaskView) bool { return t.CalendarID == cal && t.UID == uid })
	}
	var add func(t TaskView, depth int)
	add = func(t TaskView, depth int) {
		t.Depth = depth
		out = append(out, t)
		if depth >= 2 {
			return
		}
		for _, c := range list {
			if c.Parent == t.UID && c.CalendarID == t.CalendarID && c.UID != t.UID {
				add(c, depth+1)
			}
		}
	}
	for _, t := range list {
		if t.Parent == "" || !listed(t.CalendarID, t.Parent) {
			add(t, 0)
		}
	}
	if len(out) < len(list) { // a parent cycle: show what the walk missed rather than hide it
		for _, t := range list {
			if !slices.ContainsFunc(out, func(o TaskView) bool { return o.UID == t.UID && o.CalendarID == t.CalendarID }) {
				out = append(out, t)
			}
		}
	}
	return out
}

func (e *Engine) saveTask(p struct {
	taskRef
	Fields  TaskFields `json:"fields"`
	Base    *Task      `json:"base"`    // the task as the person saw it; required for a change
	Problem int64      `json:"problem"` // the refused change this one takes the place of
}) (any, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.open(); err != nil {
		return nil, err
	}
	if p.Fields.Title != nil {
		*p.Fields.Title = strings.TrimSpace(*p.Fields.Title)
	}
	if p.UID == "" && (p.Fields.Title == nil || *p.Fields.Title == "") || p.Fields.Title != nil && *p.Fields.Title == "" {
		return nil, fail("invalid", "Give the task a title.")
	}
	if p.Fields.Due != nil || p.Fields.Start != nil {
		zone := e.viewer.String()
		p.Fields.Zone = &zone
	}
	// The Calendar core's own rules decide what a task may hold; a title stands in for an
	// absent one, because a new task needs it.
	check := p.Fields
	if check.Title == nil {
		stand := "x"
		check.Title = &stand
	}
	split, err := mobile.NewTask(mustJSON(check), e.now().UnixMilli())
	if err != nil {
		return nil, fail("invalid", "Check the task's title, dates and repeat.")
	}
	split.Close()
	if p.Fields.Parent != nil {
		parent := e.name(p.Calendar, *p.Fields.Parent)
		p.Fields.Parent = &parent
	}
	if p.UID == "" {
		c := e.state.calendar(p.Calendar)
		if c == nil || !c.writable() || !c.holds("VTODO") {
			return nil, fail("read_only", "Choose a task list you can add to.")
		}
		uid := localUID(e.state.NextID)
		op := Op{Kind: "task.create", Calendar: p.Calendar, UID: uid, Task: &p.Fields, Title: *p.Fields.Title}
		if e.demo != nil {
			e.state.id()
			e.demo.tasks = overlayTasks(e.demo.tasks, []Op{op})
			e.demo.settle()
			return map[string]string{"uid": uid}, nil
		}
		if err := e.queue(op, p.Problem); err != nil {
			return nil, err
		}
		return map[string]string{"uid": uid}, nil
	}
	t, err := e.writableTask(p.taskRef)
	if err != nil {
		return nil, err
	}
	if p.Base == nil {
		return nil, fail("bad_request", "The request was not understood.")
	}
	op := Op{Kind: "task.update", Calendar: p.Calendar, UID: t.UID, ETag: e.started(p.Calendar, p.UID, p.Base.ETag), Task: &p.Fields, TaskBase: p.Base, Title: t.Title}
	if e.demo != nil {
		e.demo.tasks = overlayTasks(e.demo.tasks, []Op{op})
		e.demo.settle()
		return map[string]string{"uid": p.UID}, nil
	}
	if err := e.queue(op, p.Problem); err != nil {
		return nil, err
	}
	return map[string]string{"uid": p.UID}, nil
}

func (e *Engine) writableTask(r taskRef) (*Task, error) {
	list := e.currentTasks()
	r.UID = e.name(r.Calendar, r.UID)
	i := slices.IndexFunc(list, func(t Task) bool { return t.CalendarID == r.Calendar && t.UID == r.UID })
	if i < 0 {
		return nil, fail("not_found", "This task is no longer there.")
	}
	if !list[i].Editable {
		return nil, fail("read_only", "This list is read-only for you.")
	}
	return &list[i], nil
}

func (e *Engine) deleteTask(r taskRef) (any, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.open(); err != nil {
		return nil, err
	}
	t, err := e.writableTask(r)
	if err != nil {
		return nil, err
	}
	if err := e.stale(r.Calendar, r.UID, r.ETag, t.ETag); err != nil {
		return nil, err
	}
	r.UID = t.UID
	op := Op{Kind: "task.delete", Calendar: r.Calendar, UID: r.UID, ETag: t.ETag, Title: t.Title}
	if e.demo != nil {
		e.demo.tasks = overlayTasks(e.demo.tasks, []Op{op})
		return none{}, nil
	}
	if gone, err := e.dropUnsent(r.UID); gone || err != nil {
		return none{}, err
	}
	return none{}, e.queue(op, 0)
}
