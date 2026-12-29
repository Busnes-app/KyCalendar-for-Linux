#pragma once
#include "testserver.h"
// KYCAL_SERVER names the real KyCalendar server's binary.
#include <QJSEngine>
#include <QJsonArray>
#include <QDirIterator>
#include <functional>

void UnitTest::realServer()
{
    const auto bin = qEnvironmentVariable("KYCAL_SERVER");
    if (bin.isEmpty())
        QSKIP("KYCAL_SERVER is not set: the real-server test did not run");

    TestServer server(bin);
    QVERIFY(server.start());
    const auto origin = server.origin;

    const auto data = m_dir.filePath(QStringLiteral("account"));
    QSettings settings(m_dir.filePath(QStringLiteral("d.ini")), QSettings::IniFormat);
    FakeKeyring keyring;
    QJSEngine js;
    js.evaluate(QStringLiteral("var err, seen = 0, said = ''; function done(ok, e) { seen++; said += JSON.stringify([ok, e]); err = e ? e.code : '' }"));
    const auto seen = [&] { return js.globalObject().property(QStringLiteral("seen")).toInt(); };
    const auto code = [&] { return js.globalObject().property(QStringLiteral("err")).toString(); };
    const auto signIn = [&](Backend &b, const char *password, const char *fresh) {
        const int before = seen();
        b.signIn(origin, QStringLiteral("sam"), QString::fromLatin1(password), QString::fromLatin1(fresh), js.globalObject().property(QStringLiteral("done")));
        return QTest::qWaitFor([&] { return seen() > before; }, 30000);
    };
    const auto titles = [&](Backend &b) {
        QStringList out;
        bool done = false;
        b.run(QStringLiteral("view"), {{QStringLiteral("from"), QDate::currentDate().toString(Qt::ISODate)}, {QStringLiteral("days"), 1}, {QStringLiteral("min_minutes"), 30}}, [&](const QJsonObject &a) {
            const auto timed = a[QLatin1String("ok")].toObject()[QLatin1String("days")].toArray()[0].toObject()[QLatin1String("timed")].toArray();
            for (const auto &e : timed)
                out << e.toObject()[QLatin1String("title")].toString();
            done = true;
        });
        (void)QTest::qWaitFor([&] { return done; });
        return out;
    };
    const auto filesHold = [&](const QByteArray &needle) {
        QDirIterator it(data, QDir::Files | QDir::Hidden, QDirIterator::Subdirectories);
        while (it.hasNext()) {
            QFile f(it.next());
            if (f.open(QIODevice::ReadOnly) && f.readAll().contains(needle))
                return true;
        }
        return false;
    };
    {
        Backend b(data, &keyring, &settings);
        js.newQObject(&b);
        QJSEngine::setObjectOwnership(&b, QJSEngine::CppOwnership);
        b.start();
        QTRY_VERIFY(b.ready());
        QVERIFY(signIn(b, "wrong", ""));
        QVERIFY(!code().isEmpty());
        QVERIFY(keyring.kept.isEmpty());
        QVERIFY(signIn(b, "First-Pass-Phrase-1", ""));
        QCOMPARE(code(), QStringLiteral("password_change_required"));
        QVERIFY(signIn(b, "First-Pass-Phrase-1", "Second-Pass-Phrase-2"));
        QCOMPARE(code(), QString());
        QTRY_VERIFY(!keyring.kept.isEmpty());
        QTRY_VERIFY(!b.syncing() && b.status()[QStringLiteral("calendars")].toList().size() > 0);
        // The secret is in the keyring only, and the interface never gets it: not when signing in, in the status, or by asking.
        const auto refused = [&](const char *method, const QVariantMap &params) {
            const int asked = seen();
            b.call(QString::fromLatin1(method), params, js.globalObject().property(QStringLiteral("done")));
            return QTest::qWaitFor([&] { return seen() > asked; }, 30000) && code() == QStringLiteral("internal");
        };
        QVERIFY(refused("resume", {{QStringLiteral("secret"), QJsonDocument::fromJson(keyring.kept).toVariant()}}));
        QVERIFY(refused("signin", {{QStringLiteral("origin"), origin}, {QStringLiteral("username"), QStringLiteral("sam")},
            {QStringLiteral("password"), QStringLiteral("Second-Pass-Phrase-2")}, {QStringLiteral("persist"), true}}));
        QVERIFY(refused("memory_only", {}) && refused("signout", {}) && refused("init", {}));
        QVERIFY(refused("leaving", {{QStringLiteral("on"), false}}) && refused("refusal", {}));
        const auto said = js.globalObject().property(QStringLiteral("said")).toString() + QString::fromUtf8(QJsonDocument::fromVariant(b.status()).toJson());
        const auto inSettings = [&](const QByteArray &needle) {
            settings.sync();
            QFile f(settings.fileName());
            return f.open(QIODevice::ReadOnly) && f.readAll().contains(needle);
        };
        int parts = 0;
        const std::function<void(const QJsonValue &)> walk = [&](const QJsonValue &v) {
            if (v.isObject())
                for (const auto &e : v.toObject())
                    walk(e);
            else if (const auto s = v.toString(); s.size() >= 32) { // the session and the key, not the address
                ++parts;
                QVERIFY(!said.contains(s));
                QVERIFY(!filesHold(s.toUtf8()));
                QVERIFY(!inSettings(s.toUtf8()));
            }
        };
        walk(QJsonDocument::fromJson(keyring.kept).object());
        QVERIFY(parts >= 2);

        const auto at = QDateTime(QDate::currentDate(), QTime(12, 0)).toUTC();
        QVariant calendar;
        for (const auto &c : b.status()[QStringLiteral("calendars")].toList())
            if (const auto entry = c.toMap(); entry[QStringLiteral("writable")].toBool() && entry[QStringLiteral("events")].toBool())
                calendar = entry[QStringLiteral("id")];
        b.call(QStringLiteral("event.save"), {{QStringLiteral("calendar"), calendar},
            {QStringLiteral("fields"), QVariantMap{{QStringLiteral("title"), QStringLiteral("Kept secret")}, {QStringLiteral("start"), at.toString(Qt::ISODate)},
                {QStringLiteral("end"), at.addSecs(3600).toString(Qt::ISODate)}, {QStringLiteral("zone"), QStringLiteral("Europe/London")}}}}, {});
        QTRY_VERIFY(titles(b).contains(QStringLiteral("Kept secret")));
        QTRY_VERIFY(!b.syncing() && b.status()[QStringLiteral("pending")].toInt() == 0);
        QVERIFY(QDir(data).exists());
        QVERIFY(!filesHold("Kept secret"));
        QVERIFY(!QFile(settings.fileName()).exists() || ![&] { QFile f(settings.fileName()); return f.open(QIODevice::ReadOnly) && f.readAll().contains("cookie"); }());
    }
    {
        // A newer version of the app wrote the copy. It is left alone, and nobody signs in over it.
        QString path;
        QByteArray whole;
        for (const auto &info : QDir(data).entryInfoList(QDir::Files | QDir::Hidden))
            if (QFile f(info.filePath()); f.open(QIODevice::ReadOnly) && f.peek(8) == "KYLCAL1\n") {
                path = info.filePath();
                whole = f.readAll();
            }
        QVERIFY(!path.isEmpty());
        const auto put = [&](const QByteArray &bytes) { QFile f(path); return f.open(QIODevice::WriteOnly) && f.write(bytes) == bytes.size() && f.flush(); };
        auto newer = whole;
        newer[6] = '2';
        QVERIFY(put(newer));
        const auto secret = keyring.kept;
        Backend b(data, &keyring, &settings);
        b.start();
        QTRY_VERIFY(b.ready());
        QVERIFY(!b.blocked().isEmpty() && !b.status()[QStringLiteral("signed_in")].toBool());
        QFile f(path);
        QVERIFY(f.open(QIODevice::ReadOnly) && f.readAll() == newer && keyring.kept == secret);
        // The app was updated.
        QVERIFY(put(whole));
        b.retry();
        QTRY_VERIFY(b.ready() && b.status()[QStringLiteral("signed_in")].toBool());
        QCOMPARE(b.blocked(), QString());
        QTRY_VERIFY(!b.syncing());
    }
    {
        // The next start: signed in from the keyring, offline copy opened with its key.
        Backend b(data, &keyring, &settings);
        b.start();
        QTRY_VERIFY(b.ready());
        QVERIFY(b.status()[QStringLiteral("signed_in")].toBool());
        QVERIFY(titles(b).contains(QStringLiteral("Kept secret")));
        QTRY_VERIFY(!b.syncing());
        // Signing in again, and the keyring does not take it: the key of the copy is still there, so that stays.
        keyring.writable = false;
        const auto before = keyring.kept;
        QSignalSpy trouble(&b, &Backend::trouble);
        js.newQObject(&b);
        QJSEngine::setObjectOwnership(&b, QJSEngine::CppOwnership);
        QVERIFY(signIn(b, "Second-Pass-Phrase-2", ""));
        QCOMPARE(code(), QString());
        QTRY_COMPARE(trouble.size(), 1);
        QVERIFY(!b.status()[QStringLiteral("memory_only")].toBool());
        QVERIFY(keyring.kept == before && !QDir(data).isEmpty());
        QTRY_VERIFY(!b.syncing());
        keyring.writable = true;
        trouble.clear();
        // The disk does not take the note that this account is being left: nothing of it is touched.
        const auto files = QDir(data).entryList(QDir::Files);
        QVERIFY(QFile::setPermissions(data, QFile::ReadOwner | QFile::ExeOwner));
        const int account = b.account();
        b.signOut();
        QTRY_COMPARE(trouble.size(), 1);
        QVERIFY(QFile::setPermissions(data, QFile::ReadOwner | QFile::WriteOwner | QFile::ExeOwner));
        QVERIFY(b.ready() && b.account() == account && b.status()[QStringLiteral("signed_in")].toBool());
        QVERIFY(keyring.kept == before);
        QCOMPARE(QDir(data).entryList(QDir::Files), files);
        QVERIFY(titles(b).contains(QStringLiteral("Kept secret")));
        trouble.clear();
        // The keyring does not delete the sign-in: the person hears of it.
        keyring.deletable = false;
        b.signOut();
        QTRY_VERIFY(!b.status()[QStringLiteral("signed_in")].toBool() && b.ready());
        QCOMPARE(trouble.size(), 1);
        QVERIFY(!keyring.kept.isEmpty());
        QCOMPARE(QDir(data).entryList(QDir::Files | QDir::Hidden).size(), 1); // the note
        QVERIFY(!filesHold("sam"));
    }
    {
        // The next start does not sign in again. It goes on signing out.
        keyring.deletable = true;
        Backend b(data, &keyring, &settings);
        b.start();
        QTRY_VERIFY(b.ready() && keyring.kept.isEmpty());
        QVERIFY(!b.status()[QStringLiteral("signed_in")].toBool());
        QTRY_VERIFY(QDir(data).isEmpty());
        QTRY_VERIFY(b.ready());
        // Signed in once more, and the app is killed when only the note is written.
        js.newQObject(&b);
        QJSEngine::setObjectOwnership(&b, QJSEngine::CppOwnership);
        QVERIFY(signIn(b, "Second-Pass-Phrase-2", ""));
        QTRY_VERIFY(!b.syncing() && b.status()[QStringLiteral("calendars")].toList().size() > 0);
        bool noted = false;
        b.run(QStringLiteral("leaving"), {{QStringLiteral("on"), true}}, [&](const QJsonObject &a) { noted = a.contains(QLatin1String("ok")); });
        QTRY_VERIFY(noted && !keyring.kept.isEmpty() && !QDir(data).isEmpty());
    }
    {
        Backend b(data, &keyring, &settings);
        bool shown = false;
        connect(&b, &Backend::statusChanged, &b, [&] { shown = shown || b.status()[QStringLiteral("signed_in")].toBool(); });
        b.start();
        QTRY_VERIFY(b.ready() && keyring.kept.isEmpty() && QDir(data).isEmpty());
        QVERIFY(!shown);
    }
    {
        // The keyring takes longer than anybody waits, and then takes the sign-in after all: it does not stay.
        FakeKeyring slow(nullptr, 300);
        Backend b(data, &slow, &settings);
        js.newQObject(&b);
        QJSEngine::setObjectOwnership(&b, QJSEngine::CppOwnership);
        b.start();
        QTRY_VERIFY(b.ready());
        slow.hold = true;
        QVERIFY(signIn(b, "Second-Pass-Phrase-2", ""));
        // Nobody is in before it is known what the keyring has, however often it is asked.
        for (int i = 0; i < 2; ++i) {
            QTRY_VERIFY(!b.blocked().isEmpty());
            QVERIFY(b.ready() && !b.status()[QStringLiteral("signed_in")].toBool());
            QVERIFY(QDir(data).exists(QStringLiteral("leaving")));
            b.retry();
            QVERIFY(b.blocked().isEmpty() && !b.ready());
        }
        slow.release();
        QTRY_VERIFY(b.status()[QStringLiteral("memory_only")].toBool());
        QCOMPARE(b.blocked(), QString());
        QCOMPARE(slow.begun.last(), SecretStore::What::Read); // looked again after the removal
        QVERIFY(slow.kept.isEmpty());
        QCOMPARE(slow.most, 1);
        QVERIFY(QDir(data).isEmpty());
        QTRY_VERIFY(!b.syncing());
        b.signOut();
        QTRY_VERIFY(b.ready() && !b.status()[QStringLiteral("signed_in")].toBool());
    }
    {
        // Killed before the keyring had the secret, and just as after it let go of one: the note is there, the
        // secret is not. The next start takes away what had arrived.
        FakeKeyring dead(nullptr, 60000);
        {
            Backend b(data, &dead, &settings);
            js.newQObject(&b);
            QJSEngine::setObjectOwnership(&b, QJSEngine::CppOwnership);
            b.start();
            QTRY_VERIFY(b.ready());
            dead.hold = true;
            QVERIFY(signIn(b, "Second-Pass-Phrase-2", ""));
            QTRY_COMPARE(dead.begun.last(), SecretStore::What::Write);
            QVERIFY(!QDir(data).isEmpty() && !b.ready());
        }
        Backend b(data, &keyring, &settings);
        b.start();
        QTRY_VERIFY(b.ready() && QDir(data).isEmpty());
        QVERIFY(!b.status()[QStringLiteral("signed_in")].toBool());
    }
    const auto writes = [&](bool on) { return QFile::setPermissions(data, on ? QFile::ReadOwner | QFile::WriteOwner | QFile::ExeOwner : QFile::ReadOwner | QFile::ExeOwner); };
    for (const bool killed : {true, false}) {
        // The keyring has the secret, and the note does not go. Nobody works in an account that the next start
        // may sign out.
        Backend b(data, &keyring, &settings);
        js.newQObject(&b);
        QJSEngine::setObjectOwnership(&b, QJSEngine::CppOwnership);
        b.start();
        QTRY_VERIFY(b.ready());
        QVERIFY(!b.status()[QStringLiteral("signed_in")].toBool() && keyring.kept.isEmpty() && QDir(data).isEmpty());
        keyring.hold = true;
        QVERIFY(signIn(b, "Second-Pass-Phrase-2", ""));
        QTRY_COMPARE(keyring.begun.last(), SecretStore::What::Write);
        QVERIFY(writes(false));
        keyring.release();
        QTRY_VERIFY(!b.blocked().isEmpty());
        QVERIFY(!keyring.kept.isEmpty() && !b.status()[QStringLiteral("signed_in")].toBool());
        QVERIFY(writes(true));
        if (killed) {
            Backend next(data, &keyring, &settings);
            // The disk does not let the copy go: signing out is not finished, and nobody is told that it is.
            const auto secret = keyring.kept;
            QVERIFY(writes(false));
            next.start();
            QTRY_VERIFY(next.ready());
            QVERIFY(writes(true));
            QVERIFY(!next.blocked().isEmpty() && !next.status()[QStringLiteral("signed_in")].toBool());
            QVERIFY(keyring.kept == secret && QDir(data).exists(QStringLiteral("leaving")));
            next.retry();
            QTRY_VERIFY(next.ready() && keyring.kept.isEmpty() && QDir(data).isEmpty());
            QCOMPARE(next.blocked(), QString());
            QVERIFY(!next.status()[QStringLiteral("signed_in")].toBool());
            continue;
        }
        b.retry();
        QTRY_VERIFY(b.status()[QStringLiteral("signed_in")].toBool());
        QVERIFY(b.blocked().isEmpty() && !b.status()[QStringLiteral("memory_only")].toBool() && !QDir(data).exists(QStringLiteral("leaving")));
        QTRY_VERIFY(!b.syncing());
        // Signed in again, and out before the keyring has answered: whether it took the new secret or not, its answer
        // opens nothing and says nothing.
        for (const bool takes : {true, false}) {
            if (!takes) {
                QVERIFY(signIn(b, "Second-Pass-Phrase-2", ""));
                QTRY_VERIFY(b.status()[QStringLiteral("signed_in")].toBool() && !b.syncing());
            }
            keyring.hold = true;
            QVERIFY(signIn(b, "Second-Pass-Phrase-2", ""));
            QSignalSpy trouble(&b, &Backend::trouble);
            b.signOut();
            QTRY_VERIFY(!b.ready());
            QTest::qWait(300);
            keyring.writable = takes;
            keyring.release();
            QTRY_VERIFY(b.ready());
            keyring.writable = true;
            QVERIFY(keyring.kept.isEmpty() && QDir(data).isEmpty() && !b.status()[QStringLiteral("signed_in")].toBool());
            QCOMPARE(trouble.size(), 0);
        }
        // The server ends the session, and the disk takes no word of it: the keyring does.
        QVERIFY(signIn(b, "Second-Pass-Phrase-2", ""));
        QTRY_VERIFY(!b.syncing() && b.status()[QStringLiteral("calendars")].toList().size() > 0);
        QVERIFY(server.firstPassword(QStringLiteral("reset-password"), QStringLiteral("sam")));
        const auto permit = QDir(data).entryInfoList({QStringLiteral("*.ok")});
        QCOMPARE(permit.size(), 1);
        QVERIFY(QFile::setPermissions(permit[0].filePath(), QFile::ReadOwner));
        QVERIFY(writes(false));
        b.sync();
        QTRY_VERIFY(b.status()[QStringLiteral("expired")].toBool());
        QTRY_VERIFY(keyring.kept.contains("\"ended\":true"));
        QVERIFY(writes(true));
        Backend next(data, &keyring, &settings);
        bool shown = false;
        connect(&next, &Backend::statusChanged, &next, [&] { shown = shown || (next.status()[QStringLiteral("signed_in")].toBool() && !next.status()[QStringLiteral("expired")].toBool()); });
        next.start();
        QTRY_VERIFY(next.ready() && next.status()[QStringLiteral("expired")].toBool());
        QVERIFY(!shown);
        // Signing in again puts a secret without that in its place.
        js.newQObject(&next);
        QJSEngine::setObjectOwnership(&next, QJSEngine::CppOwnership);
        QVERIFY(signIn(next, "First-Pass-Phrase-1", "Second-Pass-Phrase-2"));
        QCOMPARE(code(), QString());
        QTRY_VERIFY(!keyring.kept.contains("ended") && !next.syncing() && !next.status()[QStringLiteral("expired")].toBool());
        next.signOut();
        QTRY_VERIFY(next.ready() && !next.status()[QStringLiteral("signed_in")].toBool() && QDir(data).isEmpty());
    }
    for (const bool readable : {false, true}) {
        // No keyring, or one that refuses to write: signed in, nothing on disk, and it says so.
        keyring.kept.clear();
        keyring.readable = readable;
        keyring.writable = false;
        Backend b(data, &keyring, &settings);
        js.newQObject(&b);
        QJSEngine::setObjectOwnership(&b, QJSEngine::CppOwnership);
        b.start();
        QTRY_VERIFY(b.ready());
        QVERIFY(signIn(b, "Second-Pass-Phrase-2", ""));
        QCOMPARE(code(), QString());
        QTRY_VERIFY(b.status()[QStringLiteral("memory_only")].toBool());
        QTRY_VERIFY(!b.syncing() && titles(b).contains(QStringLiteral("Kept secret")));
        QVERIFY(QDir(data).isEmpty());
        QVERIFY(keyring.kept.isEmpty());
        b.signOut();
        QTRY_VERIFY(!b.status()[QStringLiteral("signed_in")].toBool());
    }
}
