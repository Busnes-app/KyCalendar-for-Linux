// The app's side of the desktop's services, the keyring and notifications, against stand-ins on a
// private bus. scripts/desktop-test.sh runs it.
#include "Backend.h"
#include "Background.h"
#include "Reminders.h"
#include "SecretStore.h"
#include "testserver.h"

#include <QDBusConnection>
#include <QDBusConnectionInterface>
#include <QDBusInterface>
#include <QDBusReply>
#include <QJsonObject>
#include <QScopeGuard>
#include <QSignalSpy>
#include <QTemporaryDir>
#include <QTest>
#include <memory>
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

    // A desktop that cannot take the reminders back at that moment is asked again: when it is on the bus again,
    // after a while, and by the next start. A newer reminder in the same place stays.
    void remindersLeaveAfterAnOutage_data()
    {
        QTest::addColumn<QString>("outage");
        QTest::addColumn<bool>("restart");
        QTest::addColumn<bool>("details"); // turned off, instead of signing out
        QTest::newRow("gone") << QStringLiteral("gone") << false << false;
        QTest::newRow("gone, and the app ends") << QStringLiteral("gone") << true << false;
        QTest::newRow("gone, details off") << QStringLiteral("gone") << false << true;
        QTest::newRow("broken") << QStringLiteral("broken") << false << false;
        QTest::newRow("broken, and the app ends") << QStringLiteral("broken") << true << false;
    }
    void remindersLeaveAfterAnOutage()
    {
        if (qEnvironmentVariableIsSet("NO_KEYRING"))
            QSKIP("no desktop stand-in in this run");
        QFETCH(QString, outage);
        QFETCH(bool, restart);
        QFETCH(bool, details);
        QDBusInterface desktop(QStringLiteral("org.freedesktop.secrets"), QStringLiteral("/org/freedesktop/portal/desktop"), QStringLiteral("org.freedesktop.portal.Notification"));
        const auto shown = [&] { return QDBusReply<QStringList>(desktop.call(QStringLiteral("Shown"))).value().join(QLatin1Char('\n')); };
        const auto back = qScopeGuard([&] { desktop.call(QStringLiteral("Portal"), QString()); });
        const int retry = outage == QLatin1String("gone") ? 3600'000 : 1000; // coming back is enough
        QTemporaryDir dir;
        QSettings settings(dir.filePath(QStringLiteral("a.ini")), QSettings::IniFormat);
        SecretStore secrets;
        Backend b(dir.filePath(QStringLiteral("data")), &secrets, &settings);
        b.start();
        QTRY_VERIFY(b.ready());
        b.startDemo();
        QTRY_VERIFY(b.status()[QStringLiteral("signed_in")].toBool());
        b.setSetting(QStringLiteral("reminders/details"), true);
        auto reminders = std::make_unique<Reminders>(&b, nullptr, retry);
        const auto owed = [&] { return b.setting(QStringLiteral("reminders/owed"), QStringList()).toStringList().size(); };
        reminders->show(QStringLiteral("Oncology"), {});
        reminders->show(QStringLiteral("Dentist"), {});
        QTRY_COMPARE(shown(), QStringLiteral("Oncology|\nDentist|"));
        desktop.call(QStringLiteral("Portal"), outage);
        if (details) {
            b.setSetting(QStringLiteral("reminders/details"), false);
        } else {
            b.signOut();
            QTRY_VERIFY(!b.status()[QStringLiteral("signed_in")].toBool() && b.ready());
            b.startDemo(); // the next account is in: nothing but the outage is left to clear
            QTRY_VERIFY(b.status()[QStringLiteral("signed_in")].toBool());
        }
        QTest::qWait(300);
        QCOMPARE(shown(), QStringLiteral("Oncology|\nDentist|"));
        QCOMPARE(owed(), 20);
        if (restart)
            reminders.reset();
        desktop.call(QStringLiteral("Portal"), QString());
        if (restart) {
            QTest::qWait(200);
            QCOMPARE(shown(), QStringLiteral("Oncology|\nDentist|"));
            reminders = std::make_unique<Reminders>(&b, nullptr, 3600'000);
        }
        QTRY_COMPARE(shown(), QString());
        QTRY_COMPARE(owed(), 0);
    }

    void aNewReminderInAnOwedPlaceStays_data()
    {
        QTest::addColumn<QString>("outage");
        QTest::newRow("gone") << QStringLiteral("gone"); // back on the bus just as the new one is on its way
        QTest::newRow("broken") << QStringLiteral("broken");
    }
    void aNewReminderInAnOwedPlaceStays()
    {
        QFETCH(QString, outage);
        if (qEnvironmentVariableIsSet("NO_KEYRING"))
            QSKIP("no desktop stand-in in this run");
        QDBusInterface desktop(QStringLiteral("org.freedesktop.secrets"), QStringLiteral("/org/freedesktop/portal/desktop"), QStringLiteral("org.freedesktop.portal.Notification"));
        const auto shown = [&] { return QDBusReply<QStringList>(desktop.call(QStringLiteral("Shown"))).value().join(QLatin1Char('\n')); };
        const auto back = qScopeGuard([&] { desktop.call(QStringLiteral("Portal"), QString()); });
        QTemporaryDir dir;
        QSettings settings(dir.filePath(QStringLiteral("a.ini")), QSettings::IniFormat);
        SecretStore secrets;
        Backend b(dir.filePath(QStringLiteral("data")), &secrets, &settings);
        b.start();
        QTRY_VERIFY(b.ready());
        b.startDemo();
        QTRY_VERIFY(b.status()[QStringLiteral("signed_in")].toBool());
        b.setSetting(QStringLiteral("reminders/details"), true);
        Reminders reminders(&b, nullptr, 1000);
        for (const auto &title : {QStringLiteral("Oncology"), QStringLiteral("Dentist")})
            reminders.show(title, {});
        QTRY_COMPARE(shown(), QStringLiteral("Oncology|\nDentist|"));
        desktop.call(QStringLiteral("Portal"), outage);
        b.setSetting(QStringLiteral("reminders/details"), false);
        QTest::qWait(300);
        QCOMPARE(shown(), QStringLiteral("Oncology|\nDentist|"));
        b.setSetting(QStringLiteral("reminders/next"), 0); // the first one's place
        reminders.show(QStringLiteral("Lost"), {}); // the desktop did not take it, so the old one is still owed
        QTest::qWait(100);
        QCOMPARE(b.setting(QStringLiteral("reminders/owed"), QStringList()).toStringList().size(), 20);
        b.setSetting(QStringLiteral("reminders/next"), 0);
        desktop.call(QStringLiteral("Portal"), QString());
        QTRY_VERIFY(QDBusConnection::sessionBus().interface()->isServiceRegistered(QStringLiteral("org.freedesktop.portal.Desktop")));
        reminders.show(QStringLiteral("Event in 10 minutes"), {});
        QTRY_COMPARE(shown(), QStringLiteral("Event in 10 minutes|"));
        QTest::qWait(1500); // the next try takes the rest and leaves this one
        QCOMPARE(shown(), QStringLiteral("Event in 10 minutes|"));
        QCOMPARE(b.setting(QStringLiteral("reminders/owed"), QStringList()).toStringList().size(), 0);
        b.signOut();
        QTRY_COMPARE(shown(), QString());
    }

    // The desktop has not answered for this one yet when it has to go again, and its answer says nothing
    // about that.
    void aReminderOnItsWayGoesToo_data()
    {
        QTest::addColumn<QString>("outage"); // it begins between the two requests
        QTest::newRow("no outage") << QString();
        QTest::newRow("broken") << QStringLiteral("broken");
    }
    void aReminderOnItsWayGoesToo()
    {
        QFETCH(QString, outage);
        if (qEnvironmentVariableIsSet("NO_KEYRING"))
            QSKIP("no desktop stand-in in this run");
        QDBusInterface desktop(QStringLiteral("org.freedesktop.secrets"), QStringLiteral("/org/freedesktop/portal/desktop"), QStringLiteral("org.freedesktop.portal.Notification"));
        const auto shown = [&] { return QDBusReply<QStringList>(desktop.call(QStringLiteral("Shown"))).value().join(QLatin1Char('\n')); };
        const auto back = qScopeGuard([&] { desktop.call(QStringLiteral("Portal"), QString()); });
        QTemporaryDir dir;
        QSettings settings(dir.filePath(QStringLiteral("a.ini")), QSettings::IniFormat);
        SecretStore secrets;
        Backend b(dir.filePath(QStringLiteral("data")), &secrets, &settings);
        b.setSetting(QStringLiteral("reminders/details"), true);
        Reminders reminders(&b, nullptr, 1000);
        reminders.show(QStringLiteral("Oncology"), {});
        desktop.asyncCall(QStringLiteral("Portal"), outage);
        b.setSetting(QStringLiteral("reminders/details"), false);
        const auto owed = [&] { return b.setting(QStringLiteral("reminders/owed"), QStringList()).toStringList().size(); };
        if (!outage.isEmpty()) {
            QTest::qWait(300);
            QCOMPARE(shown(), QStringLiteral("Oncology|"));
            QCOMPARE(owed(), 20);
            desktop.call(QStringLiteral("Portal"), QString());
        }
        QTRY_COMPARE(owed(), 0);
        QCOMPARE(shown(), QString());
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
