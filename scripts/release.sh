#!/usr/bin/env bash
# Usage: ./scripts/release.sh [darwin/arm64 linux/amd64 ...]
set -euo pipefail
cd "$(dirname "$0")/.."
if (( $# == 0 )); then set -- "$(go env GOOS)/$(go env GOARCH)"; fi
export CGO_ENABLED=0
go mod download
mkdir -p dist
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
for mod in crypto sys; do
  cp "$(go list -m -f '{{.Dir}}' golang.org/x/"$mod")/LICENSE" "$work/LICENSE-x-$mod.txt"
done
build() {
  GOOS=${1%/*} GOARCH=${1#*/} go build -trimpath -ldflags='-s -w' -o "$2" "$3"
}
for target in linux/amd64 linux/arm64 darwin/arm64 darwin/amd64 windows/amd64 windows/arm64; do
  echo "Building client $target"
  name=proxy-client
  if [[ $target == windows/* ]]; then name+=.exe; fi
  build "$target" "$work/$name" ./cmd/proxy-client
  file=${target/\//-}.zip
  zip -qj "$work/$file" "$work/$name" "$work"/LICENSE-*.txt
  mv "$work/$file" internal/server/clients/
done
for target in "$@"; do
  echo "Building server $target"
  name=proxy-server
  if [[ $target == windows/* ]]; then name+=.exe; fi
  build "$target" "$work/$name" ./cmd/proxy-server
  file=proxy-server-${target/\//-}.zip
  zip -qj "$work/$file" "$work/$name" README.md "$work"/LICENSE-*.txt
  mv "$work/$file" dist/
  echo "dist/$file"
done
