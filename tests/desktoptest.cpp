// The app's side of the desktop's services, the keyring and notifications, against stand-ins on a
// private bus. scripts/desktop-test.sh runs it.
#include "Backend.h"
#include "Reminders.h"
#include "SecretStore.h"

#include <QDBusInterface>
#include <QDBusReply>
#include <QSignalSpy>
#include <QTemporaryDir>
#include <QTest>
#include <optional>

using Result = SecretStore::Result;

class DesktopTest : public QObject
{
    Q_OBJECT
    template<typename F>
    static Result wait(F start)
    {
        std::optional<Result> out;
        start([&](Result r) { out = r; });
        return QTest::qWaitFor([&] { return out.has_value(); }, 20000) ? *out : Result::Unavailable;
    }
    static std::pair<Result, QByteArray> read(SecretStore &s)
    {
        QByteArray data;
        const auto r = wait([&](auto done) { s.read([&, done](Result x, const QByteArray &d) { data = d; done(x); }); });
        return {r, data};
    }
private Q_SLOTS:
    void keepsReplacesAndForgets()
    {
        SecretStore s;
        if (qEnvironmentVariableIsSet("NO_KEYRING")) {
            QCOMPARE(read(s).first, Result::Unavailable);
            QCOMPARE(wait([&](auto done) { s.write("x", done); }), Result::Unavailable);
            return;
        }
        QCOMPARE(read(s).first, Result::Missing);
        const QByteArray one("{\"session\":\"\xc3\xa9\",\"store_key\":\"AAA=\"}"), two(QByteArray(3000, 'k'));
        for (const auto &secret : {one, two}) {
            QCOMPARE(wait([&](auto done) { s.write(secret, done); }), Result::Ok);
            const auto [r, data] = read(s);
            QCOMPARE(r, Result::Ok);
            QCOMPARE(data, secret);
        }
        QCOMPARE(wait([&](auto done) { s.remove(done); }), Result::Ok);
        QCOMPARE(read(s).first, Result::Missing);
    }

    // Leaving an account takes its reminders off the desktop, also those shown before a restart.
    void remindersLeaveWithTheirAccount()
    {
        if (qEnvironmentVariableIsSet("NO_KEYRING"))
            QSKIP("no desktop stand-in in this run");
        QDBusInterface desktop(QStringLiteral("org.freedesktop.portal.Desktop"), QStringLiteral("/org/freedesktop/portal/desktop"), QStringLiteral("org.freedesktop.portal.Notification"));
        const auto shown = [&] { return QDBusReply<QStringList>(desktop.call(QStringLiteral("Shown"))).value(); };
        QTemporaryDir dir;
        QSettings settings(dir.filePath(QStringLiteral("a.ini")), QSettings::IniFormat);
        SecretStore secrets;
        Backend b(dir.filePath(QStringLiteral("data")), &secrets, &settings);
        b.start();
        QTRY_VERIFY(b.ready());
        b.startDemo();
        QTRY_VERIFY(b.status()[QStringLiteral("signed_in")].toBool());
        Reminders(&b).show(QStringLiteral("Dentist"), QStringLiteral("Starts at 15:30")); // and the app ends
        Reminders again(&b);
        again.show(QStringLiteral("Lunch"), QStringLiteral("Starts at <b>12:00</b>"));
        QTRY_COMPARE(shown(), QStringList({QStringLiteral("Dentist|Starts at 15:30"), QStringLiteral("Lunch|Starts at <b>12:00</b>")}));
        QSignalSpy opened(&again, &Reminders::opened);
        desktop.call(QStringLiteral("Click"));
        QTRY_COMPARE(opened.size(), 1);
        b.signOut();
        QTRY_COMPARE(shown(), QStringList());
    }
};

QTEST_MAIN(DesktopTest)
#include "desktoptest.moc"
