import QtQuick
import QtQuick.Controls.Basic as C
import QtQuick.Layouts
import QtQuick.Templates as Tpl
import com.kysecurity.calendar
import "Util.js" as U

Flickable {
    id: s
    required property var host
    required property var calendar
    contentHeight: col.implicitHeight + 24
    clip: true
    boundsBehavior: Flickable.StopAtBounds
    C.ScrollBar.vertical: Bar {}
    ColumnLayout {
        id: col
        x: 12; y: 16
        width: s.width - 24
        spacing: 4
        RowLayout {
            spacing: 10
            Layout.leftMargin: 8
            Layout.bottomMargin: 12
            Image { source: "qrc:/appicon.svg"; sourceSize: Qt.size(64, 64); Layout.preferredWidth: 32; Layout.preferredHeight: 32 }
            ColumnLayout {
                spacing: 0
                Layout.fillWidth: true
                T { text: Brand.name; color: Theme.inkStrong; font.pixelSize: 18; font.weight: Font.Bold; Layout.fillWidth: true }
                T { objectName: "sidebar-server"; visible: !App.status.demo; text: U.host(App.status.origin); color: Theme.inkMuted; font.pixelSize: 12; wrapMode: Text.WrapAnywhere; Layout.fillWidth: true }
            }
        }
        Btn {
            objectName: "new-event"
            text: i18n("New event")
            glyph: "plus"
            kind: "primary"
            enabled: (App.status.calendars ?? []).some(c => c.writable && c.events)
            Layout.fillWidth: true
            Layout.bottomMargin: 8
            onClicked: s.host.newEvent(s.calendar.date, -1)
        }
        Repeater {
            model: s.host.sections
            Tpl.Button {
                id: b
                required property var modelData
                readonly property bool on: s.host.section === modelData.id
                objectName: "nav-" + modelData.id
                Layout.fillWidth: true
                implicitHeight: 44
                hoverEnabled: true
                focusPolicy: Qt.StrongFocus
                Accessible.name: modelData.label
                onClicked: s.host.section = modelData.id
                background: Rectangle { radius: 10; color: b.on ? Theme.accentSoft : b.hovered ? Theme.panelHover : "transparent"; border.width: b.visualFocus ? 2 : 0; border.color: Theme.accent }
                contentItem: RowLayout {
                    spacing: 12
                    Ic { name: b.modelData.glyph; color: b.on ? Theme.accent : Theme.ink; Layout.leftMargin: 12 }
                    T { text: b.modelData.label; color: b.on ? Theme.accent : Theme.inkStrong; font.weight: b.on ? Font.DemiBold : Font.Medium; Layout.fillWidth: true }
                    T { visible: b.modelData.count > 0; text: b.modelData.count; color: Theme.accent; font.weight: Font.Bold; Layout.rightMargin: 14 }
                }
            }
        }
        MiniMonth {
            Layout.fillWidth: true
            Layout.topMargin: 16
            date: s.calendar.date
            cell: s.host.touch ? 44 : 34
            onPicked: d => { s.host.section = "calendar"; s.calendar.goTo(d) }
        }
        T { text: i18n("Calendars"); color: Theme.inkMuted; font.pixelSize: 13; font.weight: Font.DemiBold; Layout.leftMargin: 12; Layout.topMargin: 16 }
        Repeater { model: App.status.calendars ?? []; CalendarRow { required property var modelData; entry: modelData } }
    }
}
