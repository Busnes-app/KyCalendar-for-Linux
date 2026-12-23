import QtQuick
import QtQuick.Controls.Basic as C
import QtQuick.Layouts
import com.kysecurity.calendar

// What a person should know about this account right now, above every page.
Flickable {
    id: n
    required property var host
    objectName: "notices"
    property var st: App.status
    property bool memoryRead: false
    property bool sealedRead: false
    property bool lostRead: false
    implicitHeight: col.implicitHeight > 0 ? col.implicitHeight + 16 : 0
    contentHeight: col.implicitHeight + 16
    clip: true
    boundsBehavior: Flickable.StopAtBounds
    ColumnLayout {
        id: col
        x: 12; y: 8
        width: n.width - 24
        spacing: 8
        Rectangle {
            objectName: "demo-banner"
            visible: !!n.st.demo
            Layout.fillWidth: true
            implicitHeight: demo.implicitHeight + 8
            radius: 10
            color: Theme.accentSoft
            RowLayout {
                id: demo
                anchors { left: parent.left; right: parent.right; verticalCenter: parent.verticalCenter; leftMargin: 12; rightMargin: 4 }
                spacing: 4
                T {
                    text: n.width < 500 ? i18n("Demo. Nothing is sent or saved.") : i18n("Demo: sample events on this device only. Nothing is sent or saved.")
                    color: Theme.inkStrong; font.pixelSize: 14; font.weight: Font.Medium; wrapMode: Text.Wrap; Layout.fillWidth: true
                }
                Btn { objectName: "exit-demo"; text: i18n("Exit demo"); kind: "quiet"; onClicked: App.signOut() }
            }
        }
        Notice {
            objectName: "expired"
            visible: !!n.st.expired
            kind: "warning"
            text: n.st.pending ? i18np("Your session has ended. One change is waiting; sign in again to send it.", "Your session has ended. %1 changes are waiting; sign in again to send them.", n.st.pending)
                               : i18n("Your session has ended. You can still read your calendar; sign in again to update it.")
            action: i18n("Sign in again")
            onActed: renew.open()
        }
        Notice {
            objectName: "offline"
            visible: !!n.st.offline && !n.st.expired
            text: n.st.pending ? i18np("You are offline. One change will be sent when the connection is back.", "You are offline. %1 changes will be sent when the connection is back.", n.st.pending)
                               : i18n("You are offline. This is the copy on this device.")
            action: i18n("Try now")
            onActed: App.sync()
        }
        Notice { objectName: "sync-error"; visible: App.syncError; kind: "warning"; text: i18n("Your calendar could not be updated: %1", App.syncError); action: i18n("Try now"); onActed: App.sync() }
        Notice { objectName: "save-failed"; visible: !!n.st.save_failed; kind: "danger"; text: i18n("The copy on this device could not be saved. Check the free space. Changes not sent yet would be lost if the app closes.") }
        Notice {
            objectName: "memory-only"
            visible: !!n.st.memory_only && !n.memoryRead
            text: i18n("This device has no working keyring, so nothing is kept on it. You will sign in again after you close the app.")
            action: i18n("OK")
            onActed: n.memoryRead = true
        }
        Notice {
            objectName: "copy-lost"
            visible: !!n.st.copy_lost && !n.lostRead
            kind: "warning"
            text: i18n("The copy on this device could not be read, so it is fetched again. Changes that had not been sent are gone.")
            action: i18n("OK")
            onActed: n.lostRead = true
        }
        Notice {
            objectName: "unread"
            visible: (n.st.unread ?? 0) > 0
            kind: "warning"
            text: i18np("One entry from the server could not be read and is not shown.", "%1 entries from the server could not be read and are not shown.", n.st.unread ?? 0)
        }
        Notice {
            objectName: "sealed"
            visible: (n.st.sealed ?? 0) !== 0 && !n.sealedRead
            text: n.st.sealed < 0 ? i18n("The server did not say whether you have end-to-end encrypted calendars. This app cannot show those yet.") : i18np("One end-to-end encrypted calendar is not shown. This app cannot open those yet.", "%1 end-to-end encrypted calendars are not shown. This app cannot open those yet.", n.st.sealed ?? 0)
            action: i18n("OK")
            onActed: n.sealedRead = true
        }
        Repeater {
            model: n.st.problems ?? []
            Notice {
                required property var modelData
                objectName: "problem-" + modelData.id
                kind: "danger"
                text: i18nc("an item's title, the server's reason", "“%1” was not saved. %2", modelData.title, modelData.message)
                action: modelData.fields || modelData.task ? i18n("Open it again") : ""
                second: i18n("Dismiss")
                onActed: n.host.reopen(modelData)
                onSecondActed: App.call("problem.dismiss", { id: modelData.id }, null)
            }
        }
    }
    Sheet {
        id: renew
        title: i18n("Sign in again")
        SignInForm { id: form; origin: n.st.origin ?? ""; username: n.st.username ?? ""; again: true; onDone: renew.close() }
        onClosed: form.clear()
    }
}
