import QtQuick
import QtQuick.Layouts
import com.kysecurity.calendar
import "Util.js" as U

// New items of which the server did not say whether it saved them. Nobody but the person can say, and nothing is
// sent again before that. It can wait: closing this answers nothing.
Sheet {
    id: s
    property var host
    property var items: App.status.unclear ?? []
    title: i18n("Was it saved?")
    onItemsChanged: if (items.length === 0 && visible) finish()

    function reply(item, same, uid) {
        if (busy) return
        busy = true; error = ""
        App.call("unclear.answer", { id: item.id, same: same, uid: uid, seen: item.like.map(l => l.uid) }, (ok, err) => {
            busy = false
            if (err) error = err.message
            App.sync()
        })
    }
    function named(title, start) { return start ? i18nc("title, date and time", "“%1”, %2", title, U.due(start)) : i18nc("a title", "“%1”", title) }

    T { text: i18n("The connection broke before the server answered. Look whether these are there. Nothing is sent again without your word."); wrapMode: Text.Wrap; Layout.fillWidth: true }
    Repeater {
        model: s.items
        Rectangle {
            id: card
            required property var modelData
            readonly property bool found: modelData.like.length > 0
            objectName: "unclear-" + modelData.id
            Layout.fillWidth: true
            implicitHeight: col.implicitHeight + 28
            radius: 12
            color: Theme.panel
            border.width: 1
            border.color: Theme.line
            ColumnLayout {
                id: col
                x: 14; y: 14
                width: parent.width - 28
                spacing: 10
                T { text: s.named(card.modelData.title, card.modelData.start); color: Theme.inkStrong; font.weight: Font.DemiBold; wrapMode: Text.Wrap; Layout.fillWidth: true }
                T {
                    text: (card.found ? i18n("These are new on the server and look like it. Is it one of them?") : i18n("Nothing like it was found on the server. It may have been moved or renamed since."))
                          + (card.modelData.hidden ? " " + i18n("There is also a new entry that cannot be read.") : "")
                    font.pixelSize: 14; wrapMode: Text.Wrap; Layout.fillWidth: true
                }
                Repeater {
                    model: card.modelData.like
                    Btn {
                        required property var modelData
                        required property int index
                        objectName: card.objectName + "-like-" + index
                        text: i18nc("an item on the server", "Yes: %1", s.named(modelData.title, modelData.start))
                        enabled: !s.busy
                        Layout.fillWidth: true
                        onClicked: s.reply(card.modelData, true, modelData.uid)
                    }
                }
                Btn { objectName: card.objectName + "-saved"; text: card.found ? i18n("It is there, but none of these") : i18n("It is there"); enabled: !s.busy; Layout.fillWidth: true; onClicked: s.reply(card.modelData, true, "") }
                Btn { objectName: card.objectName + "-again"; text: i18n("It is not there: send it again"); enabled: !s.busy; Layout.fillWidth: true; onClicked: s.reply(card.modelData, false, "") }
            }
        }
    }
    Btn { objectName: "unclear-later"; kind: "quiet"; text: i18n("Decide later"); Layout.fillWidth: true; onClicked: s.finish() }
}
