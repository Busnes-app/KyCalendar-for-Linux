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
add_test(NAME ui-phone COMMAND uitest pages:phone noWarnings)
add_test(NAME ui-landscape COMMAND uitest pages:landscape noWarnings)
add_test(NAME ui-desktop COMMAND uitest pages:desktop noWarnings)
add_test(NAME ui-flows COMMAND uitest ${_flows} noWarnings)
add_test(NAME ui-account COMMAND uitest realAccount noWarnings)
add_test(NAME ui-accounts COMMAND uitest accountsShareNothing noWarnings)
set_tests_properties(ui-phone ui-landscape ui-desktop ui-flows ui-account ui-accounts PROPERTIES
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

# Needs a private session bus, so scripts/desktop-test.sh runs it rather than ctest.
add_executable(desktoptest desktoptest.cpp)
target_link_libraries(desktoptest PRIVATE kycalapp Qt6::Test)
