# The build's brand: KY_BRAND=krotri (hosted, the default) or ky (self-hosted).
#
# brand.json (Ky) and brand-krotri.json are verbatim copies from ky-ui a24f350. They pick display
# text, the default theme pair, the icon, the legal links and the sign-in.
#
# The two brands are two apps. packaging/app-id.json is the one place for their IDs, and everything they
# must not share comes from it here: the D-Bus name, the keyring service, the data, settings and cache
# folders, the binary and the names of the installed files (ctest "metadata" and "unit" check it).
#
# Also runs as a script, to configure the metadata without building:
#   cmake -DKY_BRAND_OUT=<dir> -DKY_VERSION=<x.y.z> [-DKY_BRAND=ky] -P packaging/brand/brand.cmake
if(NOT CMAKE_SCRIPT_MODE_FILE)
  set(KY_BRAND krotri CACHE STRING "Product brand: krotri (hosted) or ky (self-hosted)")
  set_property(CACHE KY_BRAND PROPERTY STRINGS krotri ky)
elseif(NOT DEFINED KY_BRAND)
  set(KY_BRAND krotri)
endif()
if(KY_BRAND STREQUAL "krotri")
  set(KY_BRAND_KROTRI 1)
  set(_ky_brand_file "${CMAKE_CURRENT_LIST_DIR}/brand-krotri.json")
elseif(KY_BRAND STREQUAL "ky")
  set(KY_BRAND_KROTRI 0)
  set(_ky_brand_file "${CMAKE_CURRENT_LIST_DIR}/brand.json")
else()
  message(FATAL_ERROR "KY_BRAND must be krotri or ky, not '${KY_BRAND}'")
endif()
if(NOT CMAKE_SCRIPT_MODE_FILE)
  set_property(DIRECTORY APPEND PROPERTY CMAKE_CONFIGURE_DEPENDS "${_ky_brand_file}" "${CMAKE_CURRENT_LIST_DIR}/../app-id.json")
endif()

file(READ "${_ky_brand_file}" _ky_brand)
string(JSON KY_BRAND_NAME GET "${_ky_brand}" products kycalendar name)
string(JSON KY_BRAND_SUITE GET "${_ky_brand}" suite)
string(JSON KY_BRAND_DEFAULT_THEME GET "${_ky_brand}" defaultTheme)
if(KY_BRAND_DEFAULT_THEME STREQUAL "system") # ky-ui's name for its own pair, Busnes
  set(KY_BRAND_DEFAULT_THEME busnes-pair)
endif()
string(JSON KY_BRAND_OPERATOR_LINE GET "${_ky_brand}" strings operatorLine)
string(JSON KY_BRAND_OPERATOR GET "${_ky_brand}" operator)
if(KY_BRAND_OPERATOR STREQUAL "") # self-hosted: AppStream still needs a developer name
  string(JSON KY_BRAND_OPERATOR GET "${_ky_brand}" technology)
endif()
# Ky has no legal block: the footer then shows its line alone.
foreach(_doc eula privacy)
  string(TOUPPER "${_doc}" _DOC)
  string(JSON KY_BRAND_${_DOC}_URL ERROR_VARIABLE _ky_missing GET "${_ky_brand}" legal ${_doc})
  if(_ky_missing)
    set(KY_BRAND_${_DOC}_URL "")
  endif()
endforeach()
set(_ky_packaging "${CMAKE_CURRENT_LIST_DIR}/..")
set(KY_BRAND_ICON "${_ky_packaging}/icons/${KY_BRAND}.svg")

file(READ "${_ky_packaging}/app-id.json" _ky_ids)
string(JSON KY_APP_ID GET "${_ky_ids}" ${KY_BRAND})
if(NOT KY_APP_ID MATCHES "^([a-z]+)\\.([a-z]+)\\.([a-z]+)$")
  message(FATAL_ERROR "packaging/app-id.json: '${KY_APP_ID}' is not <top>.<vendor>.<app>")
endif()
# Qt builds the folders from the vendor and the name, and KDBusService the bus name from the domain and the name.
set(KY_APP_VENDOR "${CMAKE_MATCH_1}.${CMAKE_MATCH_2}")
set(KY_APP_DOMAIN "${CMAKE_MATCH_2}.${CMAKE_MATCH_1}")
set(KY_APP_SHORT "${CMAKE_MATCH_3}")
if(KY_BRAND_KROTRI)
  set(KY_EXECUTABLE krotri-calendar)
else()
  set(KY_EXECUTABLE kycalendar)
endif()

function(ky_brand_configure out)
  foreach(kind desktop metainfo.xml service)
    configure_file("${_ky_packaging}/linux/app.${kind}.in" "${out}/${KY_APP_ID}.${kind}" @ONLY)
  endforeach()
endfunction()
if(CMAKE_SCRIPT_MODE_FILE)
  ky_brand_configure("${KY_BRAND_OUT}")
endif()
