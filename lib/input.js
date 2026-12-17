'use strict';

// Touches et manette pour le HUD « Entrées » : état lu ~60 fois par seconde, seulement quand ce HUD est affiché.
// Rien n'est enregistré : seules les touches choisies sont regardées, pour les allumer à l'écran.

const { koffi, fn } = require('./win32');

const POLL_MS = 16;
const XINPUT_SLOTS = 4;
const ERROR_SUCCESS = 0;
const XINPUT_STATE_SIZE = 16;
const ANALOG_STEPS = 20; // les sticks et gâchettes sont arrondis : pas d'envoi pour un tremblement
const step = (v) => Math.round(v * ANALOG_STEPS) / ANALOG_STEPS;

const { KEYS, label, isKnown } = require('../src/shared/keys');

const PAD_BUTTONS = {
  up: 0x0001, down: 0x0002, left: 0x0004, right: 0x0008, start: 0x0010, back: 0x0020,
  ls: 0x0040, rs: 0x0080, lb: 0x0100, rb: 0x0200, a: 0x1000, b: 0x2000, x: 0x4000, y: 0x8000,
};

let xinput;
function xinputGetState() {
  if (!xinput) xinput = koffi.load('xinput1_4.dll').func('uint32_t __stdcall XInputGetState(uint32_t index, void *state)');
  return xinput;
}

function readPad() {
  const get = xinputGetState();
  const state = Buffer.alloc(XINPUT_STATE_SIZE);
  for (let i = 0; i < XINPUT_SLOTS; i++) {
    if (get(i, state) !== ERROR_SUCCESS) continue;
    const buttons = state.readUInt16LE(4);
    return {
      slot: i,
      buttons: Object.fromEntries(Object.entries(PAD_BUTTONS).map(([k, mask]) => [k, Boolean(buttons & mask)])),
      lt: step(state.readUInt8(6) / 255),
      rt: step(state.readUInt8(7) / 255),
      lx: step(state.readInt16LE(8) / 32768),
      ly: step(state.readInt16LE(10) / 32768),
      rx: step(state.readInt16LE(12) / 32768),
      ry: step(state.readInt16LE(14) / 32768),
    };
  }
  return null;
}


class InputWatcher {
  #timer = null;
  #onChange;
  #codes = [];
  #mode = 'clavier';
  #last = '';

  constructor(onChange) {
    this.#onChange = onChange;
  }

  configure({ mode, keys }) {
    this.#mode = mode;
    this.#codes = keys.filter(isKnown);
    this.#last = '';
  }

  start() {
    if (this.#timer) return;
    this.#timer = setInterval(() => this.#poll(), POLL_MS);
  }

  stop() {
    clearInterval(this.#timer);
    this.#timer = null;
  }

  #poll() {
    const state = this.#mode === 'manette'
      ? { mode: 'manette', pad: readPad() }
      : { mode: 'clavier', down: this.#codes.filter((code) => fn.GetAsyncKeyState(KEYS[code][0]) & 0x8000) };
    const text = JSON.stringify(state);
    if (text === this.#last) return;
    this.#last = text;
    this.#onChange(state);
  }
}

module.exports = { InputWatcher, KEYS, label, isKnown, readPad };
