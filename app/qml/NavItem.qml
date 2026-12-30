import QtQuick
import QtQuick.Templates as Tpl
import com.kysecurity.calendar

Tpl.Button {
    id: b
    required property var item
    required property var host
    readonly property bool on: host.section === item.id
    objectName: "nav-" + item.id
    focusPolicy: Qt.StrongFocus
    hoverEnabled: true
    Accessible.name: item.count ? i18nc("section, how many need attention", "%1, %2 new", item.label, item.count) : item.label
    Accessible.role: Accessible.PageTab
    onClicked: host.section = item.id
    background: Rectangle { color: b.hovered ? Theme.panelHover : "transparent"; border.width: b.visualFocus ? 2 : 0; border.color: Theme.accent }
    contentItem: Item {
        Column {
            anchors.centerIn: parent
            spacing: 3
            Ic { name: b.item.glyph; size: 22; color: b.on ? Theme.accent : Theme.ink; anchors.horizontalCenter: parent.horizontalCenter }
            T { text: b.item.label; color: b.on ? Theme.accent : Theme.ink; font.pixelSize: 12; font.weight: b.on ? Font.DemiBold : Font.Medium; anchors.horizontalCenter: parent.horizontalCenter }
        }
        Rectangle {
            visible: b.item.count > 0
            anchors { horizontalCenter: parent.horizontalCenter; horizontalCenterOffset: 16; top: parent.top; topMargin: 6 }
            width: Math.max(18, n.implicitWidth + 10); height: 18; radius: 9
            color: Theme.accent
            T { id: n; anchors.centerIn: parent; text: b.item.count; color: Theme.buttonText; font.pixelSize: 11; font.weight: Font.Bold }
        }
    }
}
