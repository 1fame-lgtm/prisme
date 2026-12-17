'use strict';

// Paramètres de session Windows (SystemParametersInfo) et plan d'alimentation (powercfg), pour l'optimiseur.
// Tout est faisable avec un compte utilisateur standard.

const { execFileSync } = require('node:child_process');
const { fn } = require('./win32');
const { HOTKEY_ACTIVE } = require('./optimizer');

const SPIF_UPDATEINIFILE = 0x1;
const SPIF_SENDCHANGE = 0x2;
const ACCESS = {
  stickyKeys: { get: 0x003a, set: 0x003b, size: 8 },
  filterKeys: { get: 0x0032, set: 0x0033, size: 24 },
  toggleKeys: { get: 0x0034, set: 0x0035, size: 8 },
};
const MOUSE = { get: 0x0003, set: 0x0004 };
const FLAGS_OFFSET = 4;
const PLAN_CACHE_MS = 60000;
const GUID = /[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/i;

function spi(action, uiParam, buffer, winIni) {
  if (!fn.SystemParametersInfoW(action, uiParam, buffer, winIni)) throw new Error(`Windows a refusé le réglage système 0x${action.toString(16)}.`);
}

function readAccess(name) {
  const a = ACCESS[name];
  const buffer = Buffer.alloc(a.size);
  buffer.writeUInt32LE(a.size, 0);
  spi(a.get, a.size, buffer, 0);
  return buffer;
}

function readMouse() {
  const buffer = Buffer.alloc(12);
  spi(MOUSE.get, 0, buffer, 0);
  return [buffer.readInt32LE(0), buffer.readInt32LE(4), buffer.readInt32LE(8)];
}

function writeMouse(values) {
  const buffer = Buffer.alloc(12);
  values.forEach((v, i) => buffer.writeInt32LE(v, i * 4));
  spi(MOUSE.set, 0, buffer, SPIF_UPDATEINIFILE | SPIF_SENDCHANGE);
}

function powercfg(...args) {
  return execFileSync('powercfg.exe', args, { encoding: 'utf8', windowsHide: true });
}

let planCache = { at: 0, text: '' };

const realSystem = {
  spiRead(name) {
    if (name === 'mouse') return readMouse();
    return readAccess(name).toString('hex');
  },
  spiWrite(name, value) {
    if (name === 'mouse') return writeMouse(value);
    const a = ACCESS[name];
    spi(a.set, a.size, Buffer.from(value, 'hex'), SPIF_UPDATEINIFILE | SPIF_SENDCHANGE);
  },
  spiIsTarget(name) {
    if (name === 'mouse') return readMouse()[2] === 0;
    return (readAccess(name).readUInt32LE(FLAGS_OFFSET) & HOTKEY_ACTIVE) === 0;
  },
  spiSetTarget(name) {
    if (name === 'mouse') return writeMouse([0, 0, 0]);
    const a = ACCESS[name];
    const buffer = readAccess(name);
    buffer.writeUInt32LE(buffer.readUInt32LE(FLAGS_OFFSET) & ~HOTKEY_ACTIVE, FLAGS_OFFSET);
    spi(a.set, a.size, buffer, SPIF_UPDATEINIFILE | SPIF_SENDCHANGE);
  },
  activePlan() {
    const match = powercfg('/getactivescheme').match(GUID);
    if (!match) throw new Error('Plan d\'alimentation actif illisible.');
    return match[0].toLowerCase();
  },
  planExists(guid) {
    if (Date.now() - planCache.at > PLAN_CACHE_MS) planCache = { at: Date.now(), text: powercfg('/list').toLowerCase() };
    return planCache.text.includes(guid);
  },
  setPlan(guid) {
    powercfg('/setactive', guid);
    planCache.at = 0;
  },
};

/** Faux système en mémoire pour les tests : ne touche à rien. */
function fakeSystem() {
  const state = { mouse: [6, 10, 1], stickyKeys: '08000000fe010000', filterKeys: '180000007e000000e803000000000000000000000000000000000000'.slice(0, 48), toggleKeys: '080000003e000000', plan: '381b4222-f694-41f0-9685-ff5bb260df2e' };
  const flags = (hex) => Buffer.from(hex, 'hex').readUInt32LE(FLAGS_OFFSET);
  return {
    state,
    spiRead: (name) => structuredClone(state[name]),
    spiWrite: (name, value) => { state[name] = structuredClone(value); },
    spiIsTarget: (name) => (name === 'mouse' ? state.mouse[2] === 0 : (flags(state[name]) & HOTKEY_ACTIVE) === 0),
    spiSetTarget: (name) => {
      if (name === 'mouse') { state.mouse = [0, 0, 0]; return; }
      const b = Buffer.from(state[name], 'hex');
      b.writeUInt32LE(b.readUInt32LE(FLAGS_OFFSET) & ~HOTKEY_ACTIVE, FLAGS_OFFSET);
      state[name] = b.toString('hex');
    },
    activePlan: () => state.plan,
    planExists: () => true,
    setPlan: (guid) => { state.plan = guid; },
  };
}

module.exports = { realSystem, fakeSystem };
