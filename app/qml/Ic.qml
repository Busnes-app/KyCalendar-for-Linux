import QtQuick
import com.kysecurity.calendar

// One of the bundled line icons, drawn in a theme colour (IconProvider in Shell.cpp).
Image {
    property string name
    property int size: 20
    property color color: Theme.ink
    source: name ? "image://icon/" + name + "/" + color.toString().slice(-6) : ""
    sourceSize: Qt.size(size, size)
    width: size
    height: size
}
