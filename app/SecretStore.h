#pragma once
#include <QByteArray>
#include <QObject>
#include <deque>
#include <functional>
#include <memory>

// The one secret this app keeps: the session and the offline copy's key, in the Secret Service.
// There is no fallback: without a Secret Service nothing is kept.
//
// Requests go to the keyring strictly one after the other, each only when the one before has really
// ended, because a keyring may finish two in any order. Of the changes that wait only the newest is
// made. Everyone gets an answer: Unavailable when the keyring took too long or a newer change came. A
// write that was given up before it began is never made. One that had begun may still end well, so whoever
// must not have it asks for its removal: that waits for the write and undoes it. Every callback runs on
// the caller's thread, and the D-Bus work never blocks it.
class SecretStore : public QObject
{
    Q_OBJECT
public:
    enum class Result { Ok, Missing, Unavailable };
    enum class What { Read, Write, Remove };
    using ReadDone = std::function<void(Result, QByteArray)>;
    using Done = std::function<void(Result)>;

    explicit SecretStore(QObject *parent = nullptr, int deadlineMs = 15000);
    void read(ReadDone done);
    void write(const QByteArray &secret, Done done);
    // Ok only after the keyring was asked again and had nothing.
    void remove(Done done);

protected:
    // Does one thing in the keyring and calls ended when it is over, however long that takes. Tests stand in here.
    virtual void begin(What what, const QByteArray &secret, ReadDone ended);

private:
    struct Request {
        What what;
        QByteArray secret;
        ReadDone done; // empty once answered
    };
    using Asked = std::shared_ptr<Request>;
    void ask(What what, const QByteArray &secret, ReadDone done);
    void next();
    void ended(Result result, const QByteArray &data);
    static void answer(const Asked &request, Result result, const QByteArray &data = {});

    std::deque<Asked> m_waiting;
    Asked m_now;
    int m_deadlineMs;
};
