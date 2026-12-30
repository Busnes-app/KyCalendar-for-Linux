#include "Theme.h"

#include <QFile>
#include <QGuiApplication>
#include <QJsonArray>
#include <QJsonDocument>
#include <QPalette>
#include <QStyleHints>
#include <cmath>

namespace {
const QString kDefaultPair = QStringLiteral(KY_BRAND_DEFAULT_THEME);
const QString kBrand = KY_BRAND_KROTRI ? QStringLiteral("krotri") : QStringLiteral("ky");

double luminance(const QColor &c)
{
    const auto lin = [](double v) { return v <= 0.04045 ? v / 12.92 : std::pow((v + 0.055) / 1.055, 2.4); };
    return 0.2126 * lin(c.redF()) + 0.7152 * lin(c.greenF()) + 0.0722 * lin(c.blueF());
}

double contrast(const QColor &a, const QColor &b)
{
    const double x = luminance(a), y = luminance(b);
    return (std::max(x, y) + 0.05) / (std::min(x, y) + 0.05);
}

QColor mix(const QColor &a, const QColor &b, double t)
{
    return QColor::fromRgbF(float(a.redF() * (1 - t) + b.redF() * t), float(a.greenF() * (1 - t) + b.greenF() * t),
                            float(a.blueF() * (1 - t) + b.blueF() * t));
}
}

Theme::Theme(QSettings *settings, QObject *parent)
    : QObject(parent)
    , m_settings(settings)
{
    QFile f(QStringLiteral(":/themes.json"));
    if (!f.open(QIODevice::ReadOnly))
        qFatal("the bundled themes are missing");
    m_catalog = QJsonDocument::fromJson(f.readAll()).object();
    const auto pairs = m_catalog[QLatin1String("pairs")].toArray();
    for (const auto &v : pairs) {
        const auto o = v.toObject();
        const auto brand = o[QLatin1String("brand")].toString();
        if (brand.isEmpty() || brand == kBrand)
            m_pairs.append(o.toVariantMap());
    }
    m_pair = m_settings->value(QStringLiteral("theme/pair")).toString();
    m_mode = m_settings->value(QStringLiteral("theme/mode")).toString();
    connect(QGuiApplication::styleHints(), &QStyleHints::colorSchemeChanged, this, &Theme::refresh);
    refresh();
}

void Theme::setPair(const QString &id)
{
    m_pair = id;
    refresh();
    m_settings->setValue(QStringLiteral("theme/pair"), m_pair);
}

void Theme::setMode(const QString &mode)
{
    m_mode = mode;
    refresh();
    m_settings->setValue(QStringLiteral("theme/mode"), m_mode);
}

void Theme::refresh()
{
    // A pair this build does not offer (retired, or the other brand's) becomes the default.
    QVariantMap chosen;
    for (const auto &wanted : {m_pair, kDefaultPair}) {
        for (const auto &p : std::as_const(m_pairs))
            if (p.toMap()[QStringLiteral("id")] == wanted)
                chosen = p.toMap();
        if (!chosen.isEmpty())
            break;
    }
    m_pair = chosen[QStringLiteral("id")].toString();
    if (m_mode != QLatin1String("light") && m_mode != QLatin1String("dark"))
        m_mode = QStringLiteral("system");
    m_dark = m_mode == QLatin1String("dark")
        || (m_mode == QLatin1String("system") && QGuiApplication::styleHints()->colorScheme() == Qt::ColorScheme::Dark);
    const auto id = chosen[m_dark ? QStringLiteral("dark") : QStringLiteral("light")].toString();
    m_colors = m_catalog[QLatin1String("themes")].toObject()[id].toObject();
    Q_EMIT changed();
}

QColor Theme::block(const QColor &calendar, bool) const
{
    // A very light colour in a dark theme gets less of itself, so words on it stay readable.
    const QColor tone = calendar.isValid() ? calendar : accent();
    double t = m_dark ? 0.34 : 0.2;
    while (t > 0.05 && contrast(mix(panel(), tone, t), inkStrong()) < 5)
        t -= 0.03;
    return mix(panel(), tone, t);
}

QColor Theme::blockText(const QColor &calendar, bool) const
{
    const QColor on = block(calendar), strong = inkStrong();
    QColor c = calendar.isValid() ? calendar : accent();
    for (double t = 0.3; t < 1; t += 0.1)
        if (const QColor tinted = mix(c, strong, t); contrast(tinted, on) >= 4.5)
            return tinted;
    return strong;
}
