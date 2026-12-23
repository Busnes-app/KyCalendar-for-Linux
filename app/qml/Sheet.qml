import QtQuick
import QtQuick.Controls.Basic as C
import QtQuick.Layouts
import com.kysecurity.calendar

// A form or details: the whole screen on a phone, a panel in the middle of a wide window. The
// focused field stays in view, also when an on-screen keyboard shrinks the window.
C.Popup {
    id: s
    property string title
    property string action
    property string error
    property bool busy: false
    property bool dirty: false
    // An ended session hides what is open. It opens again as it was, with everything typed.
    property bool held: false
    readonly property bool shut: !!App.status.expired
    onShutChanged: {
        if (shut && visible) { held = true; close() }
        else if (!shut && held) { held = false; open() }
    }
    default property alias content: column.data
    signal acted()
    readonly property bool phone: parent ? parent.width < 700 || parent.height < 500 : true

    parent: C.Overlay.overlay
    x: Math.round((parent.width - width) / 2)
    y: Math.round((parent.height - height) / 2)
    width: phone ? parent.width : 520
    height: phone ? parent.height : Math.min(parent.height - 48, 64 + column.implicitHeight + 40)
    padding: 0
    modal: true
    focus: true
    closePolicy: C.Popup.NoAutoClose
    background: Rectangle { color: Theme.bg; radius: s.phone ? 0 : 16; border.width: s.phone ? 0 : 1; border.color: Theme.line }
    C.Overlay.modal: Rectangle { color: "#66000000" }

    // The button and the Enter key follow one rule.
    function act() { if (visible && action && !busy) acted() }
    // Over and done with, also when an ended session has hidden it meanwhile.
    function finish() { held = false; close() }
    function leave() {
        if (dirty) discard.open(); else finish()
    }
    function reveal() {
        const it = s.parent?.Window.activeFocusItem
        if (!it) return
        for (let p = it; p; p = p.parent) if (p === column) {
            const y = it.mapToItem(column, 0, 0).y + column.y, h = Math.min(it.height, flick.height)
            if (y - 32 < flick.contentY) flick.contentY = Math.max(0, y - 32)
            else if (y + h + 16 > flick.contentY + flick.height) flick.contentY = Math.min(y + h + 16 - flick.height, Math.max(0, flick.contentHeight - flick.height))
            return
        }
    }
    onOpened: { error = ""; flick.contentY = 0 }

    contentItem: Item {
        focus: true
        Keys.onEscapePressed: s.leave()
        Keys.onBackPressed: s.leave()
        RowLayout {
            id: head
            x: 8; y: 8
            width: parent.width - 16
            height: 48
            spacing: 4
            IconBtn { objectName: "sheet-close"; glyph: "x"; label: i18n("Close"); onClicked: s.leave() }
            T { text: s.title; color: Theme.inkStrong; font.pixelSize: 18; fontSizeMode: Text.HorizontalFit; minimumPixelSize: 14; font.weight: Font.DemiBold; Layout.fillWidth: true }
            Btn { objectName: "sheet-action"; visible: s.action; text: s.action; kind: "primary"; enabled: !s.busy; onClicked: s.act() }
        }
        Flickable {
            id: flick
            objectName: "sheet-flick"
            anchors { left: parent.left; right: parent.right; top: head.bottom; bottom: parent.bottom; topMargin: 8; bottomMargin: 8 }
            contentHeight: column.implicitHeight + 24
            contentWidth: width
            clip: true
            boundsBehavior: Flickable.StopAtBounds
            onHeightChanged: s.reveal()
            C.ScrollBar.vertical: Bar {}
            ColumnLayout {
                id: column
                x: 16; y: 4
                width: flick.width - 32
                spacing: 16
                Notice { visible: s.error; text: s.error; kind: "danger" }
            }
        }
    }
    Connections { target: s.opened ? s.parent?.Window.window ?? null : null; function onActiveFocusItemChanged() { s.reveal() } }
    Confirm {
        id: discard
        title: i18n("Discard your changes?")
        action: i18n("Discard")
        cancel: i18n("Keep editing")
        onAccepted: s.finish()
    }
}
