#pragma once
#include <QDateTime>
#include <QObject>
#include <QTimer>
#include <QVariant>
#include <optional>

class Backend;

// Asks the engine every half minute what came due and shows it through the desktop's notification
// portal. The app names each notification itself, so that it can take them all back.
class Reminders : public QObject
{
    Q_OBJECT
public:
    explicit Reminders(Backend *backend, QObject *parent = nullptr);
    void check();
    void show(const QString &title, const QString &words);
    // The event's own title, time and place: only for those who chose to see them, because a locked
    // screen shows notifications too.
    static QString text(const QVariantMap &alert);
    // What a reminder says otherwise: how soon, and nothing of what it is.
    static QString discreet(const QVariantMap &alert, const QDateTime &now);

Q_SIGNALS:
    void opened();

private Q_SLOTS:
    void invoked(const QString &id, const QString &action, const QVariantList &details);

private:
    void clear();
    bool open() const;
    Backend *m_backend;
    QTimer m_timer;
    int m_time = 0; // counts how often the account was closed: a reminder asked for before that is not shown
    std::optional<bool> m_open; // unknown until the app is ready
};
