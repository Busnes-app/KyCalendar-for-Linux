// The parts without a window: themes, reminders' words, and the way the session secret is kept.
#include "Backend.h"
#include "Reminders.h"
#include "SecretStore.h"
#include "Theme.h"

#include <QGuiApplication>
#include <QJsonDocument>
#include <QSignalSpy>
#include <QTemporaryDir>
#include <QTest>
#include <cmath>

class FakeKeyring : public SecretStore
{
public:
    QByteArray kept;
    bool readable = true, writable = true, deletable = true;
    void read(ReadDone done) override { readable ? done(kept.isEmpty() ? Result::Missing : Result::Ok, kept) : done(Result::Unavailable, {}); }
    void write(const QByteArray &secret, Done done) override
    {
        if (writable)
            kept = secret;
        done(writable ? Result::Ok : Result::Unavailable);
    }
    void remove(Done done) override
    {
        if (deletable)
            kept.clear();
        done(deletable ? Result::Ok : Result::Unavailable);
    }
};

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
