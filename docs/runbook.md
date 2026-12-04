# CW2 Runbook

This runbook describes how to verify and run the submitted snapshot from the
repository root. It applies to the secure three-node deployment in the root
`compose.yaml`. Use a working copy of the repository; do not generate
credentials inside a copy that must remain unchanged.

## Prerequisites

- Go compatible with `source/go.mod`
- Docker Desktop with Docker Compose
- Git, if obtaining the snapshot from the repository

The Go module, application source, tests, and dependency lock files are in
`source/`. The deployment files are at the repository root and in
`deployment/`. Keep generated certificates, private keys, and tokens out of
version control and out of the submission archive.

## Verify the source

From the repository root, run these PowerShell commands:

```powershell
Push-Location source
go mod verify
go build ./...
go test ./... -count=1 -timeout 60s
go test -tags acceptance ./... -count=1 -timeout 120s
go vet ./...
Pop-Location
```

Race-enabled acceptance tests require CGO and a supported C compiler. To run
the repository's Linux race-enabled acceptance target with Docker:

```powershell
docker build --target acceptance --build-arg GO_IMAGE=golang:1.27.3-bookworm -t cw2-acceptance:local .
```

## Prepare local credentials

The secure Compose deployment expects development credentials under
`secrets-fresh/`. The certificate utility refuses to overwrite an existing
output directory. If `secrets-fresh/` already exists, do not overwrite or
reuse it blindly: retain it securely for the lab, or prepare a clean working
copy before generating a new set.

From the repository root:

```powershell
Push-Location source
go run ./cmd/devcert -out ..\secrets-fresh
Pop-Location
```

The utility creates a local CA, certificates for `node-a`, `node-b`, and
`node-c`, and a JWT signing key. These are short-lived lab credentials, not
production credentials. Never commit or distribute the private keys.

Optionally issue a short-lived local test token:

```powershell
Push-Location source
go run ./cmd/devtoken -key ..\secrets-fresh\jwt.key -role reader -sub lab-user -ttl 5m -iss cw2-lab -aud cw2-api
Pop-Location
```

Treat the printed token as a secret. Do not paste it into evidence, logs, or
the submission.

## Start and check the deployment

From the repository root, create the local environment file if needed, validate
the Compose configuration, then build and start the three nodes:

```powershell
if (-not (Test-Path .env)) { Copy-Item .env.example .env }
docker compose config --quiet
docker compose up --build -d
docker compose ps
```

Wait until the nodes report healthy, then verify the HTTPS health endpoint
from inside the Compose network:

```powershell
docker compose exec node-a /app/probe -url https://127.0.0.1:8443/healthz -ca /run/secrets/ca.crt
```

The health endpoint is intentionally unauthenticated. To check the host-published
HTTPS port while validating the server certificate against the generated CA:

```powershell
curl.exe --cacert .\secrets-fresh\ca.crt https://localhost:8441/healthz
```

The root Compose file binds the three HTTPS ports to loopback: `8441` for
node A, `8442` for node B, and `8443` for node C. Peer HTTP and gRPC listeners
are available only on the Compose network.

## Stop and clean up

Stop and remove the containers and network:

```powershell
docker compose down
```

Node data is held in named Docker volumes and remains after `down`. To also
remove that data, use the following only when it is safe to permanently delete
the lab's node state:

```powershell
docker compose down -v
```

Keep development credentials private and separate from the coursework
archive. Remove them only after the deployment has stopped and they are no
longer needed.

## Submission references

The submission report is `cw2-report.pdf`; the work history is recorded in
`implementation-log.md`; the repository reference and immutable tag details
are in `repository.txt`. Curated evidence is under `evidence/`. See the root
`README.md` for the project overview and links to the API, threat model, and
test results.
