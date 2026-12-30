import QtQuick
import QtQuick.Templates as Tpl
import com.kysecurity.calendar
import "Util.js" as U

// One event in a grid. block: a timed one, which has room for its time and place.
Tpl.Button {
    id: b
    property var event: ({})
    property bool block: false
    readonly property color tone: event.color || Theme.accent
    readonly property color words: Theme.blockText(tone, Theme.dark)
    readonly property bool faint: event.cancelled || event.my_status === "DECLINED"
    objectName: "event-" + (event.title ?? "")
    hoverEnabled: true
    focusPolicy: Qt.TabFocus
    clip: true
    Accessible.name: event.title + ", " + U.when(event)
    background: Rectangle {
        radius: 6
        color: Theme.block(b.tone, Theme.dark)
        opacity: b.faint ? 0.55 : 1
        border.width: b.visualFocus || b.hovered || b.event.my_status === "NEEDS-ACTION" ? (b.visualFocus ? 2 : 1) : 0
        border.color: b.visualFocus ? Theme.inkStrong : b.tone
        Rectangle { width: 3; height: parent.height - 6; x: 2; y: 3; radius: 1.5; color: b.tone; visible: b.width > 30 }
    }
    FontMetrics { id: metrics; font: title.font }
    contentItem: Item {
        readonly property int pad: b.width > 90 ? 9 : 6
        T {
            id: title
            x: parent.pad
            y: b.block ? 3 : 0
            width: b.width - x - 2
            height: b.block ? Math.min(implicitHeight, b.height - 4) : b.height
            text: b.event.title ?? ""
            color: b.words
            font.pixelSize: b.width < 90 ? 11 : 13
            font.weight: Font.DemiBold
            font.strikeout: !!b.faint
            // Lines break between words only. A word too long for the column ends in "…" instead.
            readonly property real longest: Math.max(0, ...text.split(/\s+/).map(w => metrics.advanceWidth(w)))
            wrapMode: (b.block || b.height > 40) && longest < width ? Text.WordWrap : Text.NoWrap
            maximumLineCount: Math.max(1, Math.floor((b.height - 4) / (b.width < 90 ? 14 : 17)))
            elide: Text.ElideRight
        }
        T {
            visible: b.block && b.width >= 90 && title.y + title.height + 17 < b.height
            x: parent.pad
            y: title.y + title.height
            width: b.width - x - 4
            text: b.event.start && !b.event.all_day ? U.rowTime(b.event) + (b.event.location ? " · " + b.event.location : "") : ""
            color: b.words
            font.pixelSize: 12
        }
    }
}
