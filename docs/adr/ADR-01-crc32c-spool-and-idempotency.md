# ADR-01: Crash-Safe CRC32C Edge Spool, Live Gateway & Cross-Process Locking

- **Status:** Accepted
- **Date:** 2027-01-01
- **Context:** Open-pit mining fleets and remote concentrator/smelter edge gateways operate over intermittent LTE/mesh radio links and may be accessed concurrently by both the CLI and the live Operations Console. Telemetry must survive mid-write power loss without silent corruption, bound memory during long-running streams, avoid duplicate replays on reconnect, and persist runs safely across processes without CGo or external brokers.

## Decision

1. **Binary Framed Append-Only WAL (`internal/spool`):** Each frame is persisted as `[4B magic "BJH1"][4B payload_len uint32 BE][4B CRC32C Castagnoli BE][JSON payload]` capped at `1 MiB` per frame. On `Open` / `OpenWithOptions`, any truncated header/payload, invalid magic, oversized length, CRC32C mismatch, or invalid JSON/frame at the tail triggers safe truncation back to the last verified frame boundary (`CorruptFramesTrunc`), preserving all committed frames.
2. **Durable `SyncOnAppend` & Bounded Deduplication Window (`spool.Options`):**
   - `SyncOnAppend: true` issues `file.Sync()` after every accepted `Append` (measured locally at `p50 / p95 / p99 = 1.71 ms / 4.56 ms / 5.88 ms` over 50 appends in `bench/REPORT.md`).
   - `MaxDedupWindow` bounds memory on long-lived streams using a FIFO ring buffer that evicts the oldest `asset_id::event_id` keys once capacity is reached (`0` = unlimited).
3. **Live Store-and-Forward Gateway & CSV/NDJSON Ingestion (`internal/gateway`, `internal/spool/csv.go`):**
   - `gateway.Gateway` opens `<dataDir>/wal/live.wal` with `SyncOnAppend: true` and `MaxDedupWindow: 100000`, replays committed records on startup, runs a continuous 13-asset ticking simulator, buffers telemetry at the edge during simulated LTE link cuts, replays up to 4 buffered frames back through the WAL on flush to verify idempotent deduplication, supports torn-WAL crash-recovery drills, and broadcasts `LiveEvent` updates non-blockingly over SSE (`subChannelBuf = 64`).
   - Batch ingestion accepts both bounded NDJSON (`spool.ReadNDJSON`, `1 MiB`/line cap) and header-driven CSV (`spool.ParseCSV`, `50,000`-row cap).
4. **Cross-Process Store Lockfile (`internal/store/lock.go`, `internal/store/store.go`):**
   - Run snapshots use atomic `temp + fsync + close + rename` (with a Windows-safe replace fallback) and strict `SanitizeRunID` validation (rejecting traversal characters, dots, and Windows reserved device names).
   - A pure-stdlib exclusive lockfile (`.store.lock` via `O_CREATE|O_EXCL`) writes a random 16-byte hex owner token, retries with `5–15 ms` jittered backoff up to a `5 s` timeout, and safely reclaims stale locks older than `30 s` by re-statting, atomically renaming aside, and re-verifying age and contents before deletion.

## Consequences

- **Positive:** Zero external brokers or CGo dependencies; identical pure-stdlib locking across Windows and Linux; durable crash recovery and bounded memory for long-running live streams; replay storms surface cleanly as `BIJIH010`.
- **Trade-off:** Single-host persistence without multi-node Raft replication; per-append fsync trades raw burst throughput for crash durability on the live gateway path. When `MaxDedupWindow` evicts an old key, replays older than the window are no longer deduplicated.
