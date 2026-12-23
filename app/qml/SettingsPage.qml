import QtQuick
import QtQuick.Controls.Basic as C
import QtQuick.Layouts
import QtQuick.Templates as Tpl
import com.kysecurity.calendar
import "Util.js" as U

Flickable {
    id: p
    objectName: "settings"
    required property var host
    readonly property var st: App.status
    contentHeight: col.implicitHeight + 32
    clip: true
    boundsBehavior: Flickable.StopAtBounds
    C.ScrollBar.vertical: Bar {}

    component Card: Rectangle {
        default property alias content: inner.data
        Layout.fillWidth: true
        implicitHeight: inner.implicitHeight + 24
        radius: 14
        color: Theme.panel
        border.width: 1
        border.color: Theme.line
        ColumnLayout { id: inner; x: 16; y: 12; width: parent.width - 32; spacing: 12 }
    }

    ColumnLayout {
        id: col
        x: 16; y: 0
        width: Math.min(p.width - 32, 720)
        spacing: 12
        Heading { text: i18n("Settings"); font.pixelSize: 22; font.weight: Font.Bold; Layout.preferredHeight: 60; verticalAlignment: Text.AlignVCenter }
        T { objectName: "settings-server"; visible: !p.st.demo; text: i18nc("user name, server address", "%1 on %2", p.st.username ?? "", U.host(p.st.origin)); color: Theme.inkMuted; wrapMode: Text.WrapAnywhere; Layout.fillWidth: true; Layout.topMargin: -12 }

        Heading { text: i18n("Calendars") }
        Card {
            Repeater {
                model: p.st.calendars ?? []
                RowLayout {
                    required property var modelData
                    spacing: 4
                    Layout.fillWidth: true
                    CalendarRow { entry: modelData }
                    IconBtn { objectName: "edit-" + modelData.name; glyph: "pencil"; label: i18n("Edit “%1”", modelData.name); onClicked: p.host.editCalendar(modelData) }
                }
            }
            Btn { objectName: "add-calendar"; text: i18n("Add a calendar"); glyph: "plus"; Layout.fillWidth: true; onClicked: kinds.open() }
        }

        Heading { text: i18n("Reminders"); Layout.topMargin: 12 }
        Card {
            Pick {
                objectName: "lead"
                label: i18n("Remind me of events")
                value: App.setting("reminders/lead", 10)
                options: [{ value: -1, label: i18n("Never") }, { value: 0, label: i18n("When they start") }, { value: 5, label: i18n("5 minutes before") }, { value: 10, label: i18n("10 minutes before") },
                          { value: 30, label: i18n("30 minutes before") }, { value: 60, label: i18n("One hour before") }, { value: 1440, label: i18n("One day before") }]
                onPicked: v => App.setSetting("reminders/lead", v)
            }
            T { text: i18n("All-day events are announced at %1. Tasks bring their own reminders.", U.time(new Date(2026, 0, 1, 9))); color: Theme.inkMuted; font.pixelSize: 13; wrapMode: Text.Wrap; Layout.fillWidth: true }
            Toggle { objectName: "background"; visible: !p.st.demo; text: i18n("Also while the window is closed"); note: i18n("Starts with this device and keeps running without a window."); enabled: !Background.busy; checked: Background.enabled; onToggled: { const on = checked; checked = Qt.binding(() => Background.enabled); Background.request(on) } }
            Notice { visible: Background.error; kind: "warning"; text: Background.error }
            Btn { visible: Background.enabled; text: i18n("Quit %1", Brand.name); Layout.fillWidth: true; onClicked: Background.quit() }
        }

        Heading { text: i18n("Look"); Layout.topMargin: 12 }
        Card {
            Segments { objectName: "mode"; Layout.fillWidth: true; value: Theme.mode; options: [{ value: "system", label: i18n("System") }, { value: "light", label: i18n("Light") }, { value: "dark", label: i18n("Dark") }]; onPicked: v => Theme.mode = v }
            Pick { objectName: "pair"; label: i18n("Colours"); value: Theme.pair; options: Theme.pairs.map(x => ({ value: x.id, label: x.name })); onPicked: v => Theme.pair = v }
        }

        Heading { text: i18n("Account"); Layout.topMargin: 12 }
        Card {
            T { visible: !!p.st.demo; text: i18n("You are looking at the demo. There is no account."); wrapMode: Text.Wrap; Layout.fillWidth: true }
            ColumnLayout {
                visible: !p.st.demo
                spacing: 2
                Layout.fillWidth: true
                T { text: p.st.username ?? ""; color: Theme.inkStrong; font.weight: Font.DemiBold; Layout.fillWidth: true }
                T { text: p.st.origin ?? ""; wrapMode: Text.WrapAnywhere; Layout.fillWidth: true }
                T { text: p.st.last_sync ? i18n("Last updated %1", U.due(p.st.last_sync)) : i18n("Not updated yet"); color: Theme.inkMuted; font.pixelSize: 13; Layout.fillWidth: true }
            }
            T { visible: !!p.st.memory_only; text: i18n("Nothing is kept on this device, because it has no working keyring."); wrapMode: Text.Wrap; Layout.fillWidth: true }
            T { visible: (p.st.sealed ?? 0) > 0; text: i18np("One end-to-end encrypted calendar is not shown.", "%1 end-to-end encrypted calendars are not shown.", p.st.sealed ?? 0); wrapMode: Text.Wrap; Layout.fillWidth: true }
            T { visible: (p.st.unread ?? 0) > 0; text: i18np("One entry from the server could not be read and is not shown.", "%1 entries from the server could not be read and are not shown.", p.st.unread ?? 0); wrapMode: Text.Wrap; Layout.fillWidth: true }
            Btn { objectName: "sync-now"; visible: !p.st.demo && !p.st.expired; text: App.syncing ? i18n("Updating…") : i18n("Update now"); glyph: "refresh-cw"; enabled: !App.syncing; Layout.fillWidth: true; onClicked: App.sync() }
            Btn { objectName: "sign-out"; text: p.st.demo ? i18n("Exit demo") : i18n("Sign out"); glyph: "log-out"; Layout.fillWidth: true; onClicked: p.st.demo ? App.signOut() : out.open() }
        }

        T { text: i18nc("app name, version", "%1 %2", Brand.name, Brand.version); color: Theme.inkMuted; font.pixelSize: 13; horizontalAlignment: Text.AlignHCenter; Layout.fillWidth: true; Layout.topMargin: 20 }
        Legal {}
    }
    Menu {
        id: kinds
        title: i18n("Add a calendar")
        options: [{ value: "events", label: i18n("New calendar") }, { value: "tasks", label: i18n("New task list") }].concat(p.st.demo ? [] : [{ value: "link", label: i18n("From a link (holidays, another service)") }])
        onPicked: v => p.host.addCalendar(v)
    }
    Confirm {
        id: out
        title: i18n("Sign out?")
        text: p.st.pending ? i18np("One change has not been sent yet and would be lost.", "%1 changes have not been sent yet and would be lost.", p.st.pending) : i18n("The copy on this device is deleted. Your calendars stay on the server.")
        action: i18n("Sign out")
        onAccepted: App.signOut()
    }
}
