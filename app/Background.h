#pragma once
#include <QDBusMessage>
#include <QObject>
#include <QSettings>

// Reminders while the window is closed: with the person's yes, the app starts hidden with the
// session and stays alive without a window. The desktop decides through its Background portal.
class Background : public QObject
{
    Q_OBJECT
    Q_PROPERTY(bool enabled READ enabled NOTIFY changed)
    Q_PROPERTY(bool busy READ busy NOTIFY changed)
    Q_PROPERTY(QString error READ error NOTIFY changed)
public:
    explicit Background(QSettings *settings, QObject *parent = nullptr);
    bool enabled() const;
    bool busy() const { return m_busy; }
    QString error() const { return m_error; }
    Q_INVOKABLE void request(bool on);
    Q_INVOKABLE void quit();

Q_SIGNALS:
    void changed();

private Q_SLOTS:
    void response(uint code, const QVariantMap &results);

private:
    void apply(bool on, const QString &error = {});
    QSettings *m_settings;
    QString m_error;
    bool m_busy = false;
    bool m_wanted = false;
};
