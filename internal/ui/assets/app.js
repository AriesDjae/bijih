(() => {
  'use strict';

  /* ==================== CONSTANTS & DOMAIN HELPERS ==================== */

  const PERSONAS = {
    k3_supervisor: { actor: 'rina-pratama', name: 'Rina', fullName: 'Rina Pratama', roleLabel: 'K3 Supervisor', shortLabel: 'Rina · K3' },
    maintenance_planner: { actor: 'budi-santoso', name: 'Budi', fullName: 'Budi Santoso', roleLabel: 'Maintenance Planner', shortLabel: 'Budi · Maint.' },
    shift_lead: { actor: 'dian-kusuma', name: 'Dian', fullName: 'Dian Kusuma', roleLabel: 'Shift Lead', shortLabel: 'Dian · Lead' },
    plant_engineer: { actor: 'hendra-wijaya', name: 'Hendra', fullName: 'Hendra Wijaya', roleLabel: 'Plant Engineer', shortLabel: 'Hendra · Plant' }
  };

  const STAGES = [
    { zone: 'open_pit', code: '01', short: 'PIT', label: 'Open Pit' },
    { zone: 'crushing', code: '02', short: 'CRUSH', label: 'Crushing' },
    { zone: 'concentrator', code: '03', short: 'MILL', label: 'Concentrator' },
    { zone: 'smelter', code: '04', short: 'SMELT', label: 'Smelter' }
  ];

  const METRIC_DEFS = [
    { key: 'coolant_temp_c', label: 'Coolant', unit: '°C', limit: 108, limitDir: 'high', colorKey: 'crit' },
    { key: 'vibration_mms', label: 'Vibration', unit: 'mm/s', limit: 7.5, limitDir: 'high', ewmaKey: 'vibration_ewma', colorKey: 'copper' },
    { key: 'tire_tkph', label: 'TKPH', unit: 'TKPH', limit: 1150, limitDir: 'high', colorKey: 'warn' },
    { key: 'oil_pressure_kpa', label: 'Oil Press.', unit: 'kPa', limit: 180, limitDir: 'low', colorKey: 'info' },
    { key: 'fatigue_score', label: 'Fatigue', unit: 'pts', limit: 85, limitDir: 'high', colorKey: 'crit' },
    { key: 'so2_ppm', label: 'SO2', unit: 'ppm', limit: 250, limitDir: 'high', colorKey: 'crit' },
    { key: 'matte_temp_c', label: 'Matte', unit: '°C', limit: 1310, limitLow: 1180, limitDir: 'band', colorKey: 'copper' },
    { key: 'specific_energy_kwh_per_t', label: 'SAG Energy', unit: 'kWh/t', limit: 15.0, limitDir: 'high', colorKey: 'warn' },
    { key: 'speed_kmh', label: 'Speed', unit: 'km/h', limit: 35, limitDir: 'high', colorKey: 'info' },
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
    personaKey: 'k3_supervisor',
    decisionView: 'action',
    zoneFilter: 'all',
    searchQuery: '',
    busyWOs: new Set(),
    woNotes: new Map(),
    expandedNoteWO: null, // { woId, action }

    // Overview interactive bullet chart
    bulletRows: [],
    bulletHoverIdx: -1,
    sparklineEntries: [],

    // Inspector Sheet
    inspectorOpen: false,
    inspectorAssetId: '',
    inspectorMetricKey: '',
    inspectorHoverIdx: -1,
    inspectorOpener: null,
    inspectorAnim: null,

    // Live Lab & SSE
    liveState: null,
    liveSource: null,
    liveFeed: [],
    liveSeries: [],
    replaySource: null,
    replayPlaying: false,
    replayTicks: [],
    replayIndex: 0,
    scrubberProgress: 0,
    scrubberDragOffset: 0,

    // What-If & Sankey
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
    tamperedSeq: 0,

    // Flow conduit animation
    conduitPhase: 0,
    conduitRaf: 0
  };

  /* ==================== DOM ELEMENT CACHE ==================== */

  const el = {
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

    tabButtons: Array.from(document.querySelectorAll('.nav-tab[role="tab"]')),
    panels: {
      overview: document.getElementById('panel-overview'),
      live: document.getElementById('panel-live'),
      balance: document.getElementById('panel-balance'),
      audit: document.getElementById('panel-audit')
    },
    badgeOverview: document.getElementById('badge-overview'),
    badgeBalance: document.getElementById('badge-balance'),
    badgeAudit: document.getElementById('badge-audit'),
    liveNavDot: document.getElementById('live-nav-dot'),

    // Overview
    telemetryStrip: document.getElementById('telemetry-strip'),
    healthGaugeCanvas: document.getElementById('health-gauge-canvas'),
    verdictPill: document.getElementById('verdict-pill'),
    verdictMeta: document.getElementById('verdict-meta'),
    verdictHeadline: document.getElementById('verdict-headline'),
    verdictImpact: document.getElementById('verdict-impact'),
    severityBarCanvas: document.getElementById('severity-bar-canvas'),
    kpiAssetsVal: document.getElementById('kpi-assets-val'),
    kpiAssetsSub: document.getElementById('kpi-assets-sub'),
    kpiRecoveryVal: document.getElementById('kpi-recovery-val'),
    kpiRecoverySub: document.getElementById('kpi-recovery-sub'),
    kpiClosureVal: document.getElementById('kpi-closure-val'),
    kpiClosureSub: document.getElementById('kpi-closure-sub'),
    kpiWalVal: document.getElementById('kpi-wal-val'),
    kpiWalSub: document.getElementById('kpi-wal-sub'),
    ctaWatchLive: document.getElementById('cta-watch-live'),
    ctaHandover: document.getElementById('cta-handover'),
    flowConduitCanvas: document.getElementById('flow-conduit-canvas'),
    stageGrid: document.getElementById('stage-grid'),
    bulletModeTag: document.getElementById('bullet-mode-tag'),
    bulletChartCanvas: document.getElementById('bullet-chart-canvas'),
    decisionSection: document.getElementById('decision-section'),
    activePersonaLabel: document.getElementById('active-persona-label'),
    subTabs: Array.from(document.querySelectorAll('.sub-tab')),
    btnViewMatrix: document.getElementById('btn-view-matrix'),
    filterZone: document.getElementById('filter-zone'),
    filterSearch: document.getElementById('filter-search'),
    actionCardsGrid: document.getElementById('action-cards-grid'),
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
    liveStatSap: document.getElementById('live-stat-sap'),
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
    sankeyHoverReadout: document.getElementById('sankey-hover-readout'),
    balanceVerdictPill: document.getElementById('balance-verdict-pill'),
    sankeyCanvas: document.getElementById('sankey-canvas'),
    balanceGaugesCanvas: document.getElementById('balance-gauges-canvas'),
    balanceAlertsList: document.getElementById('balance-alerts-list'),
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
    whatifVerdictText: document.getElementById('whatif-verdict-text'),
    btnWhatifReset: document.getElementById('btn-whatif-reset'),
    btnWhatifVerify: document.getElementById('btn-whatif-verify'),
    btnWhatifSave: document.getElementById('btn-whatif-save'),

    // Compare & Audit
    diffBaseSelect: document.getElementById('diff-base-select'),
    diffCandSelect: document.getElementById('diff-cand-select'),
    btnDiffSwap: document.getElementById('btn-diff-swap'),
    diffVerdictBanner: document.getElementById('diff-verdict-banner'),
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
    inspectorHoverReadout: document.getElementById('inspector-hover-readout'),
    inspectorScorePill: document.getElementById('inspector-score-pill'),
    inspectorMetricTabs: document.getElementById('inspector-metric-tabs'),
    inspectorChartCanvas: document.getElementById('inspector-chart-canvas'),
    inspectorAlertsList: document.getElementById('inspector-alerts-list'),
    inspectorPersonaChip: document.getElementById('inspector-persona-chip'),
    inspectorWoList: document.getElementById('inspector-wo-list'),

    // Rules Modal & Toasts
    rulesModalBackdrop: document.getElementById('rules-modal-backdrop'),
    rulesModal: document.getElementById('rules-modal'),
    btnCloseRules: document.getElementById('btn-close-rules'),
    modalRulesSearch: document.getElementById('modal-rules-search'),
    modalRulesList: document.getElementById('modal-rules-list'),
    toastStack: document.getElementById('toast-stack')
  };

  /* ==================== UTILITY & DOM BUILDERS ==================== */

  function clearEl(node) {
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

  function toast(message, tone) {
    const item = h('div', {
      className: 'toast',
      dataset: { tone: tone || 'ok' },
      text: message
    });
    el.toastStack.appendChild(item);
    window.setTimeout(() => {
      if (item.parentNode) item.parentNode.removeChild(item);
    }, 4000);
  }

  function readCssVar(name, fallback) {
    const val = getComputedStyle(document.documentElement).getPropertyValue(name).trim();
    return val || fallback;
  }

  function palette() {
    return {
      ground: readCssVar('--bg-ground', '#F3F1EC'),
      surface: readCssVar('--surface', '#FFFFFF'),
      recess: readCssVar('--surface-recess', '#EAE7DF'),
      hairline: readCssVar('--hairline', '#DDD9CE'),
      hairlineStrong: readCssVar('--hairline-strong', '#C8C3B6'),
      ink: readCssVar('--ink', '#141619'),
      ink2: readCssVar('--ink-2', '#3D4249'),
      muted: readCssVar('--ink-muted', '#5C626B'),
      copper: readCssVar('--copper', '#B8521E'),
      copperTint: readCssVar('--copper-tint', 'rgba(184,82,30,0.10)'),
      gold: readCssVar('--gold', '#9E7610'),
      goldTint: readCssVar('--gold-tint', 'rgba(158,118,16,0.11)'),
      crit: readCssVar('--crit', '#C8232C'),
      critTint: readCssVar('--crit-tint', 'rgba(200,35,44,0.09)'),
      warn: readCssVar('--warn', '#B56700'),
      warnTint: readCssVar('--warn-tint', 'rgba(181,103,0,0.10)'),
      ok: readCssVar('--ok', '#18794E'),
      okTint: readCssVar('--ok-tint', 'rgba(24,121,78,0.09)'),
      info: readCssVar('--info', '#235A9E')
    };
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

  function severityShape(sev) {
    const s = String(sev || '').toUpperCase();
    if (s === 'CRITICAL' || s === 'P1') return '\u25A0'; // solid square
    if (s === 'HIGH' || s === 'MEDIUM' || s === 'WARNING' || s === 'STALE' || s === 'P2') return '\u25B2'; // triangle
    return '\u25CF'; // circle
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
      case 'DRAFT': return 'DRAFT';
      case 'APPROVED': return 'APPROVED';
      case 'DELIVERING': return 'DELIVERING';
      case 'DISPATCHED': return wo.external_erp_order_id || 'DISPATCHED';
      case 'CLOSED': return 'CLOSED';
      case 'REJECTED': return 'REJECTED';
      case 'FAILED_DLQ': return 'DLQ';
      default: return wo.status;
    }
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
    return { ctx, width, height };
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

  /* ==================== THEME (DEFAULT: LIGHT MINERAL LIMESTONE) ==================== */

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
    if (mode === 'dark') {
      document.documentElement.dataset.theme = 'dark';
      el.themeIconLabel.textContent = 'Light';
    } else {
      delete document.documentElement.dataset.theme;
      el.themeIconLabel.textContent = 'Dark';
    }
    try {
      localStorage.setItem('bijih-theme', mode);
    } catch (_e) {
      // ignore storage errors
    }
    redrawVisibleCanvases();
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
    for (const btn of el.tabButtons) {
      const active = btn.dataset.tab === nextTab;
      btn.classList.toggle('is-active', active);
      btn.setAttribute('aria-selected', active ? 'true' : 'false');
    }
    for (const [key, panel] of Object.entries(el.panels)) {
      panel.classList.toggle('hidden', key !== nextTab);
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

  function renderRunSelectors() {
    const selects = [el.runSelect, el.diffBaseSelect, el.diffCandSelect];
    for (const sel of selects) {
      const prev = sel.value;
      clearEl(sel);
      for (const r of state.runs) {
        const label = scenarioLabel(r.scenario) + ' · ' + r.health_score + '/100' +
          (r.created_at ? ' · ' + fmtShortDate(r.created_at) : '');
        sel.appendChild(h('option', { value: r.run_id, text: label }));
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
    state.tamperedSeq = 0;
    el.tamperResultBanner.classList.add('hidden');
    el.runSelect.value = run.run_id;
    updateDeleteButtonVisibility();
    updateExportLinks(run.run_id);

    // Keep Compare & Audit targeted at the active shift vs nominal/baseline shift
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
      run.reconciliation ? 'Exact shift mass balance (Go int64)' : 'No shift assay · What-If sandbox'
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

    const imbalanced = run.reconciliation && !run.reconciliation.balanced;
    el.badgeBalance.classList.toggle('hidden', !imbalanced);
    el.badgeBalance.dataset.tone = 'warn';

    const auditCount = (run.audit_log || []).length;
    el.badgeAudit.textContent = String(auditCount);
    el.badgeAudit.dataset.tone = run.audit_chain_valid ? 'muted' : 'crit';
    el.badgeAudit.classList.toggle('hidden', auditCount === 0);
  }

  /* ==================== WORKSPACE 1: OVERVIEW + 4 CANVASES ==================== */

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
        return critCount + (critCount === 1 ? ' emergency' : ' emergencies') + ' · Cu imbalance';
      }
      if (critCount > 0) {
        return critCount + (critCount === 1 ? ' emergency' : ' emergencies') + ' active';
      }
      if (reconImbalanced) {
        return 'Major metal imbalance';
      }
      return 'Site health critical (' + run.health_score + '/100)';
    }
    if (level === 'ATTENTION') {
      if (highCount > 0 && medCount > 0) {
        return highCount + ' high · ' + medCount + ' medium alerts';
      }
      if (highCount > 0) {
        return highCount + ' high-priority ' + (highCount === 1 ? 'alert' : 'alerts');
      }
      if (medCount > 0) {
        return medCount + ' medium-priority ' + (medCount === 1 ? 'alert' : 'alerts');
      }
      if (reconImbalanced) {
        return 'Metal balance review needed';
      }
      return 'Attention needed (' + run.health_score + '/100)';
    }
    return assetCount > 0 ? ('All ' + assetCount + ' units nominal') : 'All systems nominal';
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
    el.verdictPill.textContent = severityShape(level === 'CRITICAL' ? 'CRITICAL' : (level === 'ATTENTION' ? 'WARNING' : 'OK')) +
      ' ' + (level === 'CRITICAL' ? 'CRITICAL' : (level === 'ATTENTION' ? 'ATTENTION' : 'NORMAL'));
    el.verdictPill.dataset.tone = levelTone;
    el.verdictMeta.textContent = scenarioLabel(run.scenario) + ' · ' + alerts.length + ' ' + (alerts.length === 1 ? 'alert' : 'alerts');
    el.verdictMeta.title = run.shift_id ? ('Shift ID: ' + run.shift_id) : '';
    el.verdictHeadline.textContent = buildCompactVerdictHeadline(run, level);
    el.verdictHeadline.title = verdict.headline || '';

    if (verdict.estimated_impact_usd && verdict.estimated_impact_usd > 0) {
      el.verdictImpact.textContent = fmtUSDCompact(verdict.estimated_impact_usd) + ' / shift';
      el.verdictImpact.title = verdict.valuation_note || 'Illustrative estimate using reference metal prices.';
      el.verdictImpact.classList.remove('hidden');
    } else {
      el.verdictImpact.classList.add('hidden');
    }

    // 4 Hairline Metric Cells
    const assets = Array.isArray(run.assets) ? run.assets : [];
    if (el.btnViewMatrix) {
      el.btnViewMatrix.textContent = 'All ' + assets.length + ' Units';
    }
    const healthyCount = assets.filter((a) => a.status === 'HEALTHY').length;
    const critAssetCount = assets.filter((a) => a.status === 'CRITICAL').length;
    el.kpiAssetsVal.textContent = healthyCount + '/' + assets.length;
    el.kpiAssetsVal.dataset.tone = critAssetCount > 0 ? 'crit' : (healthyCount < assets.length ? 'warn' : 'ok');
    el.kpiAssetsSub.textContent = critAssetCount > 0
      ? (critAssetCount + ' critical')
      : (healthyCount === assets.length ? 'all nominal' : (assets.length - healthyCount) + ' watch');

    const rec = run.reconciliation;
    if (rec && rec.feed_cu_mg > 0) {
      const cuStr = fmtPct(rec.cu_recovery_bps, 1);
      const auStr = rec.feed_au_ug > 0 ? (' · ' + fmtPct(rec.au_recovery_bps, 1)) : '';
      el.kpiRecoveryVal.textContent = cuStr + auStr;
      el.kpiRecoveryVal.dataset.tone = rec.cu_recovery_bps < 8400 ? 'warn' : 'ok';
      el.kpiRecoverySub.textContent = 'tgt ' + fmtPct(rec.target_recovery_bps, 0) + ' · smelt ' + fmtPct(rec.smelter_recovery_bps, 1);

      el.kpiClosureVal.textContent = fmtPct(rec.closure_error_bps, 2);
      el.kpiClosureVal.dataset.tone = rec.balanced ? 'ok' : 'crit';
      el.kpiClosureSub.textContent = rec.balanced ? 'within 2.5% limit' : 'gap > 2.5% limit';
    } else {
      el.kpiRecoveryVal.textContent = 'N/A';
      el.kpiRecoveryVal.dataset.tone = 'muted';
      el.kpiRecoverySub.textContent = 'telemetry only';
      el.kpiClosureVal.textContent = 'N/A';
      el.kpiClosureVal.dataset.tone = 'muted';
      el.kpiClosureSub.textContent = 'no assay batch';
    }

    const ing = run.ingest || {};
    el.kpiWalVal.textContent = (ing.frames_accepted || 0) + '/' + (ing.frames_read || 0);
    el.kpiWalVal.dataset.tone = (ing.corrupt_frames_truncated || 0) > 0 ? 'warn' : 'ok';
    el.kpiWalSub.textContent = (ing.duplicates_dropped || 0) + ' dup · ' + (ing.corrupt_frames_truncated || 0) + ' fixed';

    renderProcessFlow(run);
    buildBulletData(run);
    if (!o.skipDecisionQueue) {
      renderDecisionQueue(run);
    }

    drawHealthGauge(run);
    drawSeverityBar(run);
    drawFlowConduit();
    drawAllSparklines();
    drawBulletChart();
  }

  /* ---- BAGAN #1: Calibrated Arc Health Gauge ---- */
  function drawHealthGauge(run) {
    if (state.tab !== 'overview' || !el.healthGaugeCanvas) return;
    const { ctx, width, height } = setupHiDPICanvas(el.healthGaugeCanvas);
    ctx.clearRect(0, 0, width, height);

    const p = palette();
    const score = Math.max(0, Math.min(100, Number(run ? run.health_score : 0)));
    const cx = width * 0.5;
    const bottomPad = height >= 86 ? 20 : 17;
    const cy = height - bottomPad;
    const r = Math.min(width * 0.39, cy - 11);

    // Base neutral track
    ctx.lineCap = 'butt';
    ctx.strokeStyle = p.recess;
    ctx.lineWidth = 9;
    ctx.beginPath();
    ctx.arc(cx, cy, r, Math.PI, Math.PI * 2);
    ctx.stroke();

    // Subtle zone reference bands on outer rim
    const zones = [
      { from: 0, to: 49, col: p.crit },
      { from: 50, to: 84, col: p.warn },
      { from: 85, to: 100, col: p.ok }
    ];
    for (const z of zones) {
      const a0 = Math.PI + (z.from / 100) * Math.PI;
      const a1 = Math.PI + (z.to / 100) * Math.PI;
      ctx.save();
      ctx.strokeStyle = z.col;
      ctx.globalAlpha = 0.28;
      ctx.lineWidth = 3;
      ctx.beginPath();
      ctx.arc(cx, cy, r + 6, a0, a1);
      ctx.stroke();
      ctx.restore();
    }

    // Active filled arc
    const toneCol = score < 50 ? p.crit : (score < 85 ? p.warn : p.ok);
    const angle = Math.PI + (score / 100) * Math.PI;
    if (score > 0) {
      ctx.strokeStyle = toneCol;
      ctx.lineWidth = 9;
      ctx.beginPath();
      ctx.arc(cx, cy, r, Math.PI, angle);
      ctx.stroke();
    }

    // Calibrated tick marks every 5 pts
    for (let v = 0; v <= 100; v += 5) {
      const a = Math.PI + (v / 100) * Math.PI;
      const major = v % 25 === 0;
      const rIn = r - (major ? 10 : 7);
      const rOut = r - 4;
      ctx.strokeStyle = major ? p.ink2 : p.hairlineStrong;
      ctx.lineWidth = major ? 1.3 : 0.8;
      ctx.beginPath();
      ctx.moveTo(cx + Math.cos(a) * rIn, cy + Math.sin(a) * rIn);
      ctx.lineTo(cx + Math.cos(a) * rOut, cy + Math.sin(a) * rOut);
      ctx.stroke();
    }

    // Precision outer-rim pointer needle (keeps inner score hub 100% unobstructed at 50)
    const pIn = r - 11;
    const pOut = r + 6;
    ctx.strokeStyle = p.ink;
    ctx.lineWidth = 2.2;
    ctx.lineCap = 'round';
    ctx.beginPath();
    ctx.moveTo(cx + Math.cos(angle) * pIn, cy + Math.sin(angle) * pIn);
    ctx.lineTo(cx + Math.cos(angle) * pOut, cy + Math.sin(angle) * pOut);
    ctx.stroke();

    // Pointer marker dot on arc
    ctx.fillStyle = toneCol;
    ctx.strokeStyle = p.surface;
    ctx.lineWidth = 1.5;
    ctx.beginPath();
    ctx.arc(cx + Math.cos(angle) * r, cy + Math.sin(angle) * r, 3.6, 0, Math.PI * 2);
    ctx.fill();
    ctx.stroke();

    // Center score readout + /100 caption
    ctx.fillStyle = p.ink;
    ctx.font = (width < 130 ? '800 20px ' : '800 23px ') + 'system-ui, -apple-system, sans-serif';
    ctx.textAlign = 'center';
    ctx.textBaseline = 'alphabetic';
    ctx.fillText(String(score), cx, cy - 14);

    ctx.fillStyle = p.muted;
    ctx.font = '600 9.5px ui-monospace, monospace';
    ctx.fillText('/ 100', cx, cy - 1);

    // 0 and 100 scale labels cleanly below arc baseline (~10px clearance so pointer never overlaps)
    const scaleY = cy + (height >= 86 ? 9 : 8);
    ctx.fillStyle = p.muted;
    ctx.font = '600 9px ui-monospace, monospace';
    ctx.textBaseline = 'top';
    ctx.textAlign = 'center';
    ctx.fillText('0', Math.max(8, cx - r), scaleY);
    ctx.fillText('100', Math.min(width - 12, cx + r), scaleY);
    ctx.textBaseline = 'alphabetic';
  }

  /* ---- BAGAN #2: Alert Severity Distribution Bar ---- */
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
    const barY = 4;
    const barH = 14;

    if (total === 0) {
      ctx.fillStyle = p.okTint;
      ctx.strokeStyle = p.ok;
      ctx.lineWidth = 1;
      roundRectPath(ctx, 0.5, barY, width - 1, barH, 2);
      ctx.fill();
      ctx.stroke();

      ctx.fillStyle = p.ok;
      ctx.font = '700 10px ui-monospace, monospace';
      ctx.textAlign = 'left';
      ctx.fillText('\u25CF 0 ALERTS · NOMINAL SHIFT', 0, barY + barH + 16);
      return;
    }

    const segs = [
      { key: 'CRIT', label: '\u25A0 ' + counts.CRIT + ' CRIT', count: counts.CRIT, col: p.crit },
      { key: 'HIGH', label: '\u25B2 ' + counts.HIGH + ' HIGH', count: counts.HIGH, col: p.copper },
      { key: 'MED', label: '\u25B2 ' + counts.MED + ' MED', count: counts.MED, col: p.warn },
      { key: 'LOW', label: '\u25CF ' + counts.LOW + ' LOW', count: counts.LOW, col: p.info }
    ];

    let x = 0;
    const activeSegs = segs.filter((s) => s.count > 0);
    const gap = 2;
    const usableW = Math.max(10, width - gap * Math.max(0, activeSegs.length - 1));
    activeSegs.forEach((s, idx) => {
      const segW = idx === activeSegs.length - 1
        ? Math.max(4, width - x)
        : Math.max(6, Math.round((s.count / total) * usableW));
      ctx.fillStyle = s.col;
      roundRectPath(ctx, x, barY, segW, barH, 2);
      ctx.fill();
      x += segW + gap;
    });

    // Monospace counts underneath
    ctx.font = '600 10px ui-monospace, monospace';
    ctx.textAlign = 'left';
    let lx = 0;
    const ly = barY + barH + 16;
    for (const s of segs) {
      if (s.count === 0 && width < 240) continue;
      ctx.fillStyle = s.count > 0 ? s.col : p.muted;
      ctx.fillText(s.label, lx, ly);
      lx += ctx.measureText(s.label).width + 10;
    }
  }

  /* ---- BAGAN #3: Mine-to-Smelter P&ID Process Flow + Inline Sparkline Tiles ---- */
  function shortUnit(unit) {
    const u = String(unit || '').trim();
    if (!u) return '';
    if (u === 'mm/s/sample') return 'mm/s·t';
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
    if (Math.abs(n - Math.round(n)) < 0.005 && abs >= 2 && u !== '%' && u !== 'mm/s' && u !== 'mm/s·t') {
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

  function renderProcessFlow(run) {
    clearEl(el.stageGrid);
    state.sparklineEntries = [];
    const assets = Array.isArray(run.assets) ? run.assets : [];
    const seriesMap = run.telemetry_series || {};
    const knownZones = new Set(STAGES.map((s) => s.zone));
    const stagesToRender = STAGES.map((stage) => ({
      zone: stage.zone,
      label: stage.code + ' ' + stage.label,
      stageAssets: assets.filter((a) => a.asset && a.asset.zone === stage.zone)
    }));
    const otherAssets = assets.filter((a) => a.asset && !knownZones.has(a.asset.zone));
    if (otherAssets.length > 0) {
      stagesToRender.push({
        zone: 'other',
        label: '05 Other',
        stageAssets: otherAssets
      });
    }

    for (const stage of stagesToRender) {
      const stageAssets = stage.stageAssets;
      const healthy = stageAssets.filter((a) => a.status === 'HEALTHY').length;
      const tilesWrap = h('div', { className: 'unit-tiles' });

      if (stageAssets.length === 0) {
        tilesWrap.appendChild(h('span', { className: 'mono-meta', text: 'Idle' }));
      } else {
        for (const summary of stageAssets) {
          const status = summary.status || 'HEALTHY';
          const tone = severityTone(status);
          const topAlert = highestAlertForAsset(run, summary.asset.id);
          const pts = seriesMap[summary.asset.id] || [];
          const sparkCanvas = h('canvas', {
            className: 'unit-spark-canvas',
            'aria-hidden': 'true'
          });
          const peakLabel = buildCompactUnitReading(summary, topAlert, pts);
          const tile = h('button', {
            type: 'button',
            className: 'unit-tile',
            dataset: { status, assetId: summary.asset.id },
            title: summary.asset.name + (summary.worst_alert_summary ? (' — ' + summary.worst_alert_summary) : ''),
            onClick: (e) => openInspector(summary.asset.id, e.currentTarget)
          }, [
            h('div', { className: 'unit-tile-top' }, [
              h('span', { className: 'unit-tile-id' }, [
                h('span', { className: 'shape-glyph', dataset: { tone }, text: severityShape(status) }),
                summary.asset.id
              ]),
              h('span', { className: 'unit-tile-val', text: peakLabel })
            ]),
            sparkCanvas
          ]);
          tilesWrap.appendChild(tile);
          state.sparklineEntries.push({ canvas: sparkCanvas, summary, topAlert });
        }
      }

      el.stageGrid.appendChild(h('div', { className: 'stage-col' }, [
        h('div', { className: 'stage-col-head' }, [
          h('span', { className: 'stage-col-name', text: stage.label }),
          h('span', { className: 'stage-col-count', text: healthy + '/' + stageAssets.length })
        ]),
        tilesWrap
      ]));
    }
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
          return Number.isFinite(peakF) ? ('Fatigue ' + Math.round(peakF)) : 'Microsleep';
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
          return 'Cu gap ' + (Number.isFinite(obs) ? obs.toFixed(2) : '2.50') + '%';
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

  function drawBreachRatioBar(ctx, width, height, pct, status, p) {
    const strokeCol = status === 'CRITICAL' ? p.crit : p.warn;
    const tintCol = status === 'CRITICAL' ? p.critTint : p.warnTint;
    const padX = 2;
    const maxScale = 160;
    const trackW = Math.max(20, width - padX * 2 - 6);
    const xOf = (v) => padX + (Math.max(0, Math.min(maxScale, v)) / maxScale) * trackW;
    const limitX = xOf(100);
    const barY = Math.round((height - 8) * 0.5);
    const barH = 8;

    // Qualitative track: safe region + breach region
    ctx.fillStyle = p.surface;
    ctx.fillRect(padX, barY, limitX - padX, barH);
    ctx.fillStyle = tintCol;
    ctx.fillRect(limitX, barY, padX + trackW - limitX, barH);
    ctx.strokeStyle = p.hairlineStrong;
    ctx.lineWidth = 0.8;
    ctx.strokeRect(padX + 0.5, barY + 0.5, trackW - 1, barH - 1);

    // Observed breach fill bar
    const fillX = xOf(pct);
    ctx.fillStyle = strokeCol;
    ctx.fillRect(padX + 1, barY + 2, Math.max(4, fillX - padX - 1), barH - 4);

    // Overflow chevron if exceeding 160%
    if (pct > maxScale) {
      const tipX = Math.min(width - 1, padX + trackW + 5);
      ctx.fillStyle = strokeCol;
      ctx.beginPath();
      ctx.moveTo(tipX, barY + barH * 0.5);
      ctx.lineTo(tipX - 4, barY + 1);
      ctx.lineTo(tipX - 4, barY + barH - 1);
      ctx.closePath();
      ctx.fill();
    }

    // Crisp 100% threshold tick mark
    ctx.strokeStyle = p.ink;
    ctx.lineWidth = 1.6;
    ctx.beginPath();
    ctx.moveTo(limitX, barY - 3);
    ctx.lineTo(limitX, barY + barH + 3);
    ctx.stroke();
  }

  function drawAllSparklines() {
    if (state.tab !== 'overview' || !state.currentRun) return;
    const seriesMap = state.currentRun.telemetry_series || {};
    const p = palette();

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
            drawBreachRatioBar(ctx, width, height, alertBreachPct(topAlert), summary.status, p);
            continue;
          }
        } else {
          // Non-timeseries rule (BIJIH004/010/011/012/013/014/015/016/018): crisp breach ratio meter bar
          drawBreachRatioBar(ctx, width, height, alertBreachPct(topAlert), summary.status, p);
          continue;
        }
      } else {
        const key = pickDefaultInspectorMetric(summary, available, topAlert);
        def = METRIC_DEFS.find((m) => m.key === key) || null;
      }

      if (!def || pts.length < 2) {
        ctx.strokeStyle = p.hairlineStrong;
        ctx.lineWidth = 1;
        ctx.beginPath();
        ctx.moveTo(0, height * 0.55);
        ctx.lineTo(width, height * 0.55);
        ctx.stroke();
        continue;
      }

      const vals = [];
      for (let i = 0; i < pts.length; i++) {
        const v = pts[i][def.key];
        if (v !== undefined && v !== null) vals.push({ i, v: Number(v) });
      }
      if (vals.length < 2) {
        if (summary.status !== 'HEALTHY' && topAlert) {
          drawBreachRatioBar(ctx, width, height, alertBreachPct(topAlert), summary.status, p);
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
      minV -= span * 0.14;
      maxV += span * 0.16;

      const maxIdx = Math.max(1, pts.length - 1);
      const xOf = (idx) => 2 + (idx / maxIdx) * (width - 4);
      const yOf = (v) => 3 + (1 - (v - minV) / (maxV - minV)) * (height - 6);

      // Threshold dashed reference when anomalous
      if (summary.status !== 'HEALTHY' && thrVal !== null && thrVal !== undefined) {
        const ly = yOf(thrVal);
        if (ly >= 1 && ly <= height - 1) {
          ctx.save();
          ctx.strokeStyle = p.crit;
          ctx.globalAlpha = 0.6;
          ctx.lineWidth = 1;
          ctx.setLineDash([2, 2]);
          ctx.beginPath();
          ctx.moveTo(0, ly);
          ctx.lineTo(width, ly);
          ctx.stroke();
          ctx.restore();
        }
      }

      const strokeCol = summary.status === 'CRITICAL'
        ? p.crit
        : (summary.status === 'WARNING' || summary.status === 'STALE' ? p.warn : p.muted);
      ctx.strokeStyle = strokeCol;
      ctx.lineWidth = summary.status === 'HEALTHY' ? 1.2 : 1.7;
      ctx.lineJoin = 'round';
      ctx.beginPath();
      vals.forEach((pt, idx) => {
        const px = xOf(pt.i);
        const py = yOf(pt.v);
        if (idx === 0) ctx.moveTo(px, py);
        else ctx.lineTo(px, py);
      });
      ctx.stroke();

      // Highlight breach peak point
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
        ctx.fillStyle = strokeCol;
        ctx.beginPath();
        ctx.arc(xOf(ex.i), yOf(ex.v), 2.6, 0, Math.PI * 2);
        ctx.fill();
      }
    }
  }

  function drawFlowConduit() {
    if (state.tab !== 'overview' || !el.flowConduitCanvas) return;
    const { ctx, width, height } = setupHiDPICanvas(el.flowConduitCanvas);
    ctx.clearRect(0, 0, width, height);

    const p = palette();
    const run = state.currentRun;
    const assets = run && Array.isArray(run.assets) ? run.assets : [];

    const stageInfo = STAGES.map((st) => {
      const list = assets.filter((a) => a.asset && a.asset.zone === st.zone);
      const healthy = list.filter((a) => a.status === 'HEALTHY').length;
      const alerts = (run && Array.isArray(run.alerts) ? run.alerts : []).filter((a) => a.zone === st.zone);
      const crit = list.some((a) => a.status === 'CRITICAL') || alerts.some((a) => a.severity === 'CRITICAL');
      const warn = list.some((a) => a.status === 'WARNING' || a.status === 'STALE') || alerts.length > 0;
      const tone = crit ? 'crit' : (warn ? 'warn' : 'ok');
      return {
        st,
        total: list.length,
        healthy,
        alertCount: alerts.length,
        tone
      };
    });

    const toneColor = (t) => (t === 'crit' ? p.crit : (t === 'warn' ? p.warn : p.ok));
    const compact = width < 520;
    const padX = compact ? 3 : 8;
    const pipeGap = compact
      ? Math.max(12, Math.min(18, Math.floor((width - padX * 2) * 0.042)))
      : Math.max(18, Math.min(48, Math.floor((width - padX * 2) * 0.07)));
    const availNodesW = Math.max(160, width - padX * 2 - pipeGap * 3);
    const nodeW = Math.min(140, Math.floor(availNodesW / 4));
    const nodeH = compact ? 48 : 44;
    const totalW = nodeW * 4 + pipeGap * 3;
    const startX = Math.max(2, (width - totalW) * 0.5);
    const nodeY = (height - nodeH) * 0.5;
    const midY = nodeY + nodeH * 0.5;

    // Connecting P&ID process pipes with directional copper-gold flow
    for (let i = 0; i < 3; i++) {
      const x1 = startX + i * (nodeW + pipeGap) + nodeW;
      const x2 = x1 + pipeGap;
      const segCrit = stageInfo[i].tone === 'crit' || stageInfo[i + 1].tone === 'crit';
      const pipeColor = segCrit ? p.crit : (i === 2 ? p.gold : p.copper);

      // Dual-wall schematic pipe
      ctx.strokeStyle = p.hairlineStrong;
      ctx.lineWidth = compact ? 4 : 5;
      ctx.beginPath();
      ctx.moveTo(x1, midY);
      ctx.lineTo(x2 - 4, midY);
      ctx.stroke();

      ctx.strokeStyle = p.recess;
      ctx.lineWidth = compact ? 2 : 3;
      ctx.beginPath();
      ctx.moveTo(x1, midY);
      ctx.lineTo(x2 - 4, midY);
      ctx.stroke();

      // Directional flow ticks
      const count = (prefersReducedMotion() || compact) ? 1 : 2;
      if (pipeGap >= 14) {
        for (let k = 0; k < count; k++) {
          const t = prefersReducedMotion() ? 0.45 : ((state.conduitPhase + k / count + i * 0.22) % 1);
          const px = x1 + 3 + Math.max(2, pipeGap - 11) * t;
          ctx.fillStyle = pipeColor;
          ctx.beginPath();
          ctx.moveTo(px + 3.5, midY);
          ctx.lineTo(px - 2, midY - 2.6);
          ctx.lineTo(px - 2, midY + 2.6);
          ctx.closePath();
          ctx.fill();
        }
      }

      // Static endpoint arrow into station
      ctx.fillStyle = pipeColor;
      ctx.beginPath();
      ctx.moveTo(x2, midY);
      ctx.lineTo(x2 - 5, midY - 3);
      ctx.lineTo(x2 - 5, midY + 3);
      ctx.closePath();
      ctx.fill();
    }

    // Station Instrument Blocks
    for (let i = 0; i < 4; i++) {
      const info = stageInfo[i];
      const nx = startX + i * (nodeW + pipeGap);
      const col = toneColor(info.tone);

      ctx.fillStyle = p.surface;
      ctx.strokeStyle = info.tone === 'ok' ? p.hairlineStrong : col;
      ctx.lineWidth = info.tone === 'ok' ? 1 : 1.5;
      roundRectPath(ctx, nx, nodeY, nodeW, nodeH, 3);
      ctx.fill();
      ctx.stroke();

      // Top micro-accent rule
      ctx.fillStyle = info.tone === 'ok' ? p.hairlineStrong : col;
      ctx.fillRect(nx + 1, nodeY + 1, nodeW - 2, 2.5);

      if (compact || nodeW < 96) {
        // Two-row compact station layout: fits 100% inside 320px..519px with zero clipping
        ctx.fillStyle = p.muted;
        ctx.font = '700 8.5px ui-monospace, monospace';
        ctx.textAlign = 'left';
        ctx.fillText(info.st.code, nx + 5, nodeY + 14);

        if (info.alertCount > 0) {
          const badgeTxt = info.alertCount + '!';
          ctx.font = '700 8.5px ui-monospace, monospace';
          const bw = ctx.measureText(badgeTxt).width + 6;
          ctx.fillStyle = info.tone === 'crit' ? p.critTint : p.warnTint;
          roundRectPath(ctx, nx + nodeW - bw - 4, nodeY + 5, bw, 12, 2);
          ctx.fill();
          ctx.fillStyle = col;
          ctx.textAlign = 'center';
          ctx.fillText(badgeTxt, nx + nodeW - bw * 0.5 - 4, nodeY + 14);
        }

        ctx.fillStyle = p.ink;
        ctx.font = '700 10px system-ui, -apple-system, sans-serif';
        ctx.textAlign = 'left';
        ctx.save();
        ctx.beginPath();
        ctx.rect(nx + 4, nodeY + 17, nodeW - 8, 16);
        ctx.clip();
        ctx.fillText(info.st.short, nx + 5, nodeY + 29);
        ctx.restore();

        const barX = nx + 5;
        const barY = nodeY + 37;
        const barW = Math.max(8, nodeW - 10);
        const ratio = info.total > 0 ? info.healthy / info.total : 1;
        ctx.fillStyle = p.recess;
        ctx.fillRect(barX, barY, barW, 4);
        ctx.fillStyle = info.tone === 'ok' ? p.ok : col;
        ctx.fillRect(barX, barY, Math.max(3, barW * ratio), 4);
      } else {
        // Full desktop station layout
        ctx.fillStyle = p.muted;
        ctx.font = '700 9px ui-monospace, monospace';
        ctx.textAlign = 'left';
        ctx.fillText(info.st.code, nx + 7, nodeY + 16);

        ctx.fillStyle = p.ink;
        ctx.font = '700 11px system-ui, -apple-system, sans-serif';
        ctx.fillText(info.st.short, nx + 24, nodeY + 16);

        if (info.alertCount > 0) {
          const badgeTxt = info.alertCount + '!';
          ctx.font = '700 9.5px ui-monospace, monospace';
          const bw = ctx.measureText(badgeTxt).width + 8;
          ctx.fillStyle = info.tone === 'crit' ? p.critTint : p.warnTint;
          roundRectPath(ctx, nx + nodeW - bw - 6, nodeY + 6, bw, 13, 2);
          ctx.fill();
          ctx.fillStyle = col;
          ctx.textAlign = 'center';
          ctx.fillText(badgeTxt, nx + nodeW - bw * 0.5 - 6, nodeY + 15.5);
        }

        const barX = nx + 7;
        const barY = nodeY + 28;
        const barW = nodeW - 14;
        const ratio = info.total > 0 ? info.healthy / info.total : 1;
        ctx.fillStyle = p.recess;
        ctx.fillRect(barX, barY, barW, 5);
        ctx.fillStyle = info.tone === 'ok' ? p.ok : col;
        ctx.fillRect(barX, barY, Math.max(3, barW * ratio), 5);
      }
    }
  }

  function startConduitLoop() {
    if (prefersReducedMotion()) {
      drawFlowConduit();
      return;
    }
    let last = 0;
    function frame(ts) {
      if (last) {
        state.conduitPhase = (state.conduitPhase + (ts - last) * 0.00032) % 1;
      }
      last = ts;
      if (state.tab === 'overview') {
        drawFlowConduit();
      }
      state.conduitRaf = requestAnimationFrame(frame);
    }
    state.conduitRaf = requestAnimationFrame(frame);
  }

  /* ---- BAGAN #4: Interactive Fleet Sensor-vs-Limit Bullet Chart ---- */
  function buildBulletData(run) {
    const alerts = Array.isArray(run.alerts) ? run.alerts : [];
    const rows = [];

    if (alerts.length > 0) {
      const seen = new Map();
      for (const a of alerts) {
        const key = (a.asset_id || 'PLANT') + '::' + a.rule_id;
        const rid = String(a.rule_id || '').toUpperCase();
        const obs = Number(a.observed_value);
        const thr = Number(a.threshold_value);
        const pct = alertBreachPct(a);
        let readout = a.rule_id;

        if (rid === 'BIJIH001' && String(a.metric_name || '').toLowerCase() === 'microsleep') {
          const fs = a.evidence && a.evidence.fatigue_score !== undefined ? Number(a.evidence.fatigue_score) : NaN;
          readout = (Number.isFinite(fs) && fs > 0)
            ? (Math.round(fs) + ' / 85 pts')
            : 'Microsleep';
        } else if (rid === 'BIJIH004' && (!Number.isFinite(obs) || obs <= 0)) {
          readout = '0 / 180 s';
        } else if (Number.isFinite(obs) && Number.isFinite(thr) && thr > 0) {
          const u = shortUnit(a.unit);
          readout = fmtMetricNum(obs, u) + ' / ' + joinValUnit(fmtMetricNum(thr, u), u);
        } else {
          readout = a.severity;
        }

        const labelMetric = shortMetricFromAlert(a);
        const item = {
          assetId: a.asset_id || '',
          zone: a.zone || '',
          label: (a.asset_id || 'PLANT') + ' · ' + labelMetric,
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
      rows.push(...sorted.slice(0, 12));
      el.bulletModeTag.textContent = rows.length + ' active · % of limit';
    } else {
      // Nominal shift: plot top 6 key plant/fleet KPIs safely inside their nominal bands
      const assets = Array.isArray(run.assets) ? run.assets : [];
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
      if (cool) rows.push({ assetId: cool.id, label: cool.id + ' · Coolant', readout: cool.val.toFixed(1) + ' / 108°C', pct: (cool.val / 108) * 100, severity: 'OK', tone: 'ok' });
      const so2 = maxOf('peak_so2_ppm') || maxOf('latest_so2_ppm');
      if (so2) rows.push({ assetId: so2.id, label: so2.id + ' · SO2 Off-Gas', readout: so2.val.toFixed(0) + ' / 250 ppm', pct: (so2.val / 250) * 100, severity: 'OK', tone: 'ok' });
      const vib = maxOf('peak_vibration_mms') || maxOf('latest_vibration_mms');
      if (vib) rows.push({ assetId: vib.id, label: vib.id + ' · Vib EWMA', readout: vib.val.toFixed(2) + ' / 7.50 mm/s', pct: (vib.val / 7.5) * 100, severity: 'OK', tone: 'ok' });
      const tkph = maxOf('peak_tire_tkph') || maxOf('latest_tire_tkph');
      if (tkph) rows.push({ assetId: tkph.id, label: tkph.id + ' · Tire TKPH', readout: tkph.val.toFixed(0) + ' / 1150 TKPH', pct: (tkph.val / 1150) * 100, severity: 'OK', tone: 'ok' });
      const matte = maxOf('peak_matte_temp_c');
      if (matte) rows.push({ assetId: matte.id, label: matte.id + ' · Matte Temp', readout: matte.val.toFixed(0) + ' / 1310°C', pct: (matte.val / 1310) * 100, severity: 'OK', tone: 'ok' });
      const rec = run.reconciliation;
      if (rec && rec.feed_cu_mg > 0) {
        const gapPct = (rec.closure_error_bps || 0) / 100;
        rows.push({ assetId: '', label: 'PLANT · Cu Closure', readout: gapPct.toFixed(2) + ' / 2.50%', pct: (gapPct / 2.5) * 100, severity: 'OK', tone: 'ok', isBalance: true });
      }
      el.bulletModeTag.textContent = 'nominal · within limits';
    }

    state.bulletRows = rows;
    state.bulletHoverIdx = -1;
  }

  function shortMetricFromAlert(a) {
    const rid = String(a.rule_id || '').toUpperCase();
    const m = String(a.metric_name || a.rule_title || '').toLowerCase();
    if (rid === 'BIJIH005') {
      return m.includes('slope') ? 'Vib Slope' : 'Vib EWMA';
    }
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
    if (m.includes('fatigue') || m.includes('microsleep')) return 'Fatigue';
    if (m.includes('speed')) return 'Overspeed';
    if (m.includes('so2')) return 'SO2 Off-Gas';
    if (m.includes('heartbeat') || m.includes('stale')) return 'Heartbeat';
    if (m.includes('vibration_slope') || m.includes('slope')) return 'Vib Slope';
    if (m.includes('vib')) return 'Vib EWMA';
    if (m.includes('coolant')) return 'Coolant';
    if (m.includes('tkph') || m.includes('tire')) return 'Tire TKPH';
    if (m.includes('energy')) return 'SAG Energy';
    if (m.includes('oil')) return 'Oil Press.';
    if (m.includes('duplicate')) return 'Dup Replay';
    if (m.includes('frozen')) return 'PLC Frozen';
    if (m.includes('clock_skew') || m.includes('skew')) return 'Clock Skew';
    if (m.includes('haulage') || m.includes('belt')) return 'Belt Var';
    if (m.includes('smelter') || m.includes('solids') || m.includes('au_closure')) return 'Smelt Bal.';
    if (m.includes('closure')) return 'Cu Closure';
    if (m.includes('recovery')) return 'Cu Recovery';
    if (m.includes('fuel')) return 'Fuel Drift';
    if (m.includes('matte')) return 'Matte Temp';
    return String(a.rule_title || a.rule_id || 'Alert').slice(0, 14);
  }

  function drawBulletChart() {
    if (state.tab !== 'overview' || !el.bulletChartCanvas) return;
    const canvas = el.bulletChartCanvas;
    const { ctx, width, height } = setupHiDPICanvas(canvas);
    ctx.clearRect(0, 0, width, height);

    const p = palette();
    const rows = state.bulletRows || [];
    if (rows.length === 0) {
      ctx.fillStyle = p.muted;
      ctx.font = '500 12px system-ui, sans-serif';
      ctx.textAlign = 'center';
      ctx.fillText('No telemetry rows loaded.', width / 2, height / 2);
      return;
    }

    const padT = 22;
    const legendH = 26;
    const padB = legendH + 4;
    const compact = width < 380;
    const labelFont = compact ? '600 9.5px ui-monospace, monospace' : '600 10.5px ui-monospace, monospace';
    const readoutFont = compact ? '600 9.5px ui-monospace, monospace' : '600 10.5px ui-monospace, monospace';

    // Measure actual text columns so left labels, bullet bars, and right readouts NEVER overlap
    ctx.font = labelFont;
    let maxLabelPx = 0;
    for (const r of rows) {
      const w = ctx.measureText(r.label).width;
      if (w > maxLabelPx) maxLabelPx = w;
    }
    ctx.font = readoutFont;
    let maxValPx = 0;
    for (const r of rows) {
      const w = ctx.measureText(r.readout).width;
      if (w > maxValPx) maxValPx = w;
    }

    const minPlotW = compact ? 58 : 88;
    const desiredValW = Math.max(compact ? 98 : (width >= 430 ? 145 : 132), Math.ceil(maxValPx) + 12);
    const valW = Math.min(desiredValW, Math.max(92, Math.floor(width * 0.36)));
    const desiredLabelW = Math.max(compact ? 112 : 144, Math.ceil(maxLabelPx) + 22);
    const maxLabelAllowed = Math.max(96, width - valW - minPlotW - 18);
    const labelW = Math.min(desiredLabelW, maxLabelAllowed);

    const barLeft = labelW + 8;
    const barRight = Math.max(barLeft + 52, width - valW - 8);
    const trackRight = barRight - 16; // Strict clamp: bar + overflow chevron stay inside [barLeft, barRight - 10]
    const trackW = Math.max(36, trackRight - barLeft);

    const maxScale = 155; // 100% sits cleanly around 64.5% across track
    const xOfPct = (pct) => barLeft + (Math.max(0, Math.min(maxScale, pct)) / maxScale) * trackW;
    const limitX = xOfPct(100);

    const availH = Math.max(120, height - padT - padB);
    const rowH = Math.min(52, Math.max(28, availH / rows.length));

    // Scale axis header
    ctx.font = '600 9px ui-monospace, monospace';
    ctx.fillStyle = p.muted;
    ctx.textAlign = 'left';
    ctx.fillText('0%', barLeft, 13);
    ctx.textAlign = 'center';
    ctx.fillStyle = p.crit;
    const limLblX = Math.max(barLeft + 34, Math.min(trackRight - 22, limitX));
    ctx.fillText('100% LIMIT', limLblX, 13);

    // Draw each bullet row
    rows.forEach((row, idx) => {
      const y = padT + idx * rowH;
      row._y0 = y;
      row._y1 = y + rowH;

      // Hover highlight
      if (idx === state.bulletHoverIdx) {
        ctx.fillStyle = p.recess;
        ctx.fillRect(0, y, width, rowH);
      }

      const barH = Math.min(13, Math.max(9, Math.round(rowH * 0.30)));
      const barY = y + (rowH - barH) * 0.5;

      // Qualitative bands strictly within [barLeft, trackRight]
      ctx.fillStyle = p.recess;
      ctx.fillRect(barLeft, barY, xOfPct(85) - barLeft, barH);
      ctx.fillStyle = p.warnTint;
      ctx.fillRect(xOfPct(85), barY, limitX - xOfPct(85), barH);
      ctx.fillStyle = p.critTint;
      ctx.fillRect(limitX, barY, trackRight - limitX, barH);

      // Actual bar value strictly clamped inside [barLeft, trackRight]
      const fillCol = row.tone === 'crit' ? p.crit : (row.tone === 'warn' ? p.warn : p.ok);
      const valX = Math.min(trackRight, xOfPct(row.pct));
      ctx.fillStyle = fillCol;
      ctx.fillRect(barLeft, barY + 2, Math.max(3, valX - barLeft), barH - 4);

      // Overflow chevron tip strictly clamped inside [trackRight + 1, barRight - 10]
      if (row.pct > maxScale) {
        const chevBase = trackRight + 1;
        const chevTip = barRight - 10;
        ctx.fillStyle = fillCol;
        ctx.beginPath();
        ctx.moveTo(chevTip, barY + barH * 0.5);
        ctx.lineTo(chevBase, barY + 1);
        ctx.lineTo(chevBase, barY + barH - 1);
        ctx.closePath();
        ctx.fill();
      }

      // Left label with geometric severity shape
      const cyText = y + rowH * 0.5 + 3.5;
      ctx.fillStyle = row.tone === 'ok' ? p.muted : fillCol;
      ctx.font = '700 9px system-ui, sans-serif';
      ctx.textAlign = 'left';
      ctx.fillText(severityShape(row.severity), 4, cyText);

      ctx.fillStyle = p.ink;
      ctx.font = labelFont;
      ctx.save();
      ctx.beginPath();
      ctx.rect(16, y, Math.max(10, labelW - 16), rowH);
      ctx.clip();
      ctx.fillText(row.label, 17, cyText);
      ctx.restore();

      // Right-aligned numeric readout clipped strictly to right column [barRight + 4, width - 4]
      ctx.save();
      ctx.beginPath();
      ctx.rect(barRight + 4, y, Math.max(10, width - barRight - 6), rowH);
      ctx.clip();
      ctx.fillStyle = row.pct >= 100 ? fillCol : p.ink2;
      ctx.font = readoutFont;
      ctx.textAlign = 'right';
      ctx.fillText(row.readout, width - 4, cyText);
      ctx.restore();

      // Hairline separator
      if (idx < rows.length - 1) {
        ctx.strokeStyle = p.hairline;
        ctx.lineWidth = 0.7;
        ctx.beginPath();
        ctx.moveTo(0, y + rowH);
        ctx.lineTo(width, y + rowH);
        ctx.stroke();
      }
    });

    // Vertical 100% Limit Reference Line across full plot
    const rowsBottom = padT + rows.length * rowH;
    ctx.save();
    ctx.strokeStyle = p.crit;
    ctx.lineWidth = 1.4;
    ctx.setLineDash([4, 3]);
    ctx.beginPath();
    ctx.moveTo(limitX, padT - 3);
    ctx.lineTo(limitX, rowsBottom);
    ctx.stroke();
    ctx.restore();

    // Crisp bottom summary legend bar pinned at bottom of canvas
    const legTop = height - legendH;
    ctx.strokeStyle = p.hairline;
    ctx.lineWidth = 1;
    ctx.beginPath();
    ctx.moveTo(0, legTop);
    ctx.lineTo(width, legTop);
    ctx.stroke();

    const legendItems = [
      { label: 'Nominal < 85%', fill: p.recess, stroke: p.hairlineStrong },
      { label: 'Warning 85–100%', fill: p.warnTint, stroke: p.warn },
      { label: 'Breach > 100%', fill: p.critTint, stroke: p.crit }
    ];
    ctx.font = compact ? '600 8.5px ui-monospace, monospace' : '600 9.5px ui-monospace, monospace';
    ctx.textAlign = 'left';
    const gapLeg = compact ? 8 : 14;
    let totalLegW = 0;
    for (const li of legendItems) {
      totalLegW += 11 + ctx.measureText(li.label).width;
    }
    totalLegW += gapLeg * (legendItems.length - 1);
    let lx = Math.max(4, (width - totalLegW) * 0.5);
    const ly = legTop + Math.round(legendH * 0.5) + 3.5;

    for (const li of legendItems) {
      ctx.fillStyle = li.fill;
      ctx.strokeStyle = li.stroke;
      ctx.lineWidth = 1;
      ctx.fillRect(lx, ly - 7.5, 7, 7);
      ctx.strokeRect(lx + 0.5, ly - 7, 6, 6);
      ctx.fillStyle = p.muted;
      ctx.fillText(li.label, lx + 11, ly);
      lx += 11 + ctx.measureText(li.label).width + gapLeg;
    }
  }

  function setupBulletChartInteraction() {
    const canvas = el.bulletChartCanvas;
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

  /* ==================== WORKSPACE 1: COMPACT DECISION LEDGER ==================== */

  function renderDecisionQueue(run) {
    const persona = currentPersona();
    el.activePersonaLabel.textContent = persona.shortLabel;
    el.inspectorPersonaChip.textContent = persona.shortLabel;

    const isMatrix = state.decisionView === 'matrix';
    el.actionCardsGrid.classList.toggle('hidden', isMatrix);
    el.unitsMatrixWrap.classList.toggle('hidden', !isMatrix);

    if (isMatrix) {
      renderUnitsMatrix(run);
      return;
    }

    clearEl(el.actionCardsGrid);
    const alerts = Array.isArray(run.alerts) ? run.alerts : [];
    const orders = Array.isArray(run.work_orders) ? run.work_orders : [];
    const woByAlert = new Map();
    for (const wo of orders) {
      if (wo.alert_id) woByAlert.set(wo.alert_id, wo);
    }

    const q = state.searchQuery.trim().toLowerCase();
    const zf = state.zoneFilter;
    const rows = [];

    if (state.decisionView === 'tickets') {
      for (const wo of orders) {
        const assetSummary = findAssetSummary(run, wo.asset_id);
        const zone = assetSummary ? assetSummary.asset.zone : '';
        if (zf !== 'all' && zone && zone !== zf) continue;
        const hay = (wo.id + ' ' + wo.asset_id + ' ' + wo.rule_id + ' ' + wo.summary + ' ' + wo.status).toLowerCase();
        if (q && !hay.includes(q)) continue;
        rows.push(buildLedgerRow(run, null, wo, assetSummary));
      }
    } else {
      for (const a of alerts) {
        const wo = woByAlert.get(a.id);
        const actionable = a.severity === 'CRITICAL' || a.severity === 'HIGH' ||
          (wo && (wo.status === 'DRAFT' || wo.status === 'APPROVED' || wo.status === 'FAILED_DLQ' || wo.status === 'DELIVERING'));
        if (state.decisionView === 'action' && !actionable) continue;
        if (zf !== 'all' && a.zone !== zf) continue;
        const hay = (a.rule_id + ' ' + a.rule_title + ' ' + a.asset_id + ' ' + a.message + ' ' + a.zone).toLowerCase();
        if (q && !hay.includes(q)) continue;
        rows.push(buildLedgerRow(run, a, wo, findAssetSummary(run, a.asset_id)));
      }
    }

    if (rows.length === 0) {
      el.actionCardsGrid.appendChild(h('div', {
        className: 'empty-state',
        text: state.decisionView === 'action'
          ? 'No urgent alerts or pending tickets.'
          : 'No matching records.'
      }));
      return;
    }
    for (const r of rows) {
      el.actionCardsGrid.appendChild(r);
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
      return alert.rule_title;
    }
    return wo ? wo.summary : '';
  }

  function buildLedgerRow(run, alert, wo, assetSummary) {
    const sev = alert ? alert.severity : (wo && wo.priority === 1 ? 'CRITICAL' : (wo && wo.priority === 2 ? 'HIGH' : 'MEDIUM'));
    const tone = severityTone(sev);
    const badgeLabel = wo
      ? (severityShape('P' + wo.priority) + ' P' + wo.priority)
      : (severityShape(sev) + ' ' + sev.slice(0, 4));
    const assetId = alert ? alert.asset_id : wo.asset_id;
    const ruleId = alert ? alert.rule_id : wo.rule_id;
    const symptom = conciseSymptomLine(alert, wo);

    const persona = currentPersona();
    const busy = wo ? state.busyWOs.has(wo.id) : false;
    const sameApproverP1 = Boolean(wo && wo.priority === 1 && wo.approved_by && wo.approved_by.toLowerCase() === persona.actor.toLowerCase());

    const stateCluster = h('div', { className: 'ledger-state' });
    if (wo) {
      stateCluster.appendChild(h('span', {
        className: 'status-tag',
        dataset: { tone: woStatusTone(wo.status) },
        text: woStatusCompact(wo)
      }));
      if (sameApproverP1 && (wo.status === 'APPROVED' || wo.status === 'DISPATCHED' || wo.status === 'FAILED_DLQ')) {
        stateCluster.appendChild(h('span', {
          className: 'status-tag',
          dataset: { tone: 'warn' },
          title: 'P1 Separation of Duties: switch role in topbar to Dispatch or Close.',
          text: 'SoD'
        }));
      }
    }

    const actions = h('div', { className: 'ledger-actions' });
    if (assetSummary) {
      actions.appendChild(h('button', {
        type: 'button',
        className: 'btn btn-ghost btn-xs',
        text: 'Inspect',
        onClick: (e) => openInspector(assetId, e.currentTarget)
      }));
    }

    if (wo) {
      if (wo.status === 'DRAFT') {
        actions.appendChild(h('button', {
          type: 'button',
          className: 'btn btn-ok-soft btn-xs',
          disabled: busy,
          text: busy ? '...' : 'Approve',
          onClick: () => submitWorkOrderAction(run.run_id, wo, 'approve', false)
        }));
        actions.appendChild(h('button', {
          type: 'button',
          className: 'btn btn-danger-soft btn-xs',
          disabled: busy,
          text: 'Reject',
          onClick: () => toggleInlineNote(wo.id, 'reject')
        }));
      } else if (wo.status === 'APPROVED') {
        actions.appendChild(h('button', {
          type: 'button',
          className: 'btn btn-primary btn-xs',
          disabled: busy || sameApproverP1,
          title: sameApproverP1 ? 'P1 SoD: switch operator role in topbar' : 'Dispatch to Mock SAP OData',
          text: busy ? '...' : 'Dispatch',
          onClick: () => submitWorkOrderAction(run.run_id, wo, 'dispatch', true)
        }));
      } else if (wo.status === 'FAILED_DLQ') {
        actions.appendChild(h('button', {
          type: 'button',
          className: 'btn btn-primary btn-xs',
          disabled: busy || sameApproverP1,
          title: sameApproverP1 ? 'P1 SoD: switch operator role in topbar' : 'Replay DLQ to SAP',
          text: busy ? '...' : 'Replay DLQ',
          onClick: () => submitWorkOrderAction(run.run_id, wo, 'replay_dlq', true)
        }));
      } else if (wo.status === 'DISPATCHED') {
        actions.appendChild(h('button', {
          type: 'button',
          className: 'btn btn-secondary btn-xs',
          disabled: busy || sameApproverP1,
          title: sameApproverP1 ? 'P1 SoD: switch operator role in topbar' : 'Close completed ticket',
          text: 'Close',
          onClick: () => toggleInlineNote(wo.id, 'close')
        }));
      }
    }

    const rowChildren = [
      h('div', { className: 'ledger-row-main' }, [
        h('div', { className: 'ledger-lead' }, [
          h('span', { className: 'status-tag', dataset: { tone }, text: badgeLabel }),
          h('span', { className: 'ledger-asset', text: assetId || 'PLANT' }),
          h('span', { className: 'ledger-rule', text: ruleId }),
          h('span', { className: 'ledger-summary', text: symptom, title: alert ? alert.message : wo.summary })
        ]),
        stateCluster,
        actions
      ])
    ];

    if (wo && wo.status === 'FAILED_DLQ' && wo.last_delivery_error) {
      rowChildren.push(h('div', { className: 'ledger-substrip', dataset: { tone: 'crit' } }, [
        h('span', { text: 'SAP Error: ' + wo.last_delivery_error })
      ]));
    } else if (sameApproverP1 && (wo.status === 'APPROVED' || wo.status === 'DISPATCHED' || wo.status === 'FAILED_DLQ')) {
      rowChildren.push(h('div', { className: 'ledger-substrip', dataset: { tone: 'warn' } }, [
        h('span', { text: 'P1 SoD: Approved by ' + wo.approved_by + ' — switch Role in topbar to Dispatch/Close.' })
      ]));
    }

    if (wo && state.expandedNoteWO && state.expandedNoteWO.woId === wo.id) {
      const pendingAct = state.expandedNoteWO.action;
      const inputEl = h('input', {
        type: 'text',
        className: 'ctrl-input inline-note-input',
        placeholder: 'Required note to ' + pendingAct + ' ' + wo.id + '...',
        value: state.woNotes.get(wo.id) || '',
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
      rowChildren.push(h('div', { className: 'inline-note-bar' }, [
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

    return h('div', { className: 'ledger-row', dataset: { tone } }, rowChildren);
  }

  function toggleInlineNote(woId, action) {
    if (state.expandedNoteWO && state.expandedNoteWO.woId === woId && state.expandedNoteWO.action === action) {
      state.expandedNoteWO = null;
    } else {
      state.expandedNoteWO = { woId, action };
    }
    if (state.currentRun) renderDecisionQueue(state.currentRun);
  }

  function buildInspectorWorkOrderControls(runId, wo) {
    const persona = currentPersona();
    const busy = state.busyWOs.has(wo.id);
    const sameApproverP1 = wo.priority === 1 && wo.approved_by && wo.approved_by.toLowerCase() === persona.actor.toLowerCase();

    const box = h('div', { className: 'sheet-item', dataset: { tone: woStatusTone(wo.status) } });
    box.appendChild(h('div', { className: 'sheet-item-head' }, [
      h('span', { className: 'status-tag', dataset: { tone: woStatusTone(wo.status) }, text: woStatusCompact(wo) }),
      h('span', { className: 'mono-meta', text: wo.id + ' · P' + wo.priority + ' · ' + wo.damage_code })
    ]));
    box.appendChild(h('strong', { text: wo.summary }));

    if (wo.approved_by) {
      box.appendChild(h('span', {
        className: 'mono-meta',
        text: 'Approved: ' + wo.approved_by + (wo.dispatched_by ? (' · Dispatched: ' + wo.dispatched_by) : '')
      }));
    }
    if (sameApproverP1 && (wo.status === 'APPROVED' || wo.status === 'DISPATCHED' || wo.status === 'FAILED_DLQ')) {
      box.appendChild(h('span', {
        className: 'inline-banner',
        dataset: { tone: 'warn' },
        text: 'P1 SoD: switch Operator Role in topbar to Dispatch or Close.'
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
      const noteInput = h('input', {
        type: 'text',
        className: 'ctrl-input',
        placeholder: (wo.status === 'DISPATCHED' || wo.status === 'DRAFT') ? 'Note (required for Reject / Close)' : 'Optional note',
        value: state.woNotes.get(wo.id) || '',
        onInput: (e) => state.woNotes.set(wo.id, e.target.value)
      });
      const btns = h('div', { className: 'control-pair' });
      if (wo.status === 'DRAFT') {
        btns.appendChild(h('button', { type: 'button', className: 'btn btn-ok-soft btn-xs', disabled: busy, text: busy ? '...' : 'Approve', onClick: () => submitWorkOrderAction(runId, wo, 'approve', false) }));
        btns.appendChild(h('button', { type: 'button', className: 'btn btn-danger-soft btn-xs', disabled: busy, text: 'Reject', onClick: () => submitWorkOrderAction(runId, wo, 'reject', false) }));
      } else if (wo.status === 'APPROVED') {
        btns.appendChild(h('button', { type: 'button', className: 'btn btn-primary btn-xs', disabled: busy || sameApproverP1, text: busy ? '...' : 'Dispatch to SAP', onClick: () => submitWorkOrderAction(runId, wo, 'dispatch', true) }));
      } else if (wo.status === 'FAILED_DLQ') {
        btns.appendChild(h('button', { type: 'button', className: 'btn btn-primary btn-xs', disabled: busy || sameApproverP1, text: busy ? '...' : 'Replay DLQ', onClick: () => submitWorkOrderAction(runId, wo, 'replay_dlq', true) }));
      } else if (wo.status === 'DISPATCHED') {
        btns.appendChild(h('button', { type: 'button', className: 'btn btn-secondary btn-xs', disabled: busy || sameApproverP1, text: busy ? '...' : 'Close Ticket', onClick: () => submitWorkOrderAction(runId, wo, 'close', false) }));
      }
      box.appendChild(noteInput);
      box.appendChild(btns);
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
      h('pre', { className: 'odata-pre', text: JSON.stringify(odataObj, null, 2) })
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
      if (state.expandedNoteWO && state.expandedNoteWO.woId === wo.id) {
        state.expandedNoteWO = null;
      }

      if (updated.status === 'DELIVERING') {
        toast('Delivering ' + wo.id + ' to SAP OData...', 'info');
        if (state.currentRun && state.currentRun.run_id === runId && Array.isArray(state.currentRun.work_orders)) {
          const idx = state.currentRun.work_orders.findIndex((item) => item.id === updated.id);
          if (idx >= 0) state.currentRun.work_orders[idx] = updated;
          renderDecisionQueue(state.currentRun);
          updateNavBadges(state.currentRun);
          if (state.inspectorOpen && state.inspectorAssetId) renderInspectorContent(state.inspectorAssetId);
        }
      } else {
        if (updated.status === 'DISPATCHED') {
          toast('Dispatched ' + wo.id + ' -> ' + (updated.external_erp_order_id || 'SAP PM'), 'ok');
        } else if (updated.status === 'FAILED_DLQ') {
          toast(wo.id + ' moved to DLQ after SAP retries exhausted.', 'crit');
        } else {
          toast(wo.id + ' -> ' + updated.status, 'ok');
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
    clearEl(el.unitsMatrixBody);
    const q = state.searchQuery.trim().toLowerCase();
    const zf = state.zoneFilter;
    const assets = (run.assets || []).filter((s) => {
      if (zf !== 'all' && s.asset.zone !== zf) return false;
      if (!q) return true;
      return (s.asset.id + ' ' + s.asset.name + ' ' + s.asset.zone + ' ' + (s.worst_alert_summary || '')).toLowerCase().includes(q);
    });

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
          h('strong', { className: 'mono-code', text: s.asset.id }),
          ' · ' + s.asset.name
        ]),
        h('td', { text: zoneLabel(s.asset.zone) }),
        h('td', null, [h('span', { className: 'status-tag', dataset: { tone }, text: severityShape(s.status) + ' ' + s.status })]),
        h('td', null, [
          h('div', { className: 'score-cell-wrap' }, [
            h('progress', { className: 'unit-score-bar', max: '100', value: String(s.health_score), dataset: { tone: scoreTone } }),
            h('span', { className: 'mono-code', text: String(s.health_score) })
          ])
        ]),
        h('td', { text: s.worst_alert_summary || s.worst_metric_label || 'Nominal' }),
        h('td', { className: 'mono-code', text: buildCompactUnitReading(s, topAlert, pts) }),
        h('td', { className: 'mono-code', text: String(s.alert_count || 0) })
      ]);
      el.unitsMatrixBody.appendChild(tr);
    }
  }

  /* ==================== SLIDE-OVER INSPECTOR SHEET (APPLE SPRING + DRAG) ==================== */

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

    el.inspectorBackdrop.classList.remove('hidden');
    el.inspectorSheet.classList.remove('hidden');
    renderInspectorContent(assetId);

    const w = Math.max(360, el.inspectorSheet.getBoundingClientRect().width || 560) + 32;
    sheetSpring.setImmediate(w);
    sheetSpring.animateTo(0, { damping: 1.0, response: 0.34 });
    el.inspectorSheet.focus();
    window.requestAnimationFrame(() => drawInspectorChart());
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

  function renderInspectorContent(assetId) {
    const run = state.currentRun;
    if (!run) return;
    const summary = findAssetSummary(run, assetId);
    const asset = summary ? summary.asset : { id: assetId, name: assetId, zone: '', model: '', functional_location: '' };

    el.inspectorTitle.textContent = asset.name || asset.id;
    const status = summary ? summary.status : 'HEALTHY';
    el.inspectorStatus.textContent = severityShape(status) + ' ' + status;
    el.inspectorStatus.dataset.tone = severityTone(status);
    el.inspectorMeta.textContent = [
      asset.id,
      zoneLabel(asset.zone),
      asset.model,
      asset.functional_location
    ].filter(Boolean).join(' · ');
    el.inspectorScorePill.textContent = (summary ? summary.health_score : 100) + '/100';

    if (summary && status !== 'HEALTHY' && (summary.worst_alert_summary || summary.worst_metric_label)) {
      const cleanedPeak = String(summary.worst_alert_summary || summary.worst_metric_label)
        .replace(/^peak:?\s+/i, '')
        .replace(/(\d)\s+C\b/g, '$1 °C')
        .replace(/mm\/s\/sample/g, 'mm/s·t');
      el.inspectorPeakBanner.textContent = 'Peak: ' + cleanedPeak;
      el.inspectorPeakBanner.dataset.tone = status === 'CRITICAL' ? 'crit' : 'warn';
      el.inspectorPeakBanner.classList.remove('hidden');
    } else {
      el.inspectorPeakBanner.classList.add('hidden');
    }

    const topAlert = highestAlertForAsset(run, assetId);
    const points = (run.telemetry_series && run.telemetry_series[assetId]) || [];
    const available = METRIC_DEFS.filter((m) => points.some((p) => p[m.key] !== undefined && p[m.key] !== null));
    if (!available.some((m) => m.key === state.inspectorMetricKey)) {
      state.inspectorMetricKey = pickDefaultInspectorMetric(summary, available, topAlert);
    }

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
            chips.appendChild(h('span', { className: 'evidence-chip', text: k + '=' + v }));
          }
        }
        el.inspectorAlertsList.appendChild(h('div', { className: 'sheet-item', dataset: { tone: severityTone(a.severity) } }, [
          h('div', { className: 'sheet-item-head' }, [
            h('span', { className: 'status-tag', dataset: { tone: severityTone(a.severity) }, text: severityShape(a.severity) + ' ' + a.rule_id + ' · ' + a.severity }),
            h('span', { className: 'mono-meta', text: fmtTimeUTC(a.timestamp) + ' UTC' })
          ]),
          h('strong', { text: a.rule_title + ' — ' + conciseSymptomLine(a, null) }),
          a.recommended_action ? h('p', { className: 'sheet-item-next', text: a.recommended_action }) : null,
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
      ctx.font = '500 12px system-ui, sans-serif';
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

    let minV = Math.min(...vals.map((pt) => pt.v));
    let maxV = Math.max(...vals.map((pt) => pt.v));
    if (def.limit !== null && def.limit !== undefined) {
      minV = Math.min(minV, def.limit);
      maxV = Math.max(maxV, def.limit);
    }
    if (def.limitLow !== undefined) {
      minV = Math.min(minV, def.limitLow);
    }
    const span = Math.max(1, maxV - minV);
    minV -= span * 0.12;
    maxV += span * 0.14;

    const padL = 44;
    const padR = 14;
    const padT = 16;
    const padB = 22;
    const plotW = width - padL - padR;
    const plotH = height - padT - padB;
    const maxIdx = Math.max(1, points.length - 1);

    const xOf = (idx) => padL + (idx / maxIdx) * plotW;
    const yOf = (v) => padT + (1 - (v - minV) / (maxV - minV)) * plotH;

    // Calibrated grid
    ctx.strokeStyle = p.hairline;
    ctx.lineWidth = 1;
    ctx.font = '500 10px ui-monospace, monospace';
    ctx.fillStyle = p.muted;
    ctx.textAlign = 'right';
    for (let g = 0; g <= 3; g++) {
      const gv = minV + ((maxV - minV) * g) / 3;
      const gy = yOf(gv);
      ctx.beginPath();
      ctx.moveTo(padL, gy);
      ctx.lineTo(width - padR, gy);
      ctx.stroke();
      ctx.fillText(gv.toFixed(Math.abs(gv) >= 100 ? 0 : (Math.abs(gv) >= 10 ? 1 : 2)), padL - 6, gy + 3);
    }

    // Threshold dashed lines
    const drawLimitLine = (lim, lbl) => {
      const ly = yOf(lim);
      ctx.save();
      ctx.strokeStyle = p.crit;
      ctx.lineWidth = 1.2;
      ctx.setLineDash([4, 3]);
      ctx.beginPath();
      ctx.moveTo(padL, ly);
      ctx.lineTo(width - padR, ly);
      ctx.stroke();
      ctx.restore();
      ctx.fillStyle = p.crit;
      ctx.textAlign = 'left';
      ctx.fillText(lbl, padL + 5, Math.max(padT + 10, ly - 4));
    };
    if (def.limit !== null && def.limit !== undefined) {
      drawLimitLine(def.limit, 'LIMIT ' + def.limit + ' ' + def.unit);
    }
    if (def.limitLow !== undefined) {
      drawLimitLine(def.limitLow, 'MIN ' + def.limitLow + ' ' + def.unit);
    }

    // EWMA overlay
    if (ewmaVals.length > 1) {
      ctx.save();
      ctx.strokeStyle = p.info;
      ctx.lineWidth = 1.6;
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

    // Primary curve
    const lineCol = readCssVar('--' + def.colorKey, p.copper);
    ctx.strokeStyle = lineCol;
    ctx.lineWidth = 2.1;
    ctx.lineJoin = 'round';
    ctx.beginPath();
    vals.forEach((pt, idx) => {
      const px = xOf(pt.i);
      const py = yOf(pt.v);
      if (idx === 0) ctx.moveTo(px, py);
      else ctx.lineTo(px, py);
    });
    ctx.stroke();

    // Extreme point (including band-extreme for matte_temp_c)
    let extreme = vals[0];
    if (def.limitDir === 'band' && def.limit !== null && def.limit !== undefined && def.limitLow !== undefined) {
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
    ctx.fillStyle = lineCol;
    ctx.beginPath();
    ctx.arc(xOf(extreme.i), yOf(extreme.v), 4, 0, Math.PI * 2);
    ctx.fill();

    // Hover crosshair
    if (state.inspectorHoverIdx >= 0 && state.inspectorHoverIdx < vals.length) {
      const hp = vals[state.inspectorHoverIdx];
      const hx = xOf(hp.i);
      const hy = yOf(hp.v);
      ctx.save();
      ctx.strokeStyle = p.ink;
      ctx.globalAlpha = 0.4;
      ctx.lineWidth = 1;
      ctx.beginPath();
      ctx.moveTo(hx, padT);
      ctx.lineTo(hx, height - padB);
      ctx.stroke();
      ctx.restore();

      ctx.fillStyle = p.ink;
      ctx.beginPath();
      ctx.arc(hx, hy, 4.5, 0, Math.PI * 2);
      ctx.fill();

      el.inspectorHoverReadout.textContent = '#' + (hp.i + 1) + ' (' + fmtTimeUTC(hp.ts) + '): ' + hp.v.toFixed(2) + ' ' + def.unit;
    } else {
      const extremeLabel = def.limitDir === 'band' ? 'Extreme: ' : (def.limitDir === 'low' ? 'Min: ' : 'Peak: ');
      el.inspectorHoverReadout.textContent = extremeLabel + extreme.v.toFixed(2) + ' ' + def.unit + ' @ #' + (extreme.i + 1);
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
      const frac = Math.max(0, Math.min(1, (e.clientX - rect.left - 44) / Math.max(1, rect.width - 58)));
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

  /* ==================== WORKSPACE 2: LIVE LAB (BAGAN #5 & #6) ==================== */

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
    el.liveStatusPill.textContent = running ? ('LIVE · ' + scenarioLabel(st.live_sim_scenario).toUpperCase()) : 'STANDBY';
    el.liveStatusPill.dataset.tone = running ? 'ok' : 'muted';
    el.btnLiveToggle.textContent = running ? 'Stop' : 'Start Live \u25B6';
    el.btnLiveToggle.className = running ? 'btn btn-danger-soft btn-sm' : 'btn btn-primary btn-sm';

    el.liveStatTick.textContent = String(st.live_sim_tick || 0);
    el.liveStatWal.textContent = fmtBytes(st.wal_bytes || 0);
    el.liveStatBuffered.textContent = String(st.edge_buffered || 0);
    el.liveStatAccepted.textContent = String(st.hq_accepted || 0);
    el.liveStatDups.textContent = String(st.duplicates_dropped || 0);
    el.liveStatSap.textContent = (st.corrupt_truncated || 0) + ' / ' + (st.sap_delivered || 0) + ' ok · ' + (st.sap_dlq || 0) + ' dlq';

    el.btnOpenLiveRun.classList.toggle('hidden', !st.active_run_id);

    // Chaos LEDs & badges
    el.chaosLteLed.dataset.tone = st.lte_cut ? 'crit' : 'ok';
    el.chaosLteBadge.textContent = st.lte_cut ? 'BUFFERING' : 'ONLINE';
    el.chaosLteBadge.dataset.tone = st.lte_cut ? 'crit' : 'ok';
    el.btnChaosLte.textContent = st.lte_cut ? 'Restore LTE' : 'Cut LTE';

    el.chaosSapLed.dataset.tone = st.sap_outage ? 'crit' : 'ok';
    el.chaosSapBadge.textContent = st.sap_outage ? '503 DOWN' : 'ONLINE';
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
      el.liveEventFeed.appendChild(h('div', { className: 'empty-state', text: 'Standby — click Start Live or trigger a Chaos switch.' }));
      return;
    }
    for (const ev of state.liveFeed) {
      const tone = (ev.type === 'alert' || ev.type === 'sap_dlq')
        ? 'crit'
        : (ev.type === 'wal_buffered' || ev.type === 'sap_retry' || ev.type === 'torn_wal_recovered'
          ? 'warn'
          : (ev.type === 'sap_delivered' || ev.type === 'wal_flushed' ? 'ok' : 'info'));
      el.liveEventFeed.appendChild(h('div', { className: 'feed-row', title: ev.detail || ev.headline }, [
        h('span', { className: 'feed-time', text: fmtTimeUTC(ev.timestamp) }),
        h('span', { className: 'feed-dot', dataset: { tone }, 'aria-hidden': 'true' }),
        h('span', { className: 'feed-text', text: ev.headline })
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
    if (state.tab === 'live') drawLiveOscilloscope();
  }

  /* ---- BAGAN #5: Live Sensor Oscilloscope ---- */
  function drawLiveOscilloscope() {
    if (!el.liveOscCanvas) return;
    const { ctx, width, height } = setupHiDPICanvas(el.liveOscCanvas);
    ctx.clearRect(0, 0, width, height);

    const p = palette();
    const padL = 40;
    const padR = 68;
    const padT = 26;
    const padB = 18;
    const plotW = Math.max(40, width - padL - padR);
    const plotH = Math.max(40, height - padT - padB);
    const yOfPct = (pct) => padT + (1 - Math.max(0, Math.min(130, pct)) / 130) * plotH;

    // Calibrated horizontal grid
    ctx.strokeStyle = p.hairline;
    ctx.lineWidth = 1;
    ctx.font = '500 9.5px ui-monospace, monospace';
    ctx.fillStyle = p.muted;
    ctx.textAlign = 'right';
    for (const mark of [0, 50, 100, 125]) {
      const y = yOfPct(mark);
      ctx.beginPath();
      ctx.moveTo(padL, y);
      ctx.lineTo(padL + plotW, y);
      ctx.stroke();
      ctx.fillText(mark + '%', padL - 5, y + 3);
    }

    // 100% Limit rule
    const limY = yOfPct(100);
    ctx.save();
    ctx.strokeStyle = p.crit;
    ctx.lineWidth = 1.3;
    ctx.setLineDash([5, 3]);
    ctx.beginPath();
    ctx.moveTo(padL, limY);
    ctx.lineTo(padL + plotW, limY);
    ctx.stroke();
    ctx.restore();
    ctx.fillStyle = p.crit;
    ctx.textAlign = 'left';
    ctx.fillText('100% LIMIT', padL + 5, limY - 4);

    const channels = [
      { key: 'coolant', label: 'Coolant', max: 108, unit: '°C', dec: 0, color: p.crit },
      { key: 'so2', label: 'SO2', max: 250, unit: 'ppm', dec: 0, color: p.warn },
      { key: 'matte', label: 'Matte', max: 1310, unit: '°C', dec: 0, color: p.copper },
      { key: 'vib', label: 'Vib', max: 7.5, unit: 'mm/s', dec: 1, color: p.info }
    ];

    if (state.liveSeries.length === 0) {
      ctx.fillStyle = p.muted;
      ctx.font = '500 12px system-ui, sans-serif';
      ctx.textAlign = 'center';
      ctx.fillText('Click Start Live to stream real-time sensor traces.', padL + plotW * 0.5, padT + plotH * 0.54);
      return;
    }

    const last = state.liveSeries[state.liveSeries.length - 1];
    ctx.textAlign = 'left';
    ctx.font = '700 10px ui-monospace, monospace';
    let lx = padL;
    for (const ch of channels) {
      const valStr = last[ch.key].toFixed(ch.dec) + ch.unit;
      const txt = ch.label + ' ' + valStr;
      ctx.fillStyle = ch.color;
      ctx.fillText(txt, lx, 15);
      lx += ctx.measureText(txt).width + 12;

      ctx.strokeStyle = ch.color;
      ctx.lineWidth = 1.9;
      ctx.lineJoin = 'round';
      ctx.beginPath();
      let lastX = padL;
      let lastY = yOfPct(0);
      state.liveSeries.forEach((pt, idx) => {
        const px = padL + (idx / Math.max(1, state.liveSeries.length - 1)) * plotW;
        const py = yOfPct((pt[ch.key] / ch.max) * 100);
        if (idx === 0) ctx.moveTo(px, py);
        else ctx.lineTo(px, py);
        lastX = px;
        lastY = py;
      });
      ctx.stroke();

      // Right-edge live tag
      ctx.fillStyle = ch.color;
      ctx.beginPath();
      ctx.arc(lastX, lastY, 2.8, 0, Math.PI * 2);
      ctx.fill();
      ctx.font = '700 9.5px ui-monospace, monospace';
      ctx.fillText(valStr, padL + plotW + 6, lastY + 3);
    }
  }

  /* ---- BAGAN #6: 1:1 Draggable Calibrated Timeline Scrubber ---- */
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
    el.replayStatusText.textContent = 'T' + (clamped + 1) + '/' + total + ' · ' + fmtTimeUTC(frame.timestamp) +
      ' · ' + alerts.length + ' alert' + (alerts.length === 1 ? '' : 's') + (crit ? (' (' + crit + ' CRIT)') : '');

    clearEl(el.replayStageStrip);
    for (const st of STAGES) {
      const zoneAlerts = alerts.filter((a) => a.zone === st.zone);
      const tone = zoneAlerts.some((a) => a.severity === 'CRITICAL')
        ? 'crit'
        : (zoneAlerts.length > 0 ? 'warn' : 'ok');
      el.replayStageStrip.appendChild(h('span', {
        className: 'status-tag',
        dataset: { tone },
        text: st.short + ' ' + (zoneAlerts.length ? zoneAlerts.length + '!' : 'OK')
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
    const cy = height * 0.52;

    // Calibrated Swiss tick ruler
    const total = Math.max(1, state.replayTicks.length);
    const tickCount = Math.min(30, Math.max(10, total));
    for (let i = 0; i <= tickCount; i++) {
      const tx = padX + (i / tickCount) * trackW;
      const major = i % 5 === 0;
      ctx.strokeStyle = major ? p.hairlineStrong : p.hairline;
      ctx.lineWidth = major ? 1.2 : 0.8;
      ctx.beginPath();
      ctx.moveTo(tx, cy + 5);
      ctx.lineTo(tx, cy + (major ? 12 : 9));
      ctx.stroke();
    }

    // Track rail
    ctx.strokeStyle = p.hairlineStrong;
    ctx.lineWidth = 3;
    ctx.beginPath();
    ctx.moveTo(padX, cy);
    ctx.lineTo(padX + trackW, cy);
    ctx.stroke();

    const thumbX = padX + state.scrubberProgress * trackW + state.scrubberDragOffset;
    const clampedFillX = Math.max(padX, Math.min(padX + trackW, thumbX));
    ctx.strokeStyle = p.copper;
    ctx.lineWidth = 3;
    ctx.beginPath();
    ctx.moveTo(padX, cy);
    ctx.lineTo(clampedFillX, cy);
    ctx.stroke();

    // Diamond alert markers along timeline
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
          const my = cy - 11;
          ctx.fillStyle = a.severity === 'CRITICAL' ? p.crit : p.warn;
          ctx.beginPath();
          ctx.moveTo(mx, my - 4);
          ctx.lineTo(mx + 4, my);
          ctx.lineTo(mx, my + 4);
          ctx.lineTo(mx - 4, my);
          ctx.closePath();
          ctx.fill();
        }
      }
    }

    // Crisp instrument cursor thumb
    ctx.fillStyle = p.ink;
    ctx.strokeStyle = p.copper;
    ctx.lineWidth = 2;
    roundRectPath(ctx, thumbX - 5, cy - 9, 10, 18, 2);
    ctx.fill();
    ctx.stroke();

    ctx.font = '600 9.5px ui-monospace, monospace';
    ctx.fillStyle = p.muted;
    ctx.textAlign = 'left';
    ctx.fillText('T1', padX, height - 4);
    ctx.textAlign = 'right';
    ctx.fillText('T' + state.replayTicks.length, width - padX, height - 4);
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

    el.uploadStatusMsg.textContent = 'Evaluating ' + file.name + '...';
    try {
      const text = await file.text();
      const run = await apiFetch('/api/runs/upload?format=' + format + '&filename=' + encodeURIComponent(file.name), {
        method: 'POST',
        headers: { 'Content-Type': ct },
        body: text
      });
      el.uploadStatusMsg.textContent = file.name + ' -> ' + run.health_score + '/100 (' + (run.alerts || []).length + ' alerts)';
      toast('Uploaded ' + file.name + ' -> ' + run.run_id, 'ok');
      await refreshRunsList(run.run_id);
      switchTab('overview');
    } catch (err) {
      el.uploadStatusMsg.textContent = 'Failed: ' + err.message;
      toast('Upload error: ' + err.message, 'crit');
    } finally {
      el.uploadFileInput.value = '';
    }
  }

  /* ==================== WORKSPACE 3: METAL BALANCE (BAGAN #7 & #8) ==================== */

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

  function updateSliderReadouts() {
    const w = state.whatIf;
    el.valMoisture.textContent = w.moisturePct.toFixed(1) + '%';
    el.valCuGrade.textContent = w.cuGradePct.toFixed(2) + '%';
    el.valAuGrade.textContent = w.auGradeGt.toFixed(2) + ' g/t';
    el.valBeltVar.textContent = w.beltVarPct.toFixed(1) + '%';
    el.valCuRec.textContent = w.cuRecPct.toFixed(1) + '%';
    el.valClosureSim.textContent = w.closureGapPct.toFixed(1) + '%';
    el.valSmeltRec.textContent = w.smeltRecPct.toFixed(1) + '%';
    el.valPrices.textContent = '$' + Math.round(w.cuPrice).toLocaleString('en-US') + ' · $' + Math.round(w.auPrice);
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
        return a.message || a.rule_title || rid;
    }
  }

  function renderBalanceFromWhatIf(serverReport, serverImpactUSD, verdictMsg) {
    const rep = serverReport || computeLocalPreviewReport();
    state.sankeyLastReport = rep;

    el.balanceVerdictPill.textContent = (rep.balanced ? '\u25CF BALANCED' : '\u25A0 IMBALANCED');
    el.balanceVerdictPill.dataset.tone = rep.balanced ? 'ok' : 'crit';

    const cuLossT = Math.abs(rep.unaccounted_cu_mg || 0) / 1e9;
    const auLossG = Math.abs(rep.unaccounted_au_ug || 0) / 1e6;
    const impact = serverImpactUSD !== undefined
      ? serverImpactUSD
      : (rep.balanced ? 0 : Math.round(cuLossT * state.whatIf.cuPrice + auLossG * state.whatIf.auPrice));
    el.whatifImpactVal.textContent = fmtUSD(impact) + ' / shift';

    el.whatifVerdictText.textContent = verdictMsg || (rep.balanced
      ? 'Preview: mass balance closes cleanly.'
      : 'Preview: ' + (rep.alerts || []).length + ' breach(es) · Verify Exact (Go)');

    clearEl(el.balanceAlertsList);
    const balAlerts = rep.alerts || [];
    el.balanceAlertsList.classList.toggle('hidden', balAlerts.length === 0);
    for (const a of balAlerts) {
      const tone = severityTone(a.severity);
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
        h('span', { className: 'mono-code', text: severityShape(a.severity) + ' ' + a.rule_id + ' ·' }),
        h('span', { text: formatBalanceAlertChipText(a, rep) })
      ]));
    }

    drawSankeyDiagram(rep);
    drawBalanceGauges(rep);
  }

  /* ---- BAGAN #7: Copper & Gold Sankey Flow ---- */
  function drawSankeyDiagram(rep) {
    if (state.tab !== 'balance' || !rep || !el.sankeyCanvas) return;
    const { ctx, width, height } = setupHiDPICanvas(el.sankeyCanvas);
    ctx.clearRect(0, 0, width, height);

    const p = palette();
    const padX = 12;
    const usableW = Math.max(300, width - padX * 2);
    const colW = Math.min(160, Math.max(94, usableW * 0.195));
    const totalGap = Math.max(48, usableW - colW * 4);
    const gap01 = Math.max(totalGap * 0.40, Math.min(80, totalGap * 0.46));
    const gapRest = Math.max(14, (totalGap - gap01) / 2);
    const xs = [
      padX,
      padX + colW + gap01,
      padX + colW * 2 + gap01 + gapRest,
      padX + colW * 3 + gap01 + gapRest * 2
    ];

    const pitWmt = (rep.pit_dispatch_ore_kg || 0) / 1000;
    const beltWmt = (rep.crusher_belt_scale_ore_kg || 0) / 1000;
    const feedDmt = (rep.feed_dry_ore_kg || beltWmt * 1000) / 1000;
    const feedCuT = (rep.feed_cu_mg || 0) / 1e9;
    const concCuT = (rep.concentrate_cu_mg || 0) / 1e9;
    const tailCuT = (rep.tailing_cu_mg || 0) / 1e9;
    const unaccCuT = Math.abs(rep.unaccounted_cu_mg || 0) / 1e9;
    const smelterRecBps = rep.smelter_recovery_bps || 0;
    const cathodeCuT = concCuT * (smelterRecBps / 10000);
    const feedAuKg = (rep.feed_au_ug || 0) / 1e9;
    const concAuKg = (rep.concentrate_au_ug || 0) / 1e9;
    const moistPct = beltWmt > 0 ? Math.max(0, (1 - feedDmt / beltWmt) * 100) : 0;

    const nodes = [
      {
        id: 'pit', x: xs[0], y: 66, w: colW, h: 82, accent: p.ink2,
        title: '01 PIT WMT',
        line1: pitWmt.toLocaleString('en-US', { maximumFractionDigits: 0 }) + ' t wet',
        line2: 'Belt var ' + fmtPct(rep.haulage_variance_bps, 2),
        exact: 'Pit: ' + (rep.pit_dispatch_ore_kg || 0).toLocaleString('en-US') + ' kg WMT | Belt: ' + (rep.crusher_belt_scale_ore_kg || 0).toLocaleString('en-US') + ' kg'
      },
      {
        id: 'feed', x: xs[1], y: 66, w: colW, h: 82, accent: p.copper,
        title: '02 MILL DMT',
        line1: feedDmt.toLocaleString('en-US', { maximumFractionDigits: 0 }) + ' t dry',
        line2: feedCuT.toFixed(1) + 't Cu · ' + feedAuKg.toFixed(1) + 'kg Au',
        exact: 'Feed: ' + (rep.feed_cu_mg || 0).toLocaleString('en-US') + ' mg Cu | ' + (rep.feed_au_ug || 0).toLocaleString('en-US') + ' ug Au'
      },
      {
        id: 'conc', x: xs[2], y: 18, w: colW, h: 74, accent: p.copper,
        title: '03 CONCENTRATE',
        line1: concCuT.toFixed(1) + 't Cu (' + fmtPct(rep.cu_recovery_bps, 1) + ')',
        line2: concAuKg.toFixed(1) + 'kg Au (' + fmtPct(rep.au_recovery_bps, 1) + ')',
        exact: 'Conc: ' + (rep.concentrate_cu_mg || 0).toLocaleString('en-US') + ' mg Cu | ' + (rep.concentrate_au_ug || 0).toLocaleString('en-US') + ' ug Au'
      },
      {
        id: 'tail', x: xs[2], y: 108, w: colW, h: 68, accent: p.muted,
        title: 'TAILINGS',
        line1: tailCuT.toFixed(1) + ' t Cu',
        line2: ((rep.tailing_dry_kg || 0) / 1000).toLocaleString('en-US', { maximumFractionDigits: 0 }) + ' t dry',
        exact: 'Tailings: ' + (rep.tailing_cu_mg || 0).toLocaleString('en-US') + ' mg Cu | ' + (rep.tailing_au_ug || 0).toLocaleString('en-US') + ' ug Au'
      },
      {
        id: 'gap', x: xs[2], y: 192, w: colW, h: 68, accent: rep.closure_error_bps > 250 ? p.crit : p.ok,
        title: 'UNACCOUNTED',
        line1: unaccCuT.toFixed(2) + 't Cu (' + fmtPct(rep.closure_error_bps, 2) + ')',
        line2: rep.closure_error_bps > 250 ? '> 2.50% limit' : 'Within 2.50%',
        exact: 'Unaccounted: ' + (rep.unaccounted_cu_mg || 0).toLocaleString('en-US') + ' mg Cu | ' + (rep.unaccounted_au_ug || 0).toLocaleString('en-US') + ' ug Au'
      },
      {
        id: 'smelt', x: xs[3], y: 36, w: colW, h: 94, accent: p.gold,
        title: '04 CATHODE & DORE',
        line1: cathodeCuT.toFixed(1) + ' t Cu Cathode',
        line2: 'Smelt ' + fmtPct(rep.smelter_recovery_bps, 1),
        exact: 'Cathode Cu Rec: ' + fmtPct(rep.smelter_recovery_bps, 2) + ' | Solids Gap: ' + fmtPct(rep.solids_closure_error_bps, 2)
      }
    ];
    state.sankeyNodes = nodes;

    const drawRibbon = (a, b, color, thickness) => {
      const x1 = a.x + a.w;
      const y1 = a.y + a.h * 0.5;
      const x2 = b.x;
      const y2 = b.y + b.h * 0.5;
      const cx = (x1 + x2) * 0.5;
      ctx.save();
      ctx.strokeStyle = color;
      ctx.globalAlpha = 0.28;
      ctx.lineWidth = Math.max(4, thickness);
      ctx.beginPath();
      ctx.moveTo(x1, y1);
      ctx.bezierCurveTo(cx, y1, cx, y2, x2, y2);
      ctx.stroke();
      ctx.restore();
    };

    drawRibbon(nodes[0], nodes[1], p.copper, 26);
    drawRibbon(nodes[1], nodes[2], p.copper, Math.max(8, (rep.cu_recovery_bps / 10000) * 26));
    drawRibbon(nodes[1], nodes[3], p.muted, 9);
    drawRibbon(nodes[1], nodes[4], rep.closure_error_bps > 250 ? p.crit : p.ok, Math.max(3, Math.min(16, rep.closure_error_bps / 25)));
    drawRibbon(nodes[2], nodes[5], p.gold, 20);

    // Moisture deduction label cleanly positioned above the connecting band & node tops
    const moistMidX = (nodes[0].x + nodes[0].w + nodes[1].x) * 0.5;
    const moistLabelY = nodes[0].y - 12;
    const bandTopY = nodes[0].y + nodes[0].h * 0.5 - 15;
    ctx.save();
    ctx.strokeStyle = p.hairlineStrong;
    ctx.lineWidth = 1;
    ctx.setLineDash([2, 2]);
    ctx.beginPath();
    ctx.moveTo(moistMidX, moistLabelY + 4);
    ctx.lineTo(moistMidX, bandTopY);
    ctx.stroke();
    ctx.restore();

    ctx.fillStyle = p.muted;
    ctx.font = '600 9.5px ui-monospace, monospace';
    ctx.textAlign = 'center';
    ctx.fillText('-' + moistPct.toFixed(1) + '% H2O', moistMidX, moistLabelY);

    for (const n of nodes) {
      const hovered = state.sankeyHoverNode && state.sankeyHoverNode.id === n.id;
      ctx.fillStyle = p.surface;
      ctx.strokeStyle = hovered ? n.accent : p.hairlineStrong;
      ctx.lineWidth = hovered ? 1.8 : 1;
      roundRectPath(ctx, n.x, n.y, n.w, n.h, 3);
      ctx.fill();
      ctx.stroke();

      // Left vertical semantic bar
      ctx.fillStyle = n.accent;
      ctx.fillRect(n.x, n.y, 3, n.h);

      ctx.save();
      ctx.beginPath();
      ctx.rect(n.x + 6, n.y, n.w - 10, n.h);
      ctx.clip();

      ctx.fillStyle = p.muted;
      ctx.font = '700 9px ui-monospace, monospace';
      ctx.textAlign = 'left';
      ctx.fillText(n.title, n.x + 9, n.y + 18);

      ctx.fillStyle = p.ink;
      ctx.font = (colW < 126 ? '700 10.5px ' : '700 12px ') + 'system-ui, -apple-system, sans-serif';
      ctx.fillText(n.line1, n.x + 9, n.y + 39);

      ctx.fillStyle = p.ink2;
      ctx.font = (colW < 126 ? '600 9px ' : '600 10px ') + 'ui-monospace, monospace';
      ctx.fillText(n.line2, n.x + 9, n.y + 56);
      ctx.restore();
    }
  }

  /* ---- BAGAN #8: Metallurgical Performance Bullet Gauges ---- */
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
        targetLabel: '88%',
        ok: cuRec >= 85, warn: cuRec >= 84 && cuRec < 85,
        color: p.copper
      },
      {
        label: 'Au Recovery',
        val: auRec,
        valText: auRec !== null ? (auRec.toFixed(2) + '%') : 'N/A',
        min: 50, max: 100, target: 80,
        targetLabel: '80%',
        ok: auRec === null || auRec >= 75, warn: auRec !== null && auRec >= 70 && auRec < 75,
        color: p.gold
      },
      {
        label: 'Cu Closure Gap',
        val: cuClose,
        valText: cuClose.toFixed(2) + '%',
        min: 0, max: 6, target: 2.5,
        targetLabel: '2.5%',
        ok: cuClose <= 2.0, warn: cuClose > 2.0 && cuClose <= 2.5,
        color: cuClose > 2.5 ? p.crit : p.ok
      },
      {
        label: 'Solids Closure',
        val: solids,
        valText: solids.toFixed(2) + '%',
        min: 0, max: 5, target: 2.0,
        targetLabel: '2.0%',
        ok: solids <= 1.5, warn: solids > 1.5 && solids <= 2.0,
        color: solids > 2.0 ? p.crit : p.ok
      },
      {
        label: 'Smelter Cathode',
        val: smeltRec,
        valText: smeltRec.toFixed(2) + '%',
        min: 88, max: 100, target: 95.5,
        targetLabel: '95.5%',
        ok: smeltRec >= 96, warn: smeltRec >= 95.5 && smeltRec < 96,
        color: smeltRec < 95.5 ? p.crit : p.gold
      },
      {
        label: 'Fleet Fuel Drift',
        val: Math.max(0, fuelDrift),
        valText: (fuelDrift >= 0 ? '+' : '') + fuelDrift.toFixed(1) + '%',
        min: 0, max: 30, target: 18,
        targetLabel: '+18%',
        ok: fuelDrift <= 12, warn: fuelDrift > 12 && fuelDrift <= 18,
        color: fuelDrift > 18 ? p.crit : (fuelDrift > 12 ? p.warn : p.ok)
      }
    ];

    const rowH = height / gauges.length;
    const padX = 4;
    const barW = Math.max(80, width - padX * 2);

    gauges.forEach((g, idx) => {
      const y = idx * rowH;
      const toneCol = g.ok ? g.color : (g.warn ? p.warn : p.crit);

      // Header row: metric label + bold readout + target tag
      ctx.font = '600 11px system-ui, -apple-system, sans-serif';
      ctx.fillStyle = p.ink;
      ctx.textAlign = 'left';
      ctx.fillText(g.label, padX, y + 15);

      ctx.font = '700 11px ui-monospace, monospace';
      ctx.fillStyle = g.val === null ? p.muted : (g.ok ? p.ink : toneCol);
      ctx.textAlign = 'right';
      ctx.fillText(g.valText + ' / ' + g.targetLabel, width - padX, y + 15);

      // Bullet bar track with qualitative nominal/breach zone shading
      const barY = y + 23;
      const barH = 10;
      const tFrac = Math.max(0, Math.min(1, (g.target - g.min) / (g.max - g.min)));
      const tx = padX + tFrac * barW;
      const higherIsBetter = g.label.includes('Recovery') || g.label.includes('Cathode');

      ctx.fillStyle = p.recess;
      ctx.fillRect(padX, barY, barW, barH);
      ctx.fillStyle = p.critTint;
      if (higherIsBetter) {
        ctx.fillRect(padX, barY, tx - padX, barH);
      } else {
        ctx.fillRect(tx, barY, padX + barW - tx, barH);
      }

      if (g.val !== null) {
        const frac = Math.max(0, Math.min(1, (g.val - g.min) / (g.max - g.min)));
        ctx.fillStyle = toneCol;
        ctx.fillRect(padX, barY + 2, Math.max(3, frac * barW), barH - 4);
      }

      // Target/limit vertical tick marker
      ctx.strokeStyle = p.ink;
      ctx.lineWidth = 2;
      ctx.beginPath();
      ctx.moveTo(tx, barY - 2);
      ctx.lineTo(tx, barY + barH + 2);
      ctx.stroke();

      if (idx < gauges.length - 1) {
        ctx.strokeStyle = p.hairline;
        ctx.lineWidth = 0.7;
        ctx.beginPath();
        ctx.moveTo(0, y + rowH);
        ctx.lineTo(width, y + rowH);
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
        (res.saved_run_id ? (' · Saved ' + res.saved_run_id) : '');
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

  /* ==================== WORKSPACE 4: AUDIT & COMPARE (BAGAN #9) ==================== */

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

      state.lastDiffPayload = { diff, auDeltaBps };

      el.diffVerdictBanner.dataset.tone = diff.regressed ? 'crit' : 'ok';
      el.diffVerdictBanner.textContent = diff.regressed
        ? ('\u25A0 REGRESSION · ' + (diff.regression_reasons && diff.regression_reasons[0] ? diff.regression_reasons[0] : 'Degraded'))
        : '\u25CF NO REGRESSION';

      drawDiffChart(state.lastDiffPayload);
      renderDiffIssueList(el.diffNewList, diff.new_alerts || [], 'No new alerts.', state.diffCandId);
      renderDiffIssueList(el.diffResolvedList, diff.resolved_alerts || [], 'None resolved.', state.diffBaseId);
    } catch (err) {
      el.diffVerdictBanner.dataset.tone = 'crit';
      el.diffVerdictBanner.textContent = 'Diff failed: ' + err.message;
    }
  }

  /* ---- BAGAN #9: Shift Regression Diverging Bar Chart ---- */
  function drawDiffChart(payload) {
    if (state.tab !== 'audit' || !el.diffChartCanvas) return;
    const { ctx, width, height } = setupHiDPICanvas(el.diffChartCanvas);
    ctx.clearRect(0, 0, width, height);

    const p = palette();
    if (!payload || !payload.diff) {
      ctx.fillStyle = p.muted;
      ctx.font = '500 12px system-ui, sans-serif';
      ctx.textAlign = 'center';
      ctx.fillText('Select two shifts to compare deltas.', width / 2, height / 2);
      return;
    }

    const diff = payload.diff;
    const auDeltaPct = payload.auDeltaBps !== null ? (payload.auDeltaBps / 100) : 0;
    const recDeltaPct = (diff.recovery_delta_bps || 0) / 100;
    const closeDeltaPct = (diff.closure_delta_bps || 0) / 100;

    // Each metric maps to signed improvement score in [-1, 1] (right = improved/green, left = degraded/red)
    const items = [
      {
        label: 'Health Score',
        deltaText: (diff.score_delta > 0 ? '+' : '') + diff.score_delta + ' pts',
        subText: diff.baseline_score + ' -> ' + diff.candidate_score,
        norm: Math.max(-1, Math.min(1, diff.score_delta / 50)),
        rawSign: diff.score_delta
      },
      {
        label: 'Cu Recovery',
        deltaText: (recDeltaPct > 0 ? '+' : '') + recDeltaPct.toFixed(2) + '%',
        subText: 'concentrator',
        norm: Math.max(-1, Math.min(1, recDeltaPct / 10)),
        rawSign: recDeltaPct
      },
      {
        label: 'Au Recovery',
        deltaText: payload.auDeltaBps !== null ? ((auDeltaPct > 0 ? '+' : '') + auDeltaPct.toFixed(2) + '%') : 'N/A',
        subText: 'gold circuit',
        norm: payload.auDeltaBps !== null ? Math.max(-1, Math.min(1, auDeltaPct / 10)) : 0,
        rawSign: payload.auDeltaBps !== null ? auDeltaPct : 0
      },
      {
        label: 'Closure Gap',
        deltaText: (closeDeltaPct > 0 ? '+' : '') + closeDeltaPct.toFixed(2) + '%',
        subText: 'lower is better',
        norm: Math.max(-1, Math.min(1, -closeDeltaPct / 5)),
        rawSign: -closeDeltaPct
      },
      {
        label: 'Critical Alerts',
        deltaText: (diff.critical_delta > 0 ? '+' : '') + diff.critical_delta,
        subText: 'fewer is better',
        norm: Math.max(-1, Math.min(1, -diff.critical_delta / 5)),
        rawSign: -diff.critical_delta
      }
    ];

    const padT = 22;
    const padB = 8;
    const labelW = Math.min(132, Math.max(96, width * 0.22));
    const rightW = Math.min(110, Math.max(82, width * 0.18));
    const plotX = labelW + 8;
    const plotW = Math.max(80, width - labelW - rightW - 16);
    const zeroX = plotX + plotW * 0.5;
    const halfW = plotW * 0.46;
    const rowH = (height - padT - padB) / items.length;

    // Axis headers
    ctx.font = '600 9.5px ui-monospace, monospace';
    ctx.fillStyle = p.crit;
    ctx.textAlign = 'left';
    ctx.fillText('\u2190 DEGRADED', plotX, 13);
    ctx.fillStyle = p.muted;
    ctx.textAlign = 'center';
    ctx.fillText('0', zeroX, 13);
    ctx.fillStyle = p.ok;
    ctx.textAlign = 'right';
    ctx.fillText('IMPROVED \u2192', plotX + plotW, 13);

    // Center zero axis
    ctx.strokeStyle = p.hairlineStrong;
    ctx.lineWidth = 1.2;
    ctx.beginPath();
    ctx.moveTo(zeroX, padT - 3);
    ctx.lineTo(zeroX, height - padB);
    ctx.stroke();

    items.forEach((it, idx) => {
      const y = padT + idx * rowH;
      const midY = y + rowH * 0.5;
      const barH = 12;

      // Label + baseline->candidate micro-context
      ctx.fillStyle = p.ink;
      ctx.font = '600 11px system-ui, -apple-system, sans-serif';
      ctx.textAlign = 'left';
      ctx.fillText(it.label, 4, midY - 1);

      ctx.fillStyle = p.muted;
      ctx.font = '500 9px ui-monospace, monospace';
      ctx.fillText(it.subText, 4, midY + 10);

      // Neutral background rail
      ctx.fillStyle = p.surface;
      ctx.fillRect(plotX, midY - barH * 0.5, plotW, barH);

      // Diverging bar
      const col = it.rawSign < -0.0001 ? p.crit : (it.rawSign > 0.0001 ? p.ok : p.muted);
      if (Math.abs(it.norm) > 0.01) {
        const bw = Math.max(4, Math.abs(it.norm) * halfW);
        const bx = it.norm >= 0 ? zeroX : zeroX - bw;
        ctx.fillStyle = col;
        ctx.fillRect(bx, midY - barH * 0.5 + 1.5, bw, barH - 3);
      } else {
        ctx.fillStyle = p.muted;
        ctx.fillRect(zeroX - 1.5, midY - 4, 3, 8);
      }

      // Delta readout right column
      ctx.fillStyle = col;
      ctx.font = '700 11px ui-monospace, monospace';
      ctx.textAlign = 'right';
      ctx.fillText(it.deltaText, width - 4, midY + 4);

      if (idx < items.length - 1) {
        ctx.strokeStyle = p.hairline;
        ctx.lineWidth = 0.6;
        ctx.beginPath();
        ctx.moveTo(0, y + rowH);
        ctx.lineTo(width, y + rowH);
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
        h('span', null, [
          h('strong', { className: 'mono-code', text: a.rule_id + ' · ' + a.asset_id }),
          ' ' + a.rule_title
        ]),
        h('span', { className: 'status-tag', dataset: { tone: severityTone(a.severity) }, text: a.severity })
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
      ].filter(Boolean).join(' · ');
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
      return parts.join(' · ');
    }
    return raw.length > 64 ? (raw.slice(0, 63) + '\u2026') : raw;
  }

  function renderAuditSection(run) {
    const entries = Array.isArray(run.audit_log) ? run.audit_log : [];
    const valid = Boolean(run.audit_chain_valid);
    el.auditChainPill.textContent = valid ? ('\u25CF VALID · ' + entries.length) : '\u25A0 BROKEN';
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
      const shortHash = (e.hash || '').slice(0, 12) + '...';
      el.auditTableBody.appendChild(h('tr', null, [
        h('td', { className: 'mono-code', text: '#' + e.seq }),
        h('td', { className: 'mono-code', text: fmtTimeUTC(e.timestamp) }),
        h('td', { text: e.actor }),
        h('td', { className: 'mono-code', text: e.action }),
        h('td', { className: 'mono-code', text: e.target_id }),
        h('td', { className: 'mono-code', text: formatAuditDetailCompact(e.detail), title: e.detail || '' }),
        h('td', null, [
          h('button', {
            type: 'button',
            className: 'btn btn-ghost btn-xs mono-code',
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
      h('strong', { text: 'GENESIS' }),
      h('span', { text: 'Anchor' })
    ]));
    for (const e of entries) {
      el.auditChainVisual.appendChild(h('span', { className: 'chain-arrow', text: '\u2192' }));
      const broken = brokenFromSeq > 0 && e.seq >= brokenFromSeq;
      el.auditChainVisual.appendChild(h('div', {
        className: 'chain-node',
        dataset: { tone: broken ? 'broken' : 'ok' }
      }, [
        h('strong', { text: '#' + e.seq + ' ' + e.action + (broken ? ' \u2717' : ' \u2713') }),
        h('span', { text: (e.hash || '').slice(0, 10) })
      ]));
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
          h('strong', { className: 'rule-card-title', text: r.id + ' · ' + r.title }),
          h('span', { className: 'status-tag', dataset: { tone: severityTone(r.severity) }, text: severityShape(r.severity) + ' ' + r.severity })
        ]),
        h('p', { className: 'rule-card-desc', text: r.description }),
        h('div', {
          className: 'rule-card-meta',
          text: (r.sap_notif_type || 'N/A') + ' / ' + (r.sap_damage_code || 'N/A') + (r.generates_work_order ? ' · Auto-WO' : ' · Alert')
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
      drawFlowConduit();
      drawAllSparklines();
      drawBulletChart();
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

  function wireEventListeners() {
    // Workspace Nav + WAI-ARIA Arrow Keys
    el.tabButtons.forEach((btn, idx) => {
      btn.addEventListener('click', () => switchTab(btn.dataset.tab));
      btn.addEventListener('keydown', (e) => {
        if (e.key === 'ArrowRight' || e.key === 'ArrowLeft') {
          e.preventDefault();
          const dir = e.key === 'ArrowRight' ? 1 : -1;
          const next = el.tabButtons[(idx + dir + el.tabButtons.length) % el.tabButtons.length];
          next.focus();
          switchTab(next.dataset.tab);
        }
      });
    });

    // Topbar Controls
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
      toast('Role: ' + p.fullName + ' (' + p.roleLabel + ')', 'info');
    });

    el.btnTheme.addEventListener('click', () => {
      const isDark = document.documentElement.dataset.theme === 'dark';
      applyTheme(isDark ? 'light' : 'dark');
    });

    el.btnOpenRules.addEventListener('click', (e) => openRulesModal(e.currentTarget));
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
    el.inlineRulesSearch.addEventListener('input', () => renderRuleCards(el.inlineRulesList, el.inlineRulesSearch.value));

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
      state.zoneFilter = el.filterZone.value;
      if (state.currentRun) renderDecisionQueue(state.currentRun);
    });
    el.filterSearch.addEventListener('input', () => {
      state.searchQuery = el.filterSearch.value;
      if (state.currentRun) renderDecisionQueue(state.currentRun);
    });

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
        toast(running ? 'Stopped live stream.' : 'Live stream started.', 'ok');
      } catch (err) {
        toast('Live sim error: ' + err.message, 'crit');
      } finally {
        el.btnLiveToggle.disabled = false;
      }
    });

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
        toast('Edge WAL flushed with idempotent dedup.', 'ok');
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
          el.chaosWalBadge.textContent = 'RECOVERED';
          el.chaosWalBadge.dataset.tone = 'ok';
          el.chaosWalResult.textContent = 'Truncated ' + res.torn_wal.corrupt_truncated + ' tail (' +
            res.torn_wal.bytes_before + 'B -> ' + res.torn_wal.bytes_after + 'B) · ' +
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

    // Drag & drop Upload
    el.uploadDropzone.addEventListener('click', () => el.uploadFileInput.click());
    el.uploadDropzone.addEventListener('keydown', (e) => {
      if (e.key === 'Enter' || e.key === ' ') {
        e.preventDefault();
        el.uploadFileInput.click();
      }
    });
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

    // Metal Balance Sliders & Sankey Hover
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
          state.currentRun.reconciliation ? 'Exact shift mass balance (Go int64)' : 'No shift assay · What-If sandbox'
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
        el.sankeyHoverReadout.textContent = hit ? hit.exact : 'Hover node for exact mg Cu / ug Au';
        drawSankeyDiagram(state.sankeyLastReport);
      }
    });
    el.sankeyCanvas.addEventListener('pointerleave', () => {
      state.sankeyHoverNode = null;
      el.sankeyHoverReadout.textContent = 'Hover node for exact mg Cu / ug Au';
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
          ? ('PASSED · Verified all ' + res.entries + ' SHA-256 chain entries live from disk.')
          : ('FAILED · ' + res.error);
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
          ? ('Tamper Caught · Mutating #' + res.tampered_seq + ' broke SHA-256 (' + res.verification_err + '). Disk chain intact: ' + res.original_valid + '.')
          : 'No audit entries yet — approve a work order first.';
        el.tamperResultBanner.classList.remove('hidden');
        if (state.currentRun) renderAuditChainVisual(state.currentRun.audit_log || [], state.tamperedSeq);
      } catch (err) {
        toast(err.message, 'crit');
      }
    });

    // Inspector Sheet close + ESC
    el.btnCloseInspector.addEventListener('click', () => closeInspector(0));
    el.inspectorBackdrop.addEventListener('click', () => closeInspector(0));

    window.addEventListener('keydown', (e) => {
      if (e.key === 'Escape') {
        if (state.inspectorOpen) closeInspector(0);
        if (!el.rulesModalBackdrop.classList.contains('hidden')) closeRulesModal();
        if (el.exportMenu.open) el.exportMenu.open = false;
      }
    });

    window.addEventListener('resize', () => {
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
      if (state.conduitRaf) cancelAnimationFrame(state.conduitRaf);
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
    setupScrubberDrag();
    renderLiveFeed();

    const hash = readHashParams();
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
    switchTab(hash.tab && el.panels[hash.tab] ? hash.tab : 'overview', true);
    startConduitLoop();
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', init);
  } else {
    init();
  }
})();
