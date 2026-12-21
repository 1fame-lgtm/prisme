'use strict';

// Page Optimiseur : Indice Prisme sur 100 et « Tout optimiser » étape par
// étape, réglages Windows (sans droits admin, chacun s'annule), latence moteur des jeux, nettoyage
// avec total libéré, RAM Boost protégé, bouclier de démarrage et bilan de la semaine.

(function () {
  const DAY_NAMES = ['dim.', 'lun.', 'mar.', 'mer.', 'jeu.', 'ven.', 'sam.'];
  const RING = 2 * Math.PI * 52;

  let head;
  let ringValue;
  let ringArc;
  let ringLabel;
  let partsBox;
  let memLine;
  let tweaksBox;
  let engineBox;
  let cleanBox;
  let cleanTotal;
  let cleanBtn;
  let autoCleanSwitch;
  let ramBar;
  let ramText;
  let ramSwitch;
  let ramBtn;
  let shieldSwitch;
  let shieldBox;
  let startupBox;
  let weekBox;
  let allBtn;
  let undoAllBtn;
  let list = null; // { tweaks, startup }
  let overview = null;
  let loading = false;
  let running = false;

  async function reload() {
    if (loading) return;
    loading = true;
    const [l, o] = await Promise.all([call('optList'), call('optOverview')]);
    loading = false;
    if (l.ok) list = l.value;
    if (o.ok) overview = o.value;
    paint();
  }

  // ---------- Indice Prisme ----------

  function scoreWord(score) {
    if (score >= 85) return 'Au top';
    if (score >= 65) return 'Bien réglé';
    if (score >= 40) return 'À peaufiner';
    return 'À optimiser';
  }

  function paintScore() {
    if (!overview || running) return;
    const { score, parts } = overview.health;
    ringValue.textContent = String(score);
    ringArc.style.strokeDashoffset = String(RING * (1 - score / 100));
    ringLabel.textContent = scoreWord(score);
    partsBox.replaceChildren(...parts.map((p) => h('div', { class: 'score-part' },
      h('div', { class: 'score-part-top' }, h('span', { text: p.label }), h('b', { text: `${p.got}/${p.max}` })),
      h('div', { class: 'meter' }, h('i', { style: { width: `${(p.got / p.max) * 100}%` } })),
      p.detail ? h('span', { class: 'faint', text: p.detail }) : null)));
    const m = overview.memory;
    memLine.textContent = `Mémoire : ${formatBytes(m.available)} libres sur ${formatBytes(m.total)}`;
  }

  // « Tout optimiser » : chaque étape s'affiche puis se coche.
  async function optimizeAll() {
    if (running || !list) return;
    running = true;
    allBtn.disabled = true;
    const before = overview?.health.score ?? 0;
    const steps = [
      { title: 'Réglages conseillés', run: async () => {
        const todo = list.tweaks.filter((t) => t.recommended && t.available && !t.on);
        for (const t of todo) await call('optApply', t.id);
        return todo.length ? `${todo.length} réglage${todo.length > 1 ? 's' : ''}` : 'Déjà faits';
      } },
      { title: 'Nettoyage', run: async () => {
        const ids = Object.entries(App.state.settings.maintenance.targets).filter(([, on]) => on).map(([id]) => id);
        const r = await call('cleanRun', ids.length ? ids : ['temp', 'crash', 'wer']);
        return r.ok ? `${formatBytes(r.value.freed)} libérés` : 'Raté';
      } },
      { title: 'Mémoire vive', run: async () => {
        const r = await call('ramBoost');
        return r.ok ? `${formatBytes(r.value.freed)} rendus` : 'Raté';
      } },
    ];
    const rows = steps.map((s) => {
      const state = h('span', { class: 'step-state' });
      const result = h('span', { class: 'faint' });
      return { el: h('div', { class: 'step' }, state, h('b', { text: s.title }), result), state, result };
    });
    partsBox.replaceChildren(...rows.map((r) => r.el));
    ringLabel.textContent = 'Optimisation…';
    for (let i = 0; i < steps.length; i++) {
      rows[i].el.classList.add('doing');
      try {
        rows[i].result.textContent = await steps[i].run();
        rows[i].el.classList.replace('doing', 'done');
      } catch (error) {
        rows[i].result.textContent = error.message;
        rows[i].el.classList.replace('doing', 'failed');
      }
      rows[i].state.innerHTML = Icons.svg(rows[i].el.classList.contains('done') ? 'check' : 'close', 'icon xs');
    }
    running = false;
    allBtn.disabled = false;
    await reload();
    const after = overview?.health.score ?? before;
    toast('ok', after > before ? `Optimisé : ${before} → ${after} points.` : 'Tout est déjà optimisé.');
  }

  // ---------- listes ----------

  function paintTweaks() {
    const groups = new Map();
    for (const t of list.tweaks) {
      if (!groups.has(t.group)) groups.set(t.group, []);
      groups.get(t.group).push(t);
    }
    const children = [];
    for (const [group, items] of groups) {
      children.push(h('div', { class: 'section-label', text: group }));
      for (const t of items) {
        const sw = UI.switch({ on: t.on, onChange: async (on) => { await call(on ? 'optApply' : 'optUndo', t.id); reload(); } });
        if (!t.available) sw.disabled = true;
        // Déjà comme ça avant Prisme : rien à annuler, l'interrupteur ne fait que l'appliquer.
        if (t.on && !t.backedUp) sw.disabled = true;
        children.push(h('div', { class: 'list-item' },
          h('div', { class: 'label' },
            h('b', {}, t.title, t.recommended ? h('span', { class: 'tag accent', text: 'Conseillé' }) : null),
            h('span', { text: t.available ? (t.on && !t.backedUp ? `${t.detail} Déjà fait sur ce PC.` : t.detail) : 'Pas disponible sur ce PC.' })),
          sw));
      }
    }
    tweaksBox.replaceChildren(...children);
    const todo = list.tweaks.filter((t) => t.recommended && t.available && !t.on).length;
    const done = list.tweaks.filter((t) => t.on).length;
    head.setSubtitle(`${done} réglage${done > 1 ? 's' : ''} sur ${list.tweaks.length} actifs${todo ? ` · ${todo} conseillé${todo > 1 ? 's' : ''} à faire` : ''}`);
  }

  function paintEngine() {
    const games = overview?.engine ?? [];
    engineBox.replaceChildren(...(games.length ? games.map((g) => {
      const sw = UI.switch({ on: g.on, onChange: async (on) => {
        const r = await call(on ? 'engineApply' : 'engineUndo', g.id);
        if (r.ok) toast('ok', on ? `${g.name} : réglé, au prochain lancement.` : `${g.name} : remis comme avant.`);
        reload();
      } });
      if (g.on && !g.backedUp) sw.disabled = true;
      return h('div', { class: 'list-item' },
        h('div', { class: 'app-icon', html: Icons.svg('jeux', 'icon sm') }),
        h('div', { class: 'label' }, h('b', {}, g.name, h('span', { class: 'tag', text: g.engine })),
          h('span', { text: g.on && !g.backedUp ? 'Déjà réglé sur ce PC.' : g.on ? 'Une image d\'avance en moins.' : 'Le moteur garde une image d\'avance.' })),
        sw);
    }) : [h('div', { class: 'empty', text: 'Aucun jeu Unreal trouvé.' })]));
  }

  function paintClean() {
    if (!overview) return;
    const targets = App.state.settings.maintenance.targets;
    cleanBox.replaceChildren(...Object.entries(overview.targets).map(([id, t]) => {
      const sw = UI.switch({ on: targets[id], title: 'Inclure dans le nettoyage', onChange: (on) => save({ maintenance: { targets: { [id]: on } } }) });
      return h('div', { class: 'list-item' },
        h('div', { class: 'label' }, h('b', { text: t.title }), h('span', { text: t.detail })),
        h('span', { class: 'size', text: formatBytes(overview.junk[id]) }),
        sw);
    }));
    const chosen = Object.entries(targets).filter(([, on]) => on).reduce((sum, [id]) => sum + (overview.junk[id] ?? 0), 0);
    cleanTotal.textContent = formatBytes(chosen);
    cleanBtn.disabled = chosen === 0;
    const week = overview.week.cleaned;
    cleanTotal.nextSibling.textContent = week ? `à libérer · ${formatBytes(week)} déjà libérés cette semaine` : 'à libérer';
  }

  async function cleanNow() {
    cleanBtn.disabled = true;
    const ids = Object.entries(App.state.settings.maintenance.targets).filter(([, on]) => on).map(([id]) => id);
    const r = await call('cleanRun', ids);
    if (r.ok) toast('ok', `${formatBytes(r.value.freed)} libérés.${r.value.locked ? ` ${r.value.locked} fichier${r.value.locked > 1 ? 's' : ''} en cours d'utilisation laissé${r.value.locked > 1 ? 's' : ''}.` : ''}`);
    reload();
  }

  function paintRam() {
    if (!overview) return;
    const m = overview.memory;
    const used = m.total - m.available;
    ramBar.firstChild.style.width = `${(used / m.total) * 100}%`;
    ramText.textContent = `${formatBytes(used)} utilisés sur ${formatBytes(m.total)}`;
  }

  async function ramNow() {
    ramBtn.disabled = true;
    const r = await call('ramBoost');
    ramBtn.disabled = false;
    if (r.ok) toast('ok', `${formatBytes(r.value.freed)} de mémoire rendue par ${r.value.trimmed} programme${r.value.trimmed > 1 ? 's' : ''}.`);
    reload();
  }

  // Redessinée seulement si la liste ou les alertes changent (pas à chaque nouvel état reçu).
  let startupKey = '';
  function paintStartup() {
    const alerts = App.state.shield;
    const key = JSON.stringify([alerts.map((a) => a.key), list?.startup.map((a) => [a.key, a.name, a.enabled, a.editable])]);
    if (key === startupKey) return;
    startupKey = key;
    shieldBox.replaceChildren(...alerts.map((a) => h('div', { class: 'shield-alert' },
      h('span', { html: Icons.svg('shield', 'icon sm') }),
      h('div', { class: 'label' }, h('b', { text: a.name }), h('span', { class: 'faint', text: 's\'est ajouté au démarrage de Windows' })),
      a.editable ? UI.button('Couper', { small: true, kind: 'soft', onClick: async () => { await call('shieldAnswer', a.key, true); reload(); } }) : null,
      UI.button('Garder', { small: true, onClick: () => call('shieldAnswer', a.key, false) }))));
    if (!list) return;
    const fresh = new Set(alerts.map((a) => a.key));
    const apps = list.startup;
    startupBox.replaceChildren(...(apps.length ? apps.map((a) => {
      const img = h('img', { alt: '' });
      appIcon(a.exe).then((url) => {
        if (url) img.src = url;
        else img.replaceWith(h('span', { html: Icons.svg('power', 'icon sm'), style: { display: 'grid' } }));
      });
      const sw = UI.switch({ on: a.enabled, title: a.editable ? 'Lancer au démarrage de Windows' : 'Lancé pour tout le PC (droits admin)', onChange: async (on) => { await call('startupSet', a.key, on); reload(); } });
      if (!a.editable) sw.disabled = true;
      return h('div', { class: 'list-item' },
        h('div', { class: 'app-icon' }, img),
        h('div', { class: 'label' }, h('b', {}, a.name, fresh.has(a.key) ? h('span', { class: 'tag warn', text: 'Nouveau' }) : null),
          h('span', { text: a.editable ? (a.enabled ? 'Se lance avec Windows' : 'Coupé') : 'Pour tout le PC : droits admin' })),
        sw);
    }) : [h('div', { class: 'empty', text: 'Aucune appli ne se lance avec Windows.' })]));
  }

  function paintWeek() {
    if (!overview) return;
    const w = overview.week;
    const max = Math.max(3600, ...w.days.map((d) => d.seconds));
    const hours = (s) => (s >= 3600 ? `${(s / 3600).toFixed(1).replace('.', ',')} h` : `${Math.round(s / 60)} min`);
    const total = w.days.reduce((t, d) => t + d.seconds, 0);
    weekBox.replaceChildren(
      h('div', { class: 'week-bars' }, ...w.days.map((d) => h('div', { class: 'week-bar', title: `${hours(d.seconds)} de jeu` },
        h('div', { class: 'week-fill-wrap' }, h('i', { style: { height: `${Math.max(3, (d.seconds / max) * 100)}%` } })),
        h('span', { text: DAY_NAMES[new Date(`${d.day}T12:00:00`).getDay()] })))),
      h('div', { class: 'week-stats' },
        stat(hours(total), 'de jeu'),
        stat(formatBytes(w.cleaned), 'nettoyés'),
        stat(formatBytes(w.ram), 'de RAM rendue'),
        stat(String(w.boosts), w.boosts > 1 ? 'boosts' : 'boost'),
        stat(String(w.shield), w.shield > 1 ? 'ajouts repérés' : 'ajout repéré')));
  }

  const stat = (value, text) => h('div', { class: 'week-stat' }, h('b', { text: value }), h('span', { text }));

  function paint() {
    if (list) paintTweaks();
    paintScore();
    paintEngine();
    paintClean();
    paintRam();
    paintStartup();
    paintWeek();
    undoAllBtn.disabled = !App.state.optimizerBackup;
  }

  // ---------- construction ----------

  function build(root) {
    allBtn = UI.button('Tout optimiser', { kind: 'primary', iconName: 'sparkle', onClick: optimizeAll });
    undoAllBtn = UI.button('Tout annuler', { iconName: 'refresh', onClick: async () => { await call('optUndoAll'); toast('ok', 'Les réglages Windows sont revenus comme avant Prisme.'); reload(); } });
    head = UI.head('Optimiseur', '', undoAllBtn, allBtn);

    ringValue = h('b', { class: 'ring-value', text: '–' });
    ringLabel = h('span', { class: 'ring-label', text: 'Calcul…' });
    const svgNs = 'http://www.w3.org/2000/svg';
    const svg = document.createElementNS(svgNs, 'svg');
    svg.setAttribute('viewBox', '0 0 120 120');
    svg.setAttribute('class', 'ring-svg');
    svg.innerHTML = `<defs><linearGradient id="ringGrad" x1="0" y1="0" x2="1" y2="1"><stop offset="0" style="stop-color: var(--accent)"/><stop offset="1" style="stop-color: var(--accent-2)"/></linearGradient></defs>
      <circle cx="60" cy="60" r="52" class="ring-track"/><circle cx="60" cy="60" r="52" class="ring-arc" stroke-dasharray="${RING}" stroke-dashoffset="${RING}"/>`;
    ringArc = svg.querySelector('.ring-arc');
    partsBox = h('div', { class: 'score-parts' });
    memLine = h('span', { class: 'faint' });

    tweaksBox = h('div', { class: 'list' });
    engineBox = h('div', { class: 'list scroll-list' });
    cleanBox = h('div', { class: 'list' });
    cleanTotal = h('b', { class: 'big-value', text: '…' });
    cleanBtn = UI.button('Nettoyer', { iconName: 'trash', onClick: cleanNow });
    autoCleanSwitch = UI.switch({ on: false, onChange: (on) => save({ maintenance: { autoClean: on } }) });
    ramBar = h('div', { class: 'meter big' }, h('i'));
    ramText = h('span', { class: 'faint' });
    ramBtn = UI.button('Libérer la RAM', { iconName: 'ram', onClick: ramNow });
    ramSwitch = UI.switch({ on: false, onChange: (on) => save({ maintenance: { ramOnGame: on } }) });
    shieldSwitch = UI.switch({ on: true, title: 'Bouclier de démarrage', onChange: (on) => save({ maintenance: { shield: on } }) });
    shieldBox = h('div', { class: 'shield-list' });
    startupBox = h('div', { class: 'list scroll-list' });
    weekBox = h('div');

    root.append(head,
      h('div', { class: 'grid' },
        h('div', { class: 'stack' },
          h('section', { class: 'card score-card' },
            h('div', { class: 'ring' }, svg, h('div', { class: 'ring-text' }, ringValue, ringLabel)),
            h('div', { class: 'score-side' },
              h('div', { class: 'score-head' }, h('h2', { text: 'Indice Prisme' }), memLine),
              partsBox)),
          UI.card('Réglages Windows', { icon: 'optimiseur', hint: 'Sans droits admin. Chaque réglage garde la valeur d\'avant et s\'annule seul.' }, tweaksBox),
          UI.card('Latence dans les jeux', { icon: 'jeux', hint: 'Une ligne dans le fichier de config du jeu : le moteur ne garde plus une image d\'avance.' }, engineBox,
            h('p', { class: 'note', text: 'Réponse plus directe au stick, parfois quelques images par seconde en moins. S\'applique au prochain lancement du jeu ; Rocket League doit être fermé.' }))),
        h('div', { class: 'stack' },
          UI.card('Nettoyage', { icon: 'trash' },
            h('div', { class: 'row' }, h('div', { class: 'label' }, cleanTotal, h('span')), cleanBtn),
            h('div', { class: 'divider' }),
            cleanBox,
            h('div', { class: 'divider' }),
            UI.row('Nettoyage auto', 'Une fois par semaine, jamais pendant une partie.', autoCleanSwitch)),
          UI.card('RAM Boost', { icon: 'ram', hint: 'Les programmes de fond rendent la mémoire qu\'ils n\'utilisent pas.' },
            h('div', { class: 'ram-line' }, ramText, ramBtn), ramBar,
            UI.row('Avant chaque partie', 'Protection en jeu : le jeu, son anti-triche et le bureau ne sont jamais touchés.', ramSwitch)),
          UI.card('Au démarrage de Windows', { icon: 'power', hint: 'Bouclier : te prévient quand un programme s\'ajoute.', actions: [shieldSwitch] }, shieldBox, startupBox),
          UI.card('Ta semaine', { icon: 'clock', hint: 'Temps de jeu et ce que Prisme a fait ces 7 derniers jours.' }, weekBox))));
  }

  function update(state) {
    if (!undoAllBtn) return;
    undoAllBtn.disabled = !state.optimizerBackup;
    autoCleanSwitch.set(state.settings.maintenance.autoClean);
    ramSwitch.set(state.settings.maintenance.ramOnGame);
    shieldSwitch.set(state.settings.maintenance.shield);
    paintClean();
    paintStartup();
  }

  registerPage({
    id: 'optimiseur',
    title: 'Optimiseur',
    icon: 'optimiseur',
    group: 'perf',
    build,
    update,
    isOn: (st) => st.shield.length > 0,
    onShow: reload,
  });
})();
