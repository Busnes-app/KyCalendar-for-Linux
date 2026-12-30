import QtQuick
import QtQuick.Controls.Basic as C
import QtQuick.Layouts
import com.kysecurity.calendar

// A labelled one-line field. secret hides what is typed until the eye is pressed.
ColumnLayout {
    id: f
    property string label
    property alias text: input.text
    property alias input: input
    property alias placeholder: input.placeholderText
    property bool secret: false
    property int hints: Qt.ImhNone
    signal accepted()
    spacing: 6
    Layout.fillWidth: true
    T { text: f.label; font.pixelSize: 14; font.weight: Font.Medium; Layout.fillWidth: true }
    C.TextField {
        id: input
        Layout.fillWidth: true
        implicitHeight: 48
        leftPadding: 12
        rightPadding: f.secret ? 48 : 12
        font.family: "Space Grotesk"
        font.pixelSize: 16
        color: Theme.inkStrong
        placeholderTextColor: Theme.inkMuted
        selectionColor: Theme.accent
        selectedTextColor: Theme.buttonText
        selectByMouse: true
        maximumLength: 2000
        echoMode: f.secret && !eye.checked ? TextInput.Password : TextInput.Normal
        inputMethodHints: f.hints | (f.secret ? Qt.ImhSensitiveData | Qt.ImhNoAutoUppercase | Qt.ImhNoPredictiveText : 0)
        Accessible.name: f.label
        onAccepted: f.accepted()
        background: Rectangle {
            radius: 10
            color: Theme.panel
            border.width: input.activeFocus ? 2 : 1
            border.color: input.activeFocus ? Theme.accent : Theme.lineStrong
        }
        IconBtn {
            id: eye
            visible: f.secret
            checkable: true
            anchors { right: parent.right; rightMargin: 2; verticalCenter: parent.verticalCenter }
            glyph: checked ? "eye-off" : "eye"
            label: checked ? i18n("Hide password") : i18n("Show password")
        }
    }
}
