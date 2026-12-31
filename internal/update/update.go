// Package update finds the latest released zettaw and replaces the running
// binary with it. It follows install.sh: same releases, same checksum check,
// and sudo only when the install directory needs it.
package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

const (
	defaultBaseURL = "https://github.com/zettawlab/aicli/releases"
	binName        = "zettaw"
	// maxDownload bounds an archive and the binary in it; both are under 10 MB.
	maxDownload = 200 << 20
)

// Updater reads releases from BaseURL, a GitHub releases page.
type Updater struct {
	BaseURL string
	HTTP    *http.Client
}

// New returns an Updater for the official releases.
func New() *Updater { return &Updater{BaseURL: defaultBaseURL, HTTP: http.DefaultClient} }

// releaseTag is a stable release; "latest" is never a prerelease.
var releaseTag = regexp.MustCompile(`^v(\d+)\.(\d+)\.(\d+)$`)

// IsRelease reports whether v is a released version, rather than a local or
// untagged build, whose place among the releases is unknown.
func IsRelease(v string) bool { return releaseTag.MatchString(v) }

// Newer reports whether release latest comes after release current. It is false
// unless both are releases.
func Newer(latest, current string) bool {
	l, c := releaseTag.FindStringSubmatch(latest), releaseTag.FindStringSubmatch(current)
	if l == nil || c == nil {
		return false
	}
	for i := 1; i < len(l); i++ {
		a, errA := strconv.Atoi(l[i])
		b, errB := strconv.Atoi(c[i])
		if errA != nil || errB != nil {
			return false
		}
		if a != b {
			return a > b
		}
	}
	return false
}

// Latest returns the tag of the latest release, like "v1.2.3". It follows the
// redirect of /releases/latest, which unlike the GitHub API has no hourly limit.
func (u *Updater) Latest(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, u.BaseURL+"/latest", nil)
	if err != nil {
		return "", err
	}
	resp, err := u.HTTP.Do(req)
	if err != nil {
		return "", fmt.Errorf("looking up the latest release: %w", err)
	}
	_ = resp.Body.Close()
	tag := path.Base(resp.Request.URL.Path)
	if resp.StatusCode != http.StatusOK || !IsRelease(tag) {
		return "", fmt.Errorf("looking up the latest release: unexpected answer from %s (%s)", resp.Request.URL, resp.Status)
	}
	return tag, nil
}

// Executable is the file an upgrade replaces: the running binary, with
// symlinks resolved so that a link to it survives.
func Executable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}

// Install downloads release tag, verifies it, and puts it in place of target.
// Until the last step target is untouched, so a failed upgrade changes nothing.
func (u *Updater) Install(ctx context.Context, tag, target string) error {
	bin, err := u.download(ctx, tag, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return err
	}

	// a rename within one directory is atomic, and safe for a running binary
	dir, needRoot := filepath.Dir(target), false
	f, err := os.CreateTemp(dir, "."+binName+"-upgrade-*")
	if errors.Is(err, fs.ErrPermission) {
		// a private directory: nobody else can change what sudo installs
		if dir, err = os.MkdirTemp("", binName+"-upgrade-"); err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		needRoot = true
		f, err = os.CreateTemp(dir, binName+"-*")
	}
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp) // already gone once renamed
	_, err = f.Write(bin)
	if err = errors.Join(err, f.Chmod(0o755), f.Close()); err != nil {
		return err
	}

	// never replace a working binary with one that does not run here
	out, err := exec.CommandContext(ctx, tmp, "--version").CombinedOutput()
	if err != nil {
		return fmt.Errorf("the downloaded binary does not run: %w", err)
	}
	if !strings.Contains(string(out), tag+" ") {
		return fmt.Errorf("the downloaded binary is not %s: %s", tag, strings.TrimSpace(string(out)))
	}
	if needRoot {
		return sudoReplace(ctx, tmp, target)
	}
	return os.Rename(tmp, target)
}

// sudoReplace installs src as target with root rights, asking for the user's
// password on the terminal. The new file goes next to target first, so that
// here too the last step is a rename.
func sudoReplace(ctx context.Context, src, target string) error {
	if _, err := exec.LookPath("sudo"); err != nil {
		return fmt.Errorf("no permission to write to %s", filepath.Dir(target))
	}
	fmt.Fprintf(os.Stderr, "need root to write to %s\n", filepath.Dir(target))
	next := target + ".new"
	for _, args := range [][]string{
		{"install", "-m", "0755", src, next},
		{"mv", "-f", next, target},
	} {
		cmd := exec.CommandContext(ctx, "sudo", args...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stderr, os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("sudo %s: %w", args[0], err)
		}
	}
	return nil
}

// download returns the binary of release tag for a platform, after checking
// its archive against the release's checksums.
func (u *Updater) download(ctx context.Context, tag, goos, goarch string) ([]byte, error) {
	name := fmt.Sprintf("aicli_%s_%s_%s.tar.gz", strings.TrimPrefix(tag, "v"), goos, goarch)
	sums, err := u.get(ctx, tag, "checksums.txt")
	if err != nil {
		return nil, err
	}
	want := checksum(sums, name)
	if want == "" {
		return nil, fmt.Errorf("release %s has no build for %s/%s", tag, goos, goarch)
	}
	archive, err := u.get(ctx, tag, name)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(archive)
	if got := hex.EncodeToString(sum[:]); got != want {
		return nil, fmt.Errorf("checksum mismatch for %s: want %s, got %s", name, want, got)
	}
	return extract(archive)
}

// get downloads one file of a release.
func (u *Updater) get(ctx context.Context, tag, name string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.BaseURL+"/download/"+tag+"/"+name, nil)
	if err != nil {
		return nil, err
	}
	resp, err := u.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("downloading %s: %w", name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("downloading %s: %s", name, resp.Status)
	}
	data, err := readAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("downloading %s: %w", name, err)
	}
	return data, nil
}

// checksum finds name in the "<sha256>  <name>" lines of checksums.txt.
func checksum(sums []byte, name string) string {
	for line := range strings.Lines(string(sums)) {
		if f := strings.Fields(line); len(f) == 2 && f[1] == name {
			return f[0]
		}
	}
	return ""
}

// extract returns the zettaw binary from a release archive.
func extract(archive []byte) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("reading the archive: %w", err)
	}
	for tr := tar.NewReader(gz); ; {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("the archive has no %s in it", binName)
		}
		if err != nil {
			return nil, fmt.Errorf("reading the archive: %w", err)
		}
		if h.Name == binName && h.Typeflag == tar.TypeReg {
			return readAll(tr)
		}
	}
}

// readAll reads r, refusing more than maxDownload.
func readAll(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxDownload+1))
	if err == nil && len(data) > maxDownload {
		err = errors.New("file is too large")
	}
	return data, err
}
