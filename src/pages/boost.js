'use strict';

// Page Game Boost : ferme ce qui tourne pour rien (synchro cloud, mises à jour, torrents, navigateurs
// cachés) et rouvre tout en un clic. Les choix (quoi fermer) sont gardés tout seuls.

(function () {
  let head;
  let boostBtn;
  let restoreBtn;
  let resultBox;
  let listBox;
  let autoSwitch;
  let restoreSwitch;
  let scanned = [];
  let scanning = false;

  const included = (exe) => {
    const info = App.state.boost.catalog[exe];
    return App.state.settings.boost.choices[exe] ?? info.category !== 'other';
  };

  async function rescan() {
    if (scanning) return;
    scanning = true;
    const result = await call('boostScan');
    scanning = false;
    if (result.ok) {
      scanned = result.value;
      paintList();
    }
  }

  function paintList() {
    const groups = new Map();
    for (const item of scanned) {
      if (!groups.has(item.category)) groups.set(item.category, []);
      groups.get(item.category).push(item);
    }
    const children = [];
    for (const [category, label] of Object.entries(App.state.boost.categories)) {
      const items = groups.get(category);
      if (!items) continue;
      children.push(h('div', { class: 'section-label', text: label }));
      for (const item of items) {
        const sw = UI.switch({ on: included(item.exe), title: 'Fermer pendant le boost', onChange: (on) => save({ boost: { choices: { [item.exe]: on } } }) });
        if (!item.closable) sw.disabled = true;
        children.push(h('div', { class: 'list-item' },
          h('div', { class: 'app-icon', html: Icons.svg(category === 'browser' ? 'eyeOff' : category === 'cloud' ? 'download' : category === 'update' ? 'refresh' : 'power', 'icon sm') }),
          h('div', { class: 'label' }, h('b', { text: item.name }), h('span', { text: item.closable ? `${formatBytes(item.memory)} · ${item.count} processus` : 'Lancé par Windows : demande les droits admin' })),
          sw));
      }
    }
    if (children.length === 0) children.push(h('div', { class: 'empty', text: 'Rien d\'inutile ne tourne en ce moment. Ton PC est déjà prêt.' }));
    listBox.replaceChildren(...children);
    const freeable = scanned.filter((i) => i.closable && included(i.exe));
    boostBtn.disabled = freeable.length === 0;
    head.setSubtitle(freeable.length
      ? `${freeable.length} appli${freeable.length > 1 ? 's' : ''} à fermer · ${formatBytes(freeable.reduce((s, i) => s + i.memory, 0))} de mémoire libérable`
      : 'Rien à fermer pour l\'instant');
  }

  async function boostNow() {
    boostBtn.disabled = true;
    const result = await call('boostNow');
    if (result.ok) {
      const r = result.value;
      toast(r.failed.length ? 'info' : 'ok', r.count || r.failed.length
        ? `${r.count} appli${r.count > 1 ? 's' : ''} fermée${r.count > 1 ? 's' : ''}, ${formatBytes(r.freed)} libérés.${r.failed.length ? ` Pas fermé : ${r.failed.join(', ')}.` : ''}`
        : 'Rien à fermer.');
    }
    rescan();
  }

  function build(root) {
    boostBtn = UI.button('Booster maintenant', { kind: 'primary', iconName: 'boost', onClick: boostNow });
    restoreBtn = UI.button('Tout rouvrir', { iconName: 'refresh', onClick: async () => { await call('boostRestore'); rescan(); } });
    head = UI.head('Game Boost', '', restoreBtn, boostBtn);
    resultBox = h('div');
    listBox = h('div', { class: 'list' });
    autoSwitch = UI.switch({ on: false, onChange: (on) => save({ boost: { autoOnGame: on } }) });
    restoreSwitch = UI.switch({ on: true, onChange: (on) => save({ boost: { restoreOnExit: on } }) });
    root.append(head, resultBox,
      h('div', { class: 'grid' },
        UI.card('Ce qui tourne pour rien', { icon: 'boost', hint: 'Coche ce que le boost ferme. Un navigateur ouvert à l\'écran n\'est jamais touché.', actions: [UI.button('', { iconName: 'refresh', small: true, title: 'Regarder à nouveau', onClick: rescan })] }, listBox),
        h('div', { class: 'stack' },
          UI.card('Automatique', { icon: 'jeux' },
            UI.row('Booster quand un jeu démarre', 'Dès qu\'un de tes jeux passe devant.', autoSwitch),
            UI.row('Tout rouvrir quand le jeu se ferme', 'OneDrive, torrents… reviennent comme avant.', restoreSwitch)),
          UI.card('Bon à savoir', { icon: 'info' },
            h('p', { class: 'note', html: 'Chaque appli est d\'abord fermée gentiment (comme la croix), puis arrêtée si elle ne répond pas. Les mises à jour se relancent seules plus tard.' }),
            h('p', { class: 'note', html: 'Pour la priorité haute et la carte graphique rapide d\'un jeu : page <b>Jeux</b>, interrupteur <b>Boost</b>.' })))));
  }

  function update(state) {
    autoSwitch.set(state.settings.boost.autoOnGame);
    restoreSwitch.set(state.settings.boost.restoreOnExit);
    const closed = state.boost.closed.length;
    restoreBtn.hidden = closed === 0;
    restoreBtn.querySelector('span').textContent = `Tout rouvrir (${closed})`;
    resultBox.replaceChildren();
    if (closed > 0) {
      resultBox.append(h('div', { class: 'banner' }, h('span', { html: Icons.svg('boost') }), h('b', { text: 'Boost actif' }),
        h('span', { class: 'faint', text: `${state.boost.closed.map((c) => c.name).join(', ')} ${closed > 1 ? 'sont fermés' : 'est fermé'}.` })));
    }
    if (scanned.length) paintList();
  }

  registerPage({ id: 'boost', title: 'Game Boost', icon: 'boost', group: 'perf', build, update, isOn: (st) => st.boost.closed.length > 0, onShow: rescan });
})();
