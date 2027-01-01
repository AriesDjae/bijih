# Bijih v2 Design Specification — Apple-Crafted Live Mining & Smelter OT/IT Operations Workbench

- **Date:** 2027-01-01
- **Status:** Ready for User Approval (Builder-Reviewed)
- **Target Repo:** `D:\Project\bijih` (`github.com/AriesDjae/bijih`)
- **Language / Runtime:** Pure Go 1.27 (`CGO_ENABLED=0`, **zero external third-party dependencies**), embedded vanilla HTML/CSS/JS + HiDPI `<canvas>` (`//go:embed assets/*`)

---

## 1. Intent & The Why

Bijih v1 proved solid Go fundamentals (CRC32C WAL, exact-integer copper mass balance, strict CSP, passing Linux `-race` CI), yet failed the most important product test: **when opened in a browser, even its owner could not understand what was happening, draw a conclusion, or do useful work.**

Specifically, Bijih v1 suffers from four core failures:
1. **Passive Wall of Jargon Rows:** Six raw database-style tables (`assets`, `alerts`, `massbalance`, `workorders`, `diff`, `audit`) drown the reader in unexplained codes (`BIJIH006`, `M2 P1`, `THERM-CL`, `687,300,000,000 mg`) without ever answering in plain language: *"Is the operation safe right now? What broke? What should I do next?"*
2. **Design & Trust Breakdown:** Hard 2px copper borders, cramped monospace blocks, broken 5+1 KPI grid on laptops, zero process visualization, zero telemetry curves, and a **transient-spike blind spot** (`ShiftRun` drops the 30-tick stream and keeps only tick-29 `Latest*` readings, displaying `CRITICAL` badges next to healthy-looking `SO2 68 ppm | Coolant 85 C`).
3. **Batch Demo Masquerading as a Live OT-to-IT Gateway:** No live streaming ingestion, no real network-cut/store-and-forward loop, no live SSE replay, no CSV/NDJSON upload for real user data, no real Transactional Outbox delivery worker / Mock SAP OData endpoint / DLQ, plus real backend bugs (`BIJIH004` silent-death blind spot, cross-process `index.json` split-brain overwrite).
4. **Incomplete AMMAN Mineral Domain Story:** Claims *"copper-gold open-pit + concentrator + double-flash smelter"*, yet omits Gold (`Au`), Moisture (`WMT → DMT`), solids conservation, and ignores already-generated smelter/fleet fields (`MatteTempC`, `FuelRateLph`, `HaulDistanceKm`).

**Goal of Bijih v2:** Transform Bijih into an **Apple-crafted, immediately understandable, genuinely usable Mining & Smelter OT-to-IT Workbench** — where anyone grasps the shift verdict in 5 seconds, interacts with live telemetry, chaos switches, custom NDJSON/CSV uploads, interactive Cu-Au What-If reconciliation, and real Transactional SAP PM delivery without leaving the single static binary.

---

## 2. Goals, Non-Goals & Anti-Goals

### Goals
1. **5-Second Plain-Language Comprehension:** Every shift opens with a clear operational verdict (*Safe / Needs Attention / Critical*), plain-English summary of what happened and why, estimated production impact, and prioritized action cards — with technical codes (`BIJIH*`, FLOC, exact `mg`, SHA-256) available one click deeper via progressive disclosure.
2. **Genuine Hands-On Utility (Not a Read-Only Viewer):**
   - Run live SSE shift replays with an interactive timeline scrubber.
   - Trigger real backend chaos scenarios (Cut Pit LTE Link → WAL buffering & flush/dedup; Inject Torn WAL Write → CRC32C truncation recovery; Simulate SAP S/4HANA 503 Outage → outbox retry/backoff/DLQ + manual replay).
   - Upload and audit custom `.ndjson` or `.csv` telemetry files (with downloadable templates directly from the UI).
   - Use an interactive **Copper + Gold + Moisture What-If Reconciliation Calculator** (`<canvas>` flow diagram + live sliders + save/export Shift Handover Brief).
3. **Apple Design Craft (`apple-design` principles):**
   - Translucent glass chrome (`backdrop-filter: blur(20px) saturate(180%)`), scroll-edge fade instead of harsh borders, adaptive **Light & Dark themes** (smoothly eased, WCAG AA ≥ 4.5:1 contrast everywhere).
   - Optical system typography (`system-ui`, negative tracking on display numerals, `tabular-nums`, weight+contrast hierarchy, `rem` scaling).
   - **Calm-Until-Abnormal** spatial topology: healthy equipment stays quiet; anomalies draw immediate focus.
   - **Direct Manipulation & Interruptible Fluid Motion:** Custom pure-JS spring engine (`damping`, `response`, velocity handoff, `project(v, 0.998)` momentum projection, `rubberband()` boundary resistance) driving a draggable **Slide-Over Inspector Sheet** and **Timeline Scrubber**, plus crisp HiDPI `<canvas>` 2D charts.
   - Full accessibility: `prefers-reduced-motion`, `prefers-reduced-transparency`, `prefers-contrast`, keyboard navigation, focus management.
4. **Authentic AMMAN IT/OT & Enterprise Engineering Depth:** Fix `BIJIH004` silent-death watchdog, cross-process store locking, Cu+Au+Moisture+Solids reconciliation, active Double-Flash Smelter rules (`BIJIH017`–`BIJIH018`), telemetry-coupled simulation, Separation of Duties in SAP PM governance, real embedded Mock SAP S/4HANA OData server + Outbox worker, `log/slog`, cached Prometheus metrics with histograms, honest WAL fsync benchmarks, and `Dockerfile` + `compose.yaml`.

### Non-Goals
- No third-party Go modules or npm/CDN runtime dependencies (`go.mod` remains 0 external dependencies; `CGO_ENABLED=0` single static binary).
- No live hardware SCADA/PLC/OPC-UA drivers or real production SAP credentials (all external interfaces remain 100% deterministic, offline, and self-contained).
- No external database/broker requirement (runs cleanly on a laptop or GitHub Codespace with zero setup).

### Anti-Goals (Failure Conditions Even If Tests Pass)
- Landing screen dominated by dense raw-code tables where a human cannot tell what conclusion to draw.
- Showing a `CRITICAL` asset badge beside normal-looking latest readings (losing peak/spike context).
- Fake UI toggles that animate client-side without exercising actual Go WAL, Outbox, Mock SAP, or Reconciliation logic.
- Weakening Bijih's strict CSP (`style-src 'self'`, zero `innerHTML`, zero external URLs) or breaking `go test -race ./...`.

---

## 3. Approaches Considered

| Approach | Summary | Trade-Offs | Decision |
|---|---|---|---|
| **A. Live OT/IT Operations & Chaos Workbench + Apple Spatial UI** | Full upgrade across Core (streaming ingest, live SSE replay, chaos lab, real Transactional Outbox + Mock SAP OData, Cu-Au Double-Flash + Moisture + What-If, SoD, store locking, `BIJIH004` fix) + complete Apple-grade spatial UI overhaul. | Largest implementation scope; touches domain, rules, reconcile, erp, store, gateway, CLI, and UI. Highest real-world utility and AMMAN portfolio impact. | **Selected by User** |
| **B. Local CSV/NDJSON Audit & Shift-Handover Utility + Apple UI** | Focus on file upload, Cu-Au What-If calculator, and Shift Handover export with Apple UI; no live gateway/SSE/chaos/outbox worker. | Practical desktop data utility, but lacks OT-to-IT streaming resilience and ERP outbox depth crucial for mining IT architecture roles. | Rejected |
| **C. Apple UI Overhaul + Minimal Core Bugfixes** | Keep batch architecture mostly intact, fix only critical bugs (`BIJIH004`, peak metrics, store lock), and invest ~80% in UI polish. | Fastest and lowest risk, but backend remains a thin batch demo without real gateway/outbox depth. | Rejected |

---

## 4. Product & Information Architecture (UX Blueprint)

### 4.1 Four Task-Oriented Workspaces (Replacing 6 Raw Database Tabs)
The top bar is a sleek translucent glass chrome (`backdrop-filter: blur(20px) saturate(180%)`) containing:
- Brand mark (**Bijih** — plain subtitle: *Mining & Smelter Operations Workbench*)
- **Apple Segmented Navigation** (4 clear workspaces with live count pills):
  1. **Overview** — *Understand the mine in 5 seconds & act on what matters*
  2. **Live Lab** — *Stream live shifts, test outages/crashes, or upload your own telemetry*
  3. **Metal Balance** — *Visual Cu & Au flow diagram + interactive What-If calculator*
  4. **Compare & Audit** — *Before/after shift comparison, SHA-256 integrity proof & reports*
- Compact right utility cluster: **Shift Switcher** (human label: `Fault Shift · 0/100 · Dec 31`, not raw UUID), **Role Selector** (`K3 Supervisor` / `Maintenance Planner` / `Shift Lead`), **Light/Dark Theme Toggle**, and **Export / Handover Menu** (`Shift Handover Brief`, `SAP PM OData`, `Safe CSV`, `SARIF`, `JSON`, `Rules Guide`).

### 4.2 Workspace 1: **Overview (Command Center)**
No wall of tables on entry. Structured top-to-bottom for 5-second comprehension:
1. **Plain-Language Verdict Hero Card:**
   - Status pill (`CRITICAL ACTION REQUIRED` / `NEEDS ATTENTION` / `OPERATIONS NORMAL`) + large optical Health Score (`0–100`) + 1-sentence human headline & 2-sentence plain conclusion generated by `domain.BuildShiftVerdict(run)` (e.g., *"4 equipment & safety emergencies need immediate action, 33.2 t of copper is unaccounted (4.83% loss, ~$315k illustrative value), and 10 repair tickets await review."*).
   - Direct primary CTA buttons: **Review Critical Actions**, **Watch Live Replay ▶**, **Download Shift Handover Brief**.
   - Compact 4-metric strip (responsive 4→2→1 grid, zero 5+1 orphan): *Fleet & Plant Ready (`8 / 13`)*, *Cu & Au Recovery (`81.2% Cu · 78.4% Au`)*, *Metal Closure (`4.83% Imbalanced`)*, *Edge WAL Integrity (`386/394 · 1 Crash Recovered`)*.
2. **Interactive Mine-to-Smelter Process Flow (`Open Pit → Crushing → Concentrator → Smelter`):**
   - 4 connected glass stage cards arranged left-to-right (responsive stack on narrow screens) with a `<canvas>` animated flow conduit connecting them.
   - Each stage displays its units as tactile interactive pills ordered by operational flow (`HT-793-01..06`, `SH-6060-01..02` → `CR-PRI-01` → `ML-SAG-01`, `ML-FLOT-01` → `SM-FF-01`, `SM-OG-01`).
   - **Calm-until-abnormal:** Healthy units render in quiet muted glass; `WARNING`/`STALE` glow subtle amber; `CRITICAL` highlight crisp semantic red with their **peak anomaly metric** right on the pill (e.g., `HT-793-03 · Peak 112.5°C`, `SM-OG-01 · Peak 315 ppm SO₂`, `SH-6060-01 · Offline 300s`). Clicking any unit opens the **Slide-Over Inspector Sheet**.
3. **Needs Your Decision Now (Actionable Cards, Not a 10-Column Table):**
   - Split cleanly into **Priority Emergencies & Pending Maintenance Tickets** (filterable by `Needs Action`, `All Alerts`, `All Tickets`, `Zone`, `Search`).
   - Each card explains in plain English: **What happened** (peak vs safe limit), **Why it matters / Recommended next step**, **SAP Delivery Status** (`Draft` / `Approved` / `Delivering` / `In SAP PM` / `DLQ Retry Needed`), and **1-click contextual action** (`Inspect Curve`, `Approve`, `Dispatch to SAP`, `Close`, `Reject` with inline validation & Separation of Duties hint).
   - A collapsible *"View All 13 Units Matrix"* toggle gives power users tabular view on demand without cluttering the default screen.

### 4.3 Fluid **Slide-Over Inspector Sheet** (Apple Design Signature Interaction)
Clicking any equipment pill, alert card, or work order slides in a translucent glass Inspector Sheet from the right (symmetric exit to the right; non-blocking scrim; ESC or backdrop click closes; **1:1 pointer-capture drag-to-dismiss on the sheet grab handle/edge** with velocity handoff, `project(v, 0.998)` momentum decision, and `rubberband()` over-drag resistance!):
- **Header:** Equipment Name (`Haul Truck 793-03`), plain zone (`Open Pit`), Model (`CAT 793F`), SAP FLOC (`SITE-PIT-HT793-03`), Status badge, and **Worst Peak Summary**.
- **Interactive HiDPI `<canvas>` Telemetry Chart (30-Tick History):**
  - Metric selector tabs relevant to the asset (e.g., *Coolant Temp*, *Bearing Vibration + EWMA*, *Tire TKPH*, *Oil Pressure*, *SO₂ Off-Gas*, *Matte Temp*, *SAG kWh/t*).
  - Renders smooth line curve + EWMA overlay + horizontal dashed red/amber danger threshold line + highlighted peak callout marker + pointer hover crosshair scrub showing exact tick timestamp & value!
- **Plain-Language Root Cause & Forensic Evidence:** Translates `Alert.Evidence` into readable chips (`EWMA: 8.29 mm/s`, `Slope: +0.75/sample`, `Limit: 7.50 mm/s`) alongside recommended operator action.
- **Linked SAP PM Ticket Control:** Inline actor/role indicator, mandatory decision note for Reject/Close, Approve/Dispatch/Close/Reject actions, and *"Preview SAP OData Payload"* collapsible JSON drawer.

### 4.4 Workspace 2: **Live Lab (Real-Time Gateway, Chaos Lab & Custom Upload)**
Turns Bijih from a static viewer into a live hands-on tool:
1. **Live Shift Simulator & SSE Replay Player:**
   - Pick Scenario (`Nominal`, `Fault Shift`, `Outage Storm`, `Smelter Upset`), Seed, and Speed (`1×`, `4×`, `10×`).
   - **Interactive Timeline Scrubber (`00:00 ━━●━━ 00:30`):** 1:1 pointer tracking + rubber-band bounds; streams deterministic shift replay ticks from `GET /api/runs/{id}/stream` (and subscribes to real-time chaos/ingest events via `GET /api/live/stream`), updating a compact live stage strip, live telemetry `<canvas>`, WAL counters, and live event feed as anomalies trigger in real time!
2. **Chaos & Resilience Switches (Real Backend Actions with Plain Explanation Banner):**
   - **Cut Pit LTE Link (`lte_cut`):** Toggle offline → live edge frames write to local CRC32C WAL while HQ cursor pauses (`Buffered in Edge WAL: N frames`); reconnect → edge forwarder flushes with intentional retry duplicates, proving idempotent dedup (`0 frames lost, K dupes dropped`).
   - **Inject Power-Loss Torn WAL (`inject_torn_wal`):** Appends a real partial corrupt `BJH1` frame to the WAL file on disk, immediately runs `spool.Open` crash recovery, and shows exact before/after bytes truncated & frames saved.
   - **Simulate SAP S/4HANA Outage (`sap_outage`):** Flips the embedded Mock SAP OData server to return `503 Service Unavailable`. Dispatching a work order visibly enters exponential backoff retries (`Attempt 1/3 → 2/3 → 3/3 → DLQ`), then turning SAP back online + clicking **Replay DLQ** delivers the ticket and stamps the real SAP response ID (`SAP-PM-1000xxxx`)!
3. **Upload & Audit Your Own Telemetry (Real Utility):**
   - Drag-and-drop dropzone accepting `.ndjson` or `.csv` files (up to 4 MiB).
   - 1-click **"Download Sample CSV"** and **"Download Sample NDJSON"** templates so any user can edit numbers in Excel/Notepad, drop the file back in, and immediately get a full scored ShiftRun, charts, alerts, and SAP PM draft tickets!

### 4.5 Workspace 3: **Metal Balance & What-If Calculator**
1. **HiDPI `<canvas>` Copper & Gold Flow Diagram:**
   - Visual horizontal Sankey-style flow in human units (**tonnes `t` Cu**, **kilograms `kg` Au**, **dry metric tonnes `DMT`**), with exact integer `mg` / `µg` audit values shown cleanly on hover/sub-label:
     - `Pit Dispatch (WMT) → Crusher Belt (WMT, haulage variance %) → Moisture Deduction → Concentrator Feed (DMT)`
     - `Concentrator Feed (Cu t / Au kg) → Concentrate (Cu t · Rec % / Au kg · Rec %) + Tailing + Unaccounted (Closure Error %)`
     - `Concentrate → Double-Flash Smelter (FSF → FCF → Cathode Cu t · Smelter Rec % + Doré Au kg)`
     - Solids conservation badge (`Balanced` / `Solids Mismatch`).
2. **Interactive What-If Sliders (Zero Latency Live Preview + Exact Backend Calculation):**
   - Sliders for: **Ore Moisture (%)**, **Feed Cu Grade (%)**, **Feed Au Grade (g/t)**, **Crusher Belt Variance (%)**, **Concentrator Cu Recovery (%)**, **Smelter Recovery (%)**, and **Reference Cu/Au Price ($/t Cu, $/g Au — clearly labeled illustrative)**.
   - Dragging any slider recalculates instantly on the `<canvas>` flow diagram and displays live **Balance Verdict**, **Triggered Rules (`BIJIH013`–`BIJIH016`, `BIJIH018`)**, and **Illustrative Value at Risk ($/shift)**, with **"Verify Exact Integer Balance (Go API)"** (`POST /api/reconcile/whatif`) and **"Save as Shift Snapshot"** buttons!

### 4.6 Workspace 4: **Compare & Audit**
1. **Auto-Run Shift Regression Comparison:**
   - Automatically compares the selected shift against the baseline (with a **Swap ↔** button).
   - Plain verdict banner (*"Regression Detected — Health dropped 100 pts, 4 new critical failures, Cu recovery fell 7.31%"*) with semantic red/green delta cards AND full clickable lists of **New Issues** and **Resolved Issues** (clicking opens the Asset Inspector!).
2. **Visual SHA-256 Audit Chain & Live Tamper Proof:**
   - Visual chain strip (`GENESIS ──► #1 ✓ ──► #2 ✓ ──► ...`) backed by live on-disk verification (`GET /api/runs/{id}/audit/verify` — never trusts cached boolean).
   - **"Run Tamper Simulation"** button (`POST /api/runs/{id}/audit/tamper-test`): clones the audit log in memory, mutates 1 character of entry #1's detail, runs `erp.VerifyAuditChain`, and visually highlights the exact broken link `#1 ✗ → #2 ✗` to prove tamper evidence without corrupting disk data!
3. **Rule Catalog & Enterprise Exports:**
   - Interactive searchable **18-Rule Guide (`BIJIH001`–`BIJIH018`)** consuming `GET /api/rules`, plus direct **SAP PM OData JSON**, **SAP PM Safe CSV**, **Shift Handover Brief (Markdown/HTML print)**, **SARIF 2.1.0**, and **Prometheus `/metrics`** viewer link.

---

## 5. Backend & Core Architecture Changes

### 5.1 Domain Model Extensions (`internal/domain`)
All new fields use `omitempty` for backward compatibility with existing JSON snapshots:
- **`ShiftVerdict` (`types.go`):**
  ```go
  type VerdictLevel string // "SAFE", "ATTENTION", "CRITICAL"
  type ShiftVerdict struct {
      Level              VerdictLevel `json:"level"`
      Headline           string       `json:"headline"`
      Summary            string       `json:"summary"`
      KeyActions         []string     `json:"key_actions"`
      EstimatedImpactUSD int64        `json:"estimated_impact_usd,omitempty"`
      ValuationNote      string       `json:"valuation_note,omitempty"`
  }
  ```
- **`TelemetryPoint` & `AssetHealthSummary` Peaks (`types.go`):**
  - Add compact per-tick `TelemetryPoint` (`Timestamp`, `VibrationMmS`, `VibrationEWMA`, `CoolantTempC`, `OilPressureKPa`, `TireTKPH`, `SO2PPM`, `MatteTempC`, `SpecificEnergy`, `SpeedKmh`, `PayloadTonnes`, `FatigueScore`) stored per asset in `ShiftRun.TelemetrySeries map[string][]TelemetryPoint`.
  - Add peak/worst fields to `AssetHealthSummary`: `PeakVibrationMmS`, `PeakCoolantTempC`, `PeakTireTKPH`, `PeakSO2PPM`, `MinOilPressureKPa`, `PeakSpecificEnergy`, `PeakMatteTempC`, `MaxHeartbeatGapS`, `WorstAlertSummary`, `WorstMetricLabel`.
- **`MassBalanceInput` & `MassBalanceReport` AMMAN Cu-Au-Moisture-Solids (`types.go`):**
  - Inputs (optional with safe defaults so existing callers/tests still pass): `FeedMoistureBps` (e.g. `450` = 4.50%), `ConcMoistureBps` (`850` = 8.50%), `StockpileDeltaKg`, `FeedAuGradePPB` (e.g. `450` ppb = 0.45 g/t), `ConcentrateAuGradePPB`, `TailingAuGradePPB`, `SmelterDoreAuGrams`.
  - Outputs: `FeedDryOreKg`, `ConcentrateDryKg`, `TailingDryKg`, `SolidsClosureErrorBps`, `FeedAuUg`, `ConcentrateAuUg`, `TailingAuUg`, `UnaccountedAuUg`, `AuRecoveryBps`, `AuClosureErrorBps`, `SmelterAuRecoveryBps`.
  - Exact integer math using `math/big.Int`:
    - `DryKg = WetKg * (10000 - MoistureBps) / 10000`
    - `Au_ug = DryKg * GradePPB` (exact: `1 kg * 1 ppb = 1 µg`)!
- **`WorkOrder` Outbox Delivery & SoD Fields (`types.go`):**
  - Add statuses `WorkOrderDelivering WorkOrderStatus = "DELIVERING"` and `WorkOrderDLQ WorkOrderStatus = "FAILED_DLQ"`.
  - Add fields: `ApproverRole`, `DispatchedBy`, `DispatcherRole`, `ClosedBy`, `DeliveryAttempts`, `LastDeliveryError`, `LastAttemptAt`.

### 5.2 Rules, Reconciliation & Simulator Upgrades (`internal/rules`, `internal/reconcile`, `internal/sim`)
1. **Fix `BIJIH004` Silent-Death Watchdog (`internal/rules/engine.go`):**
   - Track `maxStreamTimestamp` across the entire shift. After processing all frames, sweep every asset: if `st.framesSeen > 0 && maxStreamTimestamp.Sub(st.lastSeen) > 180s`, fire `BIJIH004` (`HIGH`, asset status `STALE`). If `st.framesSeen == 0` when other assets emitted frames, fire `BIJIH004` only when `EvaluateOptions.ExpectAllAssets == true` (enabled for simulated full-site shifts; disabled for partial user CSV/NDJSON uploads, which register only assets present in the file enriched from `DefaultAssets()` when IDs match).
2. **Per-Asset `BIJIH010` Attribution (`internal/rules/engine.go` & `internal/spool/spool.go`):**
   - Extend `IngestStats` with `DuplicatesByAsset map[string]int`. `EvaluateStream` attributes `BIJIH010` to the top offending asset (and its true zone/FLOC) when `DuplicatesByAsset` is present, falling back to `"OT-GATEWAY"` only for aggregate-only callers.
3. **Multi-Sensor `BIJIH011` Frozen PLC (`internal/rules/engine.go`):**
   - Detect `>= 6` identical consecutive non-zero running readings across **vibration, SO₂ off-gas, oil pressure, and furnace matte temperature** (not vibration alone).
4. **Activate Dead Telemetry & Double-Flash Smelter Rules (`BIJIH017`–`BIJIH018`):**
   - `BIJIH017` (`CRITICAL`, `predictive_maintenance`, `M2`/`SMELT-MAT`, `GeneratesWorkOrder: true`): Flash Smelting Furnace `MatteTempC` out-of-band (`< 1180 °C` freeze risk or `>= 1310 °C` refractory breach).
   - `BIJIH018` (`HIGH`, `metallurgical_reconciliation`, `M1`/`REC-SMELT`, `GeneratesWorkOrder: true`): Smelter Cathode Cu Recovery `< 95.50%` (when `SmelterFeedConcentrateKg > 0`) OR Solids Conservation Error `> 2.00%` OR Gold (`Au`) Closure Error `> 3.00%` (when `FeedAuGradePPB > 0`). Triggering `BIJIH018` sets `MassBalanceReport.Balanced = false`.
   - Sort `AssetHealthSummary` in **value-chain order** (`open_pit` → `crushing` → `concentrator` → `smelter`, then `Asset.ID`).
5. **Physically Coupled Simulator, Unified FLOC & Aligned Reconciliation AssetIDs (`internal/sim/sim.go`, `internal/reconcile/reconcile.go`):**
   - Derive `MassBalanceInput.PitDispatchOreKg`, `FleetFuelLitres`, and `FleetHaulTonneKm` from aggregated shift telemetry (`PayloadTonnes`, `FuelRateLph`, `HaulDistanceKm`) scaled explicitly by `shiftHours = 12` (12-hour shift with 24× time-compression documented in metadata) so telemetry and mass balance are physically linked.
   - Keep `ScenarioFaultShift` covering `BIJIH001`–`BIJIH016` and add `ScenarioSmelterUpset` covering `BIJIH017`–`BIJIH018` + `BIJIH003` + Au/Moisture closure variance. `bijih bench` evaluates multi-seed recall across both `ScenarioFaultShift` and `ScenarioSmelterUpset` (all 18 rules, routed through the real WAL spool).
   - Unify FLOCs and AssetIDs across `sim` and `reconcile` to real registered units (`CR-PRI-01` / `SITE-CRUSH-PRI-01` for `BIJIH013`, `ML-FLOT-01` / `SITE-MILL-FLOT-01` for `BIJIH014`/`BIJIH015`, `SM-FF-01` / `SITE-SMELT-FF-01` for `BIJIH018`, and `HAUL-FLEET` / `SITE-PIT-FLEET` for `BIJIH016`), and fold per-asset reconciliation alerts into `AssetHealthSummary` statuses/scores so clicking any alert resolves directly to its Inspector Sheet.

### 5.3 Real Store-and-Forward Gateway, Mock SAP S/4HANA & Safe Persistence
1. **Cross-Process Safe Store (`internal/store/store.go`):**
   - Acquire an OS-level lockfile (`<data-dir>/.store.lock` with exclusive create/retry + stale lock safety) around `SaveRun`, `UpdateRun`, `DeleteRun`, and `reloadIndexIfChangedLocked()` before reads/writes. Eliminates split-brain overwrites when `bijih ingest` and `bijih serve` run concurrently.
   - Add `DeleteRun(runID)` for clean run lifecycle management.
2. **Bounded Dedup & Segmented/Durable WAL (`internal/spool/spool.go`):**
   - Add `SyncOnAppend bool` option (`OpenWithOptions`) + `MaxDedupWindow` bounded ring eviction so long-running gateways never leak unbounded RAM.
   - Record `DuplicatesByAsset` during `Append`/`AppendBatch`/`Open`.
3. **Transactional SAP PM Outbox + Embedded Mock SAP OData Server (`internal/erp/sapsim.go`, `internal/erp/outbox.go`):**
   - Embedded in-process HTTP handler (`MockSAPServer`) mounted on `/mock-sap/sap/opu/odata/sap/API_MAINTNOTIFICATION/MaintenanceNotification`:
     - `GET` with `X-CSRF-Token: Fetch` issues a session CSRF token.
     - `POST` validates CSRF token + `Idempotency-Key`, returns `503` when `SAPOutage` chaos toggle is enabled, or returns `201 Created` with a generated `ExternalERPOrderID` (`SAP-PM-1000xxxx`) and idempotent replay on duplicate `Idempotency-Key`.
   - `Outbox.Approve()` **no longer fabricates** `ExternalERPOrderID`; the ERP ID is assigned ONLY when `DispatchToSAP()` receives `201`/`200` from the SAP OData client!
   - Retry worker executes up to 3 attempts with exponential backoff (`150ms`, `300ms`, `600ms`); on exhaustion transitions work order to `FAILED_DLQ` with `LastDeliveryError`, replayable via `ReplayDLQ`. Supports synchronous execution by default (for CLI & deterministic tests, returning `200 OK` with final `DISPATCHED` or `FAILED_DLQ` work order) and `"async": true` for the live UI (immediately transitioning to `DELIVERING`, returning `202 Accepted`, and streaming live attempt events over `GET /api/live/stream`).
   - Offline CLI `bijih workorder dispatch` invokes an ephemeral in-process `MockSAPServer` so CLI workflows stay 100% offline while exercising the exact OData CSRF + POST contract.
   - **Separation of Duties (SoD):** Add optional `role` field to action requests (`k3_supervisor`, `maintenance_planner`, `shift_lead`, `plant_engineer`). For Priority 1 (`CRITICAL`) work orders, `Dispatch` and `Close` require `actor != ApprovedBy` (in the UI, switching the top-bar Role Selector switches both role and default operator persona name — e.g. `Rina (K3 Supervisor)` → `Budi (Maintenance Planner)` → `Dian (Shift Lead)` — making handoff effortless in 1 click). `Reject` and `Close` require a non-empty `note`.
   - **Cross-Shift Open WO Dedup helper:** CLI/Gateway checks open work orders (`DRAFT`/`APPROVED`/`DISPATCHED`) for `(AssetID, DamageCode)` when requested, preventing cross-shift ticket spam while keeping per-shift idempotency deterministic.
4. **Live Gateway & Chaos Engine (`internal/gateway/gateway.go`):**
   - Owns a dedicated live WAL session (`<data-dir>/wal/live.wal`), HQ watermark cursor, event broadcaster (`GET /api/live/stream`), and chaos toggles (`LTECut`, `SAPOutage`), plus `IngestFrames([]TelemetryFrame)` (used by `POST /api/v1/ingest` and `send_live_burst`), `InjectTornWAL()`, `FlushEdgeBuffer()`, and `SaveLiveSnapshot()` (upserting a dedicated `live-gateway` `ShiftRun` in `store.Store` on flush/burst commit without per-frame lock thrashing).
   - **Upload Isolation:** `POST /api/runs/upload` (CSV/NDJSON file upload) bypasses `LTECut` and evaluates directly into its own isolated persisted `ShiftRun` via `EvaluateAndSpool` (with `ExpectAllAssets: false`), so chaos toggles never break user file audits.
   - Add CSV + NDJSON telemetry parser (`internal/spool/csv.go`) + sample template generators (`ndjson`, `csv`).
5. **Production Ops (`log/slog`, `/metrics`, `Dockerfile`, `compose.yaml`, `bench`):**
   - Use `log/slog` JSON structured logs across gateway, outbox delivery, WAL recovery, and HTTP errors.
   - Cache Prometheus metrics in atomic/mutex snapshots updated on run save/ingest/delivery (zero disk JSON reads per `/metrics` scrape), adding HTTP request latency buckets, WAL backlog/fsync counters, and SAP outbox delivered/retried/DLQ counters.
   - Update `bijih bench` to benchmark BOTH bulk throughput AND durable micro-batch/per-frame `fsync` p50/p95/p99 latency, and run multi-seed recall **through the WAL spool**.
   - Add multi-stage `Dockerfile` + `compose.yaml` (single-container Bijih gateway + optional Prometheus scrape config).

### 5.4 HTTP API Surface (`internal/ui/server.go`)
All existing routes remain intact and backward-compatible; new routes follow identical strict security headers, `http.NewCrossOriginProtection()`, JSON `Content-Type` validation, and `http.MaxBytesReader` caps:
- `POST /api/v1/ingest` — Live telemetry ingest (NDJSON or JSON array) into active gateway WAL/store.
- `POST /api/runs/simulate` — Run & persist a new shift (`scenario`, `seed`, `simulate_torn_wal`).
- `POST /api/runs/upload` — Upload custom `.ndjson` or `.csv` telemetry (max 4 MiB) → evaluate, spool, persist, return `ShiftRun`.
- `DELETE /api/runs/{id}` — Delete a persisted run.
- `GET /api/runs/{id}/stream` — Server-Sent Events deterministic tick-by-tick replay of a persisted run's `TelemetrySeries`, `Alerts`, and `WorkOrders` (`speed=1|4|10`), clearing per-request write deadline via `http.NewResponseController(w).SetWriteDeadline(time.Time{})`.
- `GET /api/live/stream` — Server-Sent Events real-time gateway event stream (`burst`, `wal_buffered`, `wal_flushed`, `torn_wal_recovered`, `sap_retry`, `sap_delivered`, `sap_dlq`).
- `GET /api/runs/{id}/workorders/export?format=odata|csv|json` — Direct SAP PM OData & Safe CSV export.
- `POST /api/runs/{id}/workorders/{orderId}/replay-dlq` — Replay a `FAILED_DLQ` ticket to Mock SAP OData.
- `GET /api/runs/{id}/audit/verify` — Live on-disk SHA-256 chain recomputation.
- `POST /api/runs/{id}/audit/tamper-test` — Non-destructive in-memory tamper detection demonstration.
- `POST /api/reconcile/whatif` — Exact `math/big` What-If Cu-Au-Moisture calculation (optional `save: true` to snapshot).
- `GET /api/live/state` & `POST /api/live/chaos` — Read/toggle `lte_cut`, `sap_outage`, `inject_torn_wal`, `flush_edge`, `send_live_burst`.
- `GET /api/templates/{format}` — Download ready-to-edit `csv` or `ndjson` telemetry template.
- `GET /api/runs/{id}/export?format=handover` — Add human-readable **Shift Handover Brief** export alongside `json|csv|markdown|sarif|text`.

---

## 6. Apple Design Technical Specification (`internal/ui/assets/*`)

### 6.1 CSP-Compliant Fluid Motion & Materials
Preserves **100% compliance** with `cspHeaderValue` (`style-src 'self'`, zero `style=`, zero `innerHTML`, zero `http://`/`https://`, zero `<script>` inline):
- **Spring Physics Engine (Vanilla JS, ~90 lines):**
  - Implements Apple's designer-friendly `(damping, response)` spring integrator (`damping: 1.0, response: 0.35` default; `damping: 0.8, response: 0.35` on flick release), `project(velocity, 0.998)`, and `rubberband(overshoot, dimension, 0.55)`.
  - Drives **HiDPI `<canvas>` 2D animations** (60fps telemetry scrub crosshair, flowing mine-to-smelter particles, smooth What-If Sankey bar interpolation) AND **Web Animations API (`el.animate`)** for the pointer-captured draggable Slide-Over Inspector Sheet (interruptible mid-flight from current `getComputedStyle(el).transform` matrix, zero inline `style=` attributes!).
  - CSS uses `linear(...)` spring easing curves for segmented control switches, card materialization, and tactile `:active { transform: scale(0.97); }` pointer-down press feedback.
- **Translucent Materials & Adaptive Light/Dark Tokens:**
  - **Dark Mode (Default — Refined Obsidian Glass):** Deep neutral `#0c1016` canvas, layered translucent chrome `rgba(22, 28, 38, 0.72)` with `backdrop-filter: blur(20px) saturate(180%)`, subtle luminous top-edge hairline `rgba(255, 255, 255, 0.08)`, muted text `#9aa9bc` (WCAG AA > 5.8:1), copper-amber accent `#e58a47` reserved strictly for interactive focus & metallurgical highlights.
  - **Light Mode (Refined Warm Alabaster Glass):** `#f5f5f7` Apple canvas, `#ffffff` elevated cards with layered soft ambient shadow, translucent `rgba(255, 255, 255, 0.76)` blurred topbar, `#1d1d1f` ink, `#515154` secondary text, crisp semantic Apple-calibrated green (`#1d8a4e`), amber (`#b86300`), and red (`#d92d20`).
- **Reduced Motion, Transparency & Contrast Media Queries:**
  - `@media (prefers-reduced-motion: reduce)`: disables springs/canvas particle motion, uses 180ms opacity cross-fades.
  - `@media (prefers-reduced-transparency: reduce)`: switches translucent chrome to opaque solid surfaces with `backdrop-filter: none`.
  - `@media (prefers-contrast: more)`: raises surface borders and foreground contrast.

### 6.2 What Is Left to the Builder
- Exact CSS spacing micro-tokens, `<canvas>` font/padding tuning, and responsive breakpoint fine-tuning as long as WCAG AA contrast, zero horizontal overflow, and 100% CSP/security hygiene tests pass.
- Exact sample CSV/NDJSON fixture rows (must parse cleanly back into `POST /api/runs/upload` and trigger at least 2 realistic alerts out of the box when unmodified, or nominal when clean).
- Exact Go unit/integration test decomposition across packages (must pass `go test -race -count=1 ./...` and `node --check internal/ui/assets/app.js`).

---

## 7. Resolved Architecture & Contract Decisions (Builder-Review Calls)

All six engineering contract questions raised during the independent builder review are settled here so implementation has zero guesswork:

1. **Moisture (`WMT → DMT`), Gold (`Au`), and `BIJIH018` Boundaries (Our Call):**
   - `PitDispatchOreKg` vs `CrusherBeltScaleOreKg` (`BIJIH013`) are compared wet-to-wet (both measure wet ROM ore); moisture deduction (`FeedMoistureBps`, `ConcMoistureBps`) applies entering Concentrator Feed and Concentrate (`DryKg = WetKg * (10000 - MoistureBps) / 10000`). `TailingMassKg` is already dry (`TailingDryKg = TailingMassKg`). When moisture is `0`, `DryKg == WetKg` (100% backwards-compatible).
   - Both Copper (`DryKg * GradePPM = mg`) and Gold (`DryKg * GradePPB = µg`) are computed on dry tonnage.
   - `BIJIH018` (`HIGH`, `GeneratesWorkOrder: true`, flips `Balanced = false`) triggers when `SmelterFeedConcentrateKg > 0 && SmelterRecoveryBps < 9550`, OR when `SolidsClosureErrorBps > 200`, OR when `FeedAuGradePPB > 0 && AuClosureErrorBps > 300`. Existing synthetic boundary test fixtures in `reconcile_test.go` will be updated to conserve solid mass (`Feed == Conc + Tail`) so all tests reflect valid physics.
2. **Gateway Persistence, Upload Isolation & Dual SSE Streams (Our Call):**
   - Live gateway runs an isolated WAL (`<data-dir>/wal/live.wal`) and commits to a dedicated `live-gateway` `ShiftRun` on flush/burst commit (`POST /api/v1/ingest`, `flush_edge`, `send_live_burst`) so Overview and `/metrics` reflect live state without per-tick lock contention.
   - `POST /api/runs/upload` (user CSV/NDJSON) always bypasses `LTECut` and persists an independent `ShiftRun` with `ExpectAllAssets: false`.
   - Two clean SSE endpoints: `GET /api/runs/{id}/stream` (deterministic replay of any persisted run) and `GET /api/live/stream` (live gateway & SAP outbox retry events).
3. **Sync/Async SAP PM Outbox, SoD & v1 Test Migration (Our Call):**
   - `POST .../workorders/{orderId}/action` defaults to synchronous execution (`200 OK` with final `DISPATCHED` or `FAILED_DLQ` status) for CLI and deterministic Go tests; UI sends `"async": true` (`DELIVERING` + `202 Accepted` + live attempt events on `/api/live/stream`).
   - P1 (`CRITICAL`) SoD enforces `actor != ApprovedBy` for `Dispatch` and `Close`; switching the UI top-bar Role Selector switches both role and default operator persona name. `Reject` and `Close` require non-empty `note`. Offline CLI `bijih workorder dispatch` invokes an in-process `MockSAPServer`. Existing `erp_test.go` / `ui_test.go` assertions are migrated cleanly to v2 contracts.
4. **`BIJIH004` Silent-Death Scope & Severity (Our Call):**
   - Mid-stream silent death (`framesSeen > 0 && maxStreamTimestamp - lastSeen > 180s`) always fires `BIJIH004`; zero-frame sweep (`framesSeen == 0`) fires only when `EvaluateOptions.ExpectAllAssets == true` (full simulated shifts, not partial uploads). Severity stays `HIGH` (`P2`) and asset status `"STALE"`.
5. **`BIJIH017`–`BIJIH018` Scenario & Benchmark Scope (Our Call):**
   - `ScenarioFaultShift` keeps `BIJIH001`–`BIJIH016`; `ScenarioSmelterUpset` covers `BIJIH017`–`BIJIH018` + `BIJIH003` + Au/Moisture variance. `bijih bench` validates multi-seed recall across both scenarios (all 18 rules) through the real WAL spool.
6. **Reconciliation `AssetID` Alignment & Health Roll-Up (Our Call):**
   - `BIJIH013` → `CR-PRI-01`, `BIJIH014`/`BIJIH015` → `ML-FLOT-01`, `BIJIH018` → `SM-FF-01`, `BIJIH016` → `HAUL-FLEET`; per-asset reconciliation alerts roll up into `AssetHealthSummary` so clicking any reconciliation alert opens its matching Equipment Inspector Sheet and units never falsely show `100/100 HEALTHY` during metal balance failures.
