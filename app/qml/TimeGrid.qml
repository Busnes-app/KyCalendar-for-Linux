import QtQuick
import QtQuick.Controls.Basic as C
import QtQuick.Layouts
import QtQuick.Templates as Tpl
import com.kysecurity.calendar
import "Util.js" as U

// Days side by side over the hours. The page picks how many, so that a title can be read. Half an
// hour is 44 px high on a phone and events that overlap are at least that wide, so every block and
// gap can be tapped; what does not fit side by side is behind "+2 more".
Item {
    id: g
    required property var page
    readonly property var days: page.days
    readonly property bool roomy: page.host.wide
    readonly property bool dense: roomy && !page.host.touch
    readonly property int gutter: roomy ? 64 : 44
    readonly property int hourHeight: dense ? 56 : 88
    readonly property real column: days.length ? (width - gutter - (roomy ? 12 : 0)) / days.length : width
    readonly property int room: Math.max(1, Math.floor((column - 4) / 46))
    function moreText(hidden, all) { return hidden === all ? i18np("%1 event", "%1 events", hidden) : i18nc("events not shown here", "+%1 more", hidden) }
    readonly property int longest: days.reduce((n, d) => Math.max(n, d.all_day.length), 0)
    readonly property int rowHeight: dense ? 26 : 44
    readonly property int maxRows: page.host.rail ? 1 : roomy ? 4 : 2
    readonly property int allRows: Math.min(longest, maxRows)
    property date now: new Date()
    Timer { interval: 30000; running: g.visible; repeat: true; onTriggered: g.now = new Date() }

    ColumnLayout {
        anchors.fill: parent
        spacing: 0
        Row {
            visible: g.days.length > 1
            leftPadding: g.gutter
            Repeater {
                model: g.days
                Tpl.Button {
                    id: h
                    required property var modelData
                    readonly property date day: U.day(modelData.date)
                    readonly property bool today: modelData.date === g.page.today
                    objectName: "day-" + modelData.date
                    width: g.column
                    height: g.page.host.rail ? 44 : 54
                    focusPolicy: Qt.TabFocus
                    hoverEnabled: true
                    Accessible.name: U.longDay(day)
                    onClicked: g.page.openDay(day)
                    background: Rectangle { radius: 8; color: h.hovered ? Theme.panelHover : "transparent"; border.width: h.visualFocus ? 2 : 0; border.color: Theme.accent }
                    contentItem: Column {
                        topPadding: g.page.host.rail ? 0 : 3
                        spacing: g.page.host.rail ? 0 : 2
                        T { width: h.width; horizontalAlignment: Text.AlignHCenter; text: U.fmt(h.day, "ddd"); font.pixelSize: 12; color: h.today ? Theme.accent : Theme.inkMuted; font.weight: Font.Medium }
                        Rectangle {
                            anchors.horizontalCenter: parent.horizontalCenter
                            width: 28; height: 28; radius: 14
                            color: h.today ? Theme.accent : "transparent"
                            T { anchors.centerIn: parent; text: h.day.getDate(); font.pixelSize: 16; font.weight: Font.DemiBold; color: h.today ? Theme.buttonText : Theme.inkStrong }
                        }
                    }
                }
            }
        }
        Item {
            Layout.fillWidth: true
            implicitHeight: g.allRows ? g.allRows * g.rowHeight + 6 : 0
            visible: g.allRows > 0
            T { width: g.gutter - 6; height: 24; horizontalAlignment: Text.AlignRight; text: i18nc("short label for the all-day row", "All day"); font.pixelSize: 11; color: Theme.inkMuted; wrapMode: Text.Wrap }
            Repeater {
                model: g.days
                Item {
                    id: slot
                    required property var modelData
                    required property int index
                    x: g.gutter + index * g.column
                    width: g.column
                    height: parent.height
                    readonly property bool over: modelData.all_day.length > g.maxRows
                    Repeater {
                        model: slot.modelData.all_day.slice(0, slot.over ? g.maxRows - 1 : g.maxRows)
                        Chip { required property var modelData; required property int index; event: modelData; y: index * g.rowHeight + 1; x: 1; width: slot.width - 3; height: g.rowHeight - 2; onClicked: g.page.host.showEvent(event) }
                    }
                    Btn {
                        visible: slot.over
                        kind: "quiet"
                        y: (g.maxRows - 1) * g.rowHeight
                        width: slot.width; height: g.rowHeight
                        objectName: "more-all-" + slot.modelData.date
                        Accessible.name: words.text
                        contentItem: T { id: words; text: g.moreText(slot.modelData.all_day.length - g.maxRows + 1, slot.modelData.all_day.length); color: Theme.accent; font.pixelSize: 13; horizontalAlignment: Text.AlignHCenter }
                        onClicked: more.show(slot.modelData)
                    }
                }
            }
        }
        Rectangle { Layout.fillWidth: true; implicitHeight: 1; color: Theme.line }
        Flickable {
            id: flick
            objectName: "time-flick"
            Layout.fillWidth: true
            Layout.fillHeight: true
            contentHeight: 24 * g.hourHeight + (g.roomy ? 24 : 80)
            clip: true
            boundsBehavior: Flickable.StopAtBounds
            C.ScrollBar.vertical: Bar {}
            property bool placed: false
            function place() {
                if (placed || height <= 0) return
                placed = true
                contentY = Math.min(contentHeight - height, Math.max(0, (Math.max(8, Math.min(g.now.getHours(), 17)) - 1) * g.hourHeight))
            }
            onHeightChanged: place()
            Repeater {
                model: 24
                Item {
                    required property int index
                    y: index * g.hourHeight
                    width: flick.width
                    Rectangle { x: g.gutter - 6; width: parent.width - x; height: 1; color: Theme.line; visible: parent.index > 0 }
                    T { visible: parent.index > 0; width: g.gutter - 10; y: -8; horizontalAlignment: Text.AlignRight; text: U.hour(parent.index); font.pixelSize: 11; color: Theme.inkMuted }
                }
            }
            Repeater {
                model: g.days
                Item {
                    id: col
                    required property var modelData
                    required property int index
                    readonly property date day: U.day(modelData.date)
                    x: g.gutter + index * g.column
                    width: g.column
                    height: 24 * g.hourHeight
                    Rectangle { width: 1; height: parent.height; color: Theme.line; visible: g.days.length > 1 }
                    MouseArea {
                        objectName: "slots-" + col.modelData.date
                        anchors.fill: parent
                        Accessible.ignored: true // the New event button does the same
                        onClicked: m => g.page.host.newEvent(col.day, Math.floor(m.y / g.hourHeight * 2) * 30)
                    }
                    Repeater {
                        model: U.pack(col.modelData.timed, g.room)
                        Loader {
                            id: place
                            required property var modelData
                            x: 2 + modelData.lane * (col.width - 4) / modelData.lanes
                            y: modelData.start_min / 60 * g.hourHeight + 1
                            width: (col.width - 4) / modelData.lanes - 1
                            height: Math.max(g.hourHeight / 2, (modelData.end_min - modelData.start_min) / 60 * g.hourHeight) - 2
                            sourceComponent: modelData.more ? rest : one
                            Component { id: one; Chip { event: place.modelData.event; block: true; onClicked: g.page.host.showEvent(event) } }
                            Component {
                                id: rest
                                Btn {
                                    objectName: "more-" + col.modelData.date
                                    Accessible.name: count.text
                                    contentItem: T { id: count; text: g.moreText(place.modelData.more.length, place.modelData.lanes > 1 ? 0 : place.modelData.more.length); color: Theme.accent; font.pixelSize: 12; font.weight: Font.DemiBold; topPadding: 8; leftPadding: 5; rightPadding: 5; verticalAlignment: Text.AlignTop; wrapMode: Text.WordWrap; horizontalAlignment: Text.AlignHCenter }
                                    onClicked: more.show(col.modelData)
                                }
                            }
                        }
                    }
                    Item {
                        visible: col.modelData.date === g.page.today
                        y: (g.now.getHours() + g.now.getMinutes() / 60) * g.hourHeight
                        width: parent.width
                        Rectangle { width: parent.width; height: 2; y: -1; color: Theme.danger }
                        Rectangle { width: 10; height: 10; radius: 5; x: -5; y: -5; color: Theme.danger }
                    }
                }
            }
        }
    }
    DayList { id: more; host: g.page.host }
}
