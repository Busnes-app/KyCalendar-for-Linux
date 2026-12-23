import QtQuick
import QtQuick.Controls.Basic as C
import QtQuick.Layouts
import QtQuick.Templates as Tpl
import com.kysecurity.calendar
import "Util.js" as U

// A time shown as a button that opens two wheels.
Tpl.Button {
    id: b
    property date date: new Date()
    property string label
    signal picked(int hours, int minutes)
    implicitHeight: 48
    implicitWidth: 112
    focusPolicy: Qt.StrongFocus
    hoverEnabled: true
    Accessible.name: label + ": " + U.time(date)
    onClicked: {
        pop.open()
        hours.positionViewAtIndex(date.getHours(), C.Tumbler.Center)
        minutes.positionViewAtIndex(date.getMinutes(), C.Tumbler.Center)
    }
    background: Rectangle { radius: 10; color: b.hovered ? Theme.panelHover : Theme.panel; border.width: b.visualFocus ? 2 : 1; border.color: b.visualFocus ? Theme.accent : Theme.lineStrong }
    contentItem: T { text: U.time(b.date); color: Theme.inkStrong; font.pixelSize: 16; horizontalAlignment: Text.AlignHCenter }
    component Wheel: C.Tumbler {
        id: w
        required property string name
        property var words: n => n
        visibleItemCount: 5
        implicitWidth: 104
        implicitHeight: Math.max(120, Math.min(220, b.Window.height - 130))
        wrap: true
        wheelEnabled: true
        activeFocusOnTab: true
        Accessible.name: name
        Accessible.role: Accessible.SpinBox
        background: Rectangle { anchors.centerIn: parent; width: parent.width; height: 44; radius: 10; color: Theme.accentSoft; border.width: w.activeFocus ? 2 : 0; border.color: Theme.accent }
        delegate: T {
            required property int index
            text: w.words(index)
            color: Theme.inkStrong
            font.pixelSize: 18
            font.weight: index === w.currentIndex ? Font.Bold : Font.Medium
            opacity: 1 - Math.abs(C.Tumbler.displacement) / 3
            horizontalAlignment: Text.AlignHCenter
        }
    }
    C.Popup {
        id: pop
        readonly property bool shut: !!App.status.expired
        onShutChanged: if (shut) close()
        parent: C.Overlay.overlay
        anchors.centerIn: parent
        modal: true
        focus: true
        padding: 16
        width: Math.min(280, parent.width - 16)
        height: Math.min(implicitHeight, parent.height - 16)
        background: Rectangle { radius: 16; color: Theme.panel; border.width: 1; border.color: Theme.line }
        C.Overlay.modal: Rectangle { color: "#66000000" }
        contentItem: ColumnLayout {
            spacing: 12
            RowLayout {
                Layout.alignment: Qt.AlignHCenter
                spacing: 12
                Wheel { id: hours; objectName: "hours"; name: i18n("Hour"); model: 24; words: n => U.hour(n); focus: true }
                Wheel { id: minutes; objectName: "minutes"; name: i18n("Minute"); model: 60; words: n => ":" + U.pad(n) }
            }
            Btn { objectName: "time-ok"; kind: "primary"; text: i18n("Set time"); Layout.fillWidth: true; onClicked: { pop.close(); b.picked(hours.currentIndex, minutes.currentIndex) } }
        }
    }
}
