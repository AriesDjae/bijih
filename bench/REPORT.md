# Bijih Offline Benchmark Report

Generated deterministically by `bijih bench` on `2027-01-01T16:06:47Z`.

## Environment

- **Go Runtime:** `go1.27.4`
- **OS / Arch:** `windows/amd64`
- **Logical CPUs:** `24`
- **External Dependencies:** `0` (pure Go standard library)

## Measured Results

| Benchmark | Metric | Measured |
| --- | --- | ---: |
| End-to-End OT Ingest + CRC32C WAL + Dedup + Rules | Total frames processed (`25000` unique + `2500` dupes) | **792.2 ms** (**34712 frames/s**) |
| Idempotent Deduplication | Duplicates dropped | **2500 / 2500** |
| WAL Disk Footprint | CRC32C-framed binary WAL size | **9.81 MiB** |
| Durable WAL Fsync Latency (`SyncOnAppend: true`, `50` appends) | p50 / p95 / p99 | **1.71 ms / 4.56 ms / 5.88 ms** |
| Crash & Torn-Write WAL Recovery | Frames recovered cleanly (`1` corrupt tail truncated) | **10000 / 10000** in **281.82 ms** |
| Multi-Seed Nominal Shifts via WAL (`5` seeds) | False alarms | **0** |
| Multi-Seed Fault Shifts via WAL (`5` seeds, `BIJIH001`–`BIJIH018`) | Planted fault recall | **90 / 90 (100.0%)** |
| SAP PM Governance Audit Trail | Valid SHA-256 hash chains | **10 / 10** |
| Exact Integer Mass-Balance Reconciliation | `10000` shift reconciliations | **134.08 ms** (**74583 ops/s**) |
| Runtime Memory Snapshot | HeapAlloc / Sys | **1.90 MiB / 49.21 MiB** |

## Honest Scope & Limits

- All telemetry and metallurgical shift figures are generated synthetically by `internal/sim` to test engineering invariants deterministically.
- Measurements reflect single-machine local SSD execution without live SCADA PLC polling, remote LTE radio links, or live SAP RFC network round-trips.
