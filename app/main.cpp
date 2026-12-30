#include "Backend.h"
#include "Brand.h"
#include "Background.h"
#include "Reminders.h"
#include "SecretStore.h"
#include "Shell.h"
#include "Theme.h"

#include <KDBusService>
#include <QCommandLineParser>
#include <QDir>
#include <QGuiApplication>
#include <QStandardPaths>

namespace {
// One file for this app ID in the session's runtime folder, which nothing replaces while somebody is logged in. In a
// Flatpak every start of the app shares the part of it that is named after the app.
QString lockFile()
{
    const QDir runtime(qEnvironmentVariable("XDG_RUNTIME_DIR"));
    const auto id = QString::fromLatin1(kAppId);
    if (runtime.path() == QLatin1String(".") || !runtime.exists())
        return {}; // then the lock in the data folder is the only one
    const QDir shared(runtime.filePath(QStringLiteral("app/") + id));
    return QFile::exists(QStringLiteral("/.flatpak-info")) && shared.exists() ? shared.filePath(QStringLiteral("lock")) : runtime.filePath(id + QStringLiteral(".lock"));
}
}

int main(int argc, char *argv[])
{
    QGuiApplication app(argc, argv);
    Shell::prepare();

    QCommandLineParser args;
    const QCommandLineOption hidden(QStringLiteral("background"), QStringLiteral("Start without a window, for reminders."));
    args.addOption(hidden);
    args.addHelpOption();
    args.addVersionOption();
    args.process(app);

    // One instance: a second launch shows this one's window and ends.
    KDBusService service(KDBusService::Unique);

    // The data, settings and lock-down of their folders. The offline copy is sealed by the engine.
    const auto dataDir = QStandardPaths::writableLocation(QStandardPaths::AppDataLocation);
    QSettings settings(QStandardPaths::writableLocation(QStandardPaths::AppConfigLocation) + QStringLiteral("/settings.ini"), QSettings::IniFormat);

    SecretStore secrets;
    Theme theme(&settings);
    Background background(&settings);
    Backend backend(dataDir, &secrets, &settings);
    backend.setLock(lockFile());
    Reminders reminders(&backend);

    QQmlApplicationEngine engine;
    Shell::load(engine, &backend, &theme, &background);
    if (engine.rootObjects().isEmpty())
        return 1;
    if (!(args.isSet(hidden) && background.enabled()))
        Shell::activate(engine);

    QObject::connect(&service, &KDBusService::activateRequested, &app, [&engine](const QStringList &arguments) {
        if (!arguments.contains(QStringLiteral("--background")))
            Shell::activate(engine);
    });
    QObject::connect(&reminders, &Reminders::opened, &app, [&engine] { Shell::activate(engine); });
    backend.start();
    return app.exec();
}
