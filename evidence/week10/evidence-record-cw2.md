# CW2 evidence record

## Record 1: Membership acceptance tests

**Student number:** 100862618

**Week and task:** Week 10, membership management and acceptance testing.

**Immutable tag and full commit hash:** Week 10 changes are not yet committed. The current HEAD is the Week 09 commit `9d622dd0617e0ca71c19bbc8fbe911d5aac88409`, tagged `week09`. The Week 10 tag will be created after the Week 10 changes and evidence are ready.

**Date/time and timezone:** 23 November 2026, GMT.

**OS, architecture, go version, CGO_ENABLED, C compiler:** Windows 11, amd64, Go 1.27.1. `CGO_ENABLED=0`. GCC was not available in the local PowerShell environment.

**Docker/Compose versions and image digest where relevant:** Docker Engine 29.9.3 and Docker Compose 5.7.0. Image digest not recorded.

**Exact command and working directory:** Run from `source/`.

```powershell
go test -tags acceptance ./internal/membership ./internal/transfer ./internal/syncstate -count=1 -timeout 60s
```

**Expected behaviour and requirement ID:** Verify the membership, transfer and synchronisation acceptance tests, including the relevant membership lifecycle and recovery behaviour.

**Observed output (attach complete, sanitised transcript):** All three packages passed their acceptance tests.

**Pass / fail / not run and explanation:** Pass.

**Interpretation and limit of what the test establishes:** The tests confirm that the scenarios covered by the membership, transfer and synchronisation acceptance suites passed. This does not establish that every possible membership failure or network condition has been tested.

**Failure correction and next action:** No outstanding failure from this command.

**AI/source acknowledgement where applicable:** ChatGPT assisted with documentation. Test results are based on the local execution.

---

## Record 2: Membership persistence, restart and recovery

**Student number:** 100862618

**Week and task:** Week 10, membership persistence and recovery.

**Immutable tag and full commit hash:** Week 10 changes are not yet committed. Current HEAD: `9d622dd0617e0ca71c19bbc8fbe911d5aac88409` (`week09`).

**Date/time and timezone:** 23 November 2026, GMT.

**OS, architecture, go version, CGO_ENABLED, C compiler:** Windows 11, amd64, Go 1.27.1. `CGO_ENABLED=0`. GCC was not available locally.

**Docker/Compose versions and image digest where relevant:** Not applicable to the package-level tests.

**Exact command and working directory:** Run from `source/`.

```powershell
go test -tags acceptance ./internal/membership -count=1 -v
```

**Expected behaviour and requirement ID:** Check the membership acceptance scenarios for valid membership state, invalid or repeated input, persistence and recovery behaviour.

**Observed output (attach complete, sanitised transcript):** The membership acceptance tests passed. The Week 10 evidence folder also contains screenshots showing the membership recovery, persistent watermark restart and local incarnation restart test results.

**Pass / fail / not run and explanation:** Pass for the executed membership acceptance tests.

**Interpretation and limit of what the test establishes:** The results support the membership behaviour covered by the tests. The screenshots provide additional evidence of the recorded recovery and restart checks.

**Failure correction and next action:** No outstanding failure recorded for the successful test run.

**AI/source acknowledgement where applicable:** ChatGPT assisted with documentation.

---

## Record 3: Gossip communication and peer identity

**Student number:** 100862618

**Week and task:** Week 10, secure peer communication and gossip identity verification.

**Immutable tag and full commit hash:** Week 10 changes are not yet committed. Current HEAD: `9d622dd0617e0ca71c19bbc8fbe911d5aac88409` (`week09`).

**Date/time and timezone:** 23 November 2026, GMT.

**OS, architecture, go version, CGO_ENABLED, C compiler:** Windows 11, amd64, Go 1.27.1. `CGO_ENABLED=0`. GCC was not available locally.

**Docker/Compose versions and image digest where relevant:** Not applicable to this focused test.

**Exact command and working directory:** Run from `source/`.

```powershell
go test -tags acceptance ./internal/httpapi -run 'TestPeer(FileTransferAuthorizationAndContent|GossipBindsJWTSubjectToMTLSIdentity)' -count=1 -v
```

**Expected behaviour and requirement ID:** Verify that peer communication checks the authenticated identity and rejects requests where the JWT identity, certificate identity, enrolment status or assigned role is not acceptable.

**Observed output (attach complete, sanitised transcript):** The focused peer tests passed. The tested cases included a matching enrolled identity, mismatched JWT and certificate identities, an authenticated but unenrolled peer, and a peer with an insufficient role.

**Pass / fail / not run and explanation:** Pass.

**Interpretation and limit of what the test establishes:** The tests confirm the identity and authorisation checks for the scenarios included in the test suite. They do not prove that every possible peer identity or network attack has been tested.

**Failure correction and next action:** No outstanding failure from the focused test run.

**AI/source acknowledgement where applicable:** ChatGPT assisted with documentation.

---

## Record 4: Secure peer file transfer and content integrity

**Student number:** 100862618

**Week and task:** Week 10, secure file transfer and transfer integrity.

**Immutable tag and full commit hash:** Week 10 changes are not yet committed. Current HEAD: `9d622dd0617e0ca71c19bbc8fbe911d5aac88409` (`week09`).

**Date/time and timezone:** 23 November 2026, GMT.

**OS, architecture, go version, CGO_ENABLED, C compiler:** Windows 11, amd64, Go 1.27.1. `CGO_ENABLED=0`. GCC was not available locally.

**Docker/Compose versions and image digest where relevant:** Not applicable to the focused local test.

**Exact command and working directory:** Run from `source/`.

```powershell
go test -tags acceptance ./internal/httpapi -run 'TestPeerFileTransferAuthorizationAndContent' -count=1 -v
```

```powershell
go test -tags acceptance ./internal/transfer -run TestTruncatedTransferPreservesCommittedFile -count=1 -v
```

**Expected behaviour and requirement ID:** Verify that file requests require an authenticated and authorised peer, that the received content is checked, and that an incomplete transfer does not replace an existing committed file.

**Observed output (attach complete, sanitised transcript):** Both focused tests passed. The peer file-transfer test checked missing client certificates, unregistered peers, offline peers and successful retrieval by an authorised online peer. The truncated-transfer test confirmed that an interrupted or incomplete transfer was rejected and the previously committed file and its metadata remained unchanged.

**Pass / fail / not run and explanation:** Pass.

**Interpretation and limit of what the test establishes:** The tests establish the behaviour of the specific authorisation, content and truncated-transfer cases exercised. They do not establish that every possible transfer interruption or storage failure has been tested.

**Failure correction and next action:** No outstanding failure from these focused tests.

**AI/source acknowledgement where applicable:** ChatGPT assisted with documentation.

---

## Record 5: Synchronisation and conflict resolution

**Student number:** 100862618

**Week and task:** Week 10, synchronisation planning and deterministic conflict resolution.

**Immutable tag and full commit hash:** Week 10 changes are not yet committed. Current HEAD: `9d622dd0617e0ca71c19bbc8fbe911d5aac88409` (`week09`).

**Date/time and timezone:** 23 November 2026, GMT.

**OS, architecture, go version, CGO_ENABLED, C compiler:** Windows 11, amd64, Go 1.27.1. `CGO_ENABLED=0`. GCC was not available locally.

**Docker/Compose versions and image digest where relevant:** Not applicable to the package-level tests.

**Exact command and working directory:** Run from `source/`.

```powershell
go test -tags acceptance ./internal/syncstate -count=1 -timeout 60s
```

**Expected behaviour and requirement ID:** Verify the synchronisation state and conflict-resolution acceptance tests, including consistent decisions when competing versions are considered.

**Observed output (attach complete, sanitised transcript):** The synchronisation acceptance tests passed. The Week 10 evidence folder contains screenshots of deterministic conflict tests and conflict-resolution results.

**Pass / fail / not run and explanation:** Pass.

**Interpretation and limit of what the test establishes:** The tests support the synchronisation and conflict-resolution behaviour covered by the acceptance suite. They do not prove correctness for every possible ordering of concurrent events.

**Failure correction and next action:** No outstanding failure from the recorded acceptance command.

**AI/source acknowledgement where applicable:** ChatGPT assisted with documentation.

---

## Record 6: Three-node replication and coordinator independence

**Student number:** 100862618

**Week and task:** Week 10, three-node replication and coordinator independence.

**Immutable tag and full commit hash:** Week 10 changes are not yet committed. Current HEAD: `9d622dd0617e0ca71c19bbc8fbe911d5aac88409` (`week09`).

**Date/time and timezone:** 23 November 2026, GMT.

**OS, architecture, go version, CGO_ENABLED, C compiler:** Windows 11, amd64, Go 1.27.1. `CGO_ENABLED=0`. GCC was not available locally.

**Docker/Compose versions and image digest where relevant:** Docker Engine 29.9.3 and Docker Compose 5.7.0. Image digest not recorded.

**Exact command and working directory:** The three-node practical checks were carried out using the Week 10 deployment and node environment. The screenshots in `evidence/week10/screenshots/` show the recorded node health, peer registries, replicated file and coordinator-independence results. The complete command transcript was not retained in the information available for this record.

**Expected behaviour and requirement ID:** Verify that the three nodes communicate, exchange file information and maintain the expected replicated file state without relying on a single coordinator.

**Observed output (attach complete, sanitised transcript):** The recorded screenshots show the three-node health check, peer registry information, secure replication, replicated file and coordinator-independence checks.

**Pass / fail / not run and explanation:** Practical checks recorded as completed. The evidence is based on the saved screenshots; a complete command transcript is not available in this record.

**Interpretation and limit of what the test establishes:** The screenshots provide evidence of the displayed three-node results. They do not replace a complete execution transcript or prove behaviour under every possible network failure.

**Failure correction and next action:** Retain the screenshots with the Week 10 evidence. Do not claim additional failure scenarios unless supported by a recorded test.

**AI/source acknowledgement where applicable:** ChatGPT assisted with documentation.

---

## Record 7: Application and transfer acceptance tests

**Student number:** 100862618

**Week and task:** Week 10, application lifecycle and transfer regression tests.

**Immutable tag and full commit hash:** Week 10 changes are not yet committed. Current HEAD: `9d622dd0617e0ca71c19bbc8fbe911d5aac88409` (`week09`).

**Date/time and timezone:** 23 November 2026, GMT.

**OS, architecture, go version, CGO_ENABLED, C compiler:** Windows 11, amd64, Go 1.27.1. `CGO_ENABLED=0`. GCC was not available locally.

**Docker/Compose versions and image digest where relevant:** Not applicable to the local test command.

**Exact command and working directory:** Run from `source/`.

```powershell
go test -tags acceptance ./internal/app ./internal/transfer -count=1 -timeout 60s
```

**Expected behaviour and requirement ID:** Verify the application and transfer acceptance tests, including application lifecycle behaviour and transfer-related regression scenarios.

**Observed output (attach complete, sanitised transcript):** Both `internal/app` and `internal/transfer` passed.

**Pass / fail / not run and explanation:** Pass.

**Interpretation and limit of what the test establishes:** The tests confirm the scenarios included in the application and transfer packages. The existing application shutdown test checks cancellation and bounded shutdown of the application. It does not directly establish shutdown while an active replication transfer is in progress.

**Failure correction and next action:** No outstanding failure from the executed command. Active-replication shutdown should not be described as directly tested.

**AI/source acknowledgement where applicable:** ChatGPT assisted with documentation.

---

## Record 8: Race-enabled acceptance tests

**Student number:** 100862618

**Week and task:** Week 10, race-enabled acceptance testing.

**Immutable tag and full commit hash:** Week 10 changes are not yet committed. Current HEAD: `9d622dd0617e0ca71c19bbc8fbe911d5aac88409` (`week09`).

**Date/time and timezone:** 23 November 2026, GMT.

**OS, architecture, go version, CGO_ENABLED, C compiler:** Windows 11, amd64, Go 1.27.1. Local `CGO_ENABLED=0`. GCC was not installed or available in the local PowerShell environment.

**Docker/Compose versions and image digest where relevant:** Docker Engine 29.9.3 and Docker Compose 5.7.0. Image digest not recorded.

**Exact command and working directory:** The local command was run from `source/`.

```powershell
go test -race -tags acceptance ./internal/membership ./internal/transfer ./internal/syncstate -count=1 -timeout 60s
```

The local run did not start because Go reported:

```text
go: -race requires cgo; enable cgo by setting CGO_ENABLED=1
```

The race-enabled acceptance suite was then run through Docker from `source/`:

```powershell
docker build --progress=plain --no-cache -f ..\deployment\Dockerfile --target acceptance ..
```

**Expected behaviour and requirement ID:** Execute the acceptance suite with the Go race detector enabled and identify any data races in the executed test paths.

**Observed output (attach complete, sanitised transcript):** The local race command did not execute because CGO was disabled and a local C compiler was unavailable. The Docker acceptance build completed successfully with CGO enabled. The race-enabled acceptance tests passed for the packages with tests, including the application, HTTP API, membership, security, storage, synchronisation and transfer packages. Packages without test files were reported accordingly.

**Pass / fail / not run and explanation:** Docker race-enabled acceptance run: Pass. Local Windows race command: Not run because the required CGO environment was unavailable.

**Interpretation and limit of what the test establishes:** No races were detected in the test paths executed by the Docker race-enabled acceptance suite. This does not prove that every possible execution is race-free. The local command that failed to start is not a race-detector pass and is not evidence of a reported data race.

**Failure correction and next action:** The race-enabled suite was executed in Docker with CGO enabled. The successful Docker result is the race-test evidence.

**AI/source acknowledgement where applicable:** ChatGPT assisted with documentation.

---

## Record 9: Failure handling and preservation of committed data

**Student number:** 100862618

**Week and task:** Week 10, Task 10.8, failure handling and recovery.

**Immutable tag and full commit hash:** Week 10 changes are not yet committed. Current HEAD: `9d622dd0617e0ca71c19bbc8fbe911d5aac88409` (`week09`).

**Date/time and timezone:** 23 November 2026, GMT.

**OS, architecture, go version, CGO_ENABLED, C compiler:** Windows 11, amd64, Go 1.27.1. `CGO_ENABLED=0`. GCC was not available locally.

**Docker/Compose versions and image digest where relevant:** Docker Engine 29.9.3 and Docker Compose 5.7.0 for the Docker race-enabled acceptance run. Image digest not recorded.

**Exact command and working directory:** Run from `source/`.

```powershell
go test -tags acceptance ./internal/membership ./internal/transfer ./internal/syncstate -count=1 -timeout 60s
```

```powershell
go test -tags acceptance ./internal/httpapi -run 'TestPeer(FileTransferAuthorizationAndContent|GossipBindsJWTSubjectToMTLSIdentity)' -count=1 -v
```

```powershell
go test -tags acceptance ./internal/transfer -run TestTruncatedTransferPreservesCommittedFile -count=1 -v
```

**Expected behaviour and requirement ID:** Check that invalid peer access and incomplete transfers are rejected, that failed transfers do not replace previously committed data, and that the relevant membership and synchronisation acceptance tests pass.

**Observed output (attach complete, sanitised transcript):** The recorded acceptance tests passed. The peer tests rejected the unauthorised cases. The truncated-transfer test confirmed that the existing committed file and its metadata were preserved after the incomplete transfer was rejected.

**Pass / fail / not run and explanation:** Pass for the failure scenarios covered by the executed tests.

**Interpretation and limit of what the test establishes:** The results demonstrate rejection and state preservation for the tested scenarios. They do not establish that every listed failure scenario, including shutdown during active replication, was directly exercised.

**Failure correction and next action:** No outstanding failure from the executed tests. Any scenario not covered by a recorded test should remain identified as untested rather than reported as passed.

**AI/source acknowledgement where applicable:** ChatGPT assisted with documentation.

---

## Record 10: Week 10 evidence and documentation

**Student number:** 100862618

**Week and task:** Week 10, evidence and technical documentation.

**Immutable tag and full commit hash:** Week 10 changes are not yet committed. Current HEAD: `9d622dd0617e0ca71c19bbc8fbe911d5aac88409` (`week09`). The Week 10 tag and final commit details will be added after the Week 10 changes and evidence are committed.

**Date/time and timezone:** 23 November 2026, GMT.

**OS, architecture, go version, CGO_ENABLED, C compiler:** Windows 11, amd64, Go 1.27.1. Local `CGO_ENABLED=0`; GCC was not available locally.

**Docker/Compose versions and image digest where relevant:** Docker Engine 29.9.3 and Docker Compose 5.7.0. Image digest not recorded.

**Exact command and working directory:** Evidence stored under `evidence/week10/`, with screenshots under `evidence/week10/screenshots/`.

**Expected behaviour and requirement ID:** Keep the Week 10 implementation evidence, test results, screenshots and technical notes together. Evidence should be sanitised and should not expose private keys, passwords or tokens.

**Observed output (attach complete, sanitised transcript):** The Week 10 evidence folder contains `evidence-record-cw2.md`, `peer-and-consistency-contracts.md` and the recorded screenshots for membership, recovery, gossip, secure transfer, conflict resolution, three-node replication, coordinator independence and race-enabled acceptance testing.

**Pass / fail / not run and explanation:** Documentation and evidence prepared. The final Git commit and Week 10 tag have not yet been created.

**Interpretation and limit of what the test establishes:** The evidence records the tests and practical checks that were actually completed, together with their limitations. A screenshot is evidence of the output visible at the time; it does not independently establish behaviour outside the displayed test or check.

**Failure correction and next action:** Review the evidence, ensure that no secrets or private credentials are included, then commit the Week 10 work and create the Week 10 tag.

**AI/source acknowledgement where applicable:** ChatGPT assisted with drafting and editing. Technical statements and test outcomes are based on the implementation, recorded command results and saved screenshots.

---

## Record 11: Week 10 integrated acceptance checks

**Student number:** 100862618

**Week and task:** Week 10, integrated release checks and CW2 acceptance matrix.

**Immutable tag and full commit hash:** No Week 10 tag was present. Commit tested: `d3c649feeddf324150b8316bc45ae35599cb27fe`.

**Date/time and timezone:** 29 November 2026; exact time not recorded; GMT.

**OS, architecture, go version, CGO_ENABLED, C compiler:** Windows 11, amd64, Go 1.27.1, `CGO_ENABLED=0`. GCC was not available locally. The Docker acceptance build enabled CGO.

**Docker/Compose versions and image digest where relevant:** Docker Engine 29.9.3 and Docker Compose 5.7.0. Image digest not recorded.

**Exact command and working directory:** Run from `source/`.

```powershell
go mod verify
go build ./...
go test ./... -count=1 -timeout 60s
go test -tags acceptance ./... -count=1 -timeout 60s
go test -race -tags acceptance ./... -count=1 -timeout 120s
go vet ./...
```

The local race command could not start because CGO was disabled. The race-enabled acceptance suite was run through the Docker acceptance target:

```powershell
docker build --progress=plain --no-cache -f ..\deployment\Dockerfile --target acceptance ..
```

**Expected behaviour and requirement ID:** CW2-RT0 and CW2-AT1 through CW2-AT7 should meet the conditions recorded in `acceptance-matrix.md`. The standard and secure Compose deployments should start their three nodes; health probes should identify each node, HTTPS should validate, and a peer request without a client certificate should be rejected.

**Observed output (attach complete, sanitised transcript):** `go mod verify`, build, standard tests, acceptance tests and vet passed. The Docker race-enabled acceptance build passed. Standard Compose probes identified `node-a`, `node-b` and `node-c`; the secure nodes became healthy. The HTTPS probe returned `{"node_id":"node-a","status":"ok"}`, and the peer probe without a client certificate returned `tls: certificate required`. Windows curl reported Schannel's `revocation status is unknown`; Dockerized curl verified the same HTTPS endpoint successfully. A combined raw transcript was not retained.

**Pass / fail / not run and explanation:** Pass for the listed Go checks and recorded deployment scenarios. The local race command did not start because CGO was disabled; the Docker race run passed. Shutdown during active file replication was not separately tested.

**Interpretation and limit of what the test establishes:** The results establish that the recorded test cases passed. They do not prove every possible shutdown and replication interleaving.

**Failure correction and next action:** Run the race check in Docker when local CGO is unavailable. Test shutdown during active file replication if that scenario is required.

**AI/source acknowledgement where applicable:** AI assisted with organising the evidence. Results are from the repository's Go test commands and Docker deployment checks.