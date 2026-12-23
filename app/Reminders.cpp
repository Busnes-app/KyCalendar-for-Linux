#include "Reminders.h"
#include "Backend.h"

#include <KLocalizedString>
#include <QDBusConnection>
#include <QDBusMessage>
#include <QDateTime>
#include <QJsonArray>
#include <QLocale>

namespace {
constexpr int kKept = 20; // the desktop holds at most this many; a new one replaces the oldest
const QString kService = QStringLiteral("org.freedesktop.portal.Desktop");
const QString kPath = QStringLiteral("/org/freedesktop/portal/desktop");
const QString kInterface = QStringLiteral("org.freedesktop.portal.Notification");

QString idOf(int i)
{
    return QStringLiteral("reminder-%1").arg(i);
}

void portal(const QString &method, const QVariantList &arguments)
{
    auto call = QDBusMessage::createMethodCall(kService, kPath, kInterface, method);
    call.setArguments(arguments);
    QDBusConnection::sessionBus().send(call);
}
}

Reminders::Reminders(Backend *backend, QObject *parent)
    : QObject(parent)
    , m_backend(backend)
{
    connect(&m_timer, &QTimer::timeout, this, &Reminders::check);
    m_timer.start(30 * 1000);
    connect(backend, &Backend::accountChanged, this, &Reminders::clear);
    QDBusConnection::sessionBus().connect(kService, kPath, kInterface, QStringLiteral("ActionInvoked"), this, SLOT(invoked(QString, QString, QVariantList)));
}

QString Reminders::text(const QVariantMap &alert)
{
    const auto start = alert[QStringLiteral("start")].toString();
    const auto place = alert[QStringLiteral("location")].toString();
    const bool task = alert[QStringLiteral("kind")] == QLatin1String("task");
    const QLocale locale;
    QString when;
    if (alert[QStringLiteral("all_day")].toBool()) {
        const auto date = locale.toString(QDate::fromString(start, Qt::ISODate), QLocale::ShortFormat);
        when = task ? i18n("Due %1", date) : i18n("All day, %1", date);
    } else if (!start.isEmpty()) {
        const auto at = QDateTime::fromString(start, Qt::ISODate).toLocalTime();
        const auto time = at.date() == QDate::currentDate() ? locale.toString(at.time(), QLocale::ShortFormat) : locale.toString(at, QLocale::ShortFormat);
        when = task ? i18n("Due %1", time) : i18n("Starts at %1", time);
    } else {
        when = i18n("Task reminder");
    }
    return place.isEmpty() ? when : i18nc("time, place", "%1, %2", when, place);
}

void Reminders::check()
{
    if (!m_backend->status()[QStringLiteral("signed_in")].toBool())
        return; // also while signing out, when the engine may still know the account
    const int lead = m_backend->setting(QStringLiteral("reminders/lead"), 10).toInt();
    m_backend->run(QStringLiteral("reminders"), {{QStringLiteral("lead"), lead}}, [this](const QJsonObject &a) {
        const auto alerts = a[QLatin1String("ok")].toArray();
        for (const auto &v : alerts) {
            const auto alert = v.toObject().toVariantMap();
            // A sample event must never look like a real appointment.
            const bool demo = m_backend->status()[QStringLiteral("demo")].toBool();
            show(alert[QStringLiteral("title")].toString(), demo ? i18n("Demo: %1", text(alert)) : text(alert));
        }
    });
}

void Reminders::show(const QString &title, const QString &words)
{
    // Counting goes on after a restart, so a new reminder does not take the place of a fresh one.
    const auto next = m_backend->setting(QStringLiteral("reminders/next"), 0).toInt() % kKept;
    m_backend->setSetting(QStringLiteral("reminders/next"), (next + 1) % kKept);
    portal(QStringLiteral("AddNotification"), {idOf(next), QVariantMap{
        {QStringLiteral("title"), title},
        {QStringLiteral("body"), words},
        {QStringLiteral("default-action"), QStringLiteral("open")}}});
}

void Reminders::invoked(const QString &id, const QString &action, const QVariantList &)
{
    if (id.startsWith(QLatin1String("reminder-")) && action == QLatin1String("open"))
        Q_EMIT opened();
}

// Takes the last account's reminders off the desktop, also those from before a restart.
void Reminders::clear()
{
    for (int i = 0; i < kKept; ++i)
        portal(QStringLiteral("RemoveNotification"), {idOf(i)});
}
