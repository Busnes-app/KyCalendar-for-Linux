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

    function say(text) { toast.text = text; toast.open() }

    Loader {
        anchors.fill: parent
        active: App.ready && !win.signedIn
        sourceComponent: SignIn {}
    }

    // Reading the keyring and the offline copy takes a moment.
    C.BusyIndicator { anchors.centerIn: parent; running: !App.ready; visible: running; palette.dark: Theme.accent }

    // A new list, and so a new Account, whenever the account changes.
    Repeater {
        model: win.signedIn ? [App.account] : []
        Account { anchors.fill: parent; onSaid: text => win.say(text) }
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
