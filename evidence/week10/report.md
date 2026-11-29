# Week 10 Report

**Module:** 6CC545 Distributed Applications and Web Services

**Coursework:** CW2

**Student number:** 100862618
**Date:** 29 November 2026

## Integrated release checks

The Go commands were run from the `source` directory.

| Check | Command | Result |
|---|---|---|
| Dependency verification | `go mod verify` | Passed |
| Build | `go build ./...` | Passed |
| Standard tests | `go test ./... -count=1 -timeout 60s` | Passed |
| Acceptance tests | `go test -tags acceptance ./... -count=1 -timeout 60s` | Passed |
| Race-enabled acceptance tests | `go test -race -tags acceptance ./... -count=1 -timeout 120s` | Windows run could not start because CGO was disabled. The Docker acceptance build passed with CGO enabled. |
| Static analysis | `go vet ./...` | Passed |

## Live deployment checks

| Deployment | Command or action | Result | Evidence filename | Commit |
|---|---|---|---|---|
| Standard Compose | Validate configuration, build and start the three nodes, then run `go run ./cmd/probe` for ports 8081, 8082 and 8083. | All probes passed and identified `node-a`, `node-b` and `node-c`. | `evidence-record-cw2.md`, Record 11 | `d3c649feeddf324150b8316bc45ae35599cb27fe` |
| Secure Compose | Validate, build and start the three nodes; run the HTTPS and missing-client-certificate probes. | All nodes became healthy. HTTPS succeeded; the peer request without a client certificate was rejected as expected. | `evidence-record-cw2.md`, Record 11 | `d3c649feeddf324150b8316bc45ae35599cb27fe` |
