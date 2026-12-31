# Bijih Offline Benchmark Report

Generated deterministically by `bijih bench` on `2026-12-31T01:12:56Z`.

## Environment

- **Go Runtime:** `go1.27.4`
- **OS / Arch:** `windows/amd64`
- **Logical CPUs:** `24`
- **External Dependencies:** `0` (pure Go standard library)

## Measured Results

| Benchmark | Metric | Measured |
| --- | --- | ---: |
| End-to-End OT Ingest + CRC32C WAL + Dedup + Rules | Total frames processed (`25000` unique + `2500` dupes) | **329.1 ms** (**83550 frames/s**) |
| Idempotent Deduplication | Duplicates dropped | **2500 / 2500** |
| WAL Disk Footprint | CRC32C-framed binary WAL size | **9.81 MiB** |
| Crash & Torn-Write WAL Recovery | Frames recovered cleanly (`1` corrupt tail truncated) | **10000 / 10000** in **137.36 ms** |
| Multi-Seed Nominal Shifts (`5` seeds) | False alarms | **0** |
| Multi-Seed Fault Shifts (`5` seeds, `BIJIH001`–`BIJIH016`) | Planted fault recall | **80 / 80 (100.0%)** |
| SAP PM Governance Audit Trail | Valid SHA-256 hash chains | **5 / 5** |
| Exact Integer Mass-Balance Reconciliation | `10000` shift reconciliations | **60.23 ms** (**166023 ops/s**) |
| Runtime Memory Snapshot | HeapAlloc / Sys | **3.03 MiB / 49.19 MiB** |

## Honest Scope & Limits

- All telemetry and metallurgical shift figures are generated synthetically by `internal/sim` to test engineering invariants deterministically.
- Measurements reflect single-machine local SSD execution without live SCADA PLC polling, remote LTE radio links, or live SAP RFC network round-trips.
