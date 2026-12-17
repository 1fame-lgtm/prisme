'use strict';

// Page Résolution : jouer en résolution étirée (ex. 1440 × 1080 sur un écran 1920 × 1080).
// Les changements sont temporaires : Windows remet la résolution normale si Prisme se ferme.

(function () {
  const COMMON = [[1440, 1080], [1280, 960], [1280, 1024], [1024, 768], [1600, 1200], [1680, 1050], [1440, 900], [1280, 800], [1600, 900], [1280, 720]];
  const SCALINGS = [
    { value: 'stretch', label: 'Étirée', title: 'L\'image remplit tout l\'écran' },
    { value: 'aspect', label: 'Bandes noires', title: 'Format gardé, bandes noires sur les côtés' },
    { value: 'center', label: 'Centrée', title: 'Taille réelle au centre' },
  ];
  const TEST_DELAY_MS = 350;

  let head;
  let picker;
  let chipsBox;
  let scalingSeg;
  let customW;
  let customH;
  let checkText;
  let statsBox;
  let applyBtn;
  let revertBtn;
  let statusTag;
  let canvas;
  let choice = { width: 1440, height: 1080, scaling: 'stretch' };
  let monitorId = null;
  let chipsKey = '';

  const gcd = (a, b) => (b ? gcd(b, a % b) : a);
  function ratioLabel(w, hgt) {
    const known = [[4, 3], [5, 4], [16, 10], [16, 9], [21, 9], [3, 2]];
    const r = w / hgt;
    const near = known.find(([a, b]) => Math.abs(a / b - r) < 0.02);
    if (near) return `${near[0]}:${near[1]}`;
    const g = gcd(w, hgt);
    return `${w / g}:${hgt / g}`;
  }

  const available = (m, w, hgt) => m.modes.some((mode) => mode.width === w && mode.height === hgt);

  function drawPreview() {
    const monitor = selectedMonitor();
    if (!monitor || !canvas.isConnected) return;
    const box = canvas.parentElement;
    const width = Math.round(box.clientWidth * devicePixelRatio);
    if (width === 0) return;
    const height = Math.round(width * monitor.normal.height / monitor.normal.width);
    canvas.width = width;
    canvas.height = height;
    const ctx = canvas.getContext('2d');
    ctx.fillStyle = '#000';
    ctx.fillRect(0, 0, width, height);
    // Le jeu voit un format plus étroit (vue « Hor+ ») : on prend le centre de la scène.
    const sceneW = Math.round(height * (choice.width / choice.height));
    const scene = Scene.canvas(Math.round(height * 16 / 9), height);
    const sx = Math.max(0, Math.round((scene.width - sceneW) / 2));
    if (choice.scaling === 'stretch') ctx.drawImage(scene, sx, 0, sceneW, height, 0, 0, width, height);
    else if (choice.scaling === 'aspect') {
      const w = Math.round(height * choice.width / choice.height);
      ctx.drawImage(scene, sx, 0, sceneW, height, Math.round((width - w) / 2), 0, w, height);
    } else {
      const w = Math.round(width * choice.width / monitor.normal.width);
      const hgt = Math.round(height * choice.height / monitor.normal.height);
      ctx.drawImage(scene, sx, 0, sceneW, height, Math.round((width - w) / 2), Math.round((height - hgt) / 2), w, hgt);
    }
    // réticule rond : il devient ovale une fois étiré
    const stretchX = choice.scaling === 'stretch' ? (monitor.normal.width / monitor.normal.height) / (choice.width / choice.height) : 1;
    ctx.strokeStyle = 'rgba(255,255,255,0.9)';
    ctx.lineWidth = 2 * devicePixelRatio;
    ctx.beginPath();
    ctx.ellipse(width / 2, height / 2, height * 0.06 * stretchX, height * 0.06, 0, 0, Math.PI * 2);
    ctx.stroke();
  }

  function stats(monitor) {
    const native = monitor.normal;
    const wider = choice.scaling === 'stretch' ? ((native.width / native.height) / (choice.width / choice.height) - 1) * 100 : 0;
    const fewer = (1 - (choice.width * choice.height) / (native.width * native.height)) * 100;
    statsBox.replaceChildren(
      h('div', { class: 'stat' }, h('b', { text: ratioLabel(choice.width, choice.height) }), h('span', { text: 'format' })),
      h('div', { class: 'stat' }, h('b', { text: wider > 0.5 ? `+${Math.round(wider)} %` : '—' }), h('span', { text: 'plus large à l\'écran' })),
      h('div', { class: 'stat' }, h('b', { text: fewer > 0.5 ? `−${Math.round(fewer)} %` : '—' }), h('span', { text: 'pixels à calculer' })));
  }

  const runTest = debounce(async () => {
    const monitor = selectedMonitor();
    const w = Number(customW.value);
    const hgt = Number(customH.value);
    if (!Number.isInteger(w) || !Number.isInteger(hgt) || w < 320 || hgt < 240) {
      checkText.textContent = 'Entre une largeur et une hauteur.';
      checkText.className = 'faint';
      return;
    }
    const result = await App.api.stretchTest(monitor.id, { width: w, height: hgt, scaling: choice.scaling });
    checkText.textContent = result.ok ? 'Ton écran accepte cette résolution.' : result.error;
    checkText.className = result.ok ? 'check-ok' : 'check-bad';
    applyBtn.disabled = !result.ok;
  }, TEST_DELAY_MS);

  function choose(patch) {
    choice = { ...choice, ...patch };
    customW.value = choice.width;
    customH.value = choice.height;
    for (const chip of chipsBox.querySelectorAll('.chip')) chip.classList.toggle('active', chip.dataset.key === `${choice.width}x${choice.height}`);
    const monitor = selectedMonitor();
    applyBtn.disabled = !available(monitor, choice.width, choice.height);
    checkText.textContent = available(monitor, choice.width, choice.height) ? 'Ton écran propose cette résolution.' : '';
    checkText.className = 'check-ok';
    stats(monitor);
    drawPreview();
  }

  function buildChips(monitor) {
    const key = `${monitor.id}|${monitor.modes.length}`;
    if (key === chipsKey) return;
    chipsKey = key;
    chipsBox.replaceChildren();
    for (const [w, hgt] of COMMON) {
      if (!available(monitor, w, hgt) || (w === monitor.normal.width && hgt === monitor.normal.height)) continue;
      chipsBox.append(h('button', { class: 'chip', 'data-key': `${w}x${hgt}`, onclick: () => choose({ width: w, height: hgt }) },
        h('span', { text: `${w} × ${hgt}` }), h('span', { class: 'chip-sub', text: ratioLabel(w, hgt) })));
    }
    chipsBox.append(h('button', { class: 'chip', 'data-key': `${monitor.normal.width}x${monitor.normal.height}`, onclick: () => choose({ width: monitor.normal.width, height: monitor.normal.height }) },
      h('span', { text: `${monitor.normal.width} × ${monitor.normal.height}` }), h('span', { class: 'chip-sub', text: 'normale' })));
  }

  function build(root) {
    picker = monitorPicker();
    statusTag = h('span', { class: 'tag' });
    head = UI.head('Résolution', '', statusTag, picker);
    canvas = h('canvas');
    statsBox = h('div', { class: 'stats' });
    const previewCard = UI.card('Rendu en jeu', { icon: 'monitor', hint: 'Le rond devient ovale : tout paraît plus large' },
      h('div', { class: 'preview stretch-preview' }, canvas), statsBox);
    chipsBox = h('div', { class: 'chips' });
    customW = h('input', { class: 'field mono', inputmode: 'numeric', maxlength: 5, placeholder: 'Largeur' });
    customH = h('input', { class: 'field mono', inputmode: 'numeric', maxlength: 5, placeholder: 'Hauteur' });
    for (const input of [customW, customH]) {
      input.addEventListener('input', () => {
        input.value = input.value.replace(/\D/g, '');
        choice = { ...choice, width: Number(customW.value) || choice.width, height: Number(customH.value) || choice.height };
        for (const chip of chipsBox.querySelectorAll('.chip')) chip.classList.toggle('active', chip.dataset.key === `${customW.value}x${customH.value}`);
        applyBtn.disabled = true;
        checkText.textContent = 'Vérification…';
        checkText.className = 'faint';
        stats(selectedMonitor());
        drawPreview();
        runTest();
      });
    }
    checkText = h('span', { class: 'faint' });
    scalingSeg = UI.seg(SCALINGS, choice.scaling, (v) => choose({ scaling: v }), { full: true });
    applyBtn = UI.button('Appliquer', { kind: 'primary', iconName: 'check', onClick: () => call('stretchApply', selectedMonitor().id, { width: choice.width, height: choice.height, scaling: choice.scaling }) });
    revertBtn = UI.button('Résolution normale', { onClick: () => call('stretchRevert', selectedMonitor().id) });
    const choiceCard = UI.card('Choisir', { icon: 'resolution' },
      h('div', { class: 'section-label', text: 'Les plus jouées' }), chipsBox,
      h('div', { class: 'section-label', text: 'Sur mesure' }),
      h('div', { class: 'custom-res' }, customW, h('span', { class: 'faint', text: '×' }), customH),
      h('div', { class: 'check-line' }, checkText),
      h('div', { class: 'section-label', text: 'Mise à l\'échelle' }), scalingSeg,
      h('div', { class: 'card-foot' }, revertBtn, applyBtn),
      h('p', { class: 'note', html: 'Tu as <b>15 secondes</b> pour garder une nouvelle résolution, sinon elle revient toute seule. Rien n\'est enregistré dans Windows : en fermant Prisme (même s\'il plante), l\'écran revient à la normale. Pour étirer <b>automatiquement</b> quand un jeu est devant, va dans <b>Jeux</b>.' }));
    root.append(head, h('div', { class: 'grid' }, h('div', { class: 'stack' }, previewCard), h('div', { class: 'stack' }, choiceCard)));
    new ResizeObserver(() => drawPreview()).observe(previewCard);
  }

  function update(state) {
    picker.update();
    const monitor = selectedMonitor();
    if (!monitor) return;
    buildChips(monitor);
    if (monitor.id !== monitorId) {
      monitorId = monitor.id;
      const saved = state.settings.stretch.monitors[monitor.id];
      choice = saved ? { ...saved } : { width: available(monitor, 1440, 1080) ? 1440 : monitor.normal.width, height: available(monitor, 1440, 1080) ? 1080 : monitor.normal.height, scaling: 'stretch' };
      scalingSeg.set(choice.scaling);
      choose({});
    }
    const { current } = monitor;
    const stretched = monitor.stretched;
    statusTag.textContent = stretched ? `${current.width} × ${current.height} · ${stretched.reason === 'jeu' ? 'par le jeu' : 'étirée'}` : `${current.width} × ${current.height} · normale`;
    statusTag.className = `tag ${stretched ? 'accent' : ''}`;
    revertBtn.disabled = !stretched;
    head.setSubtitle(`${monitor.name} · normale ${monitor.normal.width} × ${monitor.normal.height} à ${monitor.normal.refresh} Hz`);
  }

  registerPage({ id: 'resolution', title: 'Résolution', icon: 'resolution', group: 'jeu', build, update, isOn: (st) => st.monitors.some((m) => m.stretched), onShow: () => drawPreview() });
})();
