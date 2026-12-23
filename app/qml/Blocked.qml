import QtQuick
import QtQuick.Layouts
import com.kysecurity.calendar

// Nothing can be opened: another copy of the app has the folder, or the disk gives an error. Signing in
// is not offered, because that would put a new copy in the place of the one that is there.
Item {
    objectName: "blocked"
    ColumnLayout {
        width: Math.min(400, parent.width - 48)
        anchors.centerIn: parent
        spacing: 20
        Image { source: "qrc:/appicon.svg"; sourceSize: Qt.size(176, 176); Layout.preferredWidth: 88; Layout.preferredHeight: 88; Layout.alignment: Qt.AlignHCenter }
        T { objectName: "blocked-text"; text: App.blocked; font.pixelSize: 16; horizontalAlignment: Text.AlignHCenter; wrapMode: Text.Wrap; Layout.fillWidth: true }
        Btn { objectName: "blocked-retry"; kind: "primary"; text: i18n("Try again"); Layout.fillWidth: true; implicitHeight: 48; onClicked: App.retry() }
    }
}
