'use strict';

// Page Jeux : jeux trouvés (Steam, Epic, Riot, Roblox) ou ajoutés. Pour chacun : étirer tout seul quand il
// est devant (et revenir à la normale en alt-tab), des couleurs à lui, et l'auto boost.

(function () {
  const RESOLUTIONS = [[1440, 1080], [1280, 960], [1280, 1024], [1024, 768], [1600, 1200], [1680, 1050], [1440, 900], [1280, 800], [1600, 900], [1280, 720]];
  const icons = new Map();

  let head;
  let listBox;
  let banner;
  let lastKey = '';

  async function iconFor(exe, img) {
    if (!exe) {
      img.replaceWith(h('span', { html: Icons.svg('jeux', 'icon sm'), style: { display: 'grid' } }));
      return;
    }
    if (!icons.has(exe)) icons.set(exe, App.api.fileIcon(exe).then((r) => (r.ok ? r.value : null)));
    const url = await icons.get(exe);
    if (url) img.src = url;
    else img.replaceWith(h('span', { html: Icons.svg('jeux', 'icon sm'), style: { display: 'grid' } }));
  }

  const config = (id, patch) => call('gameConfig', id, patch);

  function monitorFor(game) {
    return App.state.monitors.find((m) => m.id === game.config.monitor) ?? App.state.monitors.find((m) => m.primary) ?? App.state.monitors[0];
  }

  function resolutionOptions(monitor) {
    return RESOLUTIONS.filter(([w, hgt]) => monitor.modes.some((m) => m.width === w && m.height === hgt)).map(([w, hgt]) => ({ value: `${w}x${hgt}`, label: `${w} × ${hgt}` }));
  }

  function row(game) {
    const monitor = monitorFor(game);
    const c = game.config;
    const img = h('img', { alt: '' });
    iconFor(game.exe, img);
    const resOptions = resolutionOptions(monitor);
    const stretchValue = c.stretch ? `${c.stretch.width}x${c.stretch.height}` : resOptions[0]?.value;
    const resSelect = UI.select(resOptions, stretchValue, (v) => {
      const [width, height] = v.split('x').map(Number);
      config(game.id, { stretch: { width, height, scaling: 'stretch' } });
    });
    resSelect.disabled = !c.autoStretch || resOptions.length === 0;
    const stretchSwitch = UI.switch({
      on: c.autoStretch,
      title: 'Étirer quand ce jeu est devant',
      onChange: (on) => {
        const [width, height] = (stretchValue ?? '1440x1080').split('x').map(Number);
        config(game.id, { autoStretch: on, stretch: c.stretch ?? { width, height, scaling: 'stretch' }, monitor: monitor.id });
      },
    });
    if (resOptions.length === 0) stretchSwitch.disabled = true;
    const colorSelect = UI.select([{ value: '', label: 'Couleurs normales' }, ...Presets.COLOR_PRESETS.filter((p) => p.id !== 'neutre').map((p) => ({ value: p.id, label: p.name }))], c.colorPreset ?? '', (v) => config(game.id, { colorPreset: v || null }));
    const boostSwitch = UI.switch({ on: c.autoBoost, title: 'Priorité haute + carte graphique rapide', onChange: (on) => config(game.id, { autoBoost: on }) });
    const playing = App.state.foreground?.id === game.id;
    return h('div', { class: `game-row${playing ? ' playing' : ''}` },
      h('div', { class: 'game-name' },
        h('div', { class: 'app-icon' }, img),
        h('div', { class: 'label' }, h('b', { text: game.name }), h('span', {}, h('span', { class: 'tag', text: game.source }), playing ? h('span', { class: 'tag on', text: 'Devant' }) : null))),
      h('div', { class: 'game-controls' },
        h('div', { class: 'game-ctl' }, h('span', { class: 'faint', text: 'Étirer' }), stretchSwitch, resSelect),
        h('div', { class: 'game-ctl' }, colorSelect),
        h('div', { class: 'game-ctl' }, h('span', { class: 'faint', text: 'Boost' }), boostSwitch),
        UI.button('', { iconName: 'eyeOff', small: true, title: 'Retirer de la liste', onClick: () => call('gameHide', game.id) })));
  }

  async function addRunning(button) {
    const result = await call('gamesRunning');
    if (!result.ok) return;
    const imgs = await Promise.all(result.value.map((p) => App.api.fileIcon(p.exe).then((r) => (r.ok ? r.value : null))));
    popover(button, result.value.map((p, i) => ({
      label: p.name,
      tag: p.known ? 'déjà là' : null,
      img: imgs[i],
      icon: 'jeux',
      onClick: async () => {
        const r = await call('gameAdd', p.exe);
        if (r.ok && r.value) toast('ok', `${p.name} ajouté.`);
      },
    })));
  }

  function build(root) {
    const runningBtn = UI.button('Ajouter un jeu ouvert', { kind: 'soft', iconName: 'plus', onClick: () => addRunning(runningBtn) });
    head = UI.head('Jeux', '', runningBtn,
      UI.button('Choisir un exe', { iconName: 'folder', onClick: () => call('gameAdd') }),
      UI.button('', { iconName: 'refresh', title: 'Chercher à nouveau', onClick: () => call('gamesRefresh') }));
    banner = h('div');
    listBox = h('div', { class: 'list game-list' });
    root.append(head, banner,
      UI.card('Tes jeux', { icon: 'jeux', hint: 'Étirer et Couleurs s\'activent quand le jeu est devant, et s\'arrêtent en alt-tab.' }, listBox),
      h('p', { class: 'note', html: '<b>Boost</b> : le jeu passe en priorité haute et Windows lui donne la carte graphique la plus rapide. Un jeu pas trouvé tout seul ? Lance-le puis <b>Ajouter un jeu ouvert</b>.' }));
  }

  function update(state) {
    const games = state.games;
    head.setSubtitle(games.length ? `${games.length} jeu${games.length > 1 ? 'x' : ''} · Steam, Epic, Riot, Roblox et ajoutés` : 'Aucun jeu trouvé pour l\'instant');
    banner.replaceChildren();
    if (state.foreground) {
      banner.append(h('div', { class: 'banner' }, h('span', { html: Icons.svg('jeux') }), h('b', { text: state.foreground.name }), h('span', { class: 'faint', text: 'est devant : ses réglages sont actifs.' })));
    }
    if (state.gameErrors.length) banner.append(h('p', { class: 'note', text: `Pas lu : ${state.gameErrors.join(' · ')}` }));
    const key = JSON.stringify([games, state.foreground?.id, state.monitors.map((m) => m.id)]);
    if (key === lastKey) return;
    lastKey = key;
    if (document.activeElement?.closest?.('.game-list select')) return;
    listBox.replaceChildren(...(games.length ? games.map(row) : [h('div', { class: 'empty', text: 'Lance un jeu puis clique sur « Ajouter un jeu ouvert », ou choisis son exe.' })]));
  }

  registerPage({ id: 'jeux', title: 'Jeux', icon: 'jeux', group: 'perf', build, update, isOn: (st) => Boolean(st.foreground) });
})();
