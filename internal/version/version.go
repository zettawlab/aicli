// Package version carries build metadata injected via -ldflags at build
// time (see justfile / .goreleaser.yaml).
package version

// Version, Commit, and BuildTime are set by the release pipeline; dev
// builds fall back to these defaults.
var (
	Version   = "dev"
	Commit    = "unknown"
	BuildTime = "unknown"
)
