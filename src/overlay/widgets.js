'use strict';

// Widgets HUD (performance, musique, entrées) : le même code dessine la fenêtre posée sur le jeu
// et l'aperçu dans la page HUD de l'appli.

(function (root) {
  const svg = (body, cls = 'w-icon') => `<svg class="${cls}" viewBox="0 0 24 24" aria-hidden="true">${body}</svg>`;
  const ICONS = {
    cpu: '<rect x="6" y="6" width="12" height="12" rx="2"/><rect x="9.5" y="9.5" width="5" height="5" rx="1"/><path d="M9 3v3M15 3v3M9 18v3M15 18v3M3 9h3M3 15h3M18 9h3M18 15h3"/>',
    gpu: '<rect x="2.5" y="6.5" width="19" height="11" rx="2"/><circle cx="9" cy="12" r="2.6"/><circle cx="16" cy="12" r="2.6"/>',
    ram: '<rect x="3" y="7" width="18" height="9" rx="1.5"/><path d="M7 16v2.5M11 16v2.5M15 16v2.5"/>',
    ping: '<path d="M4 9a11.5 11.5 0 0 1 16 0M7 12.3a7 7 0 0 1 10 0M10 15.5a2.8 2.8 0 0 1 4 0"/>',
    download: '<path d="M12 4v11M7.5 10.5L12 15l4.5-4.5M5 19.5h14"/>',
    music: '<path d="M9.5 17.5V5.8l10-2.3v11.7"/><circle cx="7" cy="17.5" r="2.5"/><circle cx="17" cy="15.2" r="2.5"/>',
    resize: '<path d="M20 11v9h-9M20 20L11 11"/>',
  };

  const el = (tag, cls, text) => {
    const n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text !== undefined) n.textContent = text;
    return n;
  };

  function frame(rootEl, kind) {
    rootEl.classList.add('w-root', `w-${kind}`);
    const body = el('div', 'w-body');
    const handle = el('div', 'w-handle');
    handle.innerHTML = svg(ICONS.resize);
    rootEl.append(body, handle);
    return { body, handle };
  }

  function applyCommon(rootEl, cfg, theme) {
    const [a, b] = root.ThemeColors.accentPair(theme);
    rootEl.style.setProperty('--w-accent', a);
    rootEl.style.setProperty('--w-accent-2', b);
    rootEl.style.setProperty('--w-opacity', cfg.opacity);
    rootEl.style.zoom = cfg.scale;
  }

  // ---------- performance ----------

  const METRICS = [
    { key: 'cpu', label: 'CPU', icon: ICONS.cpu, pct: true },
    { key: 'gpu', label: 'GPU', icon: ICONS.gpu, pct: true },
    { key: 'ram', label: 'RAM', icon: ICONS.ram, pct: true },
    { key: 'ping', label: 'Ping', icon: ICONS.ping },
    { key: 'download', label: 'Débit', icon: ICONS.download },
  ];

  function speed(bytes) {
    if (bytes === null || bytes === undefined) return '—';
    if (bytes >= 1048576) return `${(bytes / 1048576).toFixed(1).replace('.', ',')} Mo/s`;
    return `${Math.round(bytes / 1024)} Ko/s`;
  }

  function metricValue(key, s) {
    if (!s) return { text: '—', ratio: 0 };
    if (key === 'cpu' || key === 'gpu') return s[key] === null ? { text: '—', ratio: 0 } : { text: `${Math.round(s[key])} %`, ratio: s[key] / 100 };
    if (key === 'ram') return { text: `${(s.ramUsed / 2 ** 30).toFixed(1).replace('.', ',')} Go`, ratio: s.ramUsed / s.ramTotal };
    if (key === 'ping') return { text: s.ping === null ? '—' : `${s.ping} ms`, ratio: Math.min(1, (s.ping ?? 0) / 150) };
    return { text: speed(s.download), ratio: 0 };
  }

  function sparkline(canvas, series, colors) {
    const dpr = window.devicePixelRatio || 1;
    const w = canvas.clientWidth * dpr;
    const hgt = canvas.clientHeight * dpr;
    if (!w || !hgt) return;
    canvas.width = w;
    canvas.height = hgt;
    const ctx = canvas.getContext('2d');
    series.forEach((values, i) => {
      if (values.length < 2) return;
      ctx.strokeStyle = colors[i];
      ctx.lineWidth = 1.6 * dpr;
      ctx.lineJoin = 'round';
      ctx.beginPath();
      values.forEach((v, k) => {
        const x = (k / 59) * w;
        const y = hgt - (Math.min(100, v) / 100) * (hgt - 3 * dpr) - 1.5 * dpr;
        if (k === 0) ctx.moveTo(x, y);
        else ctx.lineTo(x, y);
      });
      ctx.stroke();
    });
  }

  function perf(rootEl) {
    const { body } = frame(rootEl, 'perf');
    let layoutKey = '';
    let cells = {};
    let graph = null;
    return {
      update(cfg, theme, stats) {
        applyCommon(rootEl, cfg, theme);
        const shown = METRICS.filter((m) => cfg.metrics[m.key]);
        const key = `${cfg.layout}|${shown.map((m) => m.key).join(',')}|${cfg.metrics.graph}`;
        if (key !== layoutKey) {
          layoutKey = key;
          body.replaceChildren();
          body.className = `w-body perf-${cfg.layout}`;
          cells = {};
          for (const m of shown) {
            const cell = el('div', 'w-metric');
            const head = el('div', 'w-metric-head');
            head.innerHTML = svg(m.icon);
            head.append(el('span', 'w-label', m.label));
            const value = el('div', 'w-value', '—');
            cell.append(head, value);
            let bar = null;
            if (cfg.layout === 'carte' && m.pct) {
              bar = el('div', 'w-bar');
              bar.append(el('div', 'w-bar-fill'));
              cell.append(bar);
            }
            body.append(cell);
            cells[m.key] = { value, bar };
          }
          graph = null;
          if (cfg.metrics.graph) {
            graph = el('canvas', 'w-graph');
            body.append(graph);
          }
          if (shown.length === 0 && !graph) body.append(el('div', 'w-empty', 'Choisis des mesures'));
        }
        for (const [k, cell] of Object.entries(cells)) {
          const v = metricValue(k, stats);
          cell.value.textContent = v.text;
          if (cell.bar) cell.bar.firstChild.style.width = `${Math.round(v.ratio * 100)}%`;
        }
        if (graph && stats) sparkline(graph, [stats.history.cpu, stats.history.gpu], [getComputedStyle(rootEl).getPropertyValue('--w-accent'), 'rgba(255,255,255,0.55)']);
      },
    };
  }

  // ---------- musique ----------

  const time = (s) => {
    if (!Number.isFinite(s) || s < 0) return '0:00';
    const m = Math.floor(s / 60);
    return `${m}:${String(Math.floor(s % 60)).padStart(2, '0')}`;
  };

  function music(rootEl) {
    const { body } = frame(rootEl, 'music');
    const top = el('div', 'm-top');
    const cover = el('div', 'm-cover');
    cover.innerHTML = svg(ICONS.music);
    const text = el('div', 'm-text');
    const title = el('div', 'm-title', 'Rien en lecture');
    const artist = el('div', 'm-artist', 'Lance un morceau');
    text.append(title, artist);
    top.append(cover, text);
    const bar = el('div', 'm-bar');
    const fill = el('div', 'm-fill');
    bar.append(fill);
    const times = el('div', 'm-times');
    const tNow = el('span', '', '0:00');
    const tEnd = el('span', '', '0:00');
    times.append(tNow, tEnd);
    const lyrics = el('div', 'm-lyrics');
    const line = el('div', 'm-line');
    const next = el('div', 'm-next');
    lyrics.append(line, next);
    body.append(top, bar, times, lyrics);

    let media = null;
    let cfg = null;
    let lastLine = -2;
    let coverKey = null;
    let raf = 0;

    const position = () => {
      const t = media?.track;
      if (!t) return 0;
      // Windows ne met la position à jour que de temps en temps : on avance à la main entre deux.
      return t.playing ? t.position + (Date.now() - t.at) / 1000 : t.position;
    };

    const tick = () => {
      raf = 0;
      const t = media?.track;
      if (!t) return;
      const pos = Math.min(position(), t.duration || Infinity);
      fill.style.width = t.duration ? `${(pos / t.duration) * 100}%` : '0%';
      tNow.textContent = time(pos);
      const lines = cfg?.lyrics ? media.lyrics?.lines : null;
      if (lines?.length) {
        let i = -1;
        while (i + 1 < lines.length && lines[i + 1].t <= pos + 0.15) i++;
        if (i !== lastLine) {
          lastLine = i;
          line.classList.remove('in');
          void line.offsetWidth;
          line.textContent = i >= 0 ? (lines[i].text || '…') : '';
          next.textContent = lines[i + 1]?.text ?? '';
          line.classList.add('in');
        }
      }
      if (t.playing) raf = requestAnimationFrame(tick);
    };

    return {
      update(nextCfg, theme, nextMedia) {
        cfg = nextCfg;
        applyCommon(rootEl, cfg, theme);
        if (nextMedia === undefined) return;
        // La pochette n'arrive qu'au changement de morceau : on garde celle déjà affichée.
        const keepCover = nextMedia?.cover === undefined && nextMedia?.track?.key === coverKey;
        media = nextMedia;
        const t = media?.track;
        rootEl.classList.toggle('idle', !t);
        if (!t) {
          title.textContent = 'Rien en lecture';
          artist.textContent = 'Lance un morceau';
          lyrics.hidden = true;
          return;
        }
        title.textContent = t.title;
        artist.textContent = t.artist || t.album || '';
        tEnd.textContent = time(t.duration);
        if (!keepCover) {
          coverKey = t.key;
          cover.replaceChildren();
          if (media.cover) {
            const img = el('img');
            img.src = media.cover;
            cover.append(img);
          } else cover.innerHTML = svg(ICONS.music);
        }
        const hasLines = Boolean(cfg.lyrics && media.lyrics?.lines?.length);
        lyrics.hidden = !cfg.lyrics;
        if (cfg.lyrics && !hasLines) {
          line.textContent = media.lyrics?.loading ? 'Recherche des paroles…' : 'Pas de paroles synchronisées';
          next.textContent = '';
          lastLine = -2;
        }
        if (!raf) raf = requestAnimationFrame(tick);
      },
    };
  }

  // ---------- entrées ----------

  const WASD = ['KeyW', 'KeyA', 'KeyS', 'KeyD'];

  function keys(rootEl) {
    const { body } = frame(rootEl, 'keys');
    let caps = {};
    let layoutKey = '';
    let pad = null;

    function buildKeyboard(cfg, labels) {
      body.replaceChildren();
      body.className = 'w-body keys-keyboard';
      caps = {};
      const make = (code, extra = '') => {
        const cap = el('div', `k-cap ${extra}`, labels[code] ?? code);
        if (code === 'Space') cap.classList.add('k-wide');
        if (code.startsWith('Mouse')) cap.classList.add('k-mouse');
        caps[code] = cap;
        return cap;
      };
      const hasWasd = WASD.every((k) => cfg.keys.includes(k));
      if (hasWasd) {
        const cluster = el('div', 'k-wasd');
        cluster.append(el('div', 'k-gap'), make('KeyW'), el('div', 'k-gap'), make('KeyA'), make('KeyS'), make('KeyD'));
        body.append(cluster);
      }
      const rest = cfg.keys.filter((k) => !hasWasd || !WASD.includes(k));
      if (rest.length) {
        const row = el('div', 'k-row');
        for (const code of rest) row.append(make(code));
        body.append(row);
      }
    }

    function buildPad() {
      body.replaceChildren();
      body.className = 'w-body keys-pad';
      body.innerHTML = `
        <svg class="pad" viewBox="0 0 220 132" aria-hidden="true">
          <rect class="p-trig" data-k="lt" x="34" y="2" width="44" height="10" rx="5"/><rect class="p-trig-fill" data-f="lt" x="34" y="2" width="0" height="10" rx="5"/>
          <rect class="p-trig" data-k="rt" x="142" y="2" width="44" height="10" rx="5"/><rect class="p-trig-fill" data-f="rt" x="142" y="2" width="0" height="10" rx="5"/>
          <rect class="p-btn" data-k="lb" x="30" y="16" width="52" height="10" rx="5"/>
          <rect class="p-btn" data-k="rb" x="138" y="16" width="52" height="10" rx="5"/>
          <path class="p-body" d="M52 32h116c20 0 34 14 38 34l8 40c3 16-12 26-25 17l-24-19H55l-24 19c-13 9-28-1-25-17l8-40c4-20 18-34 38-34z"/>
          <circle class="p-stick-ring" cx="62" cy="62" r="15"/><circle class="p-stick" data-s="l" cx="62" cy="62" r="9"/>
          <circle class="p-stick-ring" cx="134" cy="88" r="15"/><circle class="p-stick" data-s="r" cx="134" cy="88" r="9"/>
          <rect class="p-btn" data-k="up" x="80" y="74" width="10" height="11" rx="2"/><rect class="p-btn" data-k="down" x="80" y="96" width="10" height="11" rx="2"/>
          <rect class="p-btn" data-k="left" x="68" y="86" width="11" height="10" rx="2"/><rect class="p-btn" data-k="right" x="91" y="86" width="11" height="10" rx="2"/>
          <circle class="p-btn p-face" data-k="y" cx="164" cy="48" r="8"/><circle class="p-btn p-face" data-k="a" cx="164" cy="76" r="8"/>
          <circle class="p-btn p-face" data-k="x" cx="150" cy="62" r="8"/><circle class="p-btn p-face" data-k="b" cx="178" cy="62" r="8"/>
          <text x="164" y="51" class="p-txt">Y</text><text x="164" y="79" class="p-txt">A</text><text x="150" y="65" class="p-txt">X</text><text x="178" y="65" class="p-txt">B</text>
          <rect class="p-btn" data-k="back" x="96" y="50" width="11" height="7" rx="3.5"/><rect class="p-btn" data-k="start" x="113" y="50" width="11" height="7" rx="3.5"/>
        </svg>
        <div class="pad-off">Manette non branchée</div>`;
      pad = body.querySelector('.pad');
    }

    function setPad(state) {
      body.classList.toggle('disconnected', !state);
      if (!state || !pad) return;
      for (const node of pad.querySelectorAll('[data-k]')) node.classList.toggle('down', Boolean(state.buttons[node.dataset.k]) || (node.dataset.k === 'lt' && state.lt > 0.1) || (node.dataset.k === 'rt' && state.rt > 0.1));
      for (const node of pad.querySelectorAll('[data-f]')) node.setAttribute('width', String(44 * state[node.dataset.f]));
      const sticks = { l: [62, 62, state.lx, state.ly], r: [134, 88, state.rx, state.ry] };
      for (const node of pad.querySelectorAll('[data-s]')) {
        const [cx, cy, x, y] = sticks[node.dataset.s];
        node.setAttribute('cx', String(cx + x * 7));
        node.setAttribute('cy', String(cy - y * 7));
      }
    }

    return {
      update(cfg, theme, labels) {
        applyCommon(rootEl, cfg, theme);
        const key = `${cfg.mode}|${cfg.keys.join(',')}`;
        if (key === layoutKey) return;
        layoutKey = key;
        if (cfg.mode === 'manette') {
          buildPad();
          setPad(null);
        } else buildKeyboard(cfg, labels);
      },
      input(state) {
        if (state.mode === 'manette') {
          setPad(state.pad);
          return;
        }
        const down = new Set(state.down);
        for (const [code, cap] of Object.entries(caps)) cap.classList.toggle('down', down.has(code));
      },
    };
  }

  root.Widgets = { perf, music, keys, ICONS };
})(typeof self !== 'undefined' ? self : this);
