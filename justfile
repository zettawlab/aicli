# zettaw code — command runner
# usage: just <recipe>   (run `just` to list all)

default:
    @just --list

# build the zettaw binary into ./bin/
build:
    go build -o bin/zettaw ./cmd/zettaw

# run the CLI in place
run:
    go run ./cmd/zettaw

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

# cross-compile release binaries (darwin + linux, amd64 + arm64)
release:
    #!/bin/sh
    set -eu
    mkdir -p bin
    for os in darwin linux; do
      for arch in amd64 arm64; do
        GOOS=$os GOARCH=$arch go build -trimpath -o bin/zettaw-$os-$arch ./cmd/zettaw
        echo "built bin/zettaw-$os-$arch"
      done
    done

# remove build artifacts
clean:
    rm -rf bin

# show help
help:
    @just --list
