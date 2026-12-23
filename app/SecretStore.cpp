#include "SecretStore.h"
#include "Brand.h"

#include <QPointer>
#include <QThread>
#include <QTimer>
#include <memory>
#include <qt6keychain/keychain.h>

namespace {
constexpr int kTimeoutMs = 15000;
const QString kKey = QStringLiteral("account");

// One worker thread, never joined: a job stuck in D-Bus would move its stall to shutdown.
QObject *worker()
{
    static QObject *object = [] {
        auto *thread = new QThread;
        thread->setObjectName(QStringLiteral("kycalendar-keyring"));
        thread->start();
        auto *o = new QObject;
        o->moveToThread(thread);
        return o;
    }();
    return object;
}

SecretStore::Result resultOf(QKeychain::Error e)
{
    if (e == QKeychain::NoError)
        return SecretStore::Result::Ok;
    return e == QKeychain::EntryNotFound ? SecretStore::Result::Missing : SecretStore::Result::Unavailable;
}

// Runs one job on the worker and answers once: with its result, or Unavailable after the timeout.
template<typename MakeJob>
void run(QObject *owner, MakeJob make, SecretStore::ReadDone done)
{
    auto answered = std::make_shared<bool>(false);
    auto answer = [answered, done = std::move(done)](SecretStore::Result r, const QByteArray &data) {
        if (!std::exchange(*answered, true))
            done(r, data);
    };
    QTimer::singleShot(kTimeoutMs, owner, [answer] { answer(SecretStore::Result::Unavailable, {}); });
    QPointer<QObject> guard(owner);
    QMetaObject::invokeMethod(worker(), [make, answer, guard] {
        QKeychain::Job *job = make();
        job->setInsecureFallback(false);
        QObject::connect(job, &QKeychain::Job::finished, job, [answer, guard](QKeychain::Job *j) {
            QByteArray data;
            if (auto *r = qobject_cast<QKeychain::ReadPasswordJob *>(j))
                data = r->binaryData();
            const auto result = resultOf(j->error());
            if (guard)
                QMetaObject::invokeMethod(guard.data(), [answer, result, data] { answer(result, data); }, Qt::QueuedConnection);
        }, Qt::DirectConnection);
        job->start();
    }, Qt::QueuedConnection);
}

template<typename Job>
Job *job()
{
    auto *j = new Job(QString::fromLatin1(kAppId));
    j->setKey(kKey);
    return j;
}
}

SecretStore::SecretStore(QObject *parent)
    : QObject(parent)
{
}

void SecretStore::read(ReadDone done)
{
    run(this, [] { return job<QKeychain::ReadPasswordJob>(); }, std::move(done));
}

void SecretStore::write(const QByteArray &secret, Done done)
{
    run(this, [secret] {
        auto *j = job<QKeychain::WritePasswordJob>();
        j->setBinaryData(secret);
        return j;
    }, [done](Result r, const QByteArray &) { done(r); });
}

void SecretStore::remove(Done done)
{
    run(this, [] { return job<QKeychain::DeletePasswordJob>(); }, [done](Result r, const QByteArray &) { done(r); });
}
