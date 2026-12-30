import QtQuick
import QtQuick.Controls.Basic as C
import com.kysecurity.calendar

C.ScrollBar {
    id: b
    policy: size < 1 ? C.ScrollBar.AsNeeded : C.ScrollBar.AlwaysOff
    contentItem: Rectangle { implicitWidth: 6; implicitHeight: 6; radius: 3; color: Theme.lineStrong; opacity: b.active ? 0.8 : 0; Behavior on opacity { NumberAnimation { duration: 200 } } }
}
