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
                                   QStringLiteral("leaving"),    QStringLiteral("refusal")};
    return !reads.contains(method);
}

QString codeOf(const QJsonObject &answer)
{
    return answer[QLatin1String("error")].toObject()[QLatin1String("code")].toString();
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
    run(QStringLiteral("init"), {{QStringLiteral("dir"), m_dataDir}, {QStringLiteral("lock"), m_lock}, {QStringLiteral("zone"), QString::fromLatin1(m_zone)}}, [this](const QJsonObject &first) {
        if (!first.contains(QLatin1String("ok"))) {
            block(first);
            return;
        }
        m_status = m_signedOut = first[QLatin1String("ok")].toObject().toVariantMap();
        // There is a note about an account that was being left or had not arrived. Which one that is, the engine
        // says when it sees the secret; without a secret there is nothing to keep.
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
                    Q_EMIT trouble(i18n("The last sign-in or sign-out has not finished, because the keyring does not answer. The app tries again when it starts."));
                return;
            }
            run(QStringLiteral("resume"), {{QStringLiteral("secret"), kept}}, [this, leaving](const QJsonObject &a) {
                const auto code = codeOf(a);
                if (a[QLatin1String("ok")].toObject()[QLatin1String("leaving")].toBool() || (leaving && code == QLatin1String("signed_out"))) {
                    depart(true);
                    return;
                }
                if (!code.isEmpty() && code != QLatin1String("signed_out")) {
                    // The copy is there and does not open just now, or not with this version. Signing in would put
                    // another in its place.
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

// Nothing opens, for the reason in answer, until again has gone well.
void Backend::block(const QJsonObject &answer, std::function<void()> again)
{
    m_again = std::move(again);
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
    if (const auto again = std::exchange(m_again, {}))
        again();
    else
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
        if (m_ready && m_blocked.isEmpty()) // while an account is being left, the engine may still answer for it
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
    m_ready = m_refusing = false;
    ++m_account;
    ++m_session;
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
    if (m_status[QStringLiteral("lost")].toBool())
        keepRefusal();
}

// The server ended the session and the disk cannot keep that: the keyring does, so that the next start does not
// open the calendar. When it cannot either, the next look at the status tries again.
void Backend::keepRefusal()
{
    if (m_refusing || !m_keyring)
        return;
    m_refusing = true;
    run(QStringLiteral("refusal"), {}, [this, of = m_session](const QJsonObject &a) {
        if (of != m_session)
            return; // somebody signed in meanwhile, and the keyring has theirs or gets it
        if (!a.contains(QLatin1String("ok"))) {
            m_refusing = false;
            return;
        }
        m_secrets->write(QJsonDocument(a[QLatin1String("ok")].toObject()).toJson(QJsonDocument::Compact), [this, of](SecretStore::Result r) {
            if (of == m_session)
                m_refusing = r == SecretStore::Result::Ok;
        });
    });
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
                                 QStringLiteral("leaving"), QStringLiteral("refusal")};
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
        answer(done, a.contains(QLatin1String("ok")) ? QJsonObject{{QStringLiteral("ok"), QJsonObject{}}} : a);
        if (codeOf(a) == QLatin1String("unfinished")) { // the account before is half gone: the next start goes on
            leaveAccount();
            block(a);
        }
        if (!a.contains(QLatin1String("ok")))
            return;
        const auto ok = a[QLatin1String("ok")].toObject();
        const auto secret = QJsonDocument(ok[QLatin1String("secret")].toObject()).toJson(QJsonDocument::Compact);
        if (ok[QLatin1String("changed")].toBool()) {
            leaveAccount();
            if (m_keyring)
                keep(secret);
            else
                settled();
            return;
        }
        ++m_session;
        m_refusing = false;
        settled();
        if (!m_keyring)
            return;
        // The keyring still has the key of the copy on this device, so that and what waits in it stay, whatever
        // becomes of this.
        m_secrets->write(secret, [this, of = m_session](SecretStore::Result r) {
            if (of != m_session)
                return;
            if (r == SecretStore::Result::Ok)
                run(QStringLiteral("leaving"), {{QStringLiteral("on"), false}}, [](const QJsonObject &) {}); // an old one, if any
            else
                Q_EMIT trouble(i18n("You are signed in, but the keyring did not take the new sign-in. The app may ask for it again when it starts. Your changes stay on this device."));
        });
    });
}

// A new account is in when the keyring has its secret and the note, which the engine wrote before anything else,
// is gone. Until then nothing of it opens, and the next start signs it out: so nobody works in an account that is
// taken back.
void Backend::keep(const QByteArray &secret)
{
    m_secrets->write(secret, [this](SecretStore::Result r) {
        if (r == SecretStore::Result::Ok)
            finishArriving();
        else // it refused, or gave no answer and may still take it
            takeBack();
    });
}

void Backend::finishArriving()
{
    run(QStringLiteral("leaving"), {{QStringLiteral("on"), false}}, [this](const QJsonObject &a) {
        if (a.contains(QLatin1String("ok")))
            settled();
        else
            block(failure(codeOf(a), i18n("Signing in is not finished, because the disk reports an error. Check the free space, then try again.")), [this] { finishArriving(); });
    });
}

// The keyring did not say that it has the secret. Nothing goes on before it says that it has none.
void Backend::takeBack()
{
    m_secrets->remove([this](SecretStore::Result gone) {
        if (gone == SecretStore::Result::Unavailable)
            block(failure(QStringLiteral("keyring"), i18n("Signing in is not finished: the keyring does not say whether it took the sign-in. Unlock it, then try again. If it stays like this, close the app and open it again.")), [this] { takeBack(); });
        else
            inMemory();
    });
}

// Without the keyring nothing stays on the disk, and the status says so. When a copy does stay, the note does too,
// and the next start deletes it.
void Backend::inMemory()
{
    m_keyring = false;
    run(QStringLiteral("memory_only"), {}, [this](const QJsonObject &kept) {
        if (!kept.contains(QLatin1String("ok"))) {
            settled();
            complain(kept);
            return;
        }
        run(QStringLiteral("leaving"), {{QStringLiteral("on"), false}}, [this](const QJsonObject &) { settled(); });
    });
}

void Backend::settled()
{
    arrive();
    sync();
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
        if (a.contains(QLatin1String("ok"))) {
            depart(true);
        } else if (codeOf(a) == QLatin1String("unfinished")) {
            leaveAccount();
            block(a);
        } else {
            complain(a);
        }
    });
}

// Leaves the account: the window first, then the copy and the server's session, then the keyring.
void Backend::depart(bool real)
{
    const bool demo = m_status[QStringLiteral("demo")].toBool();
    leaveAccount();
    run(QStringLiteral("signout"), {}, [this, real, demo](const QJsonObject &a) {
        if (codeOf(a) == QLatin1String("unfinished")) { // the note stays, and the next start goes on
            block(a);
            return;
        }
        if (!a.contains(QLatin1String("ok"))) { // nothing was lost, and the engine has the account open as before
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
