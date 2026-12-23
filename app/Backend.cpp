#include "Backend.h"
#include "SecretStore.h"
#include "libkycalcore.h"

#include <KLocalizedString>
#include <QFile>
#include <QGuiApplication>
#include <QJSEngine>
#include <QJsonArray>
#include <QJsonDocument>
#include <QNetworkInformation>
#include <QPointer>
#include <QTimeZone>
#include <QUrl>

namespace {
constexpr int kSyncEveryMs = 5 * 60 * 1000;
constexpr int kRetryMs = 60 * 1000;
constexpr qint64 kMaxImport = 1 << 20; // the server's limit, checked again by the engine

QJsonObject failure(const QString &code, const QString &message)
{
    return {{QStringLiteral("error"), QJsonObject{{QStringLiteral("code"), code}, {QStringLiteral("message"), message}}}};
}

bool changesData(const QString &method)
{
    static const QStringList reads{QStringLiteral("view"), QStringLiteral("status"), QStringLiteral("tasks"), QStringLiteral("invitations"),
                                   QStringLiteral("event.edit"), QStringLiteral("reminders"), QStringLiteral("zone"), QStringLiteral("server.check"),
                                   QStringLiteral("leaving")};
    return !reads.contains(method);
}

bool queuesWork(const QString &method)
{
    return method.startsWith(QLatin1String("event.")) || method.startsWith(QLatin1String("task."));
}
}

Backend::Backend(const QString &dataDir, SecretStore *secrets, QSettings *settings, QObject *parent)
    : QObject(parent)
    , m_dataDir(dataDir)
    , m_secrets(secrets)
    , m_settings(settings)
{
    m_pool.setMaxThreadCount(4);
    m_syncTimer.setSingleShot(true);
    connect(&m_syncTimer, &QTimer::timeout, this, &Backend::sync);
}

Backend::~Backend()
{
    m_pool.waitForDone(2000);
}

QByteArray Backend::invoke(const QByteArray &method, const QByteArray &params)
{
    char *out = KyCalCall(const_cast<char *>(method.constData()), const_cast<char *>(params.constData()));
    QByteArray answer(out);
    KyCalFree(out);
    return answer;
}

void Backend::run(const QString &method, const QJsonObject &params, Done done)
{
    // done may hold a JavaScript function, which only this thread may touch, even to release it.
    // So it stays here and the worker gets a number.
    const auto id = ++m_lastCall;
    m_calls.insert(id, std::move(done));
    QPointer<Backend> self(this);
    m_pool.start([self, id, method, body = QJsonDocument(params).toJson(QJsonDocument::Compact)] {
        auto result = QJsonDocument::fromJson(invoke(method.toUtf8(), body)).object();
        if (!result.contains(QLatin1String("ok")) && !result.contains(QLatin1String("error")))
            result = failure(QStringLiteral("internal"), i18n("Something went wrong."));
        QMetaObject::invokeMethod(qApp, [self, id, result] {
            if (!self)
                return;
            if (const auto finished = self->m_calls.take(id))
                finished(result);
        }, Qt::QueuedConnection);
    });
}

// The engine takes the folder for this process before anything is read, the keyring too.
void Backend::open()
{
    m_zone = QTimeZone::systemTimeZoneId();
    run(QStringLiteral("init"), {{QStringLiteral("dir"), m_dataDir}, {QStringLiteral("zone"), QString::fromLatin1(m_zone)}}, [this](const QJsonObject &first) {
        if (!first.contains(QLatin1String("ok"))) {
            block(first);
            return;
        }
        m_status = m_signedOut = first[QLatin1String("ok")].toObject().toVariantMap();
        // Set while an account is being left: a sign-out cut short goes on now, and nobody is signed in again.
        const bool leaving = m_status.value(QStringLiteral("leaving")).toBool();
        m_signedOut[QStringLiteral("leaving")] = false;
        m_secrets->read([this, leaving](SecretStore::Result r, const QByteArray &secret) {
            m_keyring = r != SecretStore::Result::Unavailable;
            const auto kept = QJsonDocument::fromJson(secret).object();
            if (r != SecretStore::Result::Ok || kept.isEmpty()) {
                if (leaving && m_keyring) {
                    depart(true);
                    return;
                }
                m_ready = true;
                Q_EMIT statusChanged();
                if (leaving)
                    Q_EMIT trouble(i18n("Signing out has not finished, because the keyring does not answer. The app tries again when it starts."));
                return;
            }
            run(QStringLiteral("resume"), {{QStringLiteral("secret"), kept}}, [this, leaving](const QJsonObject &a) {
                if (leaving) {
                    depart(true);
                    return;
                }
                if (a[QLatin1String("error")].toObject()[QLatin1String("code")] == QLatin1String("store")) {
                    // The copy is there and does not open just now. Signing in would put another in its place.
                    block(a);
                    return;
                }
                m_ready = true;
                if (a.contains(QLatin1String("ok"))) {
                    setStatus(a[QLatin1String("ok")].toObject(), true);
                    sync();
                } else {
                    Q_EMIT statusChanged();
                }
            });
        });
    });
}

void Backend::block(const QJsonObject &answer)
{
    m_blocked = answer[QLatin1String("error")].toObject()[QLatin1String("message")].toString();
    m_ready = true;
    Q_EMIT statusChanged();
}

void Backend::retry()
{
    if (m_blocked.isEmpty())
        return;
    m_blocked.clear();
    m_ready = false;
    Q_EMIT statusChanged();
    open();
}

void Backend::start()
{
    open();
    connect(qGuiApp, &QGuiApplication::applicationStateChanged, this, [this](Qt::ApplicationState s) {
        if (s == Qt::ApplicationActive) {
            checkZone();
            if (m_status[QStringLiteral("signed_in")].toBool())
                sync();
        }
    });
    if (QNetworkInformation::loadDefaultBackend()) {
        connect(QNetworkInformation::instance(), &QNetworkInformation::reachabilityChanged, this, [this](QNetworkInformation::Reachability r) {
            if (r == QNetworkInformation::Reachability::Online && m_status[QStringLiteral("signed_in")].toBool())
                sync();
        });
    }
}

// A phone travels: events move to the new time zone without a restart.
void Backend::checkZone()
{
    const auto zone = QTimeZone::systemTimeZoneId();
    if (zone == m_zone)
        return;
    m_zone = zone;
    run(QStringLiteral("zone"), {{QStringLiteral("zone"), QString::fromLatin1(zone)}}, [this](const QJsonObject &) { refresh(true); });
}

void Backend::refresh(bool dataChanged)
{
    run(QStringLiteral("status"), {}, [this, dataChanged](const QJsonObject &a) {
        if (m_ready) // while an account is being left, the engine may still answer for it
            setStatus(a[QLatin1String("ok")].toObject(), dataChanged);
    });
}

// Forgets the account on this side: its answers still on their way, its status and its choices.
// Nothing is shown until arrive().
void Backend::leaveAccount()
{
    m_calls.clear();
    m_syncTimer.stop();
    m_syncing = m_syncAgain = false;
    m_syncError.clear();
    m_settings->remove(QStringLiteral("calendar/last"));
    m_status = m_signedOut;
    m_ready = false;
    ++m_account;
    Q_EMIT statusChanged();
    Q_EMIT accountChanged();
    Q_EMIT syncingChanged();
}

void Backend::arrive()
{
    m_ready = true;
    Q_EMIT statusChanged();
    refresh(true);
}

void Backend::setStatus(const QJsonObject &status, bool dataChanged)
{
    if (const auto map = status.toVariantMap(); map != m_status) {
        m_status = map;
        Q_EMIT statusChanged();
    }
    if (dataChanged) {
        ++m_revision;
        Q_EMIT revisionChanged();
    }
}

void Backend::answer(const QJSValue &done, const QJsonObject &result)
{
    auto *js = qjsEngine(this);
    if (!done.isCallable() || !js)
        return;
    const bool ok = result.contains(QLatin1String("ok"));
    const auto value = [js](const QJsonValue &v) { return js->toScriptValue(v.toVariant()); };
    const auto r = done.call({ok ? value(result[QLatin1String("ok")]) : QJSValue(QJSValue::NullValue),
                              ok ? QJSValue(QJSValue::NullValue) : value(result[QLatin1String("error")])});
    if (r.isError())
        qWarning() << "callback failed:" << r.toString() << r.property(QStringLiteral("lineNumber")).toInt();
}

void Backend::call(const QString &method, const QVariantMap &params, const QJSValue &done)
{
    // The account's own calls carry the session secret: they are made here and never by the interface.
    static const QStringList own{QStringLiteral("init"), QStringLiteral("resume"), QStringLiteral("signin"), QStringLiteral("signout"), QStringLiteral("memory_only"),
                                 QStringLiteral("leaving")};
    if (own.contains(method)) {
        answer(done, failure(QStringLiteral("internal"), i18n("Something went wrong.")));
        return;
    }
    run(method, QJsonObject::fromVariantMap(params), [this, method, done](const QJsonObject &a) {
        if (done.isCallable())
            answer(done, a);
        else
            complain(a); // nobody else hears of it
        if (!changesData(method) || !a.contains(QLatin1String("ok")))
            return;
        refresh(true);
        if (queuesWork(method))
            sync();
    });
}

void Backend::signIn(const QString &origin, const QString &username, const QString &password, const QString &newPassword, const QJSValue &done)
{
    const QJsonObject p{{QStringLiteral("origin"), origin},     {QStringLiteral("username"), username},
                        {QStringLiteral("password"), password}, {QStringLiteral("new_password"), newPassword},
                        {QStringLiteral("persist"), m_keyring}};
    run(QStringLiteral("signin"), p, [this, done](const QJsonObject &a) {
        if (!a.contains(QLatin1String("ok"))) {
            answer(done, a);
            return;
        }
        answer(done, {{QStringLiteral("ok"), QJsonObject{}}});
        const auto ok = a[QLatin1String("ok")].toObject();
        const bool changed = ok[QLatin1String("changed")].toBool();
        if (changed)
            leaveAccount();
        const auto finish = [this] {
            arrive();
            sync();
        };
        if (!m_keyring) {
            finish();
            return;
        }
        const auto secret = QJsonDocument(ok[QLatin1String("secret")].toObject()).toJson(QJsonDocument::Compact);
        m_secrets->write(secret, [this, finish, changed](SecretStore::Result r) {
            if (r == SecretStore::Result::Ok) {
                run(QStringLiteral("leaving"), {{QStringLiteral("on"), false}}, [finish](const QJsonObject &) { finish(); });
                return;
            }
            if (!changed) {
                // The keyring still has the key of the copy on this device, so that and what waits in it stay.
                finish();
                Q_EMIT trouble(i18n("You are signed in, but the keyring did not take the new sign-in. The app may ask for it again when it starts. Your changes stay on this device."));
                return;
            }
            // The keyring refused, or gave no answer and may still take it: take it back, keep nothing on
            // disk, and the status says so. The note makes the next start go on when this one cannot.
            m_keyring = false;
            run(QStringLiteral("leaving"), {{QStringLiteral("on"), true}}, [this, finish](const QJsonObject &) {
                m_secrets->remove([this](SecretStore::Result gone) {
                    if (gone != SecretStore::Result::Unavailable)
                        run(QStringLiteral("leaving"), {{QStringLiteral("on"), false}}, [](const QJsonObject &) {});
                });
                run(QStringLiteral("memory_only"), {}, [this, finish](const QJsonObject &kept) {
                    finish();
                    complain(kept);
                });
            });
        });
    });
}

void Backend::signOut()
{
    if (m_departing)
        return;
    const bool real = !m_status[QStringLiteral("demo")].toBool() && m_keyring;
    if (!real) {
        depart(false);
        return;
    }
    // The note comes first: only when it is on the disk is anything of the account touched.
    m_departing = true;
    run(QStringLiteral("leaving"), {{QStringLiteral("on"), true}}, [this](const QJsonObject &a) {
        m_departing = false;
        if (a.contains(QLatin1String("ok")))
            depart(true);
        else
            complain(a);
    });
}

// Leaves the account: the window first, then the server's session and the copy, then the keyring.
void Backend::depart(bool real)
{
    const bool demo = m_status[QStringLiteral("demo")].toBool();
    leaveAccount();
    run(QStringLiteral("signout"), {}, [this, real, demo](const QJsonObject &a) {
        if (!a.contains(QLatin1String("ok"))) { // the copy is still there; the note stays, so the next start goes on
            arrive();
            complain(a);
            return;
        }
        const bool told = demo || a[QLatin1String("ok")].toObject()[QLatin1String("server_session_ended")].toBool();
        const auto also = told ? QString() : i18n("Signed out on this device. The server could not be told, so the session there ends later by itself.");
        if (!real) {
            arrive();
            if (!also.isEmpty())
                Q_EMIT trouble(also);
            return;
        }
        // Nobody signs in before the keyring has answered.
        m_secrets->remove([this, also](SecretStore::Result r) {
            if (r == SecretStore::Result::Unavailable) {
                arrive();
                Q_EMIT trouble(i18n("Signed out, but the keyring did not delete the sign-in. The app tries again when it starts."));
                return;
            }
            finishLeaving(also);
        });
    });
}

void Backend::finishLeaving(const QString &also)
{
    run(QStringLiteral("leaving"), {{QStringLiteral("on"), false}}, [this, also](const QJsonObject &a) {
        arrive();
        complain(a);
        if (a.contains(QLatin1String("ok")) && !also.isEmpty())
            Q_EMIT trouble(also);
    });
}

void Backend::complain(const QJsonObject &answer)
{
    if (const auto error = answer[QLatin1String("error")].toObject(); !error.isEmpty())
        Q_EMIT trouble(error[QLatin1String("message")].toString());
}

void Backend::startDemo()
{
    run(QStringLiteral("demo"), {}, [this](const QJsonObject &a) {
        if (a.contains(QLatin1String("ok")))
            setStatus(a[QLatin1String("ok")].toObject(), true);
        complain(a);
    });
}

void Backend::sync()
{
    if (m_status[QStringLiteral("demo")].toBool())
        return;
    if (m_syncing) {
        m_syncAgain = true;
        return;
    }
    m_syncing = true;
    Q_EMIT syncingChanged();
    run(QStringLiteral("sync"), {}, [this](const QJsonObject &a) {
        m_syncing = false;
        const auto error = a[QLatin1String("error")].toObject();
        const auto code = error[QLatin1String("code")].toString();
        // Offline and an ended session have their own notices.
        m_syncError = code == QLatin1String("offline") || code == QLatin1String("signed_out") ? QString() : error[QLatin1String("message")].toString();
        Q_EMIT syncingChanged();
        refresh(true);
        if (code == QLatin1String("signed_out"))
            return;
        if (std::exchange(m_syncAgain, false))
            sync();
        else // sooner while something waits to be sent
            m_syncTimer.start(error.isEmpty() && a[QLatin1String("ok")].toObject()[QLatin1String("pending")].toInt() == 0 ? kSyncEveryMs : kRetryMs);
    });
}

void Backend::importCsv(const QString &calendar, const QUrl &file, bool dayFirst, const QJSValue &done)
{
    QFile f(file.toLocalFile());
    if (!f.open(QIODevice::ReadOnly)) {
        answer(done, failure(QStringLiteral("file"), i18n("The file could not be opened.")));
        return;
    }
    const auto data = f.read(kMaxImport + 1);
    if (data.size() > kMaxImport) {
        answer(done, failure(QStringLiteral("too_large"), i18n("The file is too large; the limit is 1 MiB.")));
        return;
    }
    call(QStringLiteral("calendar.import"),
         {{QStringLiteral("id"), calendar}, {QStringLiteral("data"), QString::fromLatin1(data.toBase64())}, {QStringLiteral("day_first"), dayFirst}}, done);
}

QVariant Backend::setting(const QString &key, const QVariant &fallback) const
{
    auto v = m_settings->value(key, fallback);
    if (fallback.isValid()) // an ini file holds text; give back the type the caller asked with
        v.convert(fallback.metaType());
    return v;
}

void Backend::setSetting(const QString &key, const QVariant &value)
{
    m_settings->setValue(key, value);
    Q_EMIT settingChanged(key);
}
