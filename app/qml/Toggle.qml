import QtQuick
import QtQuick.Layouts
import QtQuick.Templates as Tpl
import com.kysecurity.calendar

// A row with an on/off switch; the whole row is the target.
Tpl.Switch {
    id: s
    property string note
    Layout.fillWidth: true
    implicitHeight: Math.max(48, words.implicitHeight + 12)
    implicitWidth: 200
    focusPolicy: Qt.StrongFocus
    Accessible.name: text
    Accessible.description: note
    background: Rectangle { radius: 10; color: "transparent"; border.width: s.visualFocus ? 2 : 0; border.color: Theme.accent }
    indicator: Rectangle {
        x: s.width - width
        anchors.verticalCenter: parent.verticalCenter
        width: 46; height: 28; radius: 14
        color: s.checked ? Theme.accent : Theme.panelHover
        border.width: s.checked ? 0 : 1
        border.color: Theme.lineStrong
        opacity: s.enabled ? 1 : 0.5
        Rectangle {
            width: 20; height: 20; radius: 10
            y: 4
            x: s.checked ? 22 : 4
            color: s.checked ? Theme.buttonText : Theme.lineStrong
            Behavior on x { NumberAnimation { duration: 120 } }
        }
    }
    contentItem: Column {
        id: words
        rightPadding: 60
        spacing: 2
        topPadding: s.note ? 6 : 14
        T { text: s.text; color: Theme.inkStrong; width: s.width - 60; wrapMode: Text.Wrap }
        T { visible: s.note; text: s.note; color: Theme.inkMuted; font.pixelSize: 13; width: s.width - 60; wrapMode: Text.Wrap }
    }
}
