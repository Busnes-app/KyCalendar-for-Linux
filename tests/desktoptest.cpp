// The app's side of the desktop's services, the keyring and notifications, against stand-ins on a
// private bus. scripts/desktop-test.sh runs it.
#include "Backend.h"
#include "Background.h"
#include "Reminders.h"
#include "SecretStore.h"
#include "testserver.h"

#include <QDBusInterface>
#include <QDBusReply>
#include <QJsonObject>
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

    // What the desktop is given, and so what a locked screen can show: how soon. The rest only after a yes.
    void aLockedScreenLearnsNothing()
    {
        if (qEnvironmentVariableIsSet("NO_KEYRING"))
            QSKIP("no desktop stand-in in this run");
        QDBusInterface desktop(QStringLiteral("org.freedesktop.portal.Desktop"), QStringLiteral("/org/freedesktop/portal/desktop"), QStringLiteral("org.freedesktop.portal.Notification"));
        const auto shown = [&] { return QDBusReply<QStringList>(desktop.call(QStringLiteral("Shown"))).value().join(QLatin1Char('\n')); };
        QTemporaryDir dir;
        QSettings settings(dir.filePath(QStringLiteral("a.ini")), QSettings::IniFormat);
        SecretStore secrets;
        Backend b(dir.filePath(QStringLiteral("data")), &secrets, &settings);
        b.start();
        QTRY_VERIFY(b.ready());
        b.startDemo();
        QTRY_VERIFY(b.status()[QStringLiteral("signed_in")].toBool());
        Reminders reminders(&b);
        reminders.check(); // from now on
        for (const bool details : {false, true}) {
            if (details) // the first round is what somebody gets who never chose
                b.setSetting(QStringLiteral("reminders/details"), true);
            const auto at = QDateTime::currentDateTimeUtc().addSecs(602); // due in a moment
            const auto title = details ? QStringLiteral("Oncology, second") : QStringLiteral("Oncology");
            bool saved = false;
            b.run(QStringLiteral("event.save"), {{QStringLiteral("calendar"), QStringLiteral("demo-work")},
                {QStringLiteral("fields"), QJsonObject{{QStringLiteral("title"), title}, {QStringLiteral("location"), QStringLiteral("Ward 7")}, {QStringLiteral("zone"), QStringLiteral("UTC")},
                    {QStringLiteral("start"), at.toString(Qt::ISODate)}, {QStringLiteral("end"), at.addSecs(3600).toString(Qt::ISODate)}}}}, [&](const QJsonObject &a) { saved = a.contains(QLatin1String("ok")); });
            QTRY_VERIFY(saved);
            const auto wanted = details ? title : QStringLiteral("Event in 10 minutes");
            for (int i = 0; i < 40 && !shown().contains(wanted); ++i) {
                reminders.check();
                QTest::qWait(200);
            }
            QVERIFY2(shown().contains(wanted), qPrintable(shown()));
            QCOMPARE(shown().contains(QStringLiteral("Oncology")) || shown().contains(QStringLiteral("Ward 7")), details);
        }
        // Those that name what they are about go with the choice.
        b.setSetting(QStringLiteral("reminders/details"), false);
        QTRY_COMPARE(shown(), QString());
        b.signOut();
    }

    // The server ends the session: what the desktop shows of the account goes, also at the next start, and
    // nothing new comes.
    void remindersEndWithTheSession()
    {
        const auto bin = qEnvironmentVariable("KYCAL_SERVER");
        if (qEnvironmentVariableIsSet("NO_KEYRING") || bin.isEmpty())
            QSKIP("no desktop stand-in in this run, or KYCAL_SERVER is not set");
        QDBusInterface desktop(QStringLiteral("org.freedesktop.portal.Desktop"), QStringLiteral("/org/freedesktop/portal/desktop"), QStringLiteral("org.freedesktop.portal.Notification"));
        const auto shown = [&] { return QDBusReply<QStringList>(desktop.call(QStringLiteral("Shown"))).value().join(QLatin1Char('\n')); };
        TestServer server(bin);
        QVERIFY(server.start());
        QTemporaryDir dir;
        QSettings settings(dir.filePath(QStringLiteral("a.ini")), QSettings::IniFormat);
        SecretStore secrets;
        {
            Backend b(dir.filePath(QStringLiteral("data")), &secrets, &settings);
            b.start();
            QTRY_VERIFY(b.ready());
            b.signIn(server.origin, QStringLiteral("sam"), QStringLiteral("First-Pass-Phrase-1"), QStringLiteral("Second-Pass-Phrase-2"), {});
            QTRY_VERIFY_WITH_TIMEOUT(!b.syncing() && b.status()[QStringLiteral("calendars")].toList().size() > 0, 30000);
            Reminders reminders(&b);
            reminders.show(QStringLiteral("Oncology"), {});
            QTRY_COMPARE(shown(), QStringLiteral("Oncology|"));
            QVERIFY(server.firstPassword(QStringLiteral("reset-password"), QStringLiteral("sam")));
            b.sync();
            QTRY_VERIFY(b.status()[QStringLiteral("expired")].toBool());
            QTRY_COMPARE(shown(), QString());
            reminders.show(QStringLiteral("Oncology"), {}); // as one that was on its way when the app was killed
            QTRY_COMPARE(shown(), QStringLiteral("Oncology|"));
        }
        Backend b(dir.filePath(QStringLiteral("data")), &secrets, &settings);
        Reminders reminders(&b);
        b.start();
        QTRY_VERIFY(b.status()[QStringLiteral("expired")].toBool());
        QTRY_COMPARE(shown(), QString());
        b.signOut();
        QTRY_VERIFY(b.ready() && !b.status()[QStringLiteral("signed_in")].toBool());
    }

    // A desktop that never answers does not keep the switch for ever, and only the newest question counts.
    void theBackgroundSwitchComesBack()
    {
        if (qEnvironmentVariableIsSet("NO_KEYRING"))
            QSKIP("no desktop stand-in in this run");
        QDBusInterface desktop(QStringLiteral("org.freedesktop.portal.Desktop"), QStringLiteral("/org/freedesktop/portal/desktop"), QStringLiteral("org.freedesktop.portal.Background"));
        QTemporaryDir dir;
        QSettings settings(dir.filePath(QStringLiteral("a.ini")), QSettings::IniFormat);
        Background background(&settings, nullptr, 400);
        background.request(true);
        QVERIFY(background.busy());
        QTRY_VERIFY(!background.busy());
        QVERIFY(!background.enabled() && !background.error().isEmpty());
        background.request(true);
        QVERIFY(background.error().isEmpty());
        desktop.call(QStringLiteral("Answer"), 1, true); // to the first question: too late
        QTest::qWait(100);
        QVERIFY(background.busy() && !background.enabled());
        desktop.call(QStringLiteral("Answer"), 0, true);
        QTRY_VERIFY(!background.busy());
        QVERIFY(background.enabled() && background.error().isEmpty());
        // Turning it off needs nobody's yes.
        background.request(false);
        QTRY_VERIFY(!background.busy());
        QVERIFY(!background.enabled() && background.error().isEmpty());
    }
};

QTEST_MAIN(DesktopTest)
#include "desktoptest.moc"
