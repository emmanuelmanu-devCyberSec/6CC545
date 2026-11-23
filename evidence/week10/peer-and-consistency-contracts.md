Markdown format
# Task 10.1: Peer and Consistency Contracts

## 1. Peer Announcement Structure

Each peer announcement contains four fields:

- **ID:** The unique identity of the announcing node.
- **Address:** The HTTPS endpoint where the peer can be contacted.
- **Incarnation:** A number that identifies the current lifetime of a node.
- **Sequence:** A counter that increases whenever the node publishes a new announcement.

The node ID must contain between 1 and 32 characters. Only letters, numbers, underscores and hyphens are allowed.

The announcement contains advertised information. It does not prove that the sender is actually the node it claims to be.

## 2. Peer Limits and Endpoint Validation

The membership table has a configurable maximum peer count. The limit must be between 1 and 128, and the table must reject new peers when its capacity is reached.

Peer addresses must use HTTPS because peer communication is protected using mutual TLS. Each advertised address must contain a valid hostname or IP address and a port between 1 and 65535.

Wildcard IP addresses, credentials, query strings, fragments and unsupported URL paths are not permitted.

These checks help prevent invalid or unreachable addresses from being added to the membership table.

## 3. Authentication and Peer Identity

A peer's identity must be verified using its client certificate during the mutual TLS connection.

The certificate identity used by the current implementation follows this format:

`spiffe://cw2.local/{peerID}`

The authenticated peer ID must be extracted from the verified certificate identity and supplied to the membership acceptance function as `authenticatedPeerID`.

The ID received in the JSON announcement must never be treated as proof of identity. It must be compared with the authenticated transport identity. If the two identities do not match, the announcement must be rejected.

This separation is important because an untrusted sender could otherwise claim to be another registered node.

## 4. Incarnation and Sequence Validation

Incarnation and sequence numbers are used to identify newer announcements without depending on system clock timestamps.

Both values must be greater than zero.

An announcement is considered newer when:

- Its incarnation number is higher than the previously accepted incarnation.
- Its incarnation is the same, but its sequence number is higher than the previously accepted sequence.

An announcement with an older incarnation or an already accepted sequence must be rejected as a replay.

When a node restarts, it must use a higher incarnation number. Its sequence counter can then start again from the beginning.

## 5. Peer Expiry and Persistence

Peer expiry is based on the receiver's local time when an announcement is accepted. Remote timestamps must not be trusted to determine whether a peer is still active.

When a peer has not been updated within the configured TTL, it is removed from the active membership table.

However, its latest accepted incarnation and sequence numbers must remain stored as watermarks. This prevents an expired peer from becoming active again by sending an old announcement.

Watermarks must also survive receiver restarts. Restoring saved watermarks must not automatically restore previously active peers as live members. A peer must send a valid new announcement before it becomes active again.

## 6. Validation and State Transitions

All announcement fields and authentication details must be validated before the membership table is modified.

The expected state transitions are:

- **Unknown to Active:** A valid announcement from an authenticated peer is accepted.
- **Active to Active:** A newer announcement updates the peer's information and local last-seen time.
- **Active to Expired:** The peer is removed when its TTL is reached.
- **Expired to Active:** The peer can return with a newer valid announcement.
- **Replay rejected:** An old or repeated announcement is rejected without refreshing the peer's last-seen time.

Validation errors should be returned before changing the table. These include invalid identity, identity mismatch, invalid endpoint, zero incarnation or sequence, replayed announcements and capacity limits.

The membership table should also return detached snapshots and watermark copies so that other parts of the application cannot directly modify its internal state.

## 7. Consistency and Conflict Resolution

The system uses logical versions rather than clock timestamps to resolve conflicting records. This avoids depending on different nodes having perfectly synchronised clocks.

Records are ordered using their logical version and writer ID. The higher version takes priority. If two records have the same version, the writer ID provides a deterministic ordering.

If the same writer publishes different content using the same version, this is treated as equivocation and must return `ErrEquivocation`. The system must not use a content hash to choose between conflicting records.

Identical records with the same writer and version are treated as duplicates rather than new updates.

These rules help different nodes reach a consistent state while still allowing them to operate independently without a permanent coordinator.
