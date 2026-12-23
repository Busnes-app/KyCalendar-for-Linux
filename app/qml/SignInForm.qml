import QtQuick
import QtQuick.Layouts
import com.kysecurity.calendar
import "Util.js" as U

// The self-hosted server's own sign-in.
ColumnLayout {
    id: f
    property string origin
    property string username
    property bool again: false // the same person at the same server, whose session ended
    property bool busy: false
    property string error
    property bool change: false
    // Why no password may be typed for this address: in a Krotri build, it is Krotri's own.
    property string refused
    signal done()
    spacing: 16
    Layout.fillWidth: true

    function clear() { password.text = ""; fresh.text = ""; error = ""; change = false }
    function look() {
        const typed = server.text
        App.call("server.check", { origin: typed }, (ok, err) => {
            if (typed !== server.text) return
            refused = err && err.code === "krotri_account" ? err.message : ""
            if (refused) clear()
        })
    }
    function go() {
        if (busy || refused) return
        busy = true; error = ""
        App.signIn(server.text, user.text, password.text, change ? fresh.text : "", (ok, err) => {
            busy = false
            if (err) {
                if (err.code === "password_change_required" && !change) { change = true; fresh.input.forceActiveFocus() }
                else error = err.message
                return
            }
            clear(); done()
        })
    }
    Notice { objectName: "signin-error"; visible: f.error || f.refused; kind: "danger"; text: f.refused || f.error }
    T { objectName: "signin-server"; visible: f.again; text: i18n("Server: %1", U.host(f.origin)); wrapMode: Text.WrapAnywhere; Layout.fillWidth: true }
    T { objectName: "signin-user"; visible: f.again; text: i18n("User name: %1", f.username); wrapMode: Text.WrapAnywhere; Layout.fillWidth: true }
    Field { id: server; objectName: "server"; visible: !f.again; label: i18n("Server address"); placeholder: "https://calendar.example.com"; text: f.origin; hints: Qt.ImhUrlCharactersOnly | Qt.ImhNoAutoUppercase | Qt.ImhNoPredictiveText; onTextChanged: f.look(); onAccepted: user.input.forceActiveFocus() }
    Field { id: user; objectName: "username"; visible: !f.refused && !f.again; label: i18n("User name"); text: f.username; hints: Qt.ImhNoAutoUppercase | Qt.ImhNoPredictiveText; onAccepted: password.input.forceActiveFocus() }
    Field { id: password; objectName: "password"; visible: !f.refused; label: i18n("Password"); secret: true; onAccepted: f.go() }
    T { visible: f.change; text: i18n("This server asks you to choose a new password before you go on."); wrapMode: Text.Wrap; Layout.fillWidth: true }
    Field { id: fresh; objectName: "new-password"; visible: f.change; label: i18n("New password"); secret: true; onAccepted: f.go() }
    Btn { objectName: "signin"; visible: !f.refused; kind: "primary"; text: f.busy ? i18n("Signing in…") : i18n("Sign in"); enabled: !f.busy; Layout.fillWidth: true; implicitHeight: 48; onClicked: f.go() }
}
