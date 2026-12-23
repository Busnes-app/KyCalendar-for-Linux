#pragma once
#include <QObject>
#include <QTimer>
#include <QVariant>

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
    static QString text(const QVariantMap &alert);

Q_SIGNALS:
    void opened();

private Q_SLOTS:
    void invoked(const QString &id, const QString &action, const QVariantList &details);

private:
    void clear();
    Backend *m_backend;
    QTimer m_timer;
};
