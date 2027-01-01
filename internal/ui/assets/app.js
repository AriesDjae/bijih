(() => {
  'use strict';

  /* ==================== CONSTANTS & DOMAIN HELPERS ==================== */

  const PERSONAS = {
    k3_supervisor: { actor: 'rina-pratama', name: 'Rina Pratama', roleLabel: 'K3 Supervisor' },
    maintenance_planner: { actor: 'budi-santoso', name: 'Budi Santoso', roleLabel: 'Maintenance Planner' },
    shift_lead: { actor: 'dian-kusuma', name: 'Dian Kusuma', roleLabel: 'Shift Lead' },
    plant_engineer: { actor: 'hendra-wijaya', name: 'Hendra Wijaya', roleLabel: 'Plant Engineer' }
  };

  const STAGES = [
    { zone: 'open_pit', label: 'Open Pit', desc: 'Excavate & haul copper-gold ore' },
    { zone: 'crushing', label: 'Crushing', desc: 'Primary crush rock to mill size' },
    { zone: 'concentrator', label: 'Concentrator', desc: 'Grind & separate Cu-Au concentrate' },
    { zone: 'smelter', label: 'Double-Flash Smelter', desc: 'Refine to 99.99% Cu cathode & Dore Au' }
  ];

  const METRIC_DEFS = [
    { key: 'coolant_temp_c', label: 'Coolant Temp', unit: 'C', limit: 108, limitDir: 'high', colorKey: 'crit' },
    { key: 'vibration_mms', label: 'Vibration + EWMA', unit: 'mm/s', limit: 7.5, limitDir: 'high', ewmaKey: 'vibration_ewma', colorKey: 'copper' },
    { key: 'tire_tkph', label: 'Tire TKPH', unit: 'TKPH', limit: 1150, limitDir: 'high', colorKey: 'warn' },
    { key: 'oil_pressure_kpa', label: 'Oil Pressure', unit: 'kPa', limit: 180, limitDir: 'low', colorKey: 'info' },
    { key: 'fatigue_score', label: 'Operator Fatigue', unit: 'pts', limit: 85, limitDir: 'high', colorKey: 'crit' },
    { key: 'so2_ppm', label: 'Off-Gas SO2', unit: 'ppm', limit: 250, limitDir: 'high', colorKey: 'crit' },
    { key: 'matte_temp_c', label: 'Matte Temp', unit: 'C', limit: 1310, limitLow: 1180, limitDir: 'band', colorKey: 'copper' },
    { key: 'specific_energy_kwh_per_t', label: 'SAG Specific Energy', unit: 'kWh/t', limit: 15.0, limitDir: 'high', colorKey: 'warn' },
    { key: 'speed_kmh', label: 'Haul Speed', unit: 'km/h', limit: 35, limitDir: 'high', colorKey: 'info' },
    { key: 'payload_tonnes', label: 'Payload', unit: 't', limit: null, limitDir: 'none', colorKey: 'ok' }
  ];

  const SCENARIO_LABELS = {
    nominal: 'Nominal Shift',
    fault_shift: 'Fault Shift',
    outage_storm: 'Outage Storm',
    smelter_upset: 'Smelter Upset',
    upload_csv: 'Uploaded CSV',
    upload_ndjson: 'Uploaded NDJSON',
    what_if: 'What-If Balance',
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
    syncRunsTimer: 0,
    softRefreshTimer: 0,
    liveStateTimer: 0,
    burstSeed: 42,
    rules: [],
    rulesModalOpener: null,
    personaKey: 'k3_supervisor',
    decisionView: 'action',
    zoneFilter: 'all',
    searchQuery: '',
    busyWOs: new Set(),
    woNotes: new Map(),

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

    tabButtons: Array.from(document.querySelectorAll('.seg-btn[role="tab"]')),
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
    verdictHero: document.getElementById('verdict-hero'),
    verdictPill: document.getElementById('verdict-pill'),
    verdictMeta: document.getElementById('verdict-meta'),
    verdictImpact: document.getElementById('verdict-impact'),
    verdictScore: document.getElementById('verdict-score'),
    verdictHeadline: document.getElementById('verdict-headline'),
    verdictSummary: document.getElementById('verdict-summary'),
    verdictValuation: document.getElementById('verdict-valuation'),
    verdictActions: document.getElementById('verdict-actions'),
    ctaReviewActions: document.getElementById('cta-review-actions'),
    ctaWatchLive: document.getElementById('cta-watch-live'),
    ctaHandover: document.getElementById('cta-handover'),
    kpiAssetsVal: document.getElementById('kpi-assets-val'),
    kpiAssetsSub: document.getElementById('kpi-assets-sub'),
    kpiRecoveryVal: document.getElementById('kpi-recovery-val'),
    kpiRecoverySub: document.getElementById('kpi-recovery-sub'),
    kpiClosureVal: document.getElementById('kpi-closure-val'),
    kpiClosureSub: document.getElementById('kpi-closure-sub'),
    kpiWalVal: document.getElementById('kpi-wal-val'),
    kpiWalSub: document.getElementById('kpi-wal-sub'),
    btnToggleGlossary: document.getElementById('btn-toggle-glossary'),
    glossaryStrip: document.getElementById('glossary-strip'),
    flowConduitCanvas: document.getElementById('flow-conduit-canvas'),
    stageGrid: document.getElementById('stage-grid'),
    decisionSection: document.getElementById('decision-section'),
    activePersonaLabel: document.getElementById('active-persona-label'),
    subSegButtons: Array.from(document.querySelectorAll('.sub-seg-btn')),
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
    chaosLteBadge: document.getElementById('chaos-lte-badge'),
    btnChaosLte: document.getElementById('btn-chaos-lte'),
    btnChaosFlush: document.getElementById('btn-chaos-flush'),
    btnChaosBurst: document.getElementById('btn-chaos-burst'),
    chaosWalBadge: document.getElementById('chaos-wal-badge'),
    chaosWalResult: document.getElementById('chaos-wal-result'),
    btnChaosTorn: document.getElementById('btn-chaos-torn'),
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
    balCuRec: document.getElementById('bal-cu-rec'),
    balAuRec: document.getElementById('bal-au-rec'),
    balCuClose: document.getElementById('bal-cu-close'),
    balSolids: document.getElementById('bal-solids'),
    balSmelterRec: document.getElementById('bal-smelter-rec'),
    balFuelDrift: document.getElementById('bal-fuel-drift'),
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
    diffScoreDelta: document.getElementById('diff-score-delta'),
    diffScoreSub: document.getElementById('diff-score-sub'),
    diffCritDelta: document.getElementById('diff-crit-delta'),
    diffRecDelta: document.getElementById('diff-rec-delta'),
    diffCloseDelta: document.getElementById('diff-close-delta'),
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
    }, 4200);
  }

  function readCssVar(name, fallback) {
    const val = getComputedStyle(document.documentElement).getPropertyValue(name).trim();
    return val || fallback;
  }

  function fmtPct(bps) {
    return (Number(bps || 0) / 100).toFixed(2) + '%';
  }

  function fmtBytes(n) {
    const v = Number(n || 0);
    if (v >= 1048576) return (v / 1048576).toFixed(2) + ' MB';
    if (v >= 1024) return (v / 1024).toFixed(1) + ' KB';
    return v + ' B';
  }

  function fmtUSD(n) {
    const v = Math.round(Number(n || 0));
    return '$' + v.toLocaleString('en-US');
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

  function woStatusTone(st) {
    if (st === 'DISPATCHED' || st === 'CLOSED') return 'ok';
    if (st === 'FAILED_DLQ') return 'crit';
    if (st === 'DELIVERING' || st === 'APPROVED') return 'info';
    if (st === 'REJECTED') return 'muted';
    return 'warn';
  }

  function woStatusHuman(wo) {
    switch (wo.status) {
      case 'DRAFT': return 'Draft · Needs Approval';
      case 'APPROVED': return 'Approved · Ready for SAP';
      case 'DELIVERING': return 'Delivering to SAP...';
      case 'DISPATCHED': return 'In SAP PM' + (wo.external_erp_order_id ? ' (' + wo.external_erp_order_id + ')' : '');
      case 'CLOSED': return 'Closed';
      case 'REJECTED': return 'Rejected';
      case 'FAILED_DLQ': return 'SAP Failed (DLQ)';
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

  /* ==================== THEME & HASH ROUTING ==================== */

  function initTheme() {
    let saved = 'dark';
    try {
      saved = localStorage.getItem('bijih-theme') || 'dark';
    } catch (_e) {
      saved = 'dark';
    }
    applyTheme(saved === 'light' ? 'light' : 'dark');
  }

  function applyTheme(mode) {
    if (mode === 'light') {
      document.documentElement.dataset.theme = 'light';
      el.themeIconLabel.textContent = 'Dark';
    } else {
      delete document.documentElement.dataset.theme;
      el.themeIconLabel.textContent = 'Light';
    }
    try {
      localStorage.setItem('bijih-theme', mode);
    } catch (_e) {
      // ignore storage quota or privacy restrictions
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
    state.tamperedSeq = 0;
    el.tamperResultBanner.classList.add('hidden');
    el.runSelect.value = run.run_id;
    updateDeleteButtonVisibility();
    updateExportLinks(run.run_id);
    syncWhatIfFromRun(run);
    prepareReplayTicksFromRun(run);
    renderOverview(run);
    renderBalanceFromWhatIf(
      run.reconciliation || undefined,
      run.reconciliation && run.verdict ? run.verdict.estimated_impact_usd : undefined,
      run.reconciliation
        ? 'Showing exact shift mass balance from Go math/big engine. Drag sliders to explore What-If scenarios.'
        : 'No shift assay attached — exploring interactive What-If sandbox.'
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

  /* ==================== WORKSPACE 1: OVERVIEW ==================== */

  function renderOverview(run, opts) {
    const o = opts || {};
    const verdict = run.verdict || {
      level: run.health_score >= 85 ? 'SAFE' : (run.health_score >= 60 ? 'ATTENTION' : 'CRITICAL'),
      headline: run.health_score >= 85 ? 'All monitored units are operating safely.' : 'Operational anomalies require supervisor review.',
      summary: 'Review equipment cards and maintenance tickets below for next steps.',
      key_actions: []
    };

    const level = verdict.level || 'SAFE';
    el.verdictHero.dataset.level = level;
    el.verdictPill.textContent = level === 'CRITICAL'
      ? 'CRITICAL ACTION REQUIRED'
      : (level === 'ATTENTION' ? 'NEEDS ATTENTION' : 'OPERATIONS NORMAL');
    el.verdictPill.dataset.tone = level === 'CRITICAL' ? 'crit' : (level === 'ATTENTION' ? 'warn' : 'ok');
    el.verdictMeta.textContent = scenarioLabel(run.scenario) + ' · ' + run.shift_id + ' · ' + fmtShortDate(run.created_at);
    el.verdictScore.textContent = String(run.health_score);
    el.verdictHeadline.textContent = verdict.headline || 'Shift summary loaded';
    el.verdictSummary.textContent = verdict.summary || '';

    if (verdict.estimated_impact_usd && verdict.estimated_impact_usd > 0) {
      el.verdictImpact.textContent = '~' + fmtUSD(verdict.estimated_impact_usd) + ' / shift at risk';
      el.verdictImpact.classList.remove('hidden');
    } else {
      el.verdictImpact.classList.add('hidden');
    }
    if (verdict.valuation_note) {
      el.verdictValuation.textContent = verdict.valuation_note;
      el.verdictValuation.classList.remove('hidden');
    } else {
      el.verdictValuation.classList.add('hidden');
    }

    clearEl(el.verdictActions);
    const keyActions = Array.isArray(verdict.key_actions) ? verdict.key_actions : [];
    for (const act of keyActions) {
      el.verdictActions.appendChild(h('li', { text: act }));
    }

    // 4-Card KPI Strip
    const assets = Array.isArray(run.assets) ? run.assets : [];
    if (el.btnViewMatrix) {
      el.btnViewMatrix.textContent = 'All ' + assets.length + ' Units';
    }
    const healthyCount = assets.filter((a) => a.status === 'HEALTHY').length;
    const critAssetCount = assets.filter((a) => a.status === 'CRITICAL').length;
    el.kpiAssetsVal.textContent = healthyCount + ' / ' + assets.length + ' ready';
    el.kpiAssetsVal.dataset.tone = critAssetCount > 0 ? 'crit' : (healthyCount < assets.length ? 'warn' : 'ok');
    el.kpiAssetsSub.textContent = critAssetCount > 0
      ? (critAssetCount + ' critical unit' + (critAssetCount > 1 ? 's' : '') + ' need immediate intervention')
      : (healthyCount === assets.length ? 'Every monitored pit, mill & smelter unit is healthy' : 'Some units have warnings or stale telemetry');

    const rec = run.reconciliation;
    if (rec && rec.feed_cu_mg > 0) {
      const cuStr = fmtPct(rec.cu_recovery_bps) + ' Cu';
      const auStr = rec.feed_au_ug > 0 ? (' · ' + fmtPct(rec.au_recovery_bps) + ' Au') : '';
      el.kpiRecoveryVal.textContent = cuStr + auStr;
      el.kpiRecoveryVal.dataset.tone = rec.cu_recovery_bps < 8400 ? 'warn' : 'ok';
      el.kpiRecoverySub.textContent = 'Target ' + fmtPct(rec.target_recovery_bps) + ' Cu · Smelter ' + fmtPct(rec.smelter_recovery_bps);

      el.kpiClosureVal.textContent = fmtPct(rec.closure_error_bps) + (rec.balanced ? ' Balanced' : ' Imbalanced');
      el.kpiClosureVal.dataset.tone = rec.balanced ? 'ok' : 'crit';
      el.kpiClosureSub.textContent = 'Solids gap ' + fmtPct(rec.solids_closure_error_bps) + ' · Exact integer kg x ppm';
    } else {
      el.kpiRecoveryVal.textContent = 'Telemetry Only';
      el.kpiRecoveryVal.dataset.tone = 'muted';
      el.kpiRecoverySub.textContent = 'Open Metal Balance for What-If calculator';
      el.kpiClosureVal.textContent = 'No Assay Input';
      el.kpiClosureVal.dataset.tone = 'muted';
      el.kpiClosureSub.textContent = 'Uploaded telemetry has no shift assay batch';
    }

    const ing = run.ingest || {};
    el.kpiWalVal.textContent = (ing.frames_accepted || 0) + ' / ' + (ing.frames_read || 0) + ' frames';
    el.kpiWalVal.dataset.tone = (ing.corrupt_frames_truncated || 0) > 0 ? 'warn' : 'ok';
    el.kpiWalSub.textContent = (ing.duplicates_dropped || 0) + ' dupes blocked · ' +
      (ing.corrupt_frames_truncated || 0) + ' crash tail fixed · ' + fmtBytes(ing.wal_bytes || 0);

    renderProcessFlow(run);
    if (!o.skipDecisionQueue) {
      renderDecisionQueue(run);
    }
    drawFlowConduit();
  }

  function renderProcessFlow(run) {
    clearEl(el.stageGrid);
    const assets = Array.isArray(run.assets) ? run.assets : [];
    const knownZones = new Set(STAGES.map((s) => s.zone));
    const stagesToRender = STAGES.map((stage) => ({
      zone: stage.zone,
      label: stage.label,
      desc: stage.desc,
      stageAssets: assets.filter((a) => a.asset && a.asset.zone === stage.zone)
    }));
    const otherAssets = assets.filter((a) => a.asset && !knownZones.has(a.asset.zone));
    if (otherAssets.length > 0) {
      stagesToRender.push({
        zone: 'other',
        label: 'Other / Unassigned Units',
        desc: 'Custom uploaded or unzoned equipment',
        stageAssets: otherAssets
      });
    }

    for (const stage of stagesToRender) {
      const stageAssets = stage.stageAssets;
      const hasCrit = stageAssets.some((a) => a.status === 'CRITICAL');
      const hasWarn = stageAssets.some((a) => a.status === 'WARNING' || a.status === 'STALE');
      const tone = hasCrit ? 'crit' : (hasWarn ? 'warn' : 'ok');
      const statusText = hasCrit ? 'CRITICAL' : (hasWarn ? 'WATCH' : (stageAssets.length ? 'NOMINAL' : 'IDLE'));

      const pillsCol = h('div', { className: 'unit-pills-col' });
      if (stageAssets.length === 0) {
        pillsCol.appendChild(h('span', { className: 'stage-desc', text: 'No units reported in this shift.' }));
      } else {
        for (const summary of stageAssets) {
          const metricLine = buildUnitPillMetric(summary);
          const pill = h('button', {
            type: 'button',
            className: 'unit-pill',
            dataset: { status: summary.status || 'HEALTHY', assetId: summary.asset.id },
            onClick: (e) => openInspector(summary.asset.id, e.currentTarget)
          }, [
            h('div', { className: 'unit-pill-top' }, [
              h('span', { className: 'unit-pill-id', text: summary.asset.id }),
              h('span', { className: 'unit-pill-score', text: summary.health_score + '/100' })
            ]),
            h('span', { className: 'unit-pill-metric', text: metricLine })
          ]);
          pillsCol.appendChild(pill);
        }
      }

      const card = h('div', { className: 'stage-card', dataset: { tone } }, [
        h('div', { className: 'stage-head' }, [
          h('span', { className: 'stage-name', text: stage.label }),
          h('span', { className: 'status-pill', dataset: { tone }, text: statusText })
        ]),
        h('p', { className: 'stage-desc', text: stage.desc }),
        pillsCol
      ]);
      el.stageGrid.appendChild(card);
    }
  }

  function buildUnitPillMetric(summary) {
    if (summary.status !== 'HEALTHY') {
      if (summary.worst_alert_summary) return summary.worst_alert_summary;
      if (summary.worst_metric_label) return summary.worst_metric_label;
    }
    if (summary.peak_matte_temp_c !== undefined) {
      return 'Healthy · Matte ' + summary.peak_matte_temp_c.toFixed(0) + ' C';
    }
    if (summary.latest_so2_ppm !== undefined) {
      return 'Healthy · SO2 ' + summary.latest_so2_ppm.toFixed(0) + ' ppm';
    }
    if (summary.latest_coolant_temp_c !== undefined) {
      return 'Healthy · Coolant ' + summary.latest_coolant_temp_c.toFixed(1) + ' C';
    }
    if (summary.latest_vibration_mms !== undefined) {
      return 'Healthy · Vib ' + summary.latest_vibration_mms.toFixed(2) + ' mm/s';
    }
    return 'Healthy · ' + (summary.frames_seen || 0) + ' ticks';
  }

  function renderDecisionQueue(run) {
    const persona = currentPersona();
    el.activePersonaLabel.textContent = 'Acting as ' + persona.name + ' (' + persona.roleLabel + ')';
    el.inspectorPersonaChip.textContent = persona.name + ' · ' + persona.roleLabel;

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
    const cards = [];

    if (state.decisionView === 'tickets') {
      for (const wo of orders) {
        const assetSummary = findAssetSummary(run, wo.asset_id);
        const zone = assetSummary ? assetSummary.asset.zone : '';
        if (zf !== 'all' && zone && zone !== zf) continue;
        const hay = (wo.id + ' ' + wo.asset_id + ' ' + wo.rule_id + ' ' + wo.summary + ' ' + wo.status).toLowerCase();
        if (q && !hay.includes(q)) continue;
        cards.push(buildWorkOrderOnlyCard(run, wo, assetSummary));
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
        cards.push(buildAlertActionCard(run, a, wo));
      }
    }

    if (cards.length === 0) {
      el.actionCardsGrid.appendChild(h('div', {
        className: 'empty-state',
        text: state.decisionView === 'action'
          ? 'No urgent emergencies or open approvals match your current filter. Operations look calm.'
          : 'No items match the current stage or search filter.'
      }));
      return;
    }
    for (const c of cards) {
      el.actionCardsGrid.appendChild(c);
    }
  }

  function findAssetSummary(run, assetId) {
    if (!run || !Array.isArray(run.assets)) return null;
    return run.assets.find((a) => a.asset && a.asset.id === assetId) || null;
  }

  function buildAlertActionCard(run, alert, wo) {
    const tone = severityTone(alert.severity);
    const assetSummary = findAssetSummary(run, alert.asset_id);
    const assetName = assetSummary ? assetSummary.asset.name : alert.asset_id;
    const metricCompare = alert.metric_name
      ? ('Observed ' + Number(alert.observed_value).toFixed(2) + ' ' + (alert.unit || '') +
        ' vs safe limit ' + Number(alert.threshold_value).toFixed(2) + ' ' + (alert.unit || ''))
      : '';

    const card = h('article', { className: 'action-card', dataset: { tone } }, [
      h('div', { className: 'action-card-top' }, [
        h('div', null, [
          h('span', { className: 'status-pill', dataset: { tone }, text: alert.severity + ' · ' + alert.rule_id }),
          h('h3', { className: 'action-card-title', text: alert.rule_title }),
          h('div', { className: 'action-card-where', text: assetName + ' (' + alert.asset_id + ') · ' + zoneLabel(alert.zone) })
        ]),
        assetSummary ? h('button', {
          type: 'button',
          className: 'btn btn-subtle btn-sm',
          text: 'Inspect Curve',
          onClick: (e) => openInspector(alert.asset_id, e.currentTarget)
        }) : null
      ]),
      h('p', { className: 'action-card-msg', text: alert.message }),
      metricCompare ? h('div', { className: 'wo-meta-line', text: metricCompare }) : null,
      alert.recommended_action ? h('p', { className: 'action-card-next', text: 'Next step: ' + alert.recommended_action }) : null,
      wo ? buildWorkOrderControls(run.run_id, wo, false) : null
    ]);
    return card;
  }

  function buildWorkOrderOnlyCard(run, wo, assetSummary) {
    const tone = wo.priority === 1 ? 'crit' : (wo.priority === 2 ? 'warn' : 'info');
    return h('article', { className: 'action-card', dataset: { tone } }, [
      h('div', { className: 'action-card-top' }, [
        h('div', null, [
          h('span', { className: 'status-pill', dataset: { tone }, text: 'P' + wo.priority + ' · ' + wo.notification_type + ' · ' + wo.rule_id }),
          h('h3', { className: 'action-card-title', text: wo.summary }),
          h('div', { className: 'action-card-where', text: wo.asset_id + ' · ' + wo.functional_location + ' · ' + wo.damage_code })
        ]),
        assetSummary ? h('button', {
          type: 'button',
          className: 'btn btn-subtle btn-sm',
          text: 'Inspect Unit',
          onClick: (e) => openInspector(wo.asset_id, e.currentTarget)
        }) : null
      ]),
      wo.recommended_action ? h('p', { className: 'action-card-next', text: wo.recommended_action }) : null,
      buildWorkOrderControls(run.run_id, wo, false)
    ]);
  }

  function buildWorkOrderControls(runId, wo, includeODataPreview) {
    const persona = currentPersona();
    const busy = state.busyWOs.has(wo.id);
    const sameApproverP1 = wo.priority === 1 && wo.approved_by && wo.approved_by.toLowerCase() === persona.actor.toLowerCase();

    const box = h('div', { className: 'wo-inline-box' });
    box.appendChild(h('div', { className: 'wo-status-row' }, [
      h('span', { className: 'status-pill', dataset: { tone: woStatusTone(wo.status) }, text: woStatusHuman(wo) }),
      h('span', { className: 'wo-meta-line', text: wo.id + ' · P' + wo.priority + (wo.delivery_attempts ? (' · ' + wo.delivery_attempts + ' SAP attempt(s)') : '') })
    ]));

    if (wo.approved_by) {
      box.appendChild(h('div', {
        className: 'wo-meta-line',
        text: 'Approved by ' + wo.approved_by + (wo.approver_role ? ' (' + wo.approver_role + ')' : '') +
          (wo.dispatched_by ? ' · Dispatched by ' + wo.dispatched_by : '')
      }));
    }

    if (sameApproverP1 && (wo.status === 'APPROVED' || wo.status === 'DISPATCHED' || wo.status === 'FAILED_DLQ')) {
      box.appendChild(h('div', {
        className: 'wo-sod-hint',
        text: 'P1 Separation of Duties: Approved by ' + wo.approved_by + '. Switch Operator Role in top bar (e.g. Budi · Maint. Planner) to Dispatch or Close.'
      }));
    }

    if (wo.last_delivery_error && wo.status === 'FAILED_DLQ') {
      box.appendChild(h('div', {
        className: 'wo-error-line',
        text: 'Last SAP error: ' + wo.last_delivery_error
      }));
    }

    const canAct = wo.status === 'DRAFT' || wo.status === 'APPROVED' || wo.status === 'DISPATCHED' || wo.status === 'FAILED_DLQ';
    if (canAct) {
      const noteInput = h('input', {
        type: 'text',
        className: 'glass-input wo-note-input',
        placeholder: (wo.status === 'DISPATCHED' || wo.status === 'DRAFT') ? 'Decision note (required to Close or Reject)' : 'Optional SAP dispatch note',
        value: state.woNotes.get(wo.id) || '',
        onInput: (e) => state.woNotes.set(wo.id, e.target.value)
      });

      const controls = h('div', { className: 'wo-controls-row' }, [noteInput]);

      if (wo.status === 'DRAFT') {
        controls.appendChild(h('button', {
          type: 'button',
          className: 'btn btn-ok-soft btn-sm',
          disabled: busy,
          text: busy ? 'Saving...' : 'Approve',
          onClick: () => submitWorkOrderAction(runId, wo, 'approve', false)
        }));
        controls.appendChild(h('button', {
          type: 'button',
          className: 'btn btn-danger-soft btn-sm',
          disabled: busy,
          text: 'Reject',
          onClick: () => submitWorkOrderAction(runId, wo, 'reject', false)
        }));
      } else if (wo.status === 'APPROVED') {
        controls.appendChild(h('button', {
          type: 'button',
          className: 'btn btn-primary btn-sm',
          disabled: busy || sameApproverP1,
          text: busy ? 'Sending...' : 'Dispatch to SAP',
          onClick: () => submitWorkOrderAction(runId, wo, 'dispatch', true)
        }));
      } else if (wo.status === 'FAILED_DLQ') {
        controls.appendChild(h('button', {
          type: 'button',
          className: 'btn btn-primary btn-sm',
          disabled: busy || sameApproverP1,
          text: busy ? 'Replaying...' : 'Replay DLQ to SAP',
          onClick: () => submitWorkOrderAction(runId, wo, 'replay_dlq', true)
        }));
      } else if (wo.status === 'DISPATCHED') {
        controls.appendChild(h('button', {
          type: 'button',
          className: 'btn btn-secondary btn-sm',
          disabled: busy || sameApproverP1,
          text: busy ? 'Closing...' : 'Close Ticket',
          onClick: () => submitWorkOrderAction(runId, wo, 'close', false)
        }));
      }
      box.appendChild(controls);
    }

    if (includeODataPreview) {
      const odataObj = {
        d: {
          NotificationID: wo.id,
          ExternalERPOrderID: wo.external_erp_order_id || '(pending SAP response)',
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
        h('summary', { text: 'Preview SAP PM OData Payload' }),
        h('pre', { className: 'odata-pre', text: JSON.stringify(odataObj, null, 2) })
      ]));
    }

    return box;
  }

  async function submitWorkOrderAction(runId, wo, action, useAsync) {
    if (state.busyWOs.has(wo.id)) return;
    const persona = currentPersona();
    const note = (state.woNotes.get(wo.id) || '').trim();
    if ((action === 'reject' || action === 'close') && !note) {
      toast('Please enter a short decision note before ' + action + 'ing ' + wo.id + '.', 'warn');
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

      if (updated.status === 'DELIVERING') {
        toast('Delivering ' + wo.id + ' to Mock SAP S/4HANA OData...', 'info');
        if (state.currentRun && state.currentRun.run_id === runId && Array.isArray(state.currentRun.work_orders)) {
          const idx = state.currentRun.work_orders.findIndex((item) => item.id === updated.id);
          if (idx >= 0) {
            state.currentRun.work_orders[idx] = updated;
          }
          renderDecisionQueue(state.currentRun);
          updateNavBadges(state.currentRun);
          if (state.inspectorOpen && state.inspectorAssetId) {
            renderInspectorContent(state.inspectorAssetId);
          }
        }
      } else {
        if (updated.status === 'DISPATCHED') {
          toast('Dispatched ' + wo.id + ' -> ' + (updated.external_erp_order_id || 'SAP PM'), 'ok');
        } else if (updated.status === 'FAILED_DLQ') {
          toast(wo.id + ' moved to DLQ after SAP retries exhausted.', 'crit');
        } else {
          toast(wo.id + ' updated to ' + updated.status + '.', 'ok');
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
      return (s.asset.id + ' ' + s.asset.name + ' ' + s.asset.zone + ' ' + (s.worst_alert_summary || '') + ' ' + (s.worst_metric_label || '')).toLowerCase().includes(q);
    });

    for (const s of assets) {
      const latestParts = [];
      if (s.latest_coolant_temp_c !== undefined) latestParts.push('Coolant ' + s.latest_coolant_temp_c.toFixed(1) + ' C');
      if (s.latest_vibration_mms !== undefined) latestParts.push('Vib ' + s.latest_vibration_mms.toFixed(2) + ' mm/s');
      if (s.latest_so2_ppm !== undefined) latestParts.push('SO2 ' + s.latest_so2_ppm.toFixed(0) + ' ppm');
      if (s.latest_tire_tkph !== undefined) latestParts.push('TKPH ' + s.latest_tire_tkph.toFixed(0));

      const tr = h('tr', {
        className: 'clickable-row',
        onClick: (e) => openInspector(s.asset.id, e.currentTarget)
      }, [
        h('td', null, [
          h('strong', { text: s.asset.id }),
          h('div', { className: 'wo-meta-line', text: s.asset.name })
        ]),
        h('td', { text: zoneLabel(s.asset.zone) }),
        h('td', null, [h('span', { className: 'status-pill', dataset: { tone: severityTone(s.status) }, text: s.status })]),
        h('td', { text: s.health_score + '/100' }),
        h('td', { text: s.worst_alert_summary || s.worst_metric_label || 'Nominal' }),
        h('td', { text: latestParts.join(' · ') || (s.frames_seen + ' ticks') }),
        h('td', { text: String(s.alert_count || 0) })
      ]);
      el.unitsMatrixBody.appendChild(tr);
    }
  }

  /* ==================== FLOW CONDUIT CANVAS ==================== */

  function drawFlowConduit() {
    if (state.tab !== 'overview') return;
    const canvas = el.flowConduitCanvas;
    if (!canvas) return;
    const { ctx, width, height } = setupHiDPICanvas(canvas);
    ctx.clearRect(0, 0, width, height);

    const run = state.currentRun;
    const assets = run && Array.isArray(run.assets) ? run.assets : [];
    const tones = STAGES.map((st) => {
      const list = assets.filter((a) => a.asset && a.asset.zone === st.zone);
      if (list.some((a) => a.status === 'CRITICAL')) return 'crit';
      if (list.some((a) => a.status === 'WARNING' || a.status === 'STALE')) return 'warn';
      return 'ok';
    });

    const colorMap = {
      ok: readCssVar('--ok', '#30c47a'),
      warn: readCssVar('--warn', '#f0a43b'),
      crit: readCssVar('--crit', '#ff5b57')
    };
    const copper = readCssVar('--copper', '#e58a47');
    const track = readCssVar('--hairline-strong', 'rgba(255,255,255,0.16)');
    const textCol = readCssVar('--text-muted', '#94a5ba');

    const padX = Math.max(36, width * 0.125);
    const stepX = (width - padX * 2) / 3;
    const cy = height * 0.44;
    const xs = [0, 1, 2, 3].map((i) => padX + i * stepX);

    ctx.lineCap = 'round';
    for (let i = 0; i < 3; i++) {
      ctx.strokeStyle = track;
      ctx.lineWidth = 4;
      ctx.beginPath();
      ctx.moveTo(xs[i] + 10, cy);
      ctx.lineTo(xs[i + 1] - 10, cy);
      ctx.stroke();

      const segTone = tones[i] === 'crit' || tones[i + 1] === 'crit'
        ? 'crit'
        : (tones[i] === 'warn' || tones[i + 1] === 'warn' ? 'warn' : 'ok');
      const segColor = segTone === 'ok' ? copper : colorMap[segTone];

      const particles = prefersReducedMotion() ? 1 : 3;
      for (let p = 0; p < particles; p++) {
        const t = ((state.conduitPhase + p / particles + i * 0.17) % 1);
        const px = xs[i] + 14 + (xs[i + 1] - xs[i] - 28) * t;
        ctx.fillStyle = segColor;
        ctx.beginPath();
        ctx.arc(px, cy, 3.4, 0, Math.PI * 2);
        ctx.fill();
      }
    }

    ctx.font = '600 11px system-ui, -apple-system, sans-serif';
    ctx.textAlign = 'center';
    for (let i = 0; i < 4; i++) {
      const col = colorMap[tones[i]];
      ctx.fillStyle = col;
      ctx.beginPath();
      ctx.arc(xs[i], cy, 6.5, 0, Math.PI * 2);
      ctx.fill();

      ctx.fillStyle = textCol;
      ctx.fillText(STAGES[i].label, xs[i], height - 6);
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
        state.conduitPhase = (state.conduitPhase + (ts - last) * 0.00028) % 1;
      }
      last = ts;
      if (state.tab === 'overview') {
        drawFlowConduit();
      }
      state.conduitRaf = requestAnimationFrame(frame);
    }
    state.conduitRaf = requestAnimationFrame(frame);
  }

  /* ==================== SLIDE-OVER INSPECTOR SHEET (SPRING + DRAG) ==================== */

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
        // ignore if already released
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
    el.inspectorStatus.textContent = status;
    el.inspectorStatus.dataset.tone = severityTone(status);
    el.inspectorMeta.textContent = [
      asset.id,
      zoneLabel(asset.zone),
      asset.model,
      asset.functional_location
    ].filter(Boolean).join(' · ');
    el.inspectorScorePill.textContent = (summary ? summary.health_score : 100) + '/100';

    if (summary && status !== 'HEALTHY' && (summary.worst_alert_summary || summary.worst_metric_label)) {
      el.inspectorPeakBanner.textContent = 'Peak Anomaly: ' + (summary.worst_alert_summary || summary.worst_metric_label);
      el.inspectorPeakBanner.dataset.tone = status === 'CRITICAL' ? 'crit' : 'warn';
      el.inspectorPeakBanner.classList.remove('hidden');
    } else {
      el.inspectorPeakBanner.classList.add('hidden');
    }

    // Available metrics for this asset
    const points = (run.telemetry_series && run.telemetry_series[assetId]) || [];
    const available = METRIC_DEFS.filter((m) => points.some((p) => p[m.key] !== undefined && p[m.key] !== null));
    if (!available.some((m) => m.key === state.inspectorMetricKey)) {
      state.inspectorMetricKey = pickDefaultInspectorMetric(summary, available);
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

    // Active alerts
    clearEl(el.inspectorAlertsList);
    const alerts = (run.alerts || []).filter((a) => a.asset_id === assetId);
    if (alerts.length === 0) {
      el.inspectorAlertsList.appendChild(h('div', { className: 'empty-state', text: 'No active alerts on this unit.' }));
    } else {
      for (const a of alerts) {
        const chips = h('div', { className: 'evidence-chips' });
        if (a.evidence) {
          for (const [k, v] of Object.entries(a.evidence)) {
            chips.appendChild(h('span', { className: 'evidence-chip', text: k + ': ' + v }));
          }
        }
        el.inspectorAlertsList.appendChild(h('div', { className: 'action-card', dataset: { tone: severityTone(a.severity) } }, [
          h('div', { className: 'action-card-top' }, [
            h('span', { className: 'status-pill', dataset: { tone: severityTone(a.severity) }, text: a.severity + ' · ' + a.rule_id }),
            h('span', { className: 'wo-meta-line', text: fmtTimeUTC(a.timestamp) + ' UTC' })
          ]),
          h('strong', { text: a.rule_title }),
          h('p', { className: 'action-card-msg', text: a.message }),
          a.recommended_action ? h('p', { className: 'action-card-next', text: a.recommended_action }) : null,
          chips.childNodes.length ? chips : null
        ]));
      }
    }

    // Linked Work Orders
    clearEl(el.inspectorWoList);
    const orders = (run.work_orders || []).filter((w) => w.asset_id === assetId);
    if (orders.length === 0) {
      el.inspectorWoList.appendChild(h('div', { className: 'empty-state', text: 'No SAP PM work orders for this unit.' }));
    } else {
      for (const wo of orders) {
        el.inspectorWoList.appendChild(h('div', { className: 'action-card' }, [
          h('strong', { text: wo.summary }),
          buildWorkOrderControls(run.run_id, wo, true)
        ]));
      }
    }
  }

  function pickDefaultInspectorMetric(summary, available) {
    if (!available.length) return '';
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
    if (worst.includes('fatigue') && available.some((m) => m.key === 'fatigue_score')) return 'fatigue_score';
    return available[0].key;
  }

  function drawInspectorChart() {
    if (!state.inspectorOpen || !state.currentRun) return;
    const canvas = el.inspectorChartCanvas;
    const { ctx, width, height } = setupHiDPICanvas(canvas);
    ctx.clearRect(0, 0, width, height);

    const points = (state.currentRun.telemetry_series && state.currentRun.telemetry_series[state.inspectorAssetId]) || [];
    const def = METRIC_DEFS.find((m) => m.key === state.inspectorMetricKey);
    const muted = readCssVar('--text-muted', '#94a5ba');

    if (!def || points.length === 0) {
      ctx.fillStyle = muted;
      ctx.font = '500 13px system-ui, sans-serif';
      ctx.textAlign = 'center';
      ctx.fillText('No per-tick time series recorded for this unit.', width / 2, height / 2);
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

    let minV = Math.min(...vals.map((p) => p.v));
    let maxV = Math.max(...vals.map((p) => p.v));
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

    const padL = 46;
    const padR = 16;
    const padT = 18;
    const padB = 26;
    const plotW = width - padL - padR;
    const plotH = height - padT - padB;
    const maxIdx = Math.max(1, points.length - 1);

    const xOf = (idx) => padL + (idx / maxIdx) * plotW;
    const yOf = (v) => padT + (1 - (v - minV) / (maxV - minV)) * plotH;

    // Subtle horizontal grid
    ctx.strokeStyle = readCssVar('--hairline', 'rgba(255,255,255,0.09)');
    ctx.lineWidth = 1;
    ctx.font = '500 11px ui-monospace, monospace';
    ctx.fillStyle = muted;
    ctx.textAlign = 'right';
    for (let g = 0; g <= 3; g++) {
      const gv = minV + ((maxV - minV) * g) / 3;
      const gy = yOf(gv);
      ctx.beginPath();
      ctx.moveTo(padL, gy);
      ctx.lineTo(width - padR, gy);
      ctx.stroke();
      ctx.fillText(gv.toFixed(gv >= 100 ? 0 : 1), padL - 6, gy + 4);
    }

    // Danger threshold dashed line(s)
    const critCol = readCssVar('--crit', '#ff5b57');
    const drawLimitLine = (lim, lbl) => {
      const ly = yOf(lim);
      ctx.save();
      ctx.strokeStyle = critCol;
      ctx.lineWidth = 1.3;
      ctx.setLineDash([5, 4]);
      ctx.beginPath();
      ctx.moveTo(padL, ly);
      ctx.lineTo(width - padR, ly);
      ctx.stroke();
      ctx.restore();
      ctx.fillStyle = critCol;
      ctx.textAlign = 'left';
      ctx.fillText(lbl, padL + 6, Math.max(padT + 10, ly - 5));
    };
    if (def.limit !== null && def.limit !== undefined) {
      drawLimitLine(def.limit, 'Limit ' + def.limit + ' ' + def.unit);
    }
    if (def.limitLow !== undefined) {
      drawLimitLine(def.limitLow, 'Min ' + def.limitLow + ' ' + def.unit);
    }

    // EWMA overlay
    if (ewmaVals.length > 1) {
      ctx.save();
      ctx.strokeStyle = readCssVar('--info', '#5aa9ff');
      ctx.lineWidth = 1.8;
      ctx.setLineDash([4, 3]);
      ctx.beginPath();
      ewmaVals.forEach((p, idx) => {
        const px = xOf(p.i);
        const py = yOf(p.v);
        if (idx === 0) ctx.moveTo(px, py);
        else ctx.lineTo(px, py);
      });
      ctx.stroke();
      ctx.restore();
    }

    // Main series curve
    const lineCol = readCssVar('--' + def.colorKey, '#e58a47');
    ctx.strokeStyle = lineCol;
    ctx.lineWidth = 2.4;
    ctx.lineJoin = 'round';
    ctx.beginPath();
    vals.forEach((p, idx) => {
      const px = xOf(p.i);
      const py = yOf(p.v);
      if (idx === 0) ctx.moveTo(px, py);
      else ctx.lineTo(px, py);
    });
    ctx.stroke();

    // Highlight extreme peak/min/band-deviation point
    let extreme = vals[0];
    if (def.limitDir === 'band' && def.limit !== null && def.limit !== undefined && def.limitLow !== undefined) {
      const mid = (def.limit + def.limitLow) / 2;
      let maxDev = Math.abs(extreme.v - mid);
      for (const p of vals) {
        const dev = Math.abs(p.v - mid);
        if (dev > maxDev || (dev === maxDev && p.v > extreme.v)) {
          extreme = p;
          maxDev = dev;
        }
      }
    } else if (def.limitDir === 'low') {
      for (const p of vals) {
        if (p.v < extreme.v) extreme = p;
      }
    } else {
      for (const p of vals) {
        if (p.v > extreme.v) extreme = p;
      }
    }
    const exX = xOf(extreme.i);
    const exY = yOf(extreme.v);
    ctx.fillStyle = lineCol;
    ctx.beginPath();
    ctx.arc(exX, exY, 4.5, 0, Math.PI * 2);
    ctx.fill();

    // Hover crosshair
    if (state.inspectorHoverIdx >= 0 && state.inspectorHoverIdx < vals.length) {
      const hp = vals[state.inspectorHoverIdx];
      const hx = xOf(hp.i);
      const hy = yOf(hp.v);
      ctx.save();
      ctx.strokeStyle = readCssVar('--text-primary', '#ffffff');
      ctx.globalAlpha = 0.45;
      ctx.lineWidth = 1;
      ctx.beginPath();
      ctx.moveTo(hx, padT);
      ctx.lineTo(hx, height - padB);
      ctx.stroke();
      ctx.restore();

      ctx.fillStyle = readCssVar('--text-primary', '#ffffff');
      ctx.beginPath();
      ctx.arc(hx, hy, 5, 0, Math.PI * 2);
      ctx.fill();

      el.inspectorHoverReadout.textContent = 'Tick #' + (hp.i + 1) + ' (' + fmtTimeUTC(hp.ts) + ' UTC): ' +
        hp.v.toFixed(2) + ' ' + def.unit;
    } else {
      const extremeLabel = def.limitDir === 'band' ? 'Extreme: ' : (def.limitDir === 'low' ? 'Min: ' : 'Peak: ');
      el.inspectorHoverReadout.textContent = extremeLabel +
        extreme.v.toFixed(2) + ' ' + def.unit + ' at tick #' + (extreme.i + 1) + ' · hover to scrub';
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
        if (v !== undefined && v !== null) {
          vals.push({ i, v: Number(v) });
        }
      }
      if (!vals.length) return;
      const rect = el.inspectorChartCanvas.getBoundingClientRect();
      const frac = Math.max(0, Math.min(1, (e.clientX - rect.left - 46) / Math.max(1, rect.width - 62)));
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

  /* ==================== WORKSPACE 2: LIVE LAB, SSE, CHAOS & UPLOAD ==================== */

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
      // live gateway may be unavailable in test-only builds
    }
  }

  function applyLiveState(st) {
    if (!st) return;
    state.liveState = st;
    const running = Boolean(st.live_sim_running);

    el.liveNavDot.classList.toggle('is-live', running);
    el.liveStatusPill.textContent = running
      ? ('STREAMING · ' + scenarioLabel(st.live_sim_scenario).toUpperCase())
      : 'STANDBY';
    el.liveStatusPill.dataset.tone = running ? 'ok' : 'muted';
    el.btnLiveToggle.textContent = running ? 'Stop Live Mine' : 'Start Live Mine';
    el.btnLiveToggle.className = running ? 'btn btn-danger-soft' : 'btn btn-primary';

    el.liveStatTick.textContent = String(st.live_sim_tick || 0);
    el.liveStatWal.textContent = fmtBytes(st.wal_bytes || 0);
    el.liveStatBuffered.textContent = String(st.edge_buffered || 0);
    el.liveStatAccepted.textContent = String(st.hq_accepted || 0);
    el.liveStatDups.textContent = String(st.duplicates_dropped || 0);
    el.liveStatSap.textContent = (st.corrupt_truncated || 0) + ' / ' + (st.sap_delivered || 0) + ' ok · ' + (st.sap_dlq || 0) + ' dlq';

    el.btnOpenLiveRun.classList.toggle('hidden', !st.active_run_id);

    // Chaos badges
    el.chaosLteBadge.textContent = st.lte_cut ? 'OFFLINE (BUFFERING)' : 'ONLINE';
    el.chaosLteBadge.dataset.tone = st.lte_cut ? 'crit' : 'ok';
    el.btnChaosLte.textContent = st.lte_cut ? 'Restore LTE Link' : 'Cut LTE Link';

    el.chaosSapBadge.textContent = st.sap_outage ? '503 OUTAGE' : 'SAP ONLINE';
    el.chaosSapBadge.dataset.tone = st.sap_outage ? 'crit' : 'ok';
    el.btnChaosSap.textContent = st.sap_outage ? 'Restore SAP Server' : 'Simulate SAP 503';

    if (Array.isArray(st.recent_events) && state.liveFeed.length === 0 && st.recent_events.length > 0) {
      state.liveFeed = st.recent_events.slice().reverse().slice(0, 40);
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
      el.liveEventFeed.appendChild(h('div', { className: 'empty-state', text: 'Start Live Mine or toggle a Chaos switch to watch real WAL, rule, and SAP events stream here.' }));
      return;
    }
    for (const ev of state.liveFeed) {
      const tone = (ev.type === 'alert' || ev.type === 'sap_dlq')
        ? 'crit'
        : (ev.type === 'wal_buffered' || ev.type === 'sap_retry' || ev.type === 'torn_wal_recovered'
          ? 'warn'
          : (ev.type === 'sap_delivered' || ev.type === 'wal_flushed' ? 'ok' : 'info'));
      el.liveEventFeed.appendChild(h('div', { className: 'feed-entry', dataset: { tone } }, [
        h('div', { className: 'feed-entry-top' }, [
          h('span', { text: ev.headline }),
          h('span', { className: 'feed-entry-time', text: fmtTimeUTC(ev.timestamp) })
        ]),
        ev.detail ? h('span', { className: 'feed-entry-detail', text: ev.detail }) : null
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

  function drawLiveOscilloscope() {
    const canvas = el.liveOscCanvas;
    if (!canvas) return;
    const { ctx, width, height } = setupHiDPICanvas(canvas);
    ctx.clearRect(0, 0, width, height);

    const muted = readCssVar('--text-muted', '#94a5ba');
    const padL = 42;
    const padR = 14;
    const padT = 26;
    const padB = 22;
    const plotW = width - padL - padR;
    const plotH = height - padT - padB;

    // Grid & 100% danger line
    const yOfPct = (pct) => padT + (1 - Math.max(0, Math.min(130, pct)) / 130) * plotH;
    ctx.strokeStyle = readCssVar('--hairline', 'rgba(255,255,255,0.09)');
    ctx.lineWidth = 1;
    ctx.font = '500 10px ui-monospace, monospace';
    ctx.fillStyle = muted;
    ctx.textAlign = 'right';
    for (const mark of [0, 50, 100]) {
      const y = yOfPct(mark);
      ctx.beginPath();
      ctx.moveTo(padL, y);
      ctx.lineTo(width - padR, y);
      ctx.stroke();
      ctx.fillText(mark + '%', padL - 6, y + 3);
    }

    const critCol = readCssVar('--crit', '#ff5b57');
    ctx.save();
    ctx.strokeStyle = critCol;
    ctx.setLineDash([5, 4]);
    ctx.beginPath();
    ctx.moveTo(padL, yOfPct(100));
    ctx.lineTo(width - padR, yOfPct(100));
    ctx.stroke();
    ctx.restore();

    const channels = [
      { key: 'coolant', label: 'Coolant', max: 108, unit: 'C', color: critCol },
      { key: 'so2', label: 'SO2', max: 250, unit: 'ppm', color: readCssVar('--warn', '#f0a43b') },
      { key: 'vib', label: 'Vib', max: 7.5, unit: 'mm/s', color: readCssVar('--info', '#5aa9ff') },
      { key: 'matte', label: 'Matte', max: 1310, unit: 'C', color: readCssVar('--copper', '#e58a47') }
    ];

    if (state.liveSeries.length === 0) {
      ctx.fillStyle = muted;
      ctx.font = '500 13px system-ui, sans-serif';
      ctx.textAlign = 'center';
      ctx.fillText('Click "Start Live Mine" to stream real-time sensor telemetry.', width / 2, height / 2);
      return;
    }

    const last = state.liveSeries[state.liveSeries.length - 1];
    ctx.textAlign = 'left';
    ctx.font = '600 11px system-ui, sans-serif';
    let lx = padL;
    for (const ch of channels) {
      const txt = ch.label + ': ' + last[ch.key].toFixed(ch.key === 'vib' ? 1 : 0) + ' ' + ch.unit;
      ctx.fillStyle = ch.color;
      ctx.fillText(txt, lx, 15);
      lx += ctx.measureText(txt).width + 14;

      ctx.strokeStyle = ch.color;
      ctx.lineWidth = 2;
      ctx.beginPath();
      state.liveSeries.forEach((pt, idx) => {
        const px = padL + (idx / Math.max(1, state.liveSeries.length - 1)) * plotW;
        const py = yOfPct((pt[ch.key] / ch.max) * 100);
        if (idx === 0) ctx.moveTo(px, py);
        else ctx.lineTo(px, py);
      });
      ctx.stroke();
    }
  }

  /* ==================== SHIFT REPLAY & 1:1 DRAGGABLE SCRUBBER ==================== */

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
      if (!Number.isNaN(aMs) && !Number.isNaN(bMs) && aMs !== bMs) {
        return aMs - bMs;
      }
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
          if (!Number.isNaN(aMs) && !Number.isNaN(tsMs)) {
            return aMs <= tsMs;
          }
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
    el.btnReplayToggle.textContent = 'Stop Replay';

    es.addEventListener('tick', (e) => {
      try {
        const d = JSON.parse(e.data);
        const idx = Math.max(0, (d.tick || 1) - 1);
        state.replayIndex = idx;
        state.scrubberProgress = d.total_ticks > 1 ? idx / (d.total_ticks - 1) : 1;
        renderReplayFrame(idx, d);
      } catch (_err) {
        // ignore parse glitch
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
    el.btnReplayToggle.textContent = 'Replay Shift';
  }

  function renderReplayFrame(idx, sseTick) {
    const total = state.replayTicks.length;
    if (total === 0) {
      el.replayStatusText.textContent = 'No per-tick telemetry series available for this shift.';
      clearEl(el.replayStageStrip);
      drawScrubber();
      return;
    }
    const clamped = Math.max(0, Math.min(total - 1, idx));
    const frame = sseTick || state.replayTicks[clamped];
    const alerts = frame.alerts || [];
    const crit = alerts.filter((a) => a.severity === 'CRITICAL').length;
    el.replayStatusText.textContent = 'Tick ' + (clamped + 1) + ' / ' + total +
      ' · ' + fmtTimeUTC(frame.timestamp) + ' UTC · ' + alerts.length + ' active alert(s)' +
      (crit ? ' (' + crit + ' CRITICAL)' : '');

    clearEl(el.replayStageStrip);
    for (const st of STAGES) {
      const zoneAlerts = alerts.filter((a) => a.zone === st.zone);
      const tone = zoneAlerts.some((a) => a.severity === 'CRITICAL')
        ? 'crit'
        : (zoneAlerts.length > 0 ? 'warn' : 'ok');
      el.replayStageStrip.appendChild(h('span', {
        className: 'replay-pill',
        dataset: { tone },
        text: st.label + ': ' + (zoneAlerts.length ? zoneAlerts.length + ' alert(s)' : 'Nominal')
      }));
    }
    drawScrubber();
  }

  function drawScrubber() {
    if (state.tab !== 'live') return;
    const canvas = el.scrubberCanvas;
    if (!canvas) return;
    const { ctx, width, height } = setupHiDPICanvas(canvas);
    ctx.clearRect(0, 0, width, height);

    const padX = 22;
    const trackW = Math.max(20, width - padX * 2);
    const cy = height * 0.48;
    const trackCol = readCssVar('--hairline-strong', 'rgba(255,255,255,0.2)');
    const copper = readCssVar('--copper', '#e58a47');
    const critCol = readCssVar('--crit', '#ff5b57');
    const muted = readCssVar('--text-muted', '#94a5ba');

    ctx.lineCap = 'round';
    ctx.strokeStyle = trackCol;
    ctx.lineWidth = 6;
    ctx.beginPath();
    ctx.moveTo(padX, cy);
    ctx.lineTo(padX + trackW, cy);
    ctx.stroke();

    const thumbX = padX + state.scrubberProgress * trackW + state.scrubberDragOffset;
    const clampedFillX = Math.max(padX, Math.min(padX + trackW, thumbX));
    ctx.strokeStyle = copper;
    ctx.beginPath();
    ctx.moveTo(padX, cy);
    ctx.lineTo(clampedFillX, cy);
    ctx.stroke();

    // Draw alert tick markers along timeline (clamping alerts after lastTick to 1.0)
    const total = state.replayTicks.length;
    if (total > 1 && state.currentRun && Array.isArray(state.currentRun.alerts)) {
      const tsToIdx = new Map(state.replayTicks.map((t, i) => [t.timestamp, i]));
      const firstMs = parseTimestampMs(state.replayTicks[0].timestamp);
      const lastMs = parseTimestampMs(state.replayTicks[total - 1].timestamp);
      ctx.fillStyle = critCol;
      for (const a of state.currentRun.alerts) {
        let ratio = null;
        if (tsToIdx.has(a.timestamp)) {
          ratio = tsToIdx.get(a.timestamp) / (total - 1);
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
          ctx.fillRect(mx - 1.5, cy - 11, 3, 7);
        }
      }
    }

    // Thumb knob
    ctx.fillStyle = readCssVar('--text-primary', '#ffffff');
    ctx.beginPath();
    ctx.arc(thumbX, cy, 8.5, 0, Math.PI * 2);
    ctx.fill();
    ctx.strokeStyle = copper;
    ctx.lineWidth = 2.5;
    ctx.stroke();

    ctx.font = '600 10px ui-monospace, monospace';
    ctx.fillStyle = muted;
    ctx.textAlign = 'left';
    ctx.fillText('00:00', padX, height - 6);
    ctx.textAlign = 'right';
    ctx.fillText(String(total).padStart(2, '0') + ' ticks', width - padX, height - 6);
  }

  function setupScrubberDrag() {
    const scrubSpring = createSpringDriver((offset) => {
      state.scrubberDragOffset = offset;
      drawScrubber();
    });

    let dragging = false;
    function updateFromPointer(clientX) {
      const rect = el.scrubberCanvas.getBoundingClientRect();
      const padX = 22;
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

    el.uploadStatusMsg.textContent = 'Uploading & evaluating ' + file.name + '...';
    el.uploadStatusMsg.classList.remove('hidden');

    try {
      const text = await file.text();
      const run = await apiFetch('/api/runs/upload?format=' + format + '&filename=' + encodeURIComponent(file.name), {
        method: 'POST',
        headers: { 'Content-Type': ct },
        body: text
      });
      el.uploadStatusMsg.textContent = 'Evaluated ' + file.name + ' (' + run.health_score + '/100, ' + (run.alerts || []).length + ' alerts)';
      toast('Uploaded ' + file.name + ' -> ' + run.run_id, 'ok');
      await refreshRunsList(run.run_id);
      switchTab('overview');
    } catch (err) {
      el.uploadStatusMsg.textContent = 'Upload failed: ' + err.message;
      toast('Upload error: ' + err.message, 'crit');
    } finally {
      el.uploadFileInput.value = '';
    }
  }

  /* ==================== WORKSPACE 3: METAL BALANCE & WHAT-IF ==================== */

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
    el.valPrices.textContent = '$' + Math.round(w.cuPrice).toLocaleString('en-US') + '/t · $' + Math.round(w.auPrice) + '/g';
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
    if (haulVarBps > 350) alerts.push({ rule_id: 'BIJIH013', severity: 'HIGH', message: 'Pit-to-crusher haulage variance ' + fmtPct(haulVarBps) + ' exceeds 3.50% limit.' });
    if (closureBps > 250) alerts.push({ rule_id: 'BIJIH014', severity: 'HIGH', message: 'Copper closure error ' + fmtPct(closureBps) + ' exceeds 2.50% limit.' });
    if (cuRecBps < 8400 || cuRecBps < 8500) alerts.push({ rule_id: 'BIJIH015', severity: 'MEDIUM', message: 'Concentrator copper recovery ' + fmtPct(cuRecBps) + ' dropped below target band.' });
    if (smelterRecBps < 9550 || solidsBps > 200 || auCloseBps > 300) {
      alerts.push({ rule_id: 'BIJIH018', severity: 'HIGH', message: 'Smelter recovery (' + fmtPct(smelterRecBps) + '), solids (' + fmtPct(solidsBps) + '), or Au closure (' + fmtPct(auCloseBps) + ') breached limit.' });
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

  function renderBalanceFromWhatIf(serverReport, serverImpactUSD, verdictMsg) {
    const rep = serverReport || computeLocalPreviewReport();
    state.sankeyLastReport = rep;

    el.balanceVerdictPill.textContent = rep.balanced ? 'BALANCED' : 'IMBALANCED';
    el.balanceVerdictPill.dataset.tone = rep.balanced ? 'ok' : 'crit';

    el.balCuRec.textContent = fmtPct(rep.cu_recovery_bps);
    el.balAuRec.textContent = rep.feed_au_ug > 0 ? fmtPct(rep.au_recovery_bps) : 'N/A';
    el.balCuClose.textContent = fmtPct(rep.closure_error_bps);
    el.balSolids.textContent = fmtPct(rep.solids_closure_error_bps);
    el.balSmelterRec.textContent = fmtPct(rep.smelter_recovery_bps);
    el.balFuelDrift.textContent = (rep.fuel_drift_bps >= 0 ? '+' : '') + fmtPct(rep.fuel_drift_bps);

    const cuLossT = Math.abs(rep.unaccounted_cu_mg || 0) / 1e9;
    const auLossG = Math.abs(rep.unaccounted_au_ug || 0) / 1e6;
    const impact = serverImpactUSD !== undefined
      ? serverImpactUSD
      : (rep.balanced ? 0 : Math.round(cuLossT * state.whatIf.cuPrice + auLossG * state.whatIf.auPrice));
    el.whatifImpactVal.textContent = fmtUSD(impact) + ' / shift';

    if (verdictMsg) {
      el.whatifVerdictText.textContent = verdictMsg;
    } else {
      el.whatifVerdictText.textContent = rep.balanced
        ? 'Live preview: Metal and solids mass balance closes cleanly within tolerance.'
        : 'Live preview: ' + (rep.alerts || []).length + ' balance breach(es) detected — click Verify Exact Integer Balance for Go math/big proof.';
    }

    clearEl(el.balanceAlertsList);
    for (const a of (rep.alerts || [])) {
      el.balanceAlertsList.appendChild(h('div', { className: 'action-card', dataset: { tone: severityTone(a.severity) } }, [
        h('strong', { text: a.rule_id + ' · ' + a.severity }),
        h('p', { className: 'action-card-msg', text: a.message })
      ]));
    }

    drawSankeyDiagram(rep);
  }

  function drawSankeyDiagram(rep) {
    if (state.tab !== 'balance' || !rep) return;
    const canvas = el.sankeyCanvas;
    const { ctx, width, height } = setupHiDPICanvas(canvas);
    ctx.clearRect(0, 0, width, height);

    const padX = 24;
    const colW = Math.min(176, Math.max(118, (width - padX * 2) * 0.21));
    const gap = Math.max(18, (width - padX * 2 - colW * 4) / 3);
    const xs = [0, 1, 2, 3].map((i) => padX + i * (colW + gap));

    const pitWmt = (rep.pit_dispatch_ore_kg || 0) / 1000;
    const beltWmt = (rep.crusher_belt_scale_ore_kg || 0) / 1000;
    const feedDmt = (rep.feed_dry_ore_kg || beltWmt * 1000) / 1000;
    const feedCuT = (rep.feed_cu_mg || 0) / 1e9;
    const concCuT = (rep.concentrate_cu_mg || 0) / 1e9;
    const tailCuT = (rep.tailing_cu_mg || 0) / 1e9;
    const unaccCuT = Math.abs(rep.unaccounted_cu_mg || 0) / 1e9;
    const smelterRecBps = (rep.smelter_recovery_bps !== undefined && rep.smelter_recovery_bps !== null ? rep.smelter_recovery_bps : 0);
    const cathodeCuT = concCuT * (smelterRecBps / 10000);
    const feedAuKg = (rep.feed_au_ug || 0) / 1e9;
    const concAuKg = (rep.concentrate_au_ug || 0) / 1e9;

    const copper = readCssVar('--copper', '#e58a47');
    const gold = readCssVar('--gold', '#e6b84c');
    const okCol = readCssVar('--ok', '#30c47a');
    const critCol = readCssVar('--crit', '#ff5b57');
    const infoCol = readCssVar('--info', '#5aa9ff');
    const cardBg = readCssVar('--surface-elevated', 'rgba(28,36,49,0.9)');
    const borderCol = readCssVar('--hairline-strong', 'rgba(255,255,255,0.18)');
    const textPrim = readCssVar('--text-primary', '#f2f5f9');
    const textMut = readCssVar('--text-muted', '#94a5ba');

    const nodes = [
      {
        id: 'pit', x: xs[0], y: 54, w: colW, h: 86, accent: infoCol,
        title: 'Pit Dispatch (WMT)',
        line1: pitWmt.toLocaleString('en-US', { maximumFractionDigits: 0 }) + ' t wet',
        line2: 'Belt var ' + fmtPct(rep.haulage_variance_bps),
        exact: 'Pit: ' + (rep.pit_dispatch_ore_kg || 0).toLocaleString('en-US') + ' kg WMT | Belt: ' + (rep.crusher_belt_scale_ore_kg || 0).toLocaleString('en-US') + ' kg WMT'
      },
      {
        id: 'feed', x: xs[1], y: 54, w: colW, h: 86, accent: copper,
        title: 'Dry Mill Feed (DMT)',
        line1: feedDmt.toLocaleString('en-US', { maximumFractionDigits: 0 }) + ' t dry',
        line2: feedCuT.toFixed(1) + ' t Cu · ' + feedAuKg.toFixed(1) + ' kg Au',
        exact: 'Exact Feed: ' + (rep.feed_cu_mg || 0).toLocaleString('en-US') + ' mg Cu | ' + (rep.feed_au_ug || 0).toLocaleString('en-US') + ' ug Au'
      },
      {
        id: 'conc', x: xs[2], y: 24, w: colW, h: 74, accent: okCol,
        title: 'Cu-Au Concentrate',
        line1: concCuT.toFixed(1) + ' t Cu (' + fmtPct(rep.cu_recovery_bps) + ')',
        line2: concAuKg.toFixed(1) + ' kg Au (' + fmtPct(rep.au_recovery_bps) + ')',
        exact: 'Exact Conc: ' + (rep.concentrate_cu_mg || 0).toLocaleString('en-US') + ' mg Cu | ' + (rep.concentrate_au_ug || 0).toLocaleString('en-US') + ' ug Au'
      },
      {
        id: 'tail', x: xs[2], y: 114, w: colW, h: 68, accent: textMut,
        title: 'Tailings Stream',
        line1: tailCuT.toFixed(1) + ' t Cu',
        line2: ((rep.tailing_dry_kg || 0) / 1000).toLocaleString('en-US', { maximumFractionDigits: 0 }) + ' t solids',
        exact: 'Exact Tailings: ' + (rep.tailing_cu_mg || 0).toLocaleString('en-US') + ' mg Cu | ' + (rep.tailing_au_ug || 0).toLocaleString('en-US') + ' ug Au'
      },
      {
        id: 'gap', x: xs[2], y: 198, w: colW, h: 68, accent: rep.closure_error_bps > 250 ? critCol : okCol,
        title: 'Unaccounted Gap',
        line1: unaccCuT.toFixed(2) + ' t Cu (' + fmtPct(rep.closure_error_bps) + ')',
        line2: rep.closure_error_bps > 250 ? 'Exceeds 2.50% limit' : 'Within 2.50% limit',
        exact: 'Exact Unaccounted: ' + (rep.unaccounted_cu_mg || 0).toLocaleString('en-US') + ' mg Cu | ' + (rep.unaccounted_au_ug || 0).toLocaleString('en-US') + ' ug Au'
      },
      {
        id: 'smelt', x: xs[3], y: 42, w: colW, h: 98, accent: gold,
        title: 'Smelter Cathode & Dore',
        line1: cathodeCuT.toFixed(1) + ' t Cu Cathode',
        line2: 'Smelter Rec ' + fmtPct(rep.smelter_recovery_bps),
        exact: 'Smelter Cathode Cu Recovery: ' + fmtPct(rep.smelter_recovery_bps) + ' | Solids Gap: ' + fmtPct(rep.solids_closure_error_bps)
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
      ctx.globalAlpha = 0.34;
      ctx.lineWidth = Math.max(4, thickness);
      ctx.beginPath();
      ctx.moveTo(x1, y1);
      ctx.bezierCurveTo(cx, y1, cx, y2, x2, y2);
      ctx.stroke();
      ctx.restore();
    };

    drawRibbon(nodes[0], nodes[1], copper, 28);
    drawRibbon(nodes[1], nodes[2], okCol, Math.max(8, (rep.cu_recovery_bps / 10000) * 28));
    drawRibbon(nodes[1], nodes[3], textMut, 10);
    drawRibbon(nodes[1], nodes[4], rep.closure_error_bps > 250 ? critCol : okCol, Math.max(4, Math.min(18, rep.closure_error_bps / 25)));
    drawRibbon(nodes[2], nodes[5], gold, 22);

    for (const n of nodes) {
      const hovered = state.sankeyHoverNode && state.sankeyHoverNode.id === n.id;
      ctx.fillStyle = cardBg;
      ctx.strokeStyle = hovered ? n.accent : borderCol;
      ctx.lineWidth = hovered ? 2.2 : 1.2;
      roundRectPath(ctx, n.x, n.y, n.w, n.h, 12);
      ctx.fill();
      ctx.stroke();

      ctx.fillStyle = n.accent;
      roundRectPath(ctx, n.x + 1, n.y + 10, 3.5, n.h - 20, 2);
      ctx.fill();

      ctx.fillStyle = textMut;
      ctx.font = '600 11px system-ui, sans-serif';
      ctx.textAlign = 'left';
      ctx.fillText(n.title, n.x + 12, n.y + 22);

      ctx.fillStyle = textPrim;
      ctx.font = '700 13px system-ui, sans-serif';
      ctx.fillText(n.line1, n.x + 12, n.y + 44);

      ctx.fillStyle = textMut;
      ctx.font = '500 11px system-ui, sans-serif';
      ctx.fillText(n.line2, n.x + 12, n.y + 62);
    }
  }

  function roundRectPath(ctx, x, y, w, h, r) {
    ctx.beginPath();
    ctx.moveTo(x + r, y);
    ctx.arcTo(x + w, y, x + w, y + h, r);
    ctx.arcTo(x + w, y + h, x, y + h, r);
    ctx.arcTo(x, y + h, x, y, r);
    ctx.arcTo(x, y, x + w, y, r);
    ctx.closePath();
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
      toast(saveSnapshot ? ('Saved What-If snapshot: ' + res.saved_run_id) : 'Verified exact Go math/big integer reconciliation.', 'ok');
      if (saveSnapshot && res.saved_run_id) {
        await refreshRunsList(res.saved_run_id);
      }
    } catch (err) {
      toast('What-If verification failed: ' + err.message, 'crit');
    } finally {
      btn.disabled = false;
    }
  }

  /* ==================== WORKSPACE 4: COMPARE & AUDIT ==================== */

  async function runDiffComparison() {
    if (!state.diffBaseId || !state.diffCandId) return;
    try {
      const diff = await apiFetch('/api/diff?base=' + encodeURIComponent(state.diffBaseId) + '&cand=' + encodeURIComponent(state.diffCandId));
      el.diffVerdictBanner.dataset.tone = diff.regressed ? 'crit' : 'ok';
      el.diffVerdictBanner.textContent = diff.regressed
        ? ('Regression Detected — ' + (diff.regression_reasons || ['Candidate shift degraded relative to baseline.']).join(' · '))
        : 'No Regression Detected — Candidate shift matched or improved over baseline.';

      el.diffScoreDelta.textContent = (diff.score_delta > 0 ? '+' : '') + diff.score_delta + ' pts';
      el.diffScoreDelta.dataset.tone = diff.score_delta < 0 ? 'crit' : (diff.score_delta > 0 ? 'ok' : '');
      el.diffScoreSub.textContent = diff.baseline_score + '/100 -> ' + diff.candidate_score + '/100';

      el.diffCritDelta.textContent = (diff.critical_delta > 0 ? '+' : '') + diff.critical_delta;
      el.diffCritDelta.dataset.tone = diff.critical_delta > 0 ? 'crit' : (diff.critical_delta < 0 ? 'ok' : '');

      el.diffRecDelta.textContent = (diff.recovery_delta_bps > 0 ? '+' : '') + fmtPct(diff.recovery_delta_bps);
      el.diffRecDelta.dataset.tone = diff.recovery_delta_bps < 0 ? 'warn' : (diff.recovery_delta_bps > 0 ? 'ok' : '');

      el.diffCloseDelta.textContent = (diff.closure_delta_bps > 0 ? '+' : '') + fmtPct(diff.closure_delta_bps);
      el.diffCloseDelta.dataset.tone = diff.closure_delta_bps > 0 ? 'crit' : (diff.closure_delta_bps < 0 ? 'ok' : '');

      renderDiffIssueList(el.diffNewList, diff.new_alerts || [], 'No new alerts introduced in candidate shift.', state.diffCandId);
      renderDiffIssueList(el.diffResolvedList, diff.resolved_alerts || [], 'No baseline alerts resolved in candidate shift.', state.diffBaseId);
    } catch (err) {
      el.diffVerdictBanner.dataset.tone = 'crit';
      el.diffVerdictBanner.textContent = 'Comparison failed: ' + err.message;
    }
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
              toast('No per-unit telemetry curve available for ' + a.asset_id + ' in this shift.', 'info');
            }
          } catch (err) {
            toast('Failed to load shift ' + targetRunId + ': ' + err.message, 'crit');
          }
        }
      }, [
        h('span', null, [
          h('strong', { text: a.rule_id + ' · ' + a.asset_id }),
          ' — ' + a.rule_title
        ]),
        h('span', { className: 'status-pill', dataset: { tone: severityTone(a.severity) }, text: a.severity })
      ]));
    }
  }

  function renderAuditSection(run) {
    const entries = Array.isArray(run.audit_log) ? run.audit_log : [];
    const valid = Boolean(run.audit_chain_valid);
    el.auditChainPill.textContent = valid ? ('CHAIN VALID · ' + entries.length + ' LINKS') : 'CHAIN BROKEN';
    el.auditChainPill.dataset.tone = valid ? 'ok' : 'crit';

    renderAuditChainVisual(entries, state.tamperedSeq);

    clearEl(el.auditTableBody);
    if (entries.length === 0) {
      el.auditTableBody.appendChild(h('tr', null, [
        h('td', { colspan: '7', text: 'No maintenance governance events recorded on this shift.' })
      ]));
      return;
    }
    for (const e of entries) {
      const shortHash = (e.hash || '').slice(0, 14) + '...';
      el.auditTableBody.appendChild(h('tr', null, [
        h('td', { text: '#' + e.seq }),
        h('td', { text: fmtTimeUTC(e.timestamp) }),
        h('td', { text: e.actor }),
        h('td', { text: e.action }),
        h('td', { className: 'mono-code', text: e.target_id }),
        h('td', { text: e.detail }),
        h('td', null, [
          h('button', {
            type: 'button',
            className: 'btn btn-subtle btn-sm mono-code',
            title: 'Copy full SHA-256 hash',
            text: shortHash,
            onClick: () => copyToClipboard(e.hash, 'Copied SHA-256 digest for #' + e.seq)
          })
        ])
      ]));
    }
  }

  function renderAuditChainVisual(entries, brokenFromSeq) {
    clearEl(el.auditChainVisual);
    el.auditChainVisual.appendChild(h('div', { className: 'chain-node', dataset: { tone: 'genesis' } }, [
      h('span', { text: 'GENESIS' }),
      h('span', { className: 'mono-code', text: 'Anchor' })
    ]));
    for (const e of entries) {
      el.auditChainVisual.appendChild(h('span', { className: 'chain-arrow', text: '->' }));
      const broken = brokenFromSeq > 0 && e.seq >= brokenFromSeq;
      el.auditChainVisual.appendChild(h('div', {
        className: 'chain-node',
        dataset: { tone: broken ? 'broken' : 'ok' }
      }, [
        h('span', { text: '#' + e.seq + ' ' + e.action + (broken ? ' [X]' : ' [OK]') }),
        h('span', { className: 'mono-code', text: (e.hash || '').slice(0, 10) })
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
      container.appendChild(h('div', { className: 'empty-state', text: 'No rules match your search.' }));
      return;
    }
    for (const r of list) {
      container.appendChild(h('div', { className: 'rule-card' }, [
        h('div', { className: 'rule-card-head' }, [
          h('strong', { className: 'rule-card-title', text: r.id + ' · ' + r.title }),
          h('span', { className: 'status-pill', dataset: { tone: severityTone(r.severity) }, text: r.severity })
        ]),
        h('p', { className: 'rule-card-desc', text: r.description }),
        h('div', {
          className: 'rule-card-meta',
          text: 'SAP PM: ' + (r.sap_notif_type || 'N/A') + ' / ' + (r.sap_damage_code || 'N/A') +
            (r.generates_work_order ? ' · Auto-drafts ticket' : ' · Alert only')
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
      // fallback below
    }
    toast('Hash: ' + text, 'info');
  }

  /* ==================== REDRAW & EVENTS ==================== */

  function redrawVisibleCanvases() {
    if (state.tab === 'overview') drawFlowConduit();
    if (state.tab === 'live') {
      drawLiveOscilloscope();
      drawScrubber();
    }
    if (state.tab === 'balance' && state.sankeyLastReport) {
      drawSankeyDiagram(state.sankeyLastReport);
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
    // Segmented Workspace Nav + WAI-ARIA Arrow Keys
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
        toast('Deleted shift snapshot ' + target, 'ok');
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
      toast('Switched operator role to ' + p.name + ' (' + p.roleLabel + ')', 'info');
    });

    el.btnTheme.addEventListener('click', () => {
      const isLight = document.documentElement.dataset.theme === 'light';
      applyTheme(isLight ? 'dark' : 'light');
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

    // Overview CTAs & Filters
    el.ctaReviewActions.addEventListener('click', () => {
      el.decisionSection.scrollIntoView({ behavior: prefersReducedMotion() ? 'auto' : 'smooth' });
    });
    el.ctaWatchLive.addEventListener('click', async () => {
      switchTab('live');
      if (!state.liveState || !state.liveState.live_sim_running) {
        el.btnLiveToggle.click();
      }
    });
    el.btnToggleGlossary.addEventListener('click', () => {
      const open = el.glossaryStrip.classList.toggle('hidden') === false;
      el.btnToggleGlossary.setAttribute('aria-expanded', open ? 'true' : 'false');
    });
    el.subSegButtons.forEach((btn, idx) => {
      btn.addEventListener('click', () => {
        state.decisionView = btn.dataset.view;
        el.subSegButtons.forEach((b) => {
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
          const next = el.subSegButtons[(idx + dir + el.subSegButtons.length) % el.subSegButtons.length];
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
        toast(running ? 'Stopped live mine simulation.' : 'Started live mine simulation.', 'ok');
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
        toast('Injected real fault frame: ' + el.liveFaultSelect.value, 'warn');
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
        toast(nextCut ? 'Pit LTE Link CUT — edge frames now buffering in local WAL.' : 'Pit LTE Link RESTORED.', nextCut ? 'warn' : 'ok');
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
        toast('Flushed edge WAL buffer with idempotent deduplication.', 'ok');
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
        toast('Sent 5-tick live burst through WAL gateway.', 'ok');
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
          el.chaosWalBadge.textContent = 'RECOVERED';
          el.chaosWalBadge.dataset.tone = 'ok';
          el.chaosWalResult.textContent = 'Truncated ' + res.torn_wal.corrupt_truncated + ' corrupt tail (' +
            res.torn_wal.bytes_before + ' B -> ' + res.torn_wal.bytes_after + ' B); ' +
            res.torn_wal.frames_recovered + ' frames recovered intact.';
          el.chaosWalResult.classList.remove('hidden');
        }
        toast('Torn WAL tail truncated cleanly with 0 lost frames.', 'ok');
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
        toast(nextOutage ? 'Mock SAP S/4HANA now returning 503 — test Dispatch & DLQ!' : 'Mock SAP S/4HANA restored — ready to Replay DLQ.', nextOutage ? 'warn' : 'ok');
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
        toast('Generated shift ' + run.run_id + ' (' + run.health_score + '/100)', 'ok');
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
          state.currentRun.reconciliation
            ? 'Showing exact shift mass balance from Go math/big engine. Drag sliders to explore What-If scenarios.'
            : 'No shift assay attached — exploring interactive What-If sandbox.'
        );
        toast('Reset sliders to active shift values.', 'info');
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
        el.sankeyHoverReadout.textContent = hit
          ? hit.exact
          : 'Hover over any stream node to inspect exact integer mg Cu / ug Au precision.';
        drawSankeyDiagram(state.sankeyLastReport);
      }
    });
    el.sankeyCanvas.addEventListener('pointerleave', () => {
      state.sankeyHoverNode = null;
      el.sankeyHoverReadout.textContent = 'Hover over any stream node to inspect exact integer mg Cu / ug Au precision.';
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
          ? ('Live disk verification PASSED across all ' + res.entries + ' SHA-256 audit entries.')
          : ('Verification FAILED: ' + res.error);
        el.tamperResultBanner.classList.remove('hidden');
        if (state.currentRun) renderAuditChainVisual(state.currentRun.audit_log || [], 0);
        toast(res.valid ? 'Audit chain verified live from disk.' : 'Audit chain mismatch detected!', res.valid ? 'ok' : 'crit');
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
          ? ('Tamper Proof Caught! Mutating entry #' + res.tampered_seq + ' in memory broke SHA-256 verification (' + res.verification_err + '). Original disk audit chain remains intact and valid: ' + res.original_valid + '.')
          : 'No audit entries exist on this shift yet. Approve a work order first to test tamper detection.';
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

    window.addEventListener('resize', () => redrawVisibleCanvases());
    window.addEventListener('beforeunload', () => {
      if (state.liveSource) state.liveSource.close();
      stopShiftReplay();
      if (state.conduitRaf) cancelAnimationFrame(state.conduitRaf);
      if (state.syncRunsTimer) clearTimeout(state.syncRunsTimer);
      if (state.softRefreshTimer) clearTimeout(state.softRefreshTimer);
      if (state.liveStateTimer) clearTimeout(state.liveStateTimer);
    });
  }

  /* ==================== BOOTSTRAP ==================== */

  async function init() {
    initTheme();
    wireEventListeners();
    setupInspectorDrag();
    setupInspectorChartHover();
    setupScrubberDrag();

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
