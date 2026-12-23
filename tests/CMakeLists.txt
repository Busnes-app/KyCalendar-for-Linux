# HTTPS in front of the real server, for the tests that sign in. Each trusts its own certificate.
set(_front "${CMAKE_CURRENT_BINARY_DIR}/tlsfront")
add_custom_target(tlsfront_build ALL
  COMMAND ${KYCAL_GO} build -trimpath -o "${_front}" ./cmd/tlsfront
  WORKING_DIRECTORY "${CMAKE_SOURCE_DIR}/core" BYPRODUCTS "${_front}" COMMENT "Building the test server's HTTPS front" VERBATIM)
add_compile_definitions(TLSFRONT="${_front}")

add_executable(unittest unittest.cpp)
target_link_libraries(unittest PRIVATE kycalapp Qt6::Test)
add_test(NAME unit COMMAND unittest)
set_tests_properties(unit PROPERTIES ENVIRONMENT
  "QT_QPA_PLATFORM=offscreen;LC_ALL=C.UTF-8;TZ=Europe/London;SSL_CERT_FILE=${CMAKE_CURRENT_BINARY_DIR}/unit.pem" TIMEOUT 120)

# Needs a private session bus, so scripts/desktop-test.sh runs it rather than ctest.
add_executable(desktoptest desktoptest.cpp)
target_link_libraries(desktoptest PRIVATE kycalapp Qt6::Test)
