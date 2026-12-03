#!/usr/bin/env sh
set -eu
cd "$(dirname "$0")/.."
go version
go build ./...
go test ./... -count=1 -timeout 20s
go vet ./...
