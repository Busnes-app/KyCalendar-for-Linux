#pragma once
// The real KyCalendar server on this machine for one test: its own port and folder, no push relay,
// and HTTPS in front, since the app takes nothing else. SSL_CERT_FILE names the certificate file;
// the app's core reads it as its list of authorities. The folder is in this user's cache and not in
// /tmp: nobody else may write near a server's data. Both go with this object.
#include <QDir>
#include <QFileInfo>
#include <QNetworkAccessManager>
#include <QNetworkReply>
#include <QProcess>
#include <QRandomGenerator>
#include <QStandardPaths>
#include <QTcpServer>
#include <QTcpSocket>
#include <QTemporaryDir>
#include <QTest>

struct TestServer {
    QTemporaryDir home{cache() + QStringLiteral("/kycal-XXXXXX")}; // short: the server opens a socket in it
    QString bin, backend, origin;
    QStringList env;
    QProcess process, front;

    explicit TestServer(const QString &path)
        : bin(path)
    {
        // Both take a port number, so another program could take the port first. An address of its own
        // keeps this server apart from every other test server on this machine.
        auto *random = QRandomGenerator::global();
        const auto host = QStringLiteral("127.%1.%2.%3").arg(random->bounded(1, 255)).arg(random->bounded(256)).arg(random->bounded(1, 255));
        QTcpServer a, b;
        a.listen(QHostAddress(host));
        b.listen(QHostAddress(host));
        const auto port = a.serverPort();
        backend = QStringLiteral("http://%1:%2").arg(host).arg(port);
        origin = QStringLiteral("https://%1:%2").arg(host).arg(b.serverPort());
        env = {QStringLiteral("PATH=/usr/bin"), QStringLiteral("HOME=") + home.path(), QStringLiteral("KY_DATA_DIR=") + home.path(),
               QStringLiteral("KY_PORT=%1").arg(port), QStringLiteral("KY_HOST=") + host, QStringLiteral("KY_APP_URL=") + origin,
               QStringLiteral("PUSH_RELAY_URL="), QStringLiteral("APNS_RELAY_URL="), QStringLiteral("KY_SSO_ENABLED=false")};
    }
    ~TestServer() { stop(); }
    static QString cache()
    {
        const auto dir = QStandardPaths::writableLocation(QStandardPaths::GenericCacheLocation);
        QDir().mkpath(dir);
        return dir;
    }

    // Whether only this user can write to the server's folder and everything above it.
    bool isPrivate() const
    {
        for (QDir d(home.path()); !d.isRoot(); d = QFileInfo(d.path()).dir())
            if (QFileInfo(d.path()).permission(QFile::WriteOther))
                return false;
        return home.isValid();
    }
    // create-user, or reset-password, which also ends the user's sessions.
    bool firstPassword(const QString &command, const QString &user) const
    {
        QProcess p;
        p.setEnvironment(env);
        p.start(bin, {command, QStringLiteral("-username"), user});
        p.write("First-Pass-Phrase-1\n");
        p.closeWriteChannel();
        return p.waitForFinished() && p.exitCode() == 0;
    }
    // Makes the users, whose first password must be changed, and waits until it answers.
    bool start(const QStringList &users = {QStringLiteral("sam")})
    {
        if (!isPrivate())
            return false;
        for (const auto &user : users)
            if (!firstPassword(QStringLiteral("create-user"), user))
                return false;
        front.start(QStringLiteral(TLSFRONT), {QUrl(origin).authority(), backend, qEnvironmentVariable("SSL_CERT_FILE")});
        if (!front.waitForStarted())
            return false;
        // It has started, but may not listen yet: a sign-in now would find nobody.
        const bool listens = QTest::qWaitFor([&] {
            QTcpSocket s;
            s.connectToHost(QUrl(origin).host(), quint16(QUrl(origin).port()));
            return s.waitForConnected(200);
        }, 10000);
        if (!listens)
            return false;
        return serve();
    }
    // Starts the server itself; the HTTPS in front stays through a restart.
    bool serve()
    {
        process.setEnvironment(env);
        process.setStandardOutputFile(QProcess::nullDevice());
        process.setStandardErrorFile(QProcess::nullDevice());
        process.start(bin, {});
        QNetworkAccessManager net;
        for (int i = 0; i < 100; ++i) {
            std::unique_ptr<QNetworkReply> r(net.get(QNetworkRequest(QUrl(backend + QStringLiteral("/healthz")))));
            if (QTest::qWaitFor([&] { return r->isFinished(); }, 1000) && r->error() == QNetworkReply::NoError)
                return true;
            QTest::qWait(100);
        }
        return false;
    }
    // Ends the server as a restart does: afterwards everything is in its database file.
    bool quit()
    {
        process.terminate();
        return process.waitForFinished() && process.exitStatus() == QProcess::NormalExit;
    }
    QString file() const { return home.filePath(QStringLiteral("kycalendar.db")); }
    void stop()
    {
        process.kill();
        process.waitForFinished();
        front.kill();
        front.waitForFinished();
    }
};
