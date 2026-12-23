import QtQuick
import QtQuick.Layouts
import com.kysecurity.calendar
import "Util.js" as U

// One event's details, and the answer to an invitation.
Sheet {
    id: s
    required property var host
    property var ev: ({})
    title: i18n("Event")
    function show(e) { ev = e; open() }
    readonly property bool series: !!ev.recurring
    // An occurrence whose identity is not known can only be changed with its whole series.
    readonly property bool single: series && !!ev.recurrence_id
    function ref(scope) { return { calendar: ev.calendar_id, uid: ev.uid, rid: scope === "this" ? ev.recurrence_id : "", scope: scope, etag: ev.etag } }
    function remove(scope) {
        App.call("event.delete", ref(scope), (ok, err) => { if (err) s.error = err.message; else { s.finish(); s.host.say(i18n("Deleted “%1”.", s.ev.title)) } })
    }
    function reply(answer) {
        busy = true
        App.call("event.rsvp", Object.assign(ref("all"), { answer: answer }), (ok, err) => {
            busy = false
            if (err) { error = err.message; return }
            ev = Object.assign({}, ev, { my_status: answer }); error = ""
        })
    }
    component Line: RowLayout {
        property string glyph
        property string text
        property color tint: Theme.ink
        visible: text
        spacing: 14
        Layout.fillWidth: true
        Ic { name: parent.glyph; color: Theme.inkMuted; Layout.alignment: Qt.AlignTop; Layout.topMargin: 1 }
        T { text: parent.text; color: parent.tint; wrapMode: Text.Wrap; Layout.fillWidth: true }
    }
    RowLayout {
        spacing: 12
        Rectangle { width: 6; Layout.fillHeight: true; radius: 3; color: s.ev.color || Theme.accent }
        ColumnLayout {
            spacing: 4
            T { objectName: "event-title"; text: s.ev.title ?? ""; color: Theme.inkStrong; font.pixelSize: 24; font.weight: Font.Bold; wrapMode: Text.Wrap; font.strikeout: !!s.ev.cancelled; Layout.fillWidth: true }
            T { text: s.ev.start ? U.when(s.ev) : ""; font.pixelSize: 16; wrapMode: Text.Wrap; Layout.fillWidth: true }
        }
    }
    Notice { visible: !!s.ev.cancelled; kind: "warning"; text: i18n("This event was cancelled.") }
    Notice { visible: !!s.ev.unknown_zone; kind: "warning"; text: i18n("This event names a time zone nobody knows, so its time may be off.") }
    Line { glyph: "calendar-days"; text: s.ev.calendar_name ?? "" }
    Line { glyph: "repeat"; text: s.ev.repeat?.freq ? U.repeatText(s.ev.repeat) : s.series ? i18n("Part of a series") : "" }
    Line { glyph: "map-pin"; text: s.ev.location ?? "" }
    Line { glyph: "text-align-start"; text: s.ev.description ?? "" }
    Btn { visible: !!s.ev.meeting_url && s.ev.meeting_url.startsWith("https://"); glyph: "video"; text: i18n("Join the meeting"); Layout.fillWidth: true; onClicked: Qt.openUrlExternally(s.ev.meeting_url) }
    Repeater { model: (s.ev.files ?? []).filter(f => f.url.startsWith("https://")); Btn { required property var modelData; glyph: "link"; text: modelData.name || i18n("Attached file"); Layout.fillWidth: true; onClicked: Qt.openUrlExternally(modelData.url) } }
    Line { glyph: "users"; text: s.ev.organizer ? i18n("Organised by %1", s.ev.organizer === App.status.email ? i18n("you") : s.ev.organizer) : "" }
    Repeater {
        model: s.ev.attendees ?? []
        RowLayout {
            required property var modelData
            Layout.leftMargin: 34
            Layout.fillWidth: true
            spacing: 8
            T { text: modelData.email === App.status.email ? i18n("You") : modelData.email; Layout.fillWidth: true; wrapMode: Text.WrapAnywhere }
            T { text: U.answer(modelData.email === App.status.email && s.ev.my_status ? s.ev.my_status : modelData.status); color: Theme.inkMuted; font.pixelSize: 13 }
        }
    }
    ColumnLayout {
        visible: !!s.ev.my_status && !!s.ev.editable && !s.ev.cancelled
        spacing: 8
        Layout.fillWidth: true
        Heading { text: s.series ? i18n("Are you coming to all of them?") : i18n("Are you coming?"); font.pixelSize: 15 }
        Segments {
            objectName: "rsvp"
            enabled: !s.busy
            Layout.fillWidth: true
            value: s.ev.my_status
            options: ["ACCEPTED", "TENTATIVE", "DECLINED"].map(v => ({ value: v, label: U.answer(v) }))
            onPicked: v => s.reply(v)
        }
    }
    Line { glyph: "clock"; text: s.ev.pending ? i18n("This change has not been sent yet.") : "" }
    Line { glyph: "info"; text: s.ev.stale ? i18n("The server's newest version could not be read. This is the one from before.") : "" }
    Line { glyph: "lock"; text: s.ev.uid && !s.ev.editable ? i18n("You can read this calendar, but not change it.") : "" }
    GridLayout {
        visible: !!s.ev.editable
        columns: 2
        columnSpacing: 12
        uniformCellWidths: true
        Layout.fillWidth: true
        Btn { objectName: "event-edit"; glyph: "pencil"; text: i18n("Edit"); Layout.fillWidth: true; onClicked: if (s.single) scope.open(); else { s.finish(); s.host.editEvent(s.ev, "all") } }
        Btn { objectName: "event-delete"; glyph: "trash"; kind: "danger"; text: i18n("Delete"); Layout.fillWidth: true; onClicked: sure.open() }
    }
    Menu {
        id: scope
        title: i18n("Edit what?")
        options: [{ value: "this", label: i18n("Only this event") }, { value: "all", label: i18n("All events in the series") }]
        onPicked: v => { s.finish(); s.host.editEvent(s.ev, v) }
    }
    Confirm {
        id: sure
        title: i18n("Delete “%1”?", s.ev.title ?? "")
        text: (s.ev.attendees ?? []).length && s.ev.organizer === App.status.email ? i18n("The people you invited will be told.") : ""
        action: s.single ? i18n("Delete only this event") : i18n("Delete")
        second: s.single ? i18n("Delete all events in the series") : ""
        onAccepted: s.remove(s.single ? "this" : "all")
        onSecondAccepted: s.remove("all")
    }
}
