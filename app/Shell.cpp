#include "Shell.h"
#include "Backend.h"
#include "Background.h"
#include "Brand.h"
#include "Theme.h"

#include <KLocalizedQmlContext>
#include <KLocalizedString>
#include <QFontDatabase>
#include <QGuiApplication>
#include <QIcon>
#include <QQmlContext>
#include <QPainter>
#include <QQuickImageProvider>
#include <QQuickStyle>
#include <QSvgRenderer>

namespace {
// image://icon/<name>/<rrggbb>: a bundled line icon in one colour.
class IconProvider : public QQuickImageProvider
{
public:
    IconProvider()
        : QQuickImageProvider(QQuickImageProvider::Image)
    {
    }
    QImage requestImage(const QString &id, QSize *size, const QSize &wanted) override
    {
        QImage img(wanted.isValid() && !wanted.isEmpty() ? wanted : QSize(24, 24), QImage::Format_ARGB32_Premultiplied);
        img.fill(Qt::transparent);
        QSvgRenderer svg(QStringLiteral(":/icons/%1.svg").arg(id.section(QLatin1Char('/'), 0, 0)));
        if (!svg.isValid())
            qWarning("no icon %s", qPrintable(id));
        QPainter p(&img);
        svg.render(&p);
        p.setCompositionMode(QPainter::CompositionMode_SourceIn);
        p.fillRect(img.rect(), QColor(QLatin1Char('#') + id.section(QLatin1Char('/'), 1, 1)));
        *size = img.size();
        return img;
    }
};
}

void Shell::prepare()
{
    // Qt keeps compiled screens in the user's cache and tells old ones by the program's date. In a Flatpak
    // every file has the same date, so an update would go on showing the screens from before.
    qputenv("QML_DISK_CACHE", "aot");
    // Identifiers first: they pick the data, settings and D-Bus names. Only the display name is
    // the product's.
    QCoreApplication::setApplicationName(QString::fromLatin1(kAppName));
    QCoreApplication::setOrganizationName(QStringLiteral("com.kysecurity"));
    QCoreApplication::setOrganizationDomain(QString::fromLatin1(kDomain));
    QCoreApplication::setApplicationVersion(QStringLiteral(KY_VERSION));
    QGuiApplication::setDesktopFileName(QString::fromLatin1(kAppId));
    QGuiApplication::setApplicationDisplayName(QStringLiteral(KY_BRAND_NAME));
    QGuiApplication::setWindowIcon(QIcon(QStringLiteral(":/appicon.svg")));
    KLocalizedString::setApplicationDomain(TRANSLATION_DOMAIN);

    if (QFontDatabase::addApplicationFont(QStringLiteral(":/fonts/SpaceGrotesk.ttf")) < 0)
        qWarning("the bundled font did not load");
    QFont font(QStringLiteral("Space Grotesk"));
    font.setPixelSize(15);
    QGuiApplication::setFont(font);
    QQuickStyle::setStyle(QStringLiteral("Basic"));
}

void Shell::load(QQmlApplicationEngine &engine, Backend *backend, Theme *theme, Background *background)
{
    static const char *const uri = "com.kysecurity.calendar";
    qmlRegisterSingletonInstance(uri, 1, 0, "App", backend);
    qmlRegisterSingletonInstance(uri, 1, 0, "Theme", theme);
    qmlRegisterSingletonInstance(uri, 1, 0, "Background", background);
    engine.addImageProvider(QStringLiteral("icon"), new IconProvider);
    KLocalization::setupLocalizedContext(&engine);
    engine.rootContext()->setContextProperty(QStringLiteral("Brand"),
        QVariantMap{{QStringLiteral("name"), QStringLiteral(KY_BRAND_NAME)},
                    {QStringLiteral("suite"), QStringLiteral(KY_BRAND_SUITE)},
                    {QStringLiteral("operatorLine"), QStringLiteral(KY_BRAND_OPERATOR_LINE)},
                    {QStringLiteral("eula"), QStringLiteral(KY_BRAND_EULA_URL)},
                    {QStringLiteral("privacy"), QStringLiteral(KY_BRAND_PRIVACY_URL)},
                    {QStringLiteral("version"), QStringLiteral(KY_VERSION)}});
    engine.load(QUrl(QStringLiteral("qrc:/qml/Main.qml")));
}

QQuickWindow *Shell::window(const QQmlApplicationEngine &engine)
{
    return engine.rootObjects().isEmpty() ? nullptr : qobject_cast<QQuickWindow *>(engine.rootObjects().constFirst());
}

void Shell::activate(const QQmlApplicationEngine &engine)
{
    if (auto *w = window(engine)) {
        w->show();
        w->raise();
        w->requestActivate();
    }
}
