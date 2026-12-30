import QtQuick
import QtQuick.Controls.Basic as C
import QtQuick.Layouts
import QtQuick.Templates as Tpl
import com.kysecurity.calendar
import "Util.js" as U

// Six weeks. With room each day lists its events; on a phone it shows dots and the chosen day's
// events stand below, or beside when the phone lies on its side.
GridLayout {
    id: m
    required property var page
    readonly property bool roomy: page.host.wide
    readonly property bool side: page.host.rail
    readonly property string chosen: U.ds(page.date)
    readonly property var chosenDay: page.days.find(d => d.date === chosen) ?? { all_day: [], timed: [] }
    flow: side ? GridLayout.LeftToRight : GridLayout.TopToBottom
    rowSpacing: 0
    columnSpacing: 0

    ColumnLayout {
        Layout.fillWidth: true
        Layout.fillHeight: m.roomy || m.side
        Layout.preferredWidth: m.side ? m.width * 0.55 : -1
        Layout.leftMargin: m.roomy ? 16 : 4
        Layout.rightMargin: m.roomy ? 16 : 4
        spacing: 0
        Row {
            id: names
            Layout.fillWidth: true
            Repeater { model: U.weekdays(); T { required property var modelData; width: names.width / 7; height: m.side ? 20 : 26; text: m.roomy ? modelData.full : modelData.label; color: Theme.inkMuted; font.pixelSize: 12; font.weight: Font.Medium; horizontalAlignment: Text.AlignHCenter } }
        }
        Flickable {
            id: cells
            // A phone on its side has too little height for six rows a finger can hit: they scroll.
            contentWidth: width
            contentHeight: m.roomy ? height : Math.max(height, 6 * 44)
            interactive: contentHeight > height
            boundsBehavior: Flickable.StopAtBounds
            clip: interactive
            objectName: "month-cells"
            Layout.fillWidth: true
            Layout.fillHeight: m.roomy || m.side
            Layout.bottomMargin: m.roomy ? 16 : 0
            implicitHeight: 6 * 48
            Repeater {
                model: m.page.days
                Tpl.Button {
                    id: d
                    required property var modelData
                    required property int index
                    readonly property date day: U.day(modelData.date)
                    readonly property bool today: modelData.date === m.page.today
                    readonly property bool other: day.getMonth() !== m.page.date.getMonth()
                    readonly property bool on: modelData.date === m.chosen
                    readonly property var all: modelData.all_day.concat(modelData.timed)
                    readonly property int room: Math.max(0, Math.floor((height - 34) / 24))
                    readonly property int listed: all.length > room ? Math.max(0, room - 1) : all.length
                    objectName: "cell-" + modelData.date
                    x: (index % 7) * cells.width / 7
                    y: Math.floor(index / 7) * cells.contentHeight / 6
                    width: cells.width / 7
                    height: cells.contentHeight / 6
                    focusPolicy: Qt.TabFocus
                    hoverEnabled: true
                    Accessible.name: i18ncp("day, count", "%2, one event", "%2, %1 events", all.length, U.longDay(day))
                    onClicked: m.roomy ? m.page.openDay(day) : m.page.goTo(day)
                    background: Rectangle {
                        color: m.roomy ? (d.hovered ? Theme.panelHover : d.other ? Theme.bg : Theme.panel) : d.hovered ? Theme.panelHover : "transparent"
                        radius: m.roomy ? 0 : 10
                        border.width: d.visualFocus ? 2 : m.roomy ? 0.5 : 0
                        border.color: d.visualFocus ? Theme.accent : Theme.line
                    }
                    contentItem: Item {
                        Rectangle {
                            id: number
                            x: m.roomy ? 5 : (d.width - width) / 2
                            y: m.roomy ? 4 : Math.max(1, (d.height - 42) / 2)
                            width: 28; height: 28; radius: 14
                            color: d.today ? Theme.accent : !m.roomy && d.on ? Theme.accentSoft : "transparent"
                            border.width: !m.roomy && d.on ? 1.5 : 0
                            border.color: d.today ? Theme.inkStrong : Theme.accent
                            T { anchors.centerIn: parent; text: d.day.getDate(); font.pixelSize: 15; font.weight: d.today || d.on ? Font.Bold : Font.Medium; color: d.today ? Theme.buttonText : d.other ? Theme.inkMuted : Theme.inkStrong }
                        }
                        Row {
                            visible: !m.roomy
                            anchors.horizontalCenter: parent.horizontalCenter
                            y: number.y + 31
                            spacing: 3
                            Repeater { model: m.roomy ? [] : d.all.slice(0, 3); Rectangle { required property var modelData; width: 6; height: 6; radius: 3; color: modelData.color || Theme.accent } }
                        }
                        Repeater {
                            model: m.roomy ? d.all.slice(0, d.listed) : []
                            Chip { required property var modelData; required property int index; event: modelData; x: 3; y: 34 + index * 24; width: d.width - 7; height: 22; enabled: !m.page.host.touch; onClicked: m.page.host.showEvent(modelData) }
                        }
                        T {
                            visible: m.roomy && d.all.length > d.listed
                            x: 9; y: 34 + d.listed * 24; height: 20
                            text: i18np("One more", "%1 more", d.all.length - d.listed)
                            color: Theme.accent; font.pixelSize: 12; font.weight: Font.DemiBold
                        }
                    }
                }
            }
        }
    }
    Rectangle { visible: !m.roomy; Layout.fillWidth: !m.side; Layout.fillHeight: m.side; implicitWidth: 1; implicitHeight: 1; color: Theme.line; Layout.topMargin: m.side ? 0 : 6 }
    ListView {
        id: list
        objectName: "month-day"
        visible: !m.roomy
        Layout.fillWidth: true
        Layout.fillHeight: true
        Layout.preferredWidth: m.side ? m.width * 0.45 : -1
        clip: true
        boundsBehavior: Flickable.StopAtBounds
        leftMargin: 12; rightMargin: 12; topMargin: 8; bottomMargin: 84
        spacing: 8
        model: m.roomy ? [] : m.chosenDay.all_day.concat(m.chosenDay.timed)
        C.ScrollBar.vertical: Bar {}
        header: Column {
            width: list.width - 24
            bottomPadding: 8
            Heading { width: parent.width; text: U.longDay(m.page.date); font.pixelSize: 16 }
            T { visible: list.count === 0; text: i18n("Nothing planned."); color: Theme.inkMuted; topPadding: 6 }
        }
        delegate: EventRow { required property var modelData; event: modelData; width: list.width - 24; onClicked: m.page.host.showEvent(modelData) }
    }
}
