import QtQuick
import QtQuick.Templates as Tpl
import com.kysecurity.calendar

// A button with words. kind: primary, plain, quiet or danger.
Tpl.Button {
    id: b
    property string kind: "plain"
    property string glyph
    implicitHeight: Math.max(44, words.implicitHeight + 16)
    implicitWidth: Math.max(44, words.natural + (glyph ? 28 : 0) + 2 * (kind === "quiet" ? 12 : 18))
    focusPolicy: Qt.StrongFocus
    hoverEnabled: true
    Accessible.name: text
    readonly property color fg: !enabled ? Theme.inkMuted : kind === "primary" ? Theme.buttonText : kind === "danger" ? Theme.danger : kind === "quiet" ? Theme.accent : Theme.inkStrong
    background: Rectangle {
        radius: 10
        color: !b.enabled && b.kind !== "quiet" ? Theme.panelHover
             : b.kind === "primary" ? (b.down ? Qt.darker(Theme.accent, 1.15) : b.hovered ? Qt.lighter(Theme.accent, 1.08) : Theme.accent)
             : b.down || b.hovered ? Theme.panelHover : b.kind === "quiet" ? "transparent" : Theme.panel
        border.width: b.visualFocus ? 2 : b.kind === "primary" || b.kind === "quiet" ? 0 : 1
        border.color: b.visualFocus ? (b.kind === "primary" ? Theme.inkStrong : Theme.accent) : Theme.line
    }
    TextMetrics { id: metrics; text: b.text; font: words.font }
    contentItem: Item {
        Row {
            id: row
            anchors.centerIn: parent
            spacing: 8
            Ic { visible: b.glyph; name: b.glyph; color: b.fg; anchors.verticalCenter: parent.verticalCenter }
            T {
                id: words
                text: b.text
                color: b.fg
                font.weight: Font.DemiBold
                // A long label wraps in a narrow button instead of being cut.
                readonly property real natural: Math.ceil(metrics.advanceWidth) + 2
                width: Math.min(natural, Math.max(40, b.width - 16 - (b.glyph ? 28 : 0)))
                wrapMode: natural > width ? Text.Wrap : Text.NoWrap
                horizontalAlignment: Text.AlignHCenter
                anchors.verticalCenter: parent.verticalCenter
            }
        }
    }
}
