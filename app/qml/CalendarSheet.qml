import QtQuick
import QtQuick.Dialogs
import QtQuick.Layouts
import QtQuick.Templates as Tpl
import com.kysecurity.calendar
import "Util.js" as U

// Makes, subscribes to, changes, imports into and deletes one calendar.
Sheet {
    id: s
    required property var host
    property var entry: null
    property string mode: "events" // events, tasks or link, for a new one
    property string color: U.palette[0]
    readonly property bool owner: !!entry && entry.role === "owner"

    title: entry ? i18n("Calendar") : mode === "tasks" ? i18n("New task list") : mode === "link" ? i18n("Calendar from a link") : i18n("New calendar")
    action: entry && !owner ? "" : entry ? i18n("Save") : i18n("Add")
    onActed: save()
    function create(kind) { entry = null; mode = kind; color = U.palette[0]; name.text = ""; link.text = ""; open(); (kind === "link" ? link : name).input.forceActiveFocus() }
    function edit(c) { entry = c; color = c.color || U.palette[0]; name.text = c.name; open() }
    function run(method, params, then) {
        error = ""; busy = true
        App.call(method, params, (ok, err) => { busy = false; if (err) error = err.message; else then(ok) })
    }
    function save() {
        if (entry) run("calendar.update", { id: entry.id, name: name.text, color: color === (entry.color || U.palette[0]) ? entry.color : color, was: { name: entry.name, color: entry.color } }, () => finish())
        else if (mode === "link") run("calendar.subscribe", { url: link.text, name: name.text, color: color }, () => finish())
        else run("calendar.create", { name: name.text, color: color, tasks: mode === "tasks" }, () => finish())
    }
    T { visible: s.busy; text: s.mode === "link" && !s.entry ? i18n("Your server is reading the calendar. This can take a minute.") : i18n("One moment…"); color: Theme.inkMuted; wrapMode: Text.Wrap; Layout.fillWidth: true }
    ColumnLayout {
        enabled: (!s.entry || s.owner) && !s.busy
        spacing: 16
        Layout.fillWidth: true
        Field { id: link; objectName: "calendar-link"; visible: s.mode === "link" && !s.entry; label: i18n("Link to the calendar"); placeholder: "https://…"; hints: Qt.ImhUrlCharactersOnly | Qt.ImhNoAutoUppercase }
        Field { id: name; objectName: "calendar-name"; label: i18n("Name"); onAccepted: s.act() }
        T { text: i18n("Colour"); font.pixelSize: 14; font.weight: Font.Medium }
        Flow {
            Layout.fillWidth: true
            Layout.topMargin: -10
            Repeater {
                model: U.palette.includes(s.entry?.color) || !s.entry?.color ? U.palette : [s.entry.color].concat(U.palette)
                Tpl.Button {
                    id: c
                    required property var modelData
                    required property int index
                    width: 48; height: 48
                    focusPolicy: Qt.StrongFocus
                    Accessible.name: i18n("Colour %1", index + 1)
                    Accessible.role: Accessible.RadioButton
                    Accessible.checked: s.color === modelData
                    onClicked: s.color = modelData
                    background: Rectangle { anchors.centerIn: parent; width: 44; height: 44; radius: 22; color: "transparent"; border.width: s.color === c.modelData || c.visualFocus ? 2 : 0; border.color: c.visualFocus ? Theme.accent : Theme.inkStrong
                        Rectangle { anchors.centerIn: parent; width: 32; height: 32; radius: 16; color: c.modelData } }
                    contentItem: Item { Ic { visible: s.color === c.modelData; anchors.centerIn: parent; name: "check"; color: "#ffffff" } }
                }
            }
        }
    }
    Notice { visible: !!s.entry && !s.owner && !s.entry.subscription; text: i18n("This calendar is shared with you. Only its owner can change it.") }
    ColumnLayout {
        visible: !!s.entry?.subscription
        spacing: 12
        Layout.fillWidth: true
        T { text: i18n("From %1. Your server keeps it up to date; you cannot change its events.", s.entry?.subscription?.host ?? ""); wrapMode: Text.Wrap; Layout.fillWidth: true }
        Notice { visible: !!s.entry?.subscription?.error; kind: "warning"; text: i18n("It could not be updated: %1", s.entry?.subscription?.error ?? "") }
        Btn { objectName: "calendar-refresh"; text: i18n("Update now"); glyph: "refresh-cw"; enabled: !s.busy; Layout.fillWidth: true; onClicked: s.run("calendar.refresh", { id: s.entry.id }, () => s.host.say(i18n("Updated."))) }
    }
    ColumnLayout {
        visible: !!s.entry && s.entry.writable && s.entry.events && !App.status.demo
        spacing: 8
        Layout.fillWidth: true
        Heading { text: i18n("Import"); font.pixelSize: 15 }
        T { text: i18n("Add the events of a CSV file from Outlook or Google Calendar. Events already here are skipped."); wrapMode: Text.Wrap; Layout.fillWidth: true }
        T { text: i18n("How the file writes 3 December"); font.pixelSize: 14; font.weight: Font.Medium }
        Segments { id: order; Layout.fillWidth: true; value: "mdy"; options: [{ value: "mdy", label: "12/3" }, { value: "dmy", label: "3/12" }]; onPicked: v => value = v }
        Btn { objectName: "calendar-import"; text: i18n("Choose a file"); glyph: "upload"; enabled: !s.busy; Layout.fillWidth: true; onClicked: file.open() }
    }
    Btn { objectName: "calendar-delete"; visible: s.owner; kind: "danger"; glyph: "trash"; text: s.entry?.subscription ? i18n("Remove") : i18n("Delete"); enabled: !s.busy; Layout.fillWidth: true; onClicked: sure.open() }

    FileDialog {
        id: file
        nameFilters: [i18n("CSV files (*.csv)")]
        onAccepted: {
            s.busy = true; s.error = ""
            App.importCsv(s.entry.id, selectedFile, order.value === "dmy", (r, err) => {
                s.busy = false
                if (err) { s.error = err.message; return }
                let text = i18np("One event was added.", "%1 events were added.", r.imported)
                if (r.duplicates) text += " " + i18np("One was already here.", "%1 were already here.", r.duplicates)
                if (r.skipped_count) text += " " + i18np("One line could not be read.", "%1 lines could not be read.", r.skipped_count)
                if (r.stopped) text += " " + r.stopped
                s.host.say(text); s.finish()
            })
        }
    }
    Confirm {
        id: sure
        title: i18n("Delete “%1”?", s.entry?.name ?? "")
        text: s.entry?.subscription ? i18n("Its events leave this app. The original calendar stays as it is.") : i18n("Everything in it is deleted for everyone who uses it. This cannot be undone.")
        action: s.entry?.subscription ? i18n("Remove") : i18n("Delete")
        onAccepted: s.run("calendar.delete", { id: s.entry.id }, () => s.finish())
    }
}
