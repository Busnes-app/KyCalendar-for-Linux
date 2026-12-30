import QtQuick
import QtQuick.Controls.Basic as C
import QtQuick.Layouts
import com.kysecurity.calendar

// A question with its answers, stacked so they fit the narrowest screen.
C.Popup {
    id: c
    property string title
    property string text
    property string action
    property string second
    property string cancel: i18n("Cancel")
    readonly property bool shut: !!App.status.expired
    onShutChanged: if (shut) close()
    signal accepted()
    signal secondAccepted()
    parent: C.Overlay.overlay
    anchors.centerIn: parent
    modal: true
    focus: true
    padding: 20
    width: Math.min(360, parent ? parent.width - 32 : 360)
    background: Rectangle { radius: 16; color: Theme.panel; border.width: 1; border.color: Theme.line }
    C.Overlay.modal: Rectangle { color: "#66000000" }
    contentItem: ColumnLayout {
        spacing: 12
        T { text: c.title; color: Theme.inkStrong; font.pixelSize: 18; font.weight: Font.DemiBold; wrapMode: Text.Wrap; Layout.fillWidth: true }
        T { visible: c.text; text: c.text; wrapMode: Text.Wrap; Layout.fillWidth: true; Layout.bottomMargin: 4 }
        Btn { objectName: "confirm-action"; text: c.action; kind: "danger"; Layout.fillWidth: true; onClicked: { c.close(); c.accepted() } }
        Btn { objectName: "confirm-second"; visible: c.second; text: c.second; kind: "danger"; Layout.fillWidth: true; onClicked: { c.close(); c.secondAccepted() } }
        Btn { objectName: "confirm-cancel"; text: c.cancel; Layout.fillWidth: true; onClicked: c.close() }
    }
}
