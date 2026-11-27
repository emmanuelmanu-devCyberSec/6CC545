# Role and endpoint matrix

This matrix records the access controls wired into the Week 09 application.

| Endpoint / operation | Identity or permission required | Notes |
|---|---|---|
| `GET /healthz` | No JWT | Minimal health response. HTTPS in required security mode. |
| `GET /v1/status` | JWT `reader` | Read-only status information. |
| `POST /v1/status` | JWT `writer` | Changes the local node status. |
| `GET /v1/peers` | JWT `reader` | Read-only peer information. |
| `POST /v1/peers` | JWT `writer` | Registers a peer for the local teaching environment. |
| `GET /v1/files` | JWT `reader` | Read access to file information/content through the API. |
| `POST /v1/files` | JWT `writer` | Write operation. |
| `GET /v1/messages` | JWT `reader` | Read messages. |
| `POST /v1/messages` | JWT `writer` | The private peer listener additionally requires mTLS and matches the certificate URI, token subject and message node ID. |
| `GET /v1/remote-files` | JWT `reader` plus secure peer communication | The route uses the secure remote-file handler and configured TLS identity. |
| gRPC `ListFiles` | Verified mTLS peer identity and JWT `reader` | The claimed requester ID must match the peer certificate URI. |
| `/v1/peer/announce` | Verified peer client certificate and peer identity validation | Private peer HTTPS listener; mTLS required. |
| `/v1/peer/files/{name}` | Verified peer client certificate and peer identity validation | Private peer HTTPS listener; mTLS required. |

## Role definitions

- **Reader:** may perform the protected read operations listed above.
- **Writer:** may perform the protected read and write operations listed above.
- **Peer identity:** node-to-node operations use a certificate issued by the configured CA. The certificate URI SAN is checked against the claimed node identity.

The public API uses method-specific JWT role middleware for protected REST routes. The private peer HTTPS listener requires a verified client certificate and checks identity on peer-specific operations. gRPC `ListFiles` additionally requires a reader JWT. These are separate controls: a peer certificate establishes the connecting node identity; it does not replace per-call authorization.

## Deliberately limited endpoints and compatibility paths

- `/healthz` is intentionally a minimal public health endpoint. It is not a substitute for an authenticated application operation.
- The legacy HTTP health-only lifecycle path is retained for inherited regression tests. Required security mode uses HTTPS.
- `cmd/deploycheck` is supplied deployment scaffolding. Its `/healthz` endpoint reports `deployment-scaffold-only` and `assessment_ready: false`; it is not the secured CW2 node.
- The root `/` route returns 404. No application functionality is exposed there.

The application wiring retains compatibility branches for tests where the validator is absent. Those branches must not be interpreted as the required-security deployment configuration.
