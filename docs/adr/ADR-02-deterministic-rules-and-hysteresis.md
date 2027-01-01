# ADR-02: Deterministic OT/IT Rule Engine (`BIJIH001`–`BIJIH018`), Watchdog & Shift Verdict

- **Status:** Accepted
- **Date:** 2027-01-01
- **Context:** Industrial control rooms suffer from alert fatigue when noisy telemetry triggers repeated alarms every polling cycle, while short critical spikes disappear behind later "latest tick" snapshots. At the same time, K3/HSE, reliability, and operations leads need transparent, auditable thresholds plus a concise handover summary across open-pit, concentrator, and double-flash smelter stages.

## Decision

1. **Explicit 18-Rule Catalog (`internal/rules`, `internal/reconcile`):**
   - Stream rules (`BIJIH001`–`BIJIH012`, `BIJIH017`) run in `internal/rules/engine.go` with fixed formulas: bearing vibration EWMA (`alpha=0.35`, `>= 7.5 mm/s`) and 5-sample linear slope (`>= 0.4 mm/s/sample`, latest `>= 5.5 mm/s`) for `BIJIH005`; 3-sample sustained check (`>= 102.0 °C`) or spike (`>= 108.0 °C`) for coolant runaway `BIJIH006`; and flash smelting furnace matte temperature bounds (`< 1180 °C` freeze risk or `>= 1310 °C` refractory breach while running) for `BIJIH017`.
   - Reconciliation rules (`BIJIH013`–`BIJIH016`, `BIJIH018`) run in `internal/reconcile/reconcile.go`, adding double-flash smelter cathode copper recovery (`< 95.50%`), dry solids conservation error (`> 2.00%`), and gold (`Au`) closure error (`> 3.00%`) checks in `BIJIH018`.
2. **Mid-Stream & Full-Site `BIJIH004` Silent-Death Watchdog:** Detects heartbeat gaps `> 180 s` both between consecutive timestamps for an asset and across the full stream when an asset stops reporting before stream end (`maxStreamTimestamp - lastSeen > 180 s` for `framesSeen >= 2` or `ExpectAllAssets`), plus a zero-frame check when `ExpectAllAssets` is enabled.
3. **Per-Asset `BIJIH010` & Multi-Sensor `BIJIH011` Integrity Checks:**
   - `BIJIH010` triggers when `duplicatesDropped >= 5` and attributes the burst to the asset with the highest count in `DuplicatesByAsset` (lexicographic tie-break, `OT-GATEWAY` fallback).
   - `BIJIH011` tracks 4 analog sensors independently (`vibration_rms_mms`, `so2_offgas_ppm`, `oil_pressure_kpa`, `matte_temp_c`), flagging `>= 6` consecutive identical non-zero readings (`diff < 1e-9`) while running and resetting when stopped.
4. **Cooldown, Determinism, Peak Telemetry & Plain-Language `ShiftVerdict`:**
   - A 10-minute per-`(asset, rule)` cooldown prevents alarm storms. Frames sort deterministically by `(Timestamp, AssetID, Sequence, EventID)` and alerts use SHA-256-derived deterministic IDs for reproducible `bijih diff` CI gates.
   - `EvaluateStreamWithOptions` records per-asset peak/min metrics (`PeakVibrationMmS`, `PeakCoolantTempC`, `PeakTireTKPH`, `PeakSO2PPM`, `MinOilPressureKPa`, `PeakSpecificEnergy`, `PeakMatteTempC`, `MaxHeartbeatGapS`) and full `TelemetrySeries` points so brief critical excursions are never hidden by later healthy readings.
   - `domain.BuildShiftVerdict` distills each run into a `SAFE` / `ATTENTION` / `CRITICAL` headline, plain-language summary, top 1–3 actions, and an illustrative USD exposure estimate (static `$9,500/t Cu`, `$85/g Au` reference prices, explicitly labeled non-live).

## Consequences

- **Positive:** `0` false alarms across 5 nominal seeds and `90 / 90 (100.0%)` planted-fault recall across 5 fault seeds (`BIJIH001`–`BIJIH018`) via WAL replay; brief spikes remain visible in shift handover briefs; every alert carries machine-readable evidence fields and SAP PM codes.
- **Trade-off:** Static physical thresholds require site-specific calibration per equipment class before live deployment, and illustrative USD reference prices do not track live market pricing.
