import QtQuick
import QtQuick.Controls.Basic as C
import QtQuick.Layouts
import com.kysecurity.calendar
import "Util.js" as U

Item {
    id: p
    required property var host
    property date date: new Date()
    property string view: App.setting("calendar/view", "")
    // Columns too narrow to read are no use, so a phone shows as many days of the week as fit and
    // turns the page by that many: three upright, five on its side.
    readonly property int fits: width <= 0 ? 7 : Math.max(1, host.wide ? Math.floor((width - 76) / 70) : Math.floor((width - 44) / 105))
    readonly property int weekDays: Math.min(7, fits)
    readonly property string shape: view === "workweek" && fits < 5 ? "week"
        : ["month", "week", "workweek", "day", "agenda"].includes(view) ? view : host.wide ? "week" : "month"
    readonly property bool timed: ["week", "workweek", "day"].includes(shape)
    property int agendaDays: 14
    property var days: []
    property string today: U.ds(new Date())
    property bool covered: true
    property bool fetching: false
    property string asked
    property int turn: 0

    readonly property var range: {
        const d = new Date(date.getFullYear(), date.getMonth(), date.getDate())
        switch (shape) {
        case "month": return { from: U.firstOfWeek(new Date(d.getFullYear(), d.getMonth(), 1), U.weekStart()), count: 42 }
        case "week": return weekDays < 7 ? { from: d, count: weekDays } : { from: U.firstOfWeek(d, U.weekStart()), count: 7 }
        case "workweek": return { from: U.firstOfWeek(d, 1), count: 5 }
        case "day": return { from: d, count: 1 }
        }
        return { from: d, count: agendaDays }
    }
    onRangeChanged: load()
    Component.onCompleted: load()
    Connections { target: App; function onRevisionChanged() { p.load() } }
    // Midnight, and a phone waking up on another day.
    Timer { interval: 60000; repeat: true; running: true; onTriggered: if (p.today !== U.ds(new Date())) p.load() }

    function load() {
        const mine = ++turn, from = U.ds(range.from), count = range.count
        App.call("view", { from: from, days: count, min_minutes: 30 }, (ok, err) => {
            if (mine !== turn || err) return
            days = ok.days; today = ok.today; covered = ok.covered
            const key = from + "/" + count
            if (!covered && !App.status.offline && !App.syncing && asked !== key) {
                asked = key; fetching = true
                App.call("fetch", { from: from, days: count }, () => fetching = false)
            }
        })
    }
    function goTo(d) { date = d; agendaDays = 14 }
    function go(step) {
        const d = date
        if (shape === "month") {
            // The same day next month, or that month's last day.
            const last = new Date(d.getFullYear(), d.getMonth() + step + 1, 0).getDate()
            goTo(new Date(d.getFullYear(), d.getMonth() + step, Math.min(d.getDate(), last)))
        } else goTo(U.add(d, step * (shape === "day" ? 1 : shape === "agenda" ? 14 : shape === "week" ? weekDays : 7)))
    }
    function show(v) { view = v; App.setSetting("calendar/view", v) }
    function openDay(d) { goTo(d); show("day") }

    readonly property string heading: {
        if (shape === "day") return U.fmt(date, host.wide ? i18nc("a whole date, Qt date format", "dddd, MMMM d, yyyy") : i18nc("a short date, Qt date format", "ddd, MMM d"))
        if (shape === "month" || shape === "agenda") return U.monthName(date)
        const a = range.from, b = U.add(a, range.count - 1)
        if (!host.wide) return U.fmt(a, "MMM") + (a.getMonth() === b.getMonth() ? U.fmt(a, " yyyy") : " – " + U.fmt(b, "MMM"))
        return a.getMonth() === b.getMonth() ? U.monthName(a) : i18nc("first month – last month", "%1 – %2", U.fmt(a, "MMMM"), U.monthName(b))
    }
    readonly property var views: [{ value: "month", label: i18n("Month") }, { value: "week", label: weekDays < 7 ? i18np("%1 day", "%1 days", weekDays) : i18n("Week") }]
        .concat(fits < 5 ? [] : [{ value: "workweek", label: i18n("Work week") }], [{ value: "day", label: i18n("Day") }, { value: "agenda", label: i18n("Agenda") }])

    ColumnLayout {
        anchors.fill: parent
        spacing: 0
        RowLayout {
            Layout.fillWidth: true
            Layout.preferredHeight: p.host.rail ? 48 : 60
            Layout.leftMargin: p.host.wide ? 16 : 4
            Layout.rightMargin: p.host.wide ? 16 : 4
            spacing: p.host.wide ? 4 : 0
            IconBtn { objectName: "previous"; glyph: "chevron-left"; label: i18n("Previous"); onClicked: p.go(-1) }
            IconBtn { objectName: "next"; glyph: "chevron-right"; label: i18n("Next"); onClicked: p.go(1) }
            Btn {
                objectName: "heading"
                kind: "quiet"
                Layout.fillWidth: true
                Accessible.name: i18nc("what is shown", "%1, choose a date", p.heading)
                onClicked: { jump.month = p.date; jump.open() }
                contentItem: T { text: p.heading; color: Theme.inkStrong; font.pixelSize: p.host.wide ? 22 : 18; font.weight: Font.Bold; fontSizeMode: Text.HorizontalFit; minimumPixelSize: 13; leftPadding: 4 }
            }
            C.BusyIndicator { visible: running; running: p.fetching || App.syncing; implicitWidth: 24; implicitHeight: 24; padding: 0; palette.dark: Theme.accent }
            Btn { objectName: "today"; visible: p.host.wide; text: i18n("Today"); onClicked: p.goTo(new Date()) }
            IconBtn { objectName: "today"; visible: !p.host.wide; glyph: "calendar-days"; label: i18n("Today"); onClicked: p.goTo(new Date()) }
            Btn {
                objectName: "view-menu"
                visible: p.width < 900
                kind: "quiet"
                implicitWidth: viewName.implicitWidth + 38
                Accessible.name: i18n("View: %1", viewName.text)
                onClicked: viewMenu.open()
                contentItem: Item {
                    T { id: viewName; x: 8; anchors.verticalCenter: parent.verticalCenter; text: p.views.find(v => v.value === p.shape)?.label ?? ""; color: Theme.accent; font.weight: Font.DemiBold }
                    Ic { name: "chevron-down"; size: 16; color: Theme.accent; anchors { left: viewName.right; leftMargin: 4; verticalCenter: parent.verticalCenter } }
                }
            }
            Segments { objectName: "views"; visible: p.width >= 900; implicitWidth: 430; implicitHeight: 44; Layout.leftMargin: 8; options: p.views; value: p.shape; onPicked: v => p.show(v) }
        }
        Notice {
            objectName: "uncovered"
            visible: !p.covered && !p.fetching && !App.syncing
            Layout.leftMargin: 12; Layout.rightMargin: 12; Layout.bottomMargin: 8
            text: i18n("These days are not kept on this device. Connect to see them.")
            action: i18n("Try now")
            onActed: { p.asked = ""; App.sync() }
        }
        Loader {
            id: body
            objectName: "calendar-body"
            Layout.fillWidth: true
            Layout.fillHeight: true
            sourceComponent: p.timed ? grid : p.shape === "month" ? month : agenda
        }
    }
    // A sideways swipe turns the page; the arrows do the same.
    DragHandler {
        target: null
        yAxis.enabled: false
        xAxis.enabled: true
        acceptedDevices: PointerDevice.TouchScreen
        property real moved: 0
        onTranslationChanged: if (active) moved = translation.x
        onActiveChanged: {
            if (active) { moved = 0; return }
            if (Math.abs(moved) > 60) p.go(moved < 0 ? 1 : -1)
        }
    }
    Component { id: grid; TimeGrid { page: p } }
    Component { id: month; MonthView { page: p } }
    Component { id: agenda; AgendaView { page: p } }

    Btn {
        objectName: "fab"
        visible: !p.host.wide
        enabled: (App.status.calendars ?? []).some(c => c.writable && c.events)
        kind: "primary"
        anchors { right: parent.right; bottom: parent.bottom; margins: 16 }
        width: 56; height: 56
        Accessible.name: i18n("New event")
        onClicked: p.host.newEvent(p.date, -1)
        contentItem: Item { Ic { anchors.centerIn: parent; name: "plus"; size: 26; color: parent.parent.enabled ? Theme.buttonText : Theme.inkMuted } }
    }
    Menu { id: viewMenu; title: i18n("View"); options: p.views; value: p.shape; onPicked: v => p.show(v) }
    C.Popup {
        id: jump
        objectName: "jump"
        property date month
        readonly property bool shut: !!App.status.expired
        onShutChanged: if (shut) close()
        parent: C.Overlay.overlay
        anchors.centerIn: parent
        modal: true
        width: Math.min(356, parent.width - 16)
        height: Math.min(implicitHeight, parent.height - 16)
        padding: 12
        background: Rectangle { radius: 16; color: Theme.panel; border.width: 1; border.color: Theme.line }
        C.Overlay.modal: Rectangle { color: "#66000000" }
        contentItem: Flickable {
            implicitHeight: mini.implicitHeight
            contentHeight: mini.implicitHeight
            clip: true
            MiniMonth { id: mini; width: parent.width; cell: 46; date: jump.month; onPicked: d => { jump.close(); p.goTo(d) } }
        }
    }
}
