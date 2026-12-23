import QtQuick
import QtQuick.Layouts
import QtQuick.Templates as Tpl
import com.kysecurity.calendar
import "Util.js" as U

// A small month to pick a day from.
ColumnLayout {
    id: m
    property date date: new Date()
    property date shown: new Date(date.getFullYear(), date.getMonth(), 1)
    property int cell: 34
    signal picked(var day)
    spacing: 2
    onDateChanged: shown = new Date(date.getFullYear(), date.getMonth(), 1)
    readonly property date first: U.firstOfWeek(shown, U.weekStart())
    RowLayout {
        spacing: 0
        Layout.fillWidth: true
        T { text: U.monthName(m.shown); color: Theme.inkStrong; font.weight: Font.DemiBold; Layout.fillWidth: true; Layout.leftMargin: 8 }
        IconBtn { objectName: "mini-previous"; glyph: "chevron-left"; label: i18n("Previous month"); onClicked: m.shown = new Date(m.shown.getFullYear(), m.shown.getMonth() - 1, 1) }
        IconBtn { objectName: "mini-next"; glyph: "chevron-right"; label: i18n("Next month"); onClicked: m.shown = new Date(m.shown.getFullYear(), m.shown.getMonth() + 1, 1) }
    }
    Row {
        Layout.fillWidth: true
        Repeater { model: U.weekdays(); T { required property var modelData; width: m.width / 7; text: modelData.label; color: Theme.inkMuted; font.pixelSize: 12; horizontalAlignment: Text.AlignHCenter } }
    }
    Grid {
        columns: 7
        Layout.fillWidth: true
        Repeater {
            model: 42
            Tpl.Button {
                id: d
                required property int index
                readonly property date day: U.add(m.first, index)
                readonly property bool other: day.getMonth() !== m.shown.getMonth()
                readonly property bool on: U.sameDay(day, m.date)
                readonly property bool today: U.sameDay(day, new Date())
                objectName: "mini-" + U.ds(day)
                width: m.width / 7
                height: m.cell
                hoverEnabled: true
                focusPolicy: Qt.TabFocus
                Accessible.name: U.longDay(day)
                onClicked: m.picked(day)
                background: Item {
                    Rectangle {
                        anchors.centerIn: parent
                        width: Math.min(parent.width, parent.height) - 2; height: width; radius: width / 2
                        color: d.on ? Theme.accent : d.hovered ? Theme.panelHover : "transparent"
                        border.width: d.today && !d.on || d.visualFocus ? 1.5 : 0
                        border.color: d.on ? Theme.inkStrong : Theme.accent
                    }
                }
                contentItem: T { text: d.day.getDate(); font.pixelSize: 13; font.weight: d.today ? Font.Bold : Font.Medium; color: d.on ? Theme.buttonText : d.other ? Theme.inkMuted : Theme.inkStrong; horizontalAlignment: Text.AlignHCenter }
            }
        }
    }
}
