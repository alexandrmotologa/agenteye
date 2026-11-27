const state = {
  viewport: { width: 1440, height: 900 },
  boxes: [],
  highlight: null,
  defects: [],
  history: [],
  frameImg: null,
  showBoxes: true,
  remoteControl: false,
};

const canvas = document.getElementById('live-canvas');
const ctx = canvas.getContext('2d');
const wsPill = document.getElementById('ws-status');
const wsLabel = document.getElementById('ws-label');
const rssPill = document.getElementById('rss-pill');
const captureMeta = document.getElementById('capture-meta');
const boxInspector = document.getElementById('box-inspector');

// Tab switching
document.querySelectorAll('.tab-btn').forEach(btn => {
  btn.addEventListener('click', () => {
    document.querySelectorAll('.tab-btn').forEach(b => b.classList.remove('active'));
    document.querySelectorAll('.tab-panel').forEach(p => p.classList.remove('active'));
    btn.classList.add('active');
    document.getElementById(btn.dataset.tab).classList.add('active');
  });
});

// Viewport buttons
document.querySelectorAll('.vp-btn').forEach(btn => {
  btn.addEventListener('click', async () => {
    document.querySelectorAll('.vp-btn').forEach(b => b.classList.remove('active'));
    btn.classList.add('active');
    const vp = {
      name: btn.dataset.name,
      width: parseInt(btn.dataset.w, 10),
      height: parseInt(btn.dataset.h, 10),
      mobile: btn.dataset.mobile === 'true',
      scale: 1,
    };
    await fetch('/api/viewport', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(vp),
    });
  });
});

document.getElementById('toggle-boxes').addEventListener('change', (e) => {
  state.showBoxes = e.target.checked;
  renderCanvas();
});

document.getElementById('toggle-remote').addEventListener('change', (e) => {
  state.remoteControl = e.target.checked;
});

// Navigate form
document.getElementById('nav-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  const url = document.getElementById('nav-url').value.trim();
  if (!url) return;
  await fetch('/api/navigate', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ url }),
  });
});

// Audit button
document.getElementById('audit-btn').addEventListener('click', async () => {
  const url = document.getElementById('nav-url').value.trim();
  await fetch('/api/audit', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ url }),
  });
});

// Synthesize story form
document.getElementById('synth-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  const urlInput = document.getElementById('nav-url');
  const url = urlInput.value.trim();
  const story = document.getElementById('story-input').value.trim();
  const pomClass = document.getElementById('pom-input').value.trim();
  const specOut = document.getElementById('spec-output');
  if (!url) {
    urlInput.focus();
    specOut.textContent = '// Enter a target URL in the toolbar first.';
    return;
  }
  if (!story) {
    document.getElementById('story-input').focus();
    specOut.textContent = '// Enter a natural language user story.';
    return;
  }

  specOut.textContent = '// Executing story in headless Chrome via CDP...';
  const resp = await fetch('/api/synthesize', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ url, story, pom_class: pomClass }),
  });
  if (resp.ok) {
    const data = await resp.json();
    specOut.textContent = data.spec_code || '// Done';
  } else {
    specOut.textContent = '// Synthesis error: ' + (await resp.text());
  }
});

document.getElementById('copy-spec-btn').addEventListener('click', async () => {
  const txt = document.getElementById('spec-output').textContent;
  await navigator.clipboard.writeText(txt);
});

// Self-Heal runner form
document.getElementById('heal-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  const suiteDir = document.getElementById('heal-suite-dir').value.trim();
  const repoSlug = document.getElementById('heal-repo-slug').value.trim();
  if (!suiteDir) return;
  await fetch('/api/heal', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ suite_dir: suiteDir, repo_slug: repoSlug, github_pr: !!repoSlug, dry_run_pr: false }),
  });
});

// Canvas bounding-box click inspection or live Remote Control
canvas.addEventListener('click', async (e) => {
  const rect = canvas.getBoundingClientRect();
  const scaleX = canvas.width / rect.width;
  const scaleY = canvas.height / rect.height;
  const x = (e.clientX - rect.left) * scaleX;
  const y = (e.clientY - rect.top) * scaleY;

  if (state.remoteControl) {
    await fetch('/api/interact', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ action: 'click', x, y }),
    });
    return;
  }

  const match = state.boxes.find(b =>
    b.interactive && x >= b.x && x <= b.x + b.width && y >= b.y && y <= b.y + b.height
  );
  if (!match) {
    boxInspector.classList.add('hidden');
    return;
  }
  boxInspector.classList.remove('hidden');
  document.getElementById('insp-title').textContent = `[#${match.index}] <${match.tag}> ${match.label || match.role}`;
  document.getElementById('insp-meta').textContent = `strategy=${match.strategy} · R=${match.resilience.toFixed(2)} · box=(${Math.round(match.x)}, ${Math.round(match.y)}, ${Math.round(match.width)}x${Math.round(match.height)})`;
  document.getElementById('insp-locator').textContent = match.locator;
});

function renderCanvas() {
  const w = state.viewport.width || 1440;
  const h = state.viewport.height || 900;
  if (canvas.width !== w || canvas.height !== h) {
    canvas.width = w;
    canvas.height = h;
  }

  ctx.fillStyle = '#06090f';
  ctx.fillRect(0, 0, w, h);

  if (state.frameImg) {
    ctx.drawImage(state.frameImg, 0, 0, w, h);
  }

  if (!state.showBoxes) return;

  // Draw interactive DOM bounding boxes
  for (const b of state.boxes) {
    if (!b.interactive) continue;
    ctx.strokeStyle = 'rgba(56, 189, 248, 0.72)';
    ctx.lineWidth = 1.5;
    ctx.strokeRect(b.x, b.y, b.width, b.height);

    ctx.fillStyle = 'rgba(14, 116, 144, 0.9)';
    const tagText = String(b.index);
    const tw = tagText.length * 7 + 8;
    ctx.fillRect(b.x, Math.max(0, b.y - 16), tw, 16);
    ctx.fillStyle = '#ffffff';
    ctx.font = '11px monospace';
    ctx.fillText(tagText, b.x + 4, Math.max(12, b.y - 4));
  }

  // Highlight active grounded target
  if (state.highlight) {
    const hi = state.highlight;
    ctx.strokeStyle = '#10b981';
    ctx.lineWidth = 3;
    ctx.strokeRect(hi.x - 2, hi.y - 2, hi.width + 4, hi.height + 4);
  }

  // Highlight visual defects in magenta/red
  for (const d of state.defects) {
    if (!d.box_a || d.box_a.width <= 0) continue;
    ctx.strokeStyle = '#f43f5e';
    ctx.lineWidth = 2.5;
    ctx.setLineDash([6, 4]);
    ctx.strokeRect(d.box_a.x, d.box_a.y, d.box_a.width, d.box_a.height);
    ctx.setLineDash([]);
  }
}

function loadFrame(b64, fmt) {
  if (!b64) return;
  const img = new Image();
  img.onload = () => {
    state.frameImg = img;
    renderCanvas();
  };
  img.src = `data:image/${fmt || 'png'};base64,${b64}`;
}

function updateTelemetry(t) {
  if (!t) return;
  const status = t.within_ceiling ? 'OK' : 'OVER';
  rssPill.textContent = `RSS: ${t.rss_mb.toFixed(1)} / ${t.ceiling_mb.toFixed(0)} MB [${status}]`;
}

function renderDefects(url) {
  const defects = state.defects || [];
  document.getElementById('defect-count').textContent = defects.length;
  document.getElementById('kpi-url').textContent = url || '--';
  document.getElementById('kpi-total').textContent = defects.length;
  document.getElementById('kpi-wrap').textContent = defects.filter(d => d.kind === 'text_wrapping').length;
  document.getElementById('kpi-overlap').textContent = defects.filter(d => d.kind === 'element_overlap').length;

  const tbody = document.getElementById('defects-tbody');
  if (defects.length === 0) {
    tbody.innerHTML = '<tr><td colspan="5" class="empty-row">No layout defects detected on the current viewport.</td></tr>';
    return;
  }
  tbody.innerHTML = defects.map(d => `
    <tr>
      <td><span class="sev-badge sev-${escapeHTML(d.severity)}">${escapeHTML(d.severity)}</span></td>
      <td class="mono">${escapeHTML(d.kind)}</td>
      <td class="mono">${escapeHTML(d.viewport)}</td>
      <td class="mono">${escapeHTML(d.element_a)}</td>
      <td>${escapeHTML(d.message)}</td>
    </tr>
  `).join('');
}

function renderHistory() {
  const hist = state.history || [];
  document.getElementById('heal-count').textContent = hist.length;
  const list = document.getElementById('healing-list');
  if (hist.length === 0) {
    list.innerHTML = '<div class="empty-state">No self-healing events recorded yet.</div>';
    return;
  }
  list.innerHTML = hist.map(ev => {
    const beforeImg = toArtifactURL(ev.before_screenshot);
    const afterImg = toArtifactURL(ev.after_screenshot);
    const diffImg = toArtifactURL(ev.diff_screenshot);
    const diffGif = toArtifactURL(ev.diff_gif);
    return `
      <article class="heal-card">
        <div class="heal-header">
          <div>
            <strong>${escapeHTML(ev.test_title || ev.test_file)}</strong>
            <span class="mono meta-text"> · line ${ev.line} · ${ev.verified_green ? 'VERIFIED GREEN' : 'PATCHED'}</span>
          </div>
          <div class="pill mono">Strategy: ${escapeHTML(ev.strategy)} (R=${(ev.resilience || 0).toFixed(2)})</div>
        </div>
        <div class="mono" style="font-size:12px;color:#9ca3af;margin-bottom:8px;">
          Old: <span style="color:#fda4af">${escapeHTML(ev.old_locator)}</span> → New: <span style="color:#6ee7b7">${escapeHTML(ev.new_locator)}</span>
        </div>
        <pre class="code-box mono">${escapeHTML(ev.code_diff || '')}</pre>
        ${(beforeImg || afterImg || diffImg || diffGif) ? `
          <div class="heal-grid">
            ${beforeImg ? `<div class="shot-box"><div class="shot-label">Before</div><img src="${beforeImg}" alt="Before healing" /></div>` : ''}
            ${afterImg ? `<div class="shot-box"><div class="shot-label">After (SoM Relocated)</div><img src="${afterImg}" alt="After healing" /></div>` : ''}
            ${diffImg ? `<div class="shot-box"><div class="shot-label">Visual Diff (SSIM=${(ev.visual_ssim || 0).toFixed(3)})</div><img src="${diffImg}" alt="Visual diff" /></div>` : ''}
            ${diffGif ? `<div class="shot-box"><div class="shot-label">Before / After Video Diff (GIF)</div><img src="${diffGif}" alt="Before/After GIF diff" /></div>` : ''}
          </div>
        ` : ''}
      </article>
    `;
  }).join('');
}

function toArtifactURL(p) {
  if (!p) return '';
  const norm = p.replace(/\\/g, '/');
  const marker = '/artifacts/';
  const idx = norm.indexOf(marker);
  if (idx >= 0) {
    return '/api/artifacts/' + norm.slice(idx + marker.length);
  }
  return '';
}

function appendLog(entry) {
  if (!entry) return;
  const feed = document.getElementById('log-feed');
  const div = document.createElement('div');
  div.className = `log-line ${entry.level || 'info'}`;
  div.textContent = `[${entry.time}] [${entry.source}] ${entry.Message || entry.message}`;
  feed.appendChild(div);
  feed.scrollTop = feed.scrollHeight;
}

function escapeHTML(s) {
  return String(s || '')
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;');
}

function connectWS() {
  const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
  const sock = new WebSocket(`${proto}//${location.host}/ws`);

  sock.onopen = () => {
    wsPill.classList.add('connected');
    wsLabel.textContent = 'Live Stream';
  };
  sock.onclose = () => {
    wsPill.classList.remove('connected');
    wsLabel.textContent = 'Reconnecting...';
    setTimeout(connectWS, 1500);
  };
  sock.onmessage = (evt) => {
    const msg = JSON.parse(evt.data);
    switch (msg.type) {
      case 'init': {
        const st = msg.state;
        if (st.url) document.getElementById('nav-url').value = st.url;
        state.viewport = st.viewport || state.viewport;
        state.boxes = st.boxes || [];
        state.highlight = st.highlight || null;
        state.defects = st.defects || [];
        state.history = st.history || [];
        if (st.spec_code) document.getElementById('spec-output').textContent = st.spec_code;
        (st.logs || []).forEach(appendLog);
        updateTelemetry(st.telemetry);
        renderDefects(st.url);
        renderHistory();
        loadFrame(st.frame_b64, st.frame_format);
        break;
      }
      case 'frame':
        loadFrame(msg.frame_b64, msg.format);
        break;
      case 'snapshot':
        if (msg.url) document.getElementById('nav-url').value = msg.url;
        state.viewport = msg.viewport || state.viewport;
        state.boxes = msg.boxes || [];
        state.highlight = msg.highlight || null;
        state.defects = msg.defects || [];
        captureMeta.textContent = `${state.boxes.length} elements · ${msg.capture_ms || 0} ms`;
        renderDefects(msg.url);
        loadFrame(msg.frame_b64, msg.format);
        break;
      case 'synthesis':
        if (msg.spec_code) document.getElementById('spec-output').textContent = msg.spec_code;
        break;
      case 'healing':
        state.history = msg.history || state.history;
        renderHistory();
        break;
      case 'telemetry':
        updateTelemetry(msg.telemetry);
        break;
      case 'log':
        appendLog(msg.entry);
        break;
    }
  };
}

connectWS();
