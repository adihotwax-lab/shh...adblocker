#!/bin/sh
# Builds the Windows installer (one file) into dist/. Works on any system with Go.
# After changing winres/, regenerate the *.syso files with: go-winres make --arch amd64,arm64
set -e
cd "$(dirname "$0")"
version=${VERSION:-0.2.0}
for arch in ${ARCHS:-amd64 arm64}; do
  out=dist/Shh-Setup-$version.exe
  [ "$arch" = arm64 ] && out=dist/Shh-Setup-$version-arm64.exe
  CGO_ENABLED=0 GOOS=windows GOARCH=$arch go build -trimpath -ldflags "-s -w -H windowsgui -X main.version=$version" -o "$out" .
done
