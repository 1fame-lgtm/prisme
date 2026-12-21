'use strict';

// Page HUD : performance, musique en cours (avec paroles) et entrées clavier / manette, par-dessus le jeu.
// Les clics traversent les HUD ; « Déplacer les HUD » permet de les glisser et de les agrandir.

(function () {
  const SAMPLE_STATS = { cpu: 23, gpu: 61, ramUsed: 7.9 * 2 ** 30, ramTotal: 32 * 2 ** 30, ping: 18, download: 1.4 * 1048576, history: { cpu: [20, 24, 22, 30, 26, 23, 28, 25, 23], gpu: [55, 58, 62, 64, 60, 61, 63, 59, 61], ping: [] } };
  const SAMPLE_MEDIA = {
    track: { key: 'demo', title: 'Morceau en cours', artist: 'Ton lecteur de musique', playing: true, position: 42, duration: 187, at: Date.now() },
    cover: null,
    lyrics: { lines: [{ t: 0, text: 'Les paroles défilent ici,' }, { t: 1e6, text: 'en rythme avec la chanson' }] },
  };
  const METRICS = [['cpu', 'CPU'], ['gpu', 'GPU'], ['ram', 'RAM'], ['ping', 'Ping'], ['download', 'Débit'], ['graph', 'Graphe']];

  const cards = {};
  let editBtn;
  let exclusive;
  let liveStats = null;
  let capture = null; // { kind:'replace'|'add', index, chip }

  const theme = () => App.state.settings.theme;
  const cfgOf = (kind) => App.state.settings.hud[kind];
  const saveHud = (kind, patch) => save({ hud: { [kind]: patch } });

  function previewBox(widgetFactory) {
    const box = h('div', { class: 'hud-stage' });
    const root = h('div');
    box.append(root);
    const widget = widgetFactory(root);
    // L'aperçu rétrécit le HUD s'il est plus large que la carte (la vraie taille reste celle réglée).
    let wanted = 1;
    const fit = () => {
      if (!box.clientWidth) return;
      const room = box.clientWidth - 32;
      root.style.zoom = Math.min(wanted, room / Math.max(1, root.offsetWidth));
    };
    new ResizeObserver(fit).observe(box);
    const update = widget.update.bind(widget);
    widget.update = (cfg, ...rest) => {
      wanted = cfg.scale;
      update(cfg, ...rest);
      fit();
    };
    return { box, widget };
  }

  const ANCHORS = [
    { value: 'auto', label: 'Par défaut' },
    { value: 'tl', label: 'En haut à gauche' }, { value: 'tc', label: 'En haut au centre' }, { value: 'tr', label: 'En haut à droite' },
    { value: 'bl', label: 'En bas à gauche' }, { value: 'bc', label: 'En bas au centre' }, { value: 'br', label: 'En bas à droite' },
    { value: 'free', label: 'Glissé à la souris' },
  ];

  function commonControls(kind) {
    // Un coin choisi ici remplace la place glissée à la souris (x, y effacés).
    const anchor = UI.select(ANCHORS, 'auto', (v) => { if (v !== 'free') saveHud(kind, { anchor: v, x: null, y: null }); });
    const freeOption = anchor.querySelector('option[value="free"]');
    const opacity = UI.slider({ name: 'Opacité du fond', min: 0.2, max: 1, step: 0.02, value: 0.86, format: (v) => `${Math.round(v * 100)} %`, onInput: throttle((v) => saveHud(kind, { opacity: v }), 80) });
    const scale = UI.slider({ name: 'Taille', min: 0.5, max: 2.5, step: 0.05, value: 1, format: (v) => `${Math.round(v * 100)} %`, onInput: throttle((v) => saveHud(kind, { scale: v }), 80) });
    const monitorWrap = h('div', { class: 'grow', style: { display: 'flex', justifyContent: 'flex-end' } });
    let monitorKey = '';
    return {
      el: h('div', {}, opacity, scale, UI.row('Écran', null, monitorWrap),
        UI.row('Position', 'Ou glisse-le avec Ctrl + Alt + E', anchor)),
      update(cfg) {
        const free = cfg.x != null && cfg.y != null;
        freeOption.hidden = !free;
        anchor.set(free ? 'free' : cfg.anchor ?? 'auto');
        opacity.set(cfg.opacity);
        scale.set(cfg.scale);
        const key = App.state.monitors.map((m) => m.id).join('|');
        if (key !== monitorKey) {
          monitorKey = key;
          // Changer d'écran replace le HUD à sa place par défaut sur ce nouvel écran.
          monitorWrap.replaceChildren(UI.select(monitorOptions(), cfg.monitor ?? selectedMonitor()?.id, (id) => saveHud(kind, { monitor: id, x: null, y: null })));
        }
        monitorWrap.firstChild?.set?.(cfg.monitor ?? selectedMonitor()?.id);
      },
    };
  }

  function card(kind, title, iconName, hint, widgetFactory, options) {
    const toggle = UI.switch({ onChange: (on) => call('overlayEnable', kind, on) });
    const { box, widget } = previewBox(widgetFactory);
    const common = commonControls(kind);
    const el = UI.card(title, { icon: iconName, hint, actions: [toggle] }, box, options.el, h('div', { class: 'divider' }), common.el, options.note ?? null);
    el.dataset.card = kind;
    cards[kind] = { toggle, widget, common, options, el };
    return el;
  }

  // ---------- performance ----------

  function perfOptions() {
    const chips = h('div', { class: 'chips' });
    const buttons = {};
    for (const [key, label] of METRICS) {
      buttons[key] = h('button', { class: 'chip', text: label, onclick: () => saveHud('perf', { metrics: { [key]: !cfgOf('perf').metrics[key] } }) });
      chips.append(buttons[key]);
    }
    const layout = UI.seg([{ value: 'ligne', label: 'Ligne' }, { value: 'carte', label: 'Carte' }], 'ligne', (v) => saveHud('perf', { layout: v }));
    const host = h('input', { class: 'field mono', style: { width: '150px' }, spellcheck: 'false' });
    host.addEventListener('change', () => save({ hud: { pingHost: host.value.trim() } }));
    return {
      el: h('div', {}, h('div', { class: 'section-label', text: 'Mesures' }), chips,
        h('div', { class: 'row', style: { marginTop: '14px' } }, h('div', { class: 'label' }, h('b', { text: 'Disposition' })), layout),
        UI.row('Ping vers', 'Adresse à joindre (un serveur proche de ton jeu donne la vraie latence).', host)),
      note: h('p', { class: 'note', html: 'Les <b>FPS</b> ne sont pas dans Prisme : Windows ne les donne qu\'aux applis lancées en administrateur. Utilise le compteur de ton jeu (Rocket League : Réglages > Interface > Statistiques de performance).' }),
      update(cfg) {
        for (const [key] of METRICS) buttons[key].classList.toggle('active', cfg.metrics[key]);
        layout.set(cfg.layout);
        if (document.activeElement !== host) host.value = App.state.settings.hud.pingHost;
      },
    };
  }

  // ---------- musique ----------

  function musicOptions() {
    const lyrics = UI.switch({ onChange: (on) => saveHud('music', { lyrics: on }) });
    return {
      el: h('div', {}, UI.row('Paroles synchronisées', 'Trouvées sur LRCLIB (base libre) à partir du titre et de l\'artiste.', lyrics)),
      note: h('p', { class: 'note', text: 'Marche avec Spotify, Apple Music, Deezer, YouTube Music dans le navigateur et tout lecteur qui s\'affiche dans les contrôles multimédias de Windows.' }),
      update(cfg) {
        lyrics.set(cfg.lyrics);
      },
    };
  }

  // ---------- entrées ----------

  function stopCapture() {
    if (!capture) return;
    capture.chip.classList.remove('capturing');
    window.removeEventListener('keydown', onCaptureKey, true);
    window.removeEventListener('mousedown', onCaptureMouse, true);
    capture = null;
    renderKeyChips();
  }

  function commitKey(code) {
    const keys = cfgOf('keys').keys.slice();
    const { kind, index } = capture;
    stopCapture();
    if (!Keys.isKnown(code)) {
      toast('error', 'Cette touche ne peut pas être suivie.');
      return;
    }
    if (keys.includes(code) && keys[index] !== code) {
      toast('info', `${Keys.label(code)} est déjà dans la liste.`);
      return;
    }
    if (kind === 'add') keys.push(code);
    else keys[index] = code;
    saveHud('keys', { keys });
  }

  function onCaptureKey(event) {
    event.preventDefault();
    event.stopPropagation();
    if (event.code === 'Escape') {
      stopCapture();
      return;
    }
    commitKey(event.code);
  }

  function onCaptureMouse(event) {
    event.preventDefault();
    event.stopPropagation();
    commitKey(`Mouse${event.button}`);
  }

  function startCapture(kind, index, chip) {
    stopCapture();
    capture = { kind, index, chip };
    chip.classList.add('capturing');
    chip.querySelector('.key-name').textContent = 'Appuie…';
    window.addEventListener('keydown', onCaptureKey, true);
    setTimeout(() => window.addEventListener('mousedown', onCaptureMouse, true), 0);
  }

  let keyChips;
  function renderKeyChips() {
    if (!keyChips || !App.state) return;
    const keys = cfgOf('keys').keys;
    keyChips.replaceChildren();
    keys.forEach((code, index) => {
      const chip = h('div', { class: 'chip key-chip', title: 'Clique puis appuie sur la touche (ou le bouton de la souris)' },
        h('span', { class: 'key-name', text: Keys.label(code) }),
        keys.length > 1 ? h('button', { class: 'key-x', title: 'Retirer', html: Icons.svg('close', 'icon sm'), onclick: (e) => { e.stopPropagation(); saveHud('keys', { keys: keys.filter((_, i) => i !== index) }); } }) : null);
      chip.addEventListener('click', () => startCapture('replace', index, chip));
      keyChips.append(chip);
    });
    if (keys.length < 16) {
      const add = h('div', { class: 'chip key-chip add', title: 'Ajouter une touche' }, h('span', { class: 'key-name', html: Icons.svg('plus', 'icon sm') }));
      add.addEventListener('click', () => startCapture('add', keys.length, add));
      keyChips.append(add);
    }
  }

  function keysOptions() {
    const mode = UI.seg([{ value: 'clavier', label: 'Clavier et souris' }, { value: 'manette', label: 'Manette' }], 'clavier', (v) => saveHud('keys', { mode: v }), { full: true });
    keyChips = h('div', { class: 'chips' });
    const keyBlock = h('div', {}, h('div', { class: 'section-label', text: 'Touches affichées' }), keyChips);
    const style = UI.seg([{ value: 'auto', label: 'Auto' }, { value: 'ps', label: 'PS' }, { value: 'xbox', label: 'Xbox' }], 'auto', (v) => saveHud('keys', { style: v }), { full: true });
    const obs = UI.switch({ onChange: (on) => saveHud('keys', { capture: on }) });
    const cloaked = UI.row('Cachée par HidHide', 'Prisme ne voit pas ta manette', UI.button('Autoriser', { kind: 'primary', small: true, onClick: () => call('padAllowHidhide') }));
    const padBlock = h('div', { class: 'pad-opts' }, cloaked,
      h('div', { class: 'section-label', text: 'Dessin' }), style,
      UI.row('Fenêtre pour OBS', 'Fond vert, elle peut rester derrière le jeu', obs),
      h('p', { class: 'note', text: 'Xbox, DualShock 4 et DualSense. Pour tes clips : Medal et OBS en capture de jeu n\'enregistrent que le jeu. Dans Medal, passe en capture d\'écran. Dans OBS, ajoute une capture de fenêtre « Prisme · Manette (capture) » et un filtre d\'incrustation vert.' }));
    let lastKeys = '';
    return {
      el: h('div', {}, mode, keyBlock, padBlock),
      update(cfg) {
        mode.set(cfg.mode);
        keyBlock.hidden = cfg.mode !== 'clavier';
        padBlock.hidden = cfg.mode !== 'manette';
        cloaked.hidden = !App.state.pad?.cloaked;
        style.set(cfg.style ?? 'auto');
        obs.set(Boolean(cfg.capture));
        const key = cfg.keys.join(',');
        if (key !== lastKeys && !capture) {
          lastKeys = key;
          renderKeyChips();
        }
      },
    };
  }

  // Aperçu des entrées : touches en HTML ; en mode manette, l'image que dessine Prisme pour l'overlay.
  function inputsPreview(root) {
    const keysRoot = h('div');
    const padRoot = h('div');
    root.append(keysRoot, padRoot);
    const keys = Widgets.keys(keysRoot);
    const img = h('img', { class: 'pad-preview', alt: 'Aperçu de la manette' });
    padRoot.append(img);
    let padKey = '';
    return {
      update(cfg, themeCfg, labels) {
        const pad = cfg.mode === 'manette';
        keysRoot.hidden = pad;
        padRoot.hidden = !pad;
        if (!pad) {
          keys.update(cfg, themeCfg, labels);
          return;
        }
        const next = JSON.stringify([cfg.style, cfg.opacity, themeCfg]);
        if (next === padKey || !App.api.hudPadPreview) return;
        padKey = next;
        App.api.hudPadPreview().then((r) => {
          if (!r.ok || !r.value) return;
          img.src = r.value.url;
          img.style.width = `${r.value.w}px`;
        }, () => {});
      },
      input(state) { keys.input(state); },
    };
  }

  function build(root) {
    editBtn = UI.button('Déplacer les HUD', { iconName: 'move', onClick: () => call('hudEdit', !App.state.hudEditing) });
    exclusive = UI.exclusiveBanner();
    root.append(UI.head('HUD', 'Tes infos par-dessus le jeu. Les clics passent au travers.', editBtn), exclusive.el,
      h('div', { class: 'grid even hud-grid' },
        card('perf', 'Performance', 'cpu', 'CPU, GPU, RAM, ping, débit', Widgets.perf, perfOptions()),
        card('music', 'Musique', 'music', 'Titre, pochette et paroles', Widgets.music, musicOptions()),
        card('keys', 'Entrées', 'keyboard', 'Touches ou manette en direct', inputsPreview, keysOptions())));
    App.listeners.push((stats) => {
      liveStats = stats;
      if (App.current === 'hud') cards.perf.widget.update(cfgOf('perf'), theme(), stats);
    });
  }

  function update(state) {
    const hud = state.settings.hud;
    for (const kind of ['perf', 'music', 'keys']) {
      const c = cards[kind];
      const cfg = { ...hud[kind], scale: 1 };
      c.toggle.set(hud[kind].enabled);
      c.options.update(hud[kind]);
      c.common.update(hud[kind]);
      if (kind === 'perf') c.widget.update(cfg, state.settings.theme, liveStats ?? SAMPLE_STATS);
      if (kind === 'music') c.widget.update(cfg, state.settings.theme, { ...SAMPLE_MEDIA, track: { ...SAMPLE_MEDIA.track, at: Date.now(), playing: false } });
      if (kind === 'keys') {
        c.widget.update(cfg, state.settings.theme, Object.fromEntries(hud.keys.keys.map((k) => [k, Keys.label(k)])));
        if (cfg.mode === 'clavier') c.widget.input({ mode: 'clavier', down: hud.keys.keys.slice(0, 1) });
      }
    }
    exclusive.update(state);
    editBtn.classList.toggle('soft', state.hudEditing);
    editBtn.querySelector('span').textContent = state.hudEditing ? 'Terminer le placement' : 'Déplacer les HUD';
  }

  registerPage({ id: 'hud', title: 'HUD', icon: 'hud', group: 'jeu', build, update, isOn: (st) => ['perf', 'music', 'keys'].some((k) => st.settings.hud[k].enabled) });
})();
