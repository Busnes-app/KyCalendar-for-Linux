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
    // An ended session closes the account. What is still on the desktop from before a restart goes too.
    connect(backend, &Backend::statusChanged, this, [this] {
        if (!m_backend->ready())
            return;
        const bool now = open();
        if (std::exchange(m_open, now) != now && !now)
            clear();
    });
    connect(backend, &Backend::settingChanged, this, [this](const QString &key) {
        if (key == QLatin1String("reminders/details") && !m_backend->setting(key, false).toBool())
            clear(); // those on the desktop still name what they are about
    });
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

QString Reminders::discreet(const QVariantMap &alert, const QDateTime &now)
{
    const bool task = alert[QStringLiteral("kind")] == QLatin1String("task");
    const auto start = alert[QStringLiteral("start")].toString();
    if (start.isEmpty())
        return i18n("Task reminder");
    if (alert[QStringLiteral("all_day")].toBool()) {
        const auto days = now.date().daysTo(QDate::fromString(start, Qt::ISODate));
        if (days < 0)
            return task ? i18n("Task overdue") : i18n("Event today");
        if (days == 0)
            return task ? i18n("Task due today") : i18n("Event today");
        return task ? i18np("Task due tomorrow", "Task due in %1 days", int(days)) : i18np("Event tomorrow", "Event in %1 days", int(days));
    }
    const auto minutes = qRound(now.secsTo(QDateTime::fromString(start, Qt::ISODate)) / 60.0);
    if (minutes < 0)
        return task ? i18n("Task overdue") : i18n("Event has started");
    if (minutes == 0)
        return task ? i18n("Task due now") : i18n("Event now");
    if (minutes < 60)
        return task ? i18np("Task due in one minute", "Task due in %1 minutes", minutes) : i18np("Event in one minute", "Event in %1 minutes", minutes);
    if (minutes < 24 * 60)
        return task ? i18np("Task due in one hour", "Task due in %1 hours", qRound(minutes / 60.0)) : i18np("Event in one hour", "Event in %1 hours", qRound(minutes / 60.0));
    const int days = qRound(minutes / (24 * 60.0));
    return task ? i18np("Task due in one day", "Task due in %1 days", days) : i18np("Event in one day", "Event in %1 days", days);
}

bool Reminders::open() const
{
    const auto status = m_backend->status();
    return m_backend->ready() && m_backend->blocked().isEmpty() && status[QStringLiteral("signed_in")].toBool() && !status[QStringLiteral("expired")].toBool();
}

void Reminders::check()
{
    if (!open())
        return; // also while signing out, when the engine may still know the account
    const int lead = m_backend->setting(QStringLiteral("reminders/lead"), 10).toInt();
    m_backend->run(QStringLiteral("reminders"), {{QStringLiteral("lead"), lead}}, [this, of = m_time](const QJsonObject &a) {
        if (of != m_time || !open())
            return;
        const auto alerts = a[QLatin1String("ok")].toArray();
        for (const auto &v : alerts) {
            const auto alert = v.toObject().toVariantMap();
            // A sample event must never look like a real appointment.
            const bool demo = m_backend->status()[QStringLiteral("demo")].toBool();
            const bool details = m_backend->setting(QStringLiteral("reminders/details"), false).toBool();
            const auto title = details ? alert[QStringLiteral("title")].toString() : discreet(alert, QDateTime::currentDateTime());
            const auto words = details ? text(alert) : QString();
            show(demo && !details ? i18n("Demo: %1", title) : title, demo && details ? i18n("Demo: %1", words) : words);
        }
    });
}

void Reminders::show(const QString &title, const QString &words)
{
    // Counting goes on after a restart, so a new reminder does not take the place of a fresh one.
    const auto next = m_backend->setting(QStringLiteral("reminders/next"), 0).toInt() % kKept;
    m_backend->setSetting(QStringLiteral("reminders/next"), (next + 1) % kKept);
    QVariantMap note{{QStringLiteral("title"), title}, {QStringLiteral("default-action"), QStringLiteral("open")}};
    if (!words.isEmpty())
        note[QStringLiteral("body")] = words;
    portal(QStringLiteral("AddNotification"), {idOf(next), note});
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
