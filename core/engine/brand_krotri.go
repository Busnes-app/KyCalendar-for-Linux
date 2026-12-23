//go:build krotri

package engine

// hosted is true in the Krotri build. A Krotri Account is its main sign-in, and there is none on
// Linux yet; a self-hosted server is the second choice, and a Krotri address is refused there.
const hosted = true
