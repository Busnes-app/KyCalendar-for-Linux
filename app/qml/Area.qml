import QtQuick
import QtQuick.Controls.Basic as C
import QtQuick.Layouts
import com.kysecurity.calendar

// A labelled field of several lines that grows with its text.
ColumnLayout {
    id: f
    property string label
    property alias text: input.text
    property alias input: input
    spacing: 6
    Layout.fillWidth: true
    T { text: f.label; font.pixelSize: 14; font.weight: Font.Medium; Layout.fillWidth: true }
    C.TextArea {
        id: input
        Layout.fillWidth: true
        Layout.minimumHeight: 104
        padding: 12
        font.family: "Space Grotesk"
        font.pixelSize: 16
        color: Theme.inkStrong
        selectionColor: Theme.accent
        selectedTextColor: Theme.buttonText
        selectByMouse: true
        wrapMode: TextEdit.Wrap
        textFormat: TextEdit.PlainText
        Accessible.name: f.label
        KeyNavigation.priority: KeyNavigation.BeforeItem
        KeyNavigation.tab: nextItemInFocusChain()
        background: Rectangle {
            radius: 10
            color: Theme.panel
            border.width: input.activeFocus ? 2 : 1
            border.color: input.activeFocus ? Theme.accent : Theme.lineStrong
        }
    }
}
