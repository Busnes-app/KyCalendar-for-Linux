import QtQuick
import QtQuick.Controls.Basic as C
import QtQuick.Layouts
import com.kysecurity.calendar

Flickable {
    id: s
    objectName: "signin-screen"
    readonly property bool hosted: !!App.status.hosted
    property bool ownServer: false
    onOwnServerChanged: contentY = 0
    contentHeight: Math.max(height, col.implicitHeight + 48)
    boundsBehavior: Flickable.StopAtBounds
    C.ScrollBar.vertical: Bar {}
    onHeightChanged: reveal()
    function reveal() {
        const it = s.Window.activeFocusItem
        if (!it || it === s) return
        const y = it.mapToItem(s.contentItem, 0, 0).y
        if (y + it.height + 16 > contentY + height) contentY = Math.min(y + it.height + 16 - height, contentHeight - height)
        else if (y - 32 < contentY) contentY = Math.max(0, y - 32)
    }
    Connections { target: s.Window.window; function onActiveFocusItemChanged() { s.reveal() } }

    ColumnLayout {
        id: col
        width: Math.min(400, s.width - 48)
        height: Math.max(implicitHeight, s.height - 40)
        anchors.horizontalCenter: parent.horizontalCenter
        y: 24
        spacing: 0
        Item { Layout.fillHeight: true; Layout.minimumHeight: 8; Layout.preferredHeight: 1 }
        Image { source: "qrc:/appicon.svg"; sourceSize: Qt.size(176, 176); Layout.preferredWidth: 88; Layout.preferredHeight: 88; Layout.alignment: Qt.AlignHCenter }
        T { text: Brand.name; color: Theme.inkStrong; font.pixelSize: 30; font.weight: Font.Bold; horizontalAlignment: Text.AlignHCenter; wrapMode: Text.Wrap; Layout.fillWidth: true; Layout.topMargin: 20; Accessible.role: Accessible.Heading }
        T { visible: !s.ownServer; text: i18n("Your events, tasks and invitations, on your desktop and your phone."); font.pixelSize: 16; horizontalAlignment: Text.AlignHCenter; wrapMode: Text.Wrap; Layout.fillWidth: true; Layout.topMargin: 8; Layout.bottomMargin: 32 }

        // A Krotri Account comes first. It has no approved Linux design yet, so its button says so.
        ColumnLayout {
            visible: s.hosted && !s.ownServer
            spacing: 0
            Btn { objectName: "hosted-signin"; enabled: false; kind: "primary"; text: i18n("Krotri Account"); Layout.fillWidth: true; implicitHeight: 52 }
            T { text: i18n("Not available on Linux yet."); color: Theme.inkMuted; font.pixelSize: 14; horizontalAlignment: Text.AlignHCenter; wrapMode: Text.Wrap; Layout.fillWidth: true; Layout.topMargin: 8; Layout.bottomMargin: 12 }
        }
        T { visible: s.hosted && s.ownServer; Layout.topMargin: 12; text: i18n("Sign in to a calendar server that you or your organisation runs. A Krotri Account does not work here."); horizontalAlignment: Text.AlignHCenter; wrapMode: Text.Wrap; Layout.fillWidth: true; Layout.bottomMargin: 16 }
        SignInForm { id: form; visible: App.ready && (!s.hosted || s.ownServer); Layout.bottomMargin: 12 }
        Btn { objectName: "own-server"; visible: s.hosted && !s.ownServer; kind: "quiet"; text: i18n("Use a self-hosted server"); Layout.fillWidth: true; Layout.bottomMargin: 12; onClicked: s.ownServer = true }
        Btn { objectName: "try-demo"; visible: !s.ownServer; enabled: !form.busy; text: i18n("Try demo"); Layout.fillWidth: true; implicitHeight: 52; onClicked: App.startDemo() }
        Btn { objectName: "signin-back"; visible: s.ownServer; kind: "quiet"; text: i18n("Back"); Layout.fillWidth: true; onClicked: s.ownServer = false }

        Item { Layout.fillHeight: true; Layout.minimumHeight: 24; Layout.preferredHeight: 2 }
        Legal {}
    }
}
