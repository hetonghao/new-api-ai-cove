#!/bin/sh
set -eu

cd "$(dirname "$0")/.."
version=$(cat VERSION)
case "$1" in
  web)
    cd web
    desktop_version=$(sed -n 's/.*"version"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' public/downloads/latest.json 2>/dev/null | head -n 1)
    DISABLE_ESLINT_PLUGIN=true VITE_REACT_APP_VERSION="$version" \
      VITE_AI_COVE_DESIGN_DESKTOP_DOWNLOAD_VERSION="$desktop_version" bun run build
    test -s dist/index.html
    ;;
  binary)
    test -s web/dist/index.html
    export GO111MODULE=on GOWORK=off CGO_ENABLED=0 GOEXPERIMENT=greenteagc
    go mod download github.com/MoeForge/moejs
    profile=$(go list -m -f '{{.Dir}}' github.com/MoeForge/moejs)/default.pgo
    test -s "$profile"
    go build -buildvcs=false -pgo="$profile" \
      -ldflags "-s -w -X 'github.com/QuantumNous/new-api/common.Version=$version'" -o "${2:?missing output path}"
    ;;
  *) echo 'usage: build-release.sh web | binary OUTPUT' >&2; exit 2 ;;
esac
