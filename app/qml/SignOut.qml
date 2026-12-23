import QtQuick
import com.kysecurity.calendar

// Signing out deletes what waits on this device, so it says how much that is.
Confirm {
    property bool drafts: false
    readonly property int unsent: (App.status.pending ?? 0) + (App.status.problems ?? []).length
    title: i18n("Sign out?")
    text: (unsent ? i18np("One change has not been sent yet and would be lost.", "%1 changes have not been sent yet and would be lost.", unsent) : i18n("The copy on this device is deleted. Your calendars stay on the server."))
          + (drafts ? " " + i18n("What you were writing would be lost too.") : "")
    action: i18n("Sign out")
    onAccepted: App.signOut()
}
