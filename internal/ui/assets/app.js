(() => {
  'use strict';

  /* ==================== CONSTANTS & DOMAIN HELPERS ==================== */

  const K3_RULES = new Set(['BIJIH001', 'BIJIH002', 'BIJIH003', 'BIJIH006', 'BIJIH009']);
  const MAINT_RULES = new Set(['BIJIH004', 'BIJIH005', 'BIJIH006', 'BIJIH007', 'BIJIH008', 'BIJIH009', 'BIJIH010', 'BIJIH017']);
  const PLANT_RULES = new Set(['BIJIH013', 'BIJIH014', 'BIJIH015', 'BIJIH016', 'BIJIH017', 'BIJIH018']);
  const PLANT_ZONES = new Set(['crushing', 'concentrator', 'smelter']);

  const PERSONAS = {
    k3_supervisor: {
      actor: 'rina-pratama',
      name: 'Rina',
      fullName: 'Rina Pratama',
      roleLabel: 'K3 Supervisor',
      shortLabel: 'Rina · K3',
      focusLabel: 'K3 Priority',
      focusHint: 'Safety & HSE items prioritized first. Approve P1 tickets here, then switch to Maintenance or Shift Lead to dispatch (dual control).',
      matchFn: (item) => {
        const cat = String(item.category || '').toLowerCase();
        const sev = String(item.severity || '').toUpperCase();
        const rid = String(item.ruleId || '').toUpperCase();
        return cat.includes('safety') || sev === 'CRITICAL' || K3_RULES.has(rid);
      }
    },
    maintenance_planner: {
      actor: 'budi-santoso',
      name: 'Budi',
      fullName: 'Budi Santoso',
      roleLabel: 'Maintenance Planner',
      shortLabel: 'Budi · Maint.',
      focusLabel: 'Maint. Priority',
      focusHint: 'Equipment health & SAP PM tickets ready for dispatch prioritized first.',
      matchFn: (item) => {
        const cat = String(item.category || '').toLowerCase();
        const rid = String(item.ruleId || '').toUpperCase();
        const st = item.wo ? String(item.wo.status || '').toUpperCase() : '';
        return cat.includes('predictive') || cat.includes('integrity') ||
          st === 'APPROVED' || st === 'FAILED_DLQ' || st === 'DISPATCHED' ||
          MAINT_RULES.has(rid);
      }
    },
    shift_lead: {
      actor: 'dian-kusuma',
      name: 'Dian',
      fullName: 'Dian Kusuma',
      roleLabel: 'Shift Lead',
      shortLabel: 'Dian · Lead',
      focusLabel: 'Shift Oversight',
      focusHint: 'Full-shift cross-stage oversight. Use this role to cross-verify and dispatch P1 tickets approved by K3.',
      matchFn: (item) => {
        const sev = String(item.severity || '').toUpperCase();
        const st = item.wo ? String(item.wo.status || '').toUpperCase() : '';
        const prio = item.wo ? Number(item.wo.priority) : 0;
        const openWO = st === 'DRAFT' || st === 'APPROVED' || st === 'FAILED_DLQ' || st === 'DELIVERING';
        return sev === 'CRITICAL' || sev === 'HIGH' || ((prio === 1 || prio === 2) && openWO);
      }
    },
    plant_engineer: {
      actor: 'hendra-wijaya',
      name: 'Hendra',
      fullName: 'Hendra Wijaya',
      roleLabel: 'Plant Engineer',
      shortLabel: 'Hendra · Plant',
      focusLabel: 'Plant Priority',
      focusHint: 'Concentrator, flash smelter, and metal balance findings prioritized first.',
      matchFn: (item) => {
        const cat = String(item.category || '').toLowerCase();
        const zone = String(item.zone || '').toLowerCase();
        const rid = String(item.ruleId || '').toUpperCase();
        return cat.includes('metallurg') || cat.includes('reconcil') ||
          PLANT_ZONES.has(zone) || PLANT_RULES.has(rid);
      }
    }
  };

  const RULE_GUIDANCE = {
    BIJIH001: 'Radio driver to pull over safely and initiate fatigue relief rotation.',
    BIJIH002: 'Alert pit dispatch to coach retarder braking and enforce ramp speed limit.',
    BIJIH003: 'Clear downwind smelter deck, engage acid-plant bypass, and inspect off-gas scrubber.',
    BIJIH004: 'Verify vehicle radio/LTE link and confirm operator status via pit dispatch.',
    BIJIH005: 'Schedule ultrasonic bearing inspection and oil sampling before seizure risk escalates.',
    BIJIH006: 'Park haul truck, idle down safely, and dispatch field cooling crew.',
    BIJIH007: 'Reroute truck to shorter haul cycle, lower speed cap, and check tire core heat.',
    BIJIH008: 'Inspect SAG mill liner wear, ball charge level, and feed rock size (P80).',
    BIJIH009: 'Shut down engine immediately to prevent main bearing or hydraulic pump seizure.',
    BIJIH010: 'Check edge WAL acknowledgement and radio retry timers to stop duplicate replays.',
    BIJIH011: 'Inspect PLC analog input card and OPC-UA polling scan for a frozen sensor register.',
    BIJIH012: 'Verify NTP/PTP time sync between field edge gateway and site time server.',
    BIJIH013: 'Calibrate primary crusher belt scale and audit truck payload strut logs.',
    BIJIH014: 'Audit concentrator samplers, moisture assays, and thickener inventory hold-up.',
    BIJIH015: 'Review flotation reagent dosage, grind P80 stability, and oxidized ore blend.',
    BIJIH016: 'Check haul road rolling resistance, shovel queue idling, and engine air filters.',
    BIJIH017: 'Adjust furnace burner feed and lance cooling immediately; inspect refractory thermocouples.',
    BIJIH018: 'Audit flash furnace slag copper losses, matte weights, and precious-metals fire assays.'
  };

  function getRuleGuidance(ruleId, fallbackAction) {
    const rid = String(ruleId || '').toUpperCase();
    if (RULE_GUIDANCE[rid]) return RULE_GUIDANCE[rid];
    return fallbackAction ? cleanProseUnits(fallbackAction) : '';
  }

  const PAGE_TITLES = {
    overview: 'Overview',
    fleet: 'Fleet',
    live: 'Simulation Lab',
    balance: 'Metal Balance',
    audit: 'Governance'
  };

  const STAGES = [
    { zone: 'open_pit', label: 'Open Pit' },
    { zone: 'crushing', label: 'Crushing' },
    { zone: 'concentrator', label: 'Concentrator' },
    { zone: 'smelter', label: 'Flash Smelter' }
  ];

  const METRIC_DEFS = [
    { key: 'coolant_temp_c', label: 'Coolant', unit: '°C', limit: 108, limitDir: 'high', colorKey: 'crit' },
    { key: 'vibration_mms', label: 'Vibration', unit: 'mm/s', limit: 7.5, limitDir: 'high', ewmaKey: 'vibration_ewma', colorKey: 'copper' },
    { key: 'tire_tkph', label: 'TKPH', unit: 'TKPH', limit: 1150, limitDir: 'high', colorKey: 'warn' },
    { key: 'oil_pressure_kpa', label: 'Oil Press.', unit: 'kPa', limit: 180, limitDir: 'low', colorKey: 'steel' },
    { key: 'fatigue_score', label: 'Fatigue', unit: 'pts', limit: 85, limitDir: 'high', colorKey: 'crit' },
    { key: 'so2_ppm', label: 'SO2', unit: 'ppm', limit: 250, limitDir: 'high', colorKey: 'crit' },
    { key: 'matte_temp_c', label: 'Matte', unit: '°C', limit: 1310, limitLow: 1180, limitDir: 'band', colorKey: 'copper' },
    { key: 'specific_energy_kwh_per_t', label: 'SAG Energy', unit: 'kWh/t', limit: 15.0, limitDir: 'high', colorKey: 'warn' },
    { key: 'speed_kmh', label: 'Speed', unit: 'km/h', limit: 35, limitDir: 'high', colorKey: 'steel' },
    { key: 'payload_tonnes', label: 'Payload', unit: 't', limit: null, limitDir: 'none', colorKey: 'ok' }
  ];

  const SCENARIO_LABELS = {
    nominal: 'Nominal',
    fault_shift: 'Fault Shift',
    outage_storm: 'Outage Storm',
    smelter_upset: 'Smelter Upset',
    upload_csv: 'CSV Upload',
    upload_ndjson: 'NDJSON Upload',
    what_if: 'What-If',
    live_stream: 'Live Gateway'
  };

  /* ==================== APPLE SPRING PHYSICS ENGINE ==================== */

  function prefersReducedMotion() {
    return window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
  }

  function springParams(dampingRatio, responseSec) {
    const resp = Math.max(0.08, responseSec);
    const omega = (2 * Math.PI) / resp;
    return {
      stiffness: omega * omega,
      damping: 2 * dampingRatio * omega
    };
  }

  function projectMomentum(velocityPxPerSec, decelerationRate) {
    const d = decelerationRate === undefined ? 0.998 : decelerationRate;
    return (velocityPxPerSec / 1000) * d / (1 - d);
  }

  function rubberband(overshoot, dimension, constant) {
    const c = constant === undefined ? 0.55 : constant;
    const dim = Math.max(1, dimension);
    return (overshoot * dim * c) / (dim + c * Math.abs(overshoot));
  }

  function createSpringDriver(onUpdate, onComplete) {
    let value = 0;
    let target = 0;
    let velocity = 0;
    let stiffness = 0;
    let damping = 0;
    let rafId = 0;
    let lastTs = 0;
    let active = false;

    function stop() {
      if (rafId) {
        cancelAnimationFrame(rafId);
        rafId = 0;
      }
      active = false;
    }

    function step(ts) {
      if (!active) return;
      const dt = lastTs ? Math.min(0.032, Math.max(0.001, (ts - lastTs) / 1000)) : 0.016;
      lastTs = ts;

      const disp = value - target;
      const accel = -stiffness * disp - damping * velocity;
      velocity += accel * dt;
      value += velocity * dt;

      if (Math.abs(value - target) < 0.35 && Math.abs(velocity) < 1.5) {
        value = target;
        velocity = 0;
        active = false;
        rafId = 0;
        onUpdate(value);
        if (onComplete) onComplete(value);
        return;
      }
      onUpdate(value);
      rafId = requestAnimationFrame(step);
    }

    return {
      get value() { return value; },
      get velocity() { return velocity; },
      setImmediate(v) {
        stop();
        value = v;
        target = v;
        velocity = 0;
        onUpdate(value);
      },
      animateTo(nextTarget, opts) {
        const o = opts || {};
        target = nextTarget;
        if (o.velocity !== undefined) {
          velocity = o.velocity;
        }
        if (prefersReducedMotion()) {
          stop();
          value = target;
          velocity = 0;
          onUpdate(value);
          if (onComplete) onComplete(value);
          return;
        }
        const p = springParams(o.damping !== undefined ? o.damping : 1.0, o.response !== undefined ? o.response : 0.34);
        stiffness = p.stiffness;
        damping = p.damping;
        if (!active) {
          active = true;
          lastTs = 0;
          rafId = requestAnimationFrame(step);
        }
      },
      stop
    };
  }

  /* ==================== APPLICATION STATE ==================== */

  const state = {
    tab: 'overview',
    sidebarOpen: false,
    runs: [],
    currentRunId: '',
    currentRun: null,
    loadRunSeq: 0,
    syncRunsSeq: 0,
    softRefreshSeq: 0,
    diffSeq: 0,
    syncRunsTimer: 0,
    softRefreshTimer: 0,
    liveStateTimer: 0,
    resizeTimer: 0,
    burstSeed: 42,
    rules: [],
    rulesModalOpener: null,
    guideModalOpener: null,
    personaKey: 'k3_supervisor',
    roleFocusFirst: true,
    decisionView: 'action',
    dockView: 'fleet',
    zoneFilter: 'all',
    fleetStageFilter: 'all',
    fleetStatusFilter: 'all',
    searchQuery: '',
    busyWOs: new Set(),
    woNotes: new Map(),
    expandedNoteWO: null,
    inspectorExpandedNotes: new Map(),
    activeToasts: new Map(),

    // Fleet interactive bullet chart & sparklines
    bulletRows: [],
    bulletHoverIdx: -1,
    sparklineEntries: [],

    // Inspector Sheet
    inspectorOpen: false,
    inspectorAssetId: '',
    inspectorMetricKey: '',
    inspectorSection: 'wo',
    inspectorHoverIdx: -1,
    inspectorOpener: null,
    inspectorAnim: null,

    // Live Lab & SSE
    liveState: null,
    liveSource: null,
    liveFeed: [],
    liveSeries: [],
    liveFrozen: false,
    liveFrozenSeries: [],
    liveScopeHoverSlot: -1,
    replaySource: null,
    replayPlaying: false,
    replayTicks: [],
    replayIndex: 0,
    scrubberProgress: 0,
    scrubberDragOffset: 0,

    // What-If & Sankey
    sankeyLens: 'cu',
    whatIfBaseline: null,
    whatIf: {
      pitWetKg: 108000000,
      moisturePct: 4.5,
      concMoisturePct: 8.5,
      cuGradePct: 0.58,
      auGradeGt: 0.45,
      beltVarPct: 0.4,
      cuRecPct: 88.5,
      closureGapPct: 0.2,
      smeltRecPct: 97.2,
      cuPrice: 9500,
      auPrice: 85,
      fuelLitres: 43200,
      haulTkm: 468000,
      baselineFuelBps: 9200
    },
    sankeyHoverNode: null,
    sankeyNodes: [],
    sankeyLastReport: null,

    // Compare & Audit
    diffBaseId: '',
    diffCandId: '',
    lastDiffPayload: null,
    tamperedSeq: 0
  };

  /* ==================== DOM ELEMENT CACHE ==================== */

  const el = {
    themeMeta: document.querySelector('meta[name="theme-color"]'),
    sidebar: document.getElementById('app-sidebar'),
    sidebarBackdrop: document.getElementById('sidebar-backdrop'),
    btnSidebarToggle: document.getElementById('btn-sidebar-toggle'),
    btnQuickSearch: document.getElementById('btn-quick-search'),
    pageTitle: document.getElementById('page-title'),

    runSelect: document.getElementById('run-select'),
    btnDeleteRun: document.getElementById('btn-delete-run'),
    roleSelect: document.getElementById('role-select'),
    btnTheme: document.getElementById('btn-theme'),
    themeIconLabel: document.getElementById('theme-icon-label'),
    exportMenu: document.getElementById('export-menu'),
    expHandover: document.getElementById('exp-handover'),
    expOdata: document.getElementById('exp-odata'),
    expWoCsv: document.getElementById('exp-wo-csv'),
    expAlertsCsv: document.getElementById('exp-alerts-csv'),
    expSarif: document.getElementById('exp-sarif'),
    expJson: document.getElementById('exp-json'),
    btnOpenRules: document.getElementById('btn-open-rules'),
    btnRailRules: document.getElementById('btn-rail-rules'),
    btnOpenGuide: document.getElementById('btn-open-guide'),
    btnTopbarGuide: document.getElementById('btn-topbar-guide'),

    tabButtons: Array.from(document.querySelectorAll('.nav-tab[role="tab"]')),
    panels: {
      overview: document.getElementById('panel-overview'),
      fleet: document.getElementById('panel-fleet'),
      live: document.getElementById('panel-live'),
      balance: document.getElementById('panel-balance'),
      audit: document.getElementById('panel-audit')
    },
    badgeOverview: document.getElementById('badge-overview'),
    badgeFleet: document.getElementById('badge-fleet'),
    badgeBalance: document.getElementById('badge-balance'),
    badgeAudit: document.getElementById('badge-audit'),
    liveSandboxPill: document.getElementById('live-sandbox-pill'),
    liveNavDot: document.getElementById('live-nav-dot'),

    // Overview
    telemetryStrip: document.getElementById('telemetry-strip'),
    healthGaugeCanvas: document.getElementById('health-gauge-canvas'),
    verdictPill: document.getElementById('verdict-pill'),
    verdictMeta: document.getElementById('verdict-meta'),
    verdictHeadline: document.getElementById('verdict-headline'),
    verdictSummary: document.getElementById('verdict-summary'),
    verdictImpact: document.getElementById('verdict-impact'),
    severityBarCanvas: document.getElementById('severity-bar-canvas'),
    kpiCardAssets: document.getElementById('kpi-card-assets'),
    kpiCardDecisions: document.getElementById('kpi-card-decisions'),
    kpiCardRecovery: document.getElementById('kpi-card-recovery'),
    kpiCardClosure: document.getElementById('kpi-card-closure'),
    kpiAssetsVal: document.getElementById('kpi-assets-val'),
    kpiAssetsSub: document.getElementById('kpi-assets-sub'),
    kpiDecisionsVal: document.getElementById('kpi-decisions-val'),
    kpiDecisionsSub: document.getElementById('kpi-decisions-sub'),
    kpiRecoveryVal: document.getElementById('kpi-recovery-val'),
    kpiRecoverySub: document.getElementById('kpi-recovery-sub'),
    kpiClosureVal: document.getElementById('kpi-closure-val'),
    kpiClosureSub: document.getElementById('kpi-closure-sub'),
    kpiWalVal: document.getElementById('kpi-wal-val'),
    kpiWalSub: document.getElementById('kpi-wal-sub'),
    ctaWatchLive: document.getElementById('cta-watch-live'),
    ctaHandover: document.getElementById('cta-handover'),
    ctaOpenFleet: document.getElementById('cta-open-fleet'),
    stageChips: Array.from(document.querySelectorAll('.stage-chip[data-zone-chip]')),
    pipelineFlow: document.getElementById('pipeline-flow'),
    tplPipelineArrow: document.getElementById('tpl-pipeline-arrow'),

    decisionSection: document.getElementById('decision-section'),
    triageQueueCount: document.getElementById('triage-queue-count'),
    activePersonaLabel: document.getElementById('active-persona-label'),
    subTabs: Array.from(document.querySelectorAll('.sub-tab[data-view]')),
    filterZone: document.getElementById('filter-zone'),
    filterSearch: document.getElementById('filter-search'),
    roleFocusBar: document.getElementById('role-focus-bar'),
    roleFocusBadge: document.getElementById('role-focus-badge'),
    roleFocusHint: document.getElementById('role-focus-hint'),
    btnRoleSort: document.getElementById('btn-role-sort'),
    btnJumpBalance: document.getElementById('btn-jump-balance'),
    actionCardsGrid: document.getElementById('action-cards-grid'),

    // Fleet Workspace
    dockTabs: Array.from(document.querySelectorAll('.sub-tab[data-dock]')),
    dockPanels: {
      fleet: document.getElementById('dock-panel-fleet'),
      margins: document.getElementById('dock-panel-margins'),
      matrix: document.getElementById('dock-panel-matrix')
    },
    fleetStageFilter: document.getElementById('fleet-stage-filter'),
    fleetStatusFilter: document.getElementById('fleet-status-filter'),
    flowLegendNote: document.getElementById('flow-legend-note'),
    bulletModeTag: document.getElementById('bullet-mode-tag'),
    btnViewMatrix: document.getElementById('dock-tab-matrix'),
    stageGrid: document.getElementById('stage-grid'),
    bulletChartCanvas: document.getElementById('bullet-chart-canvas'),
    unitsMatrixWrap: document.getElementById('units-matrix-wrap'),
    unitsMatrixBody: document.getElementById('units-matrix-body'),

    // Live Lab
    liveStatusPill: document.getElementById('live-status-pill'),
    liveSimScenario: document.getElementById('live-sim-scenario'),
    liveSimSpeed: document.getElementById('live-sim-speed'),
    btnLiveToggle: document.getElementById('btn-live-toggle'),
    liveFaultSelect: document.getElementById('live-fault-select'),
    btnInjectFault: document.getElementById('btn-inject-fault'),
    liveStatTick: document.getElementById('live-stat-tick'),
    liveStatWal: document.getElementById('live-stat-wal'),
    liveStatBuffered: document.getElementById('live-stat-buffered'),
    liveStatAccepted: document.getElementById('live-stat-accepted'),
    liveStatDups: document.getElementById('live-stat-dups'),
    liveStatFixes: document.getElementById('live-stat-fixes'),
    liveStatSap: document.getElementById('live-stat-sap'),
    liveScopeReadout: document.getElementById('live-scope-readout'),
    btnLiveFreeze: document.getElementById('btn-live-freeze'),
    btnOpenLiveRun: document.getElementById('btn-open-live-run'),
    liveOscCanvas: document.getElementById('live-oscilloscope-canvas'),
    replayStatusText: document.getElementById('replay-status-text'),
    replaySpeedSelect: document.getElementById('replay-speed-select'),
    btnReplayToggle: document.getElementById('btn-replay-toggle'),
    scrubberCanvas: document.getElementById('scrubber-canvas'),
    replayStageStrip: document.getElementById('replay-stage-strip'),
    btnClearFeed: document.getElementById('btn-clear-feed'),
    liveEventFeed: document.getElementById('live-event-feed'),
    chaosLteLed: document.getElementById('chaos-lte-led'),
    chaosLteBadge: document.getElementById('chaos-lte-badge'),
    btnChaosLte: document.getElementById('btn-chaos-lte'),
    btnChaosFlush: document.getElementById('btn-chaos-flush'),
    btnChaosBurst: document.getElementById('btn-chaos-burst'),
    chaosWalLed: document.getElementById('chaos-wal-led'),
    chaosWalBadge: document.getElementById('chaos-wal-badge'),
    chaosWalResult: document.getElementById('chaos-wal-result'),
    btnChaosTorn: document.getElementById('btn-chaos-torn'),
    chaosSapLed: document.getElementById('chaos-sap-led'),
    chaosSapBadge: document.getElementById('chaos-sap-badge'),
    btnChaosSap: document.getElementById('btn-chaos-sap'),
    uploadDropzone: document.getElementById('upload-dropzone'),
    uploadFileInput: document.getElementById('upload-file-input'),
    uploadStatusMsg: document.getElementById('upload-status-msg'),
    genScenario: document.getElementById('gen-scenario'),
    genSeed: document.getElementById('gen-seed'),
    genTornWal: document.getElementById('gen-torn-wal'),
    btnGenShift: document.getElementById('btn-gen-shift'),

    // Metal Balance
    sankeyLensTabs: Array.from(document.querySelectorAll('#sankey-lens-tabs .sub-tab[data-lens]')),
    sankeyHoverReadout: document.getElementById('sankey-hover-readout'),
    balanceVerdictPill: document.getElementById('balance-verdict-pill'),
    sankeyCanvas: document.getElementById('sankey-canvas'),
    balanceGaugesCanvas: document.getElementById('balance-gauges-canvas'),
    balanceAlertsList: document.getElementById('balance-alerts-list'),
    balanceYieldBody: document.getElementById('balance-yield-body'),
    whatifImpactVal: document.getElementById('whatif-impact-val'),
    slMoisture: document.getElementById('sl-moisture'),
    slCuGrade: document.getElementById('sl-cu-grade'),
    slAuGrade: document.getElementById('sl-au-grade'),
    slBeltVar: document.getElementById('sl-belt-var'),
    slCuRec: document.getElementById('sl-cu-rec'),
    slClosureSim: document.getElementById('sl-closure-sim'),
    slSmeltRec: document.getElementById('sl-smelt-rec'),
    inpCuPrice: document.getElementById('inp-cu-price'),
    inpAuPrice: document.getElementById('inp-au-price'),
    valMoisture: document.getElementById('val-moisture'),
    valCuGrade: document.getElementById('val-cu-grade'),
    valAuGrade: document.getElementById('val-au-grade'),
    valBeltVar: document.getElementById('val-belt-var'),
    valCuRec: document.getElementById('val-cu-rec'),
    valClosureSim: document.getElementById('val-closure-sim'),
    valSmeltRec: document.getElementById('val-smelt-rec'),
    valPrices: document.getElementById('val-prices'),
    deltaMoisture: document.getElementById('delta-moisture'),
    deltaCuGrade: document.getElementById('delta-cu-grade'),
    deltaAuGrade: document.getElementById('delta-au-grade'),
    deltaBeltVar: document.getElementById('delta-belt-var'),
    deltaCuRec: document.getElementById('delta-cu-rec'),
    deltaClosureSim: document.getElementById('delta-closure-sim'),
    deltaSmeltRec: document.getElementById('delta-smelt-rec'),
    cellBeltVar: document.getElementById('cell-belt-var'),
    cellCuRec: document.getElementById('cell-cu-rec'),
    cellClosureSim: document.getElementById('cell-closure-sim'),
    cellSmeltRec: document.getElementById('cell-smelt-rec'),
    whatifVerdictText: document.getElementById('whatif-verdict-text'),
    btnWhatifReset: document.getElementById('btn-whatif-reset'),
    btnWhatifVerify: document.getElementById('btn-whatif-verify'),
    btnWhatifSave: document.getElementById('btn-whatif-save'),

    // Compare & Audit
    diffBaseSelect: document.getElementById('diff-base-select'),
    diffCandSelect: document.getElementById('diff-cand-select'),
    btnDiffSwap: document.getElementById('btn-diff-swap'),
    ciGatePill: document.getElementById('ci-gate-pill'),
    diffVerdictBanner: document.getElementById('diff-verdict-banner'),
    diffKpiStrip: document.getElementById('diff-kpi-strip'),
    diffChartCanvas: document.getElementById('diff-chart-canvas'),
    diffNewList: document.getElementById('diff-new-list'),
    diffResolvedList: document.getElementById('diff-resolved-list'),
    auditChainPill: document.getElementById('audit-chain-pill'),
    btnAuditVerify: document.getElementById('btn-audit-verify'),
    btnAuditTamper: document.getElementById('btn-audit-tamper'),
    tamperResultBanner: document.getElementById('tamper-result-banner'),
    auditChainVisual: document.getElementById('audit-chain-visual'),
    auditTableBody: document.getElementById('audit-table-body'),
    auditExpOdata: document.getElementById('audit-exp-odata'),
    auditExpCsv: document.getElementById('audit-exp-csv'),
    auditExpHandover: document.getElementById('audit-exp-handover'),
    btnAuditOpenRules: document.getElementById('btn-audit-open-rules'),
    inlineRulesDetails: document.getElementById('inline-rules-details'),
    inlineRulesSearch: document.getElementById('inline-rules-search'),
    inlineRulesList: document.getElementById('inline-rules-list'),

    // Inspector Sheet
    inspectorBackdrop: document.getElementById('inspector-backdrop'),
    inspectorSheet: document.getElementById('inspector-sheet'),
    inspectorDragHandle: document.getElementById('inspector-drag-handle'),
    inspectorTitle: document.getElementById('inspector-title'),
    inspectorStatus: document.getElementById('inspector-status'),
    inspectorMeta: document.getElementById('inspector-meta'),
    btnCloseInspector: document.getElementById('btn-close-inspector'),
    inspectorPeakBanner: document.getElementById('inspector-peak-banner'),
    inspectorSopBox: document.getElementById('inspector-sop-box'),
    inspectorSopRule: document.getElementById('inspector-sop-rule'),
    inspectorSopText: document.getElementById('inspector-sop-text'),
    inspKpiPeak: document.getElementById('insp-kpi-peak'),
    inspKpiLatest: document.getElementById('insp-kpi-latest'),
    inspKpiLimit: document.getElementById('insp-kpi-limit'),
    inspKpiHealth: document.getElementById('insp-kpi-health'),
    inspectorHoverReadout: document.getElementById('inspector-hover-readout'),
    inspectorScorePill: document.getElementById('inspector-score-pill'),
    inspectorMetricTabs: document.getElementById('inspector-metric-tabs'),
    inspectorChartCanvas: document.getElementById('inspector-chart-canvas'),
    inspectorSectionTabs: Array.from(document.querySelectorAll('#inspector-section-tabs .sub-tab[data-insp-tab]')),
    inspTabWo: document.getElementById('insp-tab-wo'),
    inspTabAlerts: document.getElementById('insp-tab-alerts'),
    inspectorAlertsList: document.getElementById('inspector-alerts-list'),
    inspectorPersonaChip: document.getElementById('inspector-persona-chip'),
    inspectorWoList: document.getElementById('inspector-wo-list'),

    // Rules & Quick Start Modals + Toasts
    rulesModalBackdrop: document.getElementById('rules-modal-backdrop'),
    rulesModal: document.getElementById('rules-modal'),
    btnCloseRules: document.getElementById('btn-close-rules'),
    modalRulesSearch: document.getElementById('modal-rules-search'),
    modalRulesList: document.getElementById('modal-rules-list'),
    guideModalBackdrop: document.getElementById('guide-modal-backdrop'),
    guideModal: document.getElementById('guide-modal'),
    btnCloseGuide: document.getElementById('btn-close-guide'),
    toastStack: document.getElementById('toast-stack')
  };

  /* ==================== UTILITY & DOM BUILDERS ==================== */

  function clearEl(node) {
    if (!node) return;
    while (node.firstChild) {
      node.removeChild(node.firstChild);
    }
  }

  function h(tag, attrs, children) {
    const node = document.createElement(tag);
    if (attrs) {
      for (const [k, v] of Object.entries(attrs)) {
        if (v === undefined || v === null || v === false) continue;
        if (k === 'className') node.className = v;
        else if (k === 'text') node.textContent = String(v);
        else if (k === 'dataset') {
          for (const [dk, dv] of Object.entries(v)) {
            if (dv !== undefined && dv !== null) node.dataset[dk] = String(dv);
          }
        } else if (k.startsWith('on') && typeof v === 'function') {
          node.addEventListener(k.slice(2).toLowerCase(), v);
        } else if (v === true) {
          node.setAttribute(k, '');
        } else {
          node.setAttribute(k, String(v));
        }
      }
    }
    if (children !== undefined && children !== null) {
      const list = Array.isArray(children) ? children : [children];
      for (const child of list) {
        if (child === undefined || child === null || child === false) continue;
        if (typeof child === 'string' || typeof child === 'number') {
          node.appendChild(document.createTextNode(String(child)));
        } else {
          node.appendChild(child);
        }
      }
    }
    return node;
  }

  function toast(message, tone, dedupeKey) {
    const msg = String(message || '').trim();
    if (!msg) return;
    const key = dedupeKey || msg;
    const prev = state.activeToasts.get(key);
    if (prev) {
      clearTimeout(prev.timer);
      if (prev.node.parentNode) prev.node.parentNode.removeChild(prev.node);
      state.activeToasts.delete(key);
    }
    const item = h('div', {
      className: 'toast',
      dataset: { tone: tone || 'info' },
      text: msg
    });
    el.toastStack.appendChild(item);
    const timer = window.setTimeout(() => {
      if (item.parentNode) item.parentNode.removeChild(item);
      if (state.activeToasts.get(key) && state.activeToasts.get(key).node === item) {
        state.activeToasts.delete(key);
      }
    }, 3200);
    state.activeToasts.set(key, { node: item, timer });
  }

  function readCssVar(name, fallback) {
    const val = getComputedStyle(document.documentElement).getPropertyValue(name).trim();
    return val || fallback;
  }

  function snap(v) {
    return Math.floor(v) + 0.5;
  }

  function sansFont(weight, sizePx) {
    return weight + ' ' + sizePx + 'px -apple-system, BlinkMacSystemFont, "Segoe UI Variable", "Segoe UI", system-ui, sans-serif';
  }

  function palette() {
    const isDark = document.documentElement.dataset.theme === 'dark';
    const isLight = !isDark;
    return {
      isDark,
      isLight,
      ground: readCssVar('--bg-ground', isLight ? '#F6F7F9' : '#0F1012'),
      surface: readCssVar('--surface', isLight ? '#FFFFFF' : '#15171A'),
      surface2: readCssVar('--surface-2', isLight ? '#F4F6F9' : '#1B1E23'),
      recess: readCssVar('--surface-recess', isLight ? '#EFF1F4' : '#121417'),
      hairline: readCssVar('--hairline', isLight ? 'rgba(17,19,23,0.08)' : 'rgba(255,255,255,0.075)'),
      hairlineStrong: readCssVar('--hairline-strong', isLight ? 'rgba(17,19,23,0.14)' : 'rgba(255,255,255,0.14)'),
      ink: readCssVar('--ink', isLight ? '#111317' : '#F2F3F5'),
      ink2: readCssVar('--ink-2', isLight ? '#474D57' : '#B4B9C2'),
      muted: readCssVar('--ink-muted', isLight ? '#5F6672' : '#8C929D'),
      copper: readCssVar('--copper', isLight ? '#A84A20' : '#E08A56'),
      copperTint: readCssVar('--copper-tint', isLight ? 'rgba(168,74,32,0.09)' : 'rgba(224,138,86,0.13)'),
      gold: readCssVar('--gold', isLight ? '#966812' : '#DFB763'),
      goldTint: readCssVar('--gold-tint', isLight ? 'rgba(150,104,18,0.10)' : 'rgba(223,183,99,0.13)'),
      steel: readCssVar('--steel', isLight ? '#2B5C7A' : '#7EAAC8'),
      steelTint: readCssVar('--steel-tint', isLight ? 'rgba(43,92,122,0.10)' : 'rgba(126,170,200,0.13)'),
      crit: readCssVar('--crit', isLight ? '#B92B27' : '#F07171'),
      critSolid: readCssVar('--crit-solid', isLight ? '#C93632' : '#DF5656'),
      critTint: readCssVar('--crit-tint', isLight ? 'rgba(185,43,39,0.085)' : 'rgba(240,113,113,0.13)'),
      critSoftWash: isLight ? 'rgba(185, 43, 39, 0.055)' : 'rgba(240, 113, 113, 0.065)',
      warn: readCssVar('--warn', isLight ? '#9A5B06' : '#E5AD4E'),
      warnSolid: readCssVar('--warn-solid', isLight ? '#C47A12' : '#D89B36'),
      warnTint: readCssVar('--warn-tint', isLight ? 'rgba(154,91,6,0.095)' : 'rgba(229,173,78,0.13)'),
      ok: readCssVar('--ok', isLight ? '#166B4B' : '#4FB58C'),
      okSolid: readCssVar('--ok-solid', isLight ? '#1E825C' : '#3D9E77'),
      okTint: readCssVar('--ok-tint', isLight ? 'rgba(22,107,75,0.09)' : 'rgba(79,181,140,0.13)'),
      track: isLight ? 'rgba(17, 19, 23, 0.075)' : 'rgba(255, 255, 255, 0.08)',
      gridLine: isLight ? 'rgba(17, 19, 23, 0.06)' : 'rgba(255, 255, 255, 0.06)'
    };
  }

  function cleanProseUnits(text) {
    return String(text || '')
      .replace(/->/g, '\u2192')
      .replace(/>=/g, '\u2265')
      .replace(/<=/g, '\u2264')
      .replace(/(\d)\s+C\b/g, '$1\u00B0C')
      .replace(/(\d)\s+\u00B0C/g, '$1\u00B0C')
      .replace(/mm\/s\/sample/g, 'mm/s/tick');
  }

  function formatLiveHeadline(text) {
    const cleaned = cleanProseUnits(text);
    return cleaned.replace(/^\[(CRITICAL|HIGH|MEDIUM|LOW|INFO)\]\s*/i, (_m, sev) => {
      return titleCaseStatus(sev) + ' \u00B7 ';
    });
  }

  function fmtPct(bps, digits) {
    const d = digits === undefined ? 2 : digits;
    return (Number(bps || 0) / 100).toFixed(d) + '%';
  }

  function fmtBytes(n) {
    const v = Number(n || 0);
    if (v >= 1048576) return (v / 1048576).toFixed(1) + ' MB';
    if (v >= 1024) return (v / 1024).toFixed(1) + ' KB';
    return v + ' B';
  }

  function fmtUSDCompact(n) {
    const v = Math.round(Number(n || 0));
    if (v >= 1000000) return '$' + (v / 1000000).toFixed(2) + 'M';
    if (v >= 10000) return '$' + Math.round(v / 1000) + 'k';
    return '$' + v.toLocaleString('en-US');
  }

  function fmtUSD(n) {
    return '$' + Math.round(Number(n || 0)).toLocaleString('en-US');
  }

  function fmtShortDate(iso) {
    if (!iso) return '';
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return '';
    return d.toLocaleDateString('en-US', { month: 'short', day: 'numeric', timeZone: 'UTC' });
  }

  function fmtTimeUTC(iso) {
    if (!iso) return '--';
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return '--';
    return d.toISOString().slice(11, 19);
  }

  function scenarioLabel(sc) {
    return SCENARIO_LABELS[sc] || String(sc || 'Shift').replace(/_/g, ' ');
  }

  function zoneLabel(z) {
    const found = STAGES.find((s) => s.zone === z);
    return found ? found.label : String(z || 'Site');
  }

  function severityTone(sev) {
    const s = String(sev || '').toUpperCase();
    if (s === 'CRITICAL') return 'crit';
    if (s === 'HIGH' || s === 'MEDIUM' || s === 'WARNING' || s === 'STALE') return 'warn';
    if (s === 'LOW' || s === 'INFO') return 'info';
    return 'ok';
  }

  function severityRank(sev) {
    switch (String(sev || '').toUpperCase()) {
      case 'CRITICAL': return 4;
      case 'HIGH': return 3;
      case 'MEDIUM': return 2;
      case 'LOW': return 1;
      default: return 0;
    }
  }

  function woStatusTone(st) {
    if (st === 'DISPATCHED' || st === 'CLOSED') return 'ok';
    if (st === 'FAILED_DLQ') return 'crit';
    if (st === 'DELIVERING' || st === 'APPROVED') return 'info';
    if (st === 'REJECTED') return 'muted';
    return 'warn';
  }

  function woStatusCompact(wo) {
    switch (wo.status) {
      case 'DRAFT': return 'Draft';
      case 'APPROVED': return 'Approved';
      case 'DELIVERING': return 'Delivering';
      case 'DISPATCHED': return wo.external_erp_order_id || 'Dispatched';
      case 'CLOSED': return 'Closed';
      case 'REJECTED': return 'Rejected';
      case 'FAILED_DLQ': return 'DLQ';
      default: return wo.status;
    }
  }

  function titleCaseStatus(s) {
    const up = String(s || '').toUpperCase();
    if (up === 'CRITICAL') return 'Critical';
    if (up === 'HIGH') return 'High';
    if (up === 'MEDIUM') return 'Medium';
    if (up === 'LOW') return 'Low';
    if (up === 'WARNING') return 'Warning';
    if (up === 'STALE') return 'Stale';
    if (up === 'HEALTHY') return 'Healthy';
    if (up === 'ATTENTION') return 'Attention';
    if (up === 'SAFE' || up === 'NORMAL') return 'Nominal';
    return String(s || '');
  }

  function currentPersona() {
    return PERSONAS[state.personaKey] || PERSONAS.k3_supervisor;
  }

  async function apiFetch(url, opts) {
    const resp = await fetch(url, opts);
    const ct = resp.headers.get('Content-Type') || '';
    const payload = ct.includes('application/json') ? await resp.json() : await resp.text();
    if (!resp.ok) {
      const msg = (payload && typeof payload === 'object' && payload.error)
        ? payload.error
        : (typeof payload === 'string' && payload.trim() ? payload.trim() : ('HTTP ' + resp.status));
      const err = new Error(msg);
      err.status = resp.status;
      throw err;
    }
    return payload;
  }

  function setupHiDPICanvas(canvas) {
    const rect = canvas.getBoundingClientRect();
    const width = Math.max(10, Math.round(rect.width));
    const height = Math.max(10, Math.round(rect.height));
    const dpr = Math.min(window.devicePixelRatio || 1, 2);
    const targetW = Math.round(width * dpr);
    const targetH = Math.round(height * dpr);
    if (canvas.width !== targetW || canvas.height !== targetH) {
      canvas.width = targetW;
      canvas.height = targetH;
    }
    const ctx = canvas.getContext('2d');
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    return { ctx, width, height, dpr };
  }

  function roundRectPath(ctx, x, y, w, hVal, r) {
    const rad = Math.min(r, w / 2, hVal / 2);
    ctx.beginPath();
    ctx.moveTo(x + rad, y);
    ctx.arcTo(x + w, y, x + w, y + hVal, rad);
    ctx.arcTo(x + w, y + hVal, x, y + hVal, rad);
    ctx.arcTo(x, y + hVal, x, y, rad);
    ctx.arcTo(x, y, x + w, y, rad);
    ctx.closePath();
  }

  function computeNiceTicks(rawMin, rawMax, targetCount) {
    const span = Math.max(0.01, rawMax - rawMin);
    const roughStep = span / Math.max(2, targetCount || 4);
    const mag = Math.pow(10, Math.floor(Math.log10(roughStep)));
    const norm = roughStep / mag;
    let niceNorm = 1;
    if (norm <= 1.2) niceNorm = 1;
    else if (norm <= 2.2) niceNorm = 2;
    else if (norm <= 5.2) niceNorm = 5;
    else niceNorm = 10;
    const step = niceNorm * mag;
    const minVal = Math.floor(rawMin / step) * step;
    const maxVal = Math.ceil(rawMax / step) * step;
    const ticks = [];
    for (let v = minVal; v <= maxVal + step * 0.001; v += step) {
      ticks.push(Number(v.toFixed(6)));
      if (ticks.length > 10) break;
    }
    return { minVal, maxVal, step, ticks };
  }

  /* ==================== THEME (DEFAULT: ARCHITECTURAL PORCELAIN LIGHT) ==================== */

  function initTheme() {
    let saved = 'light';
    try {
      const stored = localStorage.getItem('bijih-theme');
      if (stored === 'dark' || stored === 'light') {
        saved = stored;
      }
    } catch (_e) {
      saved = 'light';
    }
    applyTheme(saved);
  }

  function applyTheme(mode) {
    const isDark = mode === 'dark';
    if (isDark) {
      document.documentElement.dataset.theme = 'dark';
      if (el.themeIconLabel) el.themeIconLabel.textContent = 'Light Mode';
      if (el.themeMeta) el.themeMeta.setAttribute('content', '#0F1012');
    } else {
      delete document.documentElement.dataset.theme;
      if (el.themeIconLabel) el.themeIconLabel.textContent = 'Dark Mode';
      if (el.themeMeta) el.themeMeta.setAttribute('content', '#F6F7F9');
    }
    try {
      localStorage.setItem('bijih-theme', isDark ? 'dark' : 'light');
    } catch (_e) {
      // ignore storage errors
    }
    redrawVisibleCanvases();
  }

  function setSidebarOpen(open) {
    state.sidebarOpen = Boolean(open);
    if (el.sidebar) el.sidebar.classList.toggle('is-open', state.sidebarOpen);
    if (el.sidebarBackdrop) el.sidebarBackdrop.classList.toggle('hidden', !state.sidebarOpen);
    if (el.btnSidebarToggle) {
      el.btnSidebarToggle.setAttribute('aria-expanded', state.sidebarOpen ? 'true' : 'false');
    }
  }

  function readHashParams() {
    const raw = (window.location.hash || '').replace(/^#/, '');
    const out = {};
    if (!raw) return out;
    for (const part of raw.split('&')) {
      const idx = part.indexOf('=');
      if (idx > 0) {
        out[decodeURIComponent(part.slice(0, idx))] = decodeURIComponent(part.slice(idx + 1));
      }
    }
    return out;
  }

  function writeHashParams() {
    const next = '#tab=' + encodeURIComponent(state.tab) +
      (state.currentRunId ? '&run=' + encodeURIComponent(state.currentRunId) : '');
    if (window.location.hash !== next) {
      history.replaceState(null, '', next);
    }
  }

  function switchTab(nextTab, skipHash) {
    if (!el.panels[nextTab]) nextTab = 'overview';
    state.tab = nextTab;
    setSidebarOpen(false);
    if (el.pageTitle) {
      el.pageTitle.textContent = PAGE_TITLES[nextTab] || 'Overview';
    }
    for (const btn of el.tabButtons) {
      const active = btn.dataset.tab === nextTab;
      btn.classList.toggle('is-active', active);
      btn.setAttribute('aria-selected', active ? 'true' : 'false');
    }
    for (const [key, panel] of Object.entries(el.panels)) {
      if (panel) panel.classList.toggle('hidden', key !== nextTab);
    }
    if (!skipHash) writeHashParams();
    if (nextTab === 'audit') {
      runDiffComparison();
    }
    window.requestAnimationFrame(() => redrawVisibleCanvases());
  }

  /* ==================== DATA LOADING ==================== */

  async function refreshRunsList(preferredRunId) {
    const runs = await apiFetch('/api/runs');
    state.runs = Array.isArray(runs) ? runs : [];
    renderRunSelectors();
    if (preferredRunId && state.runs.some((r) => r.run_id === preferredRunId)) {
      state.currentRunId = preferredRunId;
    } else if (!state.currentRunId || !state.runs.some((r) => r.run_id === state.currentRunId)) {
      const fault = state.runs.find((r) => r.scenario === 'fault_shift');
      state.currentRunId = fault ? fault.run_id : (state.runs[0] ? state.runs[0].run_id : '');
    }
    if (state.currentRunId) {
      el.runSelect.value = state.currentRunId;
      await loadRun(state.currentRunId);
    }
    updateDeleteButtonVisibility();
  }

  function formatRunOptionLabel(r) {
    const base = scenarioLabel(r.scenario);
    if (String(r.run_id || '').startsWith('seed-')) {
      return base + ' (' + r.health_score + '/100)';
    }
    return base + ' (' + r.health_score + '/100' + (r.created_at ? ', ' + fmtShortDate(r.created_at) : '') + ')';
  }

  function renderRunSelectors() {
    const selects = [el.runSelect, el.diffBaseSelect, el.diffCandSelect];
    for (const sel of selects) {
      const prev = sel.value;
      clearEl(sel);
      for (const r of state.runs) {
        sel.appendChild(h('option', { value: r.run_id, text: formatRunOptionLabel(r) }));
      }
      if (prev && state.runs.some((r) => r.run_id === prev)) {
        sel.value = prev;
      }
    }
    if (state.runs.length >= 2) {
      const nominal = state.runs.find((r) => r.scenario === 'nominal');
      if (!state.diffBaseId || !state.runs.some((r) => r.run_id === state.diffBaseId)) {
        state.diffBaseId = nominal ? nominal.run_id : state.runs[1].run_id;
      }
      if (!state.diffCandId || !state.runs.some((r) => r.run_id === state.diffCandId) || state.diffCandId === state.diffBaseId) {
        const other = state.runs.find((r) => r.run_id !== state.diffBaseId);
        state.diffCandId = other ? other.run_id : state.runs[0].run_id;
      }
      el.diffBaseSelect.value = state.diffBaseId;
      el.diffCandSelect.value = state.diffCandId;
    } else if (state.runs.length === 1) {
      state.diffBaseId = state.runs[0].run_id;
      state.diffCandId = state.runs[0].run_id;
    }
  }

  function updateDeleteButtonVisibility() {
    const isSeed = state.currentRunId.startsWith('seed-');
    const canDelete = Boolean(state.currentRunId) && !isSeed && state.runs.length > 1;
    el.btnDeleteRun.classList.toggle('hidden', !canDelete);
  }

  async function syncRunsSelectorOnly() {
    const seq = ++state.syncRunsSeq;
    const runs = await apiFetch('/api/runs');
    if (seq !== state.syncRunsSeq) return;
    state.runs = Array.isArray(runs) ? runs : [];
    renderRunSelectors();
    if (state.currentRunId && state.runs.some((r) => r.run_id === state.currentRunId)) {
      el.runSelect.value = state.currentRunId;
    }
    updateDeleteButtonVisibility();
  }

  function scheduleSyncRunsSelector() {
    if (state.syncRunsTimer) return;
    state.syncRunsTimer = window.setTimeout(() => {
      state.syncRunsTimer = 0;
      syncRunsSelectorOnly().catch(() => {});
    }, 600);
  }

  function scheduleSoftRefreshLiveRun() {
    if (state.currentRunId !== 'live-gateway') return;
    if (state.softRefreshTimer) return;
    state.softRefreshTimer = window.setTimeout(() => {
      state.softRefreshTimer = 0;
      softRefreshLiveRun().catch(() => {});
    }, 300);
  }

  async function softRefreshLiveRun() {
    if (state.currentRunId !== 'live-gateway') return;
    const seq = ++state.softRefreshSeq;
    const loadSeq = state.loadRunSeq;
    const run = await apiFetch('/api/runs/live-gateway');
    if (seq !== state.softRefreshSeq || loadSeq !== state.loadRunSeq || state.currentRunId !== 'live-gateway') {
      return;
    }
    state.currentRun = run;
    const active = document.activeElement;
    const decisionFocused = Boolean(
      active && el.decisionSection && el.decisionSection.contains(active) &&
      (active.tagName === 'INPUT' || active.tagName === 'TEXTAREA' || active.tagName === 'SELECT')
    );
    renderOverview(run, { skipDecisionQueue: decisionFocused });
    updateNavBadges(run);
    if (state.inspectorOpen && state.inspectorAssetId) {
      const inspectorFocused = Boolean(
        active && el.inspectorSheet && el.inspectorSheet.contains(active) &&
        (active.tagName === 'INPUT' || active.tagName === 'TEXTAREA')
      );
      if (!inspectorFocused) {
        renderInspectorContent(state.inspectorAssetId);
      } else {
        drawInspectorChart();
      }
    }
  }

  async function loadRun(runId) {
    if (!runId) return;
    stopShiftReplay();
    const seq = ++state.loadRunSeq;
    const run = await apiFetch('/api/runs/' + encodeURIComponent(runId));
    if (seq !== state.loadRunSeq) return;
    state.currentRunId = run.run_id;
    state.currentRun = run;
    state.expandedNoteWO = null;
    state.inspectorExpandedNotes.clear();
    state.tamperedSeq = 0;
    el.tamperResultBanner.classList.add('hidden');
    el.runSelect.value = run.run_id;
    updateDeleteButtonVisibility();
    updateExportLinks(run.run_id);

    if (state.runs.length >= 2) {
      state.diffCandId = run.run_id;
      const seedNom = state.runs.find((r) => r.run_id === 'seed-nominal' && r.run_id !== run.run_id);
      const anyNom = state.runs.find((r) => r.scenario === 'nominal' && r.run_id !== run.run_id);
      const otherRun = state.runs.find((r) => r.run_id !== run.run_id);
      const chosenBase = seedNom || anyNom || otherRun;
      if (chosenBase) {
        state.diffBaseId = chosenBase.run_id;
      }
      el.diffBaseSelect.value = state.diffBaseId;
      el.diffCandSelect.value = state.diffCandId;
    } else if (state.runs.length === 1) {
      state.diffBaseId = run.run_id;
      state.diffCandId = run.run_id;
      el.diffBaseSelect.value = state.diffBaseId;
      el.diffCandSelect.value = state.diffCandId;
    }

    syncWhatIfFromRun(run);
    prepareReplayTicksFromRun(run);
    renderOverview(run);
    renderBalanceFromWhatIf(
      run.reconciliation || undefined,
      run.reconciliation && run.verdict ? run.verdict.estimated_impact_usd : undefined,
      run.reconciliation ? 'Exact shift mass balance loaded (Go int64)' : 'No shift assay batch loaded — interactive sandbox'
    );
    renderAuditSection(run);
    updateNavBadges(run);
    if (state.inspectorOpen && state.inspectorAssetId) {
      renderInspectorContent(state.inspectorAssetId);
    }
    if (state.tab === 'audit') {
      runDiffComparison();
    }
    writeHashParams();
    window.requestAnimationFrame(() => redrawVisibleCanvases());
  }

  function updateExportLinks(runId) {
    const enc = encodeURIComponent(runId);
    const handoverUrl = '/api/runs/' + enc + '/export?format=handover';
    const odataUrl = '/api/runs/' + enc + '/workorders/export?format=odata';
    const woCsvUrl = '/api/runs/' + enc + '/workorders/export?format=csv';
    el.expHandover.href = handoverUrl;
    el.ctaHandover.href = handoverUrl;
    el.auditExpHandover.href = handoverUrl;
    el.expOdata.href = odataUrl;
    el.auditExpOdata.href = odataUrl;
    el.expWoCsv.href = woCsvUrl;
    el.auditExpCsv.href = woCsvUrl;
    el.expAlertsCsv.href = '/api/runs/' + enc + '/export?format=csv';
    el.expSarif.href = '/api/runs/' + enc + '/export?format=sarif';
    el.expJson.href = '/api/runs/' + enc + '/export?format=json';
  }

  function updateNavBadges(run) {
    const alerts = Array.isArray(run.alerts) ? run.alerts : [];
    const critCount = alerts.filter((a) => a.severity === 'CRITICAL').length;
    const pendingWO = (run.work_orders || []).filter((w) => w.status === 'DRAFT' || w.status === 'APPROVED' || w.status === 'FAILED_DLQ').length;
    const badgeNum = critCount > 0 ? critCount : pendingWO;
    el.badgeOverview.textContent = String(badgeNum);
    el.badgeOverview.dataset.tone = critCount > 0 ? 'crit' : 'warn';
    el.badgeOverview.classList.toggle('hidden', badgeNum === 0);

    const assets = Array.isArray(run.assets) ? run.assets : [];
    const flaggedAssets = assets.filter((a) => a.status && a.status !== 'HEALTHY');
    const anyCritAsset = flaggedAssets.some((a) => a.status === 'CRITICAL');
    if (el.badgeFleet) {
      el.badgeFleet.textContent = String(flaggedAssets.length);
      el.badgeFleet.dataset.tone = anyCritAsset ? 'crit' : 'warn';
      el.badgeFleet.classList.toggle('hidden', flaggedAssets.length === 0);
    }

    const imbalanced = run.reconciliation && !run.reconciliation.balanced;
    el.badgeBalance.classList.toggle('hidden', !imbalanced);
    el.badgeBalance.dataset.tone = 'warn';

    const auditCount = (run.audit_log || []).length;
    el.badgeAudit.textContent = String(auditCount);
    el.badgeAudit.dataset.tone = run.audit_chain_valid ? 'muted' : 'crit';
    el.badgeAudit.classList.toggle('hidden', auditCount === 0);
  }

  /* ==================== WORKSPACE 1: OVERVIEW & VALUE CHAIN ==================== */

  function buildCompactVerdictHeadline(run, level) {
    const alerts = Array.isArray(run.alerts) ? run.alerts : [];
    let critCount = 0;
    let highCount = 0;
    let medCount = 0;
    for (const a of alerts) {
      const s = String(a.severity || '').toUpperCase();
      if (s === 'CRITICAL') critCount++;
      else if (s === 'HIGH') highCount++;
      else if (s === 'MEDIUM') medCount++;
    }
    const reconImbalanced = Boolean(run.reconciliation && !run.reconciliation.balanced);
    const assetCount = Array.isArray(run.assets) ? run.assets.length : 0;

    if (level === 'CRITICAL') {
      if (critCount > 0 && reconImbalanced) {
        return critCount + (critCount === 1 ? ' critical alert and metal balance gap' : ' critical alerts and metal balance gap');
      }
      if (critCount > 0) {
        return critCount + (critCount === 1 ? ' critical emergency requires action' : ' critical emergencies require action');
      }
      if (reconImbalanced) {
        return 'Metallurgical mass balance out of tolerance';
      }
      return 'Site health critical (' + run.health_score + '/100)';
    }
    if (level === 'ATTENTION') {
      if (highCount > 0 && medCount > 0) {
        return highCount + ' high and ' + medCount + ' medium alerts under watch';
      }
      if (highCount > 0) {
        return highCount + ' high-priority ' + (highCount === 1 ? 'alert needs review' : 'alerts need review');
      }
      if (medCount > 0) {
        return medCount + ' medium-priority ' + (medCount === 1 ? 'alert to monitor' : 'alerts to monitor');
      }
      if (reconImbalanced) {
        return 'Metal balance review recommended';
      }
      return 'Attention required (' + run.health_score + '/100)';
    }
    return assetCount > 0 ? ('All ' + assetCount + ' monitored units operating nominally') : 'All systems operating nominally';
  }

  function buildVerdictSubline(run, _verdict, level) {
    const rec = run.reconciliation;
    const assets = Array.isArray(run.assets) ? run.assets : [];
    const healthyCount = assets.filter((a) => a.status === 'HEALTHY').length;
    if (level === 'SAFE') {
      if (rec && rec.feed_cu_mg > 0) {
        return 'Zero breaches across ' + healthyCount + ' units, with ' + fmtPct(rec.cu_recovery_bps, 1) + ' copper recovery and ' + fmtPct(rec.closure_error_bps, 2) + ' closure variance.';
      }
      return 'Zero safety, maintenance, or telemetry integrity anomalies in this shift.';
    }
    const pendingWO = (run.work_orders || []).filter((w) => w.status === 'DRAFT' || w.status === 'APPROVED' || w.status === 'FAILED_DLQ').length;
    const clauses = [];
    if (pendingWO > 0) {
      clauses.push(pendingWO + ' SAP PM work order' + (pendingWO === 1 ? ' awaits' : 's await') + ' operator decision');
    }
    if (rec && !rec.balanced) {
      if (rec.closure_error_bps > 250) {
        clauses.push('copper closure gap at ' + fmtPct(rec.closure_error_bps, 2) + ' exceeds 2.50% limit');
      } else if (rec.smelter_recovery_bps > 0 && rec.smelter_recovery_bps < 9550) {
        clauses.push('smelter cathode yield at ' + fmtPct(rec.smelter_recovery_bps, 1) + ' is below 95.5%');
      } else if (rec.au_closure_error_bps > 300) {
        clauses.push('gold closure gap at ' + fmtPct(rec.au_closure_error_bps, 2) + ' exceeds 3.00%');
      } else if (rec.solids_closure_error_bps > 200) {
        clauses.push('dry solids closure at ' + fmtPct(rec.solids_closure_error_bps, 2) + ' exceeds 2.00%');
      } else if (rec.haulage_variance_bps > 350) {
        clauses.push('belt scale variance at ' + fmtPct(rec.haulage_variance_bps, 2) + ' exceeds 3.50%');
      }
    }
    if (clauses.length > 0) {
      const joined = clauses.join('; ');
      return joined.charAt(0).toUpperCase() + joined.slice(1) + '.';
    }
    return 'Select any unit below to inspect its 30-tick forensic telemetry curve.';
  }

  function renderOverview(run, opts) {
    const o = opts || {};
    const alerts = Array.isArray(run.alerts) ? run.alerts : [];
    const verdict = run.verdict || {
      level: run.health_score >= 85 ? 'SAFE' : (run.health_score >= 50 ? 'ATTENTION' : 'CRITICAL'),
      headline: run.health_score >= 85 ? 'All monitored units within safe limits.' : 'Operational anomalies require review.'
    };
    const level = verdict.level || 'SAFE';
    const levelTone = level === 'CRITICAL' ? 'crit' : (level === 'ATTENTION' ? 'warn' : 'ok');

    el.telemetryStrip.dataset.level = level;
    el.verdictPill.textContent = level === 'CRITICAL' ? 'Critical' : (level === 'ATTENTION' ? 'Attention' : 'Nominal');
    el.verdictPill.dataset.tone = levelTone;
    el.verdictMeta.textContent = scenarioLabel(run.scenario) + ' — ' + alerts.length + ' ' + (alerts.length === 1 ? 'alert' : 'alerts');
    el.verdictHeadline.textContent = buildCompactVerdictHeadline(run, level);
    el.verdictHeadline.title = verdict.headline || '';
    if (el.verdictSummary) {
      el.verdictSummary.textContent = buildVerdictSubline(run, verdict, level);
    }

    if (verdict.estimated_impact_usd && verdict.estimated_impact_usd > 0) {
      el.verdictImpact.textContent = fmtUSDCompact(verdict.estimated_impact_usd) + ' / shift';
      el.verdictImpact.title = verdict.valuation_note || 'Illustrative estimate using reference metal prices.';
      el.verdictImpact.classList.remove('hidden');
    } else {
      el.verdictImpact.classList.add('hidden');
    }

    // 4 Plain-Language Operator Hero KPI Cards
    const assets = Array.isArray(run.assets) ? run.assets : [];
    if (el.btnViewMatrix) {
      el.btnViewMatrix.textContent = 'All ' + assets.length + ' Units';
    }
    const healthyCount = assets.filter((a) => a.status === 'HEALTHY').length;
    const critAssetCount = assets.filter((a) => a.status === 'CRITICAL').length;
    const warnAssetCount = assets.filter((a) => a.status === 'WARNING' || a.status === 'STALE').length;

    if (critAssetCount > 0) {
      el.kpiAssetsVal.textContent = critAssetCount + ' Critical';
      el.kpiAssetsVal.dataset.tone = 'crit';
      el.kpiAssetsSub.textContent = (warnAssetCount > 0 ? (warnAssetCount + ' watch, ') : '') +
        healthyCount + ' healthy of ' + assets.length + ' units';
    } else if (warnAssetCount > 0) {
      el.kpiAssetsVal.textContent = warnAssetCount + ' Watch';
      el.kpiAssetsVal.dataset.tone = 'neutral';
      el.kpiAssetsSub.textContent = healthyCount + ' healthy of ' + assets.length + ' units';
    } else {
      el.kpiAssetsVal.textContent = 'All Clear';
      el.kpiAssetsVal.dataset.tone = 'neutral';
      el.kpiAssetsSub.textContent = assets.length > 0
        ? ('All ' + assets.length + ' monitored units healthy')
        : 'No monitored units';
    }

    const pendingOrders = (run.work_orders || []).filter((w) =>
      w.status === 'DRAFT' || w.status === 'APPROVED' || w.status === 'FAILED_DLQ'
    );
    if (el.kpiDecisionsVal && el.kpiDecisionsSub) {
      el.kpiDecisionsVal.dataset.tone = 'neutral';
      if (pendingOrders.length === 0) {
        el.kpiDecisionsVal.textContent = 'All Cleared';
        el.kpiDecisionsSub.textContent = 'Zero open SAP PM work orders';
      } else {
        el.kpiDecisionsVal.textContent = pendingOrders.length + (pendingOrders.length === 1 ? ' Work Order' : ' Work Orders');
        const p1Count = pendingOrders.filter((w) => w.priority === 1).length;
        const p2Count = pendingOrders.filter((w) => w.priority === 2).length;
        const otherCount = pendingOrders.length - p1Count - p2Count;
        const decParts = [];
        if (p1Count > 0) decParts.push(p1Count + ' P1 safety');
        if (p2Count > 0) decParts.push(p2Count + ' P2 maintenance');
        if (otherCount > 0) decParts.push(otherCount + ' routine');
        el.kpiDecisionsSub.textContent = decParts.length > 0 ? decParts.join(', ') : (pendingOrders.length + ' open SAP PM');
      }
    }

    const rec = run.reconciliation;
    if (rec && rec.feed_cu_mg > 0) {
      el.kpiRecoveryVal.textContent = fmtPct(rec.cu_recovery_bps, 1) + ' Cu';
      el.kpiRecoveryVal.dataset.tone = 'neutral';
      const subParts = [];
      if (rec.feed_au_ug > 0) subParts.push('Gold ' + fmtPct(rec.au_recovery_bps, 1));
      subParts.push('Target \u2265 ' + fmtPct(rec.target_recovery_bps, 0));
      if (rec.smelter_recovery_bps > 0) subParts.push('Smelter ' + fmtPct(rec.smelter_recovery_bps, 1));
      el.kpiRecoverySub.textContent = subParts.join(', ');

      el.kpiClosureVal.textContent = fmtPct(rec.closure_error_bps, 2) + ' Gap';
      el.kpiClosureVal.dataset.tone = rec.closure_error_bps > 250 ? 'crit' : 'neutral';
      const hasImpact = verdict.estimated_impact_usd && verdict.estimated_impact_usd > 0;
      if (rec.closure_error_bps > 250) {
        el.kpiClosureSub.textContent = hasImpact
          ? ('Exceeds 2.50% limit \u00B7 Est. ' + fmtUSDCompact(verdict.estimated_impact_usd) + '/shift')
          : 'Exceeds 2.50% limit';
      } else {
        el.kpiClosureSub.textContent = hasImpact
          ? ('Within 2.50% tolerance \u00B7 Est. ' + fmtUSDCompact(verdict.estimated_impact_usd) + '/shift')
          : 'Within 2.50% tolerance';
      }
    } else {
      el.kpiRecoveryVal.textContent = 'N/A';
      el.kpiRecoveryVal.dataset.tone = 'muted';
      el.kpiRecoverySub.textContent = 'Telemetry-only shift';
      el.kpiClosureVal.textContent = 'N/A';
      el.kpiClosureVal.dataset.tone = 'muted';
      el.kpiClosureSub.textContent = 'No assay batch';
    }

    const ing = run.ingest || {};
    const dups = ing.duplicates_dropped || 0;
    const fixed = ing.corrupt_frames_truncated || 0;
    if (el.kpiWalVal) {
      el.kpiWalVal.textContent = (ing.frames_accepted || 0) + ' / ' + (ing.frames_read || 0);
      el.kpiWalVal.dataset.tone = 'neutral';
    }
    if (el.kpiWalSub) {
      el.kpiWalSub.textContent = dups + (dups === 1 ? ' duplicate dropped, ' : ' duplicates dropped, ') +
        fixed + (fixed === 1 ? ' tail fixed' : ' tails fixed');
    }

    renderValueChainPipeline(run);
    renderProcessFlow(run);
    renderUnitsMatrix(run);
    buildBulletData(run);
    if (!o.skipDecisionQueue) {
      renderDecisionQueue(run);
    }

    drawHealthGauge(run);
    drawSeverityBar(run);
    if (state.tab === 'fleet') {
      drawAllSparklines();
      drawBulletChart();
    }
  }

  /* ---- Crisp 52x52 Radial Health Gauge (Unbroken Thin Track, Zero Dashed Alarm Circle) ---- */
  function drawHealthGauge(run) {
    if (state.tab !== 'overview' || !el.healthGaugeCanvas) return;
    const { ctx, width, height } = setupHiDPICanvas(el.healthGaugeCanvas);
    ctx.clearRect(0, 0, width, height);

    const p = palette();
    const score = Math.max(0, Math.min(100, Number(run ? run.health_score : 0)));
    const cx = width * 0.5;
    const cy = height * 0.5;
    const r = Math.min(width, height) * 0.41;
    const startA = -Math.PI * 0.5;
    const fullSweep = Math.PI * 2;
    const toneCol = score < 50 ? p.critSolid : (score < 85 ? p.warnSolid : p.okSolid);

    // Clean unbroken thin ring track; unmistakable deliberate presence at score 0
    ctx.lineCap = 'round';
    if (score === 0) {
      ctx.save();
      ctx.strokeStyle = p.critSolid;
      ctx.globalAlpha = 0.28;
      ctx.lineWidth = 2.5;
      ctx.beginPath();
      ctx.arc(cx, cy, r, 0, fullSweep);
      ctx.stroke();
      ctx.restore();

      ctx.strokeStyle = p.critSolid;
      ctx.lineWidth = 3.6;
      ctx.beginPath();
      ctx.arc(cx, cy, r, startA - 0.05 * Math.PI, startA + 0.05 * Math.PI);
      ctx.stroke();
    } else {
      ctx.strokeStyle = p.track;
      ctx.lineWidth = 3.6;
      ctx.beginPath();
      ctx.arc(cx, cy, r, 0, fullSweep);
      ctx.stroke();

      ctx.strokeStyle = toneCol;
      ctx.lineWidth = 3.6;
      ctx.beginPath();
      ctx.arc(cx, cy, r, startA, startA + (score / 100) * fullSweep);
      ctx.stroke();
    }

    ctx.fillStyle = score === 0 ? p.crit : p.ink;
    ctx.font = sansFont(650, 14.5);
    ctx.textAlign = 'center';
    ctx.textBaseline = 'middle';
    ctx.fillText(String(score), cx, cy - 3.5);

    ctx.fillStyle = p.muted;
    ctx.font = sansFont(550, 9);
    ctx.fillText('/100', cx, cy + 9);
    ctx.textBaseline = 'alphabetic';
  }

  /* ---- Sleek Proportional Severity Bar (6px Bar + Clean Inline Count Legend) ---- */
  function drawSeverityBar(run) {
    if (state.tab !== 'overview' || !el.severityBarCanvas) return;
    const { ctx, width, height } = setupHiDPICanvas(el.severityBarCanvas);
    ctx.clearRect(0, 0, width, height);

    const p = palette();
    const alerts = run && Array.isArray(run.alerts) ? run.alerts : [];
    const counts = { CRIT: 0, HIGH: 0, MED: 0, LOW: 0 };
    for (const a of alerts) {
      const s = String(a.severity || '').toUpperCase();
      if (s === 'CRITICAL') counts.CRIT++;
      else if (s === 'HIGH') counts.HIGH++;
      else if (s === 'MEDIUM') counts.MED++;
      else counts.LOW++;
    }
    const total = counts.CRIT + counts.HIGH + counts.MED + counts.LOW;
    const barY = 1;
    const barH = 6;

    if (total === 0) {
      ctx.fillStyle = p.okTint;
      roundRectPath(ctx, 0, barY, width, barH, 3);
      ctx.fill();

      ctx.fillStyle = p.ok;
      ctx.font = sansFont(550, 11.5);
      ctx.textAlign = 'right';
      ctx.fillText('Zero active alerts in this shift', width, barY + barH + 16);
      return;
    }

    const segs = [
      { label: counts.CRIT + ' Critical', count: counts.CRIT, col: p.critSolid },
      { label: counts.HIGH + ' High', count: counts.HIGH, col: p.copper },
      { label: counts.MED + ' Medium', count: counts.MED, col: p.warnSolid },
      { label: counts.LOW + ' Low', count: counts.LOW, col: p.steel }
    ];

    const activeSegs = segs.filter((s) => s.count > 0);
    const gap = 3;
    const usableW = Math.max(10, width - gap * Math.max(0, activeSegs.length - 1));
    let x = 0;
    activeSegs.forEach((s, idx) => {
      const segW = idx === activeSegs.length - 1
        ? Math.max(6, width - x)
        : Math.max(8, Math.round((s.count / total) * usableW));
      ctx.fillStyle = s.col;
      roundRectPath(ctx, x, barY, segW, barH, 3);
      ctx.fill();
      x += segW + gap;
    });

    ctx.font = sansFont(500, 11.5);
    ctx.textAlign = 'left';
    const itemGap = 14;
    let totalLegendW = 0;
    activeSegs.forEach((s, idx) => {
      totalLegendW += 11 + ctx.measureText(s.label).width;
      if (idx < activeSegs.length - 1) totalLegendW += itemGap;
    });
    let lx = Math.max(0, width - totalLegendW);
    const ly = barY + barH + 16;
    for (const s of activeSegs) {
      ctx.fillStyle = s.col;
      ctx.beginPath();
      ctx.arc(lx + 3.5, ly - 3.8, 3, 0, Math.PI * 2);
      ctx.fill();
      ctx.fillStyle = p.ink2;
      ctx.fillText(s.label, lx + 11, ly);
      lx += 11 + ctx.measureText(s.label).width + itemGap;
    }
  }

  /* ---- Sculptural Mine-to-Smelter Value Chain (Pure Semantic HTML + Crisp SVG Arrows) ---- */
  function stageThroughputSummary(zone, rec, unitCount) {
    if (!rec || !rec.pit_dispatch_ore_kg) {
      if (zone === 'open_pit') return { label: 'Mobile Fleet', val: unitCount + ' units' };
      if (zone === 'crushing') return { label: 'Belt Scale', val: 'Nominal' };
      if (zone === 'concentrator') return { label: 'Circuit', val: 'SAG & Flotation' };
      return { label: 'Circuit', val: 'Furnace & Off-Gas' };
    }
    const pitWmt = (rec.pit_dispatch_ore_kg || 0) / 1000;
    const feedDmt = (rec.feed_dry_ore_kg || rec.crusher_belt_scale_ore_kg || 0) / 1000;
    const concCuT = (rec.concentrate_cu_mg || 0) / 1e9;
    const smeltRecRatio = (rec.smelter_recovery_bps || 0) / 10000;
    const cathodeCuT = concCuT * smeltRecRatio;

    if (zone === 'open_pit') {
      return {
        label: 'Ore Hauled',
        val: pitWmt.toLocaleString('en-US', { maximumFractionDigits: 0 }) + ' WMT'
      };
    }
    if (zone === 'crushing') {
      return {
        label: 'Mill Feed',
        val: feedDmt.toLocaleString('en-US', { maximumFractionDigits: 0 }) + ' DMT (var ' + fmtPct(rec.haulage_variance_bps, 1) + ')'
      };
    }
    if (zone === 'concentrator') {
      return {
        label: 'Concentrate',
        val: concCuT.toFixed(1) + ' t Cu (' + fmtPct(rec.cu_recovery_bps, 1) + ')'
      };
    }
    return {
      label: 'Cathode',
      val: cathodeCuT.toFixed(1) + ' t Cu (' + fmtPct(rec.smelter_recovery_bps, 1) + ')'
    };
  }

  function renderValueChainPipeline(run) {
    if (!el.pipelineFlow) return;
    clearEl(el.pipelineFlow);
    const assets = Array.isArray(run.assets) ? run.assets : [];
    const seriesMap = run.telemetry_series || {};
    const rec = run.reconciliation || null;

    STAGES.forEach((st, idx) => {
      const stageAssets = assets
        .filter((s) => s && s.asset && s.asset.zone === st.zone)
        .slice()
        .sort((a, b) => {
          const pr = statusPriorityRank(b.status) - statusPriorityRank(a.status);
          if (pr !== 0) return pr;
          return (a.health_score || 0) - (b.health_score || 0);
        });

      const critCount = stageAssets.filter((s) => s.status === 'CRITICAL').length;
      const warnCount = stageAssets.filter((s) => s.status === 'WARNING' || s.status === 'STALE').length;
      let statusLabel = 'Nominal';
      let statusTone = 'ok';
      if (critCount > 0) {
        statusLabel = critCount + ' critical';
        statusTone = 'crit';
      } else if (warnCount > 0) {
        statusLabel = warnCount + ' warning';
        statusTone = 'warn';
      }

      const isActive = state.zoneFilter === st.zone;
      const isDimmed = state.zoneFilter !== 'all' && !isActive;

      const unitButtons = stageAssets.map((summary) => {
        const status = summary.status || 'HEALTHY';
        const tone = severityTone(status);
        const topAlert = highestAlertForAsset(run, summary.asset.id);
        const reading = buildCompactUnitReading(summary, topAlert, seriesMap[summary.asset.id] || []);
        const valTone = status === 'CRITICAL' ? 'crit' : ((status === 'WARNING' || status === 'STALE') ? 'warn' : '');
        return h('button', {
          type: 'button',
          className: 'pipeline-unit-pill',
          title: summary.asset.name + (summary.worst_alert_summary ? (' — ' + cleanProseUnits(summary.worst_alert_summary)) : ''),
          onClick: (e) => openInspector(summary.asset.id, e.currentTarget)
        }, [
          h('span', { className: 'pipeline-unit-top' }, [
            h('span', { className: 'unit-dot', dataset: { tone }, 'aria-hidden': 'true' }),
            h('span', { className: 'pipeline-unit-id', translate: 'no', text: summary.asset.id })
          ]),
          h('span', { className: 'pipeline-unit-val', dataset: { tone: valTone || undefined }, text: reading })
        ]);
      });

      const foot = stageThroughputSummary(st.zone, rec, stageAssets.length);
      const col = h('div', {
        className: 'pipeline-stage',
        dataset: {
          zone: st.zone,
          active: isActive ? 'true' : 'false',
          dimmed: isDimmed ? 'true' : 'false'
        }
      }, [
        h('button', {
          type: 'button',
          className: 'pipeline-stage-head',
          title: isActive ? 'Show all process stages' : ('Filter triage decisions to ' + st.label),
          onClick: () => setZoneFilterAll(isActive ? 'all' : st.zone)
        }, [
          h('span', { className: 'pipeline-stage-name', text: st.label }),
          h('span', { className: 'status-tag', dataset: { tone: statusTone }, text: statusLabel })
        ]),
        h('div', { className: 'pipeline-units' + (st.zone === 'open_pit' ? ' is-pit' : '') },
          unitButtons.length > 0
            ? unitButtons
            : [h('span', { className: 'meta-text', text: 'No units reported' })]
        ),
        h('div', { className: 'pipeline-stage-foot' }, [
          h('span', { text: foot.label }),
          h('strong', { text: foot.val })
        ])
      ]);

      el.pipelineFlow.appendChild(col);

      if (idx < STAGES.length - 1 && el.tplPipelineArrow) {
        el.pipelineFlow.appendChild(el.tplPipelineArrow.content.cloneNode(true));
      }
    });
  }

  /* ---- Metric Formatting & Unit Helpers ---- */
  function shortUnit(unit) {
    const u = String(unit || '').trim();
    if (!u) return '';
    if (u === 'mm/s/sample') return 'mm/s/tick';
    if (u === 'C') return '°C';
    if (u === 'frames') return 'fr';
    if (u === 'samples') return 'smpl';
    if (u === 'score') return 'pts';
    return u;
  }

  function joinValUnit(numStr, unit) {
    const u = shortUnit(unit);
    if (!u) return numStr;
    if (u === '%' || u === '°C') return numStr + u;
    return numStr + ' ' + u;
  }

  function fmtMetricNum(v, unit) {
    const n = Number(v);
    if (!Number.isFinite(n)) return '0';
    const u = shortUnit(unit);
    const abs = Math.abs(n);
    if (u === 'fr' || u === 'smpl' || u === 'event') return Math.round(n).toString();
    if (abs >= 200) return n.toFixed(0);
    if (abs >= 10) {
      if (Math.abs(n - Math.round(n)) < 0.05) return n.toFixed(0);
      return n.toFixed(1);
    }
    if (Math.abs(n - Math.round(n)) < 0.005 && abs >= 2 && u !== '%' && u !== 'mm/s' && u !== 'mm/s/tick') {
      return n.toFixed(0);
    }
    return n.toFixed(2);
  }

  function highestAlertForAsset(run, assetId) {
    if (!run || !Array.isArray(run.alerts) || !assetId) return null;
    let best = null;
    for (const a of run.alerts) {
      if (a.asset_id !== assetId) continue;
      if (!best) {
        best = a;
        continue;
      }
      const br = severityRank(best.severity);
      const ar = severityRank(a.severity);
      if (ar > br || (ar === br && (String(a.timestamp || '') > String(best.timestamp || '') || (a.timestamp === best.timestamp && String(a.id || '') < String(best.id || ''))))) {
        best = a;
      }
    }
    return best;
  }

  function metricKeyForAlert(alert) {
    if (!alert) return null;
    const rid = String(alert.rule_id || '').toUpperCase();
    switch (rid) {
      case 'BIJIH001': return 'fatigue_score';
      case 'BIJIH002': return 'speed_kmh';
      case 'BIJIH003': return 'so2_ppm';
      case 'BIJIH005': return 'vibration_mms';
      case 'BIJIH006': return 'coolant_temp_c';
      case 'BIJIH007': return 'tire_tkph';
      case 'BIJIH008': return 'specific_energy_kwh_per_t';
      case 'BIJIH009': return 'oil_pressure_kpa';
      case 'BIJIH017': return 'matte_temp_c';
      case 'BIJIH004':
      case 'BIJIH010':
      case 'BIJIH011':
      case 'BIJIH012':
      case 'BIJIH013':
      case 'BIJIH014':
      case 'BIJIH015':
      case 'BIJIH016':
      case 'BIJIH018':
        return null;
      default:
        break;
    }
    const m = String(alert.metric_name || '').toLowerCase();
    if (m.includes('fatigue') || m.includes('microsleep')) return 'fatigue_score';
    if (m.includes('speed')) return 'speed_kmh';
    if (m.includes('so2')) return 'so2_ppm';
    if (m.includes('vib')) return 'vibration_mms';
    if (m.includes('coolant')) return 'coolant_temp_c';
    if (m.includes('tkph') || m.includes('tire')) return 'tire_tkph';
    if (m.includes('specific_energy')) return 'specific_energy_kwh_per_t';
    if (m.includes('oil')) return 'oil_pressure_kpa';
    if (m.includes('matte')) return 'matte_temp_c';
    return null;
  }

  function alertIsLowLimit(a) {
    const rid = String(a.rule_id || '').toUpperCase();
    const m = String(a.metric_name || a.rule_title || '').toLowerCase();
    const obs = Number(a.observed_value);
    if (rid === 'BIJIH009' || rid === 'BIJIH015') return true;
    if (rid === 'BIJIH018' && m.includes('smelter')) return true;
    if (rid === 'BIJIH017' && Number.isFinite(obs) && obs < 1200) return true;
    return m.includes('oil') || m.includes('recovery') || (m.includes('matte') && Number.isFinite(obs) && obs < 1200);
  }

  function alertBreachPct(a) {
    if (!a) return 100;
    const rid = String(a.rule_id || '').toUpperCase();
    if (rid === 'BIJIH001' && String(a.metric_name || '').toLowerCase() === 'microsleep') {
      const fs = a.evidence && a.evidence.fatigue_score !== undefined ? Number(a.evidence.fatigue_score) : NaN;
      if (Number.isFinite(fs) && fs > 0) return (fs / 85) * 100;
      return 125;
    }
    const obs = Number(a.observed_value);
    const thr = Number(a.threshold_value);
    if (rid === 'BIJIH004' && (!Number.isFinite(obs) || obs <= 0)) {
      return 150;
    }
    if (Number.isFinite(obs) && Number.isFinite(thr) && thr > 0) {
      if (alertIsLowLimit(a) && obs > 0) {
        return Math.max(8, (thr / obs) * 100);
      }
      return Math.max(8, (obs / thr) * 100);
    }
    return a.severity === 'CRITICAL' ? 124 : (a.severity === 'HIGH' ? 112 : 102);
  }

  function alertLimitCaption(a) {
    if (!a) return '';
    const rid = String(a.rule_id || '').toUpperCase();
    if (rid === 'BIJIH004') return 'Limit 180s';
    if (rid === 'BIJIH013') return 'Limit 3.5%';
    if (rid === 'BIJIH014') return 'Limit 2.5%';
    if (rid === 'BIJIH015') return 'Min 85%';
    if (rid === 'BIJIH010') return 'Limit 5 dupes';
    if (rid === 'BIJIH011') return 'Limit 6x';
    if (rid === 'BIJIH012') return 'Limit 120s';
    if (rid === 'BIJIH016') return 'Limit +18%';
    if (rid === 'BIJIH018') return 'Min 95.5%';
    const thr = Number(a.threshold_value);
    if (Number.isFinite(thr) && thr > 0) {
      const u = shortUnit(a.unit);
      return 'Limit ' + joinValUnit(fmtMetricNum(thr, u), u);
    }
    return 'Limit';
  }

  function statusPriorityRank(status) {
    if (status === 'CRITICAL') return 3;
    if (status === 'WARNING' || status === 'STALE') return 2;
    return 1;
  }

  function buildCompactUnitReading(summary, topAlert, pts) {
    if (summary.status !== 'HEALTHY' && topAlert) {
      const rid = String(topAlert.rule_id || '').toUpperCase();
      const obs = Number(topAlert.observed_value);
      const mLower = String(topAlert.metric_name || '').toLowerCase();

      switch (rid) {
        case 'BIJIH001': {
          const evScore = topAlert.evidence && topAlert.evidence.fatigue_score !== undefined
            ? Number(topAlert.evidence.fatigue_score)
            : NaN;
          let peakF = Number.isFinite(evScore) ? evScore : (mLower === 'fatigue_score' && Number.isFinite(obs) ? obs : NaN);
          if (!Number.isFinite(peakF) && Array.isArray(pts)) {
            for (const pt of pts) {
              if (pt.fatigue_score !== undefined && pt.fatigue_score !== null) {
                const v = Number(pt.fatigue_score);
                if (!Number.isFinite(peakF) || v > peakF) peakF = v;
              }
            }
          }
          return Number.isFinite(peakF) ? ('Fatigue ' + Math.round(peakF) + ' pts') : 'Microsleep';
        }
        case 'BIJIH002':
          return (Number.isFinite(obs) ? obs.toFixed(1) : '35+') + ' km/h';
        case 'BIJIH003':
          return Math.round(summary.peak_so2_ppm !== undefined ? summary.peak_so2_ppm : obs) + ' ppm';
        case 'BIJIH004':
          return (Number.isFinite(obs) && obs > 0) ? (Math.round(obs) + 's gap') : '0 frames';
        case 'BIJIH005': {
          const v = summary.peak_vibration_mms !== undefined ? summary.peak_vibration_mms : obs;
          return (Number.isFinite(v) ? (v >= 10 ? v.toFixed(1) : v.toFixed(2)) : '7.5') + ' mm/s';
        }
        case 'BIJIH006': {
          const c = summary.peak_coolant_temp_c !== undefined ? summary.peak_coolant_temp_c : obs;
          return (Number.isFinite(c) ? c.toFixed(1) : '108') + '°C';
        }
        case 'BIJIH007': {
          const t = summary.peak_tire_tkph !== undefined ? summary.peak_tire_tkph : obs;
          return Math.round(Number.isFinite(t) ? t : 1150) + ' TKPH';
        }
        case 'BIJIH008': {
          const se = summary.peak_specific_energy !== undefined ? summary.peak_specific_energy : obs;
          return (Number.isFinite(se) ? se.toFixed(1) : '15.0') + ' kWh/t';
        }
        case 'BIJIH009': {
          const oil = summary.min_oil_pressure_kpa !== undefined ? summary.min_oil_pressure_kpa : obs;
          return Math.round(Number.isFinite(oil) ? oil : 180) + ' kPa';
        }
        case 'BIJIH010':
          return Math.round(Number.isFinite(obs) ? obs : 5) + ' dupes';
        case 'BIJIH011':
          return 'Frozen ' + Math.round(Number.isFinite(obs) ? obs : 6) + 'x';
        case 'BIJIH012':
          return 'Skew ' + Math.round(Number.isFinite(obs) ? obs : 120) + 's';
        case 'BIJIH013':
          return 'Belt ' + (Number.isFinite(obs) ? obs.toFixed(1) : '3.5') + '%';
        case 'BIJIH014':
          return (Number.isFinite(obs) ? obs.toFixed(2) : '2.50') + '% gap';
        case 'BIJIH015':
          return 'Cu ' + (Number.isFinite(obs) ? obs.toFixed(1) : '84.0') + '%';
        case 'BIJIH016':
          return 'Fuel +' + (Number.isFinite(obs) ? obs.toFixed(1) : '18.0') + '%';
        case 'BIJIH017': {
          const mt = summary.peak_matte_temp_c !== undefined ? summary.peak_matte_temp_c : obs;
          return Math.round(Number.isFinite(mt) ? mt : 1310) + '°C';
        }
        case 'BIJIH018':
          if (mLower.includes('smelter')) {
            return Number.isFinite(obs) ? ('Smelt ' + obs.toFixed(1) + '%') : 'Smelt <95.5%';
          }
          if (mLower.includes('solids')) {
            return 'Solids ' + (Number.isFinite(obs) ? obs.toFixed(2) : '2.00') + '%';
          }
          return 'Au gap ' + (Number.isFinite(obs) ? obs.toFixed(2) : '3.00') + '%';
        default:
          break;
      }
    }

    const worst = (summary.worst_alert_summary || summary.worst_metric_label || '').toLowerCase();
    if (summary.status !== 'HEALTHY') {
      if (worst.includes('coolant') && summary.peak_coolant_temp_c !== undefined) return summary.peak_coolant_temp_c.toFixed(1) + '°C';
      if (worst.includes('so2') && summary.peak_so2_ppm !== undefined) return summary.peak_so2_ppm.toFixed(0) + ' ppm';
      if (worst.includes('matte') && summary.peak_matte_temp_c !== undefined) return summary.peak_matte_temp_c.toFixed(0) + '°C';
      if (worst.includes('oil') && summary.min_oil_pressure_kpa !== undefined) return summary.min_oil_pressure_kpa.toFixed(0) + ' kPa';
      if (worst.includes('tkph') && summary.peak_tire_tkph !== undefined) return summary.peak_tire_tkph.toFixed(0) + ' TKPH';
      if (worst.includes('vib') && summary.peak_vibration_mms !== undefined) return summary.peak_vibration_mms.toFixed(2) + ' mm/s';
      if (worst.includes('energy') && summary.peak_specific_energy !== undefined) return summary.peak_specific_energy.toFixed(1) + ' kWh/t';
      if (worst.includes('fatigue') || worst.includes('microsleep')) return 'Fatigue';
      if (worst.includes('stale') || worst.includes('heartbeat') || worst.includes('offline')) return 'Stale';
    }
    if (summary.peak_matte_temp_c !== undefined) return summary.peak_matte_temp_c.toFixed(0) + '°C';
    if (summary.latest_so2_ppm !== undefined) return summary.latest_so2_ppm.toFixed(0) + ' ppm';
    if (summary.latest_coolant_temp_c !== undefined) return summary.latest_coolant_temp_c.toFixed(1) + '°C';
    if (summary.latest_vibration_mms !== undefined) return summary.latest_vibration_mms.toFixed(1) + ' mm/s';
    if (summary.peak_specific_energy !== undefined) return summary.peak_specific_energy.toFixed(1) + ' kWh/t';
    return summary.health_score + '/100';
  }

  /* ==================== WORKSPACE 2: FLEET TELEMETRY & MARGINS ==================== */

  function matchesFleetFilters(summary) {
    if (!summary || !summary.asset) return false;
    if (state.fleetStageFilter !== 'all' && summary.asset.zone !== state.fleetStageFilter) return false;
    if (state.fleetStatusFilter === 'flagged' && summary.status === 'HEALTHY') return false;
    if (state.fleetStatusFilter === 'healthy' && summary.status !== 'HEALTHY') return false;
    return true;
  }

  function renderProcessFlow(run) {
    if (!el.stageGrid) return;
    clearEl(el.stageGrid);
    state.sparklineEntries = [];
    const assets = Array.isArray(run.assets) ? run.assets : [];
    const seriesMap = run.telemetry_series || {};
    const filtered = assets
      .filter(matchesFleetFilters)
      .slice()
      .sort((a, b) => {
        const pr = statusPriorityRank(b.status) - statusPriorityRank(a.status);
        if (pr !== 0) return pr;
        return (a.health_score || 0) - (b.health_score || 0);
      });

    if (filtered.length === 0) {
      el.stageGrid.appendChild(h('div', { className: 'empty-state', text: 'No equipment matches the selected filters.' }));
      return;
    }

    for (const summary of filtered) {
      const status = summary.status || 'HEALTHY';
      const tone = severityTone(status);
      const topAlert = highestAlertForAsset(run, summary.asset.id);
      const pts = seriesMap[summary.asset.id] || [];
      const sparkCanvas = h('canvas', {
        className: 'unit-spark-canvas',
        'aria-hidden': 'true'
      });
      const peakLabel = buildCompactUnitReading(summary, topAlert, pts);
      const valTone = status === 'CRITICAL' ? 'crit' : ((status === 'WARNING' || status === 'STALE') ? 'warn' : '');

      const tile = h('button', {
        type: 'button',
        className: 'unit-tile',
        dataset: { status, assetId: summary.asset.id },
        title: summary.asset.name + (summary.worst_alert_summary ? (' — ' + cleanProseUnits(summary.worst_alert_summary)) : ''),
        onClick: (e) => openInspector(summary.asset.id, e.currentTarget)
      }, [
        h('div', { className: 'unit-tile-top' }, [
          h('span', { className: 'unit-id-left' }, [
            h('span', { className: 'unit-dot', dataset: { tone }, 'aria-hidden': 'true' }),
            h('span', { translate: 'no', text: summary.asset.id }),
            h('span', { className: 'unit-zone-tag', text: zoneLabel(summary.asset.zone) })
          ]),
          h('span', { className: 'unit-score-text', text: summary.health_score + '/100' })
        ]),
        h('div', { className: 'unit-tile-mid' }, [
          h('span', { className: 'unit-tile-val', dataset: { tone: valTone || undefined }, text: peakLabel }),
          h('span', { className: 'unit-tile-name', text: summary.asset.name })
        ]),
        sparkCanvas
      ]);
      el.stageGrid.appendChild(tile);
      state.sparklineEntries.push({ canvas: sparkCanvas, summary, topAlert });
    }
  }

  function setZoneFilterAll(nextZone) {
    state.zoneFilter = nextZone || 'all';
    if (el.filterZone) el.filterZone.value = state.zoneFilter;
    for (const chip of el.stageChips) {
      chip.classList.toggle('is-active', chip.dataset.zoneChip === state.zoneFilter);
    }
    if (state.currentRun) {
      renderValueChainPipeline(state.currentRun);
      renderDecisionQueue(state.currentRun);
    }
  }

  function switchDockView(nextDock) {
    if (!el.dockPanels[nextDock]) nextDock = 'fleet';
    state.dockView = nextDock;
    for (const tab of el.dockTabs) {
      const active = tab.dataset.dock === nextDock;
      tab.classList.toggle('is-active', active);
      tab.setAttribute('aria-selected', active ? 'true' : 'false');
    }
    for (const [k, panel] of Object.entries(el.dockPanels)) {
      if (panel) panel.classList.toggle('hidden', k !== nextDock);
    }
    if (el.flowLegendNote) el.flowLegendNote.classList.toggle('hidden', nextDock !== 'fleet');
    if (el.bulletModeTag) el.bulletModeTag.classList.toggle('hidden', nextDock !== 'margins');
    window.requestAnimationFrame(() => {
      if (state.tab === 'fleet') {
        if (nextDock === 'fleet') drawAllSparklines();
        if (nextDock === 'margins') drawBulletChart();
      }
    });
  }

  function drawBreachRatioBar(ctx, width, height, pct, status, topAlert, p) {
    const strokeCol = status === 'CRITICAL' ? p.critSolid : p.warnSolid;
    const cap = alertLimitCaption(topAlert);
    ctx.font = sansFont(500, 10.5);
    const capW = cap ? Math.ceil(ctx.measureText(cap).width) + 10 : 0;

    const padX = 1;
    const trackW = Math.max(24, width - padX * 2 - capW);
    const maxScale = 160;
    const xOf = (v) => padX + (Math.max(0, Math.min(maxScale, v)) / maxScale) * trackW;
    const limitX = snap(xOf(100));
    const barH = 4.5;
    const barY = Math.round((height - barH) * 0.54);

    ctx.fillStyle = p.track;
    roundRectPath(ctx, padX, barY, trackW, barH, 2.2);
    ctx.fill();

    const fillW = Math.max(5, Math.min(trackW, xOf(pct) - padX));
    ctx.fillStyle = strokeCol;
    roundRectPath(ctx, padX, barY, fillW, barH, 2.2);
    ctx.fill();

    ctx.strokeStyle = p.ink2;
    ctx.globalAlpha = 0.72;
    ctx.lineWidth = 1.2;
    ctx.beginPath();
    ctx.moveTo(limitX, barY - 4);
    ctx.lineTo(limitX, barY + barH + 4);
    ctx.stroke();
    ctx.globalAlpha = 1;

    if (cap) {
      ctx.fillStyle = p.muted;
      ctx.textAlign = 'right';
      ctx.fillText(cap, width - 1, barY + barH + 1);
    }
  }

  function drawAllSparklines() {
    if (state.tab !== 'fleet' || state.dockView !== 'fleet' || !state.currentRun) return;
    const seriesMap = state.currentRun.telemetry_series || {};
    const p = palette();

    const drawCalmHealthyLine = (ctx, width, height) => {
      const yMid = snap(height * 0.62);
      ctx.strokeStyle = p.ok;
      ctx.globalAlpha = 0.42;
      ctx.lineWidth = 1.5;
      ctx.beginPath();
      ctx.moveTo(0, yMid);
      ctx.lineTo(width, yMid);
      ctx.stroke();
      ctx.globalAlpha = 1;
    };

    for (const entry of state.sparklineEntries) {
      const { canvas, summary, topAlert } = entry;
      if (!canvas.isConnected) continue;
      const { ctx, width, height } = setupHiDPICanvas(canvas);
      ctx.clearRect(0, 0, width, height);

      const pts = seriesMap[summary.asset.id] || [];
      const available = METRIC_DEFS.filter((m) => pts.some((pt) => pt[m.key] !== undefined && pt[m.key] !== null));

      let def = null;
      if (summary.status !== 'HEALTHY' && topAlert) {
        const alertMetricKey = metricKeyForAlert(topAlert);
        if (alertMetricKey) {
          const matchingDef = available.find((m) => m.key === alertMetricKey);
          const count = matchingDef ? pts.filter((pt) => pt[matchingDef.key] !== undefined && pt[matchingDef.key] !== null).length : 0;
          if (matchingDef && count >= 2) {
            def = matchingDef;
          } else {
            drawBreachRatioBar(ctx, width, height, alertBreachPct(topAlert), summary.status, topAlert, p);
            continue;
          }
        } else {
          drawBreachRatioBar(ctx, width, height, alertBreachPct(topAlert), summary.status, topAlert, p);
          continue;
        }
      } else {
        const key = pickDefaultInspectorMetric(summary, available, topAlert);
        def = METRIC_DEFS.find((m) => m.key === key) || null;
      }

      if (!def || pts.length < 2) {
        drawCalmHealthyLine(ctx, width, height);
        continue;
      }

      const vals = [];
      for (let i = 0; i < pts.length; i++) {
        const v = pts[i][def.key];
        if (v !== undefined && v !== null) vals.push({ i, v: Number(v) });
      }
      if (vals.length < 2) {
        if (summary.status !== 'HEALTHY' && topAlert) {
          drawBreachRatioBar(ctx, width, height, alertBreachPct(topAlert), summary.status, topAlert, p);
        } else {
          drawCalmHealthyLine(ctx, width, height);
        }
        continue;
      }

      let minV = Math.min(...vals.map((o) => o.v));
      let maxV = Math.max(...vals.map((o) => o.v));
      const thrVal = (topAlert && summary.status !== 'HEALTHY' && Number.isFinite(Number(topAlert.threshold_value)) && Number(topAlert.threshold_value) > 0 && metricKeyForAlert(topAlert) === def.key && def.key !== 'vibration_mms' && def.key !== 'fatigue_score')
        ? Number(topAlert.threshold_value)
        : def.limit;
      if (thrVal !== null && thrVal !== undefined && summary.status !== 'HEALTHY') {
        minV = Math.min(minV, thrVal);
        maxV = Math.max(maxV, thrVal);
      }
      if (def.limitLow !== undefined && summary.status !== 'HEALTHY') {
        minV = Math.min(minV, def.limitLow);
      }
      const span = Math.max(0.5, maxV - minV);
      minV -= span * 0.16;
      maxV += span * 0.18;

      const maxIdx = Math.max(1, pts.length - 1);
      const xOf = (idx) => 2 + (idx / maxIdx) * (width - 4);
      const yOf = (v) => 3 + (1 - (v - minV) / (maxV - minV)) * (height - 6);

      if (summary.status !== 'HEALTHY' && thrVal !== null && thrVal !== undefined) {
        const ly = snap(yOf(thrVal));
        if (ly >= 2 && ly <= height - 2) {
          ctx.save();
          ctx.strokeStyle = p.crit;
          ctx.globalAlpha = 0.42;
          ctx.lineWidth = 1;
          ctx.setLineDash([3, 3]);
          ctx.beginPath();
          ctx.moveTo(0, ly);
          ctx.lineTo(width, ly);
          ctx.stroke();
          ctx.restore();
        }
      }

      const strokeCol = summary.status === 'CRITICAL'
        ? p.critSolid
        : (summary.status === 'WARNING' || summary.status === 'STALE' ? p.warnSolid : p.steel);
      const tintCol = summary.status === 'CRITICAL'
        ? p.critTint
        : (summary.status === 'WARNING' || summary.status === 'STALE' ? p.warnTint : p.steelTint);

      const areaGrad = ctx.createLinearGradient(0, 2, 0, height);
      areaGrad.addColorStop(0, tintCol);
      areaGrad.addColorStop(1, 'rgba(0,0,0,0)');
      ctx.fillStyle = areaGrad;
      ctx.beginPath();
      vals.forEach((pt, idx) => {
        const px = xOf(pt.i);
        const py = yOf(pt.v);
        if (idx === 0) {
          ctx.moveTo(px, height);
          ctx.lineTo(px, py);
        } else {
          ctx.lineTo(px, py);
        }
      });
      const lastPt = vals[vals.length - 1];
      ctx.lineTo(xOf(lastPt.i), height);
      ctx.closePath();
      ctx.fill();

      ctx.save();
      ctx.strokeStyle = strokeCol;
      ctx.globalAlpha = summary.status === 'HEALTHY' ? 0.65 : 0.94;
      ctx.lineWidth = summary.status === 'HEALTHY' ? 1.4 : 1.75;
      ctx.lineJoin = 'round';
      ctx.lineCap = 'round';
      ctx.beginPath();
      vals.forEach((pt, idx) => {
        const px = xOf(pt.i);
        const py = yOf(pt.v);
        if (idx === 0) ctx.moveTo(px, py);
        else ctx.lineTo(px, py);
      });
      ctx.stroke();
      ctx.restore();

      if (summary.status !== 'HEALTHY') {
        let ex = vals[0];
        if (def.limitDir === 'low') {
          for (const pt of vals) if (pt.v < ex.v) ex = pt;
        } else if (def.limitDir === 'band' && def.limit !== null && def.limitLow !== undefined) {
          const mid = (def.limit + def.limitLow) / 2;
          for (const pt of vals) if (Math.abs(pt.v - mid) > Math.abs(ex.v - mid)) ex = pt;
        } else {
          for (const pt of vals) if (pt.v > ex.v) ex = pt;
        }
        ctx.fillStyle = p.surface;
        ctx.beginPath();
        ctx.arc(xOf(ex.i), yOf(ex.v), 4, 0, Math.PI * 2);
        ctx.fill();
        ctx.fillStyle = strokeCol;
        ctx.beginPath();
        ctx.arc(xOf(ex.i), yOf(ex.v), 2.5, 0, Math.PI * 2);
        ctx.fill();
      }
    }
  }

  /* ---- Sensor Margins Bullet Chart ---- */
  function buildBulletData(run) {
    const alerts = Array.isArray(run.alerts) ? run.alerts : [];
    const rows = [];

    if (alerts.length > 0 && state.fleetStatusFilter !== 'healthy') {
      const seen = new Map();
      for (const a of alerts) {
        if (state.fleetStageFilter !== 'all' && a.zone && a.zone !== state.fleetStageFilter) continue;
        const key = (a.asset_id || 'PLANT') + '::' + a.rule_id;
        const rid = String(a.rule_id || '').toUpperCase();
        const obs = Number(a.observed_value);
        const thr = Number(a.threshold_value);
        const pct = alertBreachPct(a);
        let readout = a.rule_id;

        if (rid === 'BIJIH001' && String(a.metric_name || '').toLowerCase() === 'microsleep') {
          const fs = a.evidence && a.evidence.fatigue_score !== undefined ? Number(a.evidence.fatigue_score) : NaN;
          readout = (Number.isFinite(fs) && fs > 0) ? (Math.round(fs) + ' / 85 pts') : 'Microsleep';
        } else if (rid === 'BIJIH004' && (!Number.isFinite(obs) || obs <= 0)) {
          readout = '0 / 180 s';
        } else if (Number.isFinite(obs) && Number.isFinite(thr) && thr > 0) {
          const u = shortUnit(a.unit);
          readout = fmtMetricNum(obs, u) + ' / ' + joinValUnit(fmtMetricNum(thr, u), u);
        } else {
          readout = titleCaseStatus(a.severity);
        }

        const labelMetric = shortMetricFromAlert(a);
        const item = {
          assetId: a.asset_id || '',
          zone: a.zone || '',
          label: (a.asset_id || 'Plant') + ' — ' + labelMetric,
          readout,
          pct: Math.max(8, pct),
          severity: a.severity,
          rank: severityRank(a.severity),
          tone: severityTone(a.severity),
          isBalance: a.category === 'metallurgical_reconciliation'
        };
        const prev = seen.get(key);
        if (!prev || item.rank > prev.rank || (item.rank === prev.rank && item.pct > prev.pct)) {
          seen.set(key, item);
        }
      }
      const sorted = Array.from(seen.values()).sort((x, y) => {
        if (y.rank !== x.rank) return y.rank - x.rank;
        return y.pct - x.pct;
      });
      rows.push(...sorted.slice(0, 10));
      if (el.bulletModeTag) {
        el.bulletModeTag.textContent = rows.length + ' flagged readings expressed as % of safe limit';
      }
    } else {
      const assets = (Array.isArray(run.assets) ? run.assets : []).filter(matchesFleetFilters);
      const maxOf = (field) => {
        let best = null;
        for (const a of assets) {
          if (a[field] !== undefined && a[field] !== null) {
            if (!best || a[field] > best.val) best = { val: a[field], id: a.asset.id };
          }
        }
        return best;
      };
      const cool = maxOf('peak_coolant_temp_c') || maxOf('latest_coolant_temp_c');
      if (cool) rows.push({ assetId: cool.id, label: cool.id + ' — Coolant', readout: cool.val.toFixed(1) + ' / 108°C', pct: (cool.val / 108) * 100, severity: 'OK', tone: 'ok' });
      const so2 = maxOf('peak_so2_ppm') || maxOf('latest_so2_ppm');
      if (so2) rows.push({ assetId: so2.id, label: so2.id + ' — SO2 Off-Gas', readout: so2.val.toFixed(0) + ' / 250 ppm', pct: (so2.val / 250) * 100, severity: 'OK', tone: 'ok' });
      const vib = maxOf('peak_vibration_mms') || maxOf('latest_vibration_mms');
      if (vib) rows.push({ assetId: vib.id, label: vib.id + ' — Vib EWMA', readout: vib.val.toFixed(2) + ' / 7.50 mm/s', pct: (vib.val / 7.5) * 100, severity: 'OK', tone: 'ok' });
      const tkph = maxOf('peak_tire_tkph') || maxOf('latest_tire_tkph');
      if (tkph) rows.push({ assetId: tkph.id, label: tkph.id + ' — Tire TKPH', readout: tkph.val.toFixed(0) + ' / 1150 TKPH', pct: (tkph.val / 1150) * 100, severity: 'OK', tone: 'ok' });
      const matte = maxOf('peak_matte_temp_c');
      if (matte) rows.push({ assetId: matte.id, label: matte.id + ' — Matte Temp', readout: matte.val.toFixed(0) + ' / 1310°C', pct: (matte.val / 1310) * 100, severity: 'OK', tone: 'ok' });
      const rec = run.reconciliation;
      if (rec && rec.feed_cu_mg > 0 && state.fleetStageFilter === 'all') {
        const gapPct = (rec.closure_error_bps || 0) / 100;
        rows.push({ assetId: '', label: 'Plant — Cu Closure', readout: gapPct.toFixed(2) + ' / 2.50%', pct: (gapPct / 2.5) * 100, severity: 'OK', tone: 'ok', isBalance: true });
      }
      if (el.bulletModeTag) {
        el.bulletModeTag.textContent = 'Nominal fleet margins relative to safe limits';
      }
    }

    state.bulletRows = rows;
    state.bulletHoverIdx = -1;
  }

  function shortMetricFromAlert(a) {
    const rid = String(a.rule_id || '').toUpperCase();
    const m = String(a.metric_name || a.rule_title || '').toLowerCase();
    if (rid === 'BIJIH005') return m.includes('slope') ? 'Vib Slope' : 'Vib EWMA';
    switch (rid) {
      case 'BIJIH001': return 'Fatigue';
      case 'BIJIH002': return 'Overspeed';
      case 'BIJIH003': return 'SO2 Off-Gas';
      case 'BIJIH004': return 'Heartbeat';
      case 'BIJIH006': return 'Coolant';
      case 'BIJIH007': return 'Tire TKPH';
      case 'BIJIH008': return 'SAG Energy';
      case 'BIJIH009': return 'Oil Press.';
      case 'BIJIH010': return 'Dup Replay';
      case 'BIJIH011': return 'PLC Frozen';
      case 'BIJIH012': return 'Clock Skew';
      case 'BIJIH013': return 'Belt Var';
      case 'BIJIH014': return 'Cu Closure';
      case 'BIJIH015': return 'Cu Recovery';
      case 'BIJIH016': return 'Fuel Drift';
      case 'BIJIH017': return 'Matte Temp';
      case 'BIJIH018': return 'Smelt Bal.';
      default: break;
    }
    return String(a.rule_title || a.rule_id || 'Alert').slice(0, 14);
  }

  function drawBulletChart() {
    if (state.tab !== 'fleet' || state.dockView !== 'margins' || !el.bulletChartCanvas) return;
    const canvas = el.bulletChartCanvas;
    const { ctx, width, height } = setupHiDPICanvas(canvas);
    ctx.clearRect(0, 0, width, height);

    const p = palette();
    const rows = state.bulletRows || [];
    if (rows.length === 0) {
      ctx.fillStyle = p.muted;
      ctx.font = sansFont(500, 13);
      ctx.textAlign = 'center';
      ctx.fillText('No telemetry margins match the active filter.', width / 2, height / 2);
      return;
    }

    const padT = 24;
    const legendH = 28;
    const padB = legendH + 6;
    const compact = width < 480;
    const labelFont = sansFont(550, compact ? 11 : 12.5);
    const readoutFont = sansFont(600, compact ? 11 : 12);

    let maxObservedPct = 100;
    for (const r of rows) {
      if (Number.isFinite(r.pct) && r.pct > maxObservedPct) maxObservedPct = r.pct;
    }
    const maxScale = Math.min(220, Math.max(150, Math.ceil(maxObservedPct / 25) * 25));

    ctx.font = labelFont;
    let maxLabelPx = 0;
    for (const r of rows) maxLabelPx = Math.max(maxLabelPx, ctx.measureText(r.label).width);
    ctx.font = readoutFont;
    const showPctCol = width >= 540;
    let maxValPx = 0;
    for (const r of rows) {
      const displayStr = showPctCol ? (r.readout + '  (' + Math.round(r.pct) + '%)') : r.readout;
      maxValPx = Math.max(maxValPx, ctx.measureText(displayStr).width);
    }

    const minPlotW = compact ? 70 : 140;
    const desiredValW = Math.max(compact ? 96 : 156, Math.ceil(maxValPx) + 14);
    const valW = Math.min(desiredValW, Math.max(88, Math.floor(width * 0.34)));
    const desiredLabelW = Math.max(compact ? 124 : 185, Math.ceil(maxLabelPx) + 24);
    const maxLabelAllowed = Math.max(100, width - valW - minPlotW - 24);
    const labelW = Math.min(desiredLabelW, maxLabelAllowed);

    const barLeft = labelW + 12;
    const barRight = Math.max(barLeft + 60, width - valW - 12);
    const trackRight = barRight - 10;
    const trackW = Math.max(40, trackRight - barLeft);

    const xOfPct = (pct) => barLeft + (Math.max(0, Math.min(maxScale, pct)) / maxScale) * trackW;
    const limitX = snap(xOfPct(100));

    const availH = Math.max(100, height - padT - padB);
    const rowH = Math.min(34, availH / rows.length);

    ctx.font = sansFont(550, 11);
    ctx.fillStyle = p.muted;
    ctx.textAlign = 'left';
    ctx.fillText('0%', barLeft, 14);
    ctx.textAlign = 'center';
    ctx.fillStyle = p.crit;
    const limLblX = Math.max(barLeft + 36, Math.min(trackRight - 42, limitX));
    ctx.fillText('100% Limit', limLblX, 14);
    ctx.textAlign = 'right';
    ctx.fillStyle = p.muted;
    ctx.fillText(maxScale + '%', trackRight, 14);

    rows.forEach((row, idx) => {
      const y = padT + idx * rowH;
      row._y0 = y;
      row._y1 = y + rowH;

      if (idx === state.bulletHoverIdx) {
        ctx.fillStyle = p.track;
        roundRectPath(ctx, 0, y + 1, width, rowH - 2, 7);
        ctx.fill();
      }

      const barH = 6;
      const barY = y + (rowH - barH) * 0.5;

      ctx.fillStyle = p.track;
      roundRectPath(ctx, barLeft, barY, trackW, barH, 3);
      ctx.fill();

      const fillCol = row.tone === 'crit' ? p.critSolid : (row.tone === 'warn' ? p.warnSolid : p.okSolid);
      const valX = Math.min(trackRight, xOfPct(row.pct));
      const fillW = Math.max(5, valX - barLeft);
      ctx.fillStyle = fillCol;
      roundRectPath(ctx, barLeft, barY, fillW, barH, 3);
      ctx.fill();

      const cyText = y + rowH * 0.5 + 4;
      ctx.fillStyle = fillCol;
      ctx.beginPath();
      ctx.arc(8, y + rowH * 0.5, 3, 0, Math.PI * 2);
      ctx.fill();

      ctx.fillStyle = p.ink;
      ctx.font = labelFont;
      ctx.textAlign = 'left';
      ctx.save();
      ctx.beginPath();
      ctx.rect(18, y, Math.max(10, labelW - 18), rowH);
      ctx.clip();
      ctx.fillText(row.label, 18, cyText);
      ctx.restore();

      ctx.save();
      ctx.beginPath();
      ctx.rect(barRight + 4, y, Math.max(10, width - barRight - 6), rowH);
      ctx.clip();
      const valDisplay = showPctCol ? (row.readout + '  (' + Math.round(row.pct) + '%)') : row.readout;
      ctx.fillStyle = row.pct >= 100 ? (row.tone === 'crit' ? p.crit : p.warn) : p.ink2;
      ctx.font = readoutFont;
      ctx.textAlign = 'right';
      ctx.fillText(valDisplay, width - 6, cyText);
      ctx.restore();

      if (idx < rows.length - 1) {
        const sepY = snap(y + rowH);
        ctx.strokeStyle = p.gridLine;
        ctx.lineWidth = 1;
        ctx.beginPath();
        ctx.moveTo(6, sepY);
        ctx.lineTo(width - 6, sepY);
        ctx.stroke();
      }
    });

    const rowsBottom = padT + rows.length * rowH;
    ctx.save();
    ctx.strokeStyle = p.crit;
    ctx.globalAlpha = 0.55;
    ctx.lineWidth = 1.2;
    ctx.setLineDash([4, 3.5]);
    ctx.beginPath();
    ctx.moveTo(limitX, padT - 2);
    ctx.lineTo(limitX, rowsBottom);
    ctx.stroke();
    ctx.restore();

    const legTop = height - legendH;
    const legendItems = [
      { label: 'Critical (P1)', col: p.critSolid, kind: 'dot' },
      { label: 'High / Warning (P2)', col: p.warnSolid, kind: 'dot' },
      { label: 'Nominal', col: p.okSolid, kind: 'dot' },
      { label: '100% Limit', col: p.crit, kind: 'dash' }
    ];
    ctx.font = sansFont(500, 11.5);
    ctx.textAlign = 'left';
    const gapLeg = compact ? 12 : 18;
    let totalLegW = 0;
    for (const li of legendItems) totalLegW += 14 + ctx.measureText(li.label).width;
    totalLegW += gapLeg * (legendItems.length - 1);
    let lx = Math.max(6, (width - totalLegW) * 0.5);
    const ly = legTop + Math.round(legendH * 0.5) + 4;

    for (const li of legendItems) {
      if (li.kind === 'dash') {
        ctx.save();
        ctx.strokeStyle = li.col;
        ctx.lineWidth = 1.5;
        ctx.setLineDash([2.5, 2]);
        ctx.beginPath();
        ctx.moveTo(snap(lx + 3), ly - 9);
        ctx.lineTo(snap(lx + 3), ly + 1);
        ctx.stroke();
        ctx.restore();
      } else {
        ctx.fillStyle = li.col;
        ctx.beginPath();
        ctx.arc(lx + 3.5, ly - 3.8, 3, 0, Math.PI * 2);
        ctx.fill();
      }
      ctx.fillStyle = p.muted;
      ctx.fillText(li.label, lx + 12, ly);
      lx += 12 + ctx.measureText(li.label).width + gapLeg;
    }
  }

  function setupBulletChartInteraction() {
    const canvas = el.bulletChartCanvas;
    if (!canvas) return;
    canvas.addEventListener('pointermove', (e) => {
      const rect = canvas.getBoundingClientRect();
      const py = e.clientY - rect.top;
      const idx = state.bulletRows.findIndex((r) => py >= r._y0 && py <= r._y1);
      if (idx !== state.bulletHoverIdx) {
        state.bulletHoverIdx = idx;
        canvas.classList.toggle('is-hovering', idx >= 0);
        drawBulletChart();
      }
    });
    canvas.addEventListener('pointerleave', () => {
      state.bulletHoverIdx = -1;
      canvas.classList.remove('is-hovering');
      drawBulletChart();
    });
    canvas.addEventListener('click', (e) => {
      const rect = canvas.getBoundingClientRect();
      const py = e.clientY - rect.top;
      const row = state.bulletRows.find((r) => py >= r._y0 && py <= r._y1);
      if (!row) return;
      if (row.assetId && state.currentRun && findAssetSummary(state.currentRun, row.assetId)) {
        openInspector(row.assetId, canvas);
      } else if (row.isBalance) {
        switchTab('balance');
      }
    });
  }

  /* ==================== FULL-WIDTH LINEAR-STYLE TRIAGE QUEUE ==================== */

  function buildShiftClearanceCard(run) {
    const assets = Array.isArray(run.assets) ? run.assets : [];
    const healthy = assets.filter((a) => a.status === 'HEALTHY').length;
    const rec = run.reconciliation;
    const ing = run.ingest || {};
    const auditEntries = Array.isArray(run.audit_log) ? run.audit_log.length : 0;

    const checks = [
      {
        title: 'Fleet Telemetry',
        detail: healthy + ' of ' + assets.length + ' monitored units within safe operating limits'
      },
      {
        title: 'Metallurgical Mass Closure',
        detail: (rec && rec.feed_cu_mg > 0)
          ? ('Copper recovery ' + fmtPct(rec.cu_recovery_bps, 1) + ', closure gap ' + fmtPct(rec.closure_error_bps, 2) + ' (\u2264 2.50%)')
          : 'Telemetry-only shift with no assay imbalance'
      },
      {
        title: 'Edge WAL & CRC32C Spool',
        detail: (ing.frames_accepted || 0) + ' of ' + (ing.frames_read || 0) + ' frames accepted, ' + (ing.corrupt_frames_truncated || 0) + ' corrupt tails'
      },
      {
        title: 'SHA-256 Governance Chain',
        detail: (run.audit_chain_valid ? 'Verified intact' : 'Attention required') + ' across ' + auditEntries + ' ledger entries'
      }
    ];

    const quickBtns = [];
    const faultRun = state.runs.find((r) => r.scenario === 'fault_shift' && r.run_id !== run.run_id);
    const upsetRun = state.runs.find((r) => r.scenario === 'smelter_upset' && r.run_id !== run.run_id);
    if (faultRun) {
      quickBtns.push(h('button', {
        type: 'button',
        className: 'btn btn-secondary btn-xs',
        text: 'Inspect Fault Shift',
        onClick: () => loadRun(faultRun.run_id).catch(() => {})
      }));
    }
    if (upsetRun) {
      quickBtns.push(h('button', {
        type: 'button',
        className: 'btn btn-ghost btn-xs',
        text: 'Smelter Upset',
        onClick: () => loadRun(upsetRun.run_id).catch(() => {})
      }));
    }

    return h('div', { className: 'clearance-card' }, [
      h('div', { className: 'clearance-head' }, [
        h('h3', { className: 'clearance-title', text: 'Shift Clearance & Integrity' }),
        h('span', { className: 'status-tag', dataset: { tone: 'ok' }, text: 'Cleared' })
      ]),
      h('div', { className: 'clearance-list' }, checks.map((c) =>
        h('div', { className: 'clearance-item' }, [
          h('span', { className: 'clearance-check', text: '\u2713' }),
          h('div', { className: 'clearance-item-copy' }, [
            h('strong', { text: c.title }),
            h('span', { text: c.detail })
          ])
        ])
      )),
      quickBtns.length > 0 ? h('div', { className: 'clearance-actions' }, quickBtns) : null
    ]);
  }

  function updateRoleFocusBar() {
    const persona = currentPersona();
    if (el.roleFocusBadge) el.roleFocusBadge.textContent = persona.focusLabel;
    if (el.roleFocusHint) el.roleFocusHint.textContent = persona.focusHint;
    if (el.btnJumpBalance) {
      el.btnJumpBalance.classList.toggle('hidden', state.personaKey !== 'plant_engineer');
    }
    if (el.btnRoleSort) {
      el.btnRoleSort.textContent = state.roleFocusFirst ? 'Role Priority: On' : 'Standard Order';
      el.btnRoleSort.classList.toggle('is-on', state.roleFocusFirst);
      el.btnRoleSort.setAttribute('aria-pressed', state.roleFocusFirst ? 'true' : 'false');
    }
  }

  function renderDecisionQueue(run) {
    const persona = currentPersona();
    if (el.activePersonaLabel) el.activePersonaLabel.textContent = persona.shortLabel;
    el.inspectorPersonaChip.textContent = persona.shortLabel;
    updateRoleFocusBar();

    clearEl(el.actionCardsGrid);
    const alerts = Array.isArray(run.alerts) ? run.alerts : [];
    const orders = Array.isArray(run.work_orders) ? run.work_orders : [];
    const woByAlert = new Map();
    const alertById = new Map();
    for (const a of alerts) {
      if (a.id) alertById.set(a.id, a);
    }
    for (const wo of orders) {
      if (wo.alert_id) woByAlert.set(wo.alert_id, wo);
    }

    const q = state.searchQuery.trim().toLowerCase();
    const zf = state.zoneFilter;
    const entries = [];

    if (state.decisionView === 'tickets') {
      orders.forEach((wo, idx) => {
        const linkedAlert = wo.alert_id ? alertById.get(wo.alert_id) : null;
        const assetSummary = findAssetSummary(run, wo.asset_id);
        const zone = assetSummary ? assetSummary.asset.zone : (linkedAlert ? linkedAlert.zone : '');
        if (zf !== 'all' && zone && zone !== zf) return;
        const hay = (wo.id + ' ' + wo.asset_id + ' ' + wo.rule_id + ' ' + wo.summary + ' ' + wo.status).toLowerCase();
        if (q && !hay.includes(q)) return;
        const severity = linkedAlert ? linkedAlert.severity : (wo.priority === 1 ? 'CRITICAL' : (wo.priority === 2 ? 'HIGH' : 'MEDIUM'));
        const category = linkedAlert ? linkedAlert.category : '';
        const matched = Boolean(persona.matchFn && persona.matchFn({ alert: linkedAlert, wo, zone, ruleId: wo.rule_id, category, severity }));
        entries.push({ alert: null, wo, assetSummary, sevRank: severityRank(severity), matched, idx });
      });
    } else {
      alerts.forEach((a, idx) => {
        const wo = woByAlert.get(a.id);
        const actionable = a.severity === 'CRITICAL' || a.severity === 'HIGH' ||
          (wo && (wo.status === 'DRAFT' || wo.status === 'APPROVED' || wo.status === 'FAILED_DLQ' || wo.status === 'DELIVERING'));
        if (state.decisionView === 'action' && !actionable) return;
        if (zf !== 'all' && a.zone !== zf) return;
        const hay = (a.rule_id + ' ' + a.rule_title + ' ' + a.asset_id + ' ' + a.message + ' ' + a.zone).toLowerCase();
        if (q && !hay.includes(q)) return;
        const assetSummary = findAssetSummary(run, a.asset_id);
        const zone = a.zone || (assetSummary ? assetSummary.asset.zone : '');
        const matched = Boolean(persona.matchFn && persona.matchFn({ alert: a, wo, zone, ruleId: a.rule_id, category: a.category, severity: a.severity }));
        entries.push({ alert: a, wo, assetSummary, sevRank: severityRank(a.severity), matched, idx });
      });
    }

    if (state.roleFocusFirst) {
      entries.sort((a, b) => {
        if (a.matched !== b.matched) return a.matched ? -1 : 1;
        if (b.sevRank !== a.sevRank) return b.sevRank - a.sevRank;
        return a.idx - b.idx;
      });
    } else {
      entries.sort((a, b) => {
        if (b.sevRank !== a.sevRank) return b.sevRank - a.sevRank;
        return a.idx - b.idx;
      });
    }

    if (el.triageQueueCount) {
      el.triageQueueCount.textContent = entries.length === 0 ? 'Clear' : (entries.length + ' open');
    }

    if (entries.length === 0) {
      if (alerts.length === 0 && !q && zf === 'all') {
        el.actionCardsGrid.appendChild(buildShiftClearanceCard(run));
      } else {
        el.actionCardsGrid.appendChild(h('div', {
          className: 'empty-state',
          text: state.decisionView === 'action'
            ? 'No urgent alerts or pending tickets match this filter.'
            : 'No matching records.'
        }));
      }
      return;
    }
    for (const item of entries) {
      el.actionCardsGrid.appendChild(buildLedgerRow(run, item.alert, item.wo, item.assetSummary, {
        roleMatched: state.roleFocusFirst && item.matched,
        roleFocusLabel: persona.focusLabel
      }));
    }
  }

  function findAssetSummary(run, assetId) {
    if (!run || !Array.isArray(run.assets)) return null;
    return run.assets.find((a) => a.asset && a.asset.id === assetId) || null;
  }

  function conciseSymptomLine(alert, wo) {
    if (alert) {
      const rid = String(alert.rule_id || '').toUpperCase();
      if (rid === 'BIJIH001' && String(alert.metric_name || '').toLowerCase() === 'microsleep') {
        const fs = alert.evidence && alert.evidence.fatigue_score !== undefined ? Number(alert.evidence.fatigue_score) : NaN;
        return Number.isFinite(fs) && fs > 0
          ? ('Fatigue ' + Math.round(fs) + ' pts (microsleep)')
          : 'Fatigue microsleep detected';
      }
      if (alert.metric_name && Number.isFinite(Number(alert.threshold_value)) && Number(alert.threshold_value) > 0) {
        const obs = Number(alert.observed_value);
        const thr = Number(alert.threshold_value);
        const u = shortUnit(alert.unit);
        const op = alertIsLowLimit(alert) ? '<' : '\u2265';
        return shortMetricFromAlert(alert) + ' ' + joinValUnit(fmtMetricNum(obs, u), u) + ' ' + op + ' ' + joinValUnit(fmtMetricNum(thr, u), u);
      }
      return cleanProseUnits(alert.rule_title);
    }
    return wo ? cleanProseUnits(wo.summary) : '';
  }

  function buildLedgerRow(run, alert, wo, assetSummary, rowOpts) {
    const opts = rowOpts || {};
    const sev = alert ? alert.severity : (wo && wo.priority === 1 ? 'CRITICAL' : (wo && wo.priority === 2 ? 'HIGH' : 'MEDIUM'));
    const tone = severityTone(sev);
    const badgeLabel = wo ? ('P' + wo.priority) : titleCaseStatus(sev);
    const assetId = alert ? alert.asset_id : wo.asset_id;
    const ruleId = alert ? alert.rule_id : wo.rule_id;
    const stageName = assetSummary ? zoneLabel(assetSummary.asset.zone) : (alert && alert.zone ? zoneLabel(alert.zone) : 'Plant');
    const symptom = conciseSymptomLine(alert, wo);
    const sopText = getRuleGuidance(ruleId, (alert && alert.recommended_action) || (wo && wo.recommended_action));

    const persona = currentPersona();
    const busy = wo ? state.busyWOs.has(wo.id) : false;
    const sameApproverP1 = Boolean(wo && wo.priority === 1 && wo.approved_by && wo.approved_by.toLowerCase() === persona.actor.toLowerCase());

    const stateCluster = h('div', { className: 'ledger-state' });
    if (wo) {
      if (wo.status === 'DRAFT') {
        stateCluster.appendChild(h('span', { className: 'status-draft' }, [
          h('span', { className: 'unit-dot', 'aria-hidden': 'true' }),
          'Draft'
        ]));
      } else {
        stateCluster.appendChild(h('span', {
          className: 'status-tag',
          dataset: { tone: woStatusTone(wo.status) },
          text: woStatusCompact(wo)
        }));
      }
      if (sameApproverP1 && (wo.status === 'APPROVED' || wo.status === 'DISPATCHED' || wo.status === 'FAILED_DLQ')) {
        stateCluster.appendChild(h('span', {
          className: 'status-tag',
          dataset: { tone: 'warn' },
          title: 'P1 Separation of Duties: switch operator role in header to Dispatch or Close.',
          text: 'SoD'
        }));
      }
    }

    const actions = h('div', { className: 'ledger-actions' });
    if (wo) {
      if (wo.status === 'DRAFT') {
        actions.appendChild(h('button', {
          type: 'button',
          className: 'btn btn-ok-soft btn-xs',
          disabled: busy,
          text: busy ? '\u2026' : 'Approve',
          onClick: (e) => { e.stopPropagation(); submitWorkOrderAction(run.run_id, wo, 'approve', false); }
        }));
        actions.appendChild(h('button', {
          type: 'button',
          className: 'btn btn-ghost btn-xs',
          disabled: busy,
          text: 'Reject',
          onClick: (e) => { e.stopPropagation(); toggleInlineNote(wo.id, 'reject'); }
        }));
      } else if (wo.status === 'APPROVED') {
        actions.appendChild(h('button', {
          type: 'button',
          className: 'btn btn-primary btn-xs',
          disabled: busy || sameApproverP1,
          title: sameApproverP1 ? 'P1 SoD: switch operator role in header' : 'Dispatch to Mock SAP OData',
          text: busy ? '\u2026' : 'Dispatch',
          onClick: (e) => { e.stopPropagation(); submitWorkOrderAction(run.run_id, wo, 'dispatch', true); }
        }));
      } else if (wo.status === 'FAILED_DLQ') {
        actions.appendChild(h('button', {
          type: 'button',
          className: 'btn btn-primary btn-xs',
          disabled: busy || sameApproverP1,
          title: sameApproverP1 ? 'P1 SoD: switch operator role in header' : 'Replay DLQ to SAP',
          text: busy ? '\u2026' : 'Replay DLQ',
          onClick: (e) => { e.stopPropagation(); submitWorkOrderAction(run.run_id, wo, 'replay_dlq', true); }
        }));
      } else if (wo.status === 'DISPATCHED') {
        actions.appendChild(h('button', {
          type: 'button',
          className: 'btn btn-secondary btn-xs',
          disabled: busy || sameApproverP1,
          title: sameApproverP1 ? 'P1 SoD: switch operator role in header' : 'Close completed ticket',
          text: 'Close',
          onClick: (e) => { e.stopPropagation(); toggleInlineNote(wo.id, 'close'); }
        }));
      }
    }

    const chevronCell = h('div', { className: 'ledger-chevron-cell' },
      assetSummary ? [h('span', { className: 'ledger-chevron', 'aria-hidden': 'true', text: '\u203A' })] : null
    );

    const rowMain = h('div', { className: 'ledger-row-main' }, [
      h('div', { className: 'ledger-prio-cell' }, [
        h('span', { className: 'prio-tag', dataset: { tone }, text: badgeLabel })
      ]),
      h('div', { className: 'ledger-unit-cell' }, [
        h('span', { className: 'ledger-asset', translate: 'no', text: assetId || 'Plant' }),
        h('span', { className: 'ledger-stage', text: stageName })
      ]),
      h('div', { className: 'ledger-finding-cell' }, [
        h('div', { className: 'ledger-finding-top' }, [
          h('span', {
            className: 'ledger-summary',
            text: symptom,
            title: alert ? cleanProseUnits(alert.message) : cleanProseUnits(wo.summary)
          }),
          ruleId ? h('span', { className: 'ledger-rule', translate: 'no', text: ruleId }) : null,
          opts.roleMatched && opts.roleFocusLabel
            ? h('span', { className: 'role-focus-tag', text: opts.roleFocusLabel })
            : null
        ]),
        sopText ? h('span', { className: 'ledger-sop', text: sopText }) : null
      ]),
      stateCluster,
      actions,
      chevronCell
    ]);

    const rowChildren = [rowMain];

    if (wo && wo.status === 'FAILED_DLQ' && wo.last_delivery_error) {
      rowChildren.push(h('div', { className: 'ledger-substrip', dataset: { tone: 'crit' } }, [
        h('span', { text: 'SAP Error: ' + wo.last_delivery_error })
      ]));
    } else if (sameApproverP1 && (wo.status === 'APPROVED' || wo.status === 'DISPATCHED' || wo.status === 'FAILED_DLQ')) {
      rowChildren.push(h('div', { className: 'ledger-substrip', dataset: { tone: 'warn' } }, [
        h('span', { text: 'P1 Separation of Duties: Approved by ' + wo.approved_by + ' — switch Operator Role in the header to Dispatch or Close.' })
      ]));
    }

    if (wo && state.expandedNoteWO && state.expandedNoteWO.woId === wo.id) {
      const pendingAct = state.expandedNoteWO.action;
      const inputEl = h('input', {
        type: 'text',
        className: 'ctrl-input inline-note-input',
        placeholder: 'Required note to ' + pendingAct + ' ' + wo.id + '\u2026',
        value: state.woNotes.get(wo.id) || '',
        onClick: (e) => e.stopPropagation(),
        onInput: (e) => state.woNotes.set(wo.id, e.target.value),
        onKeydown: (e) => {
          if (e.key === 'Enter') {
            e.preventDefault();
            submitWorkOrderAction(run.run_id, wo, pendingAct, false);
          } else if (e.key === 'Escape') {
            state.expandedNoteWO = null;
            renderDecisionQueue(run);
          }
        }
      });
      rowChildren.push(h('div', { className: 'inline-note-bar', onClick: (e) => e.stopPropagation() }, [
        inputEl,
        h('button', {
          type: 'button',
          className: pendingAct === 'reject' ? 'btn btn-danger-soft btn-xs' : 'btn btn-primary btn-xs',
          text: pendingAct === 'reject' ? 'Confirm Reject' : 'Confirm Close',
          onClick: () => submitWorkOrderAction(run.run_id, wo, pendingAct, false)
        }),
        h('button', {
          type: 'button',
          className: 'btn btn-ghost btn-xs',
          text: 'Cancel',
          onClick: () => {
            state.expandedNoteWO = null;
            renderDecisionQueue(run);
          }
        })
      ]));
      window.requestAnimationFrame(() => {
        if (inputEl.isConnected) inputEl.focus();
      });
    }

    return h('div', {
      className: 'ledger-row' + (assetSummary ? ' is-clickable' : ''),
      dataset: { tone },
      title: assetSummary ? 'Select to open 30-tick forensic Inspector' : '',
      onClick: (e) => {
        if (assetSummary) openInspector(assetId, e.currentTarget);
      }
    }, rowChildren);
  }

  function toggleInlineNote(woId, action) {
    if (state.expandedNoteWO && state.expandedNoteWO.woId === woId && state.expandedNoteWO.action === action) {
      state.expandedNoteWO = null;
    } else {
      state.expandedNoteWO = { woId, action };
    }
    if (state.currentRun) renderDecisionQueue(state.currentRun);
  }

  /* ---- 4-Node SAP PM Lifecycle Stepper & Progressive-Disclosure Inspector WO Notes ---- */
  function buildWorkOrderStepper(wo) {
    const st = wo.status;
    const isDLQ = st === 'FAILED_DLQ';
    const isRej = st === 'REJECTED';
    const rankMap = { DRAFT: 0, APPROVED: 1, DELIVERING: 2, DISPATCHED: 2, CLOSED: 3, FAILED_DLQ: 2, REJECTED: 0 };
    const rank = rankMap[st] !== undefined ? rankMap[st] : 0;

    const steps = [
      { key: 'draft', label: 'Draft' },
      { key: 'approved', label: 'Approved' },
      { key: 'sap', label: isDLQ ? 'DLQ' : 'SAP OData' },
      { key: 'closed', label: isRej ? 'Rejected' : 'Closed' }
    ];

    const nodes = [];
    steps.forEach((step, idx) => {
      let stateVal = 'pending';
      if (isRej) {
        stateVal = idx === 0 ? 'done' : (idx === 3 ? 'rejected' : 'pending');
      } else if (isDLQ) {
        if (idx < 2) stateVal = 'done';
        else if (idx === 2) stateVal = 'dlq';
      } else {
        if (idx < rank || (idx === 3 && st === 'CLOSED')) stateVal = 'done';
        else if (idx === rank) stateVal = 'active';
      }
      nodes.push(h('span', { className: 'wo-step', dataset: { state: stateVal } }, [
        h('span', { className: 'wo-step-dot', 'aria-hidden': 'true' }),
        step.label
      ]));
      if (idx < steps.length - 1) {
        nodes.push(h('span', {
          className: 'wo-step-sep',
          dataset: {
            done: (!isRej && idx < rank && !(isDLQ && idx === 1)) ? 'true' : 'false',
            dlq: (isDLQ && idx === 1) ? 'true' : 'false'
          }
        }));
      }
    });

    return h('div', { className: 'wo-stepper', 'aria-label': 'SAP PM work order lifecycle' }, nodes);
  }

  function buildInspectorWorkOrderControls(runId, wo) {
    const persona = currentPersona();
    const busy = state.busyWOs.has(wo.id);
    const sameApproverP1 = wo.priority === 1 && wo.approved_by && wo.approved_by.toLowerCase() === persona.actor.toLowerCase();

    const box = h('div', { className: 'sheet-item', dataset: { tone: woStatusTone(wo.status) } });
    const prioTone = wo.priority === 1 ? 'crit' : (wo.priority === 2 ? 'warn' : 'info');
    box.appendChild(h('div', { className: 'sheet-item-head' }, [
      h('span', { className: 'status-tag', dataset: { tone: woStatusTone(wo.status) }, text: woStatusCompact(wo) }),
      h('span', { className: 'sheet-item-meta' }, [
        h('span', { className: 'mono-inline', translate: 'no', text: wo.id }),
        h('span', { className: 'prio-tag', dataset: { tone: prioTone }, text: 'P' + wo.priority }),
        h('span', { className: 'mono-inline', translate: 'no', text: wo.damage_code })
      ])
    ]));
    box.appendChild(buildWorkOrderStepper(wo));
    box.appendChild(h('p', { className: 'sheet-item-summary', text: cleanProseUnits(wo.summary) }));

    if (wo.approved_by) {
      box.appendChild(h('span', {
        className: 'meta-text',
        text: 'Approved by ' + wo.approved_by + (wo.dispatched_by ? (', dispatched by ' + wo.dispatched_by) : '')
      }));
    }
    if (sameApproverP1 && (wo.status === 'APPROVED' || wo.status === 'DISPATCHED' || wo.status === 'FAILED_DLQ')) {
      box.appendChild(h('span', {
        className: 'inline-banner',
        dataset: { tone: 'warn' },
        text: 'P1 Separation of Duties: switch Operator Role in the header to Dispatch or Close.'
      }));
    }
    if (wo.last_delivery_error && wo.status === 'FAILED_DLQ') {
      box.appendChild(h('span', {
        className: 'inline-banner',
        dataset: { tone: 'crit' },
        text: 'SAP error: ' + wo.last_delivery_error
      }));
    }

    const canAct = wo.status === 'DRAFT' || wo.status === 'APPROVED' || wo.status === 'DISPATCHED' || wo.status === 'FAILED_DLQ';
    if (canAct) {
      const noteState = state.inspectorExpandedNotes.get(wo.id) || null;
      const curNote = (state.woNotes.get(wo.id) || '').trim();
      const btns = h('div', { className: 'control-pair' });

      if (wo.status === 'DRAFT') {
        btns.appendChild(h('button', {
          type: 'button',
          className: 'btn btn-ok-soft btn-xs',
          disabled: busy,
          text: busy ? '\u2026' : 'Approve',
          onClick: () => submitWorkOrderAction(runId, wo, 'approve', false)
        }));
        btns.appendChild(h('button', {
          type: 'button',
          className: 'btn btn-ghost btn-xs',
          disabled: busy,
          text: 'Reject',
          onClick: () => {
            if (curNote) {
              submitWorkOrderAction(runId, wo, 'reject', false);
            } else {
              state.inspectorExpandedNotes.set(wo.id, { mode: 'reject', focus: true });
              renderInspectorContent(state.inspectorAssetId);
            }
          }
        }));
      } else if (wo.status === 'APPROVED') {
        btns.appendChild(h('button', {
          type: 'button',
          className: 'btn btn-primary btn-xs',
          disabled: busy || sameApproverP1,
          text: busy ? '\u2026' : 'Dispatch to SAP',
          onClick: () => submitWorkOrderAction(runId, wo, 'dispatch', true)
        }));
      } else if (wo.status === 'FAILED_DLQ') {
        btns.appendChild(h('button', {
          type: 'button',
          className: 'btn btn-primary btn-xs',
          disabled: busy || sameApproverP1,
          text: busy ? '\u2026' : 'Replay DLQ',
          onClick: () => submitWorkOrderAction(runId, wo, 'replay_dlq', true)
        }));
      } else if (wo.status === 'DISPATCHED') {
        btns.appendChild(h('button', {
          type: 'button',
          className: 'btn btn-secondary btn-xs',
          disabled: busy || sameApproverP1,
          text: busy ? '\u2026' : 'Close Ticket',
          onClick: () => {
            if (curNote) {
              submitWorkOrderAction(runId, wo, 'close', false);
            } else {
              state.inspectorExpandedNotes.set(wo.id, { mode: 'close', focus: true });
              renderInspectorContent(state.inspectorAssetId);
            }
          }
        }));
      }

      if (!noteState) {
        btns.appendChild(h('button', {
          type: 'button',
          className: 'btn btn-ghost btn-xs',
          text: curNote ? 'Edit note' : 'Add note',
          onClick: () => {
            state.inspectorExpandedNotes.set(wo.id, { mode: 'note', focus: true });
            renderInspectorContent(state.inspectorAssetId);
          }
        }));
      }
      box.appendChild(btns);

      if (noteState) {
        const isActionConfirm = noteState.mode === 'reject' || noteState.mode === 'close';
        const noteInput = h('input', {
          type: 'text',
          className: 'ctrl-input',
          placeholder: isActionConfirm
            ? ('Enter reason to ' + noteState.mode + ' ' + wo.id + '\u2026')
            : 'Optional decision note\u2026',
          value: state.woNotes.get(wo.id) || '',
          onInput: (e) => state.woNotes.set(wo.id, e.target.value),
          onKeydown: (e) => {
            if (e.key === 'Enter' && isActionConfirm) {
              e.preventDefault();
              submitWorkOrderAction(runId, wo, noteState.mode, false);
            } else if (e.key === 'Escape') {
              state.inspectorExpandedNotes.delete(wo.id);
              renderInspectorContent(state.inspectorAssetId);
            }
          }
        });
        const noteActions = h('div', { className: 'control-pair' });
        if (isActionConfirm) {
          noteActions.appendChild(h('button', {
            type: 'button',
            className: noteState.mode === 'reject' ? 'btn btn-danger-soft btn-xs' : 'btn btn-primary btn-xs',
            disabled: busy,
            text: noteState.mode === 'reject' ? 'Confirm Reject' : 'Confirm Close',
            onClick: () => submitWorkOrderAction(runId, wo, noteState.mode, false)
          }));
        }
        noteActions.appendChild(h('button', {
          type: 'button',
          className: 'btn btn-ghost btn-xs',
          text: isActionConfirm ? 'Cancel' : 'Hide note',
          onClick: () => {
            state.inspectorExpandedNotes.delete(wo.id);
            renderInspectorContent(state.inspectorAssetId);
          }
        }));
        box.appendChild(h('div', { className: 'insp-note-box' }, [noteInput, noteActions]));
        if (noteState.focus) {
          noteState.focus = false;
          window.requestAnimationFrame(() => {
            if (noteInput.isConnected) noteInput.focus();
          });
        }
      }
    }

    const odataObj = {
      d: {
        NotificationID: wo.id,
        ExternalERPOrderID: wo.external_erp_order_id || '(pending)',
        IdempotencyKey: wo.idempotency_key,
        NotificationType: wo.notification_type,
        Priority: wo.priority,
        Status: wo.status,
        EquipmentID: wo.asset_id,
        FunctionalLocation: wo.functional_location,
        DamageCode: wo.damage_code,
        ShortText: wo.summary
      }
    };
    box.appendChild(h('details', { className: 'odata-preview' }, [
      h('summary', { text: 'SAP PM OData JSON' }),
      h('pre', { className: 'odata-pre', translate: 'no', text: JSON.stringify(odataObj, null, 2) })
    ]));
    return box;
  }

  async function submitWorkOrderAction(runId, wo, action, useAsync) {
    if (state.busyWOs.has(wo.id)) return;
    const persona = currentPersona();
    const note = (state.woNotes.get(wo.id) || '').trim();
    if ((action === 'reject' || action === 'close') && !note) {
      toast('Enter a brief note before ' + action + 'ing ' + wo.id + '.', 'warn');
      return;
    }

    state.busyWOs.add(wo.id);
    if (state.currentRun) renderDecisionQueue(state.currentRun);
    if (state.inspectorOpen && state.inspectorAssetId) renderInspectorContent(state.inspectorAssetId);

    try {
      const isReplay = action === 'replay_dlq';
      const url = isReplay
        ? '/api/runs/' + encodeURIComponent(runId) + '/workorders/' + encodeURIComponent(wo.id) + '/replay-dlq'
        : '/api/runs/' + encodeURIComponent(runId) + '/workorders/' + encodeURIComponent(wo.id) + '/action';
      const body = isReplay
        ? { actor: persona.actor, role: persona.roleLabel, note, async: Boolean(useAsync) }
        : { action, actor: persona.actor, role: persona.roleLabel, note, async: Boolean(useAsync) };

      const updated = await apiFetch(url, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body)
      });
      state.woNotes.delete(wo.id);
      state.inspectorExpandedNotes.delete(wo.id);
      if (state.expandedNoteWO && state.expandedNoteWO.woId === wo.id) {
        state.expandedNoteWO = null;
      }

      if (updated.status === 'DELIVERING') {
        toast('Delivering ' + wo.id + ' to SAP OData\u2026', 'info');
        if (state.currentRun && state.currentRun.run_id === runId && Array.isArray(state.currentRun.work_orders)) {
          const idx = state.currentRun.work_orders.findIndex((item) => item.id === updated.id);
          if (idx >= 0) state.currentRun.work_orders[idx] = updated;
          renderDecisionQueue(state.currentRun);
          updateNavBadges(state.currentRun);
          if (state.inspectorOpen && state.inspectorAssetId) renderInspectorContent(state.inspectorAssetId);
        }
      } else {
        if (updated.status === 'DISPATCHED') {
          toast('Dispatched ' + wo.id + ' \u2192 ' + (updated.external_erp_order_id || 'SAP PM'), 'ok');
        } else if (updated.status === 'FAILED_DLQ') {
          toast(wo.id + ' moved to DLQ after SAP retries exhausted.', 'crit');
        } else {
          toast(wo.id + ' \u2192 ' + updated.status, 'ok');
        }
        await loadRun(runId);
      }
    } catch (err) {
      toast(err.message || 'Work order action failed', 'crit');
    } finally {
      state.busyWOs.delete(wo.id);
      if (state.currentRun) renderDecisionQueue(state.currentRun);
      if (state.inspectorOpen && state.inspectorAssetId) renderInspectorContent(state.inspectorAssetId);
    }
  }

  function renderUnitsMatrix(run) {
    if (!el.unitsMatrixBody) return;
    clearEl(el.unitsMatrixBody);
    const assets = (run.assets || []).filter(matchesFleetFilters);

    if (assets.length === 0) {
      el.unitsMatrixBody.appendChild(h('tr', null, [
        h('td', { colspan: '7', text: 'No units match the active filter.' })
      ]));
      return;
    }

    for (const s of assets) {
      const tone = severityTone(s.status);
      const scoreTone = s.health_score < 50 ? 'crit' : (s.health_score < 85 ? 'warn' : 'ok');
      const topAlert = highestAlertForAsset(run, s.asset.id);
      const pts = (run.telemetry_series && run.telemetry_series[s.asset.id]) || [];
      const tr = h('tr', {
        className: 'clickable-row',
        onClick: (e) => openInspector(s.asset.id, e.currentTarget)
      }, [
        h('td', null, [
          h('strong', { translate: 'no', text: s.asset.id }),
          '  ',
          h('span', { className: 'meta-text', text: s.asset.name })
        ]),
        h('td', { text: zoneLabel(s.asset.zone) }),
        h('td', null, [h('span', { className: 'status-tag', dataset: { tone }, text: titleCaseStatus(s.status) })]),
        h('td', null, [
          h('div', { className: 'score-cell-wrap' }, [
            h('progress', { className: 'unit-score-bar', max: '100', value: String(s.health_score), dataset: { tone: scoreTone } }),
            h('span', { text: String(s.health_score) })
          ])
        ]),
        h('td', { text: cleanProseUnits(s.worst_alert_summary || s.worst_metric_label || 'Nominal') }),
        h('td', { text: buildCompactUnitReading(s, topAlert, pts) }),
        h('td', { text: String(s.alert_count || 0) })
      ]);
      el.unitsMatrixBody.appendChild(tr);
    }
  }

  /* ==================== FLOATING SLIDE-OVER INSPECTOR SHEET ==================== */

  function applySheetTranslateX(px) {
    if (state.inspectorAnim) {
      state.inspectorAnim.cancel();
    }
    state.inspectorAnim = el.inspectorSheet.animate(
      [{ transform: 'translateX(' + px.toFixed(2) + 'px)' }],
      { duration: 0, fill: 'forwards' }
    );
  }

  const sheetSpring = createSpringDriver(
    (x) => applySheetTranslateX(x),
    (finalX) => {
      if (!state.inspectorOpen && finalX > 40) {
        el.inspectorSheet.classList.add('hidden');
        el.inspectorBackdrop.classList.add('hidden');
        if (state.inspectorOpener && state.inspectorOpener.isConnected && typeof state.inspectorOpener.focus === 'function') {
          state.inspectorOpener.focus();
        }
      }
    }
  );

  function openInspector(assetId, openerEl) {
    if (!state.currentRun) return;
    state.inspectorAssetId = assetId;
    state.inspectorHoverIdx = -1;
    state.inspectorOpener = openerEl || document.activeElement;
    state.inspectorOpen = true;
    const hasWO = (state.currentRun.work_orders || []).some((w) => w.asset_id === assetId);
    state.inspectorSection = hasWO ? 'wo' : 'alerts';

    el.inspectorBackdrop.classList.remove('hidden');
    el.inspectorSheet.classList.remove('hidden');
    renderInspectorContent(assetId);

    const w = Math.max(360, el.inspectorSheet.getBoundingClientRect().width || 560) + 32;
    sheetSpring.setImmediate(w);
    sheetSpring.animateTo(0, { damping: 1.0, response: 0.34 });
    el.inspectorSheet.focus();
    window.requestAnimationFrame(() => drawInspectorChart());
  }

  function switchInspectorSection(nextSec) {
    state.inspectorSection = nextSec === 'alerts' ? 'alerts' : 'wo';
    for (const btn of el.inspectorSectionTabs) {
      const active = btn.dataset.inspTab === state.inspectorSection;
      btn.classList.toggle('is-active', active);
      btn.setAttribute('aria-selected', active ? 'true' : 'false');
    }
    el.inspectorWoList.classList.toggle('hidden', state.inspectorSection !== 'wo');
    el.inspectorAlertsList.classList.toggle('hidden', state.inspectorSection !== 'alerts');
  }

  function closeInspector(releaseVelocity) {
    if (!state.inspectorOpen) return;
    state.inspectorOpen = false;
    const w = Math.max(360, el.inspectorSheet.getBoundingClientRect().width || 560) + 32;
    sheetSpring.animateTo(w, {
      damping: releaseVelocity ? 0.88 : 1.0,
      response: 0.30,
      velocity: releaseVelocity || 0
    });
  }

  function setupInspectorDrag() {
    let dragging = false;
    let startX = 0;
    let originX = 0;
    let samples = [];

    el.inspectorDragHandle.addEventListener('pointerdown', (e) => {
      if (!state.inspectorOpen) return;
      dragging = true;
      sheetSpring.stop();
      startX = e.clientX;
      originX = sheetSpring.value;
      samples = [{ x: e.clientX, t: performance.now() }];
      el.inspectorDragHandle.setPointerCapture(e.pointerId);
    });

    el.inspectorDragHandle.addEventListener('pointermove', (e) => {
      if (!dragging) return;
      const dx = e.clientX - startX;
      const raw = originX + dx;
      const width = Math.max(320, el.inspectorSheet.getBoundingClientRect().width || 560);
      const next = raw < 0 ? rubberband(raw, width * 0.45, 0.55) : raw;
      sheetSpring.setImmediate(next);

      const now = performance.now();
      samples.push({ x: e.clientX, t: now });
      while (samples.length > 2 && now - samples[0].t > 90) {
        samples.shift();
      }
    });

    function finishDrag(e) {
      if (!dragging) return;
      dragging = false;
      try {
        el.inspectorDragHandle.releasePointerCapture(e.pointerId);
      } catch (_err) {
        // ignore
      }
      const width = Math.max(320, el.inspectorSheet.getBoundingClientRect().width || 560);
      let vx = 0;
      if (samples.length >= 2) {
        const first = samples[0];
        const last = samples[samples.length - 1];
        const dt = Math.max(0.008, (last.t - first.t) / 1000);
        vx = (last.x - first.x) / dt;
      }
      const projected = sheetSpring.value + projectMomentum(vx, 0.998);
      if (projected > width * 0.36) {
        closeInspector(vx);
      } else {
        sheetSpring.animateTo(0, { damping: 0.82, response: 0.32, velocity: vx });
      }
    }

    el.inspectorDragHandle.addEventListener('pointerup', finishDrag);
    el.inspectorDragHandle.addEventListener('pointercancel', finishDrag);
  }

  function humanizeEvidence(k, v) {
    const key = String(k || '').toLowerCase();
    const num = Number(v);
    const fmt = (maxDec) => {
      if (!Number.isFinite(num)) return cleanProseUnits(v);
      return Number(num.toFixed(maxDec)).toString();
    };
    switch (key) {
      case 'latest_vibration_mms': return 'Vib Latest: ' + fmt(2) + ' mm/s';
      case 'vibration_ewma_mms':
      case 'vibration_ewma': return 'Vib EWMA: ' + fmt(2) + ' mm/s';
      case 'vibration_slope_mms_per_sample':
      case 'vibration_slope':
      case 'slope_mms_per_sample': return 'Vib Slope: ' + fmt(2) + ' mm/s/tick';
      case 'vibration_mms':
      case 'vibration_rms_mms': return 'Vibration: ' + fmt(2) + ' mm/s';
      case 'coolant_temp_c': return 'Coolant: ' + fmt(1) + '\u00B0C';
      case 'consecutive_high_readings':
      case 'consecutive_high': return 'Consecutive High: ' + fmt(0);
      case 'fatigue_score': return 'Fatigue: ' + fmt(0) + ' pts';
      case 'so2_offgas_ppm':
      case 'so2_ppm': return 'SO\u2082: ' + fmt(0) + ' ppm';
      case 'matte_temp_c': return 'Matte: ' + fmt(0) + '\u00B0C';
      case 'oil_pressure_kpa': return 'Oil: ' + fmt(0) + ' kPa';
      case 'tire_tkph': return 'TKPH: ' + fmt(0);
      case 'specific_energy_kwh_per_t': return 'SAG Energy: ' + fmt(1) + ' kWh/t';
      case 'speed_kmh': return 'Speed: ' + fmt(1) + ' km/h';
      case 'gap_seconds': return 'Gap: ' + fmt(0) + ' s';
      case 'skew_seconds': return 'Clock Skew: ' + fmt(0) + ' s';
      default: {
        const pretty = key.replace(/_/g, ' ').replace(/\b\w/g, (ch) => ch.toUpperCase());
        return pretty + ': ' + (Number.isFinite(num) ? fmt(2) : cleanProseUnits(v));
      }
    }
  }

  function renderInspectorContent(assetId) {
    const run = state.currentRun;
    if (!run) return;
    const summary = findAssetSummary(run, assetId);
    const asset = summary ? summary.asset : { id: assetId, name: assetId, zone: '', model: '', functional_location: '' };

    el.inspectorTitle.textContent = asset.name || asset.id;
    const status = summary ? summary.status : 'HEALTHY';
    const score = summary ? summary.health_score : 100;
    el.inspectorStatus.textContent = titleCaseStatus(status);
    el.inspectorStatus.dataset.tone = severityTone(status);
    el.inspectorMeta.textContent = [
      asset.id,
      zoneLabel(asset.zone),
      asset.model,
      asset.functional_location
    ].filter(Boolean).join(', ');
    el.inspectorScorePill.textContent = score + '/100';
    el.inspectorPeakBanner.classList.add('hidden');

    const topAlert = highestAlertForAsset(run, assetId);
    if (el.inspectorSopBox && el.inspectorSopRule && el.inspectorSopText) {
      const sopText = (status !== 'HEALTHY' && topAlert)
        ? getRuleGuidance(topAlert.rule_id, topAlert.recommended_action)
        : '';
      if (sopText) {
        el.inspectorSopBox.dataset.tone = severityTone(topAlert.severity);
        el.inspectorSopRule.textContent = topAlert.rule_id || '';
        el.inspectorSopText.textContent = sopText;
        el.inspectorSopBox.classList.remove('hidden');
      } else {
        el.inspectorSopBox.classList.add('hidden');
      }
    }
    const points = (run.telemetry_series && run.telemetry_series[assetId]) || [];
    const available = METRIC_DEFS.filter((m) => points.some((p) => p[m.key] !== undefined && p[m.key] !== null));
    if (!available.some((m) => m.key === state.inspectorMetricKey)) {
      state.inspectorMetricKey = pickDefaultInspectorMetric(summary, available, topAlert);
    }

    const activeDef = METRIC_DEFS.find((m) => m.key === state.inspectorMetricKey) || null;
    const vals = [];
    if (activeDef) {
      for (let i = 0; i < points.length; i++) {
        const v = points[i][activeDef.key];
        if (v !== undefined && v !== null) vals.push(Number(v));
      }
    }
    if (activeDef && vals.length > 0) {
      let ext = vals[0];
      if (activeDef.limitDir === 'low') ext = Math.min(...vals);
      else if (activeDef.limitDir === 'band' && activeDef.limitLow !== undefined) {
        const mid = (activeDef.limit + activeDef.limitLow) / 2;
        for (const v of vals) if (Math.abs(v - mid) > Math.abs(ext - mid)) ext = v;
      } else {
        ext = Math.max(...vals);
      }
      const latest = vals[vals.length - 1];
      const breached = (activeDef.limitDir === 'high' && ext >= activeDef.limit) ||
        (activeDef.limitDir === 'low' && ext <= activeDef.limit) ||
        (activeDef.limitDir === 'band' && (ext > activeDef.limit || ext < activeDef.limitLow));

      el.inspKpiPeak.textContent = joinValUnit(fmtMetricNum(ext, activeDef.unit), activeDef.unit);
      el.inspKpiPeak.dataset.tone = breached ? (status === 'CRITICAL' ? 'crit' : 'warn') : '';
      el.inspKpiLatest.textContent = joinValUnit(fmtMetricNum(latest, activeDef.unit), activeDef.unit);
      el.inspKpiLatest.dataset.tone = '';
      if (activeDef.limitDir === 'band') {
        el.inspKpiLimit.textContent = activeDef.limitLow + '–' + activeDef.limit + ' ' + activeDef.unit;
      } else if (activeDef.limit !== null && activeDef.limit !== undefined) {
        el.inspKpiLimit.textContent = (activeDef.limitDir === 'low' ? '\u2265 ' : '\u2264 ') + joinValUnit(String(activeDef.limit), activeDef.unit);
      } else {
        el.inspKpiLimit.textContent = 'Reference';
      }
    } else {
      el.inspKpiPeak.textContent = buildCompactUnitReading(summary || { status, health_score: score }, topAlert, points);
      el.inspKpiPeak.dataset.tone = status === 'CRITICAL' ? 'crit' : (status !== 'HEALTHY' ? 'warn' : '');
      el.inspKpiLatest.textContent = topAlert ? topAlert.rule_id : 'Nominal';
      el.inspKpiLatest.dataset.tone = '';
      el.inspKpiLimit.textContent = topAlert ? alertLimitCaption(topAlert) : '--';
    }
    el.inspKpiHealth.textContent = score + '/100';
    el.inspKpiHealth.dataset.tone = score < 50 ? 'crit' : (score < 85 ? 'warn' : 'ok');

    clearEl(el.inspectorMetricTabs);
    for (const m of available) {
      el.inspectorMetricTabs.appendChild(h('button', {
        type: 'button',
        className: 'metric-tab-btn' + (m.key === state.inspectorMetricKey ? ' is-active' : ''),
        text: m.label,
        onClick: () => {
          state.inspectorMetricKey = m.key;
          state.inspectorHoverIdx = -1;
          renderInspectorContent(assetId);
        }
      }));
    }

    drawInspectorChart();

    clearEl(el.inspectorAlertsList);
    const alerts = (run.alerts || []).filter((a) => a.asset_id === assetId);
    if (alerts.length === 0) {
      el.inspectorAlertsList.appendChild(h('div', { className: 'empty-state', text: 'No active alerts on this unit.' }));
    } else {
      for (const a of alerts) {
        const chips = h('div', { className: 'evidence-chips' });
        if (a.evidence) {
          for (const [k, v] of Object.entries(a.evidence)) {
            chips.appendChild(h('span', { className: 'evidence-chip', text: humanizeEvidence(k, v) }));
          }
        }
        el.inspectorAlertsList.appendChild(h('div', { className: 'sheet-item', dataset: { tone: severityTone(a.severity) } }, [
          h('div', { className: 'sheet-item-head' }, [
            h('span', { className: 'status-tag', dataset: { tone: severityTone(a.severity) } }, [
              h('span', { className: 'mono-inline', translate: 'no', text: a.rule_id }),
              ' ' + titleCaseStatus(a.severity)
            ]),
            h('span', { className: 'meta-text', text: fmtTimeUTC(a.timestamp) + ' UTC' })
          ]),
          h('strong', { text: cleanProseUnits(a.rule_title) + ' — ' + conciseSymptomLine(a, null) }),
          a.recommended_action ? h('p', { className: 'sheet-item-next', text: cleanProseUnits(a.recommended_action) }) : null,
          chips.childNodes.length ? chips : null
        ]));
      }
    }

    clearEl(el.inspectorWoList);
    const orders = (run.work_orders || []).filter((w) => w.asset_id === assetId);
    if (orders.length === 0) {
      el.inspectorWoList.appendChild(h('div', { className: 'empty-state', text: 'No SAP PM work orders.' }));
    } else {
      for (const wo of orders) {
        el.inspectorWoList.appendChild(buildInspectorWorkOrderControls(run.run_id, wo));
      }
    }

    if (el.inspTabWo) el.inspTabWo.textContent = 'Work Orders (' + orders.length + ')';
    if (el.inspTabAlerts) el.inspTabAlerts.textContent = 'Alerts (' + alerts.length + ')';
    switchInspectorSection(state.inspectorSection);
  }

  function pickDefaultInspectorMetric(summary, available, topAlert) {
    if (!available.length) return '';
    if (topAlert) {
      const alertKey = metricKeyForAlert(topAlert);
      if (alertKey && available.some((m) => m.key === alertKey)) return alertKey;
    }
    const worst = [
      summary && summary.worst_alert_summary ? summary.worst_alert_summary : '',
      summary && summary.worst_metric_label ? summary.worst_metric_label : ''
    ].join(' ').toLowerCase();
    if (worst.includes('coolant') && available.some((m) => m.key === 'coolant_temp_c')) return 'coolant_temp_c';
    if (worst.includes('so2') && available.some((m) => m.key === 'so2_ppm')) return 'so2_ppm';
    if (worst.includes('matte') && available.some((m) => m.key === 'matte_temp_c')) return 'matte_temp_c';
    if (worst.includes('oil') && available.some((m) => m.key === 'oil_pressure_kpa')) return 'oil_pressure_kpa';
    if (worst.includes('tkph') && available.some((m) => m.key === 'tire_tkph')) return 'tire_tkph';
    if (worst.includes('vib') && available.some((m) => m.key === 'vibration_mms')) return 'vibration_mms';
    if (worst.includes('energy') && available.some((m) => m.key === 'specific_energy_kwh_per_t')) return 'specific_energy_kwh_per_t';
    if ((worst.includes('fatigue') || worst.includes('micro-sleep') || worst.includes('microsleep')) && available.some((m) => m.key === 'fatigue_score')) return 'fatigue_score';
    if ((worst.includes('overspeed') || worst.includes('km/h')) && available.some((m) => m.key === 'speed_kmh')) return 'speed_kmh';
    return available[0].key;
  }

  /* ---- Upgraded 30-Tick Forensic Chart (0.06 Soft Breach Tint, Right-Edge Pill, Haloed Peak) ---- */
  function drawInspectorChart() {
    if (!state.inspectorOpen || !state.currentRun) return;
    const canvas = el.inspectorChartCanvas;
    const { ctx, width, height } = setupHiDPICanvas(canvas);
    ctx.clearRect(0, 0, width, height);

    const p = palette();
    const points = (state.currentRun.telemetry_series && state.currentRun.telemetry_series[state.inspectorAssetId]) || [];
    const def = METRIC_DEFS.find((m) => m.key === state.inspectorMetricKey);

    if (!def || points.length === 0) {
      ctx.fillStyle = p.muted;
      ctx.font = sansFont(500, 12.5);
      ctx.textAlign = 'center';
      ctx.fillText('No per-tick time series recorded.', width / 2, height / 2);
      return;
    }

    const vals = [];
    const ewmaVals = [];
    for (let i = 0; i < points.length; i++) {
      const v = points[i][def.key];
      if (v !== undefined && v !== null) {
        vals.push({ i, v: Number(v), ts: points[i].timestamp });
      }
      if (def.ewmaKey && points[i][def.ewmaKey] !== undefined && points[i][def.ewmaKey] !== null) {
        ewmaVals.push({ i, v: Number(points[i][def.ewmaKey]) });
      }
    }
    if (vals.length === 0) return;

    let rawMin = Math.min(...vals.map((pt) => pt.v));
    let rawMax = Math.max(...vals.map((pt) => pt.v));
    if (def.limit !== null && def.limit !== undefined) {
      rawMin = Math.min(rawMin, def.limit);
      rawMax = Math.max(rawMax, def.limit);
    }
    if (def.limitLow !== undefined) {
      rawMin = Math.min(rawMin, def.limitLow);
    }
    const rawSpan = Math.max(1, rawMax - rawMin);
    const scale = computeNiceTicks(rawMin - rawSpan * 0.08, rawMax + rawSpan * 0.14, 4);
    const minV = scale.minVal;
    const maxV = scale.maxVal;

    const padL = 46;
    const padR = 14;
    const padT = 18;
    const padB = 24;
    const plotW = width - padL - padR;
    const plotH = height - padT - padB;
    const maxIdx = Math.max(1, points.length - 1);

    const xOf = (idx) => padL + (idx / maxIdx) * plotW;
    const yOf = (v) => padT + (1 - (v - minV) / Math.max(0.01, maxV - minV)) * plotH;

    // Ultra-soft 0.06 breach zone tint
    ctx.save();
    ctx.fillStyle = p.critSoftWash;
    if (def.limitDir === 'high' && def.limit !== null) {
      const ly = Math.max(padT, Math.min(padT + plotH, yOf(def.limit)));
      if (ly > padT) ctx.fillRect(padL, padT, plotW, ly - padT);
    } else if (def.limitDir === 'low' && def.limit !== null) {
      const ly = Math.max(padT, Math.min(padT + plotH, yOf(def.limit)));
      if (ly < padT + plotH) ctx.fillRect(padL, ly, plotW, padT + plotH - ly);
    } else if (def.limitDir === 'band') {
      const lyHi = Math.max(padT, Math.min(padT + plotH, yOf(def.limit)));
      const lyLo = Math.max(padT, Math.min(padT + plotH, yOf(def.limitLow)));
      if (lyHi > padT) ctx.fillRect(padL, padT, plotW, lyHi - padT);
      if (lyLo < padT + plotH) ctx.fillRect(padL, lyLo, plotW, padT + plotH - lyLo);
    }
    ctx.restore();

    // Y-axis gridlines
    ctx.strokeStyle = p.gridLine;
    ctx.lineWidth = 1;
    ctx.font = sansFont(500, 10.5);
    ctx.fillStyle = p.muted;
    ctx.textAlign = 'right';
    for (const gv of scale.ticks) {
      const gy = snap(yOf(gv));
      if (gy < padT - 1 || gy > padT + plotH + 1) continue;
      ctx.beginPath();
      ctx.moveTo(padL, gy);
      ctx.lineTo(width - padR, gy);
      ctx.stroke();
      const lbl = Math.abs(scale.step) >= 1 ? String(Math.round(gv)) : gv.toFixed(1);
      ctx.fillText(lbl, padL - 7, gy + 3.5);
    }

    // X-axis ticks
    const xTicks = points.length >= 25
      ? [0, 9, 19, points.length - 1]
      : [0, Math.floor((points.length - 1) * 0.5), points.length - 1];
    ctx.fillStyle = p.muted;
    ctx.textAlign = 'center';
    const seenX = new Set();
    for (const ti of xTicks) {
      if (seenX.has(ti) || ti < 0 || ti >= points.length) continue;
      seenX.add(ti);
      const tx = xOf(ti);
      ctx.fillText('#' + (ti + 1), Math.max(padL + 10, Math.min(width - padR - 10, tx)), height - 6);
    }

    // Threshold dashed lines with right-edge pill tag
    const limitPillRects = [];
    const drawLimitLine = (lim, lbl) => {
      const ly = snap(yOf(lim));
      ctx.save();
      ctx.strokeStyle = p.crit;
      ctx.globalAlpha = 0.65;
      ctx.lineWidth = 1.1;
      ctx.setLineDash([4, 3.5]);
      ctx.beginPath();
      ctx.moveTo(padL, ly);
      ctx.lineTo(width - padR, ly);
      ctx.stroke();
      ctx.restore();

      ctx.font = sansFont(600, 10);
      const pw = Math.ceil(ctx.measureText(lbl).width) + 12;
      const ph = 16;
      const px = width - padR - pw - 2;
      const py = Math.max(padT + 2, Math.min(height - padB - ph - 2, ly - ph - 3));
      ctx.fillStyle = p.surface;
      ctx.strokeStyle = p.hairlineStrong;
      ctx.lineWidth = 1;
      roundRectPath(ctx, snap(px), snap(py), pw, ph, 8);
      ctx.fill();
      ctx.stroke();

      ctx.fillStyle = p.crit;
      ctx.textAlign = 'center';
      ctx.fillText(lbl, px + pw * 0.5, py + 11.5);
      limitPillRects.push({ x: px, y: py, w: pw, h: ph });
    };
    if (def.limit !== null && def.limit !== undefined) {
      drawLimitLine(def.limit, 'Limit ' + joinValUnit(String(def.limit), def.unit));
    }
    if (def.limitLow !== undefined) {
      drawLimitLine(def.limitLow, 'Min ' + joinValUnit(String(def.limitLow), def.unit));
    }

    // EWMA overlay
    if (ewmaVals.length > 1) {
      ctx.save();
      ctx.strokeStyle = p.steel;
      ctx.lineWidth = 1.5;
      ctx.setLineDash([4, 3]);
      ctx.beginPath();
      ewmaVals.forEach((pt, idx) => {
        const px = xOf(pt.i);
        const py = yOf(pt.v);
        if (idx === 0) ctx.moveTo(px, py);
        else ctx.lineTo(px, py);
      });
      ctx.stroke();
      ctx.restore();
    }

    // Primary area + crisp 2px curve
    const lineCol = readCssVar('--' + def.colorKey, p.copper);
    const areaGrad = ctx.createLinearGradient(0, padT, 0, height - padB);
    areaGrad.addColorStop(0, def.colorKey === 'crit' ? p.critTint : (def.colorKey === 'warn' ? p.warnTint : (def.colorKey === 'ok' ? p.okTint : p.copperTint)));
    areaGrad.addColorStop(1, 'rgba(0,0,0,0)');
    ctx.fillStyle = areaGrad;
    ctx.beginPath();
    vals.forEach((pt, idx) => {
      const px = xOf(pt.i);
      const py = yOf(pt.v);
      if (idx === 0) {
        ctx.moveTo(px, height - padB);
        ctx.lineTo(px, py);
      } else {
        ctx.lineTo(px, py);
      }
    });
    ctx.lineTo(xOf(vals[vals.length - 1].i), height - padB);
    ctx.closePath();
    ctx.fill();

    ctx.strokeStyle = lineCol;
    ctx.lineWidth = 2;
    ctx.lineJoin = 'round';
    ctx.lineCap = 'round';
    ctx.beginPath();
    vals.forEach((pt, idx) => {
      const px = xOf(pt.i);
      const py = yOf(pt.v);
      if (idx === 0) ctx.moveTo(px, py);
      else ctx.lineTo(px, py);
    });
    ctx.stroke();

    // Extreme point + Clean Haloed Peak Dot + Non-Colliding Peak Pill
    let extreme = vals[0];
    if (def.limitDir === 'band' && def.limit !== null && def.limitLow !== undefined) {
      const mid = (def.limit + def.limitLow) / 2;
      let maxDev = Math.abs(extreme.v - mid);
      for (const pt of vals) {
        const dev = Math.abs(pt.v - mid);
        if (dev > maxDev || (dev === maxDev && pt.v > extreme.v)) {
          extreme = pt;
          maxDev = dev;
        }
      }
    } else if (def.limitDir === 'low') {
      for (const pt of vals) if (pt.v < extreme.v) extreme = pt;
    } else {
      for (const pt of vals) if (pt.v > extreme.v) extreme = pt;
    }

    const exX = xOf(extreme.i);
    const exY = yOf(extreme.v);
    ctx.fillStyle = p.surface;
    ctx.beginPath();
    ctx.arc(exX, exY, 5.5, 0, Math.PI * 2);
    ctx.fill();
    ctx.fillStyle = lineCol;
    ctx.beginPath();
    ctx.arc(exX, exY, 3.4, 0, Math.PI * 2);
    ctx.fill();

    const tagTxt = '#' + (extreme.i + 1) + '  ' + joinValUnit(fmtMetricNum(extreme.v, def.unit), def.unit);
    ctx.font = sansFont(600, 10.5);
    const tagW = Math.ceil(ctx.measureText(tagTxt).width) + 12;
    const tagH = 18;
    let tagX = exX > padL + plotW * 0.52 ? (exX - tagW - 10) : (exX + 10);
    tagX = Math.max(padL + 3, Math.min(width - padR - tagW - 3, tagX));
    let tagY = Math.max(padT + 2, Math.min(height - padB - tagH - 2, exY - tagH * 0.5));

    for (const lp of limitPillRects) {
      const overlaps = !(tagX + tagW + 4 < lp.x || lp.x + lp.w + 4 < tagX || tagY + tagH + 4 < lp.y || lp.y + lp.h + 4 < tagY);
      if (overlaps) {
        tagX = Math.max(padL + 3, lp.x - tagW - 8);
      }
    }

    ctx.fillStyle = p.surface;
    ctx.strokeStyle = p.hairlineStrong;
    ctx.lineWidth = 1;
    roundRectPath(ctx, snap(tagX), snap(tagY), tagW, tagH, 9);
    ctx.fill();
    ctx.stroke();
    ctx.fillStyle = p.ink;
    ctx.textAlign = 'center';
    ctx.fillText(tagTxt, tagX + tagW * 0.5, tagY + 12.5);

    // Hover crosshair
    if (state.inspectorHoverIdx >= 0 && state.inspectorHoverIdx < vals.length) {
      const hp = vals[state.inspectorHoverIdx];
      const hx = snap(xOf(hp.i));
      const hy = yOf(hp.v);
      ctx.save();
      ctx.strokeStyle = p.ink;
      ctx.globalAlpha = 0.35;
      ctx.lineWidth = 1;
      ctx.beginPath();
      ctx.moveTo(hx, padT);
      ctx.lineTo(hx, height - padB);
      ctx.stroke();
      ctx.restore();

      ctx.fillStyle = p.surface;
      ctx.beginPath();
      ctx.arc(hx, hy, 5, 0, Math.PI * 2);
      ctx.fill();
      ctx.fillStyle = p.ink;
      ctx.beginPath();
      ctx.arc(hx, hy, 3.2, 0, Math.PI * 2);
      ctx.fill();

      el.inspectorHoverReadout.textContent = 'Tick #' + (hp.i + 1) + ' (' + fmtTimeUTC(hp.ts) + '): ' + joinValUnit(hp.v.toFixed(2), def.unit);
    } else {
      const extremeLabel = def.limitDir === 'band' ? 'Extreme: ' : (def.limitDir === 'low' ? 'Min: ' : 'Peak: ');
      el.inspectorHoverReadout.textContent = extremeLabel + joinValUnit(extreme.v.toFixed(2), def.unit) + ' at #' + (extreme.i + 1);
    }
  }

  function setupInspectorChartHover() {
    el.inspectorChartCanvas.addEventListener('pointermove', (e) => {
      if (!state.inspectorOpen || !state.currentRun) return;
      const points = (state.currentRun.telemetry_series && state.currentRun.telemetry_series[state.inspectorAssetId]) || [];
      const def = METRIC_DEFS.find((m) => m.key === state.inspectorMetricKey);
      if (!def || !points.length) return;
      const vals = [];
      for (let i = 0; i < points.length; i++) {
        const v = points[i][def.key];
        if (v !== undefined && v !== null) vals.push({ i, v: Number(v) });
      }
      if (!vals.length) return;
      const rect = el.inspectorChartCanvas.getBoundingClientRect();
      const frac = Math.max(0, Math.min(1, (e.clientX - rect.left - 46) / Math.max(1, rect.width - 60)));
      const denom = Math.max(1, points.length - 1);
      let bestIdx = 0;
      let bestDist = Infinity;
      for (let k = 0; k < vals.length; k++) {
        const dist = Math.abs(vals[k].i / denom - frac);
        if (dist < bestDist) {
          bestDist = dist;
          bestIdx = k;
        }
      }
      state.inspectorHoverIdx = bestIdx;
      drawInspectorChart();
    });
    el.inspectorChartCanvas.addEventListener('pointerleave', () => {
      state.inspectorHoverIdx = -1;
      drawInspectorChart();
    });
  }

  /* ==================== WORKSPACE 3: LIVE LAB ==================== */

  function connectLiveSSE() {
    if (state.liveSource) {
      state.liveSource.close();
      state.liveSource = null;
    }
    const es = new EventSource('/api/live/stream');
    state.liveSource = es;

    const handleLiveEv = (e) => {
      let data = null;
      try {
        data = JSON.parse(e.data);
      } catch (_err) {
        return;
      }
      if (e.type === 'state') {
        applyLiveState(data);
        return;
      }
      pushLiveFeedEvent(data);
      if (e.type === 'tick' && data && data.data) {
        ingestLiveTickVisual(data.data);
      }
      if (e.type === 'sim_state' || e.type === 'chaos_state' || e.type === 'wal_flushed' || e.type === 'torn_wal_recovered' || e.type === 'sap_retry') {
        scheduleRefreshLiveState(150);
      }
      if (e.type === 'burst' && !(state.liveState && state.liveState.live_sim_running)) {
        scheduleRefreshLiveState(200);
      }
      if (e.type === 'sap_delivered' || e.type === 'sap_dlq') {
        scheduleRefreshLiveState(120);
        if (state.currentRunId && data && data.data && data.data.run_id === state.currentRunId) {
          loadRun(state.currentRunId).catch(() => {});
        }
      }
      if (e.type === 'alert' || e.type === 'wal_flushed' || e.type === 'burst') {
        scheduleSyncRunsSelector();
        if (state.currentRunId === 'live-gateway') {
          scheduleSoftRefreshLiveRun();
        }
      }
    };

    const types = ['state', 'tick', 'burst', 'alert', 'workorder', 'wal_buffered', 'wal_flushed', 'torn_wal_recovered', 'sap_retry', 'sap_delivered', 'sap_dlq', 'chaos_state', 'sim_state'];
    for (const t of types) {
      es.addEventListener(t, handleLiveEv);
    }
  }

  function scheduleRefreshLiveState(delayMs) {
    if (state.liveStateTimer) return;
    state.liveStateTimer = window.setTimeout(() => {
      state.liveStateTimer = 0;
      refreshLiveState();
    }, delayMs || 150);
  }

  async function refreshLiveState() {
    try {
      const st = await apiFetch('/api/live/state');
      applyLiveState(st);
    } catch (_err) {
      // ignore in test-only builds
    }
  }

  function applyLiveState(st) {
    if (!st) return;
    state.liveState = st;
    const running = Boolean(st.live_sim_running);

    el.liveNavDot.classList.toggle('is-live', running);
    el.liveNavDot.classList.toggle('hidden', !running);
    if (el.liveSandboxPill) {
      el.liveSandboxPill.classList.toggle('hidden', running);
    }
    el.liveStatusPill.textContent = running ? ('Live — ' + scenarioLabel(st.live_sim_scenario)) : 'Standby';
    el.liveStatusPill.dataset.tone = running ? 'ok' : 'muted';
    el.btnLiveToggle.textContent = running ? 'Stop Stream' : 'Start Live \u25B6';
    el.btnLiveToggle.className = running ? 'btn btn-danger-soft btn-sm' : 'btn btn-primary btn-sm';

    el.liveStatTick.textContent = String(st.live_sim_tick || 0);
    el.liveStatWal.textContent = fmtBytes(st.wal_bytes || 0);
    el.liveStatBuffered.textContent = String(st.edge_buffered || 0);
    el.liveStatAccepted.textContent = String(st.hq_accepted || 0);
    el.liveStatDups.textContent = String(st.duplicates_dropped || 0);
    if (el.liveStatFixes) {
      el.liveStatFixes.textContent = String(st.corrupt_truncated || 0);
    }
    el.liveStatSap.textContent = (st.sap_delivered || 0) + ' / ' + (st.sap_dlq || 0);

    el.btnOpenLiveRun.classList.toggle('hidden', !st.active_run_id);

    el.chaosLteLed.dataset.tone = st.lte_cut ? 'crit' : 'ok';
    el.chaosLteBadge.textContent = st.lte_cut
      ? ('Buffering' + ((st.edge_buffered || 0) > 0 ? (' (' + st.edge_buffered + ')') : ''))
      : 'Online';
    el.chaosLteBadge.dataset.tone = st.lte_cut ? 'crit' : 'ok';
    el.btnChaosLte.textContent = st.lte_cut ? 'Restore LTE' : 'Cut LTE';

    if ((st.corrupt_truncated || 0) > 0) {
      el.chaosWalLed.dataset.tone = 'ok';
      el.chaosWalBadge.textContent = 'Recovered (' + st.corrupt_truncated + ')';
      el.chaosWalBadge.dataset.tone = 'ok';
    }

    el.chaosSapLed.dataset.tone = st.sap_outage ? 'crit' : 'ok';
    el.chaosSapBadge.textContent = st.sap_outage
      ? ('503 Down' + ((st.sap_dlq || 0) > 0 ? (' (' + st.sap_dlq + ' DLQ)') : ''))
      : 'Online';
    el.chaosSapBadge.dataset.tone = st.sap_outage ? 'crit' : 'ok';
    el.btnChaosSap.textContent = st.sap_outage ? 'Restore SAP' : 'Simulate 503';

    if (Array.isArray(st.recent_events) && state.liveFeed.length === 0 && st.recent_events.length > 0) {
      state.liveFeed = st.recent_events.slice().reverse().slice(0, 40);
      renderLiveFeed();
    } else if (state.liveFeed.length === 0) {
      renderLiveFeed();
    }
  }

  function pushLiveFeedEvent(ev) {
    if (!ev || !ev.headline) return;
    state.liveFeed.unshift(ev);
    if (state.liveFeed.length > 45) state.liveFeed.pop();
    renderLiveFeed();
  }

  function renderLiveFeed() {
    clearEl(el.liveEventFeed);
    if (state.liveFeed.length === 0) {
      el.liveEventFeed.appendChild(h('div', { className: 'empty-state', text: 'Standby — start the live stream or trigger a Chaos control.' }));
      return;
    }
    for (const ev of state.liveFeed) {
      const tone = (ev.type === 'alert' || ev.type === 'sap_dlq')
        ? 'crit'
        : (ev.type === 'wal_buffered' || ev.type === 'sap_retry' || ev.type === 'torn_wal_recovered'
          ? 'warn'
          : (ev.type === 'sap_delivered' || ev.type === 'wal_flushed' ? 'ok' : 'info'));
      el.liveEventFeed.appendChild(h('div', { className: 'feed-row', title: formatLiveHeadline(ev.detail || ev.headline) }, [
        h('span', { className: 'feed-time', text: fmtTimeUTC(ev.timestamp) }),
        h('span', { className: 'feed-dot', dataset: { tone }, 'aria-hidden': 'true' }),
        h('span', { className: 'feed-text', text: formatLiveHeadline(ev.headline) })
      ]));
    }
  }

  function ingestLiveTickVisual(d) {
    if (d.tick !== undefined) el.liveStatTick.textContent = String(d.tick);
    if (d.wal_bytes !== undefined) el.liveStatWal.textContent = fmtBytes(d.wal_bytes);
    if (d.edge_buffered !== undefined) el.liveStatBuffered.textContent = String(d.edge_buffered);
    if (d.hq_accepted !== undefined) el.liveStatAccepted.textContent = String(d.hq_accepted);
    if (d.duplicates_dropped !== undefined) el.liveStatDups.textContent = String(d.duplicates_dropped);

    const readings = d.latest_readings || {};
    const ht3 = readings['HT-793-03'] || {};
    const og1 = readings['SM-OG-01'] || {};
    const ff1 = readings['SM-FF-01'] || {};
    state.liveSeries.push({
      tick: d.tick || state.liveSeries.length + 1,
      coolant: Number(ht3.coolant_temp_c || 85),
      vib: Number(ht3.vibration_rms_mms || 2.4),
      so2: Number(og1.so2_offgas_ppm || 65),
      matte: Number(ff1.matte_temp_c || 1245)
    });
    if (state.liveSeries.length > 40) state.liveSeries.shift();
    if (state.tab === 'live' && !state.liveFrozen) {
      drawLiveOscilloscope();
    }
  }

  function toggleLiveFreeze() {
    state.liveFrozen = !state.liveFrozen;
    if (state.liveFrozen) {
      state.liveFrozenSeries = state.liveSeries.slice();
      el.btnLiveFreeze.textContent = 'Resume';
      el.btnLiveFreeze.className = 'btn btn-danger-soft btn-xs';
    } else {
      state.liveFrozenSeries = [];
      el.btnLiveFreeze.textContent = 'Freeze';
      el.btnLiveFreeze.className = 'btn btn-ghost btn-xs';
    }
    drawLiveOscilloscope();
  }

  /* ---- Upgraded 4-Lane Calibrated Oscilloscope (Light & Dark Parity, Sentence-Case Sans) ---- */
  function drawLiveOscilloscope() {
    if (!el.liveOscCanvas) return;
    const { ctx, width, height } = setupHiDPICanvas(el.liveOscCanvas);
    ctx.clearRect(0, 0, width, height);

    const p = palette();
    const series = state.liveFrozen ? state.liveFrozenSeries : state.liveSeries;
    const WINDOW_TICKS = 40;

    const padL = 10;
    const padR = 96;
    const padT = 8;
    const padB = 22;
    const plotW = Math.max(60, width - padL - padR);
    const lanes = [
      { key: 'coolant', title: 'Coolant', asset: 'HT-793-03', unit: '°C', dec: 1, min: 65, max: 125, limHi: 108, limShort: 'Limit 108°C', col: p.critSolid },
      { key: 'so2', title: 'SO2 Off-Gas', asset: 'SM-OG-01', unit: 'ppm', dec: 0, min: 0, max: 380, limHi: 250, limShort: 'Limit 250 ppm', col: p.warnSolid },
      { key: 'matte', title: 'Matte Temp', asset: 'SM-FF-01', unit: '°C', dec: 0, min: 1140, max: 1360, limLo: 1180, limHi: 1310, limShort: '1180–1310°C', col: p.copper },
      { key: 'vib', title: 'Vibration', asset: 'HT-793-03', unit: 'mm/s', dec: 2, min: 0, max: 11, limHi: 7.5, limShort: 'Limit 7.5 mm/s', col: p.steel }
    ];

    const laneGap = 6;
    const laneH = (height - padT - padB - laneGap * (lanes.length - 1)) / lanes.length;
    const xOfSlot = (slotIdx) => padL + (slotIdx / (WINDOW_TICKS - 1)) * plotW;

    ctx.strokeStyle = p.gridLine;
    ctx.lineWidth = 1;
    for (let s = 0; s < WINDOW_TICKS; s += 10) {
      const gx = snap(xOfSlot(s));
      ctx.beginPath();
      ctx.moveTo(gx, padT);
      ctx.lineTo(gx, height - padB);
      ctx.stroke();
    }

    lanes.forEach((ln, lIdx) => {
      const ly0 = padT + lIdx * (laneH + laneGap);
      const ly1 = ly0 + laneH;
      const yOf = (v) => ly0 + 17 + (1 - Math.max(0, Math.min(1, (v - ln.min) / (ln.max - ln.min)))) * Math.max(12, laneH - 22);

      // Crisp lane surface
      ctx.fillStyle = p.surface;
      ctx.strokeStyle = p.hairline;
      ctx.lineWidth = 1;
      roundRectPath(ctx, snap(padL), snap(ly0), plotW, laneH, 7);
      ctx.fill();
      ctx.stroke();

      // Ultra-soft breach shading
      ctx.save();
      roundRectPath(ctx, padL, ly0, plotW, laneH, 7);
      ctx.clip();
      ctx.fillStyle = p.critSoftWash;
      if (ln.limHi !== undefined) {
        const yHi = yOf(ln.limHi);
        ctx.fillRect(padL, ly0, plotW, Math.max(0, yHi - ly0));
      }
      if (ln.limLo !== undefined) {
        const yLo = yOf(ln.limLo);
        ctx.fillRect(padL, yLo, plotW, Math.max(0, ly1 - yLo));
      }
      ctx.restore();

      const drawLaneLimit = (val) => {
        const yl = snap(yOf(val));
        ctx.save();
        ctx.strokeStyle = p.crit;
        ctx.globalAlpha = 0.45;
        ctx.lineWidth = 1;
        ctx.setLineDash([3, 3]);
        ctx.beginPath();
        ctx.moveTo(padL + 1, yl);
        ctx.lineTo(padL + plotW - 1, yl);
        ctx.stroke();
        ctx.restore();
      };
      if (ln.limHi !== undefined) drawLaneLimit(ln.limHi);
      if (ln.limLo !== undefined) drawLaneLimit(ln.limLo);

      // Sentence-case sans lane header: Title + Muted Asset ID + Limit
      ctx.textAlign = 'left';
      ctx.font = sansFont(600, 11.5);
      ctx.fillStyle = p.ink;
      ctx.fillText(ln.title, padL + 8, ly0 + 13);
      const titleW = ctx.measureText(ln.title).width;

      ctx.font = sansFont(500, 11);
      ctx.fillStyle = p.muted;
      const limCaption = ln.limLo !== undefined ? (ln.limLo + '–' + ln.limHi + ln.unit) : ('Limit ' + ln.limHi + (ln.unit === '°C' ? '°C' : (' ' + ln.unit)));
      ctx.fillText(ln.asset + '  (' + limCaption + ')', padL + 8 + titleW + 8, ly0 + 13);

      // Plot trace
      if (series.length > 0) {
        ctx.strokeStyle = ln.col;
        ctx.lineWidth = 1.8;
        ctx.lineJoin = 'round';
        ctx.beginPath();
        let lastX = xOfSlot(0);
        let lastY = yOf(series[0][ln.key]);
        series.forEach((pt, idx) => {
          const px = xOfSlot(idx);
          const py = yOf(pt[ln.key]);
          if (idx === 0) ctx.moveTo(px, py);
          else ctx.lineTo(px, py);
          lastX = px;
          lastY = py;
        });
        ctx.stroke();

        ctx.fillStyle = p.surface;
        ctx.beginPath();
        ctx.arc(lastX, lastY, 4, 0, Math.PI * 2);
        ctx.fill();
        ctx.fillStyle = ln.col;
        ctx.beginPath();
        ctx.arc(lastX, lastY, 2.5, 0, Math.PI * 2);
        ctx.fill();

        const probeIdx = (state.liveScopeHoverSlot >= 0 && state.liveScopeHoverSlot < series.length)
          ? state.liveScopeHoverSlot
          : (series.length - 1);
        const val = series[probeIdx][ln.key];
        const breached = (ln.limHi !== undefined && val >= ln.limHi) || (ln.limLo !== undefined && val <= ln.limLo);
        const valStr = val.toFixed(ln.dec) + (ln.unit === '°C' ? '°C' : (' ' + ln.unit));

        ctx.fillStyle = breached ? p.crit : p.ink;
        ctx.font = sansFont(650, 12.5);
        ctx.textAlign = 'right';
        ctx.fillText(valStr, width - 8, ly0 + laneH * 0.54);

        ctx.fillStyle = p.muted;
        ctx.font = sansFont(500, 10.5);
        ctx.fillText(ln.limShort, width - 8, ly0 + laneH * 0.54 + 13);
      } else {
        ctx.fillStyle = p.muted;
        ctx.font = sansFont(500, 11.5);
        ctx.textAlign = 'right';
        ctx.fillText('-- ' + ln.unit, width - 8, ly0 + laneH * 0.50);
        ctx.font = sansFont(500, 10.5);
        ctx.fillText(ln.limShort, width - 8, ly0 + laneH * 0.50 + 13);
      }
    });

    if (series.length > 0 && state.liveScopeHoverSlot >= 0 && state.liveScopeHoverSlot < series.length) {
      const hx = snap(xOfSlot(state.liveScopeHoverSlot));
      const pt = series[state.liveScopeHoverSlot];
      ctx.save();
      ctx.strokeStyle = p.ink;
      ctx.globalAlpha = 0.4;
      ctx.lineWidth = 1;
      ctx.beginPath();
      ctx.moveTo(hx, padT);
      ctx.lineTo(hx, height - padB);
      ctx.stroke();
      ctx.restore();

      if (el.liveScopeReadout) {
        el.liveScopeReadout.textContent = (state.liveFrozen ? 'Frozen — ' : '') +
          'Tick ' + pt.tick + ': Coolant ' + pt.coolant.toFixed(1) + '°C, SO2 ' + pt.so2.toFixed(0) + ' ppm, Matte ' + pt.matte.toFixed(0) + '°C, Vib ' + pt.vib.toFixed(2);
      }
    } else if (el.liveScopeReadout) {
      el.liveScopeReadout.textContent = state.liveFrozen
        ? ('Frozen (' + series.length + '/40 ticks) — press Space to resume')
        : (series.length > 0 ? ('Live (' + series.length + '/40 ticks) — hover to inspect') : '40-tick rolling window — click Start Live');
    }

    ctx.font = sansFont(500, 10.5);
    ctx.fillStyle = p.muted;
    ctx.textAlign = 'left';
    ctx.fillText(series.length > 0 ? ('Tick ' + series[0].tick) : 'Tick 1', padL, height - 6);
    ctx.textAlign = 'right';
    ctx.fillText('Window: 40 ticks (Space to freeze)', padL + plotW, height - 6);

    if (series.length === 0) {
      const hint = 'Click Start Live to stream real-time calibrated traces';
      ctx.font = sansFont(500, 12);
      const tw = ctx.measureText(hint).width;
      const pillW = Math.min(plotW - 16, tw + 28);
      const pillH = 28;
      const pillX = padL + (plotW - pillW) * 0.5;
      const pillY = Math.round(height * 0.49 - pillH * 0.5);
      ctx.fillStyle = p.surface;
      roundRectPath(ctx, pillX, pillY, pillW, pillH, 14);
      ctx.fill();
      ctx.strokeStyle = p.hairlineStrong;
      ctx.lineWidth = 1;
      roundRectPath(ctx, snap(pillX), snap(pillY), Math.round(pillW), pillH, 14);
      ctx.stroke();
      ctx.fillStyle = p.ink2;
      ctx.textAlign = 'center';
      ctx.textBaseline = 'middle';
      ctx.fillText(hint, pillX + pillW * 0.5, pillY + pillH * 0.5);
      ctx.textBaseline = 'alphabetic';
    }
  }

  function setupOscilloscopeHover() {
    if (!el.liveOscCanvas) return;
    el.liveOscCanvas.addEventListener('pointermove', (e) => {
      const series = state.liveFrozen ? state.liveFrozenSeries : state.liveSeries;
      if (!series.length) return;
      const rect = el.liveOscCanvas.getBoundingClientRect();
      const padL = 10;
      const padR = 96;
      const plotW = Math.max(60, rect.width - padL - padR);
      const frac = Math.max(0, Math.min(1, (e.clientX - rect.left - padL) / plotW));
      const slot = Math.round(frac * 39);
      const clamped = Math.min(series.length - 1, Math.max(0, slot));
      if (clamped !== state.liveScopeHoverSlot) {
        state.liveScopeHoverSlot = clamped;
        drawLiveOscilloscope();
      }
    });
    el.liveOscCanvas.addEventListener('pointerleave', () => {
      if (state.liveScopeHoverSlot !== -1) {
        state.liveScopeHoverSlot = -1;
        drawLiveOscilloscope();
      }
    });
  }

  /* ---- Timeline Scrubber ---- */
  function parseTimestampMs(iso) {
    if (!iso) return NaN;
    const ms = Date.parse(iso);
    return Number.isFinite(ms) ? ms : NaN;
  }

  function prepareReplayTicksFromRun(run) {
    const series = run && run.telemetry_series ? run.telemetry_series : {};
    const byTs = new Map();
    for (const [assetId, pts] of Object.entries(series)) {
      for (const pt of pts) {
        const ts = pt.timestamp;
        if (!byTs.has(ts)) byTs.set(ts, {});
        byTs.get(ts)[assetId] = pt;
      }
    }
    const timestamps = Array.from(byTs.keys()).sort((a, b) => {
      const aMs = parseTimestampMs(a);
      const bMs = parseTimestampMs(b);
      if (!Number.isNaN(aMs) && !Number.isNaN(bMs) && aMs !== bMs) return aMs - bMs;
      return a < b ? -1 : (a > b ? 1 : 0);
    });
    const allAlerts = Array.isArray(run.alerts) ? run.alerts : [];
    state.replayTicks = timestamps.map((ts, idx) => {
      const isLast = idx === timestamps.length - 1;
      const tsMs = parseTimestampMs(ts);
      return {
        tick: idx + 1,
        total: timestamps.length,
        timestamp: ts,
        readings: byTs.get(ts),
        alerts: allAlerts.filter((a) => {
          if (isLast || !a.timestamp) return true;
          const aMs = parseTimestampMs(a.timestamp);
          if (!Number.isNaN(aMs) && !Number.isNaN(tsMs)) return aMs <= tsMs;
          return a.timestamp <= ts;
        })
      };
    });
    state.replayIndex = Math.max(0, state.replayTicks.length - 1);
    state.scrubberProgress = state.replayTicks.length > 1 ? 1 : 0;
    renderReplayFrame(state.replayIndex);
  }

  function startShiftReplay() {
    if (!state.currentRunId) return;
    stopShiftReplay();
    const speed = el.replaySpeedSelect.value || '4';
    const es = new EventSource('/api/runs/' + encodeURIComponent(state.currentRunId) + '/stream?speed=' + encodeURIComponent(speed));
    state.replaySource = es;
    state.replayPlaying = true;
    el.btnReplayToggle.textContent = 'Stop';

    es.addEventListener('tick', (e) => {
      try {
        const d = JSON.parse(e.data);
        const idx = Math.max(0, (d.tick || 1) - 1);
        state.replayIndex = idx;
        state.scrubberProgress = d.total_ticks > 1 ? idx / (d.total_ticks - 1) : 1;
        renderReplayFrame(idx, d);
      } catch (_err) {
        // ignore
      }
    });
    es.addEventListener('done', () => {
      stopShiftReplay();
      toast('Shift replay complete.', 'ok');
    });
    es.addEventListener('error', () => {
      stopShiftReplay();
    });
  }

  function stopShiftReplay() {
    if (state.replaySource) {
      state.replaySource.close();
      state.replaySource = null;
    }
    state.replayPlaying = false;
    el.btnReplayToggle.textContent = 'Replay';
  }

  function renderReplayFrame(idx, sseTick) {
    const total = state.replayTicks.length;
    if (total === 0) {
      el.replayStatusText.textContent = 'No per-tick series';
      clearEl(el.replayStageStrip);
      drawScrubber();
      return;
    }
    const clamped = Math.max(0, Math.min(total - 1, idx));
    const frame = sseTick || state.replayTicks[clamped];
    const alerts = frame.alerts || [];
    const crit = alerts.filter((a) => a.severity === 'CRITICAL').length;
    el.replayStatusText.textContent = 'Tick ' + (clamped + 1) + '/' + total + ' (' + fmtTimeUTC(frame.timestamp) + ' UTC), ' +
      alerts.length + ' alert' + (alerts.length === 1 ? '' : 's') + (crit ? (' (' + crit + ' critical)') : '');

    clearEl(el.replayStageStrip);
    for (const st of STAGES) {
      const zoneAlerts = alerts.filter((a) => a.zone === st.zone);
      const tone = zoneAlerts.some((a) => a.severity === 'CRITICAL')
        ? 'crit'
        : (zoneAlerts.length > 0 ? 'warn' : 'ok');
      el.replayStageStrip.appendChild(h('span', {
        className: 'status-tag',
        dataset: { tone },
        text: st.label + ': ' + (zoneAlerts.length ? (zoneAlerts.length + ' alert' + (zoneAlerts.length === 1 ? '' : 's')) : 'Nominal')
      }));
    }
    drawScrubber();
  }

  function drawScrubber() {
    if (state.tab !== 'live' || !el.scrubberCanvas) return;
    const { ctx, width, height } = setupHiDPICanvas(el.scrubberCanvas);
    ctx.clearRect(0, 0, width, height);

    const p = palette();
    const padX = 18;
    const trackW = Math.max(20, width - padX * 2);
    const cy = height * 0.62;

    const total = Math.max(1, state.replayTicks.length);
    const tickCount = Math.min(30, Math.max(10, total));
    for (let i = 0; i <= tickCount; i++) {
      const tx = snap(padX + (i / tickCount) * trackW);
      const major = i % 5 === 0;
      ctx.strokeStyle = major ? p.hairlineStrong : p.hairline;
      ctx.lineWidth = major ? 1.2 : 0.8;
      ctx.beginPath();
      ctx.moveTo(tx, cy + 7);
      ctx.lineTo(tx, cy + (major ? 12 : 9));
      ctx.stroke();
    }

    ctx.fillStyle = p.track;
    roundRectPath(ctx, padX, cy - 2.5, trackW, 5, 2.5);
    ctx.fill();

    const thumbX = padX + state.scrubberProgress * trackW + state.scrubberDragOffset;
    const clampedFillX = Math.max(padX, Math.min(padX + trackW, thumbX));
    ctx.fillStyle = p.copper;
    roundRectPath(ctx, padX, cy - 2.5, Math.max(5, clampedFillX - padX), 5, 2.5);
    ctx.fill();

    if (state.replayTicks.length > 1 && state.currentRun && Array.isArray(state.currentRun.alerts)) {
      const tsToIdx = new Map(state.replayTicks.map((t, i) => [t.timestamp, i]));
      const firstMs = parseTimestampMs(state.replayTicks[0].timestamp);
      const lastMs = parseTimestampMs(state.replayTicks[state.replayTicks.length - 1].timestamp);
      for (const a of state.currentRun.alerts) {
        let ratio = null;
        if (tsToIdx.has(a.timestamp)) {
          ratio = tsToIdx.get(a.timestamp) / (state.replayTicks.length - 1);
        } else {
          const aMs = parseTimestampMs(a.timestamp);
          if (!Number.isNaN(aMs) && !Number.isNaN(firstMs) && !Number.isNaN(lastMs)) {
            if (aMs >= lastMs) ratio = 1.0;
            else if (aMs <= firstMs) ratio = 0.0;
            else if (lastMs > firstMs) ratio = (aMs - firstMs) / (lastMs - firstMs);
          }
        }
        if (ratio !== null) {
          const mx = padX + Math.max(0, Math.min(1, ratio)) * trackW;
          const my = cy - 15;
          ctx.fillStyle = a.severity === 'CRITICAL' ? p.critSolid : p.warnSolid;
          ctx.beginPath();
          ctx.arc(mx, my, 2.5, 0, Math.PI * 2);
          ctx.fill();
        }
      }
    }

    // Refined Apple-style 12px circular playhead thumb with crisp ring border
    ctx.fillStyle = p.copper;
    ctx.beginPath();
    ctx.arc(thumbX, cy, 6.5, 0, Math.PI * 2);
    ctx.fill();
    ctx.fillStyle = p.surface;
    ctx.beginPath();
    ctx.arc(thumbX, cy, 4.5, 0, Math.PI * 2);
    ctx.fill();

    ctx.font = sansFont(550, 10.5);
    ctx.fillStyle = p.muted;
    ctx.textAlign = 'left';
    ctx.fillText('T1', padX, height - 2);
    ctx.textAlign = 'right';
    ctx.fillText('T' + state.replayTicks.length, width - padX, height - 2);
  }

  function setupScrubberDrag() {
    const scrubSpring = createSpringDriver((offset) => {
      state.scrubberDragOffset = offset;
      drawScrubber();
    });

    let dragging = false;
    function updateFromPointer(clientX) {
      const rect = el.scrubberCanvas.getBoundingClientRect();
      const padX = 18;
      const trackW = Math.max(20, rect.width - padX * 2);
      const raw = (clientX - rect.left - padX) / trackW;
      if (raw < 0) {
        state.scrubberProgress = 0;
        state.scrubberDragOffset = rubberband(raw * trackW, 60, 0.55);
      } else if (raw > 1) {
        state.scrubberProgress = 1;
        state.scrubberDragOffset = rubberband((raw - 1) * trackW, 60, 0.55);
      } else {
        state.scrubberProgress = raw;
        state.scrubberDragOffset = 0;
      }
      const total = state.replayTicks.length;
      if (total > 0) {
        state.replayIndex = Math.round(state.scrubberProgress * (total - 1));
        renderReplayFrame(state.replayIndex);
      } else {
        drawScrubber();
      }
    }

    el.scrubberCanvas.addEventListener('pointerdown', (e) => {
      stopShiftReplay();
      scrubSpring.stop();
      dragging = true;
      el.scrubberCanvas.setPointerCapture(e.pointerId);
      updateFromPointer(e.clientX);
    });
    el.scrubberCanvas.addEventListener('pointermove', (e) => {
      if (!dragging) return;
      updateFromPointer(e.clientX);
    });
    const endDrag = (e) => {
      if (!dragging) return;
      dragging = false;
      try {
        el.scrubberCanvas.releasePointerCapture(e.pointerId);
      } catch (_err) {
        // ignore
      }
      if (Math.abs(state.scrubberDragOffset) > 0.5) {
        scrubSpring.setImmediate(state.scrubberDragOffset);
        scrubSpring.animateTo(0, { damping: 0.8, response: 0.28 });
      }
    };
    el.scrubberCanvas.addEventListener('pointerup', endDrag);
    el.scrubberCanvas.addEventListener('pointercancel', endDrag);
  }

  async function handleFileUpload(file) {
    if (!file) return;
    const lower = file.name.toLowerCase();
    const isCsv = lower.endsWith('.csv');
    const format = isCsv ? 'csv' : 'ndjson';
    const ct = isCsv ? 'text/csv' : 'application/x-ndjson';

    el.uploadStatusMsg.textContent = 'Evaluating ' + file.name + '\u2026';
    try {
      const text = await file.text();
      const run = await apiFetch('/api/runs/upload?format=' + format + '&filename=' + encodeURIComponent(file.name), {
        method: 'POST',
        headers: { 'Content-Type': ct },
        body: text
      });
      el.uploadStatusMsg.textContent = file.name + ' \u2192 ' + run.health_score + '/100 (' + (run.alerts || []).length + ' alerts)';
      toast('Uploaded ' + file.name + ' \u2192 ' + run.run_id, 'ok');
      await refreshRunsList(run.run_id);
      switchTab('overview');
    } catch (err) {
      el.uploadStatusMsg.textContent = 'Failed: ' + err.message;
      toast('Upload error: ' + err.message, 'crit');
    } finally {
      el.uploadFileInput.value = '';
    }
  }

  /* ==================== WORKSPACE 4: METAL BALANCE ==================== */

  function syncWhatIfFromRun(run) {
    const rec = run && run.reconciliation;
    if (rec && rec.pit_dispatch_ore_kg > 0) {
      const pitWet = rec.pit_dispatch_ore_kg;
      const beltWet = rec.crusher_belt_scale_ore_kg || pitWet;
      const dryFeed = rec.feed_dry_ore_kg || beltWet;
      const moist = beltWet > 0 ? Math.max(0, Math.min(15, (1 - dryFeed / beltWet) * 100)) : 4.5;
      const cuGrade = dryFeed > 0 ? Math.max(0.2, Math.min(1.5, (rec.feed_cu_mg / dryFeed) / 10000)) : 0.58;
      const auGrade = dryFeed > 0 && rec.feed_au_ug > 0 ? Math.max(0.1, Math.min(1.5, (rec.feed_au_ug / dryFeed) / 1000)) : 0.45;
      state.whatIf.pitWetKg = pitWet;
      state.whatIf.moisturePct = Number(moist.toFixed(1));
      state.whatIf.cuGradePct = Number(cuGrade.toFixed(2));
      state.whatIf.auGradeGt = Number(auGrade.toFixed(2));
      state.whatIf.beltVarPct = Number((Math.min(10, Math.abs(rec.haulage_variance_bps || 0) / 100)).toFixed(1));
      state.whatIf.cuRecPct = Number(Math.max(70, Math.min(95, (rec.cu_recovery_bps !== undefined && rec.cu_recovery_bps !== null ? rec.cu_recovery_bps : 8850) / 100)).toFixed(1));
      state.whatIf.closureGapPct = Number(Math.min(8, (rec.closure_error_bps !== undefined && rec.closure_error_bps !== null ? rec.closure_error_bps : 20) / 100).toFixed(1));
      state.whatIf.smeltRecPct = Number(Math.max(88, Math.min(99.5, (rec.smelter_recovery_bps !== undefined && rec.smelter_recovery_bps !== null ? rec.smelter_recovery_bps : 9720) / 100)).toFixed(1));
      state.sankeyLastReport = rec;
    } else {
      state.whatIf.pitWetKg = 108000000;
      state.whatIf.moisturePct = 4.5;
      state.whatIf.cuGradePct = 0.58;
      state.whatIf.auGradeGt = 0.45;
      state.whatIf.beltVarPct = 0.4;
      state.whatIf.cuRecPct = 88.5;
      state.whatIf.closureGapPct = 0.2;
      state.whatIf.smeltRecPct = 97.2;
      state.sankeyLastReport = null;
    }
    state.whatIfBaseline = Object.assign({}, state.whatIf);
    syncSlidersToState();
  }

  function syncSlidersToState() {
    const w = state.whatIf;
    el.slMoisture.value = String(w.moisturePct);
    el.slCuGrade.value = String(w.cuGradePct);
    el.slAuGrade.value = String(w.auGradeGt);
    el.slBeltVar.value = String(w.beltVarPct);
    el.slCuRec.value = String(w.cuRecPct);
    el.slClosureSim.value = String(w.closureGapPct);
    el.slSmeltRec.value = String(w.smeltRecPct);
    el.inpCuPrice.value = String(w.cuPrice);
    el.inpAuPrice.value = String(w.auPrice);
    updateSliderReadouts();
  }

  function setDeltaBadge(badgeEl, cur, base, suffix, dec, higherIsGood) {
    if (!badgeEl || base === undefined || base === null) return;
    const diff = cur - base;
    if (Math.abs(diff) < (dec >= 2 ? 0.005 : 0.05)) {
      badgeEl.classList.add('hidden');
      return;
    }
    badgeEl.textContent = (diff > 0 ? '+' : '') + diff.toFixed(dec) + suffix;
    if (higherIsGood === true) {
      badgeEl.dataset.tone = diff > 0 ? 'ok' : 'crit';
    } else if (higherIsGood === false) {
      badgeEl.dataset.tone = diff < 0 ? 'ok' : 'crit';
    } else {
      delete badgeEl.dataset.tone;
    }
    badgeEl.classList.remove('hidden');
  }

  function updateSliderReadouts() {
    const w = state.whatIf;
    const b = state.whatIfBaseline || w;
    el.valMoisture.textContent = w.moisturePct.toFixed(1) + '%';
    el.valCuGrade.textContent = w.cuGradePct.toFixed(2) + '%';
    el.valAuGrade.textContent = w.auGradeGt.toFixed(2) + ' g/t';
    el.valBeltVar.textContent = w.beltVarPct.toFixed(1) + '%';
    el.valCuRec.textContent = w.cuRecPct.toFixed(1) + '%';
    el.valClosureSim.textContent = w.closureGapPct.toFixed(1) + '%';
    el.valSmeltRec.textContent = w.smeltRecPct.toFixed(1) + '%';
    el.valPrices.textContent = '$' + Math.round(w.cuPrice).toLocaleString('en-US') + ' / $' + Math.round(w.auPrice);

    setDeltaBadge(el.deltaMoisture, w.moisturePct, b.moisturePct, '%', 1, null);
    setDeltaBadge(el.deltaCuGrade, w.cuGradePct, b.cuGradePct, '%', 2, true);
    setDeltaBadge(el.deltaAuGrade, w.auGradeGt, b.auGradeGt, '', 2, true);
    setDeltaBadge(el.deltaBeltVar, w.beltVarPct, b.beltVarPct, '%', 1, false);
    setDeltaBadge(el.deltaCuRec, w.cuRecPct, b.cuRecPct, '%', 1, true);
    setDeltaBadge(el.deltaClosureSim, w.closureGapPct, b.closureGapPct, '%', 1, false);
    setDeltaBadge(el.deltaSmeltRec, w.smeltRecPct, b.smeltRecPct, '%', 1, true);

    if (el.cellBeltVar) el.cellBeltVar.dataset.breach = w.beltVarPct > 3.5 ? 'crit' : (w.beltVarPct > 2.5 ? 'warn' : '');
    if (el.cellCuRec) el.cellCuRec.dataset.breach = w.cuRecPct < 84 ? 'crit' : (w.cuRecPct < 88 ? 'warn' : '');
    if (el.cellClosureSim) el.cellClosureSim.dataset.breach = w.closureGapPct > 2.5 ? 'crit' : (w.closureGapPct > 2.0 ? 'warn' : '');
    if (el.cellSmeltRec) el.cellSmeltRec.dataset.breach = w.smeltRecPct < 95.5 ? 'crit' : (w.smeltRecPct < 96.2 ? 'warn' : '');
  }

  function buildWhatIfInput() {
    const w = state.whatIf;
    const pitOreKg = Math.round(w.pitWetKg);
    const beltOreKg = Math.round(pitOreKg * (1 - w.beltVarPct / 100));
    const feedMoistureBps = Math.round(w.moisturePct * 100);
    const concMoistureBps = Math.round(w.concMoisturePct * 100);
    const feedDryKg = Math.round((beltOreKg * (10000 - feedMoistureBps)) / 10000);
    const feedCuPPM = Math.round(w.cuGradePct * 10000);
    const concCuPPM = 265000;
    const feedCuMg = feedDryKg * feedCuPPM;
    const concDryTargetKg = Math.round((feedCuMg * (w.cuRecPct / 100)) / concCuPPM);
    const concWetKg = Math.round((concDryTargetKg * 10000) / (10000 - concMoistureBps));
    const concDryKg = Math.round((concWetKg * (10000 - concMoistureBps)) / 10000);
    const tailDryKg = Math.max(1, feedDryKg - concDryKg);

    const concCuMg = concDryKg * concCuPPM;
    const tailCuTargetMg = Math.max(0, feedCuMg * Math.max(0, (1 - w.cuRecPct / 100 - w.closureGapPct / 100)));
    const tailCuPPM = Math.max(0, Math.round(tailCuTargetMg / tailDryKg));
    const smelterCathodeCuKg = Math.round((concCuMg * (w.smeltRecPct / 100)) / 1e6);

    const feedAuPPB = Math.round(w.auGradeGt * 1000);
    const feedAuUg = feedDryKg * feedAuPPB;
    const auRecRatio = Math.max(0.50, Math.min(0.92, (w.cuRecPct / 100) * 0.90));
    const concAuPPB = concDryKg > 0 ? Math.round((feedAuUg * auRecRatio) / concDryKg) : 0;
    const concAuUg = concDryKg * concAuPPB;
    const tailAuTargetUg = Math.max(0, feedAuUg * Math.max(0, 1 - w.closureGapPct / 100) - concAuUg);
    const tailAuPPB = Math.max(0, Math.round(tailAuTargetUg / tailDryKg));
    const smelterDoreAuGrams = Math.round((concAuUg * (w.smeltRecPct / 100)) / 1e6);

    return {
      shift_id: (state.currentRun ? state.currentRun.shift_id : 'SHIFT-WHATIF') + '-WI',
      measured_at: new Date().toISOString(),
      pit_dispatch_ore_kg: pitOreKg,
      crusher_belt_scale_ore_kg: beltOreKg,
      concentrator_feed_ore_kg: beltOreKg,
      feed_cu_grade_ppm: feedCuPPM,
      concentrate_mass_kg: concWetKg,
      concentrate_cu_grade_ppm: concCuPPM,
      tailing_mass_kg: tailDryKg,
      tailing_cu_grade_ppm: tailCuPPM,
      smelter_feed_concentrate_kg: concWetKg,
      smelter_cathode_cu_kg: smelterCathodeCuKg,
      target_recovery_bps: 8800,
      fleet_fuel_litres: Math.round(w.fuelLitres),
      fleet_haul_tonne_km: Math.round(w.haulTkm),
      baseline_fuel_l_per_kt_km_bps: Math.round(w.baselineFuelBps),
      feed_moisture_bps: feedMoistureBps,
      conc_moisture_bps: concMoistureBps,
      stockpile_delta_kg: 0,
      feed_au_grade_ppb: feedAuPPB,
      concentrate_au_grade_ppb: concAuPPB,
      tailing_au_grade_ppb: tailAuPPB,
      smelter_dore_au_grams: smelterDoreAuGrams
    };
  }

  function computeLocalPreviewReport() {
    const inp = buildWhatIfInput();
    const feedDryKg = Math.round((inp.concentrator_feed_ore_kg * (10000 - inp.feed_moisture_bps)) / 10000);
    const concDryKg = Math.round((inp.concentrate_mass_kg * (10000 - inp.conc_moisture_bps)) / 10000);
    const tailDryKg = inp.tailing_mass_kg;
    const feedCuMg = feedDryKg * inp.feed_cu_grade_ppm;
    const concCuMg = concDryKg * inp.concentrate_cu_grade_ppm;
    const tailCuMg = tailDryKg * inp.tailing_cu_grade_ppm;
    const unaccCuMg = feedCuMg - (concCuMg + tailCuMg);
    const feedAuUg = feedDryKg * inp.feed_au_grade_ppb;
    const concAuUg = concDryKg * inp.concentrate_au_grade_ppb;
    const tailAuUg = tailDryKg * inp.tailing_au_grade_ppb;
    const unaccAuUg = feedAuUg - (concAuUg + tailAuUg);

    const haulVarBps = inp.pit_dispatch_ore_kg > 0
      ? Math.round((Math.abs(inp.pit_dispatch_ore_kg - inp.crusher_belt_scale_ore_kg) * 10000) / inp.pit_dispatch_ore_kg)
      : 0;
    const cuRecBps = feedCuMg > 0 ? Math.round((concCuMg * 10000) / feedCuMg) : 0;
    const closureBps = feedCuMg > 0 ? Math.round((Math.abs(unaccCuMg) * 10000) / feedCuMg) : 0;
    const auRecBps = feedAuUg > 0 ? Math.round((concAuUg * 10000) / feedAuUg) : 0;
    const auCloseBps = feedAuUg > 0 ? Math.round((Math.abs(unaccAuUg) * 10000) / feedAuUg) : 0;
    const smelterRecBps = concCuMg > 0 ? Math.round((inp.smelter_cathode_cu_kg * 1e6 * 10000) / concCuMg) : 0;
    const solidsBps = feedDryKg > 0 ? Math.round((Math.abs(feedDryKg - (concDryKg + tailDryKg)) * 10000) / feedDryKg) : 0;
    const balanced = haulVarBps <= 350 && closureBps <= 250 && smelterRecBps >= 9550 && solidsBps <= 200 && auCloseBps <= 300;

    const alerts = [];
    if (haulVarBps > 350) alerts.push({ rule_id: 'BIJIH013', severity: 'HIGH', asset_id: 'CR-PRI-01', observed_value: haulVarBps / 100, threshold_value: 3.5, unit: '%', message: 'Belt variance ' + fmtPct(haulVarBps) + ' > 3.50%' });
    if (closureBps > 250) alerts.push({ rule_id: 'BIJIH014', severity: 'HIGH', asset_id: 'ML-FLOT-01', observed_value: closureBps / 100, threshold_value: 2.5, unit: '%', message: 'Cu closure ' + fmtPct(closureBps) + ' > 2.50%' });
    if (cuRecBps < 8400 || cuRecBps < 8500) alerts.push({ rule_id: 'BIJIH015', severity: 'MEDIUM', asset_id: 'ML-FLOT-01', observed_value: cuRecBps / 100, threshold_value: 85.0, unit: '%', message: 'Cu recovery ' + fmtPct(cuRecBps) + ' below target' });
    if (smelterRecBps < 9550 || solidsBps > 200 || auCloseBps > 300) {
      alerts.push({ rule_id: 'BIJIH018', severity: 'HIGH', asset_id: 'SM-FF-01', observed_value: smelterRecBps / 100, threshold_value: 95.5, unit: '%', message: 'Smelter ' + fmtPct(smelterRecBps) + ' / Solids ' + fmtPct(solidsBps) + ' / Au ' + fmtPct(auCloseBps) });
    }

    return {
      pit_dispatch_ore_kg: inp.pit_dispatch_ore_kg,
      crusher_belt_scale_ore_kg: inp.crusher_belt_scale_ore_kg,
      haulage_variance_bps: haulVarBps,
      feed_dry_ore_kg: feedDryKg,
      concentrate_dry_kg: concDryKg,
      tailing_dry_kg: tailDryKg,
      feed_cu_mg: feedCuMg,
      concentrate_cu_mg: concCuMg,
      tailing_cu_mg: tailCuMg,
      unaccounted_cu_mg: unaccCuMg,
      closure_error_bps: closureBps,
      cu_recovery_bps: cuRecBps,
      target_recovery_bps: 8800,
      smelter_recovery_bps: smelterRecBps,
      solids_closure_error_bps: solidsBps,
      feed_au_ug: feedAuUg,
      concentrate_au_ug: concAuUg,
      tailing_au_ug: tailAuUg,
      unaccounted_au_ug: unaccAuUg,
      au_recovery_bps: auRecBps,
      au_closure_error_bps: auCloseBps,
      fuel_drift_bps: 0,
      balanced,
      alerts
    };
  }

  function formatBalanceAlertChipText(a, rep) {
    const rid = String(a.rule_id || '').toUpperCase();
    const obs = Number(a.observed_value);
    const thr = Number(a.threshold_value);
    switch (rid) {
      case 'BIJIH013': {
        const v = Number.isFinite(obs) && obs > 0 ? obs : ((rep.haulage_variance_bps || 0) / 100);
        const t = Number.isFinite(thr) && thr > 0 ? thr : 3.5;
        return 'Belt variance ' + v.toFixed(2) + '% (> ' + t.toFixed(2) + '%)';
      }
      case 'BIJIH014': {
        const v = Number.isFinite(obs) && obs > 0 ? obs : ((rep.closure_error_bps || 0) / 100);
        const t = Number.isFinite(thr) && thr > 0 ? thr : 2.5;
        return 'Cu closure ' + v.toFixed(2) + '% (> ' + t.toFixed(2) + '%)';
      }
      case 'BIJIH015': {
        const v = Number.isFinite(obs) && obs > 0 ? obs : ((rep.cu_recovery_bps || 0) / 100);
        const t = Number.isFinite(thr) && thr > 0 ? thr : 85.0;
        return 'Cu recovery ' + v.toFixed(2) + '% (< ' + t.toFixed(1) + '%)';
      }
      case 'BIJIH016': {
        const v = Number.isFinite(obs) && obs > 0 ? obs : ((rep.fuel_drift_bps || 0) / 100);
        const t = Number.isFinite(thr) && thr > 0 ? thr : 18.0;
        return 'Fuel drift +' + v.toFixed(2) + '% (> ' + t.toFixed(1) + '%)';
      }
      case 'BIJIH018':
        return 'Smelter / Au balance breach';
      default:
        return cleanProseUnits(a.message || a.rule_title || rid);
    }
  }

  /* ---- NEW Stage Yield Ledger Table ---- */
  function renderBalanceYieldTable(rep) {
    if (!el.balanceYieldBody || !rep) return;
    clearEl(el.balanceYieldBody);

    const pitWmt = (rep.pit_dispatch_ore_kg || 0) / 1000;
    const beltWmt = (rep.crusher_belt_scale_ore_kg || 0) / 1000;
    const feedDmt = (rep.feed_dry_ore_kg || beltWmt * 1000) / 1000;
    const concDmt = (rep.concentrate_dry_kg || 0) / 1000;
    const waterT = Math.max(0, beltWmt - feedDmt);
    const moistPct = beltWmt > 0 ? Math.max(0, (waterT / beltWmt) * 100) : 0;

    const feedCuT = (rep.feed_cu_mg || 0) / 1e9;
    const concCuT = (rep.concentrate_cu_mg || 0) / 1e9;
    const smeltRatio = (rep.smelter_recovery_bps || 0) / 10000;
    const cathodeCuT = concCuT * smeltRatio;

    const feedAuKg = (rep.feed_au_ug || 0) / 1e9;
    const concAuKg = (rep.concentrate_au_ug || 0) / 1e9;
    const doreAuKg = concAuKg * smeltRatio;

    const rows = [
      {
        stage: 'Open Pit Ore',
        dmt: pitWmt.toLocaleString('en-US', { maximumFractionDigits: 0 }) + ' t WMT',
        cu: feedCuT > 0 ? (feedCuT.toFixed(2) + ' t (est.)') : '--',
        au: feedAuKg > 0 ? (feedAuKg.toFixed(2) + ' kg (est.)') : '--',
        yieldText: 'Belt scale variance ' + fmtPct(rep.haulage_variance_bps, 2),
        tone: (rep.haulage_variance_bps || 0) > 350 ? 'crit' : 'ok'
      },
      {
        stage: 'Crushed Mill Feed',
        dmt: feedDmt.toLocaleString('en-US', { maximumFractionDigits: 0 }) + ' t DMT',
        cu: feedCuT.toFixed(2) + ' t Cu',
        au: feedAuKg > 0 ? (feedAuKg.toFixed(2) + ' kg Au') : '--',
        yieldText: 'Moisture deducted ' + moistPct.toFixed(1) + '% (' + Math.round(waterT).toLocaleString('en-US') + ' t H\u2082O)',
        tone: 'muted'
      },
      {
        stage: 'Flotation Concentrate',
        dmt: concDmt.toLocaleString('en-US', { maximumFractionDigits: 0 }) + ' t DMT',
        cu: concCuT.toFixed(2) + ' t Cu',
        au: concAuKg > 0 ? (concAuKg.toFixed(2) + ' kg Au') : '--',
        yieldText: 'Cu recovery ' + fmtPct(rep.cu_recovery_bps, 1) + (feedAuKg > 0 ? (', Au recovery ' + fmtPct(rep.au_recovery_bps, 1)) : ''),
        tone: (rep.cu_recovery_bps || 0) < 8500 ? 'warn' : 'ok'
      },
      {
        stage: 'Smelter Cathode & Dor\u00E9',
        dmt: cathodeCuT.toFixed(2) + ' t Cu metal',
        cu: cathodeCuT.toFixed(2) + ' t Cu',
        au: doreAuKg > 0 ? (doreAuKg.toFixed(2) + ' kg Au') : '--',
        yieldText: 'Smelter yield ' + fmtPct(rep.smelter_recovery_bps, 1) + ', Cu closure ' + fmtPct(rep.closure_error_bps, 2),
        tone: ((rep.smelter_recovery_bps || 0) < 9550 || (rep.closure_error_bps || 0) > 250) ? 'crit' : 'ok'
      }
    ];

    for (const r of rows) {
      el.balanceYieldBody.appendChild(h('tr', null, [
        h('td', null, [h('strong', { text: r.stage })]),
        h('td', { className: 'col-num', text: r.dmt }),
        h('td', { className: 'col-num', text: r.cu }),
        h('td', { className: 'col-num', text: r.au }),
        h('td', { className: 'col-yield' }, [
          h('span', { className: 'status-tag', dataset: { tone: r.tone }, text: r.yieldText })
        ])
      ]));
    }
  }

  function renderBalanceFromWhatIf(serverReport, serverImpactUSD, verdictMsg) {
    const rep = serverReport || computeLocalPreviewReport();
    state.sankeyLastReport = rep;

    el.balanceVerdictPill.textContent = rep.balanced ? 'Balanced' : 'Imbalanced';
    el.balanceVerdictPill.dataset.tone = rep.balanced ? 'ok' : 'crit';

    const cuLossT = Math.abs(rep.unaccounted_cu_mg || 0) / 1e9;
    const auLossG = Math.abs(rep.unaccounted_au_ug || 0) / 1e6;
    const impact = serverImpactUSD !== undefined
      ? serverImpactUSD
      : (rep.balanced ? 0 : Math.round(cuLossT * state.whatIf.cuPrice + auLossG * state.whatIf.auPrice));
    el.whatifImpactVal.textContent = fmtUSD(impact) + ' / shift';

    el.whatifVerdictText.textContent = verdictMsg || (rep.balanced
      ? 'Preview: mass balance closes cleanly.'
      : 'Preview: ' + (rep.alerts || []).length + ' breach(es) detected — run Verify Exact (Go)');

    clearEl(el.balanceAlertsList);
    const balAlerts = rep.alerts || [];
    el.balanceAlertsList.classList.toggle('hidden', balAlerts.length === 0);
    for (const a of balAlerts) {
      const sevUp = String(a.severity || '').toUpperCase();
      const tone = (sevUp === 'CRITICAL' || sevUp === 'HIGH') ? 'crit' : severityTone(a.severity);
      el.balanceAlertsList.appendChild(h('button', {
        type: 'button',
        className: 'balance-alert-chip',
        dataset: { tone },
        title: a.message || '',
        onClick: (e) => {
          if (a.asset_id && state.currentRun && findAssetSummary(state.currentRun, a.asset_id)) {
            openInspector(a.asset_id, e.currentTarget);
          }
        }
      }, [
        h('span', { className: 'mono-code', translate: 'no', text: a.rule_id }),
        h('span', { text: formatBalanceAlertChipText(a, rep) })
      ]));
    }

    renderBalanceYieldTable(rep);
    drawSankeyDiagram(rep);
    drawBalanceGauges(rep);
  }

  /* ---- Upgraded Proportional Sankey (Luminous Ribbons, Clean --surface Cards, Sans Typography) ---- */
  function drawSankeyDiagram(rep) {
    if (state.tab !== 'balance' || !rep || !el.sankeyCanvas) return;
    const { ctx, width, height } = setupHiDPICanvas(el.sankeyCanvas);
    ctx.clearRect(0, 0, width, height);

    const p = palette();
    const lens = state.sankeyLens || 'cu';
    const padX = 6;
    const usableW = Math.max(300, width - padX * 2);
    const gap01 = Math.max(30, Math.round(usableW * 0.055));
    const gapRest = Math.max(18, Math.round(usableW * 0.032));
    const cardW = Math.min(186, Math.max(92, Math.floor((usableW - gap01 - gapRest * 2) / 4)));
    const actualW = cardW * 4 + gap01 + gapRest * 2;
    const startX = padX + Math.max(0, Math.floor((usableW - actualW) / 2));
    const xs = [
      startX,
      startX + cardW + gap01,
      startX + cardW * 2 + gap01 + gapRest,
      startX + cardW * 3 + gap01 + gapRest * 2
    ];

    const fitCanvasText = (text, maxW) => {
      const str = String(text || '');
      if (ctx.measureText(str).width <= maxW) return str;
      let end = str.length;
      while (end > 1 && ctx.measureText(str.slice(0, end) + '\u2026').width > maxW) {
        end--;
      }
      return str.slice(0, Math.max(1, end)) + '\u2026';
    };

    const pitWmt = (rep.pit_dispatch_ore_kg || 0) / 1000;
    const beltWmt = (rep.crusher_belt_scale_ore_kg || 0) / 1000;
    const feedDmt = (rep.feed_dry_ore_kg || beltWmt * 1000) / 1000;
    const concDmt = (rep.concentrate_dry_kg || 0) / 1000;
    const tailDmt = (rep.tailing_dry_kg || 0) / 1000;
    const waterT = Math.max(0, beltWmt - feedDmt);
    const moistPct = beltWmt > 0 ? Math.max(0, (waterT / beltWmt) * 100) : 0;

    const feedCuT = (rep.feed_cu_mg || 0) / 1e9;
    const concCuT = (rep.concentrate_cu_mg || 0) / 1e9;
    const tailCuT = (rep.tailing_cu_mg || 0) / 1e9;
    const unaccCuT = Math.abs(rep.unaccounted_cu_mg || 0) / 1e9;
    const smeltRecRatio = (rep.smelter_recovery_bps || 0) / 10000;
    const cathodeCuT = concCuT * smeltRecRatio;

    const feedAuKg = (rep.feed_au_ug || 0) / 1e9;
    const concAuKg = (rep.concentrate_au_ug || 0) / 1e9;
    const tailAuKg = (rep.tailing_au_ug || 0) / 1e9;
    const unaccAuKg = Math.abs(rep.unaccounted_au_ug || 0) / 1e9;
    const doreAuKg = concAuKg * smeltRecRatio;

    const solidsGapT = Math.abs(feedDmt - (concDmt + tailDmt));

    let concShare = 0.85;
    let tailShare = 0.12;
    let gapShare = 0.03;
    let primaryColor = p.copper;
    let smelterColor = p.gold;

    if (lens === 'dmt') {
      const denom = Math.max(1, feedDmt);
      concShare = Math.max(0.08, Math.min(0.45, concDmt / denom));
      gapShare = Math.max(0.03, Math.min(0.18, solidsGapT / denom));
      tailShare = Math.max(0.35, 1 - concShare - gapShare);
      primaryColor = p.steel;
      smelterColor = p.copper;
    } else if (lens === 'au') {
      const denom = Math.max(0.001, feedAuKg);
      concShare = Math.max(0.25, Math.min(0.90, concAuKg / denom));
      tailShare = Math.max(0.06, Math.min(0.55, tailAuKg / denom));
      gapShare = Math.max(0.03, Math.min(0.25, unaccAuKg / denom));
      primaryColor = p.gold;
      smelterColor = p.gold;
    } else {
      const denom = Math.max(0.001, feedCuT);
      concShare = Math.max(0.30, Math.min(0.90, concCuT / denom));
      tailShare = Math.max(0.06, Math.min(0.50, tailCuT / denom));
      gapShare = Math.max(0.03, Math.min(0.25, unaccCuT / denom));
      primaryColor = p.copper;
      smelterColor = p.gold;
    }
    const shareSum = concShare + tailShare + gapShare;
    concShare /= shareSum;
    tailShare /= shareSum;
    gapShare /= shareSum;

    const spineY = 22;
    const spineH = 82;
    const nodes = [
      {
        id: 'pit', x: xs[0], y: spineY, w: cardW, h: spineH, accent: p.steel,
        title: 'Pit Ore (WMT)',
        line1: lens === 'dmt'
          ? (pitWmt.toLocaleString('en-US', { maximumFractionDigits: 0 }) + ' t WMT')
          : (pitWmt.toLocaleString('en-US', { maximumFractionDigits: 0 }) + ' t wet'),
        line2: 'Belt var ' + fmtPct(rep.haulage_variance_bps, 2),
        exact: 'Pit: ' + (rep.pit_dispatch_ore_kg || 0).toLocaleString('en-US') + ' kg WMT | Belt: ' + (rep.crusher_belt_scale_ore_kg || 0).toLocaleString('en-US') + ' kg'
      },
      {
        id: 'feed', x: xs[1], y: spineY, w: cardW, h: spineH, accent: primaryColor,
        title: 'Mill Feed (DMT)',
        line1: lens === 'cu'
          ? (feedCuT.toFixed(1) + ' t Cu')
          : (lens === 'au' ? (feedAuKg.toFixed(1) + ' kg Au') : (feedDmt.toLocaleString('en-US', { maximumFractionDigits: 0 }) + ' t DMT')),
        line2: lens === 'dmt'
          ? (feedCuT.toFixed(1) + ' t Cu, ' + feedAuKg.toFixed(1) + ' kg Au')
          : (feedDmt.toLocaleString('en-US', { maximumFractionDigits: 0 }) + ' t dry'),
        exact: 'Feed: ' + (rep.feed_cu_mg || 0).toLocaleString('en-US') + ' mg Cu | ' + (rep.feed_au_ug || 0).toLocaleString('en-US') + ' ug Au'
      },
      {
        id: 'conc', x: xs[2], y: spineY, w: cardW, h: 74, accent: primaryColor,
        title: 'Concentrate',
        line1: lens === 'cu'
          ? (concCuT.toFixed(1) + ' t Cu (' + fmtPct(rep.cu_recovery_bps, 1) + ')')
          : (lens === 'au'
            ? (concAuKg.toFixed(1) + ' kg Au (' + fmtPct(rep.au_recovery_bps, 1) + ')')
            : (concDmt.toLocaleString('en-US', { maximumFractionDigits: 0 }) + ' t dry')),
        line2: lens === 'au'
          ? (concCuT.toFixed(1) + ' t Cu')
          : (concAuKg.toFixed(1) + ' kg Au (' + fmtPct(rep.au_recovery_bps, 1) + ')'),
        exact: 'Concentrate: ' + (rep.concentrate_cu_mg || 0).toLocaleString('en-US') + ' mg Cu | ' + (rep.concentrate_au_ug || 0).toLocaleString('en-US') + ' ug Au'
      },
      {
        id: 'tail', x: xs[2], y: 114, w: cardW, h: 70, accent: p.muted,
        title: 'Tailings',
        line1: lens === 'cu'
          ? (tailCuT.toFixed(1) + ' t Cu')
          : (lens === 'au' ? (tailAuKg.toFixed(1) + ' kg Au') : (tailDmt.toLocaleString('en-US', { maximumFractionDigits: 0 }) + ' t dry')),
        line2: lens === 'dmt'
          ? (tailCuT.toFixed(1) + ' t Cu residual')
          : (tailDmt.toLocaleString('en-US', { maximumFractionDigits: 0 }) + ' t dry'),
        exact: 'Tailings: ' + (rep.tailing_cu_mg || 0).toLocaleString('en-US') + ' mg Cu | ' + (rep.tailing_au_ug || 0).toLocaleString('en-US') + ' ug Au'
      },
      {
        id: 'gap', x: xs[2], y: 202, w: cardW, h: 70, accent: rep.closure_error_bps > 250 ? p.critSolid : p.okSolid,
        title: 'Unaccounted',
        line1: lens === 'cu'
          ? (unaccCuT.toFixed(2) + ' t Cu (' + fmtPct(rep.closure_error_bps, 2) + ')')
          : (lens === 'au'
            ? (unaccAuKg.toFixed(2) + ' kg Au (' + fmtPct(rep.au_closure_error_bps, 2) + ')')
            : (solidsGapT.toFixed(0) + ' t (' + fmtPct(rep.solids_closure_error_bps, 2) + ')')),
        line2: rep.closure_error_bps > 250 ? 'Exceeds 2.50% limit' : 'Within 2.50% limit',
        exact: 'Unaccounted: ' + (rep.unaccounted_cu_mg || 0).toLocaleString('en-US') + ' mg Cu | ' + (rep.unaccounted_au_ug || 0).toLocaleString('en-US') + ' ug Au'
      },
      {
        id: 'smelt', x: xs[3], y: spineY, w: cardW, h: spineH, accent: smelterColor,
        title: 'Cathode',
        line1: lens === 'au'
          ? (doreAuKg.toFixed(1) + ' kg Au')
          : (cathodeCuT.toFixed(1) + ' t Cu'),
        line2: 'Smelt ' + fmtPct(rep.smelter_recovery_bps, 1),
        exact: 'Cathode Cu Rec: ' + fmtPct(rep.smelter_recovery_bps, 2) + ' | Solids Gap: ' + fmtPct(rep.solids_closure_error_bps, 2)
      }
    ];
    state.sankeyNodes = nodes;

    const drawFilledRibbon = (x1, y1Top, y1Bot, x2, y2Top, y2Bot, colStart, colEnd, alpha) => {
      const cx = (x1 + x2) * 0.5;
      const grad = ctx.createLinearGradient(x1, 0, x2, 0);
      grad.addColorStop(0, colStart);
      grad.addColorStop(1, colEnd || colStart);

      ctx.save();
      ctx.globalAlpha = alpha !== undefined ? alpha : 0.20;
      ctx.fillStyle = grad;
      ctx.beginPath();
      ctx.moveTo(x1, y1Top);
      ctx.bezierCurveTo(cx, y1Top, cx, y2Top, x2, y2Top);
      ctx.lineTo(x2, y2Bot);
      ctx.bezierCurveTo(cx, y2Bot, cx, y1Bot, x1, y1Bot);
      ctx.closePath();
      ctx.fill();

      ctx.globalAlpha = 0.42;
      ctx.strokeStyle = colStart;
      ctx.lineWidth = 1;
      ctx.beginPath();
      ctx.moveTo(x1, y1Top);
      ctx.bezierCurveTo(cx, y1Top, cx, y2Top, x2, y2Top);
      ctx.moveTo(x1, y1Bot);
      ctx.bezierCurveTo(cx, y1Bot, cx, y2Bot, x2, y2Bot);
      ctx.stroke();
      ctx.restore();
    };

    const portPad = 8;
    const pitPortH = spineH - portPad * 2;
    const waterH = Math.max(5, Math.min(14, (moistPct / 20) * pitPortH));
    const dryH = pitPortH - waterH;

    drawFilledRibbon(
      nodes[0].x + nodes[0].w, nodes[0].y + portPad, nodes[0].y + portPad + dryH,
      nodes[1].x, nodes[1].y + portPad, nodes[1].y + portPad + dryH,
      p.steel, primaryColor, 0.19
    );

    const h2oX1 = nodes[0].x + nodes[0].w;
    const h2oY1Top = nodes[0].y + portPad + dryH;
    const h2oY1Bot = nodes[0].y + portPad + pitPortH;
    const h2oX2 = (nodes[0].x + nodes[0].w + nodes[1].x) * 0.5 + 14;
    const h2oY2 = nodes[0].y + nodes[0].h + 52;
    ctx.save();
    ctx.fillStyle = p.steel;
    ctx.globalAlpha = 0.20;
    ctx.beginPath();
    ctx.moveTo(h2oX1, h2oY1Top);
    ctx.bezierCurveTo(h2oX1 + 24, h2oY1Top, h2oX2, h2oY1Top + 18, h2oX2 + waterH * 0.45, h2oY2);
    ctx.lineTo(h2oX2 - waterH * 0.45, h2oY2);
    ctx.bezierCurveTo(h2oX2 - 8, h2oY1Bot + 16, h2oX1 + 14, h2oY1Bot, h2oX1, h2oY1Bot);
    ctx.closePath();
    ctx.fill();
    ctx.restore();

    ctx.fillStyle = p.steel;
    ctx.font = sansFont(600, 10.5);
    ctx.textAlign = 'center';
    ctx.fillText('-' + moistPct.toFixed(1) + '% H\u2082O', h2oX2, h2oY2 + 13);
    ctx.fillStyle = p.muted;
    ctx.font = sansFont(500, 10);
    ctx.fillText(Math.round(waterT).toLocaleString('en-US') + ' t water', h2oX2, h2oY2 + 26);

    const feedOutTop = nodes[1].y + portPad;
    const feedOutH = nodes[1].h - portPad * 2;
    let outCursor = feedOutTop;

    const hConc = Math.max(8, feedOutH * concShare);
    const hTail = Math.max(6, feedOutH * tailShare);

    const concInTop = nodes[2].y + portPad;
    const concInBot = Math.min(nodes[2].y + nodes[2].h - portPad, concInTop + Math.max(10, hConc));
    drawFilledRibbon(
      nodes[1].x + nodes[1].w, outCursor, outCursor + hConc,
      nodes[2].x, concInTop, concInBot,
      primaryColor, primaryColor, 0.22
    );
    outCursor += hConc;

    const tailInTop = nodes[3].y + portPad;
    const tailInBot = Math.min(nodes[3].y + nodes[3].h - portPad, tailInTop + Math.max(8, hTail));
    drawFilledRibbon(
      nodes[1].x + nodes[1].w, outCursor, outCursor + hTail,
      nodes[3].x, tailInTop, tailInBot,
      p.muted, p.muted, 0.18
    );
    outCursor += hTail;

    const gapCol = rep.closure_error_bps > 250 ? p.critSolid : p.okSolid;
    const gapInTop = nodes[4].y + portPad;
    const gapInBot = Math.min(nodes[4].y + nodes[4].h - portPad, gapInTop + Math.max(6, feedOutH - hConc - hTail));
    drawFilledRibbon(
      nodes[1].x + nodes[1].w, outCursor, feedOutTop + feedOutH,
      nodes[4].x, gapInTop, gapInBot,
      gapCol, gapCol, rep.closure_error_bps > 250 ? 0.24 : 0.18
    );

    const smInH = Math.max(10, (concInBot - concInTop) * Math.max(0.5, smeltRecRatio));
    drawFilledRibbon(
      nodes[2].x + nodes[2].w, concInTop, concInBot,
      nodes[5].x, nodes[5].y + portPad, nodes[5].y + portPad + smInH,
      primaryColor, smelterColor, 0.24
    );

    // Clean --surface station cards with 3px left accent bar and crisp sans text
    for (const n of nodes) {
      const hovered = state.sankeyHoverNode && state.sankeyHoverNode.id === n.id;
      ctx.fillStyle = p.surface;
      ctx.strokeStyle = hovered ? n.accent : p.hairlineStrong;
      ctx.lineWidth = hovered ? 1.5 : 1;
      roundRectPath(ctx, snap(n.x), snap(n.y), n.w, n.h, 10);
      ctx.fill();
      ctx.stroke();

      ctx.fillStyle = n.accent;
      roundRectPath(ctx, n.x + 1, n.y + 8, 3, n.h - 16, 1.5);
      ctx.fill();

      const textMaxW = Math.max(48, n.w - 22);
      ctx.save();
      ctx.beginPath();
      ctx.rect(n.x + 10, n.y, n.w - 14, n.h);
      ctx.clip();

      ctx.fillStyle = p.muted;
      ctx.font = sansFont(550, 11);
      ctx.textAlign = 'left';
      ctx.fillText(fitCanvasText(n.title, textMaxW), n.x + 13, n.y + 20);

      ctx.fillStyle = p.ink;
      ctx.font = sansFont(650, cardW < 120 ? 11.5 : 13);
      ctx.fillText(fitCanvasText(n.line1, textMaxW), n.x + 13, n.y + 40);

      ctx.fillStyle = p.ink2;
      ctx.font = sansFont(500, cardW < 120 ? 10.5 : 11.5);
      ctx.fillText(fitCanvasText(n.line2, textMaxW), n.x + 13, n.y + 58);
      ctx.restore();
    }
  }

  /* ---- Slender 6px Precision Metallurgical Margin Tracks ---- */
  function drawBalanceGauges(rep) {
    if (state.tab !== 'balance' || !rep || !el.balanceGaugesCanvas) return;
    const { ctx, width, height } = setupHiDPICanvas(el.balanceGaugesCanvas);
    ctx.clearRect(0, 0, width, height);

    const p = palette();
    const cuRec = (rep.cu_recovery_bps || 0) / 100;
    const auRec = rep.feed_au_ug > 0 ? (rep.au_recovery_bps || 0) / 100 : null;
    const cuClose = (rep.closure_error_bps || 0) / 100;
    const solids = (rep.solids_closure_error_bps || 0) / 100;
    const smeltRec = (rep.smelter_recovery_bps || 0) / 100;
    const fuelDrift = (rep.fuel_drift_bps || 0) / 100;

    const gauges = [
      {
        label: 'Cu Recovery',
        val: cuRec,
        valText: cuRec.toFixed(2) + '%',
        min: 70, max: 100, target: (rep.target_recovery_bps || 8800) / 100,
        dir: 'high',
        targetLabel: 'Target \u2265 ' + ((rep.target_recovery_bps || 8800) / 100).toFixed(0) + '%',
        ok: cuRec >= 85, warn: cuRec >= 84 && cuRec < 85,
        color: p.copper
      },
      {
        label: 'Au Recovery',
        val: auRec,
        valText: auRec !== null ? (auRec.toFixed(2) + '%') : 'N/A',
        min: 50, max: 100, target: 80,
        dir: 'high',
        targetLabel: 'Target \u2265 80%',
        ok: auRec === null || auRec >= 75, warn: auRec !== null && auRec >= 70 && auRec < 75,
        color: p.gold
      },
      {
        label: 'Cu Closure Gap',
        val: cuClose,
        valText: cuClose.toFixed(2) + '%',
        min: 0, max: 6, target: 2.5,
        dir: 'low',
        targetLabel: 'Limit \u2264 2.5%',
        ok: cuClose <= 2.0, warn: cuClose > 2.0 && cuClose <= 2.5,
        color: cuClose > 2.5 ? p.critSolid : p.okSolid
      },
      {
        label: 'Solids Closure',
        val: solids,
        valText: solids.toFixed(2) + '%',
        min: 0, max: 5, target: 2.0,
        dir: 'low',
        targetLabel: 'Limit \u2264 2.0%',
        ok: solids <= 1.5, warn: solids > 1.5 && solids <= 2.0,
        color: solids > 2.0 ? p.critSolid : p.okSolid
      },
      {
        label: 'Smelter Cathode',
        val: smeltRec,
        valText: smeltRec.toFixed(2) + '%',
        min: 88, max: 100, target: 95.5,
        dir: 'high',
        targetLabel: 'Min \u2265 95.5%',
        ok: smeltRec >= 96, warn: smeltRec >= 95.5 && smeltRec < 96,
        color: smeltRec < 95.5 ? p.critSolid : p.okSolid
      },
      {
        label: 'Fleet Fuel Drift',
        val: Math.max(0, fuelDrift),
        valText: (fuelDrift >= 0 ? '+' : '') + fuelDrift.toFixed(1) + '%',
        min: 0, max: 30, target: 18,
        dir: 'low',
        targetLabel: 'Limit \u2264 +18%',
        ok: fuelDrift <= 12, warn: fuelDrift > 12 && fuelDrift <= 18,
        color: fuelDrift > 18 ? p.critSolid : (fuelDrift > 12 ? p.warnSolid : p.okSolid)
      }
    ];

    const rowH = height / gauges.length;
    const padX = 2;
    const barW = Math.max(80, width - padX * 2);

    gauges.forEach((g, idx) => {
      const y = idx * rowH;
      const toneCol = g.ok ? g.color : (g.warn ? p.warnSolid : p.critSolid);

      ctx.font = sansFont(550, 12.5);
      ctx.fillStyle = p.ink;
      ctx.textAlign = 'left';
      ctx.fillText(g.label, padX, y + 17);

      ctx.textAlign = 'right';
      ctx.font = sansFont(500, 11.5);
      ctx.fillStyle = p.muted;
      const tgtW = ctx.measureText(g.targetLabel).width;
      ctx.fillText(g.targetLabel, width - padX, y + 17);

      ctx.font = sansFont(650, 12.5);
      ctx.fillStyle = g.val === null ? p.muted : (g.ok ? p.ink : toneCol);
      ctx.fillText(g.valText, width - padX - tgtW - 10, y + 17);

      const barY = y + 28;
      const barH = 6;
      const tFrac = Math.max(0, Math.min(1, (g.target - g.min) / (g.max - g.min)));
      const tx = padX + tFrac * barW;

      ctx.fillStyle = p.track;
      roundRectPath(ctx, padX, barY, barW, barH, 3);
      ctx.fill();

      ctx.save();
      roundRectPath(ctx, padX, barY, barW, barH, 3);
      ctx.clip();
      ctx.fillStyle = p.okTint;
      if (g.dir === 'high') {
        ctx.fillRect(tx, barY, Math.max(0, padX + barW - tx), barH);
      } else {
        ctx.fillRect(padX, barY, Math.max(0, tx - padX), barH);
      }
      ctx.restore();

      if (g.val !== null) {
        const frac = Math.max(0, Math.min(1, (g.val - g.min) / (g.max - g.min)));
        if (frac > 0.002) {
          ctx.fillStyle = toneCol;
          roundRectPath(ctx, padX, barY, Math.max(4, frac * barW), barH, 3);
          ctx.fill();
        } else {
          ctx.fillStyle = p.okSolid;
          roundRectPath(ctx, padX, barY - 2, 2.5, barH + 4, 1);
          ctx.fill();
        }
      }

      // Crisp 2px x 14px target threshold tick
      ctx.fillStyle = p.ink;
      ctx.globalAlpha = 0.72;
      roundRectPath(ctx, Math.round(tx) - 1, barY - 4, 2, 14, 1);
      ctx.fill();
      ctx.globalAlpha = 1;

      if (idx < gauges.length - 1) {
        const sy = snap(y + rowH);
        ctx.strokeStyle = p.gridLine;
        ctx.lineWidth = 1;
        ctx.beginPath();
        ctx.moveTo(0, sy);
        ctx.lineTo(width, sy);
        ctx.stroke();
      }
    });
  }

  async function callWhatIfAPI(saveSnapshot) {
    const btn = saveSnapshot ? el.btnWhatifSave : el.btnWhatifVerify;
    btn.disabled = true;
    try {
      const res = await apiFetch('/api/reconcile/whatif', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          input: buildWhatIfInput(),
          save: Boolean(saveSnapshot),
          cu_price_usd_per_t: Number(state.whatIf.cuPrice || 9500),
          au_price_usd_per_g: Number(state.whatIf.auPrice || 85)
        })
      });
      const msg = (res.verdict && res.verdict.headline ? res.verdict.headline : 'Exact integer balance verified.') +
        (res.saved_run_id ? (' Saved as ' + res.saved_run_id + '.') : '');
      renderBalanceFromWhatIf(res.report, res.estimated_impact_usd, msg);
      toast(saveSnapshot ? ('Saved snapshot ' + res.saved_run_id) : 'Verified exact Go math/big balance.', 'ok');
      if (saveSnapshot && res.saved_run_id) {
        await refreshRunsList(res.saved_run_id);
      }
    } catch (err) {
      toast('What-If failed: ' + err.message, 'crit');
    } finally {
      btn.disabled = false;
    }
  }

  /* ==================== WORKSPACE 5: GOVERNANCE & AUDIT ==================== */

  function renderDiffKpiStrip(payload) {
    if (!el.diffKpiStrip) return;
    clearEl(el.diffKpiStrip);
    if (!payload || !payload.diff) return;

    const { diff, baseRun, candRun, auDeltaBps } = payload;
    const baseRec = baseRun && baseRun.reconciliation;
    const candRec = candRun && candRun.reconciliation;
    const baseCu = baseRec && baseRec.feed_cu_mg > 0 ? (baseRec.cu_recovery_bps / 100).toFixed(1) + '%' : 'N/A';
    const candCu = candRec && candRec.feed_cu_mg > 0 ? (candRec.cu_recovery_bps / 100).toFixed(1) + '%' : 'N/A';
    const baseAu = baseRec && baseRec.feed_au_ug > 0 ? (baseRec.au_recovery_bps / 100).toFixed(1) + '%' : 'N/A';
    const candAu = candRec && candRec.feed_au_ug > 0 ? (candRec.au_recovery_bps / 100).toFixed(1) + '%' : 'N/A';
    const baseClose = baseRec && baseRec.feed_cu_mg > 0 ? (baseRec.closure_error_bps / 100).toFixed(2) + '%' : 'N/A';
    const candClose = candRec && candRec.feed_cu_mg > 0 ? (candRec.closure_error_bps / 100).toFixed(2) + '%' : 'N/A';
    const baseCrit = baseRun && Array.isArray(baseRun.alerts) ? baseRun.alerts.filter((a) => a.severity === 'CRITICAL').length : 0;
    const candCrit = candRun && Array.isArray(candRun.alerts) ? candRun.alerts.filter((a) => a.severity === 'CRITICAL').length : 0;

    const recDelta = (diff.recovery_delta_bps || 0) / 100;
    const closeDelta = (diff.closure_delta_bps || 0) / 100;
    const auDelta = auDeltaBps !== null ? (auDeltaBps / 100) : null;

    const cells = [
      {
        label: 'Health Score',
        delta: (diff.score_delta > 0 ? '+' : '') + diff.score_delta + ' pts',
        pair: diff.baseline_score + ' \u2192 ' + diff.candidate_score,
        tone: diff.score_delta < 0 ? 'crit' : (diff.score_delta > 0 ? 'ok' : 'muted')
      },
      {
        label: 'Cu Recovery',
        delta: (recDelta > 0 ? '+' : '') + recDelta.toFixed(2) + '%',
        pair: baseCu + ' \u2192 ' + candCu,
        tone: recDelta < -0.01 ? 'crit' : (recDelta > 0.01 ? 'ok' : 'muted')
      },
      {
        label: 'Au Recovery',
        delta: auDelta !== null ? ((auDelta > 0 ? '+' : '') + auDelta.toFixed(2) + '%') : 'N/A',
        pair: baseAu + ' \u2192 ' + candAu,
        tone: auDelta === null ? 'muted' : (auDelta < -0.01 ? 'crit' : (auDelta > 0.01 ? 'ok' : 'muted'))
      },
      {
        label: 'Closure Gap',
        delta: (closeDelta > 0 ? '+' : '') + closeDelta.toFixed(2) + '%',
        pair: baseClose + ' \u2192 ' + candClose,
        tone: closeDelta > 0.01 ? 'crit' : (closeDelta < -0.01 ? 'ok' : 'muted')
      },
      {
        label: 'Critical Alerts',
        delta: (diff.critical_delta > 0 ? '+' : '') + diff.critical_delta,
        pair: baseCrit + ' \u2192 ' + candCrit,
        tone: diff.critical_delta > 0 ? 'crit' : (diff.critical_delta < 0 ? 'ok' : 'muted')
      }
    ];

    for (const c of cells) {
      el.diffKpiStrip.appendChild(h('div', { className: 'diff-kpi-cell' }, [
        h('div', { className: 'diff-kpi-top' }, [
          h('span', { className: 'kpi-label', text: c.label }),
          h('strong', { className: 'diff-kpi-delta', dataset: { tone: c.tone }, text: c.delta })
        ]),
        h('span', { className: 'diff-kpi-pair', text: c.pair })
      ]));
    }
  }

  async function runDiffComparison() {
    if (!state.diffBaseId || !state.diffCandId) return;
    const seq = ++state.diffSeq;
    try {
      const [diff, baseRun, candRun] = await Promise.all([
        apiFetch('/api/diff?base=' + encodeURIComponent(state.diffBaseId) + '&cand=' + encodeURIComponent(state.diffCandId)),
        apiFetch('/api/runs/' + encodeURIComponent(state.diffBaseId)).catch(() => null),
        apiFetch('/api/runs/' + encodeURIComponent(state.diffCandId)).catch(() => null)
      ]);
      if (seq !== state.diffSeq) return;

      const baseAuBps = baseRun && baseRun.reconciliation && baseRun.reconciliation.feed_au_ug > 0
        ? baseRun.reconciliation.au_recovery_bps : null;
      const candAuBps = candRun && candRun.reconciliation && candRun.reconciliation.feed_au_ug > 0
        ? candRun.reconciliation.au_recovery_bps : null;
      const auDeltaBps = (baseAuBps !== null && candAuBps !== null) ? (candAuBps - baseAuBps) : null;

      state.lastDiffPayload = { diff, baseRun, candRun, auDeltaBps };

      if (el.ciGatePill) {
        el.ciGatePill.textContent = diff.regressed ? 'CI Gate: Regressed' : 'CI Gate: Pass';
        el.ciGatePill.dataset.tone = diff.regressed ? 'crit' : 'ok';
      }
      el.diffVerdictBanner.dataset.tone = diff.regressed ? 'crit' : 'ok';
      el.diffVerdictBanner.textContent = diff.regressed
        ? cleanProseUnits(diff.regression_reasons && diff.regression_reasons[0] ? diff.regression_reasons[0] : 'Degraded')
        : 'No Regression';

      renderDiffKpiStrip(state.lastDiffPayload);
      drawDiffChart(state.lastDiffPayload);
      renderDiffIssueList(el.diffNewList, diff.new_alerts || [], 'No new alerts.', state.diffCandId);
      renderDiffIssueList(el.diffResolvedList, diff.resolved_alerts || [], 'None resolved.', state.diffBaseId);
    } catch (err) {
      el.diffVerdictBanner.dataset.tone = 'crit';
      el.diffVerdictBanner.textContent = 'Diff failed: ' + err.message;
    }
  }

  function drawDiffChart(payload) {
    if (state.tab !== 'audit' || !el.diffChartCanvas) return;
    const { ctx, width, height } = setupHiDPICanvas(el.diffChartCanvas);
    ctx.clearRect(0, 0, width, height);

    const p = palette();
    if (!payload || !payload.diff) {
      ctx.fillStyle = p.muted;
      ctx.font = sansFont(500, 12.5);
      ctx.textAlign = 'center';
      ctx.fillText('Select two shifts to compare deltas.', width / 2, height / 2);
      return;
    }

    const diff = payload.diff;
    const auDeltaPct = payload.auDeltaBps !== null ? (payload.auDeltaBps / 100) : 0;
    const recDeltaPct = (diff.recovery_delta_bps || 0) / 100;
    const closeDeltaPct = (diff.closure_delta_bps || 0) / 100;

    const items = [
      {
        label: 'Health Score',
        deltaText: (diff.score_delta > 0 ? '+' : '') + diff.score_delta + ' pts',
        subText: diff.baseline_score + ' \u2192 ' + diff.candidate_score,
        norm: Math.max(-1, Math.min(1, diff.score_delta / 50)),
        rawSign: diff.score_delta
      },
      {
        label: 'Cu Recovery',
        deltaText: (recDeltaPct > 0 ? '+' : '') + recDeltaPct.toFixed(2) + '%',
        subText: 'Concentrator',
        norm: Math.max(-1, Math.min(1, recDeltaPct / 10)),
        rawSign: recDeltaPct
      },
      {
        label: 'Au Recovery',
        deltaText: payload.auDeltaBps !== null ? ((auDeltaPct > 0 ? '+' : '') + auDeltaPct.toFixed(2) + '%') : 'N/A',
        subText: 'Gold circuit',
        norm: payload.auDeltaBps !== null ? Math.max(-1, Math.min(1, auDeltaPct / 10)) : 0,
        rawSign: payload.auDeltaBps !== null ? auDeltaPct : 0
      },
      {
        label: 'Closure Gap',
        deltaText: (closeDeltaPct > 0 ? '+' : '') + closeDeltaPct.toFixed(2) + '%',
        subText: 'Lower is better',
        norm: Math.max(-1, Math.min(1, -closeDeltaPct / 5)),
        rawSign: -closeDeltaPct
      },
      {
        label: 'Critical Alerts',
        deltaText: (diff.critical_delta > 0 ? '+' : '') + diff.critical_delta,
        subText: 'Fewer is better',
        norm: Math.max(-1, Math.min(1, -diff.critical_delta / 5)),
        rawSign: -diff.critical_delta
      }
    ];

    const padT = 22;
    const padB = 6;
    const labelW = Math.min(144, Math.max(96, width * 0.22));
    const rightW = Math.min(110, Math.max(76, width * 0.18));
    const plotX = labelW + 10;
    const plotW = Math.max(76, width - labelW - rightW - 20);
    const zeroX = snap(plotX + plotW * 0.5);
    const halfW = plotW * 0.46;
    const rowH = (height - padT - padB) / items.length;

    ctx.font = sansFont(600, 10.5);
    ctx.fillStyle = p.crit;
    ctx.textAlign = 'left';
    ctx.fillText('\u2190 Degraded (-100%)', plotX, 13);
    ctx.fillStyle = p.muted;
    ctx.textAlign = 'center';
    ctx.fillText('0', zeroX, 13);
    ctx.fillStyle = p.ok;
    ctx.textAlign = 'right';
    ctx.fillText('(+100%) Improved \u2192', plotX + plotW, 13);

    ctx.save();
    ctx.strokeStyle = p.gridLine;
    ctx.lineWidth = 1;
    ctx.setLineDash([3, 3]);
    for (const gx of [snap(zeroX - halfW), snap(zeroX + halfW)]) {
      ctx.beginPath();
      ctx.moveTo(gx, padT - 2);
      ctx.lineTo(gx, height - padB);
      ctx.stroke();
    }
    ctx.restore();

    ctx.strokeStyle = p.hairlineStrong;
    ctx.lineWidth = 1;
    ctx.beginPath();
    ctx.moveTo(zeroX, padT - 2);
    ctx.lineTo(zeroX, height - padB);
    ctx.stroke();

    items.forEach((it, idx) => {
      const y = padT + idx * rowH;
      const midY = y + rowH * 0.5;

      ctx.fillStyle = p.ink;
      ctx.font = sansFont(600, 12);
      ctx.textAlign = 'left';
      ctx.fillText(it.label, 4, midY - 1);

      ctx.fillStyle = p.muted;
      ctx.font = sansFont(500, 10.5);
      ctx.fillText(it.subText, 4, midY + 12);

      ctx.fillStyle = p.track;
      roundRectPath(ctx, plotX, midY - 3, plotW, 6, 3);
      ctx.fill();

      const col = it.rawSign < -0.0001 ? p.critSolid : (it.rawSign > 0.0001 ? p.okSolid : p.muted);
      if (Math.abs(it.norm) > 0.01) {
        const bw = Math.max(6, Math.abs(it.norm) * halfW);
        const bx = it.norm >= 0 ? zeroX : zeroX - bw;
        ctx.fillStyle = col;
        roundRectPath(ctx, bx, midY - 3, bw, 6, 3);
        ctx.fill();
      } else {
        ctx.fillStyle = p.muted;
        ctx.beginPath();
        ctx.arc(zeroX, midY, 2.8, 0, Math.PI * 2);
        ctx.fill();
      }

      ctx.fillStyle = it.rawSign < -0.0001 ? p.crit : (it.rawSign > 0.0001 ? p.ok : p.muted);
      ctx.font = sansFont(600, 12);
      ctx.textAlign = 'right';
      ctx.fillText(it.deltaText, width - 4, midY + 4);

      if (idx < items.length - 1) {
        const sy = snap(y + rowH);
        ctx.strokeStyle = p.gridLine;
        ctx.lineWidth = 1;
        ctx.beginPath();
        ctx.moveTo(0, sy);
        ctx.lineTo(width, sy);
        ctx.stroke();
      }
    });
  }

  function renderDiffIssueList(container, list, emptyMsg, targetRunId) {
    clearEl(container);
    if (list.length === 0) {
      container.appendChild(h('div', { className: 'empty-state', text: emptyMsg }));
      return;
    }
    for (const a of list) {
      container.appendChild(h('button', {
        type: 'button',
        className: 'issue-chip-btn',
        onClick: async (e) => {
          const btn = e.currentTarget;
          try {
            if (targetRunId && targetRunId !== state.currentRunId) {
              await loadRun(targetRunId);
            }
            if (state.currentRun && findAssetSummary(state.currentRun, a.asset_id)) {
              openInspector(a.asset_id, btn);
            } else {
              toast('No unit curve for ' + a.asset_id + ' in this shift.', 'info');
            }
          } catch (err) {
            toast('Load failed: ' + err.message, 'crit');
          }
        }
      }, [
        h('span', { className: 'issue-chip-lead' }, [
          h('span', { className: 'ledger-rule', translate: 'no', text: a.rule_id }),
          h('strong', { translate: 'no', text: a.asset_id }),
          h('span', { text: cleanProseUnits(a.rule_title) })
        ]),
        h('span', { className: 'status-tag', dataset: { tone: severityTone(a.severity) }, text: titleCaseStatus(a.severity) })
      ]));
    }
  }

  function formatAuditDetailCompact(rawDetail) {
    const raw = String(rawDetail || '').trim();
    if (!raw) return '--';
    const ruleMatch = raw.match(/\brule=([^\s]+)/);
    const assetMatch = raw.match(/\basset=([^\s]+)/);
    const prioMatch = raw.match(/\bpriority=(\d+)/);
    if (ruleMatch || assetMatch) {
      return [
        ruleMatch ? ruleMatch[1] : '',
        assetMatch ? assetMatch[1] : '',
        prioMatch ? ('P' + prioMatch[1]) : ''
      ].filter(Boolean).join(', ');
    }
    const transMatch = raw.match(/\btransition=([^\s]+)/);
    if (transMatch) {
      const erpMatch = raw.match(/\berp_id=([^\s]+)/);
      const roleMatch = raw.match(/\brole=([^=]+?)(?=\s+(?:erp_id|note)=|$)/);
      const noteMatch = raw.match(/\bnote=(.+)$/);
      const parts = [transMatch[1].replace('->', ' \u2192 ')];
      if (erpMatch) parts.push(erpMatch[1]);
      if (roleMatch) parts.push(roleMatch[1].trim());
      if (noteMatch) {
        const n = noteMatch[1].trim();
        parts.push(n.length > 42 ? (n.slice(0, 41) + '\u2026') : n);
      }
      return parts.join(', ');
    }
    return cleanProseUnits(raw.length > 64 ? (raw.slice(0, 63) + '\u2026') : raw);
  }

  function parseAuditAssetTag(entry) {
    const raw = String(entry.detail || '');
    const m = raw.match(/\basset=([^\s]+)/);
    if (m) return m[1];
    return entry.target_id || entry.action;
  }

  function renderAuditSection(run) {
    const entries = Array.isArray(run.audit_log) ? run.audit_log : [];
    const valid = Boolean(run.audit_chain_valid);
    el.auditChainPill.textContent = valid ? ('Valid (' + entries.length + ')') : 'Chain Broken';
    el.auditChainPill.dataset.tone = valid ? 'ok' : 'crit';

    renderAuditChainVisual(entries, state.tamperedSeq);

    clearEl(el.auditTableBody);
    if (entries.length === 0) {
      el.auditTableBody.appendChild(h('tr', null, [
        h('td', { colspan: '7', text: 'No governance events recorded.' })
      ]));
      return;
    }
    for (const e of entries) {
      const shortHash = (e.hash || '').slice(0, 12) + '\u2026';
      el.auditTableBody.appendChild(h('tr', null, [
        h('td', { text: '#' + e.seq }),
        h('td', { text: fmtTimeUTC(e.timestamp) }),
        h('td', { text: e.actor }),
        h('td', { text: e.action }),
        h('td', { translate: 'no', text: e.target_id }),
        h('td', { text: formatAuditDetailCompact(e.detail), title: e.detail || '' }),
        h('td', null, [
          h('button', {
            type: 'button',
            className: 'btn btn-ghost btn-xs mono-code',
            translate: 'no',
            title: 'Copy full SHA-256 digest',
            text: shortHash,
            onClick: () => copyToClipboard(e.hash, 'Copied SHA-256 #' + e.seq)
          })
        ])
      ]));
    }
  }

  function renderAuditChainVisual(entries, brokenFromSeq) {
    clearEl(el.auditChainVisual);
    el.auditChainVisual.appendChild(h('div', { className: 'chain-node' }, [
      h('div', { className: 'chain-node-head' }, [
        h('span', { translate: 'no', text: 'GENESIS' }),
        h('span', { className: 'mono-inline', translate: 'no', text: '000000' })
      ]),
      h('div', { className: 'chain-node-ports' }, [
        h('span', { text: 'Root Anchor' })
      ])
    ]));

    let prevShort = 'GENESIS';
    for (const e of entries) {
      const broken = brokenFromSeq > 0 && e.seq >= brokenFromSeq;
      const isFracturePoint = brokenFromSeq > 0 && e.seq === brokenFromSeq;

      el.auditChainVisual.appendChild(h('span', {
        className: 'chain-link',
        dataset: { broken: isFracturePoint ? 'true' : 'false' },
        text: isFracturePoint ? '\u2500\u2571\u2572 BROKEN' : '\u2500\u25CF\u2500'
      }));

      const hashShort = (e.hash || '').slice(0, 8);
      const prevHashPort = !e.prev_hash
        ? prevShort
        : (String(e.prev_hash).toUpperCase() === 'GENESIS' ? 'GENESIS' : e.prev_hash.slice(0, 6));
      const assetTag = parseAuditAssetTag(e);

      el.auditChainVisual.appendChild(h('div', {
        className: 'chain-node',
        dataset: { tone: broken ? 'broken' : 'ok' },
        title: '#' + e.seq + ' ' + e.action + ' (' + e.target_id + ')'
      }, [
        h('div', { className: 'chain-node-head' }, [
          h('span', { translate: 'no', text: '#' + e.seq + ' ' + assetTag }),
          h('span', { text: broken ? '\u2717' : '\u2713' })
        ]),
        h('div', { className: 'chain-node-ports', translate: 'no' }, [
          h('span', { text: 'prev:' + prevHashPort }),
          h('span', { text: 'hash:' + hashShort })
        ])
      ]));
      prevShort = hashShort.slice(0, 6);
    }
  }

  function renderRuleCards(container, query) {
    clearEl(container);
    const q = (query || '').trim().toLowerCase();
    const list = state.rules.filter((r) => {
      if (!q) return true;
      return (r.id + ' ' + r.title + ' ' + r.category + ' ' + r.description + ' ' + (r.sap_damage_code || '')).toLowerCase().includes(q);
    });
    if (list.length === 0) {
      container.appendChild(h('div', { className: 'empty-state', text: 'No rules match filter.' }));
      return;
    }
    for (const r of list) {
      container.appendChild(h('div', { className: 'rule-card' }, [
        h('div', { className: 'rule-card-head' }, [
          h('strong', { className: 'rule-card-title' }, [
            h('span', { className: 'mono-inline', translate: 'no', text: r.id }),
            ' ' + cleanProseUnits(r.title)
          ]),
          h('span', { className: 'status-tag', dataset: { tone: severityTone(r.severity) }, text: titleCaseStatus(r.severity) })
        ]),
        h('p', { className: 'rule-card-desc', text: cleanProseUnits(r.description) }),
        h('div', {
          className: 'rule-card-meta',
          text: (r.sap_notif_type || 'N/A') + ' / ' + (r.sap_damage_code || 'N/A') + (r.generates_work_order ? ' — Auto-WO' : ' — Alert only')
        })
      ]));
    }
  }

  async function copyToClipboard(text, msg) {
    try {
      if (navigator.clipboard && navigator.clipboard.writeText) {
        await navigator.clipboard.writeText(text);
        toast(msg, 'ok');
        return;
      }
    } catch (_err) {
      // fallback
    }
    toast('Hash: ' + text, 'info');
  }

  /* ==================== REDRAW & EVENTS ==================== */

  function redrawVisibleCanvases() {
    if (state.tab === 'overview') {
      if (state.currentRun) {
        drawHealthGauge(state.currentRun);
        drawSeverityBar(state.currentRun);
      }
    }
    if (state.tab === 'fleet') {
      if (state.dockView === 'fleet') drawAllSparklines();
      if (state.dockView === 'margins') drawBulletChart();
    }
    if (state.tab === 'live') {
      drawLiveOscilloscope();
      drawScrubber();
    }
    if (state.tab === 'balance' && state.sankeyLastReport) {
      drawSankeyDiagram(state.sankeyLastReport);
      drawBalanceGauges(state.sankeyLastReport);
    }
    if (state.tab === 'audit' && state.lastDiffPayload) {
      drawDiffChart(state.lastDiffPayload);
    }
    if (state.inspectorOpen) drawInspectorChart();
  }

  function openRulesModal(openerEl) {
    const trigger = openerEl || document.activeElement;
    state.rulesModalOpener = (trigger && el.exportMenu && el.exportMenu.contains(trigger))
      ? (el.exportMenu.querySelector('summary') || trigger)
      : trigger;
    setSidebarOpen(false);
    el.rulesModalBackdrop.classList.remove('hidden');
    el.exportMenu.open = false;
    renderRuleCards(el.modalRulesList, el.modalRulesSearch.value);
    el.modalRulesSearch.focus();
  }

  function closeRulesModal() {
    el.rulesModalBackdrop.classList.add('hidden');
    const target = state.rulesModalOpener;
    state.rulesModalOpener = null;
    if (target && target.isConnected && typeof target.focus === 'function') {
      target.focus();
    }
  }

  function openGuideModal(openerEl) {
    if (!el.guideModalBackdrop || !el.guideModal) return;
    state.guideModalOpener = openerEl || document.activeElement;
    setSidebarOpen(false);
    if (el.exportMenu) el.exportMenu.open = false;
    el.guideModalBackdrop.classList.remove('hidden');
    el.guideModal.focus();
  }

  function closeGuideModal() {
    if (!el.guideModalBackdrop) return;
    el.guideModalBackdrop.classList.add('hidden');
    const target = state.guideModalOpener;
    state.guideModalOpener = null;
    if (target && target.isConnected && typeof target.focus === 'function') {
      target.focus();
    }
  }

  function wireEventListeners() {
    el.tabButtons.forEach((btn, idx) => {
      btn.addEventListener('click', () => switchTab(btn.dataset.tab));
      btn.addEventListener('keydown', (e) => {
        if (e.key === 'ArrowDown' || e.key === 'ArrowRight' || e.key === 'ArrowUp' || e.key === 'ArrowLeft') {
          e.preventDefault();
          const dir = (e.key === 'ArrowDown' || e.key === 'ArrowRight') ? 1 : -1;
          const next = el.tabButtons[(idx + dir + el.tabButtons.length) % el.tabButtons.length];
          next.focus();
          switchTab(next.dataset.tab);
        }
      });
    });

    if (el.btnSidebarToggle) {
      el.btnSidebarToggle.addEventListener('click', () => setSidebarOpen(!state.sidebarOpen));
    }
    if (el.sidebarBackdrop) {
      el.sidebarBackdrop.addEventListener('click', () => setSidebarOpen(false));
    }
    if (el.btnQuickSearch) {
      el.btnQuickSearch.addEventListener('click', () => {
        setSidebarOpen(false);
        if (state.tab !== 'overview') switchTab('overview');
        if (el.filterSearch) {
          el.filterSearch.focus();
          el.filterSearch.select();
        }
      });
    }
    if (el.ctaOpenFleet) {
      el.ctaOpenFleet.addEventListener('click', () => switchTab('fleet'));
    }

    el.runSelect.addEventListener('change', () => {
      loadRun(el.runSelect.value).catch((err) => toast(err.message, 'crit'));
    });

    el.btnDeleteRun.addEventListener('click', async () => {
      if (!state.currentRunId || state.currentRunId.startsWith('seed-')) return;
      const target = state.currentRunId;
      try {
        await apiFetch('/api/runs/' + encodeURIComponent(target), { method: 'DELETE' });
        toast('Deleted shift ' + target, 'ok');
        await refreshRunsList('');
      } catch (err) {
        toast('Delete failed: ' + err.message, 'crit');
      }
    });

    el.roleSelect.addEventListener('change', () => {
      state.personaKey = el.roleSelect.value;
      if (state.currentRun) renderDecisionQueue(state.currentRun);
      if (state.inspectorOpen && state.inspectorAssetId) renderInspectorContent(state.inspectorAssetId);
      const p = currentPersona();
      toast('Role: ' + p.fullName + ' (' + p.roleLabel + ')', 'info', 'role');
    });

    el.btnTheme.addEventListener('click', () => {
      const isDark = document.documentElement.dataset.theme === 'dark';
      applyTheme(isDark ? 'light' : 'dark');
    });

    el.btnOpenRules.addEventListener('click', (e) => openRulesModal(e.currentTarget));
    if (el.btnRailRules) {
      el.btnRailRules.addEventListener('click', (e) => openRulesModal(e.currentTarget));
    }
    if (el.btnAuditOpenRules) {
      el.btnAuditOpenRules.addEventListener('click', (e) => openRulesModal(e.currentTarget));
    }
    document.addEventListener('click', (e) => {
      if (el.exportMenu && el.exportMenu.open && !el.exportMenu.contains(e.target)) {
        el.exportMenu.open = false;
      }
    });
    el.btnCloseRules.addEventListener('click', closeRulesModal);
    el.rulesModalBackdrop.addEventListener('click', (e) => {
      if (e.target === el.rulesModalBackdrop) closeRulesModal();
    });
    el.modalRulesSearch.addEventListener('input', () => renderRuleCards(el.modalRulesList, el.modalRulesSearch.value));
    el.inlineRulesSearch.addEventListener('input', () => {
      if (el.inlineRulesDetails && el.inlineRulesSearch.value.trim()) {
        el.inlineRulesDetails.open = true;
      }
      renderRuleCards(el.inlineRulesList, el.inlineRulesSearch.value);
    });

    if (el.btnOpenGuide) {
      el.btnOpenGuide.addEventListener('click', (e) => openGuideModal(e.currentTarget));
    }
    if (el.btnTopbarGuide) {
      el.btnTopbarGuide.addEventListener('click', (e) => openGuideModal(e.currentTarget));
    }
    if (el.btnCloseGuide) {
      el.btnCloseGuide.addEventListener('click', closeGuideModal);
    }
    if (el.guideModalBackdrop) {
      el.guideModalBackdrop.addEventListener('click', (e) => {
        if (e.target === el.guideModalBackdrop) closeGuideModal();
      });
    }

    // Overview KPI interactive navigation & role priority controls
    if (el.kpiCardAssets) {
      el.kpiCardAssets.addEventListener('click', () => switchTab('fleet'));
    }
    if (el.kpiCardDecisions) {
      el.kpiCardDecisions.addEventListener('click', () => {
        if (el.decisionSection) {
          el.decisionSection.scrollIntoView({ behavior: prefersReducedMotion() ? 'auto' : 'smooth', block: 'start' });
        }
      });
    }
    if (el.kpiCardRecovery) {
      el.kpiCardRecovery.addEventListener('click', () => switchTab('balance'));
    }
    if (el.kpiCardClosure) {
      el.kpiCardClosure.addEventListener('click', () => switchTab('balance'));
    }
    if (el.btnRoleSort) {
      el.btnRoleSort.addEventListener('click', () => {
        state.roleFocusFirst = !state.roleFocusFirst;
        if (state.currentRun) renderDecisionQueue(state.currentRun);
        else updateRoleFocusBar();
      });
    }
    if (el.btnJumpBalance) {
      el.btnJumpBalance.addEventListener('click', () => switchTab('balance'));
    }

    // Overview actions & filters
    el.ctaWatchLive.addEventListener('click', () => {
      switchTab('live');
      if (!state.liveState || !state.liveState.live_sim_running) {
        el.btnLiveToggle.click();
      }
    });
    el.subTabs.forEach((btn, idx) => {
      btn.addEventListener('click', () => {
        state.decisionView = btn.dataset.view;
        el.subTabs.forEach((b) => {
          const active = b === btn;
          b.classList.toggle('is-active', active);
          b.setAttribute('aria-selected', active ? 'true' : 'false');
        });
        if (state.currentRun) renderDecisionQueue(state.currentRun);
      });
      btn.addEventListener('keydown', (e) => {
        if (e.key === 'ArrowRight' || e.key === 'ArrowLeft') {
          e.preventDefault();
          const dir = e.key === 'ArrowRight' ? 1 : -1;
          const next = el.subTabs[(idx + dir + el.subTabs.length) % el.subTabs.length];
          next.focus();
          next.click();
        }
      });
    });
    el.filterZone.addEventListener('change', () => {
      setZoneFilterAll(el.filterZone.value);
    });
    el.stageChips.forEach((chip) => {
      chip.addEventListener('click', () => {
        setZoneFilterAll(chip.dataset.zoneChip || 'all');
      });
    });
    el.filterSearch.addEventListener('input', () => {
      state.searchQuery = el.filterSearch.value;
      if (state.currentRun) renderDecisionQueue(state.currentRun);
    });

    // Fleet workspace controls
    el.dockTabs.forEach((btn) => {
      btn.addEventListener('click', () => switchDockView(btn.dataset.dock));
    });
    const refreshFleetViews = () => {
      if (!state.currentRun) return;
      renderProcessFlow(state.currentRun);
      renderUnitsMatrix(state.currentRun);
      buildBulletData(state.currentRun);
      window.requestAnimationFrame(() => {
        drawAllSparklines();
        drawBulletChart();
      });
    };
    if (el.fleetStageFilter) {
      el.fleetStageFilter.addEventListener('change', () => {
        state.fleetStageFilter = el.fleetStageFilter.value || 'all';
        refreshFleetViews();
      });
    }
    if (el.fleetStatusFilter) {
      el.fleetStatusFilter.addEventListener('change', () => {
        state.fleetStatusFilter = el.fleetStatusFilter.value || 'all';
        refreshFleetViews();
      });
    }

    // Live Lab Controls
    el.btnLiveToggle.addEventListener('click', async () => {
      const running = state.liveState && state.liveState.live_sim_running;
      el.btnLiveToggle.disabled = true;
      try {
        const body = running
          ? { action: 'stop' }
          : { action: 'start', scenario: el.liveSimScenario.value, interval_ms: Number(el.liveSimSpeed.value || 900) };
        const st = await apiFetch('/api/live/sim', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(body)
        });
        applyLiveState(st);
        toast(running ? 'Stopped live stream.' : 'Live stream started.', running ? 'info' : 'ok');
      } catch (err) {
        toast('Live sim error: ' + err.message, 'crit');
      } finally {
        el.btnLiveToggle.disabled = false;
      }
    });

    if (el.btnLiveFreeze) {
      el.btnLiveFreeze.addEventListener('click', toggleLiveFreeze);
    }

    el.btnInjectFault.addEventListener('click', async () => {
      el.btnInjectFault.disabled = true;
      try {
        const st = await apiFetch('/api/live/sim', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ action: 'inject_fault', fault: el.liveFaultSelect.value })
        });
        applyLiveState(st);
        toast('Injected ' + el.liveFaultSelect.value, 'warn');
        await syncRunsSelectorOnly();
      } catch (err) {
        toast('Fault inject failed: ' + err.message, 'crit');
      } finally {
        el.btnInjectFault.disabled = false;
      }
    });

    el.btnOpenLiveRun.addEventListener('click', async () => {
      if (state.liveState && state.liveState.active_run_id) {
        await refreshRunsList(state.liveState.active_run_id);
        switchTab('overview');
      }
    });

    el.btnReplayToggle.addEventListener('click', () => {
      if (state.replayPlaying) stopShiftReplay();
      else startShiftReplay();
    });

    el.btnClearFeed.addEventListener('click', () => {
      state.liveFeed = [];
      renderLiveFeed();
    });

    el.btnChaosLte.addEventListener('click', async () => {
      const nextCut = !(state.liveState && state.liveState.lte_cut);
      try {
        const res = await apiFetch('/api/live/chaos', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ action: 'lte_cut', enabled: nextCut })
        });
        applyLiveState(res.state);
        toast(nextCut ? 'Pit LTE cut — buffering in WAL.' : 'Pit LTE restored.', nextCut ? 'warn' : 'ok');
      } catch (err) {
        toast(err.message, 'crit');
      }
    });

    el.btnChaosFlush.addEventListener('click', async () => {
      try {
        const res = await apiFetch('/api/live/chaos', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ action: 'flush_edge' })
        });
        applyLiveState(res.state);
        toast('Edge WAL flushed with idempotent deduplication.', 'ok');
        await syncRunsSelectorOnly();
      } catch (err) {
        toast(err.message, 'crit');
      }
    });

    el.btnChaosBurst.addEventListener('click', async () => {
      try {
        const res = await apiFetch('/api/live/chaos', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ action: 'send_burst', scenario: el.liveSimScenario.value, seed: state.burstSeed++ })
        });
        applyLiveState(res.state);
        toast('Sent 5-tick live burst.', 'ok');
        await syncRunsSelectorOnly();
      } catch (err) {
        toast(err.message, 'crit');
      }
    });

    el.btnChaosTorn.addEventListener('click', async () => {
      try {
        const res = await apiFetch('/api/live/chaos', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ action: 'inject_torn_wal' })
        });
        applyLiveState(res.state);
        if (res.torn_wal) {
          el.chaosWalLed.dataset.tone = 'ok';
          el.chaosWalBadge.textContent = 'Recovered (' + res.torn_wal.corrupt_truncated + ')';
          el.chaosWalBadge.dataset.tone = 'ok';
          el.chaosWalResult.textContent = 'Truncated ' + res.torn_wal.corrupt_truncated + ' tail (' +
            res.torn_wal.bytes_before + 'B \u2192 ' + res.torn_wal.bytes_after + 'B), ' +
            res.torn_wal.frames_recovered + ' intact';
        }
        toast('Torn WAL tail truncated cleanly.', 'ok');
      } catch (err) {
        toast(err.message, 'crit');
      }
    });

    el.btnChaosSap.addEventListener('click', async () => {
      const nextOutage = !(state.liveState && state.liveState.sap_outage);
      try {
        const res = await apiFetch('/api/live/chaos', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ action: 'sap_outage', enabled: nextOutage })
        });
        applyLiveState(res.state);
        toast(nextOutage ? 'Mock SAP returning 503.' : 'Mock SAP restored.', nextOutage ? 'warn' : 'ok');
      } catch (err) {
        toast(err.message, 'crit');
      }
    });

    // Semantic <label for="upload-file-input"> handles click natively; attach drag-and-drop & file change
    el.uploadDropzone.addEventListener('dragover', (e) => {
      e.preventDefault();
      el.uploadDropzone.classList.add('is-dragover');
    });
    el.uploadDropzone.addEventListener('dragleave', () => el.uploadDropzone.classList.remove('is-dragover'));
    el.uploadDropzone.addEventListener('drop', (e) => {
      e.preventDefault();
      el.uploadDropzone.classList.remove('is-dragover');
      if (e.dataTransfer && e.dataTransfer.files && e.dataTransfer.files[0]) {
        handleFileUpload(e.dataTransfer.files[0]);
      }
    });
    el.uploadFileInput.addEventListener('change', () => {
      if (el.uploadFileInput.files && el.uploadFileInput.files[0]) {
        handleFileUpload(el.uploadFileInput.files[0]);
      }
    });

    el.btnGenShift.addEventListener('click', async () => {
      el.btnGenShift.disabled = true;
      try {
        const run = await apiFetch('/api/runs/simulate', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({
            scenario: el.genScenario.value,
            seed: Number(el.genSeed.value || 77),
            simulate_torn_wal: Boolean(el.genTornWal.checked)
          })
        });
        toast('Generated ' + run.run_id + ' (' + run.health_score + '/100)', 'ok');
        await refreshRunsList(run.run_id);
        switchTab('overview');
      } catch (err) {
        toast('Generate failed: ' + err.message, 'crit');
      } finally {
        el.btnGenShift.disabled = false;
      }
    });

    // Metal Balance Material Lens Switcher + Sliders + Sankey Hover
    el.sankeyLensTabs.forEach((btn) => {
      btn.addEventListener('click', () => {
        state.sankeyLens = btn.dataset.lens || 'cu';
        el.sankeyLensTabs.forEach((b) => {
          const active = b === btn;
          b.classList.toggle('is-active', active);
          b.setAttribute('aria-selected', active ? 'true' : 'false');
        });
        if (state.sankeyLastReport) drawSankeyDiagram(state.sankeyLastReport);
      });
    });

    const sliderBindings = [
      [el.slMoisture, 'moisturePct'],
      [el.slCuGrade, 'cuGradePct'],
      [el.slAuGrade, 'auGradeGt'],
      [el.slBeltVar, 'beltVarPct'],
      [el.slCuRec, 'cuRecPct'],
      [el.slClosureSim, 'closureGapPct'],
      [el.slSmeltRec, 'smeltRecPct'],
      [el.inpCuPrice, 'cuPrice'],
      [el.inpAuPrice, 'auPrice']
    ];
    for (const [inputEl, key] of sliderBindings) {
      inputEl.addEventListener('input', () => {
        state.whatIf[key] = Number(inputEl.value);
        updateSliderReadouts();
        renderBalanceFromWhatIf();
      });
    }
    el.btnWhatifReset.addEventListener('click', () => {
      if (state.currentRun) {
        syncWhatIfFromRun(state.currentRun);
        renderBalanceFromWhatIf(
          state.currentRun.reconciliation || undefined,
          state.currentRun.reconciliation && state.currentRun.verdict ? state.currentRun.verdict.estimated_impact_usd : undefined,
          state.currentRun.reconciliation ? 'Exact shift mass balance loaded (Go int64)' : 'No shift assay batch loaded — interactive sandbox'
        );
        toast('Reset to shift values.', 'info');
      }
    });
    el.btnWhatifVerify.addEventListener('click', () => callWhatIfAPI(false));
    el.btnWhatifSave.addEventListener('click', () => callWhatIfAPI(true));

    el.sankeyCanvas.addEventListener('pointermove', (e) => {
      const rect = el.sankeyCanvas.getBoundingClientRect();
      const px = e.clientX - rect.left;
      const py = e.clientY - rect.top;
      const hit = state.sankeyNodes.find((n) => px >= n.x && px <= n.x + n.w && py >= n.y && py <= n.y + n.h) || null;
      if (hit !== state.sankeyHoverNode) {
        state.sankeyHoverNode = hit;
        el.sankeyHoverReadout.textContent = hit ? hit.exact : 'Hover any station to inspect exact integer accounting (mg Cu / ug Au)';
        drawSankeyDiagram(state.sankeyLastReport);
      }
    });
    el.sankeyCanvas.addEventListener('pointerleave', () => {
      state.sankeyHoverNode = null;
      el.sankeyHoverReadout.textContent = 'Hover any station to inspect exact integer accounting (mg Cu / ug Au)';
      drawSankeyDiagram(state.sankeyLastReport);
    });

    // Compare & Audit
    el.diffBaseSelect.addEventListener('change', () => {
      state.diffBaseId = el.diffBaseSelect.value;
      runDiffComparison();
    });
    el.diffCandSelect.addEventListener('change', () => {
      state.diffCandId = el.diffCandSelect.value;
      runDiffComparison();
    });
    el.btnDiffSwap.addEventListener('click', () => {
      const tmp = state.diffBaseId;
      state.diffBaseId = state.diffCandId;
      state.diffCandId = tmp;
      el.diffBaseSelect.value = state.diffBaseId;
      el.diffCandSelect.value = state.diffCandId;
      runDiffComparison();
    });

    el.btnAuditVerify.addEventListener('click', async () => {
      if (!state.currentRunId) return;
      try {
        const res = await apiFetch('/api/runs/' + encodeURIComponent(state.currentRunId) + '/audit/verify');
        state.tamperedSeq = 0;
        el.tamperResultBanner.dataset.tone = res.valid ? 'ok' : 'crit';
        el.tamperResultBanner.textContent = res.valid
          ? ('Passed — Verified all ' + res.entries + ' SHA-256 chain entries live from disk.')
          : ('Failed — ' + res.error);
        el.tamperResultBanner.classList.remove('hidden');
        if (state.currentRun) renderAuditChainVisual(state.currentRun.audit_log || [], 0);
        toast(res.valid ? 'Audit chain verified.' : 'Audit chain broken!', res.valid ? 'ok' : 'crit');
      } catch (err) {
        toast(err.message, 'crit');
      }
    });

    el.btnAuditTamper.addEventListener('click', async () => {
      if (!state.currentRunId) return;
      try {
        const res = await apiFetch('/api/runs/' + encodeURIComponent(state.currentRunId) + '/audit/tamper-test', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: '{}'
        });
        state.tamperedSeq = res.detected_broken ? (res.tampered_seq || 1) : 0;
        el.tamperResultBanner.dataset.tone = res.detected_broken ? 'crit' : 'ok';
        el.tamperResultBanner.textContent = res.detected_broken
          ? ('Tamper caught — Mutating #' + res.tampered_seq + ' broke SHA-256 (' + res.verification_err + '). Stored chain intact: ' + res.original_valid + '.')
          : 'No audit entries yet — approve a work order first.';
        el.tamperResultBanner.classList.remove('hidden');
        if (state.currentRun) renderAuditChainVisual(state.currentRun.audit_log || [], state.tamperedSeq);
      } catch (err) {
        toast(err.message, 'crit');
      }
    });

    // Inspector Sheet close + Section Tabs + Global Keyboard Shortcuts
    el.inspectorSectionTabs.forEach((btn) => {
      btn.addEventListener('click', () => switchInspectorSection(btn.dataset.inspTab));
    });
    el.btnCloseInspector.addEventListener('click', () => closeInspector(0));
    el.inspectorBackdrop.addEventListener('click', () => closeInspector(0));

    window.addEventListener('keydown', (e) => {
      const tag = document.activeElement ? document.activeElement.tagName : '';
      const inInput = tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT';

      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        setSidebarOpen(false);
        if (state.tab !== 'overview') switchTab('overview');
        el.filterSearch.focus();
        el.filterSearch.select();
        return;
      }
      if (e.code === 'Space' && state.tab === 'live' && !inInput && !state.inspectorOpen) {
        e.preventDefault();
        toggleLiveFreeze();
        return;
      }
      if (e.key === 'Escape') {
        if (state.inspectorOpen) closeInspector(0);
        if (!el.rulesModalBackdrop.classList.contains('hidden')) closeRulesModal();
        if (el.guideModalBackdrop && !el.guideModalBackdrop.classList.contains('hidden')) closeGuideModal();
        if (el.exportMenu.open) el.exportMenu.open = false;
        if (state.sidebarOpen) setSidebarOpen(false);
      }
    });

    window.addEventListener('resize', () => {
      if (window.innerWidth > 1024 && state.sidebarOpen) {
        setSidebarOpen(false);
      }
      if (state.resizeTimer) clearTimeout(state.resizeTimer);
      state.resizeTimer = window.setTimeout(() => {
        state.resizeTimer = 0;
        redrawVisibleCanvases();
      }, 60);
    });

    if (typeof ResizeObserver === 'function') {
      const ro = new ResizeObserver(() => {
        if (state.resizeTimer) clearTimeout(state.resizeTimer);
        state.resizeTimer = window.setTimeout(() => {
          state.resizeTimer = 0;
          redrawVisibleCanvases();
        }, 40);
      });
      const mainShell = document.querySelector('.workspace-shell');
      if (mainShell) ro.observe(mainShell);
    }

    window.addEventListener('beforeunload', () => {
      if (state.liveSource) state.liveSource.close();
      stopShiftReplay();
      if (state.syncRunsTimer) clearTimeout(state.syncRunsTimer);
      if (state.softRefreshTimer) clearTimeout(state.softRefreshTimer);
      if (state.liveStateTimer) clearTimeout(state.liveStateTimer);
      if (state.resizeTimer) clearTimeout(state.resizeTimer);
    });
  }

  /* ==================== BOOTSTRAP ==================== */

  async function init() {
    initTheme();
    wireEventListeners();
    setupBulletChartInteraction();
    setupInspectorDrag();
    setupInspectorChartHover();
    setupOscilloscopeHover();
    setupScrubberDrag();
    renderLiveFeed();

    const hash = readHashParams();
    const initialTab = hash.tab && el.panels[hash.tab] ? hash.tab : 'overview';
    switchTab(initialTab, true);

    try {
      const rules = await apiFetch('/api/rules');
      state.rules = Array.isArray(rules) ? rules : [];
      renderRuleCards(el.inlineRulesList, '');
    } catch (_err) {
      state.rules = [];
    }

    try {
      await refreshRunsList(hash.run || '');
    } catch (err) {
      toast('Failed to load runs: ' + err.message, 'crit');
    }

    await refreshLiveState();
    connectLiveSSE();
    switchTab(initialTab, true);
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', init);
  } else {
    init();
  }
})();
