'use strict';

// Préréglages de couleur et réglages de départ du viseur, partagés entre l'appli et le processus principal.

(function (root) {
  const CURVE = [0, 0.25, 0.5, 0.75, 1];

  const base = { brightness: 0, contrast: 1, gamma: 1, red: 1, green: 1, blue: 1, vibrance: 50, hue: 0, curve: CURVE };

  const COLOR_PRESETS = [
    { id: 'neutre', name: 'Neutre', hint: 'Les couleurs de Windows', values: { ...base } },
    { id: 'eclat', name: 'Éclat', hint: 'Plus vif, sans forcer', values: { ...base, vibrance: 68, contrast: 1.04 } },
    { id: 'terrain', name: 'Terrain net', hint: 'Contraste et lisibilité', values: { ...base, vibrance: 62, contrast: 1.1, gamma: 1.06, curve: [0, 0.23, 0.5, 0.77, 1] } },
    { id: 'ultra', name: 'Ultra vif', hint: 'Couleurs à fond', values: { ...base, vibrance: 84, contrast: 1.08, brightness: 0.01 } },
    { id: 'doree', name: 'Heure dorée', hint: 'Chaud et doux', values: { ...base, vibrance: 58, red: 1.04, blue: 0.9, contrast: 1.03 } },
    { id: 'glacier', name: 'Glacier', hint: 'Froid et propre', values: { ...base, vibrance: 60, red: 0.95, blue: 1.04, contrast: 1.04 } },
    { id: 'nuit', name: 'Nuit claire', hint: 'Voir dans les coins sombres', values: { ...base, gamma: 1.28, brightness: 0.02, vibrance: 56, curve: [0, 0.3, 0.55, 0.78, 1] } },
  ];

  const CROSSHAIR_STYLES = [
    { id: 'croix', name: 'Croix' },
    { id: 'point', name: 'Point' },
    { id: 'croix-point', name: 'Croix + point' },
    { id: 'cercle', name: 'Cercle' },
    { id: 'cercle-point', name: 'Cercle + point' },
    { id: 'cercle-croix', name: 'Cercle + croix' },
    { id: 't', name: 'T' },
    { id: 'x', name: 'X' },
    { id: 'x-point', name: 'X + point' },
    { id: 'losange', name: 'Losange' },
    { id: 'carre', name: 'Carré' },
    { id: 'chevron', name: 'Chevron' },
    { id: 'triangle', name: 'Triangle' },
    { id: 'crochets', name: 'Crochets' },
    { id: 'anneau', name: 'Anneau' },
  ];

  const CROSSHAIR_DEFAULT = {
    style: 'croix-point',
    color: '#5dff9d',
    opacity: 1,
    size: 9,
    gap: 4,
    thickness: 2,
    dot: 2,
    ring: 11,
    rotation: 0,
    outline: 1,
    outlineColor: '#000000',
    outlineOpacity: 0.75,
    offsetX: 0,
    offsetY: 0,
  };

  const api = { COLOR_PRESETS, CROSSHAIR_STYLES, CROSSHAIR_DEFAULT };
  if (typeof module !== 'undefined' && module.exports) module.exports = api;
  else root.Presets = api;
})(typeof self !== 'undefined' ? self : this);
