// Drives the real app over the demo: every page at every shape, by clicks, and checks that
// nothing is cut off and every control is big enough for a finger. With SHOTS=<dir> it also
// writes the screenshots.
#include "Backend.h"
#include "Background.h"
#include "SecretStore.h"
#include "Shell.h"
#include "Theme.h"
#include "fakekeyring.h"
#include "testserver.h"

#include <KLocalizedString>
#include <QGuiApplication>
#include <QImage>
#include <QJSValue>
#include <QJsonArray>
#include <QJsonDocument>
#include <QFontMetricsF>
#include <QQuickItem>
#include <QRegularExpression>
#include <QSignalSpy>
#include <QTemporaryDir>
#include <QTest>
#include <QTimeZone>
#include <array>
#include <fcntl.h>
#include <sys/file.h>
#include <unistd.h>

static QStringList g_warnings;
static void collect(QtMsgType type, const QMessageLogContext &, const QString &text)
{
    if (type >= QtWarningMsg && type != QtInfoMsg)
        g_warnings << text;
    fprintf(stderr, "%s\n", qPrintable(text));
}

class UiTest : public QObject
{
    Q_OBJECT
    QTemporaryDir m_dir;
    std::unique_ptr<QSettings> m_settings;
    std::unique_ptr<FakeKeyring> m_secrets;
    std::unique_ptr<Theme> m_theme;
    std::unique_ptr<Background> m_background;
    std::unique_ptr<Backend> m_backend;
    std::unique_ptr<QQmlApplicationEngine> m_engine;
    QQuickWindow *m_window = nullptr;

    static bool shown(const QQuickItem *i)
    {
        return i->isVisible() && i->opacity() > 0 && i->width() > 0 && i->height() > 0;
    }
    static void walk(QQuickItem *i, const std::function<void(QQuickItem *)> &f)
    {
        f(i);
        const auto children = i->childItems();
        for (auto *c : children)
            if (c->isVisible())
                walk(c, f);
    }
    QQuickItem *find(const QString &name)
    {
        QQuickItem *hit = nullptr;
        walk(m_window->contentItem(), [&](QQuickItem *i) {
            // The last one is on top; of a series' rows the first is meant.
            if (i->objectName() == name && shown(i) && !(hit && name.startsWith(QLatin1String("row-"))))
                hit = i;
        });
        return hit;
    }
    // Brings an item into its list or page and clicks it, as a finger would.
    void click(const QString &name)
    {
        QTRY_VERIFY2(find(name), qPrintable(QStringLiteral("no visible ") + name));
        QTest::qWait(30);
        auto *item = find(name);
        for (auto *p = item->parentItem(); p; p = p->parentItem()) {
            if (!p->inherits("QQuickFlickable"))
                continue;
            const auto y = item->mapToItem(p, QPointF(0, 0)).y();
            if (y < 0 || y + item->height() > p->height()) {
                const auto top = -p->property("topMargin").toReal() + p->property("originY").toReal();
                const auto max = p->property("originY").toReal() + p->property("contentHeight").toReal() + p->property("bottomMargin").toReal() - p->height();
                p->setProperty("contentY", std::max(top, std::min(max, p->property("contentY").toReal() + y - p->height() / 2 + item->height() / 2)));
            }
        }
        QTest::qWait(30);
        item = find(name);
        QVERIFY(item);
        QVERIFY2(item->isEnabled(), qPrintable(name + QStringLiteral(" is disabled")));
        const auto at = item->mapToScene(QPointF(item->width() / 2, item->height() / 2)).toPoint();
        QVERIFY2(QRect(QPoint(), m_window->size()).contains(at), qPrintable(name + QStringLiteral(" is off the screen")));
        QTest::mouseClick(m_window, Qt::LeftButton, {}, at);
        settle();
    }
    void type(const QString &field, const QString &text)
    {
        auto *f = find(field);
        QVERIFY2(f, qPrintable(field));
        QVERIFY(f->property("input").value<QQuickItem *>());
        f->setProperty("text", text);
    }
    void settle() { QTest::qWait(120); }
    void size(int w, int h)
    {
        m_window->resize(w, h);
        QTRY_COMPARE(m_window->contentItem()->size().toSize(), QSize(w, h));
        settle();
    }

    // Nothing may reach past the window sideways, and what can be tapped must be 44 px both ways
    // on a phone. Items inside a clipping scroller are measured sideways only.
    void audit(const QString &where)
    {
        const bool phone = m_window->width() < 860 || m_window->height() < 480;
        QStringList bad;
        walk(m_window->contentItem(), [&](QQuickItem *i) {
            if (!shown(i))
                return;
            const auto r = i->mapRectToScene(QRectF(0, 0, i->width(), i->height()));
            const auto name = QString::fromLatin1(i->metaObject()->className()) + QLatin1Char(' ') + i->objectName() + QLatin1Char(' ') + i->property("text").toString().left(40);
            const bool button = i->inherits("QQuickAbstractButton");
            const bool text = i->inherits("QQuickText") && !i->property("text").toString().isEmpty();
            if ((button || text || i->inherits("QQuickTextField")) && (r.left() < -1 || r.right() > m_window->width() + 1))
                bad << QStringLiteral("%1 reaches %2..%3").arg(name).arg(r.left()).arg(r.right());
            if (phone && button && i->isEnabled() && (r.width() < 43.5 || r.height() < 41.5)) {
                bad << QStringLiteral("%1 is %2x%3").arg(name).arg(r.width()).arg(r.height());
            }
            if (text)
                for (auto *p = i->parentItem(); p; p = p->parentItem())
                    if (p->inherits("QQuickAbstractButton")) {
                        const auto box = p->mapRectToScene(QRectF(0, 0, p->width(), p->height()));
                        if (r.top() + (i->height() - i->implicitHeight()) / 2 < box.top() - 1 || r.bottom() - (i->height() - i->implicitHeight()) / 2 > box.bottom() + 1)
                            bad << QStringLiteral("%1 is taller than its button").arg(name);
                        break;
                    }
            if (text && breaksAWord(i))
                bad << QStringLiteral("broken inside a word: %1").arg(i->property("text").toString());
            if (text && i->property("truncated").toBool() && !allowedToElide(i))
                bad << QStringLiteral("cut off: %1").arg(i->property("text").toString());
        });
        QVERIFY2(bad.isEmpty(), qPrintable(where + QStringLiteral(":\n  ") + bad.join(QStringLiteral("\n  "))));
    }
    // Only an address may break anywhere; a title or label breaks between words.
    static bool breaksAWord(QQuickItem *i)
    {
        enum { NoWrap = 0, WrapAnywhere = 3 };
        const int mode = i->property("wrapMode").toInt();
        if (mode == NoWrap || mode == WrapAnywhere)
            return false;
        const QFontMetricsF metrics(i->property("font").value<QFont>());
        const auto words = i->property("text").toString().split(QRegularExpression(QStringLiteral("\\s+")));
        return std::any_of(words.begin(), words.end(), [&](const QString &w) { return metrics.horizontalAdvance(w) > i->width() + 1; });
    }
    // Events' own words may be cut in a grid; the app's words may not.
    static bool allowedToElide(QQuickItem *i)
    {
        for (auto *p = i; p; p = p->parentItem())
            if (p->objectName().startsWith(QLatin1String("event-")) || p->objectName().startsWith(QLatin1String("row-")))
                return true;
        return false;
    }
    void shot(const QString &name)
    {
        settle();
        audit(name);
        const auto dir = qEnvironmentVariable("SHOTS");
        if (!dir.isEmpty())
            QVERIFY(m_window->grabWindow().save(dir + QStringLiteral("/calendar-") + name + QStringLiteral(".png")));
    }
    // One screen on a phone and on a desktop, light and dark.
    void shots(const QString &name)
    {
        for (const auto &[w, h, n] : {std::tuple{1280, 800, "desktop"}, {360, 720, "phone"}}) {
            size(w, h);
            for (const auto *mode : {"dark", "light"}) {
                m_theme->setMode(QString::fromLatin1(mode));
                shot(QStringLiteral("%1-%2-%3").arg(name, QLatin1String(n), QLatin1String(mode)));
            }
        }
    }
    static QDir qmlCache() { return QDir(QStandardPaths::writableLocation(QStandardPaths::CacheLocation) + QStringLiteral("/qmlcache")); }
    QVariant status(const char *key) { return m_backend->status()[QString::fromLatin1(key)]; }
    QJsonValue ask(const QString &method, const QJsonObject &params = {})
    {
        QJsonValue out;
        bool done = false;
        m_backend->run(method, params, [&](const QJsonObject &a) { out = a[QLatin1String("ok")]; done = true; });
        if (!QTest::qWaitFor([&] { return done; }))
            qWarning("no answer");
        return out;
    }
    void demo()
    {
        if (status("signed_in").toBool()) {
            m_backend->signOut();
            QTRY_VERIFY(!status("signed_in").toBool());
            settle();
        }
        click(QStringLiteral("try-demo"));
        QTRY_VERIFY(status("demo").toBool());
        settle();
    }
    void swipe(const QPoint &from, const QPoint &to)
    {
        static auto *finger = QTest::createTouchDevice();
        QTest::touchEvent(m_window, finger).press(0, from);
        for (int i = 1; i <= 8; ++i) {
            QTest::qWait(15);
            QTest::touchEvent(m_window, finger).move(0, from + (to - from) * i / 8);
        }
        QTest::touchEvent(m_window, finger).release(0, to);
        settle();
    }
    void closeSheet() { click(QStringLiteral("sheet-close")); }

    // The repeat rule in the only event with this title, as the stopped server has it in its file.
    static QByteArray storedRule(const TestServer &server, const QByteArray &title)
    {
        QFile f(server.file());
        if (!f.open(QIODevice::ReadOnly))
            return "no file";
        const auto all = f.readAll();
        const auto at = all.indexOf("SUMMARY:" + title + "\r\n");
        if (at < 0 || all.indexOf("SUMMARY:" + title + "\r\n", at + 1) >= 0)
            return "not one event";
        const auto from = all.lastIndexOf("BEGIN:VEVENT", at), to = all.indexOf("END:VEVENT", at);
        const auto rule = all.indexOf("RRULE:", from);
        return rule < 0 || rule > to ? QByteArray("none") : all.mid(rule + 6, all.indexOf("\r\n", rule) - rule - 6);
    }
    // A rule that the editor has no words for is named, stays as it was written when something else is changed, and
    // goes only for another choice.
    void aCustomRepeatStays(TestServer &server, const QJsonValue &calendar)
    {
        const auto idle = [&] {
            return QTest::qWaitFor([&] {
                if (!m_backend->syncing() && status("offline").toBool())
                    m_backend->sync();
                return !m_backend->syncing() && !status("offline").toBool() && status("pending").toInt() == 0;
            }, 20000);
        };
        const auto again = [&] {
            if (!server.serve())
                return false;
            m_backend->sync();
            QTest::qWait(50);
            return idle();
        };
        const auto repeat = [&] {
            auto now = find(QStringLiteral("event-repeat"))->property("current");
            if (now.metaType() == QMetaType::fromType<QJSValue>())
                now = now.value<QJSValue>().toVariant();
            return now.toMap()[QStringLiteral("label")].toString();
        };
        const auto open = [&](const char *row) {
            click(QString::fromLatin1(row));
            click(QStringLiteral("event-edit"));
            click(QStringLiteral("option-all"));
            QTRY_VERIFY(find(QStringLiteral("event-name")));
        };
        const auto today = QDate::currentDate();
        const QJsonObject weekly{{QStringLiteral("freq"), QStringLiteral("weekly")}, {QStringLiteral("weekdays"), QJsonArray{QStringLiteral("MO"), QStringLiteral("TU"), QStringLiteral("WE"), QStringLiteral("TH"), QStringLiteral("FR")}}};
        ask(QStringLiteral("event.save"), {{QStringLiteral("calendar"), calendar}, {QStringLiteral("fields"), QJsonObject{{QStringLiteral("title"), QStringLiteral("Board")}, {QStringLiteral("all_day"), true},
            {QStringLiteral("start"), today.toString(Qt::ISODate)}, {QStringLiteral("end"), today.addDays(1).toString(Qt::ISODate)}, {QStringLiteral("repeat"), weekly}}}});
        m_backend->sync();
        QVERIFY(idle());
        // No way in takes such a rule from outside: it is put into the server's file, in place of one just as long.
        const QByteArray preset = "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR", rule = "COUNT=100;FREQ=DAILY;INTERVAL=02";
        QCOMPARE(rule.size(), preset.size());
        QVERIFY(server.quit());
        QCOMPARE(storedRule(server, "Board"), preset);
        {
            QFile f(server.file());
            QVERIFY(f.open(QIODevice::ReadWrite));
            const auto at = f.readAll().indexOf("RRULE:" + preset);
            QVERIFY(at > 0 && f.seek(at + 6) && f.write(rule) == rule.size());
        }
        QVERIFY(again());

        open("row-Board");
        QCOMPARE(repeat(), QStringLiteral("Custom repeat"));
        shot(QStringLiteral("editor-custom-phone-light"));
        type(QStringLiteral("event-name"), QStringLiteral("Board meeting"));
        click(QStringLiteral("sheet-action"));
        QTRY_VERIFY(find(QStringLiteral("row-Board meeting")));
        QVERIFY(idle());
        QVERIFY(server.quit());
        QCOMPARE(storedRule(server, "Board meeting"), rule);
        QVERIFY(again());

        // Another choice taken back is no choice.
        open("row-Board meeting");
        click(QStringLiteral("event-repeat-button"));
        click(QStringLiteral("option-monthly"));
        click(QStringLiteral("event-repeat-button"));
        click(QStringLiteral("option-custom"));
        QCOMPARE(repeat(), QStringLiteral("Custom repeat"));
        type(QStringLiteral("event-place"), QStringLiteral("Room 2"));
        click(QStringLiteral("sheet-action"));
        QTRY_VERIFY(!find(QStringLiteral("event-name")));
        QVERIFY(idle());
        QVERIFY(server.quit());
        QCOMPARE(storedRule(server, "Board meeting"), rule);
        QVERIFY(again());

        // A refused change comes back: with the rule the event has now, unless the person chose another repeat.
        const auto view = ask(QStringLiteral("view"), {{QStringLiteral("from"), today.toString(Qt::ISODate)}, {QStringLiteral("days"), 1}}).toObject()[QLatin1String("days")].toArray()[0].toObject()[QLatin1String("all_day")].toArray();
        QJsonObject board;
        for (const auto &e : view)
            if (e.toObject()[QLatin1String("title")].toString() == QLatin1String("Board meeting"))
                board = e.toObject();
        const auto form = ask(QStringLiteral("event.edit"), {{QStringLiteral("calendar"), calendar}, {QStringLiteral("uid"), board[QLatin1String("uid")]}, {QStringLiteral("scope"), QStringLiteral("all")}}).toObject();
        const auto refused = [&](const char *was, const char *now, bool there) {
            const auto with = [&](const char *freq) { auto f = form; f[QLatin1String("repeat")] = QJsonObject{{QStringLiteral("freq"), QString::fromLatin1(freq)}}; return f; };
            QVariantMap p{{QStringLiteral("id"), 0}, {QStringLiteral("kind"), QStringLiteral("event.update")}, {QStringLiteral("calendar"), calendar.toVariant()},
                {QStringLiteral("fields"), with(now).toVariantMap()}, {QStringLiteral("base"), with(was).toVariantMap()}};
            if (there)
                p[QStringLiteral("uid")] = board[QLatin1String("uid")].toVariant();
            QMetaObject::invokeMethod(find(QStringLiteral("account")), "reopen", Q_ARG(QVariant, p));
            if (!QTest::qWaitFor([&] { return find(QStringLiteral("event-name")); }))
                return QStringLiteral("not opened");
            settle();
            auto options = find(QStringLiteral("event-repeat"))->property("options");
            if (options.metaType() == QMetaType::fromType<QJSValue>())
                options = options.value<QJSValue>().toVariant();
            const auto shows = repeat() + (options.toList().size() == 6 ? QStringLiteral(", custom offered") : QString()) + (find(QStringLiteral("event-rule-gone")) ? QStringLiteral(", said") : QString());
            closeSheet();
            return QTest::qWaitFor([&] { return !find(QStringLiteral("event-name")); }) ? shows : QStringLiteral("not closed");
        };
        QCOMPARE(refused("weekly", "weekly", true), QStringLiteral("Custom repeat, custom offered"));
        QCOMPARE(refused("custom", "custom", true), QStringLiteral("Custom repeat, custom offered"));
        QCOMPARE(refused("weekly", "monthly", true), QStringLiteral("Monthly, custom offered"));
        QCOMPARE(refused("custom", "custom", false), QStringLiteral("Never, said"));
        QCOMPARE(refused("weekly", "monthly", false), QStringLiteral("Monthly"));

        open("row-Board meeting");
        click(QStringLiteral("event-repeat-button"));
        click(QStringLiteral("option-yearly"));
        click(QStringLiteral("sheet-action"));
        QTRY_VERIFY(!find(QStringLiteral("event-name")));
        QVERIFY(idle());
        QVERIFY(server.quit());
        QCOMPARE(storedRule(server, "Board meeting"), QByteArray("FREQ=YEARLY"));
        QVERIFY(again());
    }

private Q_SLOTS:
    void initTestCase()
    {
        qInstallMessageHandler(collect);
        Shell::prepare();
        QVERIFY(qmlCache().removeRecursively());
        m_settings = std::make_unique<QSettings>(m_dir.filePath(QStringLiteral("settings.ini")), QSettings::IniFormat);
        m_secrets = std::make_unique<FakeKeyring>();
        m_secrets->readable = m_secrets->writable = false; // no keyring
        m_theme = std::make_unique<Theme>(m_settings.get());
        m_background = std::make_unique<Background>(m_settings.get());
        m_backend = std::make_unique<Backend>(m_dir.filePath(QStringLiteral("data")), m_secrets.get(), m_settings.get());
        m_engine = std::make_unique<QQmlApplicationEngine>();
        Shell::load(*m_engine, m_backend.get(), m_theme.get(), m_background.get());
        m_window = Shell::window(*m_engine);
        QVERIFY(m_window);
        m_window->show();
        QGuiApplication::setQuitOnLastWindowClosed(false);
        // First another copy of the app has the folder. The window says so and offers no sign-in, which would
        // write over the copy there.
        const auto data = m_dir.filePath(QStringLiteral("data"));
        QVERIFY(QDir().mkpath(data) && QFile::setPermissions(data, QFile::ReadOwner | QFile::WriteOwner | QFile::ExeOwner));
        const int other = ::open(qPrintable(data), O_RDONLY | O_DIRECTORY | O_CLOEXEC);
        QCOMPARE(::flock(other, LOCK_EX | LOCK_NB), 0);
        m_backend->start();
        QTRY_VERIFY(find(QStringLiteral("blocked-text")));
        QCOMPARE(find(QStringLiteral("blocked-text"))->property("text").toString(), m_backend->blocked());
        QVERIFY(!find(QStringLiteral("try-demo")) && !find(QStringLiteral("signin")) && !find(QStringLiteral("own-server")));
        if (QCoreApplication::arguments().contains(QStringLiteral("signIn")))
            shots(QStringLiteral("blocked"));
        ::close(other);
        click(QStringLiteral("blocked-retry"));
        QTRY_VERIFY(m_backend->ready() && find(QStringLiteral("try-demo")));
        QVERIFY(!find(QStringLiteral("blocked")));
        m_theme->setMode(QStringLiteral("light"));
    }

    // Compiled screens in the user's cache would outlive an update: in a Flatpak every file has the same date.
    void noScreenIsKeptForTheNextVersion()
    {
        QCOMPARE(qmlCache().entryList(QDir::Files), QStringList());
    }

    void signIn()
    {
        for (const auto &[w, h, n] : {std::tuple{360, 720, "phone"}, {1280, 800, "desktop"}, {720, 360, "landscape"}}) {
            size(w, h);
            for (const auto *mode : {"light", "dark"}) {
                m_theme->setMode(QString::fromLatin1(mode));
                shot(QStringLiteral("signin-%1-%2").arg(QLatin1String(n), QLatin1String(mode)));
            }
        }
        m_theme->setMode(QStringLiteral("light"));
        QVERIFY(find(QStringLiteral("operator-line")));
        if (KY_BRAND_KROTRI) {
            // Krotri Account first; a self-hosted server is the second choice.
            QVERIFY(!find(QStringLiteral("server")));
            QVERIFY(find(QStringLiteral("hosted-signin")));
            QVERIFY(!find(QStringLiteral("hosted-signin"))->isEnabled());
            QVERIFY(find(QStringLiteral("legal-eula")) && find(QStringLiteral("legal-privacy")));
            QVERIFY(find(QStringLiteral("own-server"))->mapToScene({}).y() > find(QStringLiteral("hosted-signin"))->mapToScene({}).y());
            click(QStringLiteral("own-server"));
            for (const auto &[w, h, n] : {std::tuple{1280, 800, "desktop"}, {720, 360, "landscape"}, {360, 720, "phone"}}) {
                size(w, h);
                for (const auto *mode : {"dark", "light"}) {
                    m_theme->setMode(QString::fromLatin1(mode));
                    shot(QStringLiteral("ownserver-%1-%2").arg(QLatin1String(n), QLatin1String(mode)));
                }
            }
            // At a Krotri address there is no password field to type into, however it is spelled.
            type(QStringLiteral("server"), QStringLiteral("cal.example.com"));
            type(QStringLiteral("password"), QStringLiteral("typed too early"));
            for (const auto *address : {"calendar.krotri.app", "HTTPS://Krotri.App.:443/login", "krotri\u3002app"}) {
                type(QStringLiteral("server"), QString::fromUtf8(address));
                QTRY_VERIFY(!find(QStringLiteral("password")));
                QVERIFY(!find(QStringLiteral("signin")) && !find(QStringLiteral("username")));
                QTRY_VERIFY(find(QStringLiteral("signin-error"))); // it has no size until the page is laid out
                QVERIFY(find(QStringLiteral("signin-error"))->property("text").toString().contains(QStringLiteral("Krotri Account")));
                if (address[0] == 'c')
                    shot(QStringLiteral("krotri-address-phone-light"));
                type(QStringLiteral("server"), QStringLiteral("krotri.app.example.com"));
                QTRY_VERIFY(find(QStringLiteral("password")));
                QCOMPARE(find(QStringLiteral("password"))->property("text").toString(), QString());
                QTRY_VERIFY(!find(QStringLiteral("signin-error")));
            }
            click(QStringLiteral("signin-back"));
            QVERIFY(find(QStringLiteral("hosted-signin")) && !find(QStringLiteral("server")));
        } else {
            QVERIFY(find(QStringLiteral("server")));
            QVERIFY(!find(QStringLiteral("hosted-signin")));
        }
    }

    void pages_data()
    {
        QTest::addColumn<int>("w");
        QTest::addColumn<int>("h");
        QTest::addColumn<QString>("shape");
        QTest::newRow("phone") << 360 << 720 << QStringLiteral("phone");
        QTest::newRow("landscape") << 720 << 360 << QStringLiteral("landscape");
        QTest::newRow("desktop") << 1280 << 800 << QStringLiteral("desktop");
    }
    void pages()
    {
        QFETCH(int, w);
        QFETCH(int, h);
        QFETCH(QString, shape);
        size(w, h);
        demo();
        for (const auto *mode : {"light", "dark"}) {
            m_theme->setMode(QString::fromLatin1(mode));
            const auto name = [&](const char *page) { return QStringLiteral("%1-%2-%3").arg(QLatin1String(page), shape, QLatin1String(mode)); };
            click(QStringLiteral("nav-calendar"));
            for (const auto *view : {"month", "week", "workweek", "day", "agenda"}) {
                if (find(QStringLiteral("views"))) {
                    click(QStringLiteral("segment-") + QLatin1String(view));
                } else {
                    click(QStringLiteral("view-menu"));
                    if (!find(QStringLiteral("option-") + QLatin1String(view))) { // five days do not fit an upright phone
                        QCOMPARE(QLatin1String(view), QLatin1String("workweek"));
                        QCOMPARE(shape, QStringLiteral("phone"));
                        QTest::keyClick(m_window, Qt::Key_Escape);
                        settle();
                        continue;
                    }
                    click(QStringLiteral("option-") + QLatin1String(view));
                }
                if (auto *hours = find(QStringLiteral("time-flick"))) // the working day, whenever this runs
                    hours->setProperty("contentY", hours->property("contentHeight").toReal() * 9.4 / 25);
                shot(name(view));
            }
            QVERIFY(find(QStringLiteral("row-Team sync"))); // the agenda starts today
            for (const auto *page : {"tasks", "invitations", "settings"}) {
                click(QStringLiteral("nav-") + QLatin1String(page));
                shot(name(page));
            }
            auto *settings = find(QStringLiteral("settings"));
            QVERIFY(settings);
            settings->setProperty("contentY", settings->property("contentHeight").toReal() - settings->height());
            shot(name("settings-end"));
            QVERIFY(find(QStringLiteral("operator-line")));
            QVERIFY(find(QStringLiteral("demo-banner")));

            click(QStringLiteral("nav-calendar"));
            click(QStringLiteral("row-Team sync"));
            shot(name("event"));
            closeSheet();
            click(find(QStringLiteral("fab")) ? QStringLiteral("fab") : QStringLiteral("new-event"));
            shot(name("editor"));
            closeSheet();
            click(QStringLiteral("nav-tasks"));
            click(QStringLiteral("task-Plan the summer trip"));
            shot(name("task"));
            closeSheet();
        }
        m_theme->setMode(QStringLiteral("light"));
    }

    void eventLifeOnAPhone()
    {
        size(360, 720);
        demo();
        m_backend->setSetting(QStringLiteral("calendar/view"), QStringLiteral("week"));
        click(QStringLiteral("nav-calendar"));
        click(QStringLiteral("view-menu"));
        click(QStringLiteral("option-week"));
        // A tap on a free half hour starts an event there.
        const auto today = QDate::currentDate();
        auto *slots_ = find(QStringLiteral("slots-") + today.toString(Qt::ISODate));
        QVERIFY(slots_);
        auto *flick = find(QStringLiteral("time-flick"));
        flick->setProperty("contentY", 14 * 88);
        settle();
        QTest::mouseClick(m_window, Qt::LeftButton, {}, slots_->mapToScene(QPointF(slots_->width() / 2, 15.6 * 88)).toPoint());
        settle();
        QVERIFY(find(QStringLiteral("event-name")));
        type(QStringLiteral("event-name"), QStringLiteral("Tapped"));
        click(QStringLiteral("event-repeat-button"));
        click(QStringLiteral("option-weekly"));
        QVERIFY(find(QStringLiteral("weekday-MO")));
        shot(QStringLiteral("editor-weekly-phone-light"));
        click(QStringLiteral("sheet-action"));
        QTRY_VERIFY(!find(QStringLiteral("event-name")));
        const auto listed = [&](const QDate &d) {
            QStringList out;
            const auto view = ask(QStringLiteral("view"), {{QStringLiteral("from"), d.toString(Qt::ISODate)}, {QStringLiteral("days"), 1}, {QStringLiteral("min_minutes"), 30}}).toObject();
            const auto timed = view[QLatin1String("days")].toArray()[0].toObject()[QLatin1String("timed")].toArray();
            for (const auto &e : timed)
                out << e.toObject()[QLatin1String("title")].toString() + QLatin1Char('@') + QString::number(e.toObject()[QLatin1String("start_min")].toInt());
            return out;
        };
        QTRY_VERIFY(listed(today).contains(QStringLiteral("Tapped@930")));
        QVERIFY(listed(today.addDays(7)).contains(QStringLiteral("Tapped@930")));

        // Change only this one, then delete the whole series.
        click(QStringLiteral("view-menu"));
        click(QStringLiteral("option-agenda"));
        click(QStringLiteral("row-Tapped"));
        click(QStringLiteral("event-edit"));
        click(QStringLiteral("option-this"));
        type(QStringLiteral("event-name"), QStringLiteral("Only today"));
        click(QStringLiteral("sheet-action"));
        QTRY_VERIFY2(!find(QStringLiteral("event-name")), qPrintable(find(QStringLiteral("event-editor")) ? QString() : QStringLiteral("the editor stayed open")));
        QTRY_VERIFY(listed(today).contains(QStringLiteral("Only today@930")));
        QVERIFY(listed(today.addDays(7)).contains(QStringLiteral("Tapped@930")));
        click(QStringLiteral("row-Only today"));
        click(QStringLiteral("event-delete"));
        shot(QStringLiteral("delete-phone-light"));
        click(QStringLiteral("confirm-second"));
        QTRY_VERIFY(!listed(today).contains(QStringLiteral("Only today@930")));
        QVERIFY(!listed(today.addDays(7)).contains(QStringLiteral("Tapped@930")));
    }

    void unsavedWorkIsNotLostByAccident()
    {
        click(QStringLiteral("fab"));
        type(QStringLiteral("event-name"), QStringLiteral("Half written"));
        QTest::keyClick(m_window, Qt::Key_Escape);
        settle();
        click(QStringLiteral("confirm-cancel"));
        QVERIFY(find(QStringLiteral("event-name")));
        closeSheet();
        click(QStringLiteral("confirm-action"));
        QTRY_VERIFY(!find(QStringLiteral("event-name")));
    }

    void focusedFieldStaysAboveTheKeyboard()
    {
        click(QStringLiteral("fab"));
        auto *notes = find(QStringLiteral("event-notes"));
        QVERIFY(notes);
        auto *input = notes->property("input").value<QQuickItem *>();
        input->forceActiveFocus();
        size(360, 400); // what a phone shell leaves when its keyboard is up
        const auto r = input->mapRectToScene(QRectF(0, 0, input->width(), 44));
        QVERIFY2(r.top() >= 56 && r.bottom() <= 400, qPrintable(QStringLiteral("%1..%2").arg(r.top()).arg(r.bottom())));
        shot(QStringLiteral("keyboard-phone-light"));
        size(360, 720);
        closeSheet();
    }

    void timeAndDatePickers()
    {
        click(QStringLiteral("fab"));
        click(QStringLiteral("starts-time"));
        QTRY_VERIFY(find(QStringLiteral("hours")));
        shot(QStringLiteral("time-phone-light"));
        QCOMPARE(find(QStringLiteral("hours"))->property("currentIndex").toInt(), find(QStringLiteral("starts-time"))->property("date").toDateTime().time().hour());
        find(QStringLiteral("hours"))->setProperty("currentIndex", 8);
        find(QStringLiteral("minutes"))->setProperty("currentIndex", 45);
        QTest::qWait(400);
        click(QStringLiteral("time-ok"));
        QCOMPARE(find(QStringLiteral("starts"))->property("date").toDateTime().time(), QTime(8, 45));
        // The end moves along.
        QCOMPARE(find(QStringLiteral("ends"))->property("date").toDateTime().time(), QTime(9, 45));
        click(QStringLiteral("starts-date"));
        shot(QStringLiteral("date-phone-light"));
        const auto day = QDate::currentDate().addDays(1);
        click(QStringLiteral("mini-") + day.toString(Qt::ISODate));
        QCOMPARE(find(QStringLiteral("starts"))->property("date").toDateTime().date(), day);
        closeSheet();
        click(QStringLiteral("confirm-action"));
    }

    void tasksAndInvitations()
    {
        click(QStringLiteral("nav-tasks"));
        click(QStringLiteral("tick-Send the planning notes"));
        QTRY_VERIFY(!find(QStringLiteral("task-Send the planning notes")));
        click(QStringLiteral("show-done"));
        QTRY_VERIFY(find(QStringLiteral("task-Send the planning notes")));
        click(QStringLiteral("new-task"));
        type(QStringLiteral("task-name"), QStringLiteral("Buy stamps"));
        click(QStringLiteral("sheet-action"));
        QTRY_VERIFY(find(QStringLiteral("task-Buy stamps")));
        click(QStringLiteral("task-Buy stamps"));
        click(QStringLiteral("task-delete"));
        click(QStringLiteral("confirm-action"));
        QTRY_VERIFY(!find(QStringLiteral("task-Buy stamps")));

        QCOMPARE(status("invitations").toInt(), 1);
        click(QStringLiteral("nav-invitations"));
        click(QStringLiteral("segment-ACCEPTED"));
        QTRY_COMPARE(status("invitations").toInt(), 0);
    }

    // More tasks than fit: the first is on top, the list starts there, and new data leaves it where it was.
    void longLists()
    {
        size(360, 720);
        demo();
        for (int i = 1; i <= 30; ++i)
            ask(QStringLiteral("task.save"), {{QStringLiteral("calendar"), QStringLiteral("demo-tasks")},
                {QStringLiteral("fields"), QJsonObject{{QStringLiteral("title"), QStringLiteral("Step %1").arg(i, 2, 10, QLatin1Char('0'))}, {QStringLiteral("due"), QDate::currentDate().addDays(100 + i).toString(Qt::ISODate)}}}});
        click(QStringLiteral("nav-calendar"));
        const auto again = [&] { m_backend->call(QStringLiteral("calendar.show"), {{QStringLiteral("id"), QStringLiteral("demo-work")}, {QStringLiteral("visible"), true}}, {}); settle(); settle(); };
        again();
        click(QStringLiteral("nav-tasks"));
        auto *list = find(QStringLiteral("task-list"));
        QTRY_VERIFY(list->property("count").toInt() > 30);
        const auto top = [&](const QString &name) { return find(name)->mapToItem(list, QPointF(0, 0)).y(); };
        QVERIFY(find(QStringLiteral("task-Send the planning notes")));
        QVERIFY(top(QStringLiteral("task-Send the planning notes")) >= 0 && top(QStringLiteral("task-Send the planning notes")) < 40);
        QVERIFY(!find(QStringLiteral("task-Step 30")) || top(QStringLiteral("task-Step 30")) > list->height());
        click(QStringLiteral("task-Send the planning notes"));
        closeSheet();
        list->setProperty("contentY", 1200);
        settle();
        QVERIFY(find(QStringLiteral("task-Step 15")) && top(QStringLiteral("task-Step 14")) < top(QStringLiteral("task-Step 15")));
        const auto before = top(QStringLiteral("task-Step 15"));
        const int count = list->property("count").toInt();
        m_backend->call(QStringLiteral("task.save"), {{QStringLiteral("calendar"), QStringLiteral("demo-tasks")},
            {QStringLiteral("fields"), QVariantMap{{QStringLiteral("title"), QStringLiteral("Last")}, {QStringLiteral("due"), QDate::currentDate().addDays(300).toString(Qt::ISODate)}}}}, {});
        QTRY_COMPARE(list->property("count").toInt(), count + 1);
        settle();
        QVERIFY(find(QStringLiteral("task-Step 15")));
        QCOMPARE(top(QStringLiteral("task-Step 15")), before);
        QMetaObject::invokeMethod(list, "positionViewAtEnd");
        settle();
        QVERIFY(find(QStringLiteral("show-done")));
    }

    // Enter saves as the button does: once, and not while the last answer is on its way.
    void enterFollowsTheButton()
    {
        size(360, 720);
        demo();
        const auto press = [&](const char *field, int times) {
            find(QString::fromLatin1(field))->property("input").value<QQuickItem *>()->forceActiveFocus();
            for (int i = 0; i < times; ++i)
                QTest::keyClick(m_window, Qt::Key_Return);
        };
        const auto count = [&](const QString &title) {
            int n = 0;
            const auto open = ask(QStringLiteral("tasks")).toObject()[QLatin1String("open")].toArray();
            for (const auto &t : open)
                n += t.toObject()[QLatin1String("title")].toString() == title;
            const auto days = ask(QStringLiteral("view"), {{QStringLiteral("from"), QDate::currentDate().toString(Qt::ISODate)}, {QStringLiteral("days"), 2}}).toObject()[QLatin1String("days")].toArray();
            for (const auto &d : days)
                for (const auto *part : {"timed", "all_day"})
                    for (const auto &e : d.toObject()[QLatin1String(part)].toArray())
                        n += e.toObject()[QLatin1String("title")].toString() == title;
            return n;
        };
        click(QStringLiteral("nav-calendar"));
        click(QStringLiteral("fab"));
        press("event-name", 1); // no title: refused in the same words as the button's
        QTRY_VERIFY(find(QStringLiteral("event-name")));
        type(QStringLiteral("event-name"), QStringLiteral("Typed fast"));
        click(QStringLiteral("all-day"));
        press("event-name", 3);
        QTRY_VERIFY(!find(QStringLiteral("event-name")));
        settle();
        QCOMPARE(count(QStringLiteral("Typed fast")), 1);
        click(QStringLiteral("nav-tasks"));
        click(QStringLiteral("new-task"));
        type(QStringLiteral("task-name"), QStringLiteral("Typed fast too"));
        press("task-name", 3);
        QTRY_VERIFY(!find(QStringLiteral("task-name")));
        settle();
        QCOMPARE(count(QStringLiteral("Typed fast too")), 1);
        click(QStringLiteral("nav-settings"));
        const auto calendars = status("calendars").toList().size();
        click(QStringLiteral("add-calendar"));
        click(QStringLiteral("option-tasks"));
        type(QStringLiteral("calendar-name"), QStringLiteral("Once"));
        press("calendar-name", 3);
        QTRY_VERIFY(!find(QStringLiteral("calendar-name")));
        settle();
        QCOMPARE(status("calendars").toList().size(), calendars + 1);
    }

    // What a server sends is text, and only https:// links can be opened.
    void serverTextIsOnlyText()
    {
        size(360, 720);
        demo();
        click(QStringLiteral("nav-calendar"));
        // Every icon button's tooltip: its label can be a calendar's name.
        int tips = 0;
        walk(m_window->contentItem(), [&](QQuickItem *i) {
            if (auto *tip = i->findChild<QObject *>(QStringLiteral("tip"), Qt::FindDirectChildrenOnly)) {
                ++tips;
                QCOMPARE(tip->property("contentItem").value<QObject *>()->property("textFormat").toInt(), int(Qt::PlainText));
            }
        });
        QVERIFY(tips > 0);
        auto *account = find(QStringLiteral("account"));
        const auto shows = [&](const char *url) {
            const QVariantMap event{{QStringLiteral("title"), QStringLiteral("<b>Bold</b> <img src='https://x.example/a.png'>")}, {QStringLiteral("description"), QStringLiteral("<a href='https://x.example'>here</a>")},
                {QStringLiteral("uid"), QStringLiteral("x")}, {QStringLiteral("start"), QStringLiteral("2026-12-22")}, {QStringLiteral("end"), QStringLiteral("2026-12-23")}, {QStringLiteral("all_day"), true},
                {QStringLiteral("meeting_url"), QString::fromLatin1(url)}, {QStringLiteral("files"), QVariantList{QVariantMap{{QStringLiteral("name"), QStringLiteral("Plan")}, {QStringLiteral("url"), QString::fromLatin1(url)}}}}};
            QMetaObject::invokeMethod(account, "showEvent", Q_ARG(QVariant, event));
            settle();
            int links = 0;
            walk(m_window->contentItem(), [&](QQuickItem *i) {
                links += i->inherits("QQuickAbstractButton") && (i->property("text") == QStringLiteral("Join the meeting") || i->property("text") == QStringLiteral("Plan"));
                if (i->inherits("QQuickText") && i->property("text").toString().contains(QLatin1Char('<')))
                    QCOMPARE(i->property("textFormat").toInt(), int(Qt::PlainText));
            });
            closeSheet();
            return links;
        };
        QCOMPARE(shows("https://meet.example/1"), 2);
        for (const auto *url : {"http://meet.example/1", "file:///etc/passwd", "javascript:alert(1)", "HTTPS.example"})
            QCOMPARE(shows(url), 0);
    }

    // What is not shown, or was lost, is said.
    void whatIsMissingIsSaid()
    {
        size(360, 720);
        demo();
        click(QStringLiteral("nav-calendar"));
        auto *notices = find(QStringLiteral("notices"));
        const auto says = [&](const QVariantMap &more, const char *words) {
            auto st = m_backend->status();
            st.insert(more);
            notices->setProperty("st", st);
            settle();
            bool said = false;
            walk(notices, [&](QQuickItem *i) { said |= i->isVisible() && i->property("text").toString().contains(QLatin1String(words)); });
            return said;
        };
        const auto l1 = [](const char *text) { return QString::fromUtf8(text); };
        QVERIFY(!says({}, "could not be") && !says({}, "encrypted calendar") && !says({}, "The server did not say"));
        QVERIFY(says({{QStringLiteral("unread"), 1}}, "One entry from the server could not be read"));
        QVERIFY(says({{QStringLiteral("unread"), 3}}, "3 entries from the server could not be read"));
        QVERIFY(says({{QStringLiteral("sealed"), -1}}, "did not say whether you have"));
        QVERIFY(says({{QStringLiteral("sealed"), 2}}, "2 end-to-end encrypted calendars are not shown"));
        QVERIFY(says({{QStringLiteral("save_failed"), true}}, "cannot save right now"));
        QVERIFY(says({{QStringLiteral("aside"), 1}}, "It was put aside, not deleted"));
        QVERIFY(find(QStringLiteral("aside-action")));
        shots(QStringLiteral("aside"));
        size(360, 720);
        QVERIFY(says({{QStringLiteral("save_unsure"), true}}, "the disk reported an error with it"));
        shots(QStringLiteral("save-unsure"));
        size(360, 720);
        // What is not known is not called "not saved".
        const auto problem = [&](bool unclear) { return QVariantMap{{QStringLiteral("problems"), QVariantList{QVariantMap{{QStringLiteral("id"), 3}, {QStringLiteral("kind"), l1("event.update")}, {QStringLiteral("title"), l1("Lunch")}, {QStringLiteral("message"), l1("The reason.")}, {QStringLiteral("unclear"), unclear}}}}}; };
        QVERIFY(says(problem(false), "was not saved"));
        QVERIFY(says(problem(true), "The reason.") && !says(problem(true), "was not saved"));
    }

    // New items without a clear answer: one notice for all, which can wait. The sheet has every answer for each,
    // names what the server holds, and closing it answers nothing.
    void unclearItemsWaitForAnAnswer()
    {
        size(360, 720);
        demo();
        click(QStringLiteral("nav-calendar"));
        const auto l1 = [](const char *text) { return QString::fromUtf8(text); };
        const auto like = [&](const char *uid, const char *title, const char *start) { return QVariantMap{{QStringLiteral("uid"), l1(uid)}, {QStringLiteral("title"), l1(title)}, {QStringLiteral("start"), l1(start)}, {QStringLiteral("all_day"), false}}; };
        const auto item = [&](int id, const char *title, const QVariantList &alike, bool hidden) {
            return QVariantMap{{QStringLiteral("id"), id}, {QStringLiteral("kind"), l1("event.create")}, {QStringLiteral("title"), l1(title)}, {QStringLiteral("start"), l1("2026-12-24T12:00:00Z")}, {QStringLiteral("like"), alike}, {QStringLiteral("hidden"), hidden}};
        };
        const QVariantList items{item(7, "Lunch", {like("x", "Lunch with the whole team", "2026-12-24T12:00:00Z"), like("y", "Lunch", "2026-12-25T12:00:00Z")}, false),
            item(8, "Dentist", {}, false), item(9, "A title that is much longer than any phone is wide, as some of them are", {}, true)};
        auto *notices = find(QStringLiteral("notices"));
        auto st = m_backend->status();
        st.insert(QStringLiteral("unclear"), items);
        notices->setProperty("st", st);
        settle();
        QCOMPARE(find(QStringLiteral("unclear"))->property("text").toString(), QStringLiteral("The server did not say whether it saved 3 new items."));
        shots(QStringLiteral("unclear-notice"));
        size(360, 720);
        click(QStringLiteral("unclear-action"));
        auto *sheet = find(QStringLiteral("account"))->findChild<QObject *>(QStringLiteral("unclear-sheet"));
        QVERIFY(sheet && sheet->property("opened").toBool());
        sheet->setProperty("items", items);
        settle();
        for (const auto *name : {"unclear-7-like-0", "unclear-7-like-1", "unclear-7-saved", "unclear-7-again", "unclear-8-saved", "unclear-8-again", "unclear-9-again", "unclear-later"})
            QVERIFY2(find(QString::fromLatin1(name)), name);
        QVERIFY(!find(QStringLiteral("unclear-8-like-0")));
        QVERIFY(find(QStringLiteral("unclear-7-like-0"))->property("text").toString().contains(QStringLiteral("Lunch with the whole team")));
        shots(QStringLiteral("unclear"));
        size(360, 720);
        const int revision = m_backend->revision();
        click(QStringLiteral("unclear-later"));
        QTRY_VERIFY(!sheet->property("visible").toBool());
        QCOMPARE(m_backend->revision(), revision); // nothing was asked of the engine
    }

    // Reminders name nothing until the person says so, next to one sentence about the locked screen.
    void remindersNameNothingAtFirst()
    {
        size(360, 720);
        demo();
        click(QStringLiteral("nav-settings"));
        QVERIFY(!m_backend->setting(QStringLiteral("reminders/details"), false).toBool());
        auto *toggle = find(QStringLiteral("details"));
        QVERIFY(toggle && !toggle->property("checked").toBool());
        QVERIFY(toggle->property("note").toString().contains(QStringLiteral("locked screen")));
        auto *page = find(QStringLiteral("settings"));
        const auto reveal = [&] { page->setProperty("contentY", std::min(page->property("contentHeight").toReal() - page->height(), find(QStringLiteral("details"))->mapToItem(page, QPointF(0, 0)).y() + page->property("contentY").toReal() - 300)); };
        for (const auto &[w, h, n] : {std::tuple{1280, 800, "desktop"}, {360, 720, "phone"}}) {
            size(w, h);
            reveal();
            for (const auto *mode : {"dark", "light"}) {
                m_theme->setMode(QString::fromLatin1(mode));
                shot(QStringLiteral("reminders-%1-%2").arg(QLatin1String(n), QLatin1String(mode)));
            }
        }
        click(QStringLiteral("details"));
        QVERIFY(m_backend->setting(QStringLiteral("reminders/details"), false).toBool());
        click(QStringLiteral("details"));
        QVERIFY(!m_backend->setting(QStringLiteral("reminders/details"), true).toBool());
    }

    // Closing the window, and adding a step to a task, do not drop what is being written.
    void aDraftIsNotDroppedInPassing()
    {
        size(360, 720);
        demo();
        click(QStringLiteral("nav-calendar"));
        click(QStringLiteral("fab"));
        type(QStringLiteral("event-name"), QStringLiteral("Half written"));
        m_window->close();
        settle();
        QVERIFY(m_window->isVisible());
        shot(QStringLiteral("close-phone-light"));
        click(QStringLiteral("confirm-cancel"));
        QCOMPARE(find(QStringLiteral("event-name"))->property("text").toString(), QStringLiteral("Half written"));
        m_window->close();
        settle();
        click(QStringLiteral("confirm-action"));
        QTRY_VERIFY(!m_window->isVisible());
        m_window->show();
        settle();
        closeSheet();
        click(QStringLiteral("confirm-action"));
        QTRY_VERIFY(!find(QStringLiteral("event-name")));
        m_window->close(); // nothing to ask about
        settle();
        QVERIFY(!m_window->isVisible());
        m_window->show();
        settle();
        click(QStringLiteral("nav-tasks"));
        click(QStringLiteral("task-Plan the summer trip"));
        type(QStringLiteral("task-name"), QStringLiteral("Plan the winter trip"));
        click(QStringLiteral("task-step"));
        QTRY_VERIFY(find(QStringLiteral("task-name")) && find(QStringLiteral("task-name"))->property("text").toString().isEmpty());
        closeSheet();
        QTRY_VERIFY(find(QStringLiteral("task-Plan the winter trip")));
    }

    // The keys for a new event or task do nothing while a sheet is open: what is being written there stays.
    void theNewKeysLeaveAnOpenSheetAlone()
    {
        size(1280, 800);
        demo();
        const auto keys = [&] { QTest::keyClick(m_window, Qt::Key_N, Qt::ControlModifier); settle(); };
        const auto text = [&](const char *field) { auto *f = find(QString::fromLatin1(field)); return f ? f->property("text").toString() : QStringLiteral("not shown"); };
        for (const auto &[page, field, action] : {std::array{"nav-calendar", "event-name", "event"}, std::array{"nav-tasks", "task-name", "task"}}) {
            click(QString::fromLatin1(page));
            keys();
            QVERIFY2(find(QString::fromLatin1(field)), action); // without a sheet they open one
            type(QString::fromLatin1(field), QStringLiteral("Half written"));
            keys();
            QCOMPARE(text(field), QStringLiteral("Half written"));
            closeSheet();
            click(QStringLiteral("confirm-action")); // still something to ask about
            QTRY_VERIFY(!find(QString::fromLatin1(field)));
        }
        // An event that is only looked at stays in front too.
        click(QStringLiteral("nav-calendar"));
        click(QStringLiteral("segment-agenda"));
        click(QStringLiteral("row-Team sync"));
        QTRY_VERIFY(find(QStringLiteral("event-edit")));
        keys();
        QVERIFY(find(QStringLiteral("event-edit")) && !find(QStringLiteral("event-name")));
        closeSheet();
        keys();
        QVERIFY(find(QStringLiteral("event-name")));
        closeSheet();
        QTRY_VERIFY(!find(QStringLiteral("event-name")));
    }

    // Another first day moves the last one by as many days, also over a night when the clock changes.
    void aMoveKeepsTheTimeOfDay_data()
    {
        QTest::addColumn<bool>("allDay");
        QTest::addColumn<QDateTime>("start");
        QTest::addColumn<QDateTime>("end");
        QTest::addColumn<int>("days");
        QTest::addColumn<QDateTime>("moved");
        const auto at = [](const char *t) { return QDateTime::fromString(QString::fromLatin1(t), Qt::ISODate); };
        // In London the clock goes forward on 28 March 2027 and back on 31 October 2027.
        QTest::newRow("timed, forward") << false << at("2027-03-26T10:00") << at("2027-03-27T12:00") << 1 << at("2027-03-28T12:00");
        QTest::newRow("timed, back") << false << at("2027-10-29T10:00") << at("2027-10-30T12:00") << 1 << at("2027-10-31T12:00");
        QTest::newRow("all day, forward") << true << at("2027-03-26T00:00") << at("2027-03-28T00:00") << 1 << at("2027-03-29T00:00");
        QTest::newRow("all day, forward and earlier") << true << at("2027-03-28T00:00") << at("2027-03-29T00:00") << -1 << at("2027-03-28T00:00");
        QTest::newRow("all day, back") << true << at("2027-10-30T00:00") << at("2027-10-31T00:00") << 1 << at("2027-11-01T00:00");
        QTest::newRow("the hour that comes twice") << false << at("2027-10-31T00:30:00Z") << at("2027-10-31T01:15:00Z") << 1 << at("2027-11-01T02:15");
    }
    void aMoveKeepsTheTimeOfDay()
    {
        QFETCH(bool, allDay);
        QFETCH(QDateTime, start);
        QFETCH(QDateTime, end);
        QFETCH(int, days);
        QFETCH(QDateTime, moved);
        QCOMPARE(QTimeZone::systemTimeZoneId(), QByteArray("Europe/London"));
        size(360, 720);
        demo();
        click(QStringLiteral("nav-calendar"));
        click(QStringLiteral("fab"));
        const auto name = QStringLiteral("Moved ") + QString::fromLatin1(QTest::currentDataTag());
        type(QStringLiteral("event-name"), name);
        if (allDay)
            click(QStringLiteral("all-day"));
        const auto set = [&](const char *row, const QDateTime &t) { QMetaObject::invokeMethod(find(QString::fromLatin1(row)), "changed", Q_ARG(QVariant, t.toLocalTime())); };
        const auto shows = [&](const char *row) { return find(QString::fromLatin1(row))->property("date").toDateTime().toLocalTime().toString(Qt::ISODate); };
        set("starts", start);
        set("ends", end);
        // As a tap in the month of "Starts" does it.
        QMetaObject::invokeMethod(find(QStringLiteral("starts-date")), "picked", Q_ARG(QVariant, start.toLocalTime().date().addDays(days).startOfDay()));
        settle();
        QCOMPARE(shows("ends"), moved.toString(Qt::ISODate));
        click(QStringLiteral("sheet-action"));
        QTRY_VERIFY(!find(QStringLiteral("event-name")));
        // What was saved ends on that day and not the day after.
        const auto on = [&](const QDate &d) { return QString::fromUtf8(QJsonDocument(ask(QStringLiteral("view"), {{QStringLiteral("from"), d.toString(Qt::ISODate)}, {QStringLiteral("days"), 1}, {QStringLiteral("min_minutes"), 30}}).toObject()).toJson()).contains(name); };
        QVERIFY(on(start.toLocalTime().date().addDays(days)));
        QVERIFY(on(moved.date()));
        QVERIFY(!on(moved.date().addDays(1)));
    }

    // An all-day event of one day saves, whatever order its hidden times are in.
    void oneAllDayWithTheHiddenTimesReversed()
    {
        size(360, 720);
        demo();
        click(QStringLiteral("nav-calendar"));
        click(QStringLiteral("fab"));
        const auto name = QStringLiteral("One whole day");
        type(QStringLiteral("event-name"), name);
        const auto set = [&](const char *row, const QDateTime &t) { QMetaObject::invokeMethod(find(QString::fromLatin1(row)), "changed", Q_ARG(QVariant, t)); };
        const QDate day(2027, 5, 12);
        set("starts", QDateTime(day, QTime(23, 0)));
        set("ends", QDateTime(day, QTime(8, 0)));
        click(QStringLiteral("all-day"));
        settle();
        click(QStringLiteral("sheet-action"));
        QTRY_VERIFY(!find(QStringLiteral("event-name")));
        const auto on = [&](const QDate &d) { return QString::fromUtf8(QJsonDocument(ask(QStringLiteral("view"), {{QStringLiteral("from"), d.toString(Qt::ISODate)}, {QStringLiteral("days"), 1}, {QStringLiteral("min_minutes"), 30}}).toObject()).toJson()).contains(name); };
        QVERIFY(on(day));
        QVERIFY(!on(day.addDays(1)));
    }

    // An all-day event switched to timed gets an hour from 9:00 and not a moment at midnight.
    void anAllDayEventMadeTimedGetsAnHour()
    {
        size(360, 720);
        demo();
        click(QStringLiteral("nav-calendar"));
        click(QStringLiteral("fab"));
        const auto name = QStringLiteral("Was all day");
        type(QStringLiteral("event-name"), name);
        const auto today = QDate::currentDate();
        const auto set = [&](const char *row, const QDateTime &t) { QMetaObject::invokeMethod(find(QString::fromLatin1(row)), "changed", Q_ARG(QVariant, t)); };
        set("starts", QDateTime(today, QTime(14, 0)));
        set("ends", QDateTime(today, QTime(15, 0)));
        click(QStringLiteral("all-day"));
        settle();
        click(QStringLiteral("sheet-action"));
        QTRY_VERIFY(!find(QStringLiteral("event-name")));
        click(QStringLiteral("view-menu"));
        click(QStringLiteral("option-agenda"));
        click(QStringLiteral("row-") + name);
        click(QStringLiteral("event-edit"));
        QTRY_VERIFY(find(QStringLiteral("event-name")));
        click(QStringLiteral("all-day"));
        settle();
        click(QStringLiteral("sheet-action"));
        QTRY_VERIFY(!find(QStringLiteral("event-name")));
        const auto timed = [&] {
            QStringList out;
            const auto view = ask(QStringLiteral("view"), {{QStringLiteral("from"), today.toString(Qt::ISODate)}, {QStringLiteral("days"), 1}, {QStringLiteral("min_minutes"), 30}}).toObject();
            for (const auto &e : view[QLatin1String("days")].toArray()[0].toObject()[QLatin1String("timed")].toArray())
                out << e.toObject()[QLatin1String("title")].toString() + QLatin1Char('@') + QString::number(e.toObject()[QLatin1String("start_min")].toInt()) + QLatin1Char('-') + QString::number(e.toObject()[QLatin1String("end_min")].toInt());
            return out;
        };
        QTRY_VERIFY2(timed().contains(name + QStringLiteral("@540-600")), qPrintable(timed().join(QLatin1Char(' '))));
    }

    void themesFollowTheBrand()
    {
        QStringList names;
        const auto pairs = m_theme->pairs();
        for (const auto &p : pairs)
            names << p.toMap()[QStringLiteral("name")].toString();
        QCOMPARE(names.contains(QStringLiteral("Heather")), bool(KY_BRAND_KROTRI));
        QCOMPARE(names.contains(QStringLiteral("Busnes")), !KY_BRAND_KROTRI);
        m_theme->setPair(QStringLiteral("ocean-pair")); // retired
        QCOMPARE(m_theme->pair(), QStringLiteral(KY_BRAND_DEFAULT_THEME));
        if (KY_BRAND_KROTRI) {
            m_theme->setMode(QStringLiteral("light"));
            QCOMPARE(m_theme->accent(), QColor(QStringLiteral("#5b4482")));
        }
        click(QStringLiteral("nav-settings"));
        click(QStringLiteral("pair-button"));
        click(QStringLiteral("option-forest-pair"));
        QCOMPARE(m_theme->pair(), QStringLiteral("forest-pair"));
        m_theme->setPair(QStringLiteral(KY_BRAND_DEFAULT_THEME));
    }

    void calendars()
    {
        click(QStringLiteral("nav-settings"));
        click(QStringLiteral("edit-Work"));
        QVERIFY(!find(QStringLiteral("calendar-import"))); // the demo has nothing to import into
        shot(QStringLiteral("calendar-phone-light"));
        type(QStringLiteral("calendar-name"), QStringLiteral("Office"));
        click(QStringLiteral("sheet-action"));
        QTRY_VERIFY(find(QStringLiteral("edit-Office")));
        click(QStringLiteral("add-calendar"));
        shot(QStringLiteral("add-phone-light"));
        QVERIFY(!find(QStringLiteral("option-link"))); // needs a server
        click(QStringLiteral("option-tasks"));
        type(QStringLiteral("calendar-name"), QStringLiteral("Shopping"));
        click(QStringLiteral("sheet-action"));
        QTRY_VERIFY(find(QStringLiteral("edit-Shopping")));
        click(QStringLiteral("edit-Shopping"));
        click(QStringLiteral("calendar-delete"));
        click(QStringLiteral("confirm-action"));
        QTRY_VERIFY(!find(QStringLiteral("edit-Shopping")));
    }

    // One, two, three and five events at once, all-day ones and long titles: every title is read
    // whole or ends in "…", and what does not fit side by side is one tap away.
    void overlaps()
    {
        demo();
        const auto zone = QString::fromLatin1(QTimeZone::systemTimeZoneId());
        const auto today = QDate::currentDate();
        const auto add = [&](int day, const QString &title, int hour, int minutes, bool allDay = false) {
            const QDateTime from(today.addDays(day), QTime(hour, 0));
            const auto text = [&](const QDateTime &t) { return allDay ? t.date().toString(Qt::ISODate) : t.toOffsetFromUtc(t.offsetFromUtc()).toString(Qt::ISODate); };
            m_backend->call(QStringLiteral("event.save"), {{QStringLiteral("calendar"), QStringLiteral("demo-work")},
                {QStringLiteral("fields"), QVariantMap{{QStringLiteral("title"), title}, {QStringLiteral("all_day"), allDay}, {QStringLiteral("zone"), zone},
                    {QStringLiteral("start"), text(from)}, {QStringLiteral("end"), text(allDay ? from.addDays(1) : from.addSecs(minutes * 60))}}}}, {});
        };
        const QStringList names{QStringLiteral("Interdepartmental budget reconciliation"), QStringLiteral("Physiotherapy"), QStringLiteral("Call the plumber about the kitchen"),
                                QStringLiteral("Donaudampfschifffahrtsgesellschaft"), QStringLiteral("Tea")};
        // Today: one at 15, two at 17. Tomorrow: three at 10 (and one at 15). In two days: five at 10.
        add(0, names[0], 15, 60);
        add(0, names[1], 17, 60);
        add(0, names[2], 17, 90);
        for (int i = 0; i < 3; ++i)
            add(1, names[i], 10, 60 + 30 * i);
        for (int i = 0; i < 5; ++i)
            add(2, names[i], 10, 120 - 15 * i);
        for (int i = 0; i < 3; ++i)
            add(1, QStringLiteral("All day: ") + names[i], 0, 0, true);
        const auto iso = [&](int day) { return today.addDays(day).toString(Qt::ISODate); };
        for (const auto &[w, h, n, count] : {std::tuple{360, 720, "phone", 3}, {320, 640, "small-phone", 2}, {720, 360, "landscape", 5}, {860, 800, "small-desktop", 7}, {1280, 800, "desktop", 7}}) {
            size(w, h);
            click(QStringLiteral("nav-calendar"));
            click(QStringLiteral("today"));
            if (find(QStringLiteral("views"))) {
                click(QStringLiteral("segment-week"));
            } else {
                click(QStringLiteral("view-menu"));
                click(QStringLiteral("option-week"));
            }
            QTRY_COMPARE(find(QStringLiteral("page-calendar"))->property("days").toList().size(), count);
            for (const int hour : {9, 15}) {
                auto *hours = find(QStringLiteral("time-flick"));
                hours->setProperty("contentY", std::min(hours->property("contentHeight").toReal() - hours->height(), hours->property("contentHeight").toReal() * hour / 25));
                for (const auto *mode : {"dark", "light"}) {
                    m_theme->setMode(QString::fromLatin1(mode));
                    shot(QStringLiteral("overlaps%1-%2-%3").arg(hour).arg(QLatin1String(n), QLatin1String(mode)));
                }
            }
            if (count < 7) { // the page turns by the days it shows
                click(QStringLiteral("next"));
                QTRY_VERIFY(find(QStringLiteral("day-") + iso(count)) && !find(QStringLiteral("day-") + iso(count - 1)));
                swipe(QPoint(120, h - 100), QPoint(w - 40, h - 100));
                QTRY_VERIFY(find(QStringLiteral("day-") + iso(0)) && !find(QStringLiteral("day-") + iso(count)));
            }
        }
        // "+4 more" opens the day with every title whole.
        size(360, 720);
        click(QStringLiteral("today"));
        QTRY_VERIFY(find(QStringLiteral("more-") + iso(2)));
        click(QStringLiteral("more-") + iso(2));
        for (const auto &name : names)
            QTRY_VERIFY(find(QStringLiteral("row-") + name));
        shot(QStringLiteral("overlaps-list-phone-light"));
        closeSheet();
        click(QStringLiteral("more-all-") + iso(1));
        QTRY_VERIFY(find(QStringLiteral("row-All day: ") + names[2]));
        closeSheet();
        click(QStringLiteral("view-menu"));
        click(QStringLiteral("option-day"));
        click(QStringLiteral("next"));
        click(QStringLiteral("next"));
        find(QStringLiteral("time-flick"))->setProperty("contentY", 9 * 88);
        shot(QStringLiteral("overlaps-day-phone-light"));
        for (const auto &name : names)
            QVERIFY(find(QStringLiteral("event-") + name));
        click(QStringLiteral("today"));
    }

    void leavingTheDemoLeavesNothing()
    {
        click(QStringLiteral("exit-demo"));
        QTRY_VERIFY(find(QStringLiteral("try-demo")));
        QVERIFY(QDir(m_dir.filePath(QStringLiteral("data"))).isEmpty());
    }

    // A real account through the interface, in either brand, against the real server.
    void realAccount()
    {
        const auto bin = qEnvironmentVariable("KYCAL_SERVER");
        if (bin.isEmpty())
            QSKIP("KYCAL_SERVER is not set: the interface was not tried against the real server");
        TestServer server(bin);
        QVERIFY(server.start());
        size(360, 720);
        if (status("signed_in").toBool()) {
            m_backend->signOut();
            QTRY_VERIFY(find(QStringLiteral("try-demo")));
        }
        if (KY_BRAND_KROTRI)
            click(QStringLiteral("own-server"));
        type(QStringLiteral("server"), server.origin);
        type(QStringLiteral("username"), QStringLiteral("sam"));
        type(QStringLiteral("password"), QStringLiteral("wrong"));
        click(QStringLiteral("signin"));
        QTRY_VERIFY_WITH_TIMEOUT(find(QStringLiteral("signin-error")), 20000);
        QCOMPARE(find(QStringLiteral("signin-error"))->property("text").toString(), QStringLiteral("The user name or password is wrong."));
        shot(QStringLiteral("signin-error-phone-light"));
        type(QStringLiteral("password"), QStringLiteral("First-Pass-Phrase-1"));
        click(QStringLiteral("signin"));
        QTRY_VERIFY_WITH_TIMEOUT(find(QStringLiteral("new-password")), 20000);
        shot(QStringLiteral("new-password-phone-light"));
        type(QStringLiteral("new-password"), QStringLiteral("Second-Pass-Phrase-2"));
        click(QStringLiteral("signin"));
        QTRY_VERIFY_WITH_TIMEOUT(status("signed_in").toBool() && status("calendars").toList().size() > 0, 20000);
        QVERIFY(!find(QStringLiteral("demo-banner")));
        QTRY_VERIFY(find(QStringLiteral("memory-only"))); // this test has no keyring, and the app says so
        shot(QStringLiteral("account-phone-light"));
        // Whose account this is, on every shape.
        const auto host = QUrl(server.origin).authority();
        size(1280, 800);
        QTRY_VERIFY(find(QStringLiteral("sidebar-server")));
        QCOMPARE(find(QStringLiteral("sidebar-server"))->property("text").toString(), host);
        shot(QStringLiteral("account-desktop-light"));
        size(360, 720);
        click(QStringLiteral("nav-settings"));
        QTRY_VERIFY(find(QStringLiteral("settings-server")));
        QCOMPARE(find(QStringLiteral("settings-server"))->property("text").toString(), QStringLiteral("sam on ") + host);
        shot(QStringLiteral("account-settings-phone-light"));
        click(QStringLiteral("nav-calendar"));
        click(QStringLiteral("memory-only-action"));

        click(QStringLiteral("fab"));
        type(QStringLiteral("event-name"), QStringLiteral("On the server"));
        click(QStringLiteral("all-day"));
        click(QStringLiteral("sheet-action"));
        QTRY_VERIFY(find(QStringLiteral("row-On the server")));
        QTRY_VERIFY_WITH_TIMEOUT(!m_backend->syncing() && status("pending").toInt() == 0, 20000);

        // The editor is open while another device's change arrives. The same part was changed, so nothing is
        // overwritten; opened again, the editor shows what is there now.
        click(QStringLiteral("row-On the server"));
        click(QStringLiteral("event-edit"));
        QTRY_VERIFY(find(QStringLiteral("event-name")));
        const auto today = QDate::currentDate().toString(Qt::ISODate);
        const auto event = ask(QStringLiteral("view"), {{QStringLiteral("from"), today}, {QStringLiteral("days"), 2}}).toObject()[QLatin1String("days")].toArray()[0].toObject()[QLatin1String("all_day")].toArray()[0].toObject();
        QCOMPARE(event[QLatin1String("title")].toString(), QStringLiteral("On the server"));
        QJsonObject ref{{QStringLiteral("calendar"), event[QLatin1String("calendar_id")]}, {QStringLiteral("uid"), event[QLatin1String("uid")]}, {QStringLiteral("scope"), QStringLiteral("all")}};
        const auto base = ask(QStringLiteral("event.edit"), ref).toObject();
        auto fields = base;
        fields[QLatin1String("title")] = QStringLiteral("Changed elsewhere");
        ref[QLatin1String("base")] = base;
        ref[QLatin1String("fields")] = fields;
        ask(QStringLiteral("event.save"), ref); // stands in for the other device: a version the form has not seen
        m_backend->sync();
        QTRY_VERIFY_WITH_TIMEOUT(!m_backend->syncing() && status("pending").toInt() == 0, 20000);
        type(QStringLiteral("event-name"), QStringLiteral("Mine"));
        click(QStringLiteral("sheet-action"));
        QTRY_VERIFY_WITH_TIMEOUT(status("problems").toList().size() == 1, 20000);
        QTRY_VERIFY(find(QStringLiteral("row-Changed elsewhere")));
        const auto problem = QStringLiteral("problem-%1-action").arg(status("problems").toList()[0].toMap()[QStringLiteral("id")].toInt());
        click(problem);
        QTRY_VERIFY(find(QStringLiteral("event-theirs")));
        QVERIFY(find(QStringLiteral("event-theirs"))->property("text").toString().contains(QStringLiteral("Changed elsewhere")));
        QCOMPARE(find(QStringLiteral("event-name"))->property("text").toString(), QStringLiteral("Mine"));
        shot(QStringLiteral("changed-elsewhere-phone-light"));
        click(QStringLiteral("sheet-action"));
        QTRY_VERIFY_WITH_TIMEOUT(find(QStringLiteral("row-Mine")) && !m_backend->syncing() && status("pending").toInt() == 0 && status("problems").toList().isEmpty(), 20000);
        QVERIFY(!find(QStringLiteral("row-Changed elsewhere")));

        aCustomRepeatStays(server, event[QLatin1String("calendar_id")]);
        if (QTest::currentTestFailed())
            return;

        // Without the server the app goes on, and says what waits.
        server.stop();
        click(QStringLiteral("fab"));
        type(QStringLiteral("event-name"), QStringLiteral("Written offline"));
        click(QStringLiteral("all-day"));
        click(QStringLiteral("sheet-action"));
        QTRY_VERIFY_WITH_TIMEOUT(status("offline").toBool() && status("pending").toInt() == 1, 20000);
        QTRY_VERIFY(find(QStringLiteral("row-Written offline")));
        shot(QStringLiteral("offline-phone-light"));
        click(QStringLiteral("nav-settings"));
        click(QStringLiteral("add-calendar"));
        click(QStringLiteral("option-link"));
        shot(QStringLiteral("link-phone-light"));
        closeSheet();
        click(QStringLiteral("sign-out"));
        shot(QStringLiteral("signout-phone-light"));
        click(QStringLiteral("confirm-action"));
        QTRY_VERIFY_WITH_TIMEOUT(!status("signed_in").toBool(), 20000);
    }

    // Everything the window and what it holds knows, seen or not, as text.
    QString everything()
    {
        QString out;
        QSet<const QObject *> seen;
        std::function<void(QObject *)> look = [&](QObject *o) {
            if (!o || seen.contains(o))
                return;
            seen.insert(o);
            const auto *meta = o->metaObject();
            for (int i = 0; i < meta->propertyCount(); ++i) {
                auto v = meta->property(i).read(o);
                if (v.canConvert<QObject *>())
                    look(v.value<QObject *>());
                if (v.metaType() == QMetaType::fromType<QJSValue>())
                    v = v.value<QJSValue>().toVariant();
                out += v.toString() + QLatin1Char('\n') + QString::fromUtf8(QJsonDocument::fromVariant(v).toJson());
            }
            const auto children = o->children();
            for (auto *c : children)
                look(c);
            if (auto *item = qobject_cast<QQuickItem *>(o)) {
                const auto items = item->childItems();
                for (auto *c : items)
                    look(c);
            }
        };
        const auto warned = g_warnings; // looking makes a text field build its context menu, which warns
        look(m_window);
        g_warnings = warned;
        return out;
    }
    void signInAs(const TestServer &server, const QString &user)
    {
        if (KY_BRAND_KROTRI)
            click(QStringLiteral("own-server"));
        type(QStringLiteral("server"), server.origin);
        type(QStringLiteral("username"), user);
        type(QStringLiteral("password"), QStringLiteral("First-Pass-Phrase-1"));
        click(QStringLiteral("signin"));
        (void)QTest::qWaitFor([&] { return find(QStringLiteral("new-password")) || find(QStringLiteral("signin-error")); }, 30000);
        QVERIFY2(find(QStringLiteral("new-password")), find(QStringLiteral("signin-error")) ? qPrintable(find(QStringLiteral("signin-error"))->property("text").toString()) : "no answer");
        type(QStringLiteral("new-password"), QStringLiteral("Second-Pass-Phrase-2"));
        click(QStringLiteral("signin"));
        QTRY_VERIFY_WITH_TIMEOUT(m_backend->ready() && status("calendars").toList().size() > 0, 20000);
        settle();
    }

    // Amelie signs out with an event looked at, a draft open and an answer on its way. Bruno signs
    // in on the same device: nothing in the window may still know of Amelie.
    void accountsShareNothing()
    {
        const auto bin = qEnvironmentVariable("KYCAL_SERVER");
        if (bin.isEmpty())
            QSKIP("KYCAL_SERVER is not set: the interface was not tried against the real server");
        TestServer server(bin);
        QVERIFY(server.start({QStringLiteral("amelie"), QStringLiteral("bruno")}));
        size(360, 720);
        signInAs(server, QStringLiteral("amelie"));
        for (const auto *title : {"Amelie at the doctor", "Amelie's lunch"}) {
            click(QStringLiteral("fab"));
            type(QStringLiteral("event-name"), QString::fromLatin1(title));
            click(QStringLiteral("all-day"));
            click(QStringLiteral("sheet-action"));
            QTRY_VERIFY(find(QStringLiteral("row-") + QString::fromLatin1(title)));
        }
        QTRY_VERIFY_WITH_TIMEOUT(!m_backend->syncing() && status("pending").toInt() == 0, 20000);
        click(QStringLiteral("row-Amelie at the doctor"));
        QTRY_VERIFY(find(QStringLiteral("event-title")));
        closeSheet();
        click(QStringLiteral("row-Amelie's lunch"));
        click(QStringLiteral("event-delete"));
        click(QStringLiteral("confirm-action"));
        QTRY_VERIFY(everything().contains(QStringLiteral("Deleted “Amelie's lunch”")));
        click(QStringLiteral("next"));
        click(QStringLiteral("fab"));
        type(QStringLiteral("event-name"), QStringLiteral("Amelie's draft"));
        QVERIFY(everything().contains(QStringLiteral("Amelie's draft")) && everything().contains(QStringLiteral("Amelie's lunch")));

        bool late = false;
        m_backend->run(QStringLiteral("view"), {}, [&](const QJsonObject &) { late = true; });
        m_backend->signOut();
        settle();
        QVERIFY2(!everything().contains(QStringLiteral("amelie"), Qt::CaseInsensitive), "after signing out");
        QTRY_VERIFY_WITH_TIMEOUT(find(QStringLiteral("try-demo")), 20000);
        QVERIFY2(!everything().contains(QStringLiteral("amelie"), Qt::CaseInsensitive), "at the sign-in screen");

        signInAs(server, QStringLiteral("bruno"));
        QTRY_VERIFY_WITH_TIMEOUT(!m_backend->syncing(), 20000);
        QVERIFY(find(QStringLiteral("page-calendar")));
        QCOMPARE(find(QStringLiteral("page-calendar"))->property("date").toDate(), QDate::currentDate());
        QVERIFY(!find(QStringLiteral("event-name")));
        const auto all = everything();
        QVERIFY(all.contains(QStringLiteral("bruno")));
        const auto at = all.indexOf(QStringLiteral("amelie"), 0, Qt::CaseInsensitive);
        QVERIFY2(at < 0, qPrintable(all.mid(std::max<qsizetype>(0, at - 200), 400)));
        QVERIFY(!late);

        // Bruno's session ends on the server, with a draft open and a change that was not sent. Nothing of the
        // calendar shows until Bruno has signed in again, and then all of it is as it was.
        click(QStringLiteral("next"));
        const auto date = find(QStringLiteral("page-calendar"))->property("date");
        click(QStringLiteral("fab"));
        type(QStringLiteral("event-name"), QStringLiteral("Bruno's draft"));
        QVariant calendar;
        for (const auto &c : status("calendars").toList())
            if (c.toMap()[QStringLiteral("writable")].toBool() && c.toMap()[QStringLiteral("events")].toBool())
                calendar = c.toMap()[QStringLiteral("id")];
        QVERIFY(server.firstPassword(QStringLiteral("reset-password"), QStringLiteral("bruno")));
        m_backend->call(QStringLiteral("event.save"), {{QStringLiteral("calendar"), calendar}, {QStringLiteral("fields"), QVariantMap{{QStringLiteral("title"), QStringLiteral("Bruno's unsent")}, {QStringLiteral("all_day"), true},
            {QStringLiteral("start"), QDate::currentDate().toString(Qt::ISODate)}, {QStringLiteral("end"), QDate::currentDate().addDays(1).toString(Qt::ISODate)}}}}, {});
        QTRY_VERIFY_WITH_TIMEOUT(find(QStringLiteral("again")), 20000);
        QTRY_VERIFY(!m_backend->syncing());
        settle();
        const auto visible = [&] {
            QString out;
            walk(m_window->contentItem(), [&](QQuickItem *i) { out += shown(i) ? i->property("text").toString() + QLatin1Char('\n') : QString(); });
            return out;
        };
        QVERIFY2(!visible().contains(QStringLiteral("Bruno's")), qPrintable(visible()));
        QVERIFY(!find(QStringLiteral("page-calendar")) && !find(QStringLiteral("event-name")) && !find(QStringLiteral("nav-calendar")));
        QVERIFY(find(QStringLiteral("again-waiting")) && find(QStringLiteral("again-draft")) && find(QStringLiteral("again-memory")));
        QCOMPARE(status("pending").toInt(), 1);
        QVERIFY2(!visible().contains(QStringLiteral("It is kept on this device")), qPrintable(visible())); // there is no keyring here
        for (const auto *reason : {"administrator", "disabled", "removed", "password was changed"}) // the server gives none
            QVERIFY2(!visible().contains(QLatin1String(reason), Qt::CaseInsensitive), reason);
        QCOMPARE(find(QStringLiteral("signin-user"))->property("text").toString(), QStringLiteral("User name: bruno"));
        QVERIFY(!find(QStringLiteral("username")) && !find(QStringLiteral("server")));
        shots(QStringLiteral("again"));
        // The same page when the server has to be asked first: no password, one button, and nothing sounds lost.
        find(QStringLiteral("again"))->setProperty("asking", true);
        settle();
        QVERIFY(find(QStringLiteral("again-ask")) && find(QStringLiteral("again-signout")) && !find(QStringLiteral("password")));
        QVERIFY(find(QStringLiteral("again-text"))->property("text").toString().contains(QStringLiteral("Nothing was deleted")));
        shots(QStringLiteral("again-ask"));
        find(QStringLiteral("again"))->setProperty("asking", false);
        settle();
        size(360, 720);
        click(QStringLiteral("again-signout"));
        shot(QStringLiteral("again-signout-phone-light"));
        click(QStringLiteral("confirm-cancel"));
        type(QStringLiteral("password"), QStringLiteral("First-Pass-Phrase-1"));
        click(QStringLiteral("signin"));
        QTRY_VERIFY_WITH_TIMEOUT(find(QStringLiteral("new-password")), 20000);
        type(QStringLiteral("new-password"), QStringLiteral("Third-Pass-Phrase-3"));
        click(QStringLiteral("signin"));
        QTRY_VERIFY_WITH_TIMEOUT(m_backend->ready() && !status("expired").toBool() && !find(QStringLiteral("again")), 20000);
        QTRY_VERIFY(find(QStringLiteral("event-name")));
        QCOMPARE(find(QStringLiteral("event-name"))->property("text").toString(), QStringLiteral("Bruno's draft"));
        QCOMPARE(find(QStringLiteral("page-calendar"))->property("date"), date);
        QTRY_VERIFY_WITH_TIMEOUT(!m_backend->syncing() && status("pending").toInt() == 0, 20000);
        closeSheet();
        click(QStringLiteral("confirm-action"));
        click(QStringLiteral("today"));
        QTRY_VERIFY(find(QStringLiteral("row-Bruno's unsent")));
        m_backend->signOut();
        QTRY_VERIFY_WITH_TIMEOUT(find(QStringLiteral("try-demo")), 20000);
    }

    void noWarnings()
    {
        g_warnings.removeIf([](const QString &w) { return w.contains(QLatin1String("QtInfo")); });
        QVERIFY2(g_warnings.isEmpty(), qPrintable(g_warnings.join(QLatin1Char('\n'))));
    }
    void cleanupTestCase()
    {
        m_engine.reset();
        m_backend.reset();
    }
};

QTEST_MAIN(UiTest)
#include "uitest.moc"
