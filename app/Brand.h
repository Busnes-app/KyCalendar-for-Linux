#pragma once
// Identifiers. The two brands are two apps that share nothing on a device: data, settings, the keyring
// entry and the D-Bus name all hang from these. packaging/app-id.json holds the IDs; packaging/brand/brand.cmake
// takes them apart.
inline constexpr char kAppId[] = KY_APP_ID;
inline constexpr char kAppName[] = KY_APP_SHORT; // with the domain below, KDBusService's name is kAppId
inline constexpr char kVendor[] = KY_APP_VENDOR;
inline constexpr char kDomain[] = KY_APP_DOMAIN;
inline constexpr char kExecutable[] = KY_EXECUTABLE;
