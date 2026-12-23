#pragma once
#include <QColor>
#include <QJsonObject>
#include <QObject>
#include <QSettings>
#include <QVariantList>

// The suite's theme pairs (themes.json, generated from ky-ui) and the one in use. Mode "system"
// follows the desktop's light or dark setting.
class Theme : public QObject
{
    Q_OBJECT
    Q_PROPERTY(bool dark READ dark NOTIFY changed)
    Q_PROPERTY(QString pair READ pair WRITE setPair NOTIFY changed)
    Q_PROPERTY(QString mode READ mode WRITE setMode NOTIFY changed)
    Q_PROPERTY(QVariantList pairs READ pairs CONSTANT)
#define KY_COLOR(name) Q_PROPERTY(QColor name READ name NOTIFY changed)
    KY_COLOR(bg) KY_COLOR(panel) KY_COLOR(panelHover) KY_COLOR(ink) KY_COLOR(inkStrong) KY_COLOR(inkMuted)
    KY_COLOR(accent) KY_COLOR(accentSoft) KY_COLOR(line) KY_COLOR(lineStrong) KY_COLOR(sidebar)
    KY_COLOR(buttonText) KY_COLOR(danger) KY_COLOR(success) KY_COLOR(warning)
#undef KY_COLOR
public:
    explicit Theme(QSettings *settings, QObject *parent = nullptr);

    bool dark() const { return m_dark; }
    QString pair() const { return m_pair; }
    QString mode() const { return m_mode; }
    QVariantList pairs() const { return m_pairs; }
    void setPair(const QString &id);
    void setMode(const QString &mode);

    // A calendar's colour as a block: tinted towards the panel, with a text colour that keeps at
    // least 4.5:1 on it.
    Q_INVOKABLE QColor block(const QColor &calendar, bool isDark = false) const; // isDark: only so a binding notices a new theme
    Q_INVOKABLE QColor blockText(const QColor &calendar, bool isDark = false) const;

#define KY_COLOR(name) QColor name() const { return QColor(m_colors[QLatin1String(#name)].toString()); }
    KY_COLOR(bg) KY_COLOR(panel) KY_COLOR(panelHover) KY_COLOR(ink) KY_COLOR(inkStrong) KY_COLOR(inkMuted)
    KY_COLOR(accent) KY_COLOR(accentSoft) KY_COLOR(line) KY_COLOR(lineStrong) KY_COLOR(sidebar)
    KY_COLOR(buttonText) KY_COLOR(danger) KY_COLOR(success) KY_COLOR(warning)
#undef KY_COLOR

Q_SIGNALS:
    void changed();

private:
    void refresh();
    QSettings *m_settings;
    QJsonObject m_catalog;
    QJsonObject m_colors;
    QVariantList m_pairs;
    QString m_pair;
    QString m_mode;
    bool m_dark = false;
};
