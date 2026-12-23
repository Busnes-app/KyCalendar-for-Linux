#include "SecretStore.h"
#include "Brand.h"

#include <QPointer>
#include <QThread>
#include <QTimer>
#include <utility>
#include <qt6keychain/keychain.h>

namespace {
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

// Runs one job on the worker and answers on the owner's thread when it is over.
template<typename MakeJob>
void run(QObject *owner, MakeJob make, SecretStore::ReadDone done)
{
    QPointer<QObject> guard(owner);
    QMetaObject::invokeMethod(worker(), [make, done = std::move(done), guard] {
        QKeychain::Job *job = make();
        job->setInsecureFallback(false);
        QObject::connect(job, &QKeychain::Job::finished, job, [done, guard](QKeychain::Job *j) {
            QByteArray data;
            if (auto *r = qobject_cast<QKeychain::ReadPasswordJob *>(j))
                data = r->binaryData();
            const auto result = resultOf(j->error());
            if (guard)
                QMetaObject::invokeMethod(guard.data(), [done, result, data] { done(result, data); }, Qt::QueuedConnection);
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

SecretStore::SecretStore(QObject *parent, int deadlineMs)
    : QObject(parent)
    , m_deadlineMs(deadlineMs)
{
}

void SecretStore::begin(What what, const QByteArray &secret, ReadDone ended)
{
    switch (what) {
    case What::Read:
        run(this, [] { return job<QKeychain::ReadPasswordJob>(); }, std::move(ended));
        break;
    case What::Write:
        run(this, [secret] {
            auto *j = job<QKeychain::WritePasswordJob>();
            j->setBinaryData(secret);
            return j;
        }, std::move(ended));
        break;
    case What::Remove:
        run(this, [] { return job<QKeychain::DeletePasswordJob>(); }, std::move(ended));
        break;
    }
}

void SecretStore::read(ReadDone done)
{
    ask(What::Read, {}, std::move(done));
}

void SecretStore::write(const QByteArray &secret, Done done)
{
    ask(What::Write, secret, [done = std::move(done)](Result r, const QByteArray &) { done(r); });
}

void SecretStore::remove(Done done)
{
    ask(What::Remove, {}, [done = std::move(done)](Result r, const QByteArray &) { done(r); });
}

void SecretStore::answer(const Asked &request, Result result, const QByteArray &data)
{
    if (const auto done = std::exchange(request->done, {}))
        done(result, data);
}

void SecretStore::ask(What what, const QByteArray &secret, ReadDone done)
{
    const auto request = std::make_shared<Request>(Request{what, secret, std::move(done)});
    std::deque<Asked> older;
    if (what != What::Read) {
        for (auto it = m_waiting.begin(); it != m_waiting.end();) {
            if ((*it)->what == What::Read) {
                ++it;
                continue;
            }
            older.push_back(*it);
            it = m_waiting.erase(it);
        }
    }
    m_waiting.push_back(request);
    QTimer::singleShot(m_deadlineMs, this, [this, request] {
        // Not begun yet: a read or a write is dropped with its asker. A removal is still made.
        if (request->done && request->what != What::Remove)
            std::erase(m_waiting, request);
        answer(request, Result::Unavailable);
    });
    for (const auto &o : older)
        answer(o, Result::Unavailable);
    next();
}

void SecretStore::next()
{
    if (m_now || m_waiting.empty())
        return;
    m_now = m_waiting.front();
    m_waiting.pop_front();
    begin(m_now->what, m_now->secret, [this](Result r, const QByteArray &data) {
        if (m_now->what != What::Remove || r == Result::Unavailable) {
            ended(r, data);
            return;
        }
        // "Removed" is said only when it is seen to be gone.
        begin(What::Read, {}, [this](Result left, const QByteArray &) { ended(left == Result::Missing ? Result::Ok : Result::Unavailable, {}); });
    });
}

void SecretStore::ended(Result result, const QByteArray &data)
{
    const auto over = std::exchange(m_now, {});
    answer(over, result, data);
    next();
}
