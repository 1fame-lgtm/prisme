'use strict';

// Touches de manette communes à tout Prisme : un identifiant stable par touche (nom PlayStation),
// son bit dans le masque 32 bits, et son nom affiché selon la manette (PlayStation ou Xbox).

(function (root, factory) {
  const api = factory();
  if (typeof module === 'object' && module.exports) module.exports = api;
  else root.PadButtons = api;
})(typeof self !== 'undefined' ? self : this, () => {
  // L'ordre donne le bit : ne jamais le changer (masques enregistrés dans les réglages).
  const IDS = ['cross', 'circle', 'square', 'triangle', 'l1', 'r1', 'l2', 'r2', 'share', 'options', 'l3', 'r3', 'ps', 'touchpad', 'up', 'down', 'left', 'right', 'mute', 'fnl', 'fnr', 'pl', 'pr'];
  const BIT = Object.fromEntries(IDS.map((id, i) => [id, 1 << i]));

  const PS = {
    cross: 'Croix', circle: 'Rond', square: 'Carré', triangle: 'Triangle', l1: 'L1', r1: 'R1', l2: 'L2', r2: 'R2',
    share: 'Share', options: 'Options', l3: 'L3 (stick gauche)', r3: 'R3 (stick droit)', ps: 'Bouton PS', touchpad: 'Pavé tactile',
    up: 'Croix haut', down: 'Croix bas', left: 'Croix gauche', right: 'Croix droite', mute: 'Micro',
    fnl: 'Fn gauche', fnr: 'Fn droite', pl: 'Palette gauche', pr: 'Palette droite',
  };
  const XBOX = {
    ...PS,
    cross: 'A', circle: 'B', square: 'X', triangle: 'Y', l1: 'LB', r1: 'RB', l2: 'LT', r2: 'RT',
    share: 'Affichage', options: 'Menu', l3: 'LS (stick gauche)', r3: 'RS (stick droit)', ps: 'Bouton Xbox',
  };

  // Palettes dessinées au dos du modèle 3D. Sur la plupart des manettes, une palette envoie une touche
  // de devant (réglée dans la manette) : Prisme apprend laquelle en la regardant s'allumer.
  const PADDLES = ['p1', 'p2', 'p3', 'p4'];
  const PADDLE_LABELS = { p1: 'Palette 1', p2: 'Palette 2', p3: 'Palette 3', p4: 'Palette 4' };

  const label = (id, layout = 'ps') => (PADDLE_LABELS[id] ?? (layout === 'xbox' ? XBOX : PS)[id] ?? id);
  const isButton = (id) => Object.hasOwn(BIT, id);

  function maskOf(ids) {
    let mask = 0;
    for (const id of ids) if (isButton(id)) mask |= BIT[id];
    return mask >>> 0;
  }

  const idsOf = (mask) => IDS.filter((id) => (mask & BIT[id]) !== 0);

  return { IDS, BIT, PADDLES, label, isButton, maskOf, idsOf };
});
