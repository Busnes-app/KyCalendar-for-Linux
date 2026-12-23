import QtQuick
import QtQuick.Controls.Basic as C
import QtQuick.Templates as Tpl
import com.kysecurity.calendar

// A button with a picture only. label is its name for screen readers and its tooltip.
Tpl.Button {
    id: b
    property string glyph
    required property string label
    property color tint: Theme.ink
    implicitWidth: 44
    implicitHeight: 44
    focusPolicy: Qt.StrongFocus
    hoverEnabled: true
    Accessible.name: label
    C.ToolTip.text: label
    C.ToolTip.visible: hovered && !down
    C.ToolTip.delay: 700
    background: Rectangle {
        radius: 10
        color: b.down || b.hovered ? Theme.panelHover : "transparent"
        border.width: b.visualFocus ? 2 : 0
        border.color: Theme.accent
    }
    contentItem: Item { Ic { anchors.centerIn: parent; name: b.glyph; size: 22; color: b.enabled ? b.tint : Theme.line } }
}
