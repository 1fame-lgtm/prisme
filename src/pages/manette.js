'use strict';

// Page Manette : la manette en 3D qui s'allume en direct, une touche ou une palette à couper d'un clic,
// le filtre qui applique ça dans les jeux, un test des touches fantômes et un testeur de flips
// (Rocket League ignore une direction plus faible que sa « zone morte d'esquive »).

(function () {
  const IDS = PadButtons.IDS;
  const GHOST_SECONDS = 10;
  const FLIP_WINDOW_MS = 1300;
  const MAX_FLIPS = 14;
  const TRAIL = 24;
  const DRIFT_LIMIT = 0.25;
  const AXIS_SNAP_DEG = 8; // à moins de 8° d'un axe : flip droit voulu, pas compté comme diagonale ratée
  const DIAGONAL_TOLERANCE_DEG = 15; // flip penché de 30° à 60° : vu comme une diagonale
  const DODGE_AXIS_MIN = 0.1; // le jeu met à zéro une part de la direction du flip sous 0,1
  const EIGHTH_DEG = 22.5; // moitié d'un des 8 secteurs de direction
  const HIDHIDE_URL = 'https://github.com/nefarius/HidHide/releases';
  const XBOX_APP_URL = 'https://apps.microsoft.com/detail/9nblggh30xj3';

  let head;
  let stageBox;
  let pad3d = null;
  let viewSeg;
  let chip;
  let bannerBox;
  let selBox;
  let filterSwitch;
  let filterLine;
  let filterError;
  let outputSeg;
  let offChips;
  let needs;
  let ghostBtn;
  let ghostBar;
  let ghostResult;
  let flipCanvas;
  let flipInfo;
  let flipStats;
  let dzSlider;
  let jumpSelect;

  let live = null;
  let counters = new Array(IDS.length).fill(0);
  let shownCounters = null; // compteurs à l'ouverture de la page
  let selected = null;
  let learning = null;
  let ghost = null; // { until, presses: Map, drift: {l, r}, timer }
  let flips = [];
  let lastJump = 0;
  let trail = [];
  let visible = false;

  const layout = () => App.state.pad.pad?.layout ?? (App.state.pad.xinput ? 'xbox' : 'ps');
  const label = (id) => PadButtons.label(id, layout());
  const disabledList = () => App.state.settings.pad.disabled;
  const axis = (v) => (v - 127.5) / 127.5;
  const deadzone = () => Number(localStorage.getItem('flipDeadzone') ?? 0.5);
  const jumpId = () => localStorage.getItem('flipJump') ?? 'cross';
  const fmt = (n) => n.toFixed(2).replace('.', ',');

  // ---------- 3D ----------

  // La 3D (three.js, 600 Ko) ne se charge qu'à la première ouverture de la page Manette, et toute sa
  // mémoire (carte graphique comprise) est rendue 20 s après avoir quitté la page.
  const RELEASE_3D_MS = 20000;
  let loading3d = null;
  let release3dTimer = 0;

  function load3d() {
    if (window.Pad3D) return Promise.resolve();
    loading3d ??= ['vendor/three.js', 'pad3d.js'].reduce((ready, src) => ready.then(() => new Promise((resolve, reject) => {
      const script = document.createElement('script');
      script.src = src;
      script.onload = resolve;
      script.onerror = () => reject(new Error(`${src} introuvable`));
      document.head.append(script);
    })), Promise.resolve());
    return loading3d;
  }

  async function show3d() {
    clearTimeout(release3dTimer);
    if (pad3d) {
      pad3d.resize();
      pad3d.start();
      return;
    }
    try {
      await load3d();
    } catch (error) {
      console.error(error);
      loading3d = null;
      return;
    }
    if (!visible || pad3d) return;
    mount3d();
    if (!pad3d) return;
    update(App.state); // disposition, touches coupées, palettes et couleur
    pad3d.setSelected(selected);
    pad3d.setLearning(learning);
    pad3d.setView(currentView);
    pad3d.resize();
    if (!document.hidden) pad3d.start();
  }

  function release3d() {
    if (visible) return;
    pad3d?.dispose();
    pad3d = null;
  }

  function mount3d() {
    try {
      pad3d = new Pad3D(stageBox);
    } catch (error) {
      console.error(error);
      if (!stageBox.querySelector('.empty')) stageBox.append(h('div', { class: 'empty', text: 'La 3D ne marche pas sur ce PC (pilote graphique). Le reste de la page fonctionne.' }));
      return;
    }
    pad3d.onPick = (id) => select(id);
    pad3d.setAccent(getComputedStyle(document.documentElement).getPropertyValue('--accent').trim() || '#7c8cff');
  }

  function select(id) {
    selected = id;
    learning = null;
    pad3d?.setSelected(id);
    pad3d?.setLearning(null);
    // Palette jamais apprise : on écoute tout de suite la prochaine touche.
    if (PadButtons.PADDLES.includes(id) && !App.state.settings.pad.paddles[id]) startLearning(id);
    if (PadButtons.PADDLES.includes(id) && viewSegValue() !== 'back') setView('back');
    paintSelection();
  }

  function startLearning(paddle) {
    learning = paddle;
    pad3d?.setLearning(paddle);
    paintSelection();
  }

  let currentView = 'front';
  const viewSegValue = () => currentView;
  function setView(view) {
    currentView = view;
    viewSeg.set(view);
    pad3d?.setView(view);
  }

  // ---------- carte « touche choisie » ----------

  const fill = (box, ...children) => box.replaceChildren(...children.filter(Boolean));

  function paintSelection() {
    if (!selected) {
      fill(selBox, h('div', { class: 'sel-empty' },
        h('span', { html: Icons.svg('gamepad', 'icon') }),
        h('b', { text: 'Clique une touche ou une palette' }),
        h('span', { class: 'faint', text: 'Elle s\'allume quand tu l\'appuies. Tu pourras la couper pour les jeux.' })));
      return;
    }
    const isPaddle = PadButtons.PADDLES.includes(selected);
    const pressed = live && (isPaddle ? false : (live.mask & PadButtons.BIT[selected]) !== 0);
    const titleRow = h('div', { class: 'sel-title-row' },
      h('div', { class: 'sel-title', text: label(selected) }),
      isPaddle ? null : h('span', { class: `tag ${pressed ? 'accent' : ''}`, text: pressed ? 'Appuyée' : 'Relâchée' }));

    if (!isPaddle) {
      const index = IDS.indexOf(selected);
      const count = shownCounters ? counters[index] - shownCounters[index] : 0;
      const off = disabledList().includes(selected);
      const sw = UI.switch({ on: off, onChange: (on) => call('padDisable', selected, on) });
      const paddleUsing = Object.entries(App.state.settings.pad.paddles).filter(([, id]) => id === selected).map(([p]) => PadButtons.label(p));
      fill(selBox, titleRow,
        h('div', { class: 'faint sel-sub', text: `${count} appui${count > 1 ? 's' : ''} depuis que la page est ouverte` }),
        UI.row('Couper cette touche', off ? 'Le jeu ne la voit plus (filtre allumé).' : 'Le jeu ne la verra plus quand le filtre est allumé.', sw),
        paddleUsing.length ? h('p', { class: 'note', text: `${paddleUsing.join(' et ')} envoie${paddleUsing.length > 1 ? 'nt' : ''} aussi cette touche.` }) : null);
      return;
    }

    const mapped = App.state.settings.pad.paddles[selected];
    if (learning === selected) {
      fill(selBox, titleRow,
        h('div', { class: 'learn' }, h('span', { class: 'learn-pulse' }), h('div', {},
          h('b', { text: 'Appuie sur cette palette maintenant' }),
          h('span', { class: 'faint', text: 'Prisme regarde quelle touche elle envoie (la plupart des palettes copient une touche de devant).' }))),
        h('div', { class: 'card-foot' }, UI.button('Annuler', { small: true, onClick: () => { learning = null; pad3d?.setLearning(null); paintSelection(); } })));
      return;
    }
    if (!mapped) {
      fill(selBox, titleRow,
        h('p', { class: 'note', text: 'Pas encore apprise.' }),
        h('div', { class: 'card-foot' }, UI.button('Apprendre cette palette', { kind: 'soft', small: true, iconName: 'gamepad', onClick: () => startLearning(selected) })));
      return;
    }
    const off = disabledList().includes(mapped);
    const own = mapped === 'pl' || mapped === 'pr' || mapped === 'fnl' || mapped === 'fnr';
    const sw = UI.switch({ on: off, onChange: (on) => call('padDisable', mapped, on) });
    fill(selBox, titleRow,
      h('div', { class: 'faint sel-sub', text: `Elle envoie : ${label(mapped)}` }),
      UI.row('Couper la palette', off ? 'Coupée dans les jeux (filtre allumé).' : 'Le jeu ne la verra plus.', sw),
      own ? null : h('div', { class: 'warn-box' },
        h('b', { text: `Ta manette envoie la même chose que ${label(mapped)}. ` }),
        `La couper coupe aussi ${label(mapped)} devant. Le mieux : dans la manette, règle la palette sur une touche dont tu ne te sers pas en jeu, réapprends-la ici, puis coupe-la.`),
      h('div', { class: 'card-foot' },
        UI.button('Réapprendre', { small: true, iconName: 'refresh', onClick: () => startLearning(selected) }),
        UI.button('Oublier', { small: true, onClick: () => call('padPaddle', selected, null) })));
  }

  // ---------- filtre ----------

  function paintFilter(state) {
    const p = state.pad;
    const s = state.settings.pad;
    filterSwitch.set(s.filter);
    outputSeg.set(s.output);
    let line;
    if (!s.filter) line = 'Éteint : le jeu voit ta vraie manette, toutes les touches marchent.';
    else if (p.filter.running) line = `Allumé : le jeu voit une manette ${s.output === 'ps' ? 'PlayStation' : 'Xbox'} sans les touches coupées${p.filter.mode === 'hidhide' ? ' (vraie manette cachée par HidHide)' : ''}.`;
    else line = 'En attente…';
    filterLine.textContent = line;

    filterError.replaceChildren();
    filterError.hidden = !(s.filter && p.filter.error) && !p.xinput;
    if (p.xinput) {
      filterError.append(h('span', { text: 'Une manette Xbox ne peut pas être filtrée sans pilote : coupe la palette dans l\'appli Accessoires Xbox (elle s\'en souvient toute seule). ' }),
        h('button', { class: 'link', text: 'Ouvrir la page de l\'appli', onclick: () => call('openExternal', XBOX_APP_URL) }));
    } else if (s.filter && p.filter.error) {
      filterError.append(h('span', { text: `${p.filter.error} ` }));
      if (!p.hidhide && /HidHide/.test(p.filter.error)) filterError.append(h('button', { class: 'link', text: 'Télécharger HidHide', onclick: () => call('openExternal', HIDHIDE_URL) }));
    }

    const off = s.disabled;
    offChips.replaceChildren(...(off.length
      ? off.map((id) => h('button', { class: 'chip active', title: 'Réactiver', onclick: () => call('padDisable', id, false) }, label(id), h('span', { html: Icons.svg('close', 'icon xs') })))
      : [h('span', { class: 'faint', text: 'Aucune touche coupée. Clique une touche sur la manette.' })]));

    needs.replaceChildren(
      UI.row('Manette virtuelle (ViGEmBus)', p.bus.ok ? 'Installé sur ce PC.' : 'Pilote gratuit de Nefarius, celui de DS4Windows.', h('span', { class: `tag ${p.bus.ok ? 'on' : 'warn'}`, text: p.bus.ok ? 'Prêt' : 'Manquant' })),
      UI.row('Cacher la vraie manette au jeu', p.hidhide ? 'HidHide installé : coche ta manette dedans et ajoute Prisme à ses applis.' : 'Sans HidHide : allume le filtre AVANT le jeu, Steam fermé.',
        h('span', { class: `tag ${p.hidhide ? 'on' : ''}`, text: p.hidhide ? 'HidHide' : 'Exclusif' })));
  }

  // ---------- test des touches fantômes ----------

  function startGhost() {
    if (!live) {
      toast('error', 'Branche ta manette d\'abord.');
      return;
    }
    clearTimeout(ghost?.timer);
    ghost = { until: Date.now() + GHOST_SECONDS * 1000, presses: new Map(), drift: { l: 0, r: 0 } };
    ghostBtn.disabled = true;
    ghostResult.replaceChildren(h('div', { class: 'faint', text: 'Pose ta manette et ne touche à rien…' }));
    ghostBar.firstChild.style.transition = 'none';
    ghostBar.firstChild.style.width = '0%';
    requestAnimationFrame(() => {
      ghostBar.firstChild.style.transition = `width ${GHOST_SECONDS}s linear`;
      ghostBar.firstChild.style.width = '100%';
    });
    ghost.timer = setTimeout(endGhost, GHOST_SECONDS * 1000);
  }

  function endGhost() {
    const g = ghost;
    ghost = null;
    ghostBtn.disabled = false;
    const rows = [...g.presses.entries()].sort((a, b) => b[1] - a[1]).map(([id, n]) => {
      const off = disabledList().includes(id);
      return h('div', { class: 'list-item' },
        h('div', { class: 'app-icon', html: Icons.svg('alert', 'icon sm') }),
        h('div', { class: 'label' }, h('b', { text: label(id) }), h('span', { text: `${n} fois toute seule` })),
        off ? h('span', { class: 'tag', text: 'Coupée' }) : UI.button('Couper', { small: true, kind: 'soft', onClick: () => call('padDisable', id, true) }));
    });
    for (const [side, name] of [['l', 'Stick gauche'], ['r', 'Stick droit']]) {
      if (g.drift[side] > DRIFT_LIMIT) {
        rows.push(h('div', { class: 'list-item' },
          h('div', { class: 'app-icon', html: Icons.svg('move', 'icon sm') }),
          h('div', { class: 'label' }, h('b', { text: `${name} : dérive` }), h('span', { text: `Il bouge seul jusqu'à ${Math.round(g.drift[side] * 100)} % : monte la zone morte du jeu.` }))));
      }
    }
    ghostResult.replaceChildren(...(rows.length ? rows : [h('div', { class: 'ghost-ok' }, h('span', { html: Icons.svg('check', 'icon sm') }), 'Rien n\'est parti tout seul. Si ta palette fait des siennes seulement quand tu la touches, choisis-la sur la manette pour la couper.')]));
  }

  // ---------- testeur de flips ----------

  // Règle du jeu (code de RocketSim) : |x| + |y| sous la zone morte d'esquive = double saut, pas de flip.
  // Sinon le flip part dans la direction du stick (ramenée à 1), une part sous 0,1 mise à zéro.
  function classify(press) {
    const x = axis(press.lx);
    const y = -axis(press.ly);
    const angle = (Math.atan2(y, x) * 180 / Math.PI + 360) % 360;
    const toAxis = Math.min(...[0, 90, 180, 270, 360].map((a) => Math.abs(angle - a)));
    const radius = Math.hypot(x, y);
    const aimedDiagonal = radius > 0.6 && toAxis > AXIS_SNAP_DEG;
    const quadrant = `${y >= 0 ? 'avant' : 'arrière'}-${x >= 0 ? 'droite' : 'gauche'}`;
    const base = { x, y, angle, radius, aimedDiagonal, quadrant };
    if (Math.abs(x) + Math.abs(y) < deadzone()) return { ...base, flip: false, diagonal: false, seen: 'double saut' };
    const dx = Math.abs(x / radius) < DODGE_AXIS_MIN ? 0 : x / radius;
    const dy = Math.abs(y / radius) < DODGE_AXIS_MIN ? 0 : y / radius;
    const lean = Math.atan2(Math.abs(dx), Math.abs(dy)) * 180 / Math.PI; // 0 = droit devant ou derrière, 45 = diagonale, 90 = côté
    const front = dy >= 0 ? 'avant' : 'arrière';
    const side = dx >= 0 ? 'droite' : 'gauche';
    let seen;
    if (lean < EIGHTH_DEG) seen = front;
    else if (lean > 90 - EIGHTH_DEG) seen = `côté ${side === 'droite' ? 'droit' : 'gauche'}`;
    else seen = `${front}-${side}`;
    return { ...base, flip: true, seen, lean, front, side, diagonal: Math.abs(lean - 45) <= DIAGONAL_TOLERANCE_DEG };
  }

  function onPress(press) {
    if (ghost) for (const id of PadButtons.idsOf(press.mask)) ghost.presses.set(id, (ghost.presses.get(id) ?? 0) + 1);
    if (learning) {
      const id = PadButtons.idsOf(press.mask)[0];
      if (id) {
        const paddle = learning;
        learning = null;
        pad3d?.setLearning(null);
        call('padPaddle', paddle, id).then(() => {
          toast('ok', `${PadButtons.label(paddle)} envoie ${label(id)}.`);
          paintSelection();
        });
      }
    }
    const jump = PadButtons.BIT[jumpId()];
    if (press.mask & jump) {
      if (press.at - lastJump < FLIP_WINDOW_MS) {
        flips = [...flips, { ...press, ...classify(press) }].slice(-MAX_FLIPS);
        lastJump = 0;
        paintFlipText();
      } else {
        lastJump = press.at;
      }
    }
  }

  function paintFlipText() {
    const last = flips[flips.length - 1];
    if (!last) {
      flipInfo.replaceChildren(h('b', { text: 'Fais un flip manette en main' }), h('span', { class: 'faint', text: 'Saut, puis saut + direction. Le point montre où était ton stick au 2e saut.' }));
    } else {
      const angle = Math.round(last.angle);
      let detail;
      if (!last.flip) detail = `Stick pas assez poussé : ${fmt(Math.abs(last.x) + Math.abs(last.y))} pour ${fmt(deadzone())} demandés.`;
      else if (last.diagonal) detail = `Diagonale réussie, penchée de ${Math.round(last.lean)}° (stick à ${angle}°).`;
      else if (last.aimedDiagonal) {
        const fix = last.lean < 45 ? `plus à ${last.side}` : `plus vers l'${last.front}`;
        detail = `Penché de ${Math.round(last.lean)}°, une diagonale c'est 45°. Pousse ${fix} avant le 2e saut.`;
      } else detail = `Stick à ${angle}°.`;
      flipInfo.replaceChildren(h('b', { text: last.flip ? `Flip ${last.seen}` : 'Double saut' }), h('span', { class: 'faint', text: detail }));
    }
    const quadrants = ['avant-gauche', 'avant-droite', 'arrière-gauche', 'arrière-droite'];
    flipStats.replaceChildren(...quadrants.map((q) => {
      const tries = flips.filter((f) => f.aimedDiagonal && f.quadrant === q);
      const ok = tries.filter((f) => f.diagonal).length;
      const tone = tries.length === 0 ? '' : ok === tries.length ? 'on' : 'warn';
      return h('span', { class: `tag ${tone}`, text: `${q} ${tries.length ? `${ok}/${tries.length}` : '–'}` });
    }));
  }

  function drawFlips() {
    const c = flipCanvas;
    const size = c.clientWidth;
    if (!size) return;
    const dpr = window.devicePixelRatio || 1;
    if (c.width !== Math.round(size * dpr)) {
      c.width = Math.round(size * dpr);
      c.height = Math.round(size * dpr);
    }
    const g = c.getContext('2d');
    g.setTransform(dpr, 0, 0, dpr, 0, 0);
    g.clearRect(0, 0, size, size);
    const r = size / 2 - 10;
    const cx = size / 2;
    const cy = size / 2;
    const css = getComputedStyle(document.documentElement);
    const accent = css.getPropertyValue('--accent').trim() || '#7c8cff';
    const warn = css.getPropertyValue('--warn').trim() || '#ffc06b';
    const dz = deadzone();
    // secteurs où le flip part en diagonale
    g.fillStyle = accent;
    g.globalAlpha = 0.1;
    for (const d of [45, 135, 225, 315]) {
      g.beginPath();
      g.moveTo(cx, cy);
      g.arc(cx, cy, r, -(d + DIAGONAL_TOLERANCE_DEG) * Math.PI / 180, -(d - DIAGONAL_TOLERANCE_DEG) * Math.PI / 180);
      g.closePath();
      g.fill();
    }
    g.globalAlpha = 1;
    // losange |x| + |y| sous la zone morte d'esquive : double saut au lieu d'un flip
    const diamond = () => {
      g.beginPath();
      g.moveTo(cx, cy - dz * r);
      g.lineTo(cx + dz * r, cy);
      g.lineTo(cx, cy + dz * r);
      g.lineTo(cx - dz * r, cy);
      g.closePath();
    };
    g.fillStyle = 'rgba(255, 192, 107, 0.10)';
    diamond();
    g.fill();
    g.strokeStyle = 'rgba(255,255,255,0.16)';
    g.lineWidth = 1;
    g.beginPath();
    g.arc(cx, cy, r, 0, Math.PI * 2);
    g.moveTo(cx - r, cy);
    g.lineTo(cx + r, cy);
    g.moveTo(cx, cy - r);
    g.lineTo(cx, cy + r);
    g.stroke();
    g.strokeStyle = 'rgba(255, 192, 107, 0.45)';
    g.setLineDash([3, 4]);
    diamond();
    g.stroke();
    g.setLineDash([]);
    // trace du stick gauche
    g.strokeStyle = 'rgba(255,255,255,0.25)';
    g.lineWidth = 2;
    g.beginPath();
    trail.forEach(([x, y], i) => {
      const px = cx + x * r;
      const py = cy - y * r;
      if (i === 0) g.moveTo(px, py);
      else g.lineTo(px, py);
    });
    g.stroke();
    // flips
    flips.forEach((f, i) => {
      const latest = i === flips.length - 1;
      g.fillStyle = f.diagonal ? accent : f.aimedDiagonal ? warn : 'rgba(255,255,255,0.7)';
      g.globalAlpha = latest ? 1 : 0.35 + (i / flips.length) * 0.5;
      g.beginPath();
      g.arc(cx + Math.max(-1.05, Math.min(1.05, f.x)) * r, cy - Math.max(-1.05, Math.min(1.05, f.y)) * r, latest ? 6 : 4, 0, Math.PI * 2);
      g.fill();
      if (latest) {
        g.strokeStyle = g.fillStyle;
        g.lineWidth = 1.5;
        g.beginPath();
        g.arc(cx + f.x * r, cy - f.y * r, 11, 0, Math.PI * 2);
        g.stroke();
      }
    });
    g.globalAlpha = 1;
    // position actuelle
    if (live) {
      const x = axis(live.lx);
      const y = -axis(live.ly);
      g.fillStyle = '#ffffff';
      g.beginPath();
      g.arc(cx + x * r, cy - y * r, 4.5, 0, Math.PI * 2);
      g.fill();
    }
  }

  // ---------- direct ----------

  function onLive(state) {
    live = state;
    if (state.counters) counters = state.counters;
    if (!shownCounters && state.counters) shownCounters = [...state.counters];
    pad3d?.update(state);
    trail.push([axis(state.lx), -axis(state.ly)]);
    if (trail.length > TRAIL) trail.shift();
    if (ghost) {
      ghost.drift.l = Math.max(ghost.drift.l, Math.hypot(axis(state.lx), axis(state.ly)));
      ghost.drift.r = Math.max(ghost.drift.r, Math.hypot(axis(state.rx), axis(state.ry)));
    }
    if (visible) {
      drawFlips();
      if (selected && !PadButtons.PADDLES.includes(selected)) paintSelectionLight();
    }
  }

  // Mise à jour légère (sans reconstruire la carte) pendant qu'on appuie.
  function paintSelectionLight() {
    const tag = selBox.querySelector('.sel-title-row .tag');
    const sub = selBox.querySelector('.sel-sub');
    if (!tag || !live) return;
    const pressed = (live.mask & PadButtons.BIT[selected]) !== 0;
    tag.textContent = pressed ? 'Appuyée' : 'Relâchée';
    tag.className = `tag ${pressed ? 'accent' : ''}`;
    if (sub && shownCounters) {
      const i = IDS.indexOf(selected);
      const n = counters[i] - shownCounters[i];
      sub.textContent = `${n} appui${n > 1 ? 's' : ''} depuis que la page est ouverte`;
    }
  }

  // ---------- construction ----------

  function build(root) {
    const refreshBtn = UI.button('', { iconName: 'refresh', title: 'Chercher la manette', onClick: () => call('padRefresh') });
    head = UI.head('Manette', '', refreshBtn);
    bannerBox = h('div');

    stageBox = h('div', { class: 'pad-stage' });
    chip = h('span', { class: 'pad-chip' });
    viewSeg = UI.seg([{ value: 'front', label: 'Dessus' }, { value: 'back', label: 'Dessous' }], 'front', (v) => setView(v));
    stageBox.append(
      h('div', { class: 'pad-overlay top' }, chip),
      h('div', { class: 'pad-overlay bottom' }, viewSeg, h('span', { class: 'pad-hint', text: 'Glisse pour tourner · double-clic pour recentrer' })));

    selBox = h('div', { class: 'sel-box' });
    filterSwitch = UI.switch({ on: false, big: true, onChange: (on) => call('padFilter', on) });
    filterLine = h('span');
    filterError = h('div', { class: 'warn-box', hidden: true });
    outputSeg = UI.seg([{ value: 'xbox', label: 'Xbox' }, { value: 'ps', label: 'PlayStation' }], 'xbox', (v) => call('padOutput', v));
    offChips = h('div', { class: 'chips' });
    needs = h('div');

    ghostBtn = UI.button('Lancer le test', { kind: 'primary', small: true, iconName: 'clock', onClick: startGhost });
    ghostBar = h('div', { class: 'ghost-bar' }, h('i'));
    ghostResult = h('div', { class: 'list' });

    flipCanvas = h('canvas', { class: 'flip-canvas' });
    flipInfo = h('div', { class: 'flip-info' });
    flipStats = h('div', { class: 'chips' });
    dzSlider = UI.slider({
      name: 'Zone morte d\'esquive', note: 'comme dans le jeu : en dessous, double saut', min: 0.1, max: 0.9, step: 0.05, value: deadzone(), format: fmt,
      onInput: (v) => { localStorage.setItem('flipDeadzone', String(v)); flips = flips.map((f) => ({ ...f, ...classify(f) })); paintFlipText(); drawFlips(); },
    });
    jumpSelect = UI.select(['cross', 'circle', 'square', 'triangle', 'l1', 'r1'].map((id) => ({ value: id, label: PadButtons.label(id) })), jumpId(), (v) => { localStorage.setItem('flipJump', v); });

    const filterHead = h('div', { class: 'filter-head' },
      h('div', { class: 'label' }, h('b', { text: 'Couper les touches en jeu' }), filterLine),
      filterSwitch);

    root.append(head, bannerBox,
      h('div', { class: 'grid' },
        h('section', { class: 'card pad-card' }, stageBox),
        h('div', { class: 'stack' },
          UI.card('Touche choisie', { icon: 'gamepad' }, selBox),
          UI.card('Filtre', { icon: 'shield', hint: 'Ctrl + Alt + M pour l\'allumer ou l\'éteindre' },
            filterHead, filterError,
            h('div', { class: 'section-label', text: 'Le jeu voit' }), outputSeg,
            h('div', { class: 'section-label', text: 'Touches coupées' }), offChips,
            h('div', { class: 'section-label', text: 'Ce qu\'il faut' }), needs,
            h('p', { class: 'note', text: 'Ajoute environ 1 ms. Les vibrations ne passent pas tant que le filtre est allumé.' })))),
      h('div', { class: 'grid even pad-tools' },
        UI.card('Touches fantômes', { icon: 'alert', hint: `${GHOST_SECONDS} secondes sans rien toucher : ce qui s'allume part tout seul.` }, h('div', { class: 'ghost-top' }, ghostBar, ghostBtn), ghostResult),
        UI.card('Testeur de flips', { icon: 'compare', hint: 'Où était ton stick au 2e saut, et ce que le jeu en a compris.' },
          h('div', { class: 'flip-wrap' }, flipCanvas, h('div', { class: 'flip-side' }, flipInfo, flipStats)),
          dzSlider,
          UI.row('Touche de saut', null, jumpSelect))));

    App.api.onPad(onLive);
    App.api.onPadPress(onPress);
    paintSelection();
    paintFlipText();
    ghostResult.append(h('div', { class: 'faint', text: 'Pour trouver une touche qui part toute seule (palette abîmée, faux contact).' }));
  }

  function update(state) {
    const p = state.pad;
    const lay = layout();
    pad3d?.setLayout(lay);
    pad3d?.setDisabled(state.settings.pad.disabled);
    pad3d?.setPaddles(state.settings.pad.paddles);
    const accent = getComputedStyle(document.documentElement).getPropertyValue('--accent').trim();
    if (accent) pad3d?.setAccent(accent);

    let name = 'Aucune manette branchée';
    if (p.pad) name = `${p.pad.name} · ${p.pad.connection === 'bluetooth' ? 'Bluetooth' : 'USB'}${live?.battery != null && p.pad.connection === 'bluetooth' ? ` · ${live.battery} %` : ''}`;
    else if (p.xinput) name = 'Manette Xbox (XInput)';
    else if (p.cloaked) name = 'Manette cachée par HidHide';
    head.setSubtitle(p.pad || p.xinput ? `${name} · clique une touche pour la couper`
      : p.cloaked ? 'Branchée, mais cachée à Prisme par HidHide' : 'Branche ta manette (USB ou Bluetooth)');
    chip.replaceChildren(h('span', { class: `dot ${p.pad || p.xinput ? 'on' : ''}` }), name);

    bannerBox.replaceChildren();
    if (p.cloaked) {
      bannerBox.append(h('div', { class: 'banner' }, h('span', { html: Icons.svg('shield') }), h('b', { text: 'Cachée par HidHide' }),
        h('span', { class: 'faint', text: 'Ta manette est branchée, mais Prisme n\'est pas dans les applis de HidHide. Les jeux, eux, restent sans la voir.' }),
        UI.button('Autoriser Prisme', { kind: 'primary', small: true, onClick: () => call('padAllowHidhide') })));
    }
    if (state.settings.pad.filter && p.filter.running && state.settings.pad.disabled.length) {
      bannerBox.append(h('div', { class: 'banner' }, h('span', { html: Icons.svg('shield') }), h('b', { text: 'Filtre actif' }),
        h('span', { class: 'faint', text: `Coupé en jeu : ${state.settings.pad.disabled.map(label).join(', ')}.` })));
    }
    paintFilter(state);
    paintSelection();
  }

  function onShow() {
    visible = true;
    shownCounters = null;
    call('padWatch', true);
    show3d();
    drawFlips();
  }

  function onHide() {
    visible = false;
    pad3d?.stop();
    release3dTimer = setTimeout(release3d, RELEASE_3D_MS);
    call('padWatch', false);
  }

  // La 3D s'arrête quand la fenêtre est cachée ou réduite.
  // La lecture de la manette aussi : Prisme ne la lit pas pour rien quand on ne regarde pas.
  document.addEventListener('visibilitychange', () => {
    if (!visible) return;
    if (document.hidden) {
      pad3d?.stop();
      call('padWatch', false);
    } else {
      pad3d?.start();
      call('padWatch', true);
    }
  });

  registerPage({ id: 'manette', title: 'Manette', icon: 'gamepad', group: 'perf', build, update, onShow, onHide, isOn: (st) => st.settings.pad.filter && st.pad.filter.running });
})();
