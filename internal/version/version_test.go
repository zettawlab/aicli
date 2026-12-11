package version

import (
	"runtime/debug"
	"strings"
	"testing"
)

func TestShort(t *testing.T) {
	defer func(v string, r func() (*debug.BuildInfo, bool)) { Version, readBuildInfo = v, r }(Version, readBuildInfo)
	noInfo := func() (*debug.BuildInfo, bool) { return nil, false }
	withMod := func(v string) func() (*debug.BuildInfo, bool) {
		return func() (*debug.BuildInfo, bool) {
			bi := &debug.BuildInfo{}
			bi.Main.Version = v
			return bi, true
		}
	}
	cases := []struct {
		injected string
		info     func() (*debug.BuildInfo, bool)
		want     string
	}{
		{"1.1.8", noInfo, "v1.1.8"},                            // goreleaser
		{"v1.1.8-3-gabc-dirty", noInfo, "v1.1.8-3-gabc-dirty"}, // just build
		{"dev", noInfo, "dev"},
		{"dev", withMod("(devel)"), "dev"},
		{"dev", withMod("v1.2.0"), "v1.2.0"}, // go install …@v1.2.0
	}
	for _, c := range cases {
		Version, readBuildInfo = c.injected, c.info
		if got := Short(); got != c.want {
			t.Errorf("Short() with %q = %q, want %q", c.injected, got, c.want)
		}
	}
}

func TestLong(t *testing.T) {
	defer func(v, c string) { Version, Commit = v, c }(Version, Commit)
	Version, Commit = "1.1.8", "0123456789abcdef"
	got := Long()
	if !strings.HasPrefix(got, "zettaw v1.1.8 (commit 0123456789ab,") {
		t.Fatalf("Long() = %q", got)
	}
}
