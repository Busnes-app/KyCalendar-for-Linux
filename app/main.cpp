#include "Backend.h"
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
