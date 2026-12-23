# Everything but main(), so the UI tests drive the very same app.
add_library(kycalapp STATIC
  Backend.cpp Backend.h
  Background.cpp Background.h
  Brand.h
  Reminders.cpp Reminders.h
  SecretStore.cpp SecretStore.h
  Theme.cpp Theme.h)
target_compile_definitions(kycalapp PUBLIC
  KY_BRAND_KROTRI=${KY_BRAND_KROTRI}
  KY_BRAND_NAME="${KY_BRAND_NAME}"
  KY_BRAND_SUITE="${KY_BRAND_SUITE}"
  KY_BRAND_DEFAULT_THEME="${KY_BRAND_DEFAULT_THEME}"
  KY_BRAND_OPERATOR_LINE="${KY_BRAND_OPERATOR_LINE}"
  KY_BRAND_EULA_URL="${KY_BRAND_EULA_URL}"
  KY_BRAND_PRIVACY_URL="${KY_BRAND_PRIVACY_URL}"
  KY_VERSION="${KY_VERSION}"
  TRANSLATION_DOMAIN="kycalendar"
  QT_NO_CAST_FROM_ASCII)
target_include_directories(kycalapp PUBLIC "${CMAKE_CURRENT_SOURCE_DIR}")
target_link_libraries(kycalapp PUBLIC kycalcore
  Qt6::DBus Qt6::Gui Qt6::Network Qt6::Qml Qt6::Quick Qt6::QuickControls2 Qt6::Svg
  KF6::I18n KF6::I18nQml Qt6Keychain::Qt6Keychain)

qt_add_resources(kycalapp ui PREFIX / FILES themes.json)
