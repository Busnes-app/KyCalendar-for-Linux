import QtQuick
import QtQuick.Layouts
import com.kysecurity.calendar

// How every app of the suite ends: the legal links, then the line below them.
ColumnLayout {
    id: l
    spacing: 0
    Layout.fillWidth: true
    component Link: Btn { kind: "quiet";}
    RowLayout {
        visible: Brand.eula
        Layout.alignment: Qt.AlignHCenter
        spacing: 0
        Link { objectName: "legal-eula"; text: i18n("EULA"); onClicked: Qt.openUrlExternally(Brand.eula) }
        T { text: "·"; color: Theme.inkMuted }
        Link { objectName: "legal-privacy"; text: i18n("Privacy Policy"); onClicked: Qt.openUrlExternally(Brand.privacy) }
    }
    T {
        objectName: "operator-line"
        text: Brand.operatorLine
        color: Theme.inkMuted
        font.pixelSize: 13
        horizontalAlignment: Text.AlignHCenter
        wrapMode: Text.Wrap
        Layout.fillWidth: true
    }
}
