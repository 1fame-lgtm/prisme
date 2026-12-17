'use strict';

// Page Couleurs : aperçu avant / après, préréglages, réglages fins et courbe de tons, par écran.

(function () {
  const PREVIEW_MAX_WIDTH = 1000;
  const THUMB = { w: 224, h: 126 };
  const LOCAL_EDIT_GRACE_MS = 500;

  const SLIDERS = [
    { key: 'vibrance', name: 'Éclat', note: 'carte NVIDIA', min: 0, max: 100, step: 1, format: (v) => `${Math.round(v * 2)} %`, nvidia: true },
    { key: 'hue', name: 'Teinte', note: 'carte NVIDIA', min: -180, max: 180, step: 1, format: (v) => `${v > 0 ? '+' : ''}${v}°`, nvidia: true },
    { key: 'saturation', name: 'Saturation', note: 'tous les écrans', min: 0, max: 2, step: 0.01, format: (v) => `${Math.round(v * 100)} %`, global: true },
    { key: 'brightness', name: 'Luminosité', min: -0.3, max: 0.3, step: 0.01, format: (v) => `${v > 0 ? '+' : ''}${Math.round(v * 100)}` },
    { key: 'contrast', name: 'Contraste', min: 0.5, max: 1.6, step: 0.01, format: (v) => `${Math.round(v * 100)} %` },
    { key: 'gamma', name: 'Gamma', min: 0.5, max: 2.2, step: 0.01, format: (v) => v.toFixed(2).replace('.', ',') },
    { key: 'red', name: 'Rouge', min: 0.5, max: 1.5, step: 0.01, format: (v) => `${Math.round(v * 100)} %` },
    { key: 'green', name: 'Vert', min: 0.5, max: 1.5, step: 0.01, format: (v) => `${Math.round(v * 100)} %` },
    { key: 'blue', name: 'Bleu', min: 0.5, max: 1.5, step: 0.01, format: (v) => `${Math.round(v * 100)} %` },
  ];

  let head;
  let picker;
  let master;
  let values = null;
  let saturation = 1;
  let monitorId = null;
  let lastLocalEdit = 0;
  const sliders = {};
  let presetTiles = [];
  let curve;
  let preview;
  let nvNote;

  const neutral = () => ({ ...structuredClone(ColorMath.NEUTRAL), preset: 'neutre' });

  function savedValues(state, id) {
    return { ...neutral(), ...state.settings.color.monitors[id] };
  }

  const pushValues = throttle(() => call('colorSet', monitorId, values), 70);
  const pushSaturation = throttle((v) => call('colorSaturation', v), 90);

  function edit(patch) {
    lastLocalEdit = Date.now();
    values = { ...values, ...patch, preset: patch.preset ?? null };
    preview.refresh();
    curve.draw();
    markPreset();
    pushValues();
  }

  function markPreset() {
    for (const tile of presetTiles) tile.classList.toggle('active', tile.dataset.id === values.preset);
  }

  // ---------- aperçu avant / après ----------

  function buildPreview() {
    const canvas = h('canvas');
    const line = h('div', { class: 'compare-line' }, h('div', { class: 'compare-knob', html: Icons.svg('compare') }));
    const box = h('div', { class: 'preview' }, canvas, h('span', { class: 'preview-tag left', text: 'AVANT' }), h('span', { class: 'preview-tag right', text: 'APRÈS' }), line);
    let split = 0.5;
    let source = null; // image ou canvas d'origine
    let before = null;
    let after = null;

    const sizeCanvas = () => {
      const width = Math.min(PREVIEW_MAX_WIDTH, Math.round(box.clientWidth * devicePixelRatio));
      const height = Math.round(width * 9 / 16);
      if (width <= 0) return false;
      if (canvas.width !== width) {
        canvas.width = width;
        canvas.height = height;
        before = null;
      }
      return true;
    };

    const render = () => {
      if (!before || !after) return;
      const ctx = canvas.getContext('2d');
      const x = Math.round(canvas.width * split);
      ctx.drawImage(before, 0, 0);
      ctx.drawImage(after, x, 0, canvas.width - x, canvas.height, x, 0, canvas.width - x, canvas.height);
      line.style.left = `${split * 100}%`;
    };

    let frame = 0;
    // Une seule mise à jour par image affichée, même si les curseurs bougent plus vite.
    const refresh = () => {
      if (frame) return;
      frame = requestAnimationFrame(() => {
        frame = 0;
        paintNow();
      });
    };

    const paintNow = () => {
      if (!values || !sizeCanvas()) return;
      const { width, height } = canvas;
      if (!before) {
        before = document.createElement('canvas');
        before.width = width;
        before.height = height;
        const bctx = before.getContext('2d');
        if (source) bctx.drawImage(source, 0, 0, width, height);
        else bctx.drawImage(Scene.canvas(width, height), 0, 0);
        after = document.createElement('canvas');
        after.width = width;
        after.height = height;
      }
      const data = before.getContext('2d').getImageData(0, 0, width, height);
      ColorMath.processPixels(data.data, values, saturation);
      after.getContext('2d').putImageData(data, 0, 0);
      render();
    };

    const drag = (event) => {
      const rect = box.getBoundingClientRect();
      split = Math.min(1, Math.max(0, (event.clientX - rect.left) / rect.width));
      render();
    };
    box.addEventListener('pointerdown', (event) => {
      box.setPointerCapture(event.pointerId);
      drag(event);
      box.addEventListener('pointermove', drag);
    });
    box.addEventListener('pointerup', () => box.removeEventListener('pointermove', drag));
    new ResizeObserver(() => refresh()).observe(box);

    const sourceSeg = UI.seg([{ value: 'scene', label: 'Scène de jeu' }, { value: 'screen', label: 'Mon écran' }], 'scene', async (v) => {
      if (v === 'scene') {
        source = null;
        before = null;
        refresh();
        return;
      }
      const result = await call('captureScreen', monitorId);
      if (!result.ok) {
        sourceSeg.set('scene');
        return;
      }
      const img = new Image();
      img.onload = () => {
        source = img;
        before = null;
        refresh();
      };
      img.src = result.value;
    });

    const el = UI.card('Aperçu', { icon: 'compare', hint: 'Glisse la ligne pour comparer' },
      box,
      h('div', { class: 'preview-foot' }, sourceSeg, h('span', { class: 'faint', text: 'Dans l\'appli c\'est une simulation : à l\'écran, les mêmes réglages s\'appliquent à tout, dans tous les jeux.' })));
    el.refresh = refresh;
    return el;
  }

  // ---------- préréglages ----------

  function thumbFor(preset) {
    const c = document.createElement('canvas');
    c.width = THUMB.w;
    c.height = THUMB.h;
    const ctx = c.getContext('2d');
    ctx.drawImage(Scene.canvas(THUMB.w, THUMB.h), 0, 0);
    const data = ctx.getImageData(0, 0, THUMB.w, THUMB.h);
    ColorMath.processPixels(data.data, preset.values, 1);
    ctx.putImageData(data, 0, 0);
    return c.toDataURL();
  }

  function buildPresets() {
    const grid = h('div', { class: 'preset-grid' });
    presetTiles = Presets.COLOR_PRESETS.map((preset) => {
      const tile = h('button', { class: 'preset', 'data-id': preset.id, title: preset.hint },
        h('img', { src: thumbFor(preset), alt: '' }),
        h('span', { class: 'preset-name', text: preset.name }));
      tile.addEventListener('click', () => {
        edit({ ...structuredClone(preset.values), preset: preset.id });
        syncSliders();
      });
      grid.append(tile);
      return tile;
    });
    return UI.card('Préréglages', { icon: 'sparkle', hint: 'Un clic, et tu peux encore ajuster après' }, grid);
  }

  // ---------- courbe de tons ----------

  function buildCurve() {
    const canvas = h('canvas', { class: 'curve-canvas' });
    const wrap = h('div', { class: 'curve' }, canvas);
    const PAD = 14;
    let dragIndex = -1;

    const pointXY = (i) => {
      const w = canvas.width - PAD * 2;
      const hgt = canvas.height - PAD * 2;
      return [PAD + ColorMath.CURVE_X[i] * w, PAD + (1 - values.curve[i]) * hgt];
    };

    const draw = () => {
      if (!values) return;
      const rect = wrap.getBoundingClientRect();
      if (rect.width === 0) return;
      canvas.width = Math.round(rect.width * devicePixelRatio);
      canvas.height = Math.round(rect.width * 0.62 * devicePixelRatio);
      const ctx = canvas.getContext('2d');
      const w = canvas.width - PAD * 2;
      const hgt = canvas.height - PAD * 2;
      ctx.clearRect(0, 0, canvas.width, canvas.height);
      ctx.strokeStyle = 'rgba(255,255,255,0.07)';
      ctx.lineWidth = 1;
      for (let i = 1; i < 4; i++) {
        ctx.beginPath();
        ctx.moveTo(PAD + (w * i) / 4, PAD);
        ctx.lineTo(PAD + (w * i) / 4, PAD + hgt);
        ctx.moveTo(PAD, PAD + (hgt * i) / 4);
        ctx.lineTo(PAD + w, PAD + (hgt * i) / 4);
        ctx.stroke();
      }
      ctx.strokeStyle = 'rgba(255,255,255,0.16)';
      ctx.setLineDash([4 * devicePixelRatio, 4 * devicePixelRatio]);
      ctx.beginPath();
      ctx.moveTo(PAD, PAD + hgt);
      ctx.lineTo(PAD + w, PAD);
      ctx.stroke();
      ctx.setLineDash([]);
      const f = ColorMath.curveFunction(values.curve);
      const accent = getComputedStyle(document.documentElement).getPropertyValue('--accent').trim();
      ctx.strokeStyle = accent;
      ctx.lineWidth = 2.2 * devicePixelRatio;
      ctx.beginPath();
      for (let i = 0; i <= 100; i++) {
        const x = i / 100;
        const y = Math.min(1, Math.max(0, f(x)));
        const px = PAD + x * w;
        const py = PAD + (1 - y) * hgt;
        if (i === 0) ctx.moveTo(px, py);
        else ctx.lineTo(px, py);
      }
      ctx.stroke();
      for (let i = 0; i < 5; i++) {
        const [x, y] = pointXY(i);
        ctx.fillStyle = '#fff';
        ctx.beginPath();
        ctx.arc(x, y, (dragIndex === i ? 7 : 5.5) * devicePixelRatio, 0, Math.PI * 2);
        ctx.fill();
      }
    };

    const toCanvas = (event) => {
      const rect = canvas.getBoundingClientRect();
      return [(event.clientX - rect.left) * devicePixelRatio, (event.clientY - rect.top) * devicePixelRatio];
    };

    canvas.addEventListener('pointerdown', (event) => {
      const [x, y] = toCanvas(event);
      let best = -1;
      let bestDist = 18 * devicePixelRatio;
      for (let i = 0; i < 5; i++) {
        const [px, py] = pointXY(i);
        const d = Math.hypot(px - x, py - y);
        if (d < bestDist) {
          best = i;
          bestDist = d;
        }
      }
      if (best === -1) return;
      dragIndex = best;
      canvas.setPointerCapture(event.pointerId);
    });
    canvas.addEventListener('pointermove', (event) => {
      if (dragIndex === -1) return;
      const [, y] = toCanvas(event);
      const hgt = canvas.height - PAD * 2;
      const v = Math.round(Math.min(1, Math.max(0, 1 - (y - PAD) / hgt)) * 100) / 100;
      const next = values.curve.slice();
      next[dragIndex] = v;
      edit({ curve: next });
    });
    canvas.addEventListener('pointerup', () => {
      dragIndex = -1;
      draw();
    });
    new ResizeObserver(() => draw()).observe(wrap);

    const el = h('div', { class: 'curve-box' }, wrap,
      h('div', { class: 'preview-foot' },
        h('span', { class: 'faint grow', text: 'Tire les points : à gauche les ombres, à droite les lumières.' }),
        UI.button('Courbe droite', { small: true, onClick: () => edit({ curve: ColorMath.CURVE_X.slice() }) })));
    el.draw = draw;
    return el;
  }

  // ---------- réglages ----------

  function syncSliders() {
    for (const s of SLIDERS) sliders[s.key].set(s.global ? saturation : values[s.key]);
    curve.draw();
  }

  function buildAdjust() {
    const list = h('div', { class: 'slider-list' });
    for (const s of SLIDERS) {
      const slider = UI.slider({
        name: s.name,
        note: s.note,
        min: s.min,
        max: s.max,
        step: s.step,
        value: 0,
        format: s.format,
        onInput: (v) => {
          if (s.global) {
            lastLocalEdit = Date.now();
            saturation = v;
            preview.refresh();
            pushSaturation(v);
          } else edit({ [s.key]: v });
        },
      });
      sliders[s.key] = slider;
      list.append(slider);
    }
    nvNote = h('p', { class: 'note' });
    curve = buildCurve();
    curve.hidden = true;
    const tabs = UI.seg([{ value: 'reglages', label: 'Réglages' }, { value: 'courbe', label: 'Courbe' }], 'reglages', (v) => {
      list.hidden = v !== 'reglages';
      nvNote.hidden = v !== 'reglages';
      curve.hidden = v !== 'courbe';
      curve.draw();
    });
    const reset = UI.button('Remettre à neutre', {
      onClick: () => {
        edit(neutral());
        saturation = 1;
        pushSaturation(1);
        syncSliders();
      },
    });
    return UI.card('Réglages', { icon: 'optimiseur', actions: [tabs] }, list, curve, nvNote, h('div', { class: 'card-foot' }, reset));
  }

  function build(root) {
    picker = monitorPicker();
    master = UI.switch({ big: true, title: 'Allumer / couper les couleurs', onChange: (on) => call('colorEnable', on) });
    head = UI.head('Couleurs', '', picker, master);
    preview = buildPreview();
    root.append(head, h('div', { class: 'grid' },
      h('div', { class: 'stack' }, preview, buildPresets()),
      h('div', { class: 'stack' }, buildAdjust())));
  }

  function update(state) {
    picker.update();
    const monitor = selectedMonitor();
    if (!monitor) return;
    const s = state.settings;
    master.set(s.color.enabled);
    const changedMonitor = monitor.id !== monitorId;
    monitorId = monitor.id;
    if (changedMonitor || Date.now() - lastLocalEdit > LOCAL_EDIT_GRACE_MS) {
      values = savedValues(state, monitor.id);
      saturation = s.color.saturation;
      syncSliders();
      markPreset();
      preview.refresh();
    }
    const nv = state.nvidia.available;
    for (const def of SLIDERS) if (def.nvidia) sliders[def.key].setDisabled(!nv);
    nvNote.innerHTML = nv
      ? '<b>Éclat et teinte</b> passent par le pilote NVIDIA : aucun coût en jeu. <b>Saturation</b> passe par Windows et touche tous les écrans d\'un coup.'
      : '<b>Éclat et teinte</b> demandent une carte NVIDIA. Les autres réglages marchent sur toutes les cartes.';
    const preset = Presets.COLOR_PRESETS.find((p) => p.id === values.preset);
    head.setSubtitle(s.color.enabled
      ? `Allumées · ${preset ? preset.name : 'Personnalisé'} sur ${monitorLabel(monitor)}`
      : 'Coupées : l\'écran garde ses couleurs d\'origine');
  }

  registerPage({ id: 'couleurs', title: 'Couleurs', icon: 'couleurs', group: 'jeu', build, update, isOn: (st) => st.settings.color.enabled, onShow: () => preview?.refresh() });
})();
