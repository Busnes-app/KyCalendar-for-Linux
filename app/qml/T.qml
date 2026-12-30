import QtQuick
import com.kysecurity.calendar

Text {
    color: Theme.ink
    font.family: "Space Grotesk"
    font.pixelSize: 15
    textFormat: Text.PlainText
    elide: wrapMode === Text.NoWrap ? Text.ElideRight : Text.ElideNone
    verticalAlignment: Text.AlignVCenter
}
