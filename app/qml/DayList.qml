import QtQuick
import QtQuick.Layouts
import com.kysecurity.calendar
import "Util.js" as U

// Everything on one day.
Sheet {
    id: s
    required property var host
    property var day: ({ all_day: [], timed: [] })
    function show(d) { day = d; title = U.longDay(U.day(d.date)); open() }
    Repeater {
        model: s.day.all_day.concat(s.day.timed)
        EventRow { required property var modelData; event: modelData; Layout.fillWidth: true; onClicked: { s.finish(); s.host.showEvent(modelData) } }
    }
}
