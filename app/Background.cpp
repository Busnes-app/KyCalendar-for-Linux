#include "Background.h"
#include "Brand.h"

#include <KLocalizedString>
#include <QDBusConnection>
#include <QDBusObjectPath>
#include <QDBusPendingCallWatcher>
#include <QDBusPendingReply>
#include <QGuiApplication>
#include <QRandomGenerator>

namespace {
const QString kService = QStringLiteral("org.freedesktop.portal.Desktop");
const QString kKey = QStringLiteral("reminders/background");
}

Background::Background(QSettings *settings, QObject *parent, int answerMs)
    : QObject(parent)
    , m_settings(settings)
{
    m_deadline.setSingleShot(true);
    m_deadline.setInterval(answerMs);
    // The switch goes back and can be used again. A late answer to this request still counts.
    connect(&m_deadline, &QTimer::timeout, this, [this] {
        apply(m_wanted ? enabled() : false, m_wanted ? i18n("The desktop did not answer. Try again.") : QString());
    });
    QGuiApplication::setQuitOnLastWindowClosed(!enabled());
}

bool Background::enabled() const
{
    return m_settings->value(kKey, false).toBool();
}

void Background::request(bool on)
{
    if (m_busy)
        return;
    m_busy = true;
    m_wanted = on;
    m_error.clear();
    Q_EMIT changed();

    forget();
    m_deadline.start();
    auto bus = QDBusConnection::sessionBus();
    // The answer's address is known beforehand, so it cannot arrive before we listen.
    const auto token = QStringLiteral("kycalendar%1").arg(QRandomGenerator::global()->generate());
    m_path = QStringLiteral("/org/freedesktop/portal/desktop/request/%1/%2").arg(bus.baseService().mid(1).replace(QLatin1Char('.'), QLatin1Char('_')), token);
    bus.connect(kService, m_path, QStringLiteral("org.freedesktop.portal.Request"), QStringLiteral("Response"), this, SLOT(response(uint, QVariantMap)));

    auto call = QDBusMessage::createMethodCall(kService, QStringLiteral("/org/freedesktop/portal/desktop"),
                                               QStringLiteral("org.freedesktop.portal.Background"), QStringLiteral("RequestBackground"));
    call << QString()
         << QVariantMap{{QStringLiteral("handle_token"), token},
                        {QStringLiteral("reason"), i18n("Remind you of events while the window is closed.")},
                        {QStringLiteral("autostart"), on},
                        {QStringLiteral("dbus-activatable"), false},
                        {QStringLiteral("commandline"), QStringList{QString::fromLatin1(kExecutable), QStringLiteral("--background")}}};
    auto *watcher = new QDBusPendingCallWatcher(bus.asyncCall(call), this);
    connect(watcher, &QDBusPendingCallWatcher::finished, this, [this, path = m_path](QDBusPendingCallWatcher *w) {
        w->deleteLater();
        if (path == m_path && QDBusPendingReply<QDBusObjectPath>(*w).isError()) // no portal: turning it off still works
            apply(false, m_wanted ? i18n("This desktop does not let apps run in the background.") : QString());
    });
}

// Stops listening for the answer to the last request: only the newest one counts.
void Background::forget()
{
    if (!m_path.isEmpty())
        QDBusConnection::sessionBus().disconnect(kService, m_path, QStringLiteral("org.freedesktop.portal.Request"), QStringLiteral("Response"), this, SLOT(response(uint, QVariantMap)));
    m_path.clear();
}

void Background::response(uint code, const QVariantMap &results)
{
    forget();
    const bool granted = code == 0 && results.value(QStringLiteral("background")).toBool();
    if (m_wanted && !granted)
        apply(false, i18n("The desktop did not allow it. You can allow it in the system settings."));
    else
        apply(m_wanted);
}

void Background::apply(bool on, const QString &error)
{
    m_deadline.stop();
    m_busy = false;
    m_error = error;
    m_settings->setValue(kKey, on);
    QGuiApplication::setQuitOnLastWindowClosed(!on);
    Q_EMIT changed();
}

void Background::quit()
{
    QGuiApplication::quit();
}
