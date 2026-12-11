// Package version carries build metadata injected via -ldflags at build
// time (see justfile / .goreleaser.yaml).
package version

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
)

// Version, Commit, and BuildTime are set by the release pipeline; dev
// builds fall back to these defaults.
var (
	Version   = "dev"
	Commit    = "unknown"
	BuildTime = "unknown"
)

// readBuildInfo is replaced in tests.
var readBuildInfo = debug.ReadBuildInfo

// Short is the display version: "v1.1.8" for releases (goreleaser injects
// "1.1.8", git describe "v1.1.8"; both normalize to one leading v), the
// module version for `go install …@v1.1.8` builds, else "dev".
func Short() string {
	v := Version
	if v == "dev" || v == "" {
		if bi, ok := readBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
			v = bi.Main.Version
		} else {
			return "dev"
		}
	}
	return "v" + strings.TrimPrefix(v, "v")
}

// Long is the `zettaw --version` output: version, commit, build time and
// platform.
func Long() string {
	commit := Commit
	if len(commit) > 12 {
		commit = commit[:12]
	}
	return fmt.Sprintf("zettaw %s (commit %s, built %s, %s/%s)",
		Short(), commit, BuildTime, runtime.GOOS, runtime.GOARCH)
}
