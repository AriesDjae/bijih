(function () {
  'use strict';

  const state = {
    runs: [],
    currentRunId: '',
    currentRun: null,
    activeTab: 'assets',
  };

  function el(tag, className, text) {
    const node = document.createElement(tag);
    if (className) {
      node.className = className;
    }
    if (text !== undefined && text !== null) {
      node.textContent = String(text);
    }
    return node;
  }

  function clearNode(node) {
    while (node.firstChild) {
      node.removeChild(node.firstChild);
    }
  }

  function showBanner(kind, message) {
    const banner = document.getElementById('status-banner');
    banner.className = 'status-banner ' + (kind === 'err' ? 'err' : 'ok');
    banner.textContent = message;
  }

  function clearBanner() {
    const banner = document.getElementById('status-banner');
    banner.className = 'status-banner hidden';
    banner.textContent = '';
  }

  function bpsToPct(bps) {
    return (Number(bps || 0) / 100).toFixed(2) + '%';
  }

  function formatSignedBps(bps) {
    const val = Number(bps || 0) / 100;
    return (val >= 0 ? '+' : '') + val.toFixed(2) + '%';
  }

  function formatInt(n) {
    return Number(n || 0).toLocaleString('en-US');
  }

  function shortHash(h) {
    if (!h) {
      return '--';
    }
    return h.length > 14 ? h.slice(0, 14) + '...' : h;
  }

  function severityBadgeClass(sev) {
    switch (sev) {
      case 'CRITICAL':
        return 'badge badge-crit';
      case 'HIGH':
        return 'badge badge-warn';
      case 'MEDIUM':
        return 'badge badge-info';
      case 'LOW':
        return 'badge badge-neutral';
      default:
        return 'badge badge-neutral';
    }
  }

  function assetStatusBadgeClass(status) {
    switch (status) {
      case 'HEALTHY':
        return 'badge badge-ok';
      case 'WARNING':
        return 'badge badge-warn';
      case 'CRITICAL':
        return 'badge badge-crit';
      default:
        return 'badge badge-neutral';
    }
  }

  function workOrderBadgeClass(status) {
    switch (status) {
      case 'APPROVED':
        return 'badge badge-ok';
      case 'DISPATCHED':
        return 'badge badge-warn';
      case 'CLOSED':
        return 'badge badge-info';
      case 'REJECTED':
        return 'badge badge-crit';
      default:
        return 'badge badge-neutral';
    }
  }

  function toneForScore(score) {
    if (score >= 85) {
      return 'tone-ok';
    }
    if (score >= 65) {
      return 'tone-warn';
    }
    return 'tone-crit';
  }

  async function apiJSON(url, options) {
    const res = await fetch(url, options);
    const body = await res.json().catch(function () {
      return {};
    });
    if (!res.ok) {
      throw new Error(body.error || ('HTTP ' + res.status));
    }
    return body;
  }

  function setExportLinks(runId) {
    const encoded = encodeURIComponent(runId || '');
    const map = {
      'export-csv': 'csv',
      'export-json': 'json',
      'export-sarif': 'sarif',
      'export-md': 'markdown',
      'export-txt': 'text',
    };
    Object.keys(map).forEach(function (id) {
      const link = document.getElementById(id);
      if (!runId) {
        link.setAttribute('href', '#');
      } else {
        link.setAttribute('href', '/api/runs/' + encoded + '/export?format=' + map[id]);
      }
    });
  }

  function populateRunSelectors(runs) {
    const selectors = ['run-select', 'diff-base', 'diff-cand'];
    selectors.forEach(function (selId) {
      const select = document.getElementById(selId);
      const prev = select.value;
      clearNode(select);
      if (runs.length === 0) {
        const opt = el('option', '', 'No shift runs stored');
        opt.value = '';
        select.appendChild(opt);
        return;
      }
      runs.forEach(function (r) {
        const label = r.run_id + ' | ' + r.scenario + ' (' + r.health_score + '/100)';
        const opt = el('option', '', label);
        opt.value = r.run_id;
        select.appendChild(opt);
      });
      if (prev && runs.some(function (r) { return r.run_id === prev; })) {
        select.value = prev;
      }
    });

    if (runs.length >= 2) {
      const candSel = document.getElementById('diff-cand');
      const baseSel = document.getElementById('diff-base');
      if (!candSel.value) {
        candSel.value = runs[0].run_id;
      }
      if (!baseSel.value || baseSel.value === candSel.value) {
        baseSel.value = runs[1].run_id;
      }
    }
  }

  function renderKPIs(run) {
    const healthEl = document.getElementById('kpi-health');
    healthEl.textContent = run.health_score + '/100';
    healthEl.className = 'kpi-value ' + toneForScore(run.health_score);
    document.getElementById('kpi-health-sub').textContent =
      'Scenario: ' + run.scenario + ' | Seed ' + run.seed;

    const assets = run.assets || [];
    let healthyCount = 0;
    let degradedCount = 0;
    assets.forEach(function (a) {
      if (a.status === 'HEALTHY') {
        healthyCount++;
      } else {
        degradedCount++;
      }
    });
    document.getElementById('kpi-assets').textContent = String(assets.length);
    document.getElementById('kpi-assets-sub').textContent =
      healthyCount + ' healthy / ' + degradedCount + ' degraded';

    const alerts = run.alerts || [];
    let critCount = 0;
    let highCount = 0;
    alerts.forEach(function (a) {
      if (a.severity === 'CRITICAL') {
        critCount++;
      } else if (a.severity === 'HIGH') {
        highCount++;
      }
    });
    const critEl = document.getElementById('kpi-critical');
    critEl.textContent = String(critCount);
    critEl.className = 'kpi-value ' + (critCount > 0 ? 'tone-crit' : 'tone-ok');
    document.getElementById('kpi-critical-sub').textContent =
      'Total alerts: ' + alerts.length + ' (HIGH: ' + highCount + ')';

    const rec = run.reconciliation;
    const recEl = document.getElementById('kpi-recovery');
    const cloEl = document.getElementById('kpi-closure');
    if (rec) {
      recEl.textContent = bpsToPct(rec.cu_recovery_bps);
      recEl.className = 'kpi-value ' + (rec.cu_recovery_bps >= rec.target_recovery_bps ? 'tone-ok' : 'tone-warn');
      document.getElementById('kpi-recovery-sub').textContent =
        'Target: ' + bpsToPct(rec.target_recovery_bps) + ' | Smelter: ' + bpsToPct(rec.smelter_recovery_bps);

      cloEl.textContent = bpsToPct(rec.closure_error_bps);
      cloEl.className = 'kpi-value ' + (rec.balanced ? 'tone-ok' : 'tone-crit');
      document.getElementById('kpi-closure-sub').textContent =
        rec.balanced ? 'Status: BALANCED' : 'Status: IMBALANCED';
    } else {
      recEl.textContent = 'N/A';
      recEl.className = 'kpi-value';
      document.getElementById('kpi-recovery-sub').textContent = 'No reconciliation data';
      cloEl.textContent = 'N/A';
      cloEl.className = 'kpi-value';
      document.getElementById('kpi-closure-sub').textContent = 'No reconciliation data';
    }

    const ingest = run.ingest || {};
    const spoolEl = document.getElementById('kpi-spool');
    spoolEl.textContent = formatInt(ingest.frames_accepted) + ' / ' + formatInt(ingest.frames_read);
    spoolEl.className = 'kpi-value ' + (ingest.corrupt_frames_truncated > 0 ? 'tone-warn' : 'tone-ok');
    document.getElementById('kpi-spool-sub').textContent =
      'Dedup: ' + (ingest.duplicates_dropped || 0) +
      ' | Replay: ' + (ingest.buffered_replayed || 0) +
      ' | Trunc: ' + (ingest.corrupt_frames_truncated || 0);

    const auditBadge = document.getElementById('audit-badge');
    const chainPill = document.getElementById('audit-chain-pill');
    if (run.audit_chain_valid) {
      auditBadge.textContent = 'AUDIT: VALID';
      auditBadge.className = 'badge badge-ok';
      chainPill.textContent = 'CHAIN VERIFIED (' + (run.audit_log || []).length + ' ENTRIES)';
      chainPill.className = 'badge badge-ok';
    } else {
      auditBadge.textContent = 'AUDIT: INVALID';
      auditBadge.className = 'badge badge-crit';
      chainPill.textContent = 'CHAIN INTEGRITY FAILURE';
      chainPill.className = 'badge badge-crit';
    }

    document.getElementById('run-meta').textContent =
      'Run: ' + run.run_id +
      '  |  Shift: ' + run.shift_id +
      '  |  Scenario: ' + run.scenario +
      '  |  Evaluated: ' + run.created_at;
  }

  function renderAssets(run) {
    const tbody = document.getElementById('assets-tbody');
    clearNode(tbody);
    const zoneFilter = document.getElementById('zone-filter').value;
    const assets = (run.assets || []).filter(function (a) {
      return zoneFilter === 'all' || (a.asset && a.asset.zone === zoneFilter);
    });

    if (assets.length === 0) {
      const tr = el('tr');
      const td = el('td', 'empty-cell', 'No assets match the selected zone filter.');
      td.colSpan = 8;
      tr.appendChild(td);
      tbody.appendChild(tr);
      return;
    }

    assets.forEach(function (item) {
      const a = item.asset || {};
      const tr = el('tr');
      tr.appendChild(el('td', 'mono', a.id || '--'));

      const equipTd = el('td');
      equipTd.appendChild(el('span', '', a.name || a.id || '--'));
      equipTd.appendChild(el('span', 'sub-line mono', (a.kind || '') + (a.model ? ' · ' + a.model : '')));
      tr.appendChild(equipTd);

      tr.appendChild(el('td', 'mono', a.zone || '--'));
      tr.appendChild(el('td', 'mono', a.functional_location || '--'));

      const statusTd = el('td');
      statusTd.appendChild(el('span', assetStatusBadgeClass(item.status), item.status || 'UNKNOWN'));
      tr.appendChild(statusTd);

      tr.appendChild(el('td', 'mono ' + toneForScore(item.health_score), item.health_score + '/100'));
      tr.appendChild(el('td', 'mono', item.alert_count + (item.critical_alerts ? ' (' + item.critical_alerts + ' crit)' : '')));

      const readings = [];
      if (item.latest_vibration_mms !== undefined && item.latest_vibration_mms !== null) {
        readings.push('Vib ' + Number(item.latest_vibration_mms).toFixed(2) + ' mm/s');
      }
      if (item.latest_coolant_temp_c !== undefined && item.latest_coolant_temp_c !== null) {
        readings.push('Coolant ' + Number(item.latest_coolant_temp_c).toFixed(1) + ' C');
      }
      if (item.latest_tire_tkph !== undefined && item.latest_tire_tkph !== null) {
        readings.push('TKPH ' + Number(item.latest_tire_tkph).toFixed(0));
      }
      if (item.latest_so2_ppm !== undefined && item.latest_so2_ppm !== null) {
        readings.push('SO2 ' + Number(item.latest_so2_ppm).toFixed(0) + ' ppm');
      }
      tr.appendChild(el('td', 'mono', readings.length ? readings.join(' | ') : 'Frames: ' + (item.frames_seen || 0)));
      tbody.appendChild(tr);
    });
  }

  function renderAlerts(run) {
    const tbody = document.getElementById('alerts-tbody');
    clearNode(tbody);
    const sevFilter = document.getElementById('severity-filter').value;
    const query = document.getElementById('alert-search').value.trim().toLowerCase();

    const alerts = (run.alerts || []).filter(function (a) {
      if (sevFilter !== 'ALL' && a.severity !== sevFilter) {
        return false;
      }
      if (!query) {
        return true;
      }
      const haystack = [a.rule_id, a.rule_title, a.asset_id, a.functional_location, a.zone, a.message]
        .join(' ')
        .toLowerCase();
      return haystack.indexOf(query) !== -1;
    });

    if (alerts.length === 0) {
      const tr = el('tr');
      const td = el('td', 'empty-cell', 'No alerts match the current filters.');
      td.colSpan = 7;
      tr.appendChild(td);
      tbody.appendChild(tr);
      return;
    }

    alerts.forEach(function (a) {
      const tr = el('tr');

      const sevTd = el('td');
      sevTd.appendChild(el('span', severityBadgeClass(a.severity), a.severity));
      tr.appendChild(sevTd);

      const ruleTd = el('td');
      ruleTd.appendChild(el('span', 'mono', a.rule_id));
      ruleTd.appendChild(el('span', 'sub-line', a.rule_title || a.category || ''));
      tr.appendChild(ruleTd);

      const assetTd = el('td');
      assetTd.appendChild(el('span', 'mono', a.asset_id));
      if (a.functional_location) {
        assetTd.appendChild(el('span', 'sub-line mono', a.functional_location));
      }
      tr.appendChild(assetTd);

      tr.appendChild(el('td', 'mono', a.zone || '--'));

      const metricText = a.metric_name
        ? a.metric_name + ': ' + Number(a.observed_value).toFixed(2) + ' / ' + Number(a.threshold_value).toFixed(2) + ' ' + (a.unit || '')
        : '--';
      tr.appendChild(el('td', 'mono', metricText));
      tr.appendChild(el('td', '', a.message || ''));
      tr.appendChild(el('td', '', a.recommended_action || ''));
      tbody.appendChild(tr);
    });
  }

  function addKV(dl, label, value) {
    dl.appendChild(el('dt', '', label));
    dl.appendChild(el('dd', '', value));
  }

  function renderMassBalance(run) {
    const container = document.getElementById('massbalance-content');
    const pill = document.getElementById('mb-status-pill');
    clearNode(container);

    const rec = run.reconciliation;
    if (!rec) {
      pill.textContent = 'UNAVAILABLE';
      pill.className = 'badge badge-neutral';
      container.appendChild(el('p', 'empty-cell', 'No metallurgical mass balance report attached to this shift run.'));
      return;
    }

    pill.textContent = rec.balanced ? 'BALANCED' : 'IMBALANCED';
    pill.className = rec.balanced ? 'badge badge-ok' : 'badge badge-crit';

    const haulCard = el('article', 'mb-card');
    haulCard.appendChild(el('h3', '', 'Ore Haulage & Crusher Weighbridge'));
    const haulDL = el('dl', 'kv-list');
    addKV(haulDL, 'Pit Dispatch Ore', formatInt(rec.pit_dispatch_ore_kg) + ' kg');
    addKV(haulDL, 'Crusher Belt Scale', formatInt(rec.crusher_belt_scale_ore_kg) + ' kg');
    addKV(haulDL, 'Haulage Variance', formatInt(rec.haulage_variance_kg) + ' kg');
    addKV(haulDL, 'Variance (%)', formatSignedBps(rec.haulage_variance_bps));
    haulCard.appendChild(haulDL);
    container.appendChild(haulCard);

    const cuCard = el('article', 'mb-card');
    cuCard.appendChild(el('h3', '', 'Exact Copper Mass Balance (mg)'));
    const cuDL = el('dl', 'kv-list');
    addKV(cuDL, 'Feed Cu', formatInt(rec.feed_cu_mg) + ' mg');
    addKV(cuDL, 'Concentrate Cu', formatInt(rec.concentrate_cu_mg) + ' mg');
    addKV(cuDL, 'Tailing Cu', formatInt(rec.tailing_cu_mg) + ' mg');
    addKV(cuDL, 'Accounted Cu', formatInt(rec.accounted_cu_mg) + ' mg');
    addKV(cuDL, 'Unaccounted Cu', formatInt(rec.unaccounted_cu_mg) + ' mg');
    addKV(cuDL, 'Closure Error', bpsToPct(rec.closure_error_bps) + ' (' + rec.closure_error_bps + ' bps)');
    cuCard.appendChild(cuDL);
    container.appendChild(cuCard);

    const recCard = el('article', 'mb-card');
    recCard.appendChild(el('h3', '', 'Recovery & Fleet Energy Intensity'));
    const recDL = el('dl', 'kv-list');
    addKV(recDL, 'Concentrator Cu Recovery', bpsToPct(rec.cu_recovery_bps));
    addKV(recDL, 'Target Cu Recovery', bpsToPct(rec.target_recovery_bps));
    addKV(recDL, 'Smelter Recovery', bpsToPct(rec.smelter_recovery_bps));
    addKV(recDL, 'Fuel Intensity', (Number(rec.fuel_l_per_kt_km_bps || 0) / 100).toFixed(2) + ' L/kt-km');
    addKV(recDL, 'Baseline Fuel Intensity', (Number(rec.baseline_fuel_l_per_kt_km_bps || 0) / 100).toFixed(2) + ' L/kt-km');
    addKV(recDL, 'Fuel Intensity Drift', formatSignedBps(rec.fuel_drift_bps));
    recCard.appendChild(recDL);

    const prog = el('progress', 'meter-bar');
    prog.max = 10000;
    prog.value = Math.max(0, Math.min(10000, Number(rec.cu_recovery_bps || 0)));
    recCard.appendChild(prog);
    container.appendChild(recCard);
  }

  async function executeWorkOrderAction(orderId, action) {
    if (!state.currentRunId) {
      return;
    }
    const actor = document.getElementById('wo-actor').value.trim() || 'control-room-planner';
    const note = document.getElementById('wo-note').value.trim();

    try {
      const url = '/api/runs/' + encodeURIComponent(state.currentRunId) +
        '/workorders/' + encodeURIComponent(orderId) + '/action';
      const updated = await apiJSON(url, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ action: action, actor: actor, note: note }),
      });
      showBanner('ok', 'Work order ' + updated.id + ' transitioned to ' + updated.status + ' by ' + actor + '.');
      await loadRun(state.currentRunId);
    } catch (err) {
      showBanner('err', 'Work order action failed: ' + err.message);
    }
  }

  function renderWorkOrders(run) {
    const tbody = document.getElementById('workorders-tbody');
    clearNode(tbody);
    const orders = run.work_orders || [];

    if (orders.length === 0) {
      const tr = el('tr');
      const td = el('td', 'empty-cell', 'No SAP PM work orders generated for this shift.');
      td.colSpan = 8;
      tr.appendChild(td);
      tbody.appendChild(tr);
      return;
    }

    orders.forEach(function (wo) {
      const tr = el('tr');
      tr.appendChild(el('td', 'mono', wo.id));

      const statusTd = el('td');
      statusTd.appendChild(el('span', workOrderBadgeClass(wo.status), wo.status));
      if (wo.approved_by) {
        statusTd.appendChild(el('span', 'sub-line', 'By ' + wo.approved_by));
      }
      tr.appendChild(statusTd);

      tr.appendChild(el('td', 'mono', (wo.notification_type || 'M2') + ' / P' + wo.priority));

      const assetTd = el('td');
      assetTd.appendChild(el('span', 'mono', wo.asset_id));
      if (wo.functional_location) {
        assetTd.appendChild(el('span', 'sub-line mono', wo.functional_location));
      }
      tr.appendChild(assetTd);

      tr.appendChild(el('td', 'mono', wo.damage_code || '--'));

      const sumTd = el('td');
      sumTd.appendChild(el('span', '', wo.summary || ''));
      if (wo.decision_note) {
        sumTd.appendChild(el('span', 'sub-line', 'Note: ' + wo.decision_note));
      }
      tr.appendChild(sumTd);

      tr.appendChild(el('td', 'mono', wo.external_erp_order_id || '--'));

      const actTd = el('td');
      const group = el('div', 'action-group');

      const buttons = [
        { action: 'approve', label: 'Approve', cls: 'btn btn-sm btn-approve', enabled: wo.status === 'DRAFT' },
        { action: 'dispatch', label: 'Dispatch', cls: 'btn btn-sm btn-dispatch', enabled: wo.status === 'APPROVED' },
        { action: 'close', label: 'Close', cls: 'btn btn-sm btn-close', enabled: wo.status === 'DISPATCHED' },
        { action: 'reject', label: 'Reject', cls: 'btn btn-sm btn-reject', enabled: wo.status === 'DRAFT' || wo.status === 'APPROVED' },
      ];
      buttons.forEach(function (cfg) {
        const b = el('button', cfg.cls, cfg.label);
        b.type = 'button';
        b.disabled = !cfg.enabled;
        b.addEventListener('click', function () {
          executeWorkOrderAction(wo.id, cfg.action);
        });
        group.appendChild(b);
      });
      actTd.appendChild(group);
      tr.appendChild(actTd);

      tbody.appendChild(tr);
    });
  }

  function renderAudit(run) {
    const tbody = document.getElementById('audit-tbody');
    clearNode(tbody);
    const entries = run.audit_log || [];

    if (entries.length === 0) {
      const tr = el('tr');
      const td = el('td', 'empty-cell', 'No audit hash-chain records present.');
      td.colSpan = 8;
      tr.appendChild(td);
      tbody.appendChild(tr);
      return;
    }

    entries.forEach(function (entry) {
      const tr = el('tr');
      tr.appendChild(el('td', 'mono', entry.seq));
      tr.appendChild(el('td', 'mono', entry.timestamp));
      tr.appendChild(el('td', 'mono', entry.actor));
      tr.appendChild(el('td', 'mono', entry.action));
      tr.appendChild(el('td', 'mono', entry.target_id));
      tr.appendChild(el('td', '', entry.detail));

      const prevTd = el('td', 'mono', shortHash(entry.prev_hash));
      prevTd.title = entry.prev_hash || '';
      tr.appendChild(prevTd);

      const hashTd = el('td', 'mono', shortHash(entry.hash));
      hashTd.title = entry.hash || '';
      tr.appendChild(hashTd);
      tbody.appendChild(tr);
    });
  }

  async function runDiff() {
    const baseId = document.getElementById('diff-base').value;
    const candId = document.getElementById('diff-cand').value;
    const out = document.getElementById('diff-output');
    clearNode(out);

    if (!baseId || !candId) {
      out.appendChild(el('p', 'empty-cell', 'Select both baseline and candidate runs to evaluate regression gates.'));
      return;
    }

    try {
      const diff = await apiJSON('/api/diff?base=' + encodeURIComponent(baseId) + '&cand=' + encodeURIComponent(candId));

      const verdictRow = el('div', 'panel-header');
      verdictRow.appendChild(el('span', 'mono', diff.baseline_run_id + '  ->  ' + diff.candidate_run_id));
      verdictRow.appendChild(el('span', diff.regressed ? 'badge badge-crit' : 'badge badge-ok', diff.regressed ? 'GATE: REGRESSED' : 'GATE: PASS'));
      out.appendChild(verdictRow);

      const grid = el('div', 'diff-summary-grid');
      const cards = [
        { k: 'Score Delta', v: (diff.score_delta >= 0 ? '+' : '') + diff.score_delta },
        { k: 'Critical Delta', v: (diff.critical_delta >= 0 ? '+' : '') + diff.critical_delta },
        { k: 'Cu Recovery Delta', v: formatSignedBps(diff.recovery_delta_bps) },
        { k: 'Closure Error Delta', v: formatSignedBps(diff.closure_delta_bps) },
        { k: 'New Alerts', v: String((diff.new_alerts || []).length) },
        { k: 'Resolved Alerts', v: String((diff.resolved_alerts || []).length) },
      ];
      cards.forEach(function (c) {
        const card = el('div', 'mb-card');
        card.appendChild(el('span', 'kpi-label', c.k));
        card.appendChild(el('strong', 'kpi-value', c.v));
        grid.appendChild(card);
      });
      out.appendChild(grid);

      if (diff.regression_reasons && diff.regression_reasons.length > 0) {
        const box = el('div', 'mb-card');
        box.appendChild(el('h3', '', 'Regression Reasons'));
        const ul = el('ul', 'reason-list');
        diff.regression_reasons.forEach(function (r) {
          ul.appendChild(el('li', '', r));
        });
        box.appendChild(ul);
        out.appendChild(box);
      }
    } catch (err) {
      out.appendChild(el('p', 'empty-cell', 'Diff failed: ' + err.message));
    }
  }

  function renderCurrentRun() {
    if (!state.currentRun) {
      return;
    }
    renderKPIs(state.currentRun);
    renderAssets(state.currentRun);
    renderAlerts(state.currentRun);
    renderMassBalance(state.currentRun);
    renderWorkOrders(state.currentRun);
    renderAudit(state.currentRun);
  }

  async function loadRun(runId) {
    if (!runId) {
      return;
    }
    state.currentRunId = runId;
    setExportLinks(runId);
    try {
      const run = await apiJSON('/api/runs/' + encodeURIComponent(runId));
      state.currentRun = run;
      renderCurrentRun();
    } catch (err) {
      showBanner('err', 'Failed to load shift run ' + runId + ': ' + err.message);
    }
  }

  async function loadRuns(preferredRunId) {
    try {
      const runs = await apiJSON('/api/runs');
      state.runs = Array.isArray(runs) ? runs : [];
      populateRunSelectors(state.runs);
      if (state.runs.length === 0) {
        document.getElementById('run-meta').textContent = 'No shift runs persisted yet. Run `bijih simulate` to evaluate a shift.';
        setExportLinks('');
        return;
      }
      const target = preferredRunId && state.runs.some(function (r) { return r.run_id === preferredRunId; })
        ? preferredRunId
        : state.runs[0].run_id;
      document.getElementById('run-select').value = target;
      await loadRun(target);
    } catch (err) {
      showBanner('err', 'Failed to load runs: ' + err.message);
    }
  }

  function switchTab(tabName) {
    state.activeTab = tabName;
    document.querySelectorAll('.tab-btn').forEach(function (btn) {
      const active = btn.getAttribute('data-tab') === tabName;
      btn.classList.toggle('active', active);
      btn.setAttribute('aria-selected', active ? 'true' : 'false');
    });
    ['assets', 'alerts', 'massbalance', 'workorders', 'diff', 'audit'].forEach(function (name) {
      const panel = document.getElementById('panel-' + name);
      panel.classList.toggle('hidden', name !== tabName);
    });
  }

  function bindEvents() {
    document.querySelectorAll('.tab-btn').forEach(function (btn) {
      btn.addEventListener('click', function () {
        switchTab(btn.getAttribute('data-tab'));
      });
    });

    document.getElementById('run-select').addEventListener('change', function (ev) {
      clearBanner();
      loadRun(ev.target.value);
    });

    document.getElementById('refresh-btn').addEventListener('click', function () {
      clearBanner();
      loadRuns(state.currentRunId);
    });

    document.getElementById('zone-filter').addEventListener('change', function () {
      if (state.currentRun) {
        renderAssets(state.currentRun);
      }
    });

    document.getElementById('severity-filter').addEventListener('change', function () {
      if (state.currentRun) {
        renderAlerts(state.currentRun);
      }
    });

    document.getElementById('alert-search').addEventListener('input', function () {
      if (state.currentRun) {
        renderAlerts(state.currentRun);
      }
    });

    document.getElementById('run-diff-btn').addEventListener('click', function () {
      runDiff();
    });
  }

  document.addEventListener('DOMContentLoaded', function () {
    bindEvents();
    loadRuns('');
  });
})();
