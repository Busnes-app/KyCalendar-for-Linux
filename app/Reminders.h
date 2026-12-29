#pragma once
#include <QDateTime>
#include <QHash>
#include <QObject>
#include <QSet>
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
    // retryMs: how long until a desktop that did not take a reminder back is asked again.
    explicit Reminders(Backend *backend, QObject *parent = nullptr, int retryMs = 30000);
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
    void takeBack();
    void keepOwed();
    void send(int i, const QString &method, const QVariantList &arguments);
    bool open() const;
    Backend *m_backend;
    QTimer m_timer;
    QTimer m_retry;
    QSet<int> m_owed; // the places on the desktop that must be empty and may not be: also a setting
    QHash<int, int> m_asked; // the newest unanswered request about a place
    int m_turn = 0;
    int m_time = 0; // counts how often the account was closed: a reminder asked for before that is not shown
    std::optional<bool> m_open; // unknown until the app is ready
};
