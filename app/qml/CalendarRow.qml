import QtQuick
import QtQuick.Layouts
import QtQuick.Templates as Tpl
import com.kysecurity.calendar

// Shows or hides one calendar.
Tpl.CheckBox {
    id: b
    required property var entry
    Layout.fillWidth: true
    implicitHeight: 44
    hoverEnabled: true
    focusPolicy: Qt.StrongFocus
    checked: entry.visible
    Accessible.name: entry.name
    onToggled: App.call("calendar.show", { id: entry.id, visible: checked }, (ok, err) => { if (err) { checked = Qt.binding(() => entry.visible); App.trouble(err.message) } })
    background: Rectangle { radius: 10; color: b.hovered ? Theme.panelHover : "transparent"; border.width: b.visualFocus ? 2 : 0; border.color: Theme.accent }
    indicator: Rectangle {
        readonly property color tone: b.entry.color || Theme.accent
        x: 12
        anchors.verticalCenter: parent.verticalCenter
        width: 20; height: 20; radius: 6
        color: b.checked ? tone : "transparent"
        border.width: 2
        border.color: tone
        Ic { visible: b.checked; anchors.centerIn: parent; name: "check"; size: 14; color: "#ffffff" }
    }
    contentItem: RowLayout {
        spacing: 8
        T { text: b.entry.name; color: Theme.inkStrong; Layout.fillWidth: true; Layout.leftMargin: 44 }
        Ic { visible: !!b.entry.subscription; name: "rss"; size: 16; color: b.entry.subscription?.error ? Theme.danger : Theme.inkMuted; Layout.rightMargin: 12 }
        Ic { visible: !b.entry.subscription && !b.entry.writable; name: "lock"; size: 16; color: Theme.inkMuted; Layout.rightMargin: 12 }
    }
}
