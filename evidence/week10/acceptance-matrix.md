# Week 10 Acceptance Matrix

**Module:** 6CC545 Distributed Applications and Web Services

**Coursework:** CW2

**Student number:** 100862618
**Date:** 29 November 2026

| Acceptance ID | Requirement | Command or action | Expected condition | Actual result | Evidence filename | Commit |
|---|---|---|---|---|---|---|
| CW2-RT0 | Retained CW1 build, REST/state behaviour, bounded TCP/UDP and gRPC behaviour | `go build ./...`; `go test ./... -count=1 -timeout 60s`; `go vet ./...` | Retained HTTP/state, bounded TCP/UDP and gRPC behaviour passes. | Passed; the HTTP API, state, IPC and RPC file packages passed. | `evidence-record-cw2.md`, Record 11 | `d3c649feeddf324150b8316bc45ae35599cb27fe` |
| CW2-AT1 | Two subscribers, slow consumer handling, cancellation and safe shutdown | `go test -tags acceptance ./... -count=1 -timeout 60s` | Two subscribers receive events; slow consumers do not block publishing; cancellation and shutdown complete safely. | Passed for these scenarios. Shutdown during active file replication was not separately tested. | `evidence-record-cw2.md`, Record 11 | `d3c649feeddf324150b8316bc45ae35599cb27fe` |
| CW2-AT2 | Validated concurrent storage, portable names, size limits, digest validation and prevention of partial writes | Acceptance suite | Concurrent storage, portable names, size limits, digest validation and prevention of partial writes work. | Passed; invalid writes were rejected, concurrent writes stayed consistent, and truncated transfers preserved committed content. | `evidence-record-cw2.md`, Record 11 | `d3c649feeddf324150b8316bc45ae35599cb27fe` |
| CW2-AT3 | Valid Compose configuration and three distinct real application nodes | Validate and start Compose; probe the three nodes. | Compose is valid and three distinct application nodes become healthy. | Passed; all three standard nodes were healthy and reported distinct IDs. The secure nodes were also healthy, and the HTTPS probe returned `{"node_id":"node-a","status":"ok"}`. | `evidence-record-cw2.md`, Record 11 | `d3c649feeddf324150b8316bc45ae35599cb27fe` |
| CW2-AT4 | Valid authorised request and token/certificate rejection cases | Acceptance suite; secure peer probe without a client certificate. | An authorised request succeeds; invalid token or certificate cases are rejected. | Passed for the recorded cases. The live request without a client certificate returned `tls: certificate required`. | `evidence-record-cw2.md`, Record 11 | `d3c649feeddf324150b8316bc45ae35599cb27fe` |
| CW2-AT5 | Membership refresh, expiry and authenticated restart recovery | Membership acceptance tests. | Membership refresh, expiry and authenticated restart recovery work. | Passed for the replay, expiry, persistent watermark and restart cases. | `evidence-record-cw2.md`, Record 11 | `d3c649feeddf324150b8316bc45ae35599cb27fe` |
| CW2-AT6 | Secure verified transfer and repeatable conflict decisions | Transfer and synchronisation acceptance tests. | Secure transfer is verified and conflict decisions are repeatable. | Passed for the verified-transfer and deterministic conflict-planning cases. | `evidence-record-cw2.md`, Record 11 | `d3c649feeddf324150b8316bc45ae35599cb27fe` |
| CW2-AT7 | Bounded failures, clean stop and absence of exposed partial files | Bounded network and transfer failure tests; stop Compose. | Failures stay bounded, services stop cleanly, and partial files are not exposed. | Passed for the tested cases; failed transfers preserved committed content and Compose stop completed. Shutdown during active file replication was not separately tested. | `evidence-record-cw2.md`, Record 11 | `d3c649feeddf324150b8316bc45ae35599cb27fe` |
