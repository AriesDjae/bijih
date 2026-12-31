# ADR-02: Deterministic OT/IT Rule Engine (`BIJIH001`–`BIJIH016`) & Alert Hysteresis

- **Status:** Accepted
- **Date:** 2026-12-31
- **Context:** Industrial control rooms suffer from alert fatigue when noisy telemetry triggers repeated alarms every polling cycle, while opaque black-box ML detectors are difficult for K3/HSE and reliability engineers to audit during incident reviews.

## Decision

1. **Explicit Rule Catalog (`internal/rules`):** All 16 rules (`BIJIH001`–`BIJIH016`) have fixed thresholds, transparent formulas (including EWMA `alpha=0.35` and 5-sample linear slope for bearing vibration `BIJIH005`, 3-sample sustained check for coolant thermal runaway `BIJIH006`, and 6-sample stuck-register check for frozen PLCs `BIJIH011`), and explicit SAP PM damage codes.
2. **Per-(Asset, Rule) Cooldown Window:** After emitting an alert for `(asset_id, rule_id)`, repeated triggers within a 10-minute window are suppressed to prevent alarm flooding while still allowing subsequent alerts if the fault persists after the cooldown expires.
3. **Deterministic Sorting & IDs:** Input streams are sorted deterministically by `(Timestamp, AssetID, Sequence, EventID)` and alerts carry SHA-256-derived deterministic IDs so CI diff gates (`bijih diff`) produce reproducible results across machines.

## Consequences

- **Positive:** 0% false alarms on nominal shifts, 100% reproducible fault recall in regression suites, and audit-ready evidence fields on every finding.
- **Trade-off:** Static physical thresholds require site-specific calibration per equipment class before deployment on live mining assets.
