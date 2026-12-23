#pragma once
#include <QObject>
#include <functional>

// The one secret this app keeps: the session and the offline copy's key, in the Secret Service.
// There is no fallback: without a Secret Service nothing is kept. Every callback runs on the
// caller's thread; the D-Bus work never blocks it, because a keyring that does not answer holds
// its thread for up to 25 seconds.
class SecretStore : public QObject
{
    Q_OBJECT
public:
    enum class Result { Ok, Missing, Unavailable };
    using ReadDone = std::function<void(Result, QByteArray)>;
    using Done = std::function<void(Result)>;

    explicit SecretStore(QObject *parent = nullptr);
    virtual void read(ReadDone done);
    virtual void write(const QByteArray &secret, Done done);
    virtual void remove(Done done);
};
