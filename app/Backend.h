#pragma once
#include <QHash>
#include <QJSValue>
#include <QJsonObject>
#include <QObject>
#include <QSettings>
#include <QThreadPool>
#include <QTimer>
#include <QVariantMap>
#include <functional>

class SecretStore;

// The QML side's one door to the engine. Every engine call runs on a worker thread and answers
// on this one. The session secret passes through here to the keyring and is never given to QML.
class Backend : public QObject
{
    Q_OBJECT
    Q_PROPERTY(QVariantMap status READ status NOTIFY statusChanged)
    Q_PROPERTY(bool ready READ ready NOTIFY statusChanged)
    // Another number for each account, so that what shows one is made anew for the next.
    Q_PROPERTY(int account READ account NOTIFY accountChanged)
    Q_PROPERTY(bool syncing READ syncing NOTIFY syncingChanged)
    // Counts changes to the data, so a view knows when to read again.
    Q_PROPERTY(int revision READ revision NOTIFY revisionChanged)
    Q_PROPERTY(QString syncError READ syncError NOTIFY syncingChanged)
    // Why nothing can be opened on this device: another copy of the app runs, or the disk gives an error.
    Q_PROPERTY(QString blocked READ blocked NOTIFY statusChanged)
public:
    using Done = std::function<void(const QJsonObject &answer)>;

    Backend(const QString &dataDir, SecretStore *secrets, QSettings *settings, QObject *parent = nullptr);
    ~Backend() override;

    QVariantMap status() const { return m_status; }
    bool ready() const { return m_ready; }
    int account() const { return m_account; }
    bool syncing() const { return m_syncing; }
    int revision() const { return m_revision; }
    QString syncError() const { return m_syncError; }
    QString blocked() const { return m_blocked; }

    // A file outside the data folder that this app ID locks too. Set before start().
    void setLock(const QString &path) { m_lock = path; }
    void start();
    Q_INVOKABLE void retry(); // after blocked
    // Runs one engine method off this thread; done gets {"ok": …} or {"error": …}.
    void run(const QString &method, const QJsonObject &params, Done done);

    // done(ok, error): exactly one of them is set.
    Q_INVOKABLE void call(const QString &method, const QVariantMap &params, const QJSValue &done);
    Q_INVOKABLE void signIn(const QString &origin, const QString &username, const QString &password, const QString &newPassword, const QJSValue &done);
    Q_INVOKABLE void signOut();
    Q_INVOKABLE void startDemo();
    Q_INVOKABLE void sync();
    Q_INVOKABLE void importCsv(const QString &calendar, const QUrl &file, bool dayFirst, const QJSValue &done);

    Q_INVOKABLE QVariant setting(const QString &key, const QVariant &fallback) const;
    Q_INVOKABLE void setSetting(const QString &key, const QVariant &value);

Q_SIGNALS:
    void statusChanged();
    void accountChanged();
    // Something the person must know that no page is left to say.
    void trouble(const QString &message);
    void syncingChanged();
    void revisionChanged();
    void settingChanged(const QString &key);

private:
    void open();
    void block(const QJsonObject &answer, std::function<void()> again = {});
    void keep(const QByteArray &secret);
    void finishArriving();
    void takeBack();
    void inMemory();
    void settled();
    void keepRefusal();
    void leaveAccount();
    void depart(bool real);
    void finishLeaving(const QString &also);
    void arrive();
    void refresh(bool dataChanged);
    void setStatus(const QJsonObject &status, bool dataChanged);
    void answer(const QJSValue &done, const QJsonObject &result);
    void complain(const QJsonObject &answer);
    void checkZone();
    static QByteArray invoke(const QByteArray &method, const QByteArray &params);

    QString m_dataDir;
    QString m_lock;
    SecretStore *m_secrets;
    QSettings *m_settings;
    QThreadPool m_pool;
    QHash<quint64, Done> m_calls;
    quint64 m_lastCall = 0;
    QTimer m_syncTimer;
    QVariantMap m_status;
    QVariantMap m_signedOut;
    QString m_syncError;
    QString m_blocked;
    std::function<void()> m_again; // what retry() does; empty: start from the beginning
    QByteArray m_zone;
    int m_revision = 0;
    int m_account = 0;
    int m_session = 0; // counts sign-ins and departures: what was asked for an older one is dropped
    bool m_ready = false;
    bool m_syncing = false;
    bool m_syncAgain = false;
    bool m_keyring = false;
    bool m_departing = false;
    bool m_refusing = false;
};
