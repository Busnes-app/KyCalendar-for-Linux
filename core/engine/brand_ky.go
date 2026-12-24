//go:build !krotri

package engine

// hosted is false in the KyCalendar build: a self-hosted server is its only sign-in.
const hosted = false

// Brand names the build, for the app and for scripts/check-app.py to find in the finished program.
const Brand = "KY-CORE-BRAND{ky}"
