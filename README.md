# Bijih

**Single-binary Mining & Smelter OT-to-IT Telemetry Gateway, Live Fault/Chaos Lab, Transactional SAP PM Work-Order Outbox, and Exact-Integer Metallurgical Reconciliation Workbench in Go 1.27.**

> **Disclaimer & Honest Scope:** *Bijih* ("ore" in Indonesian) is an independent IT/OT engineering portfolio project modeled on copper-gold open-pit mining, concentrator, and double-flash smelter operations. All telemetry streams, asset fleets, production figures, and the embedded Mock SAP S/4HANA OData server are synthetic/local simulations for deterministic testing and benchmarking. It contains **zero proprietary data** from any mining company and does **not** connect to a live SCADA PLC, Fleet Management System, or production SAP RFC/OData instance.

Built in pure **Go 1.27 (`CGO_ENABLED=0`, 0 third-party dependencies)** — compiles into one **8.41 MiB** (`8,821,248` bytes) static binary with an embedded strict-CSP Operations Console (`//go:embed`) and optional distroless non-root container packaging (`Dockerfile` / `compose.yaml`). Runs cleanly on laptops and GitHub Codespaces without Kafka, PostgreSQL, or API keys.

---

## Architecture

```mermaid
flowchart TB
    subgraph Field["OT / Fleet Sources (Synthetic · Live Sim · CSV/NDJSON Upload)"]
        PIT["Open-Pit Fleet (FMS)<br/>Haul Trucks HT-793 · Shovels SH-6060"]
        PLANT["Crusher & Concentrator<br/>Primary Crusher · SAG Mill · Flotation"]
        SMELT["Double-Flash Smelter<br/>Flash Furnace · Matte Temp · Off-Gas SO2"]
    end

    subgraph Core["Bijih Single Binary (Go 1.27 · 0 External Deps)"]
        GW["Live Streaming Gateway (internal/gateway)<br/>Edge LTE Buffering · Chaos Controls · Dual SSE"]
        SPOOL["Crash-Safe CRC32C WAL Spool (internal/spool)<br/>BJH1 Framing · SyncOnAppend · Bounded Dedup · CSV/NDJSON"]
        RULES["Deterministic Rule Engine (internal/rules)<br/>BIJIH001–BIJIH012, BIJIH017 · Silent Watchdog · Peak Metrics"]
        RECON["Exact Integer Mass Balance (internal/reconcile)<br/>WMT→DMT · Cu mg · Au µg · Solids · BIJIH013–016, BIJIH018"]
        ERP["SAP PM Outbox & Mock OData (internal/erp)<br/>CSRF + Idempotency-Key · 3x Backoff · DLQ · P1 SoD · SHA-256 Chain"]
        STORE["Atomic Run Store (internal/store)<br/>Cross-Process .store.lock · Path Guard · Temp+Fsync+Rename"]
        OUT["Reporters & CI Gate (internal/report)<br/>text · JSON · Markdown · Handover · Safe CSV · SARIF 2.1.0 · Diff"]
        UI["Embedded Strict-CSP Console (internal/ui)<br/>Zero CDN · Live Lab · What-If · Upload · Prometheus /metrics"]
    end

    PIT & PLANT & SMELT --> GW --> SPOOL
    PIT & PLANT & SMELT --> SPOOL
    SPOOL --> RULES --> ERP
    RECON --> ERP
    RULES & RECON & ERP --> STORE
    GW --> UI
    STORE --> OUT
    STORE --> UI
```

---

## Engineering Capabilities Mapped to Mining & Smelter IT

1. **Pit-to-Plant Store-and-Forward Edge Spool & Live Gateway (`internal/spool`, `internal/gateway`):**
   - Remote open-pit LTE/mesh links drop regularly. Frames are written to an append-only binary WAL (`[4B "BJH1"][4B len BE][4B CRC32C Castagnoli BE][JSON]`, `1 MiB` frame cap) with torn-write tail truncation on crash recovery, optional per-append fsync (`SyncOnAppend`), and idempotent `(asset_id, event_id)` deduplication supporting a bounded FIFO ring window (`MaxDedupWindow`).
   - `internal/gateway` maintains `wal/live.wal` (`SyncOnAppend: true`, `MaxDedupWindow: 100000`) with a continuous 13-asset ticking simulator, LTE link-cut buffering/flush replay, torn-WAL injection recovery, live fault injection, and non-blocking SSE broadcasting.
   - `spool.ParseCSV` (header-driven, up to `50,000` rows) and `spool.ReadNDJSON` (`1 MiB`/line cap) feed external telemetry directly into evaluation.
2. **Deterministic K3/HSE, Predictive Maintenance & OT Integrity Engine (`internal/rules`):**
   - Evaluates 18 transparent, auditable rules (`BIJIH001`–`BIJIH018`) across Safety/K3-HSE, Predictive Maintenance (EWMA + 5-sample vibration slope, sustained coolant thermal runaway, ultra-class tire TKPH overload, SAG mill specific energy, flash-furnace matte temperature), OT/IT integrity (per-asset duplicate replay burst, frozen PLC registers across 4 independent analog sensors, edge clock skew), and metallurgical/fuel reconciliation.
   - Includes a trailing silent-death `BIJIH004` watchdog, a 10-minute per-`(asset, rule)` cooldown, peak telemetry tracking (so transient critical spikes stay visible even after recovery), time-series points, and plain-language `ShiftVerdict` (`SAFE` / `ATTENTION` / `CRITICAL`).
3. **Exact Fixed-Point Metallurgical Mass-Balance Reconciliation (`internal/reconcile`):**
   - Performs exact `int64` / `math/big.Int` fixed-point accounting with WMT→DMT moisture conversion, copper in exact milligrams (`kg × ppm = exact mg`), gold in exact micrograms (`kg × ppb = exact µg`; smelter doré `g × 10⁶ = µg`), and dry solids conservation (`feedDry - (concDry + tailDry + stockpileDelta)`), with zero-denominator guards throughout.
   - Flags pit-to-crusher haulage variance (`BIJIH013`), copper closure error (`BIJIH014`), copper recovery drop (`BIJIH015`), haul fleet specific fuel drift (`BIJIH016`), and smelter cathode copper recovery / dry solids / gold closure breaches (`BIJIH018`).
4. **Transactional SAP PM Work-Order Outbox & Mock S/4HANA OData (`internal/erp`):**
   - Drafts `M1`/`M2` maintenance notifications keyed by deterministic `IdempotencyKey` (`shift_id + asset_id + rule_id`). Order IDs (`SAP-PM-*`) are assigned only after confirmed delivery to the embedded Mock SAP S/4HANA OData server (`/mock-sap/sap/opu/odata/sap/API_MAINTNOTIFICATION/MaintenanceNotification`) using a two-step CSRF token fetch (`X-CSRF-Token: Fetch`) + `Idempotency-Key` POST.
   - Enforces `DRAFT → APPROVED → DELIVERING → DISPATCHED → CLOSED` (or `DRAFT → REJECTED`) with up to **3 exponential-backoff retries**, `FAILED_DLQ` persistence plus `ReplayDLQ`, **P1 Separation of Duties** (different actor required to dispatch/close after approval), mandatory Reject/Close notes, a length-delimited **SHA-256 hash-chained audit trail** with non-destructive tamper simulation (`SimulateTamperCheck`), OData v2 JSON export, and formula-injection-neutralized CSV.
5. **Cross-Process Store, Handover Reports, CI Diff Gate & Strict-CSP Console (`internal/store`, `internal/report`, `internal/ui`):**
   - `internal/store` uses atomic temp+fsync+rename writes, `SanitizeRunID` path-traversal/reserved-name guards, and a pure-stdlib cross-process exclusive `.store.lock` file (`O_CREATE|O_EXCL`, owner token, stale reclaim >30 s).
   - `bijih report --format handover` outputs a plain-language Shift Handover Brief using peak readings and an illustrative USD exposure estimate (`$9,500/t Cu`, `$85/g Au` static reference prices). `bijih diff` exits `1` on regressions.
   - `bijih serve` ships an embedded **Mineral Precision Instrument** Operations Console (ISA-101 calm Mineral Limestone Light default + Basalt Matte Dark theme, 9 HiDPI `<canvas>` telemetry/metallurgy charts, and draggable spring inspector) with strict `Content-Security-Policy: default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'`, Go `http.NewCrossOriginProtection()`, Live Lab/Chaos controls, What-If reconciliation, CSV/NDJSON upload, dual SSE streams, `/healthz`, `/readyz`, and cached Prometheus `/metrics`.

---

## Rule Catalog (`BIJIH001`–`BIJIH018`)

| Rule | Severity | Domain | SAP PM | Summary |
| --- | --- | --- | --- | --- |
| `BIJIH001` | CRITICAL | Safety / K3-HSE | `M2` (`SAFE-FAT`) | Cabin micro-sleep or severe operator fatigue (`>= 85`) |
| `BIJIH002` | HIGH | Safety / K3-HSE | `M3` (`SAFE-SPD`) | Haul truck overspeed (`> 35 km/h`) on loaded downgrade (`<= -6.0%`, `>= 180 t`) |
| `BIJIH003` | CRITICAL | Safety / K3-HSE | `M2` (`ENV-SO2`) | Smelter off-gas SO₂ concentration breach (`>= 250 ppm`) |
| `BIJIH004` | HIGH | Safety / K3-HSE | `M2` (`OT-STALE`) | Active asset heartbeat timeout (`> 180 s` mid-stream gap, trailing silence watchdog, or zero frames) |
| `BIJIH005` | HIGH | Predictive Maint. | `M1` (`MECH-BRG`) | Bearing vibration EWMA (`alpha=0.35`, `>= 7.5 mm/s`) or 5-sample slope (`>= 0.4 mm/s/sample`, latest `>= 5.5 mm/s`) |
| `BIJIH006` | CRITICAL | Predictive Maint. | `M2` (`THERM-CL`) | Engine coolant thermal runaway (`>= 108.0 °C` or 3 consecutive `>= 102.0 °C`) |
| `BIJIH007` | HIGH | Predictive Maint. | `M1` (`TIRE-TKPH`) | Ultra-class haul tire TKPH thermal overload (`>= 1150`) |
| `BIJIH008` | MEDIUM | Predictive Maint. | `M1` (`MILL-EFF`) | SAG mill specific energy (`kWh/t`) `>= +20%` above baseline while throughput `> 500 tph` |
| `BIJIH009` | CRITICAL | Predictive Maint. | `M2` (`HYD-OIL`) | Engine/hydraulic oil pressure collapse (`<= 180 kPa` while running) |
| `BIJIH010` | MEDIUM | OT-IT Integrity | `M3` (`OT-DUP`) | Duplicate telemetry replay burst (`>= 5` dropped duplicates, attributed per asset with `OT-GATEWAY` fallback) |
| `BIJIH011` | MEDIUM | OT-IT Integrity | `M1` (`OT-PLC`) | Frozen PLC / stuck-at-constant analog register (`>= 6` identical non-zero running readings; checks vibration, SO₂, oil pressure, and matte temp independently) |
| `BIJIH012` | LOW | OT-IT Integrity | `M3` (`OT-CLK`) | Live edge-to-HQ clock skew drift (`> 120 s` outside buffered replay) |
| `BIJIH013` | HIGH | Reconciliation | `M1` (`REC-HAUL`) | Pit dispatch vs crusher belt-scale haulage variance (`> 3.50%`) |
| `BIJIH014` | HIGH | Reconciliation | `M1` (`REC-CU`) | Copper mass-balance closure error (`> 2.50%`) |
| `BIJIH015` | MEDIUM | Reconciliation | `M3` (`REC-REC`) | Concentrator copper recovery drop (`< 84.00%` or `> 3.00%` below target) |
| `BIJIH016` | MEDIUM | Reconciliation | `M3` (`EFF-FUEL`) | Haul fleet specific fuel intensity drift (`>= +18.0%` above baseline) |
| `BIJIH017` | CRITICAL | Predictive Maint. | `M2` (`SMELT-MAT`) | Flash smelting furnace matte temperature out-of-band (`< 1180 °C` freeze risk or `>= 1310 °C` refractory breach while running) |
| `BIJIH018` | HIGH | Reconciliation | `M1` (`REC-SMELT`) | Smelter cathode copper recovery (`< 95.50%`), dry solids conservation error (`> 2.00%`), or gold (`Au`) closure error (`> 3.00%`) |

---

## Measured Offline Benchmarks

Measured locally via `bijih bench --out bench/REPORT.md` on `go1.27.4` (`windows/amd64`, 24 logical CPUs, `CGO_ENABLED=0` static binary = **8.41 MiB** / `8,821,248` bytes). Full report in [`bench/REPORT.md`](./bench/REPORT.md):

| Benchmark | Measured Result |
| --- | ---: |
| End-to-End OT Ingest + CRC32C WAL + Dedup + Rules (`25,000` unique + `2,500` dupes) | **792.2 ms** (**34,712 frames/s**) |
| Idempotent Deduplication | **2,500 / 2,500 dropped** |
| WAL Disk Footprint | **9.81 MiB** |
| Durable WAL Fsync Latency (`SyncOnAppend: true`, `50` appends) | p50 **1.71 ms** / p95 **4.56 ms** / p99 **5.88 ms** |
| Crash & Torn-Write WAL Recovery (`10,000` frames + `1` corrupt tail truncated) | **10,000 / 10,000** in **281.82 ms** |
| Multi-Seed Nominal Shifts via WAL (`5` seeds) False Alarms | **0** |
| Multi-Seed Fault Shifts via WAL (`5` seeds, `BIJIH001`–`BIJIH018`) Planted Fault Recall | **90 / 90 (100.0%)** |
| SAP PM Governance SHA-256 Audit Chains Valid | **10 / 10** |
| Exact Integer Mass-Balance Reconciliation (`10,000` shifts) | **134.08 ms** (**74,583 ops/s**) |
| Runtime Memory Snapshot (`HeapAlloc` / `Sys`) | **1.90 MiB / 49.21 MiB** |

---

## Quickstart

Requirements: **Go 1.27+** (zero external packages to download).

```bash
# 1. Verify formatting, static analysis, and unit/integration tests
gofmt -l .
go vet ./...
go test -race -count=1 ./...

# 2. Build static single binary
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/bijih ./cmd/bijih

# 3. Run full offline demo (nominal baseline, fault shift, smelter upset, torn WAL recovery, SAP PM approval, diff)
./bin/bijih demo

# 4. Inspect deterministic 18-rule catalog & standalone integer mass balance
./bin/bijih rules
./bin/bijih reconcile --scenario smelter_upset

# 5. Ingest shifts and export Shift Handover Brief, SARIF 2.1.0, and SAP PM OData JSON
./bin/bijih ingest --scenario smelter_upset --seed 42 --data-dir .bijih --format handover --out handover.md
./bin/bijih ingest --scenario fault_shift --seed 42 --data-dir .bijih --format sarif --out shift.sarif
./bin/bijih workorder list --data-dir .bijih
./bin/bijih workorder export --data-dir .bijih --format odata

# Note: P1 work orders enforce Separation of Duties — approve and dispatch/close require different --actor values;
# reject and close require a non-empty --note.

# 6. Run reproducible offline benchmark
./bin/bijih bench --out bench/REPORT.md

# 7. Launch embedded strict-CSP Operations Console (loopback default; seeds nominal, fault_shift, smelter_upset)
./bin/bijih serve --addr 127.0.0.1:8080 --data-dir .bijih

# 8. Optional: run inside distroless non-root container with built-in healthcheck
docker compose up --build
```

Key Console HTTP endpoints exposed by `bijih serve`:
- **CSV / NDJSON Upload:** `GET /api/templates/{format}` and `POST /api/runs/upload`
- **Live Lab & Chaos:** `POST /api/v1/ingest`, `GET /api/live/state`, `POST /api/live/chaos`, `POST /api/live/sim`, `GET /api/live/stream`
- **What-If Reconciliation:** `POST /api/reconcile/whatif`
- **Audit Integrity & Tamper Simulation:** `GET /api/runs/{id}/audit/verify`, `POST /api/runs/{id}/audit/tamper-test`
- **SAP PM Work Orders & Mock OData:** `POST /api/runs/{id}/workorders/{orderId}/action`, `POST /api/runs/{id}/workorders/{orderId}/replay-dlq`, `/mock-sap/sap/opu/odata/sap/API_MAINTNOTIFICATION/MaintenanceNotification`
- **Ops & Probes:** `GET /healthz`, `GET /readyz`, `GET /metrics`, `GET /api/runs/{id}/stream`

---

## Repository Layout & ADRs

```text
cmd/bijih/             Single-binary CLI entrypoint
internal/
  domain/              Shared contracts, frame/mass-balance validation, plain-language ShiftVerdict
  spool/               Crash-safe CRC32C WAL, SyncOnAppend, bounded dedup ring, NDJSON & CSV parsers
  gateway/             Live streaming gateway (live.wal), LTE cut/flush, torn-WAL lab, ticking sim, SSE fan-out
  sim/                 Deterministic seeded 13-asset simulator (nominal, fault_shift, outage_storm, smelter_upset)
  rules/               BIJIH001–BIJIH018 catalog, EWMA/slope/multi-sensor PLC/matte temp/watchdog evaluator
  erp/                 SAP PM outbox, MockSAPServer (CSRF + Idempotency-Key + 503 outage), SHA-256 chain, exports
  reconcile/           Exact integer (WMT→DMT, Cu mg, Au µg, solids) metallurgical reconciliation
  store/               Atomic run store with path-traversal guard and cross-process .store.lock
  report/              text, JSON, Markdown, Shift Handover Brief, safe CSV, SARIF 2.1.0, CI diff gate
  ui/                  //go:embed strict-CSP Operations Console, REST API, dual SSE, Prometheus /metrics
  bench/               Reproducible offline throughput, fsync latency, recovery, and recall benchmark suite
  cli/                 CLI orchestration, subcommands, healthcheck, and pipeline wiring
docs/adr/              Architecture Decision Records (ADR-01 to ADR-03)
bench/REPORT.md        Measured offline benchmark report
Dockerfile             Multi-stage static build into gcr.io/distroless/static-debian12:nonroot
compose.yaml           Single-service Compose stack with persistent /data volume & /healthz check
.github/workflows/     GitHub Actions CI
```

- [ADR-01: Crash-Safe CRC32C Edge Spool, Live Gateway & Cross-Process Locking](./docs/adr/ADR-01-crc32c-spool-and-idempotency.md)
- [ADR-02: Deterministic OT/IT Rule Engine (`BIJIH001`–`BIJIH018`), Watchdog & Shift Verdict](./docs/adr/ADR-02-deterministic-rules-and-hysteresis.md)
- [ADR-03: Exact Integer WMT→DMT, Cu/Au & Solids Reconciliation and Transactional SAP PM Outbox](./docs/adr/ADR-03-fixed-point-mass-balance-and-sap-outbox.md)

---

## Limits & Future Work

- **Synthetic Data Only:** Fault recall (`100.0%`) and nominal false alarms (`0`) are measured on seeded simulated shifts. Live mining sensors exhibit non-stationary drift, calibration gaps, and haul-road variability requiring site-specific threshold tuning.
- **Static Reference Valuation:** USD exposure estimates in `ShiftVerdict` and handover briefs use fixed illustrative prices (`$9,500/t Cu`, `$85/g Au`), not live commodity feeds.
- **Single-Node Local Persistence:** The WAL spool and file-backed run store coordinate processes on one host via `.store.lock` without distributed multi-node replication.
- **No Live PLC/SAP Drivers:** OPC-UA/Modbus field polling and production SAP RFC/OData auth are intentionally out of scope; ERP delivery exercises the embedded local `MockSAPServer` so everything runs deterministically offline.
