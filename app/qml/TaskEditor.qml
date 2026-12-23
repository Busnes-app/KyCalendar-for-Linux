import QtQuick
import QtQuick.Layouts
import com.kysecurity.calendar
import "Util.js" as U

Sheet {
    id: s
    required property var host
    property var task: null
    property var parentTask: null
    property bool hasDue: false
    property bool hasTime: false
    property date due: new Date()
    property bool changed: false // elsewhere too, since the edit that is open again was made
    property int problem: 0
    property string before
    readonly property var writable: (App.status.calendars ?? []).filter(c => c.writable && c.tasks)
    readonly property bool readOnly: !!task && !task.editable
    // A repeat this form cannot show in words is kept as it is.
    readonly property var rules: ({ "": "", "FREQ=DAILY": "daily", "FREQ=WEEKLY": "weekly", "FREQ=MONTHLY": "monthly", "FREQ=YEARLY": "yearly" })

    title: task ? i18n("Task") : parentTask ? i18n("New step for “%1”", parentTask.title) : i18n("New task")
    action: readOnly ? "" : i18n("Save")
    dirty: (visible || held) && !readOnly && before !== "" && before !== snapshot()
    onActed: save()
    function snapshot() { return JSON.stringify([name.text, notes.text, list.value, hasDue, hasTime, due.getTime(), priority.value, repeat.value, remind.value]) }

    function fill(t) {
        name.text = t.title ?? ""; notes.text = t.notes ?? ""
        hasDue = !!t.due; hasTime = hasDue && !U.isDay(t.due)
        const nine = new Date(); nine.setHours(9, 0, 0, 0)
        due = hasTime ? U.parse(t.due) : hasDue ? new Date(U.day(t.due).setHours(9)) : nine
        priority.value = U.priorityLevel(t.priority ?? 0)
        repeat.value = t.rrule ?? ""
        const r = t.reminders ?? []
        remind.value = !r.length ? -1 : r.length === 1 && r[0].before_min !== undefined ? r[0].before_min : -2
        before = ""; open(); before = snapshot()
        if (!name.text) name.input.forceActiveFocus()
    }
    function create(parent) {
        if (!writable.length) { host.say(i18n("There is no task list you can add to.")); return }
        task = null; parentTask = parent; problem = 0; changed = false
        list.value = parent ? parent.calendar_id : writable[0].id
        fill({})
    }
    function edit(t) { task = t; parentTask = null; problem = 0; changed = false; list.value = t.calendar_id; fill(t) }
    // A change that was not saved: on top of the task as it is now, or as a new one when it is gone.
    function reopen(p) {
        if (!p.uid) { renew(p); return }
        App.call("tasks", {}, (ok, err) => {
            const t = ok ? ok.open.concat(ok.done).find(x => x.uid === p.uid && x.calendar_id === p.calendar) : null
            if (!t) { renew(p); return }
            edit(t); fill(Object.assign({}, t, p.task)); problem = p.id; changed = true
        })
    }
    function renew(p) {
        if (!writable.length) return
        changed = false; task = null; parentTask = null; problem = p.id
        list.value = (writable.find(c => c.id === p.calendar) ?? writable[0]).id
        fill(p.task)
        if (!name.text) name.text = p.title
    }
    function save(then) {
        error = ""
        const was = task ?? {}, f = {}
        const when = hasDue ? (hasTime ? U.iso(due) : U.ds(due)) : ""
        const put = (key, now, old) => { if (now !== old) f[key] = now }
        put("title", name.text, was.title ?? null)
        put("notes", notes.text, was.notes ?? "")
        if (hasTime && was.due && !U.isDay(was.due) && new Date(was.due).getTime() === due.getTime()) { /* the same moment */ } else put("due", when, was.due ?? "")
        if (priority.value !== U.priorityLevel(was.priority ?? 0)) f.priority = priority.value
        put("rrule", hasDue ? repeat.value : "", was.rrule ?? "")
        const set = hasDue ? remind.value : -1
        const old = (was.reminders ?? [])
        if (set >= 0 && !(old.length === 1 && old[0].before_min === set)) f.reminders = [{ before_min: set }]
        else if (set === -1 && old.length && !(remind.value === -2)) f.reminders = []
        if (parentTask) f.parent = parentTask.uid
        busy = true
        App.call("task.save", { calendar: list.value, uid: was.uid ?? "", base: task, fields: f, problem: problem }, (ok, err) => {
            busy = false
            if (err) { error = err.message; return }
            before = ""; finish()
            if (then) then()
        })
    }

    Notice {
        objectName: "task-theirs"
        visible: s.changed && !!s.task
        kind: "warning"
        text: s.task ? i18nc("title, due date", "This task was changed on another device. It now reads: “%1”%2. Saving puts your version in its place.", s.task.title, s.task.due ? ", " + i18n("due %1", U.due(s.task.due)) : "") : ""
    }
    Notice { visible: s.readOnly; text: i18n("You can read this list, but not change it.") }
    ColumnLayout {
        enabled: !s.readOnly
        spacing: 16
        Layout.fillWidth: true
        Field { id: name; objectName: "task-name"; label: i18n("Title"); onAccepted: s.act() }
        Pick { id: list; objectName: "task-listpick"; visible: !s.task && !s.parentTask && s.writable.length > 1; label: i18n("List"); options: s.writable.map(c => ({ value: c.id, label: c.name, color: c.color || Theme.accent })) }
        ColumnLayout {
            spacing: 6
            Layout.fillWidth: true
            T { text: i18n("Due"); font.pixelSize: 14; font.weight: Font.Medium }
            RowLayout {
                spacing: 8
                DatePick { objectName: "due-date"; label: i18n("Due"); date: s.due; none: s.hasDue ? "" : i18n("No due date"); onPicked: d => { s.due = new Date(d.getFullYear(), d.getMonth(), d.getDate(), s.due.getHours(), s.due.getMinutes()); s.hasDue = true } }
                TimePick { objectName: "due-time"; visible: s.hasTime; label: i18n("Due"); date: s.due; onPicked: (h, m) => s.due = new Date(s.due.getFullYear(), s.due.getMonth(), s.due.getDate(), h, m) }
                IconBtn { objectName: "due-clear"; visible: s.hasDue; glyph: "x"; label: i18n("Remove due date"); onClicked: { s.hasDue = false; s.hasTime = false } }
            }
            Toggle { objectName: "due-timed"; visible: s.hasDue; text: i18n("At a time"); checked: s.hasTime; onToggled: s.hasTime = checked }
        }
        Pick {
            id: repeat
            objectName: "task-repeat"
            visible: s.hasDue
            label: i18n("Repeat")
            options: Object.keys(s.rules).map(r => ({ value: r, label: U.repeats().find(x => x.value === s.rules[r]).label }))
                     .concat(s.task?.rrule && !(s.task.rrule in s.rules) ? [{ value: s.task.rrule, label: i18n("In its own way (kept as it is)") }] : [])
        }
        Pick {
            id: remind
            objectName: "task-remind"
            visible: s.hasDue
            label: i18n("Reminder")
            options: [{ value: -1, label: i18n("None") }, { value: 0, label: i18n("When it is due") }, { value: 60, label: i18n("One hour before") }, { value: 1440, label: i18n("One day before") }]
                     .concat(value === -2 ? [{ value: -2, label: i18n("Set elsewhere (kept as it is)") }] : [])
                     .concat(value > 0 && value !== 60 && value !== 1440 ? [{ value: value, label: i18np("One minute before", "%1 minutes before", value) }] : [])
        }
        Pick { id: priority; objectName: "task-priority"; label: i18n("Priority"); options: U.priorities() }
        Area { id: notes; objectName: "task-notes"; label: i18n("Notes") }
    }
    Btn {
        objectName: "task-step"
        visible: !!s.task && !s.readOnly && (s.task.depth ?? 0) < 2 && s.task.status !== "COMPLETED"
        glyph: "plus"; text: i18n("Add a step"); Layout.fillWidth: true
        // What was changed here is saved first.
        onClicked: {
            const t = s.task, step = () => s.host.newTask(t)
            if (s.dirty) s.save(step)
            else { s.finish(); step() }
        }
    }
    Btn { objectName: "task-delete"; visible: !!s.task && !s.readOnly; glyph: "trash"; kind: "danger"; text: i18n("Delete"); Layout.fillWidth: true; onClicked: sure.open() }
    Confirm {
        id: sure
        title: i18n("Delete “%1”?", s.task?.title ?? "")
        action: i18n("Delete")
        onAccepted: App.call("task.delete", { calendar: s.task.calendar_id, uid: s.task.uid, etag: s.task.etag }, (ok, err) => { if (err) s.error = err.message; else { s.before = ""; s.finish() } })
    }
}
