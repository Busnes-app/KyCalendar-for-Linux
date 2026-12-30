import QtQuick
import QtQuick.Layouts
import org.kde.kirigami as Kirigami
import com.kysecurity.calendar

// Everything the app shows of one account: its pages, sheets, drafts and choices. The window makes
// a new one for each account, so nothing of the last one can stay.
Item {
    id: a
    objectName: "account"
    // Three shapes: a sidebar where there is room, a rail on a phone on its side, a bottom bar
    // on a phone held upright.
    readonly property bool wide: width >= 860 && height >= 480
    readonly property bool rail: !wide && width > height
    // A tablet, or a laptop folded into one: room for the desktop layout, but fingers use it.
    readonly property bool touch: Kirigami.Settings.tabletMode || Kirigami.Settings.isMobile
    property string section: "calendar"
    // A form holds something that is not saved, also while an ended session hides it.
    readonly property bool unsaved: eventEditor.dirty || taskEditor.dirty
    // A new form must not take the place of one that is open.
    readonly property bool covered: [eventSheet, eventEditor, taskEditor, calendarSheet, unclearSheet].some(s => s.visible || s.held)
    signal said(string text)

    function newEvent(date, minutes) { eventEditor.create(date, minutes) }
    function showEvent(e) { eventSheet.show(e) }
    function editEvent(e, scope) { eventEditor.edit(e, scope) }
    function newTask(parentTask) { taskEditor.create(parentTask) }
    function editTask(t) { taskEditor.edit(t) }
    function editCalendar(c) { calendarSheet.edit(c) }
    function addCalendar(kind) { calendarSheet.create(kind) }
    function reopen(p) {
        if (p.kind === "event.create" || p.kind === "event.update") eventEditor.reopen(p)
        else if (p.kind === "task.create" || p.kind === "task.update") taskEditor.reopen(p)
    }
    function showUnclear() { unclearSheet.open() }
    function say(text) { said(text) }

    readonly property var sections: [
        { id: "calendar", glyph: "calendar-days", label: i18n("Calendar"), count: 0 },
        { id: "tasks", glyph: "list-todo", label: i18n("Tasks"), count: 0 },
        { id: "invitations", glyph: "mail-open", label: i18n("Invitations"), count: App.status.invitations ?? 0 },
        { id: "settings", glyph: "settings", label: i18n("Settings"), count: (App.status.problems ?? []).length }
    ]

    Item {
        id: shell
        anchors.fill: parent

        Rectangle {
            id: side
            visible: a.wide
            width: visible ? 264 : 0
            height: parent.height
            color: Theme.sidebar
            Rectangle { anchors.right: parent.right; width: 1; height: parent.height; color: Theme.line }
            Loader { anchors.fill: parent; active: a.wide; sourceComponent: Sidebar { host: a; calendar: page } }
        }
        Rectangle {
            id: railBar
            visible: a.rail
            width: visible ? 76 : 0
            height: parent.height
            color: Theme.sidebar
            Column {
                anchors.centerIn: parent
                width: parent.width
                Repeater { model: a.rail ? a.sections : []; NavItem { required property var modelData; item: modelData; host: a; width: 76; height: Math.min(68, shell.height / 4) } }
            }
        }

        ColumnLayout {
            anchors { left: a.wide ? side.right : railBar.right; right: parent.right; top: parent.top; bottom: parent.bottom }
            spacing: 0

            Notices { host: a; Layout.fillWidth: true; Layout.maximumHeight: shell.height * 0.45 }

            Item {
                Layout.fillWidth: true
                Layout.fillHeight: true
                CalendarPage { id: page; objectName: "page-calendar"; anchors.fill: parent; host: a; visible: a.section === "calendar" }
                TasksPage { objectName: "page-tasks"; anchors.fill: parent; host: a; visible: a.section === "tasks" }
                InvitesPage { objectName: "page-invitations"; anchors.fill: parent; host: a; visible: a.section === "invitations" }
                Loader { objectName: "page-settings"; anchors.fill: parent; active: a.section === "settings"; sourceComponent: SettingsPage { host: a } }
            }

            Rectangle {
                visible: !a.wide && !a.rail
                Layout.fillWidth: true
                implicitHeight: 64
                color: Theme.sidebar
                Rectangle { width: parent.width; height: 1; color: Theme.line }
                Row {
                    anchors.fill: parent
                    Repeater { model: a.sections; NavItem { required property var modelData; item: modelData; host: a; width: a.width / 4; height: 64 } }
                }
            }
        }
    }

    EventSheet { id: eventSheet; objectName: "event-sheet"; host: a }
    EventEditor { id: eventEditor; objectName: "event-editor"; host: a }
    TaskEditor { id: taskEditor; objectName: "task-editor"; host: a }
    CalendarSheet { id: calendarSheet; objectName: "calendar-sheet"; host: a }
    UnclearSheet { id: unclearSheet; objectName: "unclear-sheet"; host: a }

    Shortcut { enabled: a.visible && !a.covered; sequences: [StandardKey.New]; onActivated: a.section === "tasks" ? a.newTask(null) : a.newEvent(page.date, -1) }
    Shortcut { enabled: a.visible; sequences: [StandardKey.Refresh]; onActivated: App.sync() }
}
