cmake_minimum_required(VERSION 3.21)
# The one place the version is written. The metainfo and the About line take it from here.
project(KyCalendar VERSION 0.1.0 LANGUAGES C CXX)
set(KY_VERSION "${PROJECT_VERSION}")
set(CMAKE_CXX_STANDARD 20)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_AUTOMOC ON)
set(CMAKE_AUTORCC ON)
include(GNUInstallDirs)

if(CMAKE_CXX_COMPILER_ID MATCHES "GNU|Clang")
  add_compile_options(-Wall -Wextra -Wnon-virtual-dtor -Woverloaded-virtual $<$<COMPILE_LANGUAGE:CXX>:-Wshadow>)
  add_compile_options(-fstack-protector-strong -fno-common)
  add_compile_definitions(_GLIBCXX_ASSERTIONS
    $<$<OR:$<CONFIG:Release>,$<CONFIG:RelWithDebInfo>,$<CONFIG:MinSizeRel>>:_FORTIFY_SOURCE=3>)
  add_link_options(-Wl,-z,relro -Wl,-z,now -Wl,-z,noexecstack)
endif()

find_package(Qt6 6.8 REQUIRED COMPONENTS Core DBus Gui Network Qml Quick QuickControls2 Svg Test)
find_package(KF6Kirigami REQUIRED)
find_package(KF6I18n REQUIRED)
find_package(KF6DBusAddons REQUIRED)
find_package(Qt6Keychain REQUIRED)

include(packaging/brand/brand.cmake)
message(STATUS "brand: ${KY_BRAND} (${KY_BRAND_NAME})")

# The core: a Go archive behind the C ABI in core/bridge.
set(KYCAL_GO "go" CACHE STRING "The go command (1.27.5 or newer)")
set(_go_tags "")
if(KY_BRAND_KROTRI)
  set(_go_tags krotri)
endif()
set(KYCAL_CORE "${CMAKE_BINARY_DIR}/core/libkycalcore.a")
add_custom_target(kycalcore_build ALL
  COMMAND ${CMAKE_COMMAND} -E env CGO_ENABLED=1
    "CC=${CMAKE_C_COMPILER}" "CGO_CFLAGS=-O2 -g -fstack-protector-strong"
    ${KYCAL_GO} build -trimpath -buildmode=c-archive "-tags=${_go_tags}" "-ldflags=-s -w" -o "${KYCAL_CORE}" ./bridge
  WORKING_DIRECTORY "${CMAKE_SOURCE_DIR}/core"
  BYPRODUCTS "${KYCAL_CORE}" "${CMAKE_BINARY_DIR}/core/libkycalcore.h"
  COMMENT "Building the calendar core" VERBATIM)
find_package(Threads REQUIRED)
add_library(kycalcore INTERFACE)
add_dependencies(kycalcore kycalcore_build)
target_link_libraries(kycalcore INTERFACE "${KYCAL_CORE}" Threads::Threads)
target_include_directories(kycalcore INTERFACE "${CMAKE_BINARY_DIR}/core")

add_subdirectory(app)
ki18n_install(po)
include(CTest)
if(BUILD_TESTING)
  add_subdirectory(tests)
endif()
