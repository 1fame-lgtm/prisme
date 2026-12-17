'use strict';

// Réglages de Prisme, sauvegardés tout seuls dans %APPDATA%\Prisme\settings.json (écriture atomique).
// Chaque changement est un « patch » fusionné en profondeur puis vérifié en entier : une valeur
// invalide est refusée avec un message, l'ancien réglage reste.

const fs = require('node:fs');
const { CROSSHAIR_DEFAULT, COLOR_PRESETS } = require('../src/shared/presets');
const Crosshair = require('../src/shared/crosshair');
const { isKnown } = require('./input');
const PadButtons = require('../src/shared/pad-buttons');

const THEMES = ['verre', 'aurore', 'ocean', 'braise', 'graphite', 'soie', 'eclipse', 'nebuleuse', 'lagune', 'onyx', 'brume', 'hiver', 'halloween', 'image'];
const GRADIENTS = ['bonbon', 'couchant', 'lagon', 'aurore', 'neon', 'braise', 'givre'];
const SCALINGS = ['stretch', 'aspect', 'center'];
const HUD_LAYOUTS = ['ligne', 'carte'];
const INPUT_MODES = ['clavier', 'manette'];
const HEX = /^#[0-9a-f]{6}$/i;
const MAX_PIXELS = 16384;
const MAX_KEYS = 16;
const PAD_OUTPUTS = ['xbox', 'ps'];
const CLEAN_TARGETS = ['temp', 'shaders', 'crash', 'wer'];
const HISTORY_KINDS = ['clean', 'ram', 'boost', 'shield'];
const MAX_HISTORY = 200;
const DAY = /^\d{4}-\d{2}-\d{2}$/;

const DEFAULTS = {
  selectedMonitor: null,
  color: { enabled: false, saturation: 1, monitors: {} },
  stretch: { monitors: {} },
  crosshair: { enabled: false, monitor: null, onlyInGame: false, ...CROSSHAIR_DEFAULT },
  hud: {
    pingHost: '1.1.1.1',
    perf: { enabled: false, monitor: null, x: null, y: null, scale: 1, opacity: 0.86, layout: 'ligne', metrics: { cpu: true, gpu: true, ram: true, ping: true, download: true, graph: false } },
    music: { enabled: false, monitor: null, x: null, y: null, scale: 1, opacity: 0.86, lyrics: true },
    keys: { enabled: false, monitor: null, x: null, y: null, scale: 1, opacity: 0.86, mode: 'clavier', keys: ['KeyW', 'KeyA', 'KeyS', 'KeyD', 'ShiftLeft', 'Space', 'Mouse0', 'Mouse2'] },
  },
  games: { manual: [], hidden: [], config: {} },
  boost: { choices: {}, autoOnGame: false, restoreOnExit: true, closed: [], gpuPrefs: {} },
  theme: { id: 'verre', accent: 'auto', glass: 0.6, wallpaper: null, wallpaperDim: 0.45, wallpaperBlur: 14, motion: true },
  pad: { filter: false, output: 'xbox', disabled: [], paddles: {} },
  maintenance: {
    autoClean: false,
    targets: { temp: true, shaders: false, crash: true, wer: true },
    ramOnGame: false,
    shield: true,
    knownStartup: null,
    lastClean: null,
    history: [],
    playtime: {},
  },
  hotkeys: { color: 'Control+Alt+C', crosshair: 'Control+Alt+X', hud: 'Control+Alt+H', hudEdit: 'Control+Alt+E', stretch: 'Control+Alt+S', pad: 'Control+Alt+M' },
  app: { launchAtLogin: false, closeToTray: true, autoUpdate: true },
};

// ---------- vérifications ----------

const isPlain = (v) => typeof v === 'object' && v !== null && !Array.isArray(v);
const isBool = (v) => typeof v === 'boolean';
const isStr = (v) => typeof v === 'string';
const num = (min, max) => (v) => typeof v === 'number' && Number.isFinite(v) && v >= min && v <= max;
const int = (min, max) => (v) => Number.isInteger(v) && v >= min && v <= max;
const optional = (check) => (v) => v === null || check(v);
const oneOf = (list) => (v) => list.includes(v);

function expect(ok, what) {
  if (!ok) throw new Error(`Réglage invalide : ${what}`);
}

function checkObject(obj, rules, where) {
  expect(isPlain(obj), where);
  for (const [key, rule] of Object.entries(rules)) {
    if (isPlain(rule)) checkObject(obj[key], rule, `${where}.${key}`);
    else expect(rule(obj[key]), `${where}.${key} = ${JSON.stringify(obj[key])}`);
  }
}

const COLOR_RULES = {
  brightness: num(-0.3, 0.3),
  contrast: num(0.5, 1.6),
  gamma: num(0.5, 2.2),
  red: num(0.5, 1.5),
  green: num(0.5, 1.5),
  blue: num(0.5, 1.5),
  vibrance: int(0, 100),
  hue: num(-180, 180),
  curve: (v) => Array.isArray(v) && v.length === 5 && v.every(num(0, 1)),
  preset: optional(oneOf(COLOR_PRESETS.map((p) => p.id))),
};

const STRETCH_RULES = { width: int(1, MAX_PIXELS), height: int(1, MAX_PIXELS), scaling: oneOf(SCALINGS) };
const POS_RULES = { enabled: isBool, monitor: optional(isStr), x: optional(Number.isFinite), y: optional(Number.isFinite), scale: num(0.5, 2.5), opacity: num(0.2, 1) };
const isGame = (g) => isPlain(g) && isStr(g.id) && isStr(g.name) && isStr(g.source) && Array.isArray(g.folders) && g.folders.every(isStr) && optional(isStr)(g.exe);

function validate(s) {
  expect(optional(isStr)(s.selectedMonitor), 'selectedMonitor');
  checkObject(s.color, { enabled: isBool, saturation: num(0, 2) }, 'color');
  expect(isPlain(s.color.monitors), 'color.monitors');
  for (const [id, m] of Object.entries(s.color.monitors)) checkObject(m, COLOR_RULES, `color.monitors[${id}]`);
  expect(isPlain(s.stretch.monitors), 'stretch.monitors');
  for (const [id, m] of Object.entries(s.stretch.monitors)) checkObject(m, STRETCH_RULES, `stretch.monitors[${id}]`);

  const { enabled, monitor, onlyInGame, ...shape } = s.crosshair;
  checkObject({ enabled, monitor, onlyInGame }, { enabled: isBool, monitor: optional(isStr), onlyInGame: isBool }, 'crosshair');
  expect(Crosshair.isValid(shape), 'crosshair (forme)');

  expect(isStr(s.hud.pingHost) && /^[a-z0-9.-]{1,253}$/i.test(s.hud.pingHost), 'hud.pingHost');
  checkObject(s.hud.perf, { ...POS_RULES, layout: oneOf(HUD_LAYOUTS), metrics: { cpu: isBool, gpu: isBool, ram: isBool, ping: isBool, download: isBool, graph: isBool } }, 'hud.perf');
  checkObject(s.hud.music, { ...POS_RULES, lyrics: isBool }, 'hud.music');
  checkObject(s.hud.keys, { ...POS_RULES, mode: oneOf(INPUT_MODES), keys: (v) => Array.isArray(v) && v.length >= 1 && v.length <= MAX_KEYS && v.every(isKnown) && new Set(v).size === v.length }, 'hud.keys');

  expect(Array.isArray(s.games.manual) && s.games.manual.every(isGame), 'games.manual');
  expect(Array.isArray(s.games.hidden) && s.games.hidden.every(isStr), 'games.hidden');
  for (const [id, g] of Object.entries(s.games.config)) {
    checkObject(g, { autoStretch: isBool, monitor: optional(isStr), colorPreset: optional(oneOf(COLOR_PRESETS.map((p) => p.id))), autoBoost: isBool }, `games.config[${id}]`);
    expect(g.stretch === null || (isPlain(g.stretch) && STRETCH_RULES.width(g.stretch.width) && STRETCH_RULES.height(g.stretch.height) && STRETCH_RULES.scaling(g.stretch.scaling)), `games.config[${id}].stretch`);
  }

  checkObject(s.boost, { autoOnGame: isBool, restoreOnExit: isBool }, 'boost');
  expect(isPlain(s.boost.choices) && Object.values(s.boost.choices).every(isBool), 'boost.choices');
  expect(Array.isArray(s.boost.closed) && s.boost.closed.every((c) => isPlain(c) && isStr(c.path) && isStr(c.name) && Array.isArray(c.args)), 'boost.closed');
  expect(isPlain(s.boost.gpuPrefs) && Object.values(s.boost.gpuPrefs).every((e) => isPlain(e) && 'previous' in e), 'boost.gpuPrefs');

  checkObject(s.theme, {
    id: oneOf(THEMES),
    accent: (v) => v === 'auto' || HEX.test(v) || (isStr(v) && v.startsWith('grad:') && GRADIENTS.includes(v.slice(5))),
    glass: num(0.2, 1),
    wallpaper: optional(isStr),
    wallpaperDim: num(0, 0.9),
    wallpaperBlur: num(0, 40),
    motion: isBool,
  }, 'theme');
  checkObject(s.pad, { filter: isBool, output: oneOf(PAD_OUTPUTS) }, 'pad');
  expect(Array.isArray(s.pad.disabled) && s.pad.disabled.every(PadButtons.isButton) && new Set(s.pad.disabled).size === s.pad.disabled.length, 'pad.disabled');
  expect(isPlain(s.pad.paddles) && Object.entries(s.pad.paddles).every(([k, v]) => PadButtons.PADDLES.includes(k) && PadButtons.isButton(v)), 'pad.paddles');

  const m = s.maintenance;
  checkObject(m, { autoClean: isBool, ramOnGame: isBool, shield: isBool, lastClean: optional(Number.isFinite) }, 'maintenance');
  checkObject(m.targets, Object.fromEntries(CLEAN_TARGETS.map((k) => [k, isBool])), 'maintenance.targets');
  expect(m.knownStartup === null || (Array.isArray(m.knownStartup) && m.knownStartup.every(isStr)), 'maintenance.knownStartup');
  expect(Array.isArray(m.history) && m.history.length <= MAX_HISTORY && m.history.every((e) => isPlain(e) && Number.isFinite(e.at) && HISTORY_KINDS.includes(e.kind) && Number.isFinite(e.value)), 'maintenance.history');
  expect(isPlain(m.playtime) && Object.entries(m.playtime).every(([d, v]) => DAY.test(d) && Number.isFinite(v) && v >= 0), 'maintenance.playtime');

  checkObject(s.hotkeys, Object.fromEntries(Object.keys(DEFAULTS.hotkeys).map((k) => [k, isStr])), 'hotkeys');
  checkObject(s.app, { launchAtLogin: isBool, closeToTray: isBool, autoUpdate: isBool }, 'app');
}

// ---------- fusion ----------

// Les objets se fusionnent ; les tableaux et les valeurs simples remplacent. null efface une entrée
// des dictionnaires (écrans, jeux) : { color: { monitors: { id: null } } }.
// Dictionnaires dont les valeurs ne sont pas des objets : là, null efface la clé (ailleurs, null est une valeur).
const NULL_DELETES = new Set(['pad.paddles', 'maintenance.playtime']);

function merge(target, patch, at = '') {
  const out = structuredClone(target);
  for (const [key, value] of Object.entries(patch)) {
    if (value === null && isPlain(out) && (isPlain(out[key]) || NULL_DELETES.has(at))) delete out[key];
    else if (isPlain(value) && isPlain(out[key])) out[key] = merge(out[key], value, at ? `${at}.${key}` : key);
    else out[key] = structuredClone(value);
  }
  return out;
}

// Les réglages d'une ancienne version gardent leurs valeurs, les nouveaux prennent leur défaut.
function withDefaults(defaults, stored) {
  if (!isPlain(defaults) || !isPlain(stored)) return stored === undefined ? structuredClone(defaults) : stored;
  const out = structuredClone(defaults);
  for (const [key, value] of Object.entries(stored)) {
    if (!(key in defaults)) continue;
    out[key] = isPlain(defaults[key]) && Object.keys(defaults[key]).length > 0 ? withDefaults(defaults[key], value) : value;
  }
  return out;
}

class Settings {
  #file;
  #data;

  constructor(file) {
    this.#file = file;
    const stored = fs.existsSync(file) ? JSON.parse(fs.readFileSync(file, 'utf8')) : {};
    const data = withDefaults(DEFAULTS, stored);
    validate(data);
    this.#data = data;
  }

  get() {
    return structuredClone(this.#data);
  }

  update(patch) {
    const next = merge(this.#data, patch);
    validate(next);
    this.#data = next;
    const tmp = `${this.#file}.tmp`;
    fs.writeFileSync(tmp, JSON.stringify(next, null, 2));
    fs.renameSync(tmp, this.#file);
    return this.get();
  }
}

module.exports = { Settings, DEFAULTS, validate, merge, THEMES, GRADIENTS, SCALINGS, MAX_HISTORY };
