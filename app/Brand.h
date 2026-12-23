#pragma once
// Identifiers. They never change with the brand: data, settings, the keyring entry and the D-Bus
// name all hang from them.
inline constexpr char kAppId[] = "com.kysecurity.calendar";
inline constexpr char kAppName[] = "calendar"; // with the domain below, KDBusService's name is kAppId
inline constexpr char kDomain[] = "kysecurity.com";
