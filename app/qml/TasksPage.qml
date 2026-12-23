import QtQuick
import QtQuick.Controls.Basic as C
import QtQuick.Layouts
import QtQuick.Templates as Tpl
import com.kysecurity.calendar
import "Util.js" as U

Item {
    id: p
    required property var host
    property var open: []
    property var done: []
    property bool showDone: false
    property bool loaded: false
    readonly property bool canAdd: (App.status.calendars ?? []).some(c => c.writable && c.tasks)
    readonly property bool hasList: (App.status.calendars ?? []).some(c => c.tasks)
    Component.onCompleted: load()
    Connections { target: App; function onRevisionChanged() { p.load() } }
    function load() { App.call("tasks", {}, (ok, err) => { if (ok) { const y = list.contentY; open = ok.open; done = ok.done; loaded = true; list.forceLayout(); list.contentY = y; list.returnToBounds() } }) }
    function tick(t) {
        const now = t.status === "COMPLETED" ? "NEEDS-ACTION" : "COMPLETED"
        App.call("task.save", { calendar: t.calendar_id, uid: t.uid, base: t, fields: { status: now } }, (ok, err) => { if (err) host.say(err.message) })
    }

    component Row: Tpl.Button {
        id: r
        required property var modelData
        readonly property bool details: !!modelData.pending || !!modelData.stale || !!modelData.rrule || (modelData.subtasks ?? 0) > 0 || !finished && (!!modelData.due || modelData.priority > 0 && modelData.priority < 5)
        readonly property bool finished: modelData.status === "COMPLETED"
        objectName: "task-" + modelData.title
        width: ListView.view ? ListView.view.width - 24 : 100
        implicitHeight: Math.max(56, words.implicitHeight + 16)
        leftPadding: 0
        hoverEnabled: true
        focusPolicy: Qt.StrongFocus
        Accessible.name: modelData.title + (modelData.due ? ", " + i18n("due %1", U.due(modelData.due)) : "")
        onClicked: p.host.editTask(modelData)
        background: Rectangle { x: (r.modelData.depth ?? 0) * 24; width: r.width - x; radius: 10; color: r.hovered ? Theme.panelHover : Theme.panel; border.width: r.visualFocus ? 2 : 1; border.color: r.visualFocus ? Theme.accent : Theme.line }
        contentItem: Item {
            Tpl.Button {
                id: box
                objectName: "tick-" + r.modelData.title
                x: (r.modelData.depth ?? 0) * 24 + 4
                anchors.verticalCenter: parent.verticalCenter
                width: 44; height: 44
                enabled: r.modelData.editable
                focusPolicy: Qt.StrongFocus
                Accessible.name: r.finished ? i18n("Mark “%1” as not done", r.modelData.title) : i18n("Mark “%1” as done", r.modelData.title)
                onClicked: p.tick(r.modelData)
                background: Rectangle {
                    anchors.centerIn: parent
                    width: 24; height: 24; radius: 12
                    color: r.finished ? Theme.accent : "transparent"
                    border.width: box.visualFocus ? 3 : 2
                    border.color: r.finished ? Theme.accent : r.modelData.color || Theme.lineStrong
                }
                contentItem: Item { Ic { visible: r.finished; anchors.centerIn: parent; name: "check"; size: 16; color: Theme.buttonText } }
            }
            ColumnLayout {
                id: words
                x: box.x + 48
                width: r.width - x - 12
                anchors.verticalCenter: parent.verticalCenter
                spacing: 2
                T { text: r.modelData.title; color: r.finished ? Theme.inkMuted : Theme.inkStrong; font.weight: Font.DemiBold; font.strikeout: r.finished; wrapMode: Text.Wrap; maximumLineCount: 3; elide: Text.ElideRight; Layout.fillWidth: true }
                Flow {
                    spacing: 10
                    Layout.fillWidth: true
                    visible: r.details
                    T { visible: !!r.modelData.due && !r.finished; text: r.modelData.overdue ? i18n("Overdue: %1", U.due(r.modelData.due)) : U.due(r.modelData.due); font.pixelSize: 13; color: r.modelData.overdue ? Theme.danger : Theme.ink }
                    T { visible: r.modelData.priority > 0 && r.modelData.priority < 5 && !r.finished; text: i18n("High priority"); font.pixelSize: 13; color: Theme.warning }
                    T { visible: (r.modelData.subtasks ?? 0) > 0; text: i18n("%1 of %2 done", r.modelData.subtasks_done ?? 0, r.modelData.subtasks ?? 0); font.pixelSize: 13 }
                    T { visible: !!r.modelData.rrule; text: i18n("Repeats"); font.pixelSize: 13 }
                    T { visible: !!r.modelData.pending; text: i18n("Not sent yet"); font.pixelSize: 13; color: Theme.inkMuted }
                    T { visible: !!r.modelData.stale; text: i18n("May be out of date"); font.pixelSize: 13; color: Theme.inkMuted }
                }
            }
        }
    }

    ColumnLayout {
        anchors.fill: parent
        spacing: 0
        RowLayout {
            Layout.fillWidth: true
            Layout.preferredHeight: 60
            Layout.leftMargin: 16
            Layout.rightMargin: 16
            Heading { text: i18n("Tasks"); font.pixelSize: 22; font.weight: Font.Bold; wrapMode: Text.NoWrap }
            Btn { objectName: "new-task"; visible: p.canAdd; text: i18n("New task"); glyph: "plus"; kind: "primary"; onClicked: p.host.newTask(null) }
        }
        ListView {
            id: list
            objectName: "task-list"
            Layout.fillWidth: true
            Layout.fillHeight: true
            Layout.maximumWidth: 900
            clip: true
            boundsBehavior: Flickable.StopAtBounds
            leftMargin: 12; rightMargin: 12; topMargin: 4; bottomMargin: 24
            spacing: 8
            model: p.showDone ? p.open.concat(p.done) : p.open
            C.ScrollBar.vertical: Bar {}
            delegate: Row {}
            header: T {
                visible: p.loaded && !p.open.length
                width: list.width - 24
                height: visible ? implicitHeight + 16 : 0
                wrapMode: Text.Wrap
                text: !p.hasList ? i18n("You have no task list yet. Make one in Settings, under Calendars.") : p.done.length ? i18n("Everything is done.") : i18n("No tasks yet.")
            }
            footer: Item {
                width: list.width - 24
                height: p.done.length ? 60 : 0
                Btn { objectName: "show-done"; visible: p.done.length > 0; y: 12; kind: "quiet"; text: p.showDone ? i18n("Hide done tasks") : i18np("Show one done task", "Show %1 done tasks", p.done.length); onClicked: p.showDone = !p.showDone }
            }
        }
    }
}
