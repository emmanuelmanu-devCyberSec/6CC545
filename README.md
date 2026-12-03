# Secure Distributed File Service

## Abstract

This project implements a distributed file service in Go. Independent nodes
maintain local file content and metadata, expose HTTP APIs, and communicate
through gRPC and authenticated peer services. The implementation combines
bounded event delivery, verified storage operations, membership management,
mutual TLS, JSON Web Token (JWT) authorization, and deterministic
synchronization planning. Each node is independently configured and owns its
local state; the system does not depend on a permanent central coordinator.

## System model

The application is composed as one process per node. A node has a validated
identity, network listeners, local catalogue and peer state, a bounded
process-local event bus, and a storage directory. Nodes exchange peer messages
and file data over network protocols; local events coordinate components
within a node and are not a durable inter-node message queue.

The `cmd/node` entry point parses and validates configuration, installs
interrupt and termination handling, and delegates lifecycle management to
`internal/app`. The application package composes the services and owns their
startup and bounded shutdown. Node identity, listen and advertised addresses,
peer configuration, timeouts, storage paths, and security settings are
validated before the services are started.

## Architecture and implementation

| Package | Responsibility |
|---|---|
| `internal/config` | Parse and validate command-line and environment configuration. |
| `internal/app` | Construct the node's components, register services, and coordinate shutdown. |
| `internal/httpapi` | Provide health, status, peer, file, and protected REST endpoints. |
| `internal/state` | Maintain peer registry, catalogue, inbox, and persistent state. |
| `internal/storage` | Commit and read local file content with size and digest validation. |
| `internal/events` | Deliver metadata events through bounded in-memory subscriptions. |
| `internal/membership` | Track authenticated peer membership, liveness, and expiry. |
| `internal/rpcfiles` | Implement the Protocol Buffers file service over gRPC. |
| `internal/transfer` | Retrieve and verify peer file content. |
| `internal/syncstate` | Plan synchronization and resolve competing versions deterministically. |
| `internal/security` | Configure TLS, verify peer identities, validate JWTs, and apply role checks. |
| `internal/ipc` | Encode and validate bounded TCP and UDP messages. |

Storage content and metadata have distinct responsibilities. `internal/storage`
owns file bytes and verifies the expected size and SHA-256 digest before
committing a write. The catalogue tracks file metadata and, in secure mode,
persists version and writer information under the configured data directory.
A failed or truncated write must not replace an existing committed file.

The event bus is process-local, non-blocking, and bounded. Each subscriber has
an independent bounded queue. If a matching queue is full, the newest event is
dropped and the drop count is reported; publishing does not wait for a slow
consumer. Events contain metadata rather than file bodies or credentials.
`file.added` is published only after verified storage commit, and notification
delivery status does not reverse that commit.

Membership and synchronization are separate from transport. Authenticated
peer announcements refresh membership; expired peers are marked unavailable.
Synchronization planning compares file versions and produces deterministic
decisions, while transfer performs the actual content retrieval and
verification.

## Communication and security

The implementation supports HTTP APIs, TCP and UDP messaging, and a
Protocol-Buffers-defined gRPC `FileService`. In the secure deployment, client
and peer HTTP traffic uses TLS, peer services require mutual TLS, and protected
operations require JWT authorization. Peer identity is derived from and
checked against the verified certificate identity; a node identifier supplied
in a request is not sufficient proof of identity.

JWTs use HS256 and carry issuer, audience, subject, expiry, and role claims.
Reader and writer permissions are checked by the service; request-provided role
values are not trusted. Development credentials are generated locally for
testing and are not production key-management infrastructure.

The public health endpoint returns minimal health and identity information.
Peer file operations require authenticated peer identity and membership
checks. TLS protects transport; it does not replace input validation, storage
integrity checks, authorization, or bounded resource use.

Detailed request schemas, status codes, wire formats, and limits are specified
in [API and protocol contracts](docs/api-and-protocols.md). Trust assumptions,
assets, roles, and residual risks are documented in the
[threat model](docs/threat-model.md).

## Development and verification

The Go module is in `source/` and targets Go 1.23. Run module and test commands
from that directory:

```powershell
Push-Location source
go mod verify
go build ./...
go test ./... -count=1 -timeout 60s
go test -tags acceptance ./... -count=1 -timeout 120s
go vet ./...
Pop-Location
```

Race-enabled acceptance tests require CGO and a supported C compiler. The
repository's Docker acceptance target supplies a Linux Go toolchain with CGO
enabled:

```powershell
docker build --target acceptance --build-arg GO_IMAGE=golang:1.27.3-bookworm -t cw2-acceptance:local .
```

This target runs
`CGO_ENABLED=1 go test -race -tags acceptance ./... -count=1 -timeout 120s`.
The recorded test commands and outcomes are available in
[test results](docs/test-results.txt) and
[final acceptance evidence](evidence/final-acceptance/test-results.txt).

## Secure local deployment

The root `compose.yaml` defines three instances of the actual `cmd/node`
application. Each node has a distinct identity and persistent data volume.
The host-published HTTPS API ports are loopback-bound: node A uses `8441`,
node B `8442`, and node C `8443`. Peer HTTPS and gRPC listeners are available
within the Compose network and are not published to the host.

Create local development credentials before starting the deployment:

```powershell
Copy-Item .env.example .env
.\scripts\generate-dev-certs.ps1
docker compose config --quiet
docker compose up --build -d
docker compose ps
docker compose exec node-a /app/probe -url https://127.0.0.1:8443/healthz -ca /run/secrets/ca.crt
```

The certificate utility writes short-lived certificates and signing material
to `secrets-fresh/` and refuses to overwrite an existing output directory.
The token utility can issue a short-lived local test token:

```powershell
.\scripts\new-dev-token.ps1 -Role reader -Subject lab-user
```

Use `-Role writer` when testing a write operation. Treat the printed token as a
secret. Do not place generated credentials or tokens in source control.

Stop the services with `docker compose down`. To remove persistent node data
volumes as well, use `docker compose down -v`; this deletes stored data.
Development credentials can be removed after the services stop.

## Scope and limitations

This implementation is intended for a controlled coursework environment. The
development certificate authority and shared HS256 signing key are not
production credential infrastructure. Host-published HTTPS connectivity was
not reliably demonstrated in the recorded Docker Desktop for Windows
environment; the successful HTTPS health probe was run from within the Compose
network. Race-test success applies to the executions covered by the recorded
test run and is not a proof of race freedom for all possible executions.
