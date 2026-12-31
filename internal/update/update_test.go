package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		latest, current string
		want            bool
	}{
		{"v1.1.10", "v1.1.9", true}, // numbers, not text
		{"v1.2.0", "v1.1.16", true},
		{"v2.0.0", "v1.9.9", true},
		{"v1.1.9", "v1.1.10", false},
		{"v1.1.16", "v1.1.16", false},
		{"v1.1.16", "dev", false},
		{"v1.1.16", "v1.1.8-3-gabc-dirty", false},
		{"v1.1.16", "v0.0.0-20261231033000-4fa1e8100000", false},
		{"", "v1.1.16", false},
	} {
		if got := Newer(c.latest, c.current); got != c.want {
			t.Errorf("Newer(%q, %q) = %v, want %v", c.latest, c.current, got, c.want)
		}
	}
}

// archive is a release archive whose zettaw is this shell script.
func archive(t *testing.T, script string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range map[string]string{"README.md": "readme", binName: script} {
		if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// releases serves v1.2.0 as the latest release, with the given checksum for
// this platform's archive.
func releases(t *testing.T, data []byte, sum string) *Updater {
	t.Helper()
	name := fmt.Sprintf("aicli_1.2.0_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	mux := http.NewServeMux()
	mux.Handle("/latest", http.RedirectHandler("/tag/v1.2.0", http.StatusFound))
	mux.HandleFunc("/tag/v1.2.0", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("/download/v1.2.0/checksums.txt", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, "%064d  other.tar.gz\n%s  %s\n", 0, sum, name)
	})
	mux.HandleFunc("/download/v1.2.0/"+name, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(data) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &Updater{BaseURL: srv.URL, HTTP: srv.Client()}
}

func TestLatest(t *testing.T) {
	if tag, err := releases(t, nil, "").Latest(context.Background()); err != nil || tag != "v1.2.0" {
		t.Errorf("Latest() = %q, %v", tag, err)
	}
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	if tag, err := (&Updater{BaseURL: srv.URL, HTTP: srv.Client()}).Latest(context.Background()); err == nil {
		t.Errorf("Latest() = %q without a release", tag)
	}
}

func TestInstall(t *testing.T) {
	const good = "#!/bin/sh\necho 'zettaw v1.2.0 (commit abc)'\n"
	sum := func(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
	for name, c := range map[string]struct {
		script, sum string // sum "" means the right one
		wantErr     string
	}{
		"good":          {good, "", ""},
		"bad checksum":  {good, strings.Repeat("0", 64), "checksum mismatch"},
		"does not run":  {"#!/bin/sh\nexit 1\n", "", "does not run"},
		"wrong version": {"#!/bin/sh\necho 'zettaw v1.1.0 (commit abc)'\n", "", "is not v1.2.0"},
	} {
		t.Run(name, func(t *testing.T) {
			data := archive(t, c.script)
			if c.sum == "" {
				c.sum = sum(data)
			}
			target := filepath.Join(t.TempDir(), binName)
			if err := os.WriteFile(target, []byte("old"), 0o755); err != nil {
				t.Fatal(err)
			}
			err := releases(t, data, c.sum).Install(context.Background(), "v1.2.0", target)
			want := c.script
			if c.wantErr != "" {
				want = "old"
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Errorf("err = %v, want %q", err, c.wantErr)
				}
			} else if err != nil {
				t.Error(err)
			}
			if got, _ := os.ReadFile(target); string(got) != want {
				t.Errorf("the binary is now %q, want %q", got, want)
			}
			if files, _ := os.ReadDir(filepath.Dir(target)); len(files) != 1 {
				t.Errorf("left files behind: %v", files)
			}
		})
	}
}

func TestInstallUnknownPlatform(t *testing.T) {
	if _, err := releases(t, nil, "").download(context.Background(), "v1.2.0", "plan9", "mips"); err == nil || !strings.Contains(err.Error(), "no build for plan9/mips") {
		t.Errorf("err = %v", err)
	}
}
