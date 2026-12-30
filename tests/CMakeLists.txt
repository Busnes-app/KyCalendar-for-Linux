# HTTPS in front of the real server, for the tests that sign in. Each trusts its own certificate.
set(_front "${CMAKE_CURRENT_BINARY_DIR}/tlsfront")
add_custom_target(tlsfront_build ALL
  COMMAND ${KYCAL_GO} build -trimpath -o "${_front}" ./cmd/tlsfront
  WORKING_DIRECTORY "${CMAKE_SOURCE_DIR}/core" BYPRODUCTS "${_front}" COMMENT "Building the test server's HTTPS front" VERBATIM)
add_compile_definitions(TLSFRONT="${_front}")

# UI tests drive the real app, offscreen, over the demo.
add_executable(uitest uitest.cpp)
target_link_libraries(uitest PRIVATE kycalapp Qt6::Test)
# Split so they run side by side: one process per screen shape, and one for the flows.
set(_flows signIn eventLifeOnAPhone unsavedWorkIsNotLostByAccident focusedFieldStaysAboveTheKeyboard timeAndDatePickers
  tasksAndInvitations themesFollowTheBrand calendars overlaps leavingTheDemoLeavesNothing)
set(_rules longLists enterFollowsTheButton serverTextIsOnlyText whatIsMissingIsSaid unclearItemsWaitForAnAnswer remindersNameNothingAtFirst aDraftIsNotDroppedInPassing
  theNewKeysLeaveAnOpenSheetAlone aMoveKeepsTheTimeOfDay oneAllDayWithTheHiddenTimesReversed anAllDayEventMadeTimedGetsAnHour noScreenIsKeptForTheNextVersion)
# A test that no list names would never run.
set_property(DIRECTORY APPEND PROPERTY CMAKE_CONFIGURE_DEPENDS uitest.cpp)
file(STRINGS uitest.cpp _slots REGEX "^    void [A-Za-z]+\\(\\)$")
foreach(_slot ${_slots})
  string(REGEX REPLACE "^    void ([A-Za-z]+).*" "\\1" _slot "${_slot}")
  if(NOT _slot IN_LIST _flows AND NOT _slot IN_LIST _rules
     AND NOT _slot MATCHES "^(demo|initTestCase|cleanupTestCase|pages|noWarnings|realAccount|accountsShareNothing)$")
    message(FATAL_ERROR "uitest.cpp has ${_slot}, and no test runs it")
  endif()
endforeach()
add_test(NAME ui-phone COMMAND uitest pages:phone noWarnings)
add_test(NAME ui-landscape COMMAND uitest pages:landscape noWarnings)
add_test(NAME ui-desktop COMMAND uitest pages:desktop noWarnings)
add_test(NAME ui-flows COMMAND uitest ${_flows} noWarnings)
add_test(NAME ui-rules COMMAND uitest ${_rules} noWarnings)
add_test(NAME ui-account COMMAND uitest realAccount noWarnings)
add_test(NAME ui-accounts COMMAND uitest accountsShareNothing noWarnings)
set_tests_properties(ui-phone ui-landscape ui-desktop ui-flows ui-rules ui-account ui-accounts PROPERTIES
  ENVIRONMENT "QT_QPA_PLATFORM=offscreen;QT_QUICK_BACKEND=software;LC_ALL=C.UTF-8;TZ=Europe/London" TIMEOUT 180)
foreach(_test ui-account ui-accounts)
  set_property(TEST ${_test} APPEND PROPERTY ENVIRONMENT "SSL_CERT_FILE=${CMAKE_CURRENT_BINARY_DIR}/${_test}.pem")
endforeach()

add_executable(unittest unittest.cpp)
target_link_libraries(unittest PRIVATE kycalapp Qt6::Test)
add_test(NAME unit COMMAND unittest)
set_tests_properties(unit PROPERTIES ENVIRONMENT
  "QT_QPA_PLATFORM=offscreen;LC_ALL=C.UTF-8;TZ=Europe/London;SSL_CERT_FILE=${CMAKE_CURRENT_BINARY_DIR}/unit.pem" TIMEOUT 120)

add_test(NAME metadata COMMAND ${CMAKE_COMMAND} -DSOURCE=${CMAKE_SOURCE_DIR} -DOUT=${CMAKE_CURRENT_BINARY_DIR}/metadata
  -DVERSION=${KY_VERSION} -P ${CMAKE_CURRENT_SOURCE_DIR}/metadata.cmake)
# The check of the finished package, against the program built here.
find_package(Python3 REQUIRED COMPONENTS Interpreter)
add_test(NAME package COMMAND ${Python3_EXECUTABLE} ${CMAKE_CURRENT_SOURCE_DIR}/check_app_test.py $<TARGET_FILE:${KY_EXECUTABLE}> ${KY_BRAND})

# scripts/bundle.sh with stand-ins for flatpak: only a checked file gets the name.
add_test(NAME bundle COMMAND bash ${CMAKE_CURRENT_SOURCE_DIR}/bundle_test.sh)

# Needs a private session bus, so scripts/desktop-test.sh runs it rather than ctest.
add_executable(desktoptest desktoptest.cpp)
target_link_libraries(desktoptest PRIVATE kycalapp Qt6::Test)
