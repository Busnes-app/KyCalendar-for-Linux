#pragma once
#include <QQuickWindow>
#include <QSettings>
#include <QString>
#include <QQmlApplicationEngine>

class Background;
class Backend;
class Theme;

// Fonts, style, singletons and the main window: shared by the app and its UI tests.
namespace Shell {
void prepare();
void load(QQmlApplicationEngine &engine, Backend *backend, Theme *theme, Background *background);
QQuickWindow *window(const QQmlApplicationEngine &engine);
void activate(const QQmlApplicationEngine &engine);
}
