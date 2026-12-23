import QtQuick
import QtQuick.Controls.Basic as C
import QtQuick.Layouts
import com.kysecurity.calendar
import "Util.js" as U

ListView {
    id: a
    objectName: "agenda"
    required property var page
    readonly property int inset: page.host.wide ? 16 : 12
    clip: true
    leftMargin: inset
    rightMargin: inset
    boundsBehavior: Flickable.StopAtBounds
    spacing: 16
    topMargin: 8
    bottomMargin: 84
    // Adding days keeps the place in the list.
    model: page.days.filter(d => d.all_day.length || d.timed.length)
    property real keep: -1
    onModelChanged: if (keep >= 0) { contentY = keep; keep = -1 }
    C.ScrollBar.vertical: Bar {}
    delegate: ColumnLayout {
        id: d
        required property var modelData
        width: Math.min(a.width - 2 * a.inset, 860)
        spacing: 8
        Heading {
            text: d.modelData.date === a.page.today ? i18nc("Today, then the date", "Today, %1", U.longDay(U.day(d.modelData.date))) : U.longDay(U.day(d.modelData.date))
            color: d.modelData.date === a.page.today ? Theme.accent : Theme.inkStrong
            font.pixelSize: 16
        }
        Repeater { model: d.modelData.all_day.concat(d.modelData.timed); EventRow { required property var modelData; event: modelData; Layout.fillWidth: true; onClicked: a.page.host.showEvent(modelData) } }
    }
    footer: Item {
        width: a.width - 2 * a.inset
        height: foot.implicitHeight + 24
        ColumnLayout {
            id: foot
            y: 16
            width: Math.min(a.width - 2 * a.inset, 860)
            spacing: 12
            T { visible: a.count === 0; text: i18n("Nothing planned until %1.", U.longDay(U.add(a.page.range.from, a.page.range.count - 1))); wrapMode: Text.Wrap; Layout.fillWidth: true }
            Btn { objectName: "agenda-more"; visible: a.page.agendaDays < 98; text: i18n("Show two more weeks"); onClicked: { a.keep = a.contentY; a.page.agendaDays += 14 } }
        }
    }
}
