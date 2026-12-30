import QtQuick
import QtQuick.Controls.Basic as C
import com.kysecurity.calendar

C.ApplicationWindow {
    id: win
    objectName: "main"
    width: 1200
    height: 800
    minimumWidth: 320
    minimumHeight: 300
    title: Brand.name
    color: Theme.bg
    visible: false
    readonly property bool signedIn: !!App.status.signed_in
    // The server ended the session: nothing of the account shows until somebody signs in again.
    readonly property bool shut: signedIn && !!App.status.expired
    onShutChanged: if (shut) toast.close()

    function say(text) { toast.text = text; toast.open(); hide.restart() } // also when one is shown already

    Loader {
        anchors.fill: parent
        active: App.ready && !win.signedIn
        sourceComponent: App.blocked ? blocked : signIn
    }
    Component { id: signIn; SignIn {} }
    Component { id: blocked; Blocked {} }

    // Reading the keyring and the offline copy takes a moment.
    C.BusyIndicator { anchors.centerIn: parent; running: !App.ready; visible: running; palette.dark: Theme.accent }

    // A new list, and so a new Account, whenever the account changes.
    Repeater {
        id: accounts
        model: win.signedIn ? [App.account] : []
        Account { anchors.fill: parent; visible: !win.shut; onSaid: text => { if (!win.shut) win.say(text) } }
    }
    Loader { anchors.fill: parent; active: win.shut; sourceComponent: Again { drafts: !!accounts.itemAt(0)?.unsaved } }

    // Closing the window asks before it takes a draft along.
    property bool closing: false
    onClosing: close => {
        if (!closing && accounts.itemAt(0)?.unsaved) { close.accepted = false; closeAsk.open() }
    }
    Confirm {
        id: closeAsk
        title: i18n("Close without saving?")
        text: i18n("What you are writing has not been saved.")
        action: i18n("Close without saving")
        cancel: i18n("Keep editing")
        onAccepted: { win.closing = true; win.close(); win.closing = false }
    }
    Connections {
        target: App
        function onAccountChanged() { toast.close(); toast.text = "" }
        function onTrouble(message) { win.say(message) }
    }

    C.Popup {
        id: toast
        objectName: "toast"
        property string text
        parent: C.Overlay.overlay
        x: (parent.width - width) / 2
        y: parent.height - height - 84
        padding: 12
        closePolicy: C.Popup.NoAutoClose
        onOpened: hide.restart()
        background: Rectangle { radius: 10; color: Theme.inkStrong }
        contentItem: T { text: toast.text; color: Theme.bg; wrapMode: Text.Wrap; width: Math.min(implicitWidth, win.width - 56) }
        width: Math.min(toastSize.implicitWidth + 25, win.width - 32)
        T { id: toastSize; visible: false; text: toast.text }
        Timer { id: hide; interval: 4500; onTriggered: toast.close() }
    }
}
