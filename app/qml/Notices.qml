import QtQuick
import QtQuick.Controls.Basic as C
import QtQuick.Layouts
import com.kysecurity.calendar
import "Util.js" as U

// What a person should know about this account right now, above every page.
Flickable {
    id: n
    required property var host
    objectName: "notices"
    property var st: App.status
    property bool memoryRead: false
    property bool sealedRead: false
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
            objectName: "offline"
            visible: !!n.st.offline
            text: n.st.pending ? i18np("You are offline. One change will be sent when the connection is back.", "You are offline. %1 changes will be sent when the connection is back.", n.st.pending)
                               : i18n("You are offline. This is the copy on this device.")
            action: i18n("Try now")
            onActed: App.sync()
        }
        Notice { objectName: "sync-error"; visible: App.syncError; kind: "warning"; text: i18n("Your calendar could not be updated: %1", App.syncError); action: i18n("Try now"); onActed: App.sync() }
        Notice { objectName: "save-failed"; visible: !!n.st.save_failed; kind: "danger"; text: i18n("This device cannot save right now, so changes are refused. Check the free space. What was saved before is safe.") }
        Notice {
            objectName: "memory-only"
            visible: !!n.st.memory_only && !n.memoryRead
            text: i18n("This device has no working keyring, so nothing is kept on it. You will sign in again after you close the app.")
            action: i18n("OK")
            onActed: n.memoryRead = true
        }
        Notice {
            objectName: "aside"
            visible: (n.st.aside ?? 0) > 0
            kind: "warning"
            text: i18n("The copy on this device could not be opened. It was put aside, not deleted, and your calendar is fetched again. Changes in it that had not been sent are missing here: look, and make them again. Signing out deletes the file.")
            action: i18n("OK")
            onActed: App.call("aside.seen", {}, null)
        }
        Notice {
            objectName: "unread"
            visible: (n.st.unread ?? 0) > 0
            kind: "warning"
            text: i18np("One entry from the server could not be read. It is missing, or shown as it was before.", "%1 entries from the server could not be read. They are missing, or shown as they were before.", n.st.unread ?? 0)
        }
        Notice {
            objectName: "sealed"
            visible: (n.st.sealed ?? 0) !== 0 && !n.sealedRead
            text: n.st.sealed < 0 ? i18n("The server did not say whether you have end-to-end encrypted calendars. This app cannot show those yet.") : i18np("One end-to-end encrypted calendar is not shown. This app cannot open those yet.", "%1 end-to-end encrypted calendars are not shown. This app cannot open those yet.", n.st.sealed ?? 0)
            action: i18n("OK")
            onActed: n.sealedRead = true
        }
        // Nobody but the person can say whether an item on the server is the one that got no answer.
        Repeater {
            model: n.st.unclear ?? []
            Notice {
                required property var modelData
                readonly property var like: modelData.like ?? null
                objectName: "unclear-" + modelData.id
                kind: "warning"
                text: i18n("The server did not say whether it saved “%1”.", modelData.title) + " " + (!like ? i18n("It holds an entry that cannot be read. Is that yours?")
                      : like.start ? i18nc("title, date and time", "There is one now called “%1”, %2. Is that yours?", like.title, U.due(like.start)) : i18n("There is one now called “%1”. Is that yours?", like.title))
                action: i18n("Yes, it is saved")
                second: i18n("No, save mine too")
                function reply(same) { App.call("unclear.answer", { id: modelData.id, same: same }, (ok, err) => { if (err) n.host.say(err.message); else App.sync() }) }
                onActed: reply(true)
                onSecondActed: reply(false)
            }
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
}
