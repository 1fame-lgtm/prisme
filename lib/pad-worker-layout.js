'use strict';

// Mémoire partagée entre le service manette et son fil de travail (Int32Array) :
// [stop, masque des touches coupées, affichage en direct, réservé, compteurs d'appuis…]
const CTRL = { stop: 0, disabled: 1, watch: 2 };
const COUNTERS = 4;

module.exports = { CTRL, COUNTERS };
