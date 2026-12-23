// The parts without a window: themes, reminders' words, and the way the session secret is kept.
#include "Backend.h"
#include "Brand.h"
#include "Reminders.h"
#include "SecretStore.h"
#include "Shell.h"
#include "Theme.h"
#include "fakekeyring.h"

#include <QGuiApplication>
#include <QJsonDocument>
#include <QSignalSpy>
#include <QStandardPaths>
#include <QTemporaryDir>
#include <QTest>
#include <QTimeZone>
#include <cmath>
#include <fcntl.h>
#include <optional>
#include <sys/file.h>
#include <unistd.h>

static double luminance(const QColor &c)
{
    const auto lin = [](double v) { return v <= 0.04045 ? v / 12.92 : std::pow((v + 0.055) / 1.055, 2.4); };
    return 0.2126 * lin(c.redF()) + 0.7152 * lin(c.greenF()) + 0.0722 * lin(c.blueF());
}
static double contrast(const QColor &a, const QColor &b)
{
    const double x = luminance(a), y = luminance(b);
    return (std::max(x, y) + 0.05) / (std::min(x, y) + 0.05);
}

class UnitTest : public QObject
{
    Q_OBJECT
    QTemporaryDir m_dir;
private Q_SLOTS:
    // Krotri Calendar and KyCalendar are two apps: nothing one keeps on a device is in the other's place.
    void theAppHasItsOwnPlaces()
    {
        const auto id = QString::fromLatin1(KY_BRAND_KROTRI ? "com.krotri.calendar" : "com.kysecurity.calendar");
        QCOMPARE(QString::fromLatin1(kAppId), id); // also the keyring entry's service
        Shell::prepare();
        QCOMPARE(QGuiApplication::desktopFileName(), id);
        // KDBusService's name.
        QCOMPARE(QCoreApplication::organizationDomain().section(QLatin1Char('.'), 1) + QLatin1Char('.') + QCoreApplication::organizationDomain().section(QLatin1Char('.'), 0, 0)
                     + QLatin1Char('.') + QCoreApplication::applicationName(), id);
        const auto folder = id.section(QLatin1Char('.'), 0, 1) + QStringLiteral("/calendar");
        for (const auto place : {QStandardPaths::AppDataLocation, QStandardPaths::AppConfigLocation, QStandardPaths::CacheLocation})
            QVERIFY2(QStandardPaths::writableLocation(place).endsWith(QLatin1Char('/') + folder), qPrintable(QStandardPaths::writableLocation(place)));
        QCOMPARE(QString::fromLatin1(kExecutable), KY_BRAND_KROTRI ? QStringLiteral("krotri-calendar") : QStringLiteral("kycalendar"));
    }

    void everyThemeReads()
    {
        QSettings settings(m_dir.filePath(QStringLiteral("a.ini")), QSettings::IniFormat);
        Theme t(&settings);
        QCOMPARE(t.pair(), QStringLiteral(KY_BRAND_DEFAULT_THEME));
        QCOMPARE(t.mode(), QStringLiteral("system"));
        const auto pairs = t.pairs();
        QCOMPARE(pairs.size(), 6);
        for (const auto &p : pairs) {
            t.setPair(p.toMap()[QStringLiteral("id")].toString());
            for (const auto *mode : {"light", "dark"}) {
                t.setMode(QString::fromLatin1(mode));
                QCOMPARE(t.dark(), QLatin1String(mode) == QLatin1String("dark"));
                const auto check = [&](const QColor &a, const QColor &b, double min, const char *what) {
                    QVERIFY2(contrast(a, b) >= min, qPrintable(QStringLiteral("%1 %2 %3: %4").arg(t.pair(), QLatin1String(mode), QLatin1String(what)).arg(contrast(a, b))));
                };
                check(t.ink(), t.bg(), 4.5, "ink on bg");
                check(t.inkStrong(), t.panel(), 4.5, "strong ink on panel");
                check(t.buttonText(), t.accent(), 4.5, "button");
                for (const auto *c : {"#3f6fb5", "#2f8f6b", "#b5622f", "#8a5bb0", "#ffff00", "#000000", "#ffffff"})
                    check(t.blockText(QColor(QLatin1String(c))), t.block(QColor(QLatin1String(c))), 4.5, c);
            }
        }
    }

    void theChoiceOfThemeIsKept()
    {
        const auto path = m_dir.filePath(QStringLiteral("b.ini"));
        {
            QSettings settings(path, QSettings::IniFormat);
            Theme t(&settings);
            t.setPair(QStringLiteral("nord-pair"));
            t.setMode(QStringLiteral("dark"));
        }
        QSettings settings(path, QSettings::IniFormat);
        Theme t(&settings);
        QCOMPARE(t.pair(), QStringLiteral("nord-pair"));
        QVERIFY(t.dark());
    }

    void remindersSayWhen()
    {
        const auto at = QDateTime(QDate::currentDate(), QTime(15, 30));
        const auto start = at.toOffsetFromUtc(at.offsetFromUtc()).toString(Qt::ISODate);
        const auto text = Reminders::text({{QStringLiteral("kind"), QStringLiteral("event")}, {QStringLiteral("start"), start}, {QStringLiteral("location"), QStringLiteral("Room 2")}});
        QVERIFY2(text.contains(QLocale().toString(QTime(15, 30), QLocale::ShortFormat)) && text.endsWith(QStringLiteral(", Room 2")), qPrintable(text));
        QVERIFY(Reminders::text({{QStringLiteral("kind"), QStringLiteral("task")}, {QStringLiteral("start"), QStringLiteral("2026-12-24")}, {QStringLiteral("all_day"), true}}).startsWith(QStringLiteral("Due ")));
    }

    // A locked screen shows reminders too, so without a choice they say how soon and never what.
    void remindersSayNoMoreThanTheyMust()
    {
        const auto now = QDateTime(QDate(2026, 12, 23), QTime(12, 0), QTimeZone::utc());
        const auto say = [&](const char *kind, const QString &start, bool allDay = false) {
            const auto words = Reminders::discreet({{QStringLiteral("kind"), QLatin1String(kind)}, {QStringLiteral("start"), start}, {QStringLiteral("all_day"), allDay},
                {QStringLiteral("title"), QStringLiteral("Oncology")}, {QStringLiteral("location"), QStringLiteral("Ward 7")}}, now);
            return words.contains(QStringLiteral("Oncology")) || words.contains(QStringLiteral("Ward")) ? QStringLiteral("told: ") + words : words;
        };
        const auto in = [&](int minutes) { return now.addSecs(minutes * 60 - 20).toString(Qt::ISODate); };
        QCOMPARE(say("event", in(10)), QStringLiteral("Event in 10 minutes"));
        QCOMPARE(say("event", in(1)), QStringLiteral("Event in one minute"));
        QCOMPARE(say("event", in(0)), QStringLiteral("Event now"));
        QCOMPARE(say("event", in(-5)), QStringLiteral("Event has started"));
        QCOMPARE(say("event", in(60)), QStringLiteral("Event in one hour"));
        QCOMPARE(say("event", in(1440)), QStringLiteral("Event in one day"));
        QCOMPARE(say("event", QStringLiteral("2026-12-23"), true), QStringLiteral("Event today"));
        QCOMPARE(say("event", QStringLiteral("2026-12-24"), true), QStringLiteral("Event tomorrow"));
        QCOMPARE(say("task", in(10)), QStringLiteral("Task due in 10 minutes"));
        QCOMPARE(say("task", in(-10)), QStringLiteral("Task overdue"));
        QCOMPARE(say("task", QStringLiteral("2026-12-23"), true), QStringLiteral("Task due today"));
        QCOMPARE(say("task", QString()), QStringLiteral("Task reminder"));
    }

    // One request at a time, whatever comes meanwhile, and of the waiting changes only the newest is made.
    void theKeyringIsAskedOneThingAtATime()
    {
        using R = SecretStore::Result;
        using W = SecretStore::What;
        FakeKeyring k;
        k.hold = true;
        QList<std::pair<char, R>> said;
        const auto done = [&](char name) { return [&said, name](R r) { said << std::pair{name, r}; }; };
        k.write("a", done('a'));
        k.write("b", done('b'));
        k.write("c", done('c'));
        QCOMPARE(k.begun, QList<W>{W::Write});
        QCOMPARE(said, (QList<std::pair<char, R>>{{'b', R::Unavailable}}));
        k.remove(done('r'));
        QCOMPARE(k.begun.size(), 1);
        k.release();
        QTRY_COMPARE(said, (QList<std::pair<char, R>>{{'b', R::Unavailable}, {'c', R::Unavailable}, {'a', R::Ok}, {'r', R::Ok}}));
        QCOMPARE(k.begun, (QList<W>{W::Write, W::Remove, W::Read}));
        QCOMPARE(k.most, 1);
        QVERIFY(k.kept.isEmpty());
    }

    // The keyring takes longer than anybody waits. A write that ends after all does not outlive the removal.
    void aLateWriteIsUndone()
    {
        using R = SecretStore::Result;
        using W = SecretStore::What;
        FakeKeyring k(nullptr, 60);
        k.hold = true;
        std::optional<R> wrote, removed, late;
        k.write("old sign-in", [&](R r) { wrote = r; });
        QTRY_VERIFY(wrote);
        QCOMPARE(*wrote, R::Unavailable);
        k.remove([&](R r) { removed = r; });
        QTRY_VERIFY(removed);
        QCOMPARE(*removed, R::Unavailable); // nobody has seen it gone
        QCOMPARE(k.begun, QList<W>{W::Write});
        k.release();
        QTRY_COMPARE(k.begun, (QList<W>{W::Write, W::Remove, W::Read}));
        QTRY_VERIFY(k.kept.isEmpty());

        // And one that was given up before it began is never made.
        k.hold = true;
        k.read([](R, const QByteArray &) {});
        k.write("given up", [&](R r) { late = r; });
        QTRY_VERIFY(late);
        QCOMPARE(*late, R::Unavailable);
        k.release();
        QTest::qWait(30);
        QCOMPARE(k.begun.last(), W::Read);
        QVERIFY(k.kept.isEmpty());
    }

    void removedMeansSeenToBeGone()
    {
        using R = SecretStore::Result;
        for (const bool honest : {true, false}) {
            FakeKeyring k;
            k.kept = "sign-in";
            k.honest = honest;
            std::optional<R> removed;
            k.remove([&](R r) { removed = r; });
            QTRY_VERIFY(removed);
            QCOMPARE(*removed, honest ? R::Ok : R::Unavailable);
        }
    }

    // Another copy of the app has the folder: nothing is read, the keyring neither, and it says so.
    void anotherCopyOfTheAppIsTold()
    {
        const auto data = m_dir.filePath(QStringLiteral("taken"));
        QVERIFY(QDir().mkpath(data));
        QVERIFY(QFile::setPermissions(data, QFile::ReadOwner | QFile::WriteOwner | QFile::ExeOwner));
        const int other = ::open(qPrintable(data), O_RDONLY | O_DIRECTORY | O_CLOEXEC);
        QCOMPARE(::flock(other, LOCK_EX | LOCK_NB), 0);
        QSettings settings(m_dir.filePath(QStringLiteral("f.ini")), QSettings::IniFormat);
        FakeKeyring keyring;
        Backend b(data, &keyring, &settings);
        b.start();
        QTRY_VERIFY(b.ready());
        QVERIFY(!b.blocked().isEmpty());
        QVERIFY(keyring.begun.isEmpty());
        b.retry();
        QTRY_VERIFY(b.ready() && !b.blocked().isEmpty());
        ::close(other);
        b.retry();
        QTRY_VERIFY(b.ready());
        QCOMPARE(b.blocked(), QString());
        QCOMPARE(keyring.begun, QList<SecretStore::What>{SecretStore::What::Read});
    }

    void settingsKeepTheirType()
    {
        QSettings settings(m_dir.filePath(QStringLiteral("c.ini")), QSettings::IniFormat);
        FakeKeyring keyring;
        Backend b(m_dir.filePath(QStringLiteral("data")), &keyring, &settings);
        settings.setValue(QStringLiteral("reminders/lead"), QStringLiteral("30"));
        QCOMPARE(b.setting(QStringLiteral("reminders/lead"), 10), QVariant(30));
        QCOMPARE(b.setting(QStringLiteral("missing"), 10), QVariant(10));
    }

    // Leaving an account clears its status at once, and drops its choices and its answers on the way.
    void leavingAnAccountLeavesNothing()
    {
        QSettings settings(m_dir.filePath(QStringLiteral("e.ini")), QSettings::IniFormat);
        FakeKeyring keyring;
        Backend b(m_dir.filePath(QStringLiteral("data")), &keyring, &settings);
        b.start();
        QTRY_VERIFY(b.ready());
        b.startDemo();
        QTRY_VERIFY(b.status()[QStringLiteral("signed_in")].toBool());
        settings.setValue(QStringLiteral("calendar/last"), QStringLiteral("its calendar"));
        bool late = false;
        b.run(QStringLiteral("view"), {}, [&](const QJsonObject &) { late = true; });
        b.signOut();
        QVERIFY(!b.status()[QStringLiteral("signed_in")].toBool()); // at once, not when the server has answered
        QVERIFY(!settings.contains(QStringLiteral("calendar/last")));
        QTRY_VERIFY(b.ready());
        QVERIFY(!late);
    }

    // Real sign-in, kept session, and what happens without a keyring: against the real server.
    void realServer();
};

#include "realserver.h"

QTEST_MAIN(UnitTest)
#include "unittest.moc"
