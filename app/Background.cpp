#include "Background.h"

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

Background::Background(QSettings *settings, QObject *parent)
    : QObject(parent)
    , m_settings(settings)
{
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

    auto bus = QDBusConnection::sessionBus();
    // The answer's address is known beforehand, so it cannot arrive before we listen.
    const auto token = QStringLiteral("kycalendar%1").arg(QRandomGenerator::global()->generate());
    const auto path = QStringLiteral("/org/freedesktop/portal/desktop/request/%1/%2").arg(bus.baseService().mid(1).replace(QLatin1Char('.'), QLatin1Char('_')), token);
    bus.connect(kService, path, QStringLiteral("org.freedesktop.portal.Request"), QStringLiteral("Response"), this, SLOT(response(uint, QVariantMap)));

    auto call = QDBusMessage::createMethodCall(kService, QStringLiteral("/org/freedesktop/portal/desktop"),
                                               QStringLiteral("org.freedesktop.portal.Background"), QStringLiteral("RequestBackground"));
    call << QString()
         << QVariantMap{{QStringLiteral("handle_token"), token},
                        {QStringLiteral("reason"), i18n("Remind you of events while the window is closed.")},
                        {QStringLiteral("autostart"), on},
                        {QStringLiteral("dbus-activatable"), false},
                        {QStringLiteral("commandline"), QStringList{QStringLiteral("kycalendar"), QStringLiteral("--background")}}};
    auto *watcher = new QDBusPendingCallWatcher(bus.asyncCall(call), this);
    connect(watcher, &QDBusPendingCallWatcher::finished, this, [this](QDBusPendingCallWatcher *w) {
        w->deleteLater();
        if (QDBusPendingReply<QDBusObjectPath>(*w).isError()) // no portal: turning it off still works
            apply(false, m_wanted ? i18n("This desktop does not let apps run in the background.") : QString());
    });
}

void Background::response(uint code, const QVariantMap &results)
{
    const bool granted = code == 0 && results.value(QStringLiteral("background")).toBool();
    if (m_wanted && !granted)
        apply(false, i18n("The desktop did not allow it. You can allow it in the system settings."));
    else
        apply(m_wanted);
}

void Background::apply(bool on, const QString &error)
{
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
