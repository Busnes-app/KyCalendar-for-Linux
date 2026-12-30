import QtQuick
import QtQuick.Layouts
import QtQuick.Templates as Tpl
import com.kysecurity.calendar
import "Util.js" as U

Tpl.Button {
    id: b
    property var event: ({})
    // Which day this row stands under, so an event that runs over midnight reads right.
    property string sub: U.rowTime(event)
    objectName: "row-" + (event.title ?? "")
    implicitHeight: Math.max(56, words.implicitHeight + 16)
    hoverEnabled: true
    focusPolicy: Qt.StrongFocus
    Accessible.name: event.title + ", " + U.when(event)
    background: Rectangle { radius: 10; color: b.hovered || b.down ? Theme.panelHover : Theme.panel; border.width: b.visualFocus ? 2 : 1; border.color: b.visualFocus ? Theme.accent : Theme.line }
    contentItem: Item {
        Rectangle { x: 10; y: 10; width: 4; height: b.height - 20; radius: 2; color: b.event.color || Theme.accent }
        ColumnLayout {
            id: words
            x: 24
            width: b.width - 36
            anchors.verticalCenter: parent.verticalCenter
            spacing: 2
            T { text: b.event.title ?? ""; color: Theme.inkStrong; font.weight: Font.DemiBold; font.strikeout: !!b.event.cancelled || b.event.my_status === "DECLINED"; wrapMode: Text.Wrap; maximumLineCount: 2; elide: Text.ElideRight; Layout.fillWidth: true }
            T { text: b.sub + (b.event.location ? " · " + b.event.location : ""); font.pixelSize: 13; Layout.fillWidth: true }
            T { visible: b.event.my_status === "NEEDS-ACTION"; text: i18n("Not answered yet"); color: Theme.accent; font.pixelSize: 13; font.weight: Font.DemiBold; Layout.fillWidth: true }
            T { visible: !!b.event.pending; text: i18n("Not sent yet"); color: Theme.inkMuted; font.pixelSize: 13; Layout.fillWidth: true }
        }
    }
}
