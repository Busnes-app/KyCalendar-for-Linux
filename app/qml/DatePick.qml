import QtQuick
import QtQuick.Controls.Basic as C
import QtQuick.Layouts
import QtQuick.Templates as Tpl
import com.kysecurity.calendar
import "Util.js" as U

// A date shown as a button that opens a month.
Tpl.Button {
    id: b
    property date date: new Date()
    property string label
    property string none // shown instead of a date when set
    signal picked(var day)
    Layout.fillWidth: true
    implicitHeight: 48
    implicitWidth: 150
    focusPolicy: Qt.StrongFocus
    hoverEnabled: true
    Accessible.name: label + ": " + words.text
    onClicked: pop.open()
    background: Rectangle { radius: 10; color: b.hovered ? Theme.panelHover : Theme.panel; border.width: b.visualFocus ? 2 : 1; border.color: b.visualFocus ? Theme.accent : Theme.lineStrong }
    contentItem: T { id: words; leftPadding: 12; rightPadding: 6; text: b.none || U.fullDay(b.date); color: Theme.inkStrong; font.pixelSize: 16; fontSizeMode: Text.HorizontalFit; minimumPixelSize: 13 }
    C.Popup {
        id: pop
        readonly property bool shut: !!App.status.expired
        onShutChanged: if (shut) close()
        parent: C.Overlay.overlay
        anchors.centerIn: parent
        modal: true
        width: Math.min(356, parent.width - 16)
        height: Math.min(implicitHeight, parent.height - 16)
        padding: 12
        background: Rectangle { radius: 16; color: Theme.panel; border.width: 1; border.color: Theme.line }
        C.Overlay.modal: Rectangle { color: "#66000000" }
        contentItem: Flickable {
            implicitHeight: mini.implicitHeight
            contentHeight: mini.implicitHeight
            clip: true
            MiniMonth { id: mini; width: parent.width; cell: 46; date: b.date; onPicked: d => { pop.close(); b.picked(d) } }
        }
    }
}
