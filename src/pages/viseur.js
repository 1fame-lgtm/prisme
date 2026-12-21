'use strict';

// Page Viseur : 15 formes, couleur, taille, écart, épaisseur, contour, rotation… et un code à partager.

(function () {
  const ZOOM = 4;
  const TILE = 54;
  const BACKGROUNDS = [{ value: 'jour', label: 'Jour' }, { value: 'nuit', label: 'Nuit' }, { value: 'clair', label: 'Clair' }];
  const SLIDERS = [
    { key: 'size', name: 'Longueur', min: 0, max: 40, step: 1, unit: 'px' },
    { key: 'gap', name: 'Écart', min: 0, max: 30, step: 0.5, unit: 'px' },
    { key: 'thickness', name: 'Épaisseur', min: 0.5, max: 10, step: 0.5, unit: 'px' },
    { key: 'dot', name: 'Point', min: 0, max: 10, step: 0.5, unit: 'px' },
    { key: 'ring', name: 'Cercle', min: 2, max: 40, step: 1, unit: 'px' },
    { key: 'rotation', name: 'Rotation', min: 0, max: 359, step: 1, unit: '°' },
    { key: 'outline', name: 'Contour', min: 0, max: 4, step: 0.5, unit: 'px' },
    { key: 'opacity', name: 'Opacité', min: 0.1, max: 1, step: 0.05, pct: true },
  ];
  const OFFSETS = [
    { key: 'offsetX', name: 'Décalage horizontal', min: -200, max: 200, step: 1, unit: 'px' },
    { key: 'offsetY', name: 'Décalage vertical', min: -200, max: 200, step: 1, unit: 'px' },
  ];
  const SHAPE_KEYS = Object.keys(Presets.CROSSHAIR_DEFAULT);

  let c = null;
  let head;
  let exclusive;
  let master;
  let onlyGame;
  let monitorSel;
  let bgSeg;
  let bg = 'jour';
  let big;
  let actual;
  let styleTiles = [];
  let colorRow;
  let outlineRow;
  let codeField;
  const sliders = {};
  let lastLocalEdit = 0;

  const fmt = (s) => (v) => (s.pct ? `${Math.round(v * 100)} %` : `${String(v).replace('.', ',')} ${s.unit}`);
  const shape = () => Object.fromEntries(SHAPE_KEYS.map((k) => [k, c[k]]));
  const push = throttle(() => save({ crosshair: shape() }), 60);

  function edit(patch) {
    lastLocalEdit = Date.now();
    c = { ...c, ...patch };
    paint();
    markTiles();
    codeField.value = Crosshair.encode(shape());
    push();
  }

  function background(ctx, w, hgt) {
    if (bg === 'clair') {
      const g = ctx.createLinearGradient(0, 0, 0, hgt);
      g.addColorStop(0, '#e9edf5');
      g.addColorStop(1, '#c7cfdd');
      ctx.fillStyle = g;
      ctx.fillRect(0, 0, w, hgt);
      return;
    }
    const scene = Scene.canvas(Math.round(hgt * 16 / 9), hgt, bg);
    ctx.drawImage(scene, Math.round((w - scene.width) / 2), 0);
  }

  function paint() {
    if (!c) return;
    for (const [canvas, zoom] of [[big, ZOOM], [actual, 1]]) {
      const box = canvas.parentElement;
      const w = Math.round(box.clientWidth * devicePixelRatio);
      const hgt = Math.round(box.clientHeight * devicePixelRatio);
      if (!w || !hgt) continue;
      canvas.width = w;
      canvas.height = hgt;
      const ctx = canvas.getContext('2d');
      ctx.imageSmoothingEnabled = false;
      background(ctx, w, hgt);
      // Le gros aperçu est agrandi par paliers entiers : chaque pixel du viseur reste net.
      Crosshair.draw(ctx, c, w / 2, hgt / 2, zoom * (zoom === 1 ? 1 : Math.max(1, Math.round(devicePixelRatio))));
    }
    for (const tile of styleTiles) drawTile(tile);
  }

  function drawTile(tile) {
    const canvas = tile.querySelector('canvas');
    const size = Math.round(TILE * devicePixelRatio);
    canvas.width = size;
    canvas.height = size;
    const ctx = canvas.getContext('2d');
    const demo = { ...c, style: tile.dataset.id, size: 7, gap: 3, thickness: 2, dot: 2, ring: 8, rotation: 0, outline: 0, opacity: 1, color: '#ffffff' };
    Crosshair.draw(ctx, demo, size / 2, size / 2, Math.max(1, Math.round(devicePixelRatio * 1.4)));
  }

  function markTiles() {
    for (const tile of styleTiles) tile.classList.toggle('active', tile.dataset.id === c.style);
    for (const sw of colorRow.querySelectorAll('.swatch')) sw.classList.toggle('active', sw.dataset.color === c.color);
    for (const sw of outlineRow.querySelectorAll('.swatch')) sw.classList.toggle('active', sw.dataset.color === c.outlineColor);
  }

  function swatches(key, colors) {
    const row = h('div', { class: 'swatches' });
    for (const color of colors) {
      row.append(h('button', { class: 'swatch', 'data-color': color, style: { '--sw': color }, title: color, onclick: () => edit({ [key]: color }) }));
    }
    const custom = h('input', { type: 'color', class: 'swatch-input', title: 'Autre couleur' });
    custom.addEventListener('input', () => edit({ [key]: custom.value }));
    row.append(h('label', { class: 'swatch custom', title: 'Autre couleur', html: Icons.svg('plus', 'icon sm') }, custom));
    return row;
  }

  async function copyCode() {
    await navigator.clipboard.writeText(codeField.value);
    toast('ok', 'Code copié : envoie-le à un pote, il le colle dans Prisme.');
  }

  function importCode() {
    try {
      const next = Crosshair.decode(codeField.value);
      edit(next);
      syncSliders();
      toast('ok', 'Viseur importé.');
    } catch (error) {
      toast('error', error.message);
    }
  }

  function syncSliders() {
    for (const s of [...SLIDERS, ...OFFSETS]) sliders[s.key].set(c[s.key]);
  }

  function build(root) {
    master = UI.switch({ big: true, title: 'Afficher le viseur', onChange: (on) => call('overlayEnable', 'crosshair', on) });
    monitorSel = h('div', { style: { display: 'contents' } });
    head = UI.head('Viseur', 'Un viseur propre, toujours au centre, par-dessus le jeu', monitorSel, master);

    big = h('canvas');
    actual = h('canvas');
    bgSeg = UI.seg(BACKGROUNDS, bg, (v) => { bg = v; paint(); });
    const previewCard = UI.card('Aperçu', { icon: 'viseur', hint: `Agrandi ×${ZOOM}, et à droite en taille réelle`, actions: [bgSeg] },
      h('div', { class: 'xh-preview' },
        h('div', { class: 'xh-big' }, big),
        h('div', { class: 'xh-actual' }, actual, h('span', { class: 'preview-tag left', text: 'TAILLE RÉELLE' }))));

    const styleGrid = h('div', { class: 'style-grid' });
    styleTiles = Presets.CROSSHAIR_STYLES.map((style) => {
      const tile = h('button', { class: 'style-tile', 'data-id': style.id, title: style.name, onclick: () => edit({ style: style.id }) }, h('canvas'), h('span', { text: style.name }));
      styleGrid.append(tile);
      return tile;
    });
    const stylesCard = UI.card('Forme', { icon: 'sparkle', hint: '15 formes' }, styleGrid);

    colorRow = swatches('color', ['#5dff9d', '#00f0ff', '#ffffff', '#ffe14d', '#ff4d6d', '#ff7ad9', '#b48cff', '#ff9a3c']);
    outlineRow = swatches('outlineColor', ['#000000', '#ffffff', '#1b1f2a']);
    const list = h('div', { class: 'slider-list' });
    for (const s of SLIDERS) {
      sliders[s.key] = UI.slider({ name: s.name, min: s.min, max: s.max, step: s.step, value: 0, format: fmt(s), onInput: (v) => edit({ [s.key]: v }) });
      list.append(sliders[s.key]);
    }
    const offsetList = h('div', { class: 'slider-list' });
    for (const s of OFFSETS) {
      sliders[s.key] = UI.slider({ name: s.name, min: s.min, max: s.max, step: s.step, value: 0, format: fmt(s), onInput: (v) => edit({ [s.key]: v }) });
      offsetList.append(sliders[s.key]);
    }
    const tuneCard = UI.card('Réglages', { icon: 'optimiseur' },
      h('div', { class: 'section-label', text: 'Couleur' }), colorRow,
      h('div', { class: 'section-label', text: 'Taille et forme' }), list,
      h('div', { class: 'section-label', text: 'Couleur du contour' }), outlineRow,
      h('div', { class: 'section-label', text: 'Position' }), offsetList,
      h('div', { class: 'card-foot' }, UI.button('Recentrer', { small: true, onClick: () => { edit({ offsetX: 0, offsetY: 0 }); syncSliders(); } }), UI.button('Viseur de départ', { small: true, onClick: () => { edit({ ...Presets.CROSSHAIR_DEFAULT }); syncSliders(); } })));

    codeField = h('input', { class: 'field mono grow', spellcheck: 'false' });
    onlyGame = UI.switch({ onChange: (on) => save({ crosshair: { onlyInGame: on } }) });
    const shareCard = UI.card('Partager', { icon: 'copy', hint: 'Un code court pour envoyer ton viseur' },
      h('div', { class: 'share-row' }, codeField, UI.button('', { iconName: 'copy', title: 'Copier', onClick: copyCode }), UI.button('Importer', { kind: 'soft', iconName: 'download', onClick: importCode })),
      h('div', { class: 'divider' }),
      UI.row('Seulement quand un jeu est devant', 'Le viseur disparaît sur le bureau (jeux de la page Jeux).', onlyGame),
      h('p', { class: 'note', text: 'Le viseur est une fenêtre à part posée par-dessus : il ne touche à aucun fichier du jeu. Il s\'affiche dans les jeux en plein écran fenêtré. Vérifie quand même les règles de chaque jeu en compétition.' }));

    exclusive = UI.exclusiveBanner();
    root.append(head, exclusive.el, h('div', { class: 'grid' },
      h('div', { class: 'stack' }, previewCard, stylesCard, shareCard),
      h('div', { class: 'stack' }, tuneCard)));
    new ResizeObserver(() => paint()).observe(previewCard);
  }

  let monitorKey = '';
  function update(state) {
    exclusive.update(state);
    const s = state.settings.crosshair;
    master.set(s.enabled);
    onlyGame.set(s.onlyInGame);
    const key = state.monitors.map((m) => m.id).join('|');
    if (key !== monitorKey && state.monitors.length > 1) {
      monitorKey = key;
      monitorSel.replaceChildren(UI.select(monitorOptions(), s.monitor ?? selectedMonitor().id, (id) => save({ crosshair: { monitor: id } })));
    }
    if (!c || Date.now() - lastLocalEdit > 600) {
      c = Object.fromEntries(SHAPE_KEYS.map((k) => [k, s[k]]));
      syncSliders();
      codeField.value = Crosshair.encode(shape());
      paint();
      markTiles();
    }
  }

  registerPage({ id: 'viseur', title: 'Viseur', icon: 'viseur', group: 'jeu', build, update, isOn: (st) => st.settings.crosshair.enabled, onShow: () => paint() });
})();
