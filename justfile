# zettaw aicli — command runner
# usage: just <recipe>   (run `just` to list all)

# Version metadata baked into the binary via -ldflags (mirrors goreleaser).
version   := `git describe --tags --always --dirty 2>/dev/null || echo dev`
commit    := `git rev-parse --short HEAD 2>/dev/null || echo unknown`
buildtime := `date -u +%Y-%m-%dT%H:%M:%SZ`
ldflags   := "-X github.com/zettawlab/aicli/internal/version.Version=" + version + \
             " -X github.com/zettawlab/aicli/internal/version.Commit=" + commit + \
             " -X github.com/zettawlab/aicli/internal/version.BuildTime=" + buildtime

# First version used when no git tags exist yet (format: vMAJOR.MINOR.PATCH).
first-version := "v0.0.0"

default:
    @just --list

# build the zettaw binary into ./bin/ with version metadata
build:
    #!/bin/sh
    set -eu
    mkdir -p bin
    go build -ldflags "{{ldflags}}" -o bin/zettaw ./cmd/zettaw

# run the CLI in place
run:
    go run -ldflags "{{ldflags}}" ./cmd/zettaw

# vet + test everything
check:
    go vet ./...
    go test ./...

# gofmt the tree and report anything left unformatted
fmt:
    gofmt -w .
    @git diff --exit-code --stat -- '*.go' || echo 'note: gofmt rewrote files'

# tidy and verify module graph
tidy:
    go mod tidy
    go mod verify

# Print the next version tag for a bump kind (patch|minor|major).
# Format: vMAJOR.MINOR.PATCH. Derives the latest tag via `git describe`.
next-version kind:
    #!/usr/bin/env bash
    set -euo pipefail
    cur=$(git describe --tags --abbrev=0 2>/dev/null || echo "")
    [ -z "$cur" ] && cur="{{first-version}}"
    ver="${cur#v}"
    if ! [[ "$ver" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
      echo "latest tag '$cur' is not semver (expected vX.Y.Z)" >&2
      exit 1
    fi
    IFS='.' read -r major minor patch <<<"$ver"
    case "{{kind}}" in
      major) major=$((major+1)); minor=0; patch=0 ;;
      minor) minor=$((minor+1)); patch=0 ;;
      patch) patch=$((patch+1)) ;;
      *) echo "unknown bump kind: {{kind}} (want patch|minor|major)" >&2; exit 1 ;;
    esac
    printf 'v%s.%s.%s\n' "$major" "$minor" "$patch"

# Cut a release: bumps version (patch|minor|major, default patch), shows the
# pending changelog for review, then creates an annotated tag and pushes it.
# Pushing the tag triggers the GitHub Actions release pipeline (goreleaser:
# binaries + GitHub Release; notes are generated from git history by
# git-cliff in CI and attached to the release).
release kind='patch':
    #!/usr/bin/env bash
    set -euo pipefail
    branch=$(git rev-parse --abbrev-ref HEAD)
    if [ "$branch" != "main" ]; then
      echo "refusing to release from '$branch' (must be on main)" >&2
      exit 1
    fi
    if ! git diff --quiet || ! git diff --cached --quiet; then
      echo "working tree has uncommitted changes; commit or stash first" >&2
      exit 1
    fi
    tag=$(just next-version "{{kind}}")
    printf '\n=== pending changelog for %s ===\n\n' "$tag"
    if command -v git-cliff >/dev/null 2>&1; then
      git cliff --unreleased --strip header
    else
      echo "(git-cliff not installed — skipping preview; notes will still be"
      echo " generated in CI. https://git-cliff.org)"
    fi
    printf '\n=== release %s from %s? [y/N] === ' "$tag" "$(git rev-parse --short HEAD)"
    read -r answer
    if [ "$answer" != "y" ] && [ "$answer" != "Y" ]; then
      echo "aborted, nothing was tagged or pushed" >&2
      exit 1
    fi
    git tag -a "$tag" -m "Release $tag"
    git push origin "$tag"
    printf 'Pushed %s. GitHub Actions will build artifacts and publish the release.\n' "$tag"

# release-dry: local goreleaser snapshot (no tag, no push, no publish).
release-dry:
    #!/usr/bin/env bash
    set -euo pipefail
    if ! command -v goreleaser >/dev/null 2>&1; then
      echo "goreleaser not installed: https://goreleaser.com/install" >&2
      exit 1
    fi
    if ! command -v git-cliff >/dev/null 2>&1; then
      echo "git-cliff not installed: https://git-cliff.org/install" >&2
      exit 1
    fi
    goreleaser release --snapshot --clean --release-notes=RELEASE_NOTES.md

# remove build artifacts
clean:
    rm -rf bin
