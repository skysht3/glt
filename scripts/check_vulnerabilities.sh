#!/usr/bin/env bash
set -euo pipefail
bin=$(mktemp -d)
trap 'rm -f "$bin/govulncheck"; rmdir "$bin"' EXIT
GOBIN="$bin" go install golang.org/x/vuln/cmd/govulncheck@v1.11.0
check="$bin/govulncheck"
"$check" -version
(cd cmd/glt && "$check" -scan module)
for os in linux windows; do
  for arch in amd64 arm64; do
    echo "Checking $os/$arch"
    GOOS=$os GOARCH=$arch CGO_ENABLED=0 "$check" ./...
  done
done
