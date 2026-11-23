# Week 10 Acceptance Matrix

**Module:** 6CC545 Distributed Applications and Web Services  
**Coursework:** CW2  
**Student number:** 100862618  
**Date:** 23 November 2026

## Acceptance results

| Acceptance ID | Requirement | Result | Evidence and notes |
|---|---|---|---|
| CW2-RT0 | Retained CW1 build, REST/state behaviour, bounded TCP/UDP and gRPC behaviour | **Not fully verified** | The complete standard test suite, build and static analysis passed. However, a separate complete regression result covering every retained CW1 requirement, including all bounded TCP/UDP and gRPC behaviours, has not been recorded here. |
| CW2-AT1 | Two subscribers, slow consumer handling, cancellation and safe shutdown | **Partially verified** | Existing event and application tests passed. Application lifecycle and cancellation tests were included in the test runs. However, the complete two-subscriber and slow-consumer acceptance scenario, including shutdown under active replication, has not been directly confirmed. |
| CW2-AT2 | Validated concurrent storage, portable names, size limits, digest validation and prevention of partial writes | **Partially verified** | Storage tests passed in the standard and acceptance suites. The Docker race-enabled acceptance suite also passed. The transfer preservation test confirms that a truncated transfer does not replace an existing committed file. The full set of individual storage conditions should still be checked against their specific test cases. |
| CW2-AT3 | Valid Compose configuration and three distinct real application nodes | **Partially verified** | Three-node deployment and replication evidence was captured during Week 10. The recorded evidence includes healthy nodes, separate data volumes and replicated file integrity. The final integrated Go checks passed. The complete Compose acceptance transcript has not been retained in this report. |
| CW2-AT4 | Valid authorised request and token/certificate rejection cases | **Passed for recorded scenarios** | Focused peer tests passed. They covered matching JWT and certificate identities, mismatched identities, unenrolled peers, reader-role rejection, missing verified client certificates, unregistered peers and offline peers. |
| CW2-AT5 | Membership refresh, expiry and authenticated restart recovery | **Passed for recorded scenarios** | Membership acceptance and recovery tests passed. Recorded evidence includes replay and expiry checks, persistent membership recovery and restart-related tests. |
| CW2-AT6 | Secure verified transfer and repeatable conflict decisions | **Passed for recorded scenarios** | Transfer and synchronisation acceptance tests passed. Recorded checks include secure transfer, content verification, deterministic conflict handling and repeated conflict decisions. |
| CW2-AT7 | Bounded failures, clean stop and absence of exposed partial files | **Partially verified** | Truncated-transfer preservation passed, and application lifecycle shutdown tests passed. The Docker race-enabled acceptance suite passed. However, shutdown during active replication has not been directly tested, so the complete requirement is not yet confirmed. |

## Integrated release checks

The following commands were run from the `source` directory.

| Check | Command | Result |
|---|---|---|
| Dependency integrity | `go mod verify` | Passed |
| Build all packages | `go build ./...` | Passed |
| Standard test suite | `go test ./... -count=1 -timeout 60s` | Passed |
| Full acceptance suite | `go test -tags acceptance ./... -count=1 -timeout 60s` | Passed after correction |
| Static analysis | `go vet ./...` | Passed |
| Race-enabled acceptance suite | `go test -race -tags acceptance ./... -count=1 -timeout 120s` through the Docker acceptance build | Passed |

## Test correction

The first full acceptance-suite run failed to compile `internal/membership/contract_test.go`. The file contained a misplaced duplicate of `TestTruncatedTransferPreservesCommittedFile`, which belongs in the transfer package.

The test already existed in `internal/transfer/contract_test.go`. The misplaced copy was removed from the membership test file, and its now-unused imports were removed.

The membership acceptance test then passed, followed by a successful full acceptance-suite run.

## Environment note

The local Windows race-test attempt could not start because CGO was disabled (`CGO_ENABLED=0`) and GCC was unavailable. This was an environment limitation, not a race detection failure.

The race-enabled acceptance suite was subsequently run in the Docker acceptance build with CGO enabled and passed.

## Outstanding acceptance gaps

The following items should remain open until their specific evidence is available:

1. A complete retained CW1 regression covering the full CW2-RT0 requirements.
2. Direct confirmation of the complete two-subscriber and slow-consumer scenario for CW2-AT1.
3. Confirmation of every individual storage condition required by CW2-AT2.
4. Retention of the complete Compose acceptance output for CW2-AT3.
5. A direct shutdown-during-active-replication test for CW2-AT7.

**Overall assessment:** The integrated build, standard tests, acceptance tests, static analysis and Docker race-enabled tests passed. Some individual acceptance requirements remain partially verified and should not be reported as fully passed without their specific evidence.