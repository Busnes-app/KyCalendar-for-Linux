import QtQuick
import QtQuick.Controls.Basic as C
import QtQuick.Templates as Tpl
import com.kysecurity.calendar

// A list to choose from, centred over the window so a finger never hides it.
C.Popup {
    id: m
    property string title
    property var options: []
    property var value
    signal picked(var value)
    readonly property bool shut: !!App.status.expired
    onShutChanged: if (shut) close()
    parent: C.Overlay.overlay
    anchors.centerIn: parent
    modal: true
    padding: 8
    width: Math.min(340, parent ? parent.width - 32 : 340)
    height: Math.min(implicitHeight, parent ? parent.height - 32 : 400)
    onOpened: list.forceActiveFocus()
    background: Rectangle { radius: 14; color: Theme.panel; border.width: 1; border.color: Theme.line }
    C.Overlay.modal: Rectangle { color: "#66000000" }
    contentItem: ListView {
        id: list
        objectName: "menu-list"
        implicitHeight: contentHeight
        clip: true
        model: m.options
        keyNavigationEnabled: true
        currentIndex: Math.max(0, m.options.findIndex(o => o.value === m.value))
        boundsBehavior: Flickable.StopAtBounds
        header: T {
            visible: m.title
            text: m.title
            width: ListView.view.width
            height: visible ? 40 : 0
            leftPadding: 12
            color: Theme.inkMuted
            font.pixelSize: 14
        }
        function choose(i) { const v = m.options[i].value; m.close(); m.picked(v) }
        Keys.onReturnPressed: choose(currentIndex)
        Keys.onSpacePressed: choose(currentIndex)
        delegate: Tpl.ItemDelegate {
            id: d
            required property var modelData
            required property int index
            objectName: "option-" + modelData.value
            width: ListView.view.width
            height: Math.max(48, words.implicitHeight + 16)
            hoverEnabled: true
            Accessible.name: modelData.label
            onClicked: list.choose(index)
            background: Rectangle { radius: 8; color: d.hovered || d.down || (list.activeFocus && d.ListView.isCurrentItem) ? Theme.panelHover : "transparent" }
            contentItem: Item {
                Rectangle { id: dot; visible: !!d.modelData.color; color: d.modelData.color || "transparent"; width: 12; height: 12; radius: 4; x: 12; anchors.verticalCenter: parent.verticalCenter }
                T {
                    id: words
                    x: dot.visible ? 34 : 12
                    width: parent.width - x - 44
                    anchors.verticalCenter: parent.verticalCenter
                    text: d.modelData.label
                    color: Theme.inkStrong
                    wrapMode: Text.Wrap
                }
                Ic { visible: d.modelData.value === m.value; name: "check"; color: Theme.accent; anchors { right: parent.right; rightMargin: 12; verticalCenter: parent.verticalCenter } }
            }
        }
    }
}
