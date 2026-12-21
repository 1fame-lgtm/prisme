'use strict';

// Couleurs d'accent : celle du thème, une couleur choisie, ou un dégradé. Partagé avec les HUD.

(function (root) {
  const THEME_ACCENTS = {
    liquide: ['#7cc4ff', '#c59bff'],
    verre: ['#8ea8ff', '#b59cff'],
    aurore: ['#a08cff', '#5fd6d0'],
    ocean: ['#4fc3f7', '#5b8cff'],
    braise: ['#ff8a5c', '#ff5f8f'],
    graphite: ['#c9cfdb', '#8e97a8'],
    soie: ['#e7a6ff', '#ff9ec7'],
    eclipse: ['#ffb547', '#ff7a45'],
    nebuleuse: ['#b48cff', '#5fb4ff'],
    lagune: ['#3ee6c4', '#3fa9ff'],
    onyx: ['#a5b0ff', '#e2e6f0'],
    brume: ['#a6c8ff', '#c3b4ff'],
    hiver: ['#9fe3ff', '#7cffc8'],
    halloween: ['#ff9a3c', '#b56bff'],
    image: ['#8ea8ff', '#b59cff'],
  };

  const GRADIENTS = {
    bonbon: { name: 'Bonbon', colors: ['#ff7ad9', '#8b7bff'] },
    couchant: { name: 'Couchant', colors: ['#ffa36c', '#ff5e7e'] },
    lagon: { name: 'Lagon', colors: ['#3fd0ff', '#4a7dff'] },
    aurore: { name: 'Aurore', colors: ['#7cffcb', '#7b8cff'] },
    neon: { name: 'Néon', colors: ['#2affb0', '#25d9ff'] },
    braise: { name: 'Braise', colors: ['#ff6a3d', '#ffd24a'] },
    givre: { name: 'Givre', colors: ['#e8f1ff', '#9fc4ff'] },
  };

  const SWATCHES = ['#8ea8ff', '#b48cff', '#ff7ad9', '#ff5f6d', '#ff9a3c', '#ffd24a', '#5dff9d', '#3ee6c4', '#4fc3f7', '#e8ecf4'];

  function mix(hex, other, t) {
    const a = parseInt(hex.slice(1), 16);
    const b = parseInt(other.slice(1), 16);
    const ch = (n, s) => (n >> s) & 255;
    const c = [16, 8, 0].map((s) => Math.round(ch(a, s) + (ch(b, s) - ch(a, s)) * t));
    return `#${c.map((v) => v.toString(16).padStart(2, '0')).join('')}`;
  }

  /** Les deux couleurs d'accent pour un thème et un choix d'accent. */
  function accentPair(theme) {
    if (theme.accent === 'auto') return THEME_ACCENTS[theme.id] ?? THEME_ACCENTS.verre;
    if (theme.accent.startsWith('grad:')) return GRADIENTS[theme.accent.slice(5)].colors;
    return [theme.accent, mix(theme.accent, '#ffffff', 0.28)];
  }

  root.ThemeColors = { THEME_ACCENTS, GRADIENTS, SWATCHES, accentPair };
})(typeof self !== 'undefined' ? self : this);
