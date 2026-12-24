import QtQuick
import QtQuick.Controls.Basic as C
import QtQuick.Layouts
import com.kysecurity.calendar

// The session has ended, or the server must say first that it has not. Who was signed in and how much waits is all
// that shows; the server gives no reason, so none is claimed.
Flickable {
    id: s
    objectName: "again"
    property bool drafts: false
    property bool asking: !!App.status.unconfirmed
    readonly property int waiting: App.status.pending ?? 0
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
        anchors.horizontalCenter: parent.horizontalCenter
        y: Math.max(24, (s.height - implicitHeight) / 2)
        spacing: 16
        Image { source: "qrc:/appicon.svg"; sourceSize: Qt.size(176, 176); Layout.preferredWidth: 72; Layout.preferredHeight: 72; Layout.alignment: Qt.AlignHCenter }
        T { objectName: "again-title"; text: s.asking ? i18n("Your server is asked first") : i18n("Sign in again"); color: Theme.inkStrong; font.pixelSize: 24; font.weight: Font.Bold; horizontalAlignment: Text.AlignHCenter; wrapMode: Text.Wrap; Layout.fillWidth: true; Accessible.role: Accessible.Heading }
        T { objectName: "again-text"; text: s.asking ? i18n("Before the copy on this device opens, your server must say once that you are still signed in. That needs a connection. Nothing was deleted.")
                                                      : i18n("Your session has ended. Your calendar opens again after you sign in."); horizontalAlignment: Text.AlignHCenter; wrapMode: Text.Wrap; Layout.fillWidth: true }
        Notice { objectName: "again-waiting"; visible: s.waiting > 0; text: App.status.memory_only ? i18np("One change has not been sent yet.", "%1 changes have not been sent yet.", s.waiting)
                                                                                                                 : i18np("One change has not been sent yet. It is kept on this device.", "%1 changes have not been sent yet. They are kept on this device.", s.waiting) }
        Notice { objectName: "again-memory"; visible: s.waiting > 0 && !!App.status.memory_only; kind: "warning"; text: i18n("Nothing can be kept on this device, so what waits is lost if you close the app.") }
        Notice { objectName: "again-draft"; visible: s.drafts; text: i18n("What you were writing opens again too.") }
        Btn { objectName: "again-ask"; visible: s.asking; kind: "primary"; text: App.syncing ? i18n("Asking…") : i18n("Ask now"); enabled: !App.syncing; Layout.fillWidth: true; implicitHeight: 48; onClicked: App.sync() }
        SignInForm { id: form; visible: !s.asking; origin: App.status.origin ?? ""; username: App.status.username ?? ""; again: true }
        Btn { objectName: "again-signout"; kind: "quiet"; text: i18n("Sign out"); enabled: !form.busy; Layout.fillWidth: true; onClicked: out.open() }
    }
    SignOut { id: out; drafts: s.drafts }
}
