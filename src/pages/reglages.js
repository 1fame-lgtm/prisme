'use strict';

// Page Réglages : raccourcis clavier (marchent aussi en jeu), démarrage, zone de notification,
// mises à jour, à propos.

(function () {
  const HOTKEYS = [
    ['color', 'Couleurs', 'Allume ou coupe les couleurs.'],
    ['crosshair', 'Viseur', 'Affiche ou cache le viseur.'],
    ['stretch', 'Résolution étirée', 'Passe en étiré, ou revient à la normale.'],
    ['hud', 'HUD', 'Affiche ou cache tous les HUD.'],
    ['hudEdit', 'Déplacer les HUD', 'Les HUD deviennent déplaçables à la souris.'],
    ['pad', 'Filtre manette', 'Coupe ou rend les touches désactivées dans les jeux.'],
  ];

  // event.code -> nom de touche Electron
  function keyName(code) {
    if (/^Key[A-Z]$/.test(code)) return code.slice(3);
    if (/^Digit\d$/.test(code)) return code.slice(5);
    if (/^F\d{1,2}$/.test(code)) return code;
    if (/^Numpad\d$/.test(code)) return `num${code.slice(6)}`;
    const named = {
      Space: 'Space', Tab: 'Tab', Enter: 'Enter', Insert: 'Insert', Home: 'Home', End: 'End', PageUp: 'PageUp', PageDown: 'PageDown',
      ArrowUp: 'Up', ArrowDown: 'Down', ArrowLeft: 'Left', ArrowRight: 'Right', Minus: '-', Equal: '=', Comma: ',', Period: '.',
      Slash: '/', Semicolon: ';', Quote: "'", BracketLeft: '[', BracketRight: ']', Backslash: '\\', Backquote: '`',
      NumpadAdd: 'numadd', NumpadSubtract: 'numsub', NumpadMultiply: 'nummult', NumpadDivide: 'numdiv', NumpadDecimal: 'numdec', Pause: 'Pause', ScrollLock: 'Scrolllock',
    };
    return named[code] ?? null;
  }

  const LABELS = { Control: 'Ctrl', Alt: 'Alt', Shift: 'Maj', Super: 'Win', Space: 'Espace', Up: 'Haut', Down: 'Bas', Left: 'Gauche', Right: 'Droite', Enter: 'Entrée', PageUp: 'Page haut', PageDown: 'Page bas', Home: 'Début', End: 'Fin', Insert: 'Inser' };
  const pretty = (accelerator) => (accelerator ? accelerator.split('+').map((k) => LABELS[k] ?? k.replace(/^num/, 'Pavé ')).join(' + ') : 'Aucun');

  let capture = null; // { name, el }
  const rows = new Map();
  let switches = {};
  let updateText;
  let updateBtn;
  let installBtn;

  function stopCapture() {
    if (!capture) return;
    capture.el.classList.remove('capturing');
    window.removeEventListener('keydown', onKey, true);
    App.api.captureHotkey(false);
    capture = null;
    update(App.state);
  }

  function onKey(event) {
    event.preventDefault();
    event.stopPropagation();
    if (event.code === 'Escape') return stopCapture();
    const { name } = capture;
    if (event.code === 'Backspace' || event.code === 'Delete') {
      stopCapture();
      save({ hotkeys: { [name]: '' } });
      return undefined;
    }
    const key = keyName(event.code);
    if (!key) return undefined; // touche de modification seule : on attend la suite
    const mods = [event.ctrlKey && 'Control', event.altKey && 'Alt', event.shiftKey && 'Shift', event.metaKey && 'Super'].filter(Boolean);
    if (mods.length === 0 && !/^F\d/.test(key)) {
      capture.el.querySelector('.hotkey-text').textContent = 'Ajoute Ctrl, Alt ou Maj';
      return undefined;
    }
    const accelerator = [...mods, key].join('+');
    const taken = Object.entries(App.state.settings.hotkeys).find(([other, value]) => other !== name && value === accelerator);
    stopCapture();
    if (taken) {
      toast('error', `${pretty(accelerator)} sert déjà pour « ${HOTKEYS.find(([n]) => n === taken[0])[1]} ».`);
      return undefined;
    }
    save({ hotkeys: { [name]: accelerator } });
    return undefined;
  }

  function startCapture(name, el) {
    if (capture) stopCapture();
    capture = { name, el };
    el.classList.add('capturing');
    el.querySelector('.hotkey-text').textContent = 'Appuie sur les touches…';
    App.api.captureHotkey(true);
    window.addEventListener('keydown', onKey, true);
  }

  function hotkeyRow([name, title, detail]) {
    const button = h('button', { class: 'hotkey', title: 'Cliquer puis appuyer sur les touches. Échap : annuler, Retour : effacer.' },
      h('span', { class: 'hotkey-text' }));
    button.addEventListener('click', () => (capture?.name === name ? stopCapture() : startCapture(name, button)));
    button.addEventListener('blur', () => { if (capture?.name === name) stopCapture(); });
    const error = h('span', { class: 'hotkey-error' });
    const row = h('div', { class: 'row' },
      h('div', { class: 'label' }, h('b', { text: title }), h('span', { text: detail }), error),
      button);
    rows.set(name, { button, error });
    return row;
  }

  function updateStatus(u) {
    switch (u.status) {
      case 'dev': return 'Les mises à jour marchent dans l\'appli installée.';
      case 'checking': return 'Recherche d\'une nouvelle version…';
      case 'downloading': return `Téléchargement de la version ${u.version}…`;
      case 'latest': return 'Prisme est à jour.';
      case 'ready': return `La version ${u.version} est prête.`;
      case 'error': return `Pas pu vérifier : ${u.error}`;
      default: return 'Prisme vérifie tout seul au démarrage, puis toutes les 4 heures.';
    }
  }

  function build(root) {
    const app = (key) => UI.switch({ on: false, onChange: (on) => save({ app: { [key]: on } }) });
    switches = { launchAtLogin: app('launchAtLogin'), closeToTray: app('closeToTray'), autoUpdate: app('autoUpdate') };
    updateText = h('span');
    updateBtn = UI.button('Chercher', { iconName: 'refresh', small: true, onClick: () => call('checkUpdate') });
    installBtn = UI.button('Redémarrer et installer', { kind: 'primary', small: true, iconName: 'download', onClick: () => call('installUpdate') });
    const lyricsLink = h('a', { href: '#', text: 'LRCLIB', onclick: (e) => { e.preventDefault(); call('openExternal', 'https://lrclib.net/'); } });
    root.append(UI.head('Réglages', 'Raccourcis, démarrage et mises à jour.'),
      h('div', { class: 'grid' },
        UI.card('Raccourcis clavier', { icon: 'hotkey', hint: 'Ils marchent partout, même en jeu. Clique sur un raccourci pour le changer.' },
          ...HOTKEYS.map(hotkeyRow)),
        h('div', { class: 'stack' },
          UI.card('Démarrage', { icon: 'power' },
            UI.row('Lancer avec Windows', 'Prisme démarre caché dans la zone de notification.', switches.launchAtLogin),
            UI.row('La croix garde Prisme ouvert', 'Les couleurs, le viseur et les HUD restent actifs.', switches.closeToTray)),
          UI.card('Mises à jour', { icon: 'download' },
            UI.row('Mettre à jour tout seul', 'Télécharge en arrière-plan, installe à la fermeture.', switches.autoUpdate),
            h('div', { class: 'row' }, h('div', { class: 'label' }, h('b', { id: 'versionLine' }), updateText), installBtn, updateBtn)),
          UI.card('À propos', { icon: 'info' },
            h('p', { class: 'note', html: 'Prisme marche sans droits admin. La résolution étirée et les couleurs reviennent comme avant quand Prisme se ferme. Les réglages Windows de l\'Optimiseur s\'annulent depuis sa page.' }),
            h('p', { class: 'note' }, 'Paroles synchronisées : ', lyricsLink, '. Aucune donnée personnelle n\'est envoyée.')))));
  }

  function update(state) {
    const s = state.settings;
    for (const [key, sw] of Object.entries(switches)) sw.set(s.app[key]);
    for (const [name, { button, error }] of rows) {
      if (capture?.name !== name) button.querySelector('.hotkey-text').textContent = pretty(s.hotkeys[name]);
      button.classList.toggle('empty', !s.hotkeys[name]);
      error.textContent = state.hotkeyErrors[name] ?? '';
      error.hidden = !state.hotkeyErrors[name];
    }
    const u = state.update;
    document.getElementById('versionLine').textContent = `Prisme ${state.version}`;
    updateText.textContent = updateStatus(u);
    installBtn.hidden = u.status !== 'ready';
    updateBtn.hidden = u.status === 'dev' || u.status === 'ready';
    updateBtn.disabled = u.status === 'checking' || u.status === 'downloading';
  }

  registerPage({ id: 'reglages', title: 'Réglages', icon: 'reglages', group: 'bas', build, update });
})();
