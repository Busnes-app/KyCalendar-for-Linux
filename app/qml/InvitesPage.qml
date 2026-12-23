import QtQuick
import QtQuick.Controls.Basic as C
import QtQuick.Layouts
import com.kysecurity.calendar
import "Util.js" as U

Item {
    id: p
    required property var host
    property var list: []
    property bool loaded: false
    Component.onCompleted: load()
    Connections { target: App; function onRevisionChanged() { p.load() } }
    function load() { App.call("invitations", {}, (ok, err) => { if (ok) { const y = view.contentY; list = ok; loaded = true; view.forceLayout(); view.contentY = y; view.returnToBounds() } }) }
    function withCalendar(e) { const c = App.status.calendars.find(x => x.id === e.calendar_id); return Object.assign({}, e, { color: c?.color, calendar_name: c?.name }) }
    function reply(e, answer) { App.call("event.rsvp", { calendar: e.calendar_id, uid: e.uid, scope: "all", etag: e.etag, answer: answer }, (ok, err) => { if (err) host.say(err.message) }) }

    ColumnLayout {
        anchors.fill: parent
        spacing: 0
        Heading { text: i18n("Invitations"); font.pixelSize: 22; font.weight: Font.Bold; Layout.preferredHeight: 60; Layout.leftMargin: 16 }
        ListView {
            id: view
            objectName: "invite-list"
            Layout.fillWidth: true
            Layout.fillHeight: true
            Layout.maximumWidth: 900
            clip: true
            boundsBehavior: Flickable.StopAtBounds
            leftMargin: 12; rightMargin: 12; topMargin: 4; bottomMargin: 24
            spacing: 16
            model: p.list
            C.ScrollBar.vertical: Bar {}
            header: T { visible: p.loaded && !p.list.length; width: view.width - 24; height: visible ? implicitHeight + 16 : 0; wrapMode: Text.Wrap; text: i18n("Nobody is waiting for an answer from you.") }
            delegate: ColumnLayout {
                id: d
                required property var modelData
                readonly property var ev: p.withCalendar(modelData)
                width: view.width - 24
                spacing: 8
                EventRow { event: d.ev; sub: U.when(d.ev) + (d.ev.recurring ? " · " + i18n("Repeats") : ""); Layout.fillWidth: true; onClicked: p.host.showEvent(d.ev) }
                Segments {
                    objectName: "answer-" + d.ev.title
                    visible: d.ev.editable && !d.ev.cancelled
                    Layout.fillWidth: true
                    value: d.ev.my_status
                    options: ["ACCEPTED", "TENTATIVE", "DECLINED"].map(v => ({ value: v, label: U.answer(v) }))
                    onPicked: v => p.reply(d.ev, v)
                }
            }
        }
    }
}
