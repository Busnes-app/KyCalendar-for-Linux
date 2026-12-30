import QtQuick
import QtQuick.Layouts
import QtQuick.Templates as Tpl
import com.kysecurity.calendar

// A labelled choice from a short list. options: [{value, label, color?}]. A choice keeps a bound value bound
// when the handler of picked already set what it is bound to.
ColumnLayout {
    id: p
    property string label
    property var options: []
    property var value
    property bool showLabel: true
    readonly property var current: options.find(o => o.value === value)
    signal picked(var value)
    spacing: 6
    Layout.fillWidth: true
    T { visible: p.showLabel; text: p.label; font.pixelSize: 14; font.weight: Font.Medium; Layout.fillWidth: true }
    Tpl.Button {
        id: b
        objectName: p.objectName ? p.objectName + "-button" : ""
        Layout.fillWidth: true
        implicitHeight: 48
        implicitWidth: 120
        focusPolicy: Qt.StrongFocus
        hoverEnabled: true
        Accessible.name: p.label + ": " + (p.current?.label ?? "")
        Accessible.role: Accessible.ComboBox
        onClicked: menu.open()
        background: Rectangle {
            radius: 10
            color: b.hovered || b.down ? Theme.panelHover : Theme.panel
            border.width: b.visualFocus ? 2 : 1
            border.color: b.visualFocus ? Theme.accent : Theme.lineStrong
        }
        contentItem: RowLayout {
            spacing: 10
            Rectangle { visible: !!p.current?.color; color: p.current?.color || "transparent"; width: 12; height: 12; radius: 4; Layout.leftMargin: 12 }
            T { text: p.current?.label ?? i18n("Choose"); color: Theme.inkStrong; font.pixelSize: 16; Layout.fillWidth: true; Layout.leftMargin: p.current?.color ? 0 : 12 }
            Ic { name: "chevron-down"; size: 18; Layout.rightMargin: 12 }
        }
    }
    Menu { id: menu; title: p.label; options: p.options; value: p.value; onPicked: v => { p.picked(v); if (p.value !== v) p.value = v } }
}
