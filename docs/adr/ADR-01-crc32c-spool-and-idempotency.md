# ADR-01: Crash-Safe CRC32C Edge Spool & Idempotent Deduplication

- **Status:** Accepted
- **Date:** 2026-12-31
- **Context:** Open-pit mining fleets and remote concentrator/smelter edge gateways operate over intermittent LTE/mesh radio links. When connectivity drops or a field gateway loses power mid-write, telemetry frames must neither vanish nor be double-counted when buffered batches replay upon reconnect.

## Decision

1. **Binary Framed Append-Only WAL (`internal/spool`):** Each telemetry frame is persisted as `[4B magic "BJH1"][4B payload_len uint32 BE][4B CRC32C Castagnoli BE][JSON payload]` capped at `1 MiB` per frame.
2. **Torn-Write Tail Recovery:** On `Open`, the WAL scans sequentially from offset `0`. Any truncated header/payload, invalid magic, oversized length, or CRC32C mismatch at the tail triggers safe truncation back to the last verified frame boundary (`CorruptFramesTrunc`), preserving all committed frames.
3. **Idempotent Deduplication:** Every frame is keyed by `asset_id::event_id`. Replayed frames from network retries or partition recovery are counted (`DuplicatesDropped`) without corrupting downstream EWMA/slope state or duplicating alerts.

## Consequences

- **Positive:** Zero external brokers or CGo dependencies; deterministic crash recovery verified on disk; replay storms become observable signals (`BIJIH010`) rather than silent data inflation.
- **Trade-off:** Single-node local WAL without multi-node Raft replication; intended as an edge/site store-and-forward buffer feeding upstream enterprise historians or data lakes.
