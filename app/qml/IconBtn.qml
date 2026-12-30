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
    // Its own tooltip: the stock one guesses the format, and a label can be a calendar's name from the server.
    C.ToolTip {
        id: tip
        objectName: "tip"
        text: b.label
        visible: b.hovered && !b.down
        delay: 700
        contentItem: Text {
            text: tip.text
            font: tip.font
            wrapMode: Text.Wrap
            color: tip.palette.toolTipText
            textFormat: Text.PlainText
        }
    }
    background: Rectangle {
        radius: 10
        color: b.down || b.hovered ? Theme.panelHover : "transparent"
        border.width: b.visualFocus ? 2 : 0
        border.color: Theme.accent
    }
    contentItem: Item { Ic { anchors.centerIn: parent; name: b.glyph; size: 22; color: b.enabled ? b.tint : Theme.line } }
}
