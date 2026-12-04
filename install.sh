#!/bin/sh
# zettaw aicli installer.
# Downloads the latest released zettaw binary from GitHub Releases, verifies
# its sha256 against checksums.txt, and installs it to /usr/local/bin.
#
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/zettawlab/aicli/main/install.sh | sh
#
# Overrides:
#   ZETTAW_INSTALL_DIR   install directory (default /usr/local/bin)
#   ZETTAW_VERSION       release tag to install (default: latest)
set -eu

REPO="zettawlab/aicli"
BIN="zettaw"
DEFAULT_INSTALL_DIR="/usr/local/bin"

install_dir="${ZETTAW_INSTALL_DIR:-$DEFAULT_INSTALL_DIR}"
version="${ZETTAW_VERSION:-}"

# --- detect platform ---------------------------------------------------------

os=$(uname -s)
arch=$(uname -m)

case "$os" in
Darwin) goos="darwin" ;;
Linux) goos="linux" ;;
*)
    echo "error: unsupported OS: $os (supported: darwin, linux)" >&2
    exit 1
    ;;
esac

case "$arch" in
x86_64 | amd64) goarch="amd64" ;;
arm64 | aarch64) goarch="arm64" ;;
*)
    echo "error: unsupported architecture: $arch (supported: amd64, arm64)" >&2
    exit 1
    ;;
esac

# --- resolve version ---------------------------------------------------------

if [ -z "$version" ]; then
    # Follow redirect: /releases/latest redirects to /tag/vX.Y.Z.
    version=$(curl -fsSLI -o /dev/null -w '%{url_effective}' \
        "https://github.com/$REPO/releases/latest" | sed 's|.*/tag/||')
fi

case "$version" in
v*) ;;
*)
    echo "error: could not determine latest release version" >&2
    exit 1
    ;;
esac

name="aicli_${version#v}_${goos}_${goarch}"
base="https://github.com/$REPO/releases/download/$version"

# --- download and verify -----------------------------------------------------

tmpdir=$(mktemp -d)
trap 'rm -rf "$tmpdir"' EXIT

echo "downloading $name.tar.gz ($version)"
curl -fsSL -o "$tmpdir/archive.tar.gz" "$base/$name.tar.gz"
curl -fsSL -o "$tmpdir/checksums.txt" "$base/checksums.txt"

want=$(grep "  $name.tar.gz$" "$tmpdir/checksums.txt" | awk '{print $1}')
if [ -z "$want" ]; then
    echo "error: no checksum found for $name.tar.gz" >&2
    exit 1
fi

if command -v shasum >/dev/null 2>&1; then
    got=$(shasum -a 256 "$tmpdir/archive.tar.gz" | awk '{print $1}')
else
    got=$(sha256sum "$tmpdir/archive.tar.gz" | awk '{print $1}')
fi

if [ "$got" != "$want" ]; then
    echo "error: checksum mismatch" >&2
    echo "  want: $want" >&2
    echo "  got:  $got" >&2
    exit 1
fi

tar -xzf "$tmpdir/archive.tar.gz" -C "$tmpdir"
if [ ! -f "$tmpdir/$BIN" ]; then
    echo "error: archive did not contain $BIN" >&2
    exit 1
fi

# --- install -----------------------------------------------------------------

if [ -w "$install_dir" ] 2>/dev/null || mkdir -p "$install_dir" 2>/dev/null; then
    mv "$tmpdir/$BIN" "$install_dir/$BIN"
else
    echo "need root to create/write $install_dir"
    sudo mkdir -p "$install_dir"
    sudo mv "$tmpdir/$BIN" "$install_dir/$BIN"
fi
chmod +x "$install_dir/$BIN"

echo "installed $install_dir/$BIN ($version)"
echo "run '$BIN' to start"
