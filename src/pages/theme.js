'use strict';

// Page Thème : fonds (classiques, animés, saisons, ton image), couleur d'accent, densité du verre.
// Tout est gardé tout seul dès qu'on clique.

(function () {
  const THEMES = [
    { group: 'Classiques', items: [['liquide', 'Liquid Glass'], ['verre', 'Verre'], ['aurore', 'Aurore'], ['ocean', 'Océan'], ['braise', 'Braise'], ['graphite', 'Graphite']] },
    { group: 'Animés', items: [['soie', 'Soie'], ['eclipse', 'Éclipse'], ['nebuleuse', 'Nébuleuse'], ['lagune', 'Lagune'], ['onyx', 'Onyx'], ['brume', 'Brume']] },
    { group: 'Saisons', items: [['hiver', 'Hiver de Noël'], ['halloween', 'Halloween']] },
  ];
  const THUMB_W = 200;
  const THUMB_H = 112;

  const tiles = new Map();
  let imageTile;
  let imageThumb;
  let imageOptions;
  let dimSlider;
  let blurSlider;
  let glassSlider;
  let motionSwitch;
  let accentBox;
  let accentKey = '';
  let head;

  const setTheme = (patch) => save({ theme: patch });

  function tile(id, name) {
    const thumb = h('div', { class: 'theme-thumb', 'data-theme': id });
    if (Backgrounds.ANIMATED.includes(id)) {
      const canvas = h('canvas');
      thumb.append(canvas);
      // dessinée quand la page s'affiche (le canvas a alors sa taille)
      thumb.paint = () => {
        if (thumb.painted) return;
        thumb.painted = true;
        Backgrounds.still(canvas, id, THUMB_W * 2, THUMB_H * 2);
      };
      thumb.append(h('span', { class: 'thumb-badge', text: 'Animé' }));
    }
    const el = h('button', { class: 'theme-tile', title: name, onclick: () => setTheme({ id }) }, thumb, h('span', { class: 'theme-name', text: name }));
    el.thumb = thumb;
    tiles.set(id, el);
    return el;
  }

  function accentChoices(theme) {
    const items = [];
    const auto = h('button', { class: `chip${theme.accent === 'auto' ? ' active' : ''}`, onclick: () => setTheme({ accent: 'auto' }) },
      h('span', { class: 'dot', style: { background: `linear-gradient(135deg, ${ThemeColors.THEME_ACCENTS[theme.id][0]}, ${ThemeColors.THEME_ACCENTS[theme.id][1]})` } }), 'Du thème');
    items.push(h('div', { class: 'section-label', text: 'Couleur d\'accent' }), h('div', { class: 'chips' }, auto));
    const swatches = h('div', { class: 'swatches' });
    for (const color of ThemeColors.SWATCHES) {
      swatches.append(h('button', { class: `swatch${theme.accent === color ? ' active' : ''}`, style: { background: color }, title: color, onclick: () => setTheme({ accent: color }) }));
    }
    const custom = theme.accent.startsWith('#') && !ThemeColors.SWATCHES.includes(theme.accent) ? theme.accent : '#8ea8ff';
    const input = h('input', { type: 'color', class: 'swatch-input', value: custom });
    input.addEventListener('change', () => setTheme({ accent: input.value.toLowerCase() }));
    swatches.append(h('label', { class: `swatch custom${theme.accent === custom && !ThemeColors.SWATCHES.includes(theme.accent) ? ' active' : ''}`, title: 'Couleur au choix', html: Icons.svg('plus', 'icon sm') }, input));
    items.push(h('div', { class: 'section-label', text: 'Une couleur' }), swatches);
    const grads = h('div', { class: 'chips' });
    for (const [key, g] of Object.entries(ThemeColors.GRADIENTS)) {
      grads.append(h('button', { class: `chip${theme.accent === `grad:${key}` ? ' active' : ''}`, onclick: () => setTheme({ accent: `grad:${key}` }) },
        h('span', { class: 'dot', style: { background: `linear-gradient(135deg, ${g.colors[0]}, ${g.colors[1]})` } }), g.name));
    }
    items.push(h('div', { class: 'section-label', text: 'Un dégradé' }), grads);
    return items;
  }

  function build(root) {
    head = UI.head('Thème', 'Le fond, la couleur et le verre de Prisme.');
    const sections = THEMES.map(({ group, items }) => h('div', { class: 'theme-section' },
      h('div', { class: 'section-label', text: group }),
      h('div', { class: 'theme-grid' }, items.map(([id, name]) => tile(id, name)))));

    imageThumb = h('div', { class: 'theme-thumb', 'data-theme': 'image' }, h('div', { class: 'thumb-image' }), h('span', { class: 'thumb-empty', html: `${Icons.svg('image', 'icon')}<span>Choisir une image</span>` }));
    imageTile = h('button', { class: 'theme-tile', title: 'Ton image', onclick: () => {
      if (App.state.settings.wallpaperUrl) setTheme({ id: 'image' });
      else call('pickWallpaper');
    } }, imageThumb, h('span', { class: 'theme-name', text: 'Ton image' }));
    tiles.set('image', imageTile);
    dimSlider = UI.slider({ name: 'Assombrir', min: 0, max: 90, value: 45, format: (v) => `${v} %`, onChange: (v) => setTheme({ wallpaperDim: v / 100 }) });
    blurSlider = UI.slider({ name: 'Flou', min: 0, max: 40, value: 14, format: (v) => `${v} px`, onChange: (v) => setTheme({ wallpaperBlur: v }) });
    imageOptions = h('div', { class: 'slider-list' }, dimSlider, blurSlider);
    const imageCard = UI.card('Ton image', { icon: 'image', hint: 'Une photo ou un fond à toi, assombri et flouté pour que tout reste lisible.', actions: [UI.button('Changer', { iconName: 'folder', small: true, onClick: () => call('pickWallpaper') })] },
      h('div', { class: 'image-row' }, imageTile, imageOptions));

    glassSlider = UI.slider({ name: 'Densité du verre', note: 'plus bas = plus transparent', min: 20, max: 100, value: 60, format: (v) => `${v} %`, onChange: (v) => setTheme({ glass: v / 100 }) });
    motionSwitch = UI.switch({ on: true, onChange: (on) => setTheme({ motion: on }) });
    accentBox = h('div');
    root.append(head,
      h('div', { class: 'grid' },
        UI.card('Fonds', { icon: 'theme', hint: 'Les fonds animés se figent tout seuls quand tu es en jeu.' }, ...sections),
        h('div', { class: 'stack' },
          imageCard,
          UI.card('Couleurs', { icon: 'sparkle' }, accentBox),
          UI.card('Verre et animations', { icon: 'compare' },
            glassSlider,
            h('div', { class: 'divider' }),
            UI.row('Animations', 'Fonds animés et petites transitions.', motionSwitch)))));
  }

  function update(state) {
    const theme = state.settings.theme;
    for (const [id, el] of tiles) el.classList.toggle('active', theme.id === id);
    const url = state.settings.wallpaperUrl;
    imageThumb.querySelector('.thumb-image').style.backgroundImage = url ? `url("${url}")` : 'none';
    imageThumb.classList.toggle('has-image', Boolean(url));
    imageOptions.classList.toggle('disabled', !url);
    dimSlider.set(Math.round(theme.wallpaperDim * 100));
    blurSlider.set(theme.wallpaperBlur);
    glassSlider.set(Math.round(theme.glass * 100));
    motionSwitch.set(theme.motion);
    const key = `${theme.id}|${theme.accent}`;
    if (key !== accentKey) {
      accentKey = key;
      accentBox.replaceChildren(...accentChoices(theme));
    }
  }

  function onShow() {
    for (const el of tiles.values()) el.thumb?.paint?.();
  }

  registerPage({ id: 'theme', title: 'Thème', icon: 'theme', group: 'bas', build, update, onShow });
})();
