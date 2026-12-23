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
  KY_APP_ID="${KY_APP_ID}"
  KY_APP_SHORT="${KY_APP_SHORT}"
  KY_APP_VENDOR="${KY_APP_VENDOR}"
  KY_APP_DOMAIN="${KY_APP_DOMAIN}"
  KY_EXECUTABLE="${KY_EXECUTABLE}"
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

add_executable(${KY_EXECUTABLE} main.cpp)
target_link_libraries(${KY_EXECUTABLE} PRIVATE kycalapp KF6::DBusAddons)
set_target_properties(${KY_EXECUTABLE} PROPERTIES RUNTIME_OUTPUT_DIRECTORY "${CMAKE_BINARY_DIR}/bin")

ky_brand_configure("${CMAKE_BINARY_DIR}/linux")
install(TARGETS ${KY_EXECUTABLE} RUNTIME DESTINATION ${CMAKE_INSTALL_BINDIR})
install(FILES "${CMAKE_BINARY_DIR}/linux/${KY_APP_ID}.desktop" DESTINATION ${CMAKE_INSTALL_DATADIR}/applications)
install(FILES "${CMAKE_BINARY_DIR}/linux/${KY_APP_ID}.metainfo.xml" DESTINATION ${CMAKE_INSTALL_DATADIR}/metainfo)
install(FILES "${CMAKE_BINARY_DIR}/linux/${KY_APP_ID}.service" DESTINATION ${CMAKE_INSTALL_DATADIR}/dbus-1/services)
install(FILES "${KY_BRAND_ICON}" DESTINATION ${CMAKE_INSTALL_DATADIR}/icons/hicolor/scalable/apps RENAME ${KY_APP_ID}.svg)

# The licence of everything in the package (THIRD_PARTY.md).
set(_licenses "${CMAKE_INSTALL_DATADIR}/licenses/${KY_APP_ID}")
install(FILES ../LICENSE ../THIRD_PARTY.md DESTINATION "${_licenses}")
install(FILES fonts/OFL.txt DESTINATION "${_licenses}" RENAME SpaceGrotesk.txt)
install(FILES icons/LICENSE DESTINATION "${_licenses}" RENAME Lucide.txt)
execute_process(COMMAND ${KYCAL_GO} mod download WORKING_DIRECTORY "${CMAKE_SOURCE_DIR}/core" COMMAND_ERROR_IS_FATAL ANY)
foreach(_module github.com/Busnes-app/ky-primitives github.com/Busnes-app/kycalendar github.com/emersion/go-ical
    github.com/google/uuid github.com/teambition/rrule-go golang.org/x/net)
  execute_process(COMMAND ${KYCAL_GO} list -m -f "{{.Dir}}" ${_module} WORKING_DIRECTORY "${CMAKE_SOURCE_DIR}/core"
    OUTPUT_VARIABLE _dir OUTPUT_STRIP_TRAILING_WHITESPACE COMMAND_ERROR_IS_FATAL ANY)
  find_file(_text NAMES LICENSE.txt LICENSE PATHS "${_dir}" NO_DEFAULT_PATH NO_CACHE REQUIRED)
  get_filename_component(_name ${_module} NAME)
  string(REGEX REPLACE "^net$" "Go" _name "${_name}")
  install(FILES "${_text}" DESTINATION "${_licenses}" RENAME "${_name}.txt")
  unset(_text)
endforeach()
