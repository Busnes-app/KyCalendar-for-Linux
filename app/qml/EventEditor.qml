import QtQuick
import QtQuick.Layouts
import QtQuick.Templates as Tpl
import com.kysecurity.calendar
import "Util.js" as U

Sheet {
    id: s
    required property var host
    property var ref: null // {calendar, uid, rid, scope} of the event being changed
    property var form: ({}) // the engine's own fields, so whatever is not shown is kept
    property var base: null // what the engine gave for the event being changed: it goes back with the edit
    property var theirs: null // the event as it is now, when it was changed elsewhere too
    property date from: new Date()
    property date to: new Date() // the last day itself for an all-day event
    property bool allDay: false
    property bool timesTouched: false
    property string freq: ""
    property var weekdays: []
    property bool invited: false // someone else's meeting
    property bool ruleGone: false // a new event in place of one with a custom repeat
    property int problem: 0
    property string before
    readonly property bool one: !!ref && ref.scope === "this"
    readonly property var writable: (App.status.calendars ?? []).filter(c => c.writable && c.events)

    title: ref ? i18n("Edit event") : i18n("New event")
    action: i18n("Save")
    dirty: (visible || held) && before !== "" && before !== snapshot()
    onActed: save()

    function snapshot() {
        return JSON.stringify([name.text, place.text, notes.text, guests.text, calendar.value, allDay, from.getTime(), to.getTime(), freq, weekdays])
    }
    function fill(f, attendees) {
        form = f; name.text = f.title; place.text = f.location; notes.text = f.description
        allDay = f.all_day; timesTouched = false
        from = U.parse(f.start); to = f.all_day ? U.add(U.day(f.end), -1) : U.parse(f.end)
        freq = f.repeat?.freq ?? ""; weekdays = f.repeat?.weekdays ?? []
        guests.text = attendees.join(", ")
        before = ""
        open()
        before = snapshot()
        if (!f.title) name.input.forceActiveFocus()
    }
    function create(day, minutes) {
        ref = null; base = null; theirs = null; problem = 0; invited = false; ruleGone = false
        if (!writable.length) { host.say(i18n("There is no calendar you can add events to.")); return }
        const d = new Date(day.getFullYear(), day.getMonth(), day.getDate())
        // Without a tapped time: the next whole hour today, or 9:00 on another day.
        const now = new Date(), start = new Date(d)
        if (minutes >= 0) start.setMinutes(minutes)
        else start.setHours(U.sameDay(d, now) ? Math.min(23, now.getHours() + 1) : 9)
        const end = new Date(start.getTime() + 3600000)
        const kept = App.setting("calendar/last", "")
        calendar.value = (writable.find(c => c.id === kept) ?? writable[0]).id
        fill({ title: "", location: "", description: "", start: U.iso(start), end: U.iso(end), all_day: false, zone: App.status.zone, repeat: { freq: "" } }, [])
    }
    function edit(e, scope) {
        problem = 0
        const r = { calendar: e.calendar_id, uid: e.uid, rid: scope === "this" ? e.recurrence_id : "", scope: scope }
        App.call("event.edit", r, (ok, err) => {
            if (err) { host.say(err.message); return }
            invited = !!e.organizer && e.organizer !== App.status.email
            ref = r; base = ok; theirs = null; ruleGone = false; calendar.value = e.calendar_id
            fill(ok, ok.guests)
        })
    }
    // A change that was not saved, back in the editor: on top of the event as it is now, or as a new
    // event when there is none.
    function reopen(p) {
        if (!p.uid) { renew(p); return }
        const r = { calendar: p.calendar, uid: p.uid, rid: p.rid ?? "", scope: p.scope || "all" }
        App.call("event.edit", r, (ok, err) => {
            if (err) { renew(p); return }
            ref = r; base = ok; theirs = ok; problem = p.id; invited = false; ruleGone = false
            calendar.value = p.calendar
            // A repeat the person did not change is the one the event has now. Without what it was before, a
            // custom one was not chosen here either.
            const kept = U.sameRepeat(p.fields.repeat, p.base ? p.base.repeat : { freq: "custom" })
            fill(Object.assign({}, p.fields, { repeat: kept ? ok.repeat : p.fields.repeat }), p.guests ?? ok.guests)
        })
    }
    function renew(p) {
        ref = null; base = null; theirs = null; problem = p.id; invited = false
        ruleGone = p.fields.repeat?.freq === "custom"
        calendar.value = (writable.find(c => c.id === p.calendar) ?? writable[0])?.id
        fill(Object.assign({}, p.fields, { repeat: ruleGone ? { freq: "" } : p.fields.repeat }), p.guests ?? [])
    }
    function move(start) { // moving the start keeps the length
        const end = U.moved(to, from, start)
        from = start; to = end; timesTouched = true
    }
    function at(d, h, m) { return new Date(d.getFullYear(), d.getMonth(), d.getDate(), h, m) }
    function save() {
        error = ""
        const f = Object.assign({}, form, { title: name.text, location: place.text, description: notes.text, all_day: allDay })
        if (timesTouched || allDay !== form.all_day) {
            // all day: only the dates count, the hidden times may be in any order
            if (allDay ? U.ds(to) < U.ds(from) : to < from) { error = i18n("The event ends before it starts."); return }
            f.start = allDay ? U.ds(from) : U.iso(from)
            f.end = allDay ? U.ds(U.add(to, 1)) : U.iso(to)
        }
        // "custom" stands for the rule as it is stored: this app never has its text and never writes one for it.
        f.repeat = freq === "weekly" && weekdays.length ? { freq: freq, weekdays: weekdays } : { freq: freq }
        const p = Object.assign({ calendar: calendar.value, fields: f, base: base, problem: problem }, ref ?? {})
        const list = guests.text.split(/[\s,;]+/).filter(x => x)
        if (guests.visible) p.attendees = list
        busy = true
        App.call("event.save", p, (ok, err) => {
            busy = false
            if (err) { error = err.message; return }
            if (!ref) App.setSetting("calendar/last", calendar.value)
            before = ""; finish()
        })
    }

    Notice {
        objectName: "event-theirs"
        visible: !!s.theirs
        kind: "warning"
        text: s.theirs ? i18nc("title, time, place", "This event was changed on another device. It now reads: “%1”, %2%3. Saving puts your version in its place.", s.theirs.title, U.when(s.theirs), s.theirs.location ? ", " + s.theirs.location : "") : ""
    }
    Field { id: name; objectName: "event-name"; label: i18n("Title"); onAccepted: s.act() }
    Pick {
        id: calendar
        objectName: "event-calendar"
        visible: !s.ref
        label: i18n("Calendar")
        options: s.writable.map(c => ({ value: c.id, label: c.name, color: c.color || Theme.accent }))
    }
    Toggle { objectName: "all-day"; text: i18n("All day"); checked: s.allDay; enabled: s.freq !== "custom"; onToggled: { s.allDay = checked; if (!checked && s.form.all_day && !s.timesTouched) { s.from = s.at(s.from, 9, 0); s.to = s.at(s.to, 10, 0) } } }
    component When: RowLayout {
        id: w
        property string label
        property date date
        signal changed(var date)
        spacing: 8
        Layout.fillWidth: true
        ColumnLayout {
            spacing: 6
            T { text: w.label; font.pixelSize: 14; font.weight: Font.Medium }
            RowLayout {
                spacing: 8
                DatePick { objectName: w.objectName + "-date"; label: w.label; date: w.date; onPicked: d => w.changed(s.at(d, w.date.getHours(), w.date.getMinutes())) }
                TimePick { objectName: w.objectName + "-time"; visible: !s.allDay; label: w.label; date: w.date; onPicked: (h, m) => w.changed(s.at(w.date, h, m)) }
            }
        }
    }
    When { objectName: "starts"; label: i18n("Starts"); date: s.from; onChanged: d => s.move(d) }
    When { objectName: "ends"; label: i18n("Ends"); date: s.to; onChanged: d => { s.to = d; s.timesTouched = true } }
    T { visible: !s.allDay && !!s.form.zone && s.form.zone !== App.status.zone; text: i18n("This event belongs to the time zone %1. The times here are yours.", s.form.zone ?? ""); color: Theme.inkMuted; font.pixelSize: 13; wrapMode: Text.Wrap; Layout.fillWidth: true }
    Notice {
        objectName: "event-rule-gone"
        visible: s.ruleGone
        kind: "warning"
        text: i18n("This is saved as a new event, and the custom repeat cannot go with it. Choose how it repeats.")
    }
    Pick {
        objectName: "event-repeat"
        visible: !s.one
        label: i18n("Repeat")
        value: s.freq
        options: U.repeats().concat(s.base?.repeat?.freq === "custom" ? [{ value: "custom", label: i18n("Custom repeat") }] : [])
        onPicked: v => { s.freq = v; if (v === "weekly" && !s.weekdays.length) s.weekdays = [["SU", "MO", "TU", "WE", "TH", "FR", "SA"][s.from.getDay()]] }
    }
    RowLayout {
        visible: !s.one && s.freq === "weekly"
        spacing: 2
        Layout.fillWidth: true
        Repeater {
            model: U.weekdays()
            Tpl.Button {
                id: w
                required property var modelData
                readonly property bool on: s.weekdays.includes(modelData.code)
                objectName: "weekday-" + modelData.code
                Layout.fillWidth: true
                implicitHeight: 44
                implicitWidth: 44
                focusPolicy: Qt.StrongFocus
                Accessible.name: modelData.full
                Accessible.role: Accessible.CheckBox
                Accessible.checked: on
                onClicked: s.weekdays = on ? (s.weekdays.length > 1 ? s.weekdays.filter(c => c !== modelData.code) : s.weekdays) : U.weekdays().map(d => d.code).filter(c => c === modelData.code || s.weekdays.includes(c))
                background: Rectangle { anchors.centerIn: parent; width: 40; height: 40; radius: 20; color: w.on ? Theme.accent : Theme.panel; border.width: w.visualFocus ? 2 : 1; border.color: w.visualFocus ? Theme.inkStrong : Theme.lineStrong }
                contentItem: T { text: w.modelData.label; color: w.on ? Theme.buttonText : Theme.inkStrong; font.weight: Font.DemiBold; horizontalAlignment: Text.AlignHCenter }
            }
        }
    }
    Field { id: place; objectName: "event-place"; label: i18n("Location") }
    Field {
        id: guests
        objectName: "event-guests"
        // Only the organiser changes the guest list, and only for the whole series.
        visible: !!App.status.scheduling && !s.one && !s.invited
        label: i18n("Guests' email addresses, with commas between")
        hints: Qt.ImhEmailCharactersOnly | Qt.ImhNoAutoUppercase
    }
    Area { id: notes; objectName: "event-notes"; label: i18n("Notes") }
}
