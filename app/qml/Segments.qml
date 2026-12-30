import QtQuick
import QtQuick.Layouts
import QtQuick.Templates as Tpl
import com.kysecurity.calendar

// A few choices side by side. options: [{value, label}].
Rectangle {
    id: s
    property var options: []
    property var value
    signal picked(var value)
    implicitHeight: 48
    implicitWidth: row.implicitWidth + 4
    radius: 10
    color: Theme.panelHover
    border.width: 1
    border.color: Theme.line
    RowLayout {
        id: row
        anchors { fill: parent; margins: 2 }
        spacing: 0
        Repeater {
            model: s.options
            Tpl.Button {
                id: b
                required property var modelData
                readonly property bool on: modelData.value === s.value
                objectName: "segment-" + modelData.value
                Layout.fillWidth: true
                Layout.fillHeight: true
                Layout.preferredWidth: 1
                implicitWidth: label.implicitWidth + 24
                Layout.minimumWidth: Math.max(44, label.implicitWidth + 12)
                focusPolicy: Qt.StrongFocus
                Accessible.name: modelData.label
                Accessible.role: Accessible.RadioButton
                Accessible.checked: on
                onClicked: s.picked(modelData.value)
                background: Rectangle {
                    radius: 8
                    color: b.on ? Theme.panel : "transparent"
                    border.width: b.visualFocus ? 2 : b.on ? 1 : 0
                    border.color: b.visualFocus ? Theme.accent : Theme.lineStrong
                }
                contentItem: T {
                    id: label
                    text: b.modelData.label
                    color: b.on ? Theme.inkStrong : Theme.ink
                    font.weight: b.on ? Font.DemiBold : Font.Medium
                    horizontalAlignment: Text.AlignHCenter
                }
            }
        }
    }
}
