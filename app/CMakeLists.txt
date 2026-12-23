# Everything but main(), so the UI tests drive the very same app.
add_library(kycalapp STATIC
  Backend.cpp Backend.h
  Background.cpp Background.h
  Brand.h
  Reminders.cpp Reminders.h
  SecretStore.cpp SecretStore.h
  Shell.cpp Shell.h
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

file(GLOB _qml CONFIGURE_DEPENDS RELATIVE "${CMAKE_CURRENT_SOURCE_DIR}" qml/*.qml qml/*.js)
file(GLOB _icons CONFIGURE_DEPENDS RELATIVE "${CMAKE_CURRENT_SOURCE_DIR}" icons/*.svg)
qt_add_resources(kycalapp ui PREFIX / FILES ${_qml} ${_icons} themes.json fonts/SpaceGrotesk.ttf)
set_source_files_properties("${KY_BRAND_ICON}" PROPERTIES QT_RESOURCE_ALIAS appicon.svg)
qt_add_resources(kycalapp brand PREFIX / FILES "${KY_BRAND_ICON}")

add_executable(kycalendar main.cpp)
target_link_libraries(kycalendar PRIVATE kycalapp KF6::DBusAddons)
set_target_properties(kycalendar PROPERTIES RUNTIME_OUTPUT_DIRECTORY "${CMAKE_BINARY_DIR}/bin")
