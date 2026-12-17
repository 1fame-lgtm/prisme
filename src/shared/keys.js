'use strict';

// Touches que le HUD « Entrées » sait suivre : code (KeyboardEvent.code ou « MouseN ») -> [code virtuel Windows, libellé].

(function (root) {
  const KEYS = {
    Space: [0x20, 'Espace'],
    ShiftLeft: [0xa0, 'Maj'],
    ShiftRight: [0xa1, 'Maj D'],
    ControlLeft: [0xa2, 'Ctrl'],
    ControlRight: [0xa3, 'Ctrl D'],
    AltLeft: [0xa4, 'Alt'],
    Tab: [0x09, 'Tab'],
    CapsLock: [0x14, 'Verr. maj'],
    Enter: [0x0d, 'Entrée'],
    Backspace: [0x08, 'Retour'],
    ArrowUp: [0x26, 'Haut'],
    ArrowDown: [0x28, 'Bas'],
    ArrowLeft: [0x25, 'Gauche'],
    ArrowRight: [0x27, 'Droite'],
    Mouse0: [0x01, 'Clic G'],
    Mouse1: [0x04, 'Clic M'],
    Mouse2: [0x02, 'Clic D'],
    Mouse3: [0x05, 'X1'],
    Mouse4: [0x06, 'X2'],
  };
  for (let i = 0; i < 26; i++) KEYS[`Key${String.fromCharCode(65 + i)}`] = [0x41 + i, String.fromCharCode(65 + i)];
  for (let i = 0; i < 10; i++) KEYS[`Digit${i}`] = [0x30 + i, String(i)];
  for (let i = 1; i <= 12; i++) KEYS[`F${i}`] = [0x6f + i, `F${i}`];

  const label = (code) => KEYS[code]?.[1] ?? code;
  const isKnown = (code) => Object.prototype.hasOwnProperty.call(KEYS, code);

  const api = { KEYS, label, isKnown };
  if (typeof module !== 'undefined' && module.exports) module.exports = api;
  else root.Keys = api;
})(typeof self !== 'undefined' ? self : this);
