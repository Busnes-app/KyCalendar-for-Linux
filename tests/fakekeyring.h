#pragma once
// A keyring in memory. Like the real one it never answers at once, and with hold it answers when the test
// says so, or never.
#include "SecretStore.h"

#include <QTimer>
#include <algorithm>
#include <utility>

class FakeKeyring : public SecretStore
{
public:
    using SecretStore::SecretStore;
    QByteArray kept;
    bool readable = true, writable = true, deletable = true;
    bool honest = true; // false: says "deleted" and keeps it
    bool hold = false;
    QList<What> begun;
    int most = 0; // requests at work at one time

    // Lets everything held end, and what comes after it.
    void release()
    {
        hold = false;
        for (const auto &end : std::exchange(m_held, {}))
            end();
    }

protected:
    void begin(What what, const QByteArray &secret, ReadDone ended) override
    {
        begun << what;
        most = std::max(most, ++m_running);
        const auto end = [this, what, secret, ended] {
            --m_running;
            switch (what) {
            case What::Read:
                return readable ? ended(kept.isEmpty() ? Result::Missing : Result::Ok, kept) : ended(Result::Unavailable, {});
            case What::Write:
                if (writable)
                    kept = secret;
                return ended(writable ? Result::Ok : Result::Unavailable, {});
            case What::Remove:
                if (deletable && honest)
                    kept.clear();
                return ended(deletable ? Result::Ok : Result::Unavailable, {});
            }
        };
        if (hold)
            m_held.push_back(end);
        else
            QTimer::singleShot(0, this, end);
    }

private:
    QList<std::function<void()>> m_held;
    int m_running = 0;
};
