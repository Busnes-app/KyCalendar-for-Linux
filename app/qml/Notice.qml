import QtQuick
import QtQuick.Layouts
import com.kysecurity.calendar

// A message in the page. kind: info, warning or danger.
Rectangle {
    id: n
    property string text
    property string kind: "info"
    property string action
    property string second
    signal acted()
    signal secondActed()
    readonly property color tone: kind === "danger" ? Theme.danger : kind === "warning" ? Theme.warning : Theme.accent
    Layout.fillWidth: true
    implicitHeight: col.implicitHeight + 20
    radius: 10
    color: Theme.panel
    border.width: 1
    border.color: tone
    Accessible.role: Accessible.AlertMessage
    Accessible.name: text
    ColumnLayout {
        id: col
        x: 12; y: 10
        width: parent.width - 24
        spacing: 4
        RowLayout {
            spacing: 10
            Ic { name: n.kind === "info" ? "info" : "triangle-exclamation-point"; color: n.tone; size: 18; Layout.alignment: Qt.AlignTop; Layout.topMargin: 1 }
            T { text: n.text; font.pixelSize: 14; color: Theme.inkStrong; wrapMode: Text.Wrap; Layout.fillWidth: true }
        }
        Flow {
            visible: n.action || n.second
            Layout.fillWidth: true
            spacing: 4
            Btn { objectName: n.objectName + "-action"; visible: n.action; kind: "quiet"; text: n.action; onClicked: n.acted() }
            Btn { objectName: n.objectName + "-second"; visible: n.second; kind: "quiet"; text: n.second; onClicked: n.secondActed() }
        }
    }
}
