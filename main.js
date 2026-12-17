'use strict';

const { app, BrowserWindow, Tray, Menu, Notification, globalShortcut, ipcMain, screen, desktopCapturer, dialog, nativeImage, net, shell } = require('electron');
const path = require('node:path');
const fs = require('node:fs');
const os = require('node:os');
const { pathToFileURL } = require('node:url');

// ---------- mode test invisible (npm run smoke) : réglages jetables, rien à l'écran ----------

const SMOKE = process.argv.includes('--smoke');
if (SMOKE) app.setPath('userData', fs.mkdtempSync(path.join(os.tmpdir(), 'prisme-smoke-')));

const display = require('./lib/display');
const { ColorService } = require('./lib/color');
const nvapi = require('./lib/nvapi');
const registry = require('./lib/registry');
const { Optimizer } = require('./lib/optimizer');
const { realSystem } = require('./lib/system');
const gamesLib = require('./lib/games');
const boostLib = require('./lib/boost');
const processes = require('./lib/processes');
const { SystemMonitor } = require('./lib/sysinfo');
const { MediaWatcher } = require('./lib/media');
const { InputWatcher, label: keyLabel } = require('./lib/input');
const { Settings, DEFAULTS, MAX_HISTORY } = require('./lib/store');
const { PadService } = require('./lib/gamepad');
const cleaner = require('./lib/cleaner');
const memoryLib = require('./lib/memory');
const { EngineTweaks } = require('./lib/engine');
const PadButtons = require('./src/shared/pad-buttons');
const ColorMath = require('./src/shared/color-math');
const Crosshair = require('./src/shared/crosshair');
const { COLOR_PRESETS } = require('./src/shared/presets');

const APP_ID = 'com.prisme.app';
const MAIN = { width: 1280, height: 800, minWidth: 1000, minHeight: 640 };
const CONFIRM = { width: 440, height: 208 };
const CONFIRM_SECONDS = 15;
const DISPLAY_SETTLE_MS = 600;
const MONITOR_REFRESH_DEBOUNCE_MS = 300;
const FOREGROUND_POLL_MS = 500;
const COLOR_REASSERT_MS = 3000;
const TOPMOST_REASSERT_MS = 2000;
const SAVE_POSITION_DEBOUNCE_MS = 400;
const UPDATE_CHECK_MS = 4 * 60 * 60 * 1000;
const MAX_CAPTURE_WIDTH = 1920;
const HUD_MARGIN = 24;
const IMAGE_EXTENSIONS = ['png', 'jpg', 'jpeg', 'webp'];
const HUD_KINDS = ['perf', 'music', 'keys'];
const SCALING_LABELS = { stretch: 'étirée', aspect: 'bandes noires', center: 'centrée' };
const PAD_POLL_MS = 2500;
const SHIELD_CHECK_MS = 60 * 1000;
const MAINTENANCE_CHECK_MS = 60 * 60 * 1000;
const AUTO_CLEAN_EVERY_MS = 7 * 24 * 60 * 60 * 1000;
const PLAYTIME_FLUSH_MS = 60 * 1000;
const PLAYTIME_DAYS = 14;
const WEEK_MS = 7 * 24 * 60 * 60 * 1000;

app.setAppUserModelId(APP_ID);

if (!SMOKE && !app.requestSingleInstanceLock()) {
  app.quit();
  return;
}

const userData = app.getPath('userData');
let settings;
let colors;
let optimizer;
let mainWin;
let confirmWin;
let tray;
let monitors = [];
let detectedGames = [];
let gameErrors = [];
let notice = null;
let quitting = false;
let hudEditing = false;
let foreground = { pid: 0, game: null, exe: null };
let lastBoost = null;
let boostedGamePid = 0;
let updateState = { status: app.isPackaged ? 'idle' : 'dev', version: null, error: null };
let refreshTimer = null;
let pending = null; // résolution posée depuis l'appli, en attente de « Garder » : { monitorId, mode, deadline, timer }
const activeStretch = new Map(); // monitorId -> { mode, reason: 'app' | 'jeu' | 'raccourci' }
const raisedPids = new Set();
const overlays = new Map(); // kind -> BrowserWindow
const timers = [];
let sysMonitor;
let media;
let inputs;
let lastStats = null;
let lastMedia = null;
let pads;
let engine;
let shieldAlerts = []; // { key, name, exe, at } : nouveaux programmes au démarrage, pas encore vus
let playtimePending = 0; // secondes de jeu pas encore enregistrées

const hotkeyActions = {
  color: () => setColorEnabled(!settings.get().color.enabled),
  crosshair: () => setOverlayEnabled('crosshair', !settings.get().crosshair.enabled),
  hud: () => {
    const hud = settings.get().hud;
    const anyOn = HUD_KINDS.some((k) => hud[k].enabled);
    settings.update({ hud: Object.fromEntries(HUD_KINDS.map((k) => [k, { enabled: !anyOn }])) });
    syncOverlays();
  },
  hudEdit: () => setHudEditing(!hudEditing),
  stretch: () => toggleStretchHotkey(),
  pad: () => setPadFilter(!settings.get().pad.filter),
};
const hotkeyErrors = {};
let registeredHotkeys = [];

// ---------- utilitaires ----------

function setNotice(tone, text) {
  notice = text ? { tone, text, at: Date.now() } : null;
}

// Actions hors fenêtre (raccourci, jeu détecté, minuteur) : l'erreur est montrée, jamais avalée.
function runAction(action) {
  Promise.resolve()
    .then(action)
    .catch((error) => {
      console.error('[Prisme]', error);
      setNotice('error', error.message);
      if (mainWin && !mainWin.isVisible() && Notification.isSupported() && !SMOKE) {
        new Notification({ title: 'Prisme', body: error.message, icon: iconPath() }).show();
      }
    })
    .finally(broadcastState);
}

async function guarded(fn) {
  try {
    const value = await fn();
    return { ok: true, value, state: publicState() };
  } catch (error) {
    console.error('[Prisme]', error);
    return { ok: false, error: error.message, state: publicState() };
  } finally {
    setImmediate(broadcastState);
  }
}

const iconPath = () => path.join(__dirname, 'build', 'icon.png');

// ---------- écrans ----------

function refreshMonitors() {
  monitors = display.listMonitors();
  const s = settings.get();
  if (monitors.length > 0 && !monitors.some((m) => m.id === s.selectedMonitor)) {
    settings.update({ selectedMonitor: (monitors.find((m) => m.primary) ?? monitors[0]).id });
  }
}

function monitorById(id) {
  const monitor = monitors.find((m) => m.id === id);
  if (!monitor) throw new Error('Cet écran n\'est plus branché.');
  return monitor;
}

const primaryMonitor = () => monitors.find((m) => m.primary) ?? monitors[0];
const monitorOrPrimary = (id) => monitors.find((m) => m.id === id) ?? primaryMonitor();

// Écran Electron qui correspond à un écran Windows (même coin haut-gauche en pixels physiques).
function electronDisplayFor(monitor) {
  const { x, y } = monitor.current;
  return screen.getAllDisplays().find((d) => {
    const rect = screen.dipToScreenRect(null, d.bounds);
    return rect.x === x && rect.y === y;
  }) ?? screen.getPrimaryDisplay();
}

function scheduleMonitorRefresh() {
  clearTimeout(refreshTimer);
  refreshTimer = setTimeout(() => runAction(() => {
    refreshMonitors();
    syncColors();
    syncOverlays();
  }), MONITOR_REFRESH_DEBOUNCE_MS);
}

// ---------- couleurs ----------

const neutralValues = () => ({ ...structuredClone(ColorMath.NEUTRAL), preset: 'neutre' });

function colorValuesFor(monitorId) {
  return { ...neutralValues(), ...settings.get().color.monitors[monitorId] };
}

const presetValues = (id) => {
  const preset = COLOR_PRESETS.find((p) => p.id === id);
  if (!preset) throw new Error(`Préréglage inconnu : ${id}`);
  return { ...structuredClone(preset.values), preset: id };
};

// Ce que chaque écran doit afficher : préréglage du jeu au premier plan, sinon les réglages de l'écran
// si les couleurs sont allumées, sinon rien (couleurs d'origine).
function desiredColors() {
  const s = settings.get();
  const out = new Map();
  for (const monitor of monitors) out.set(monitor.gdiName, s.color.enabled ? colorValuesFor(monitor.id) : null);
  const game = foreground.game;
  if (game?.config.colorPreset) out.set(monitorOrPrimary(game.config.monitor).gdiName, presetValues(game.config.colorPreset));
  return out;
}

function syncColors() {
  if (SMOKE) return;
  const errors = [];
  for (const [gdiName, values] of desiredColors()) {
    try {
      if (values) colors.apply(gdiName, values);
      else if (colors.isApplied(gdiName)) colors.restore(gdiName);
    } catch (error) {
      errors.push(error.message);
    }
  }
  const s = settings.get();
  colors.setSaturation(s.color.enabled ? s.color.saturation : 1);
  if (errors.length > 0) throw new Error(errors[0]);
}

function setColorEnabled(enabled) {
  settings.update({ color: { enabled } });
  syncColors();
}

// ---------- résolution ----------

function stretchChoice(monitor) {
  const saved = settings.get().stretch.monitors[monitor.id];
  if (saved) return saved;
  return { width: 1440, height: 1080, scaling: 'stretch' };
}

function fullMode(monitor, choice) {
  const refresh = display.bestRefresh(monitor, choice.width, choice.height);
  if (!refresh) throw new Error(`${choice.width} × ${choice.height} n'existe pas pour cet écran. Crée-la d'abord en résolution personnalisée (panneau NVIDIA, AMD ou Intel).`);
  return { width: choice.width, height: choice.height, refresh, scaling: choice.scaling };
}

function applyStretch(monitor, choice, reason) {
  const mode = fullMode(monitor, choice);
  display.applyTemporary(monitor.gdiName, mode, monitor.normal);
  activeStretch.set(monitor.id, { mode, reason });
  refreshMonitors();
  setTimeout(() => runAction(() => colors.reassert()), DISPLAY_SETTLE_MS);
}

function revertStretch(monitorId) {
  const monitor = monitorById(monitorId);
  display.revert(monitor.gdiName);
  activeStretch.delete(monitorId);
  refreshMonitors();
  setTimeout(() => runAction(() => colors.reassert()), DISPLAY_SETTLE_MS);
}

function revertAllStretch() {
  const errors = [];
  for (const id of [...activeStretch.keys()]) {
    try {
      revertStretch(id);
    } catch (error) {
      errors.push(error.message);
    }
  }
  if (errors.length > 0) throw new Error(errors.join(' '));
}

function toggleStretchHotkey() {
  const monitor = monitorById(settings.get().selectedMonitor);
  if (activeStretch.has(monitor.id)) revertStretch(monitor.id);
  else applyStretch(monitor, stretchChoice(monitor), 'raccourci');
}

function startPending(monitorId, mode) {
  clearPending();
  pending = {
    monitorId,
    mode,
    deadline: Date.now() + CONFIRM_SECONDS * 1000,
    timer: setTimeout(() => runAction(() => resolvePending(false)), CONFIRM_SECONDS * 1000),
  };
  setTimeout(showConfirm, DISPLAY_SETTLE_MS);
}

function clearPending() {
  if (pending) clearTimeout(pending.timer);
  pending = null;
  if (confirmWin && !confirmWin.isDestroyed()) confirmWin.hide();
}

function resolvePending(keep) {
  if (!pending) return;
  const { monitorId } = pending;
  clearPending();
  if (!keep) revertStretch(monitorId);
}

// ---------- jeux ----------

function gameConfig(id) {
  return { autoStretch: false, stretch: null, monitor: null, colorPreset: null, autoBoost: false, ...settings.get().games.config[id] };
}

function allGames() {
  const s = settings.get();
  const hidden = new Set(s.games.hidden);
  const byId = new Map();
  for (const g of [...detectedGames, ...s.games.manual]) if (!hidden.has(g.id)) byId.set(g.id, g);
  return [...byId.values()].map((g) => ({ ...g, config: gameConfig(g.id) }));
}

function refreshGames() {
  const result = gamesLib.detect();
  detectedGames = result.games;
  gameErrors = result.errors;
}

function enterGame(game, pid, exe) {
  const { config } = game;
  if (config.autoStretch && config.stretch) applyStretch(monitorOrPrimary(config.monitor), config.stretch, 'jeu');
  if (config.autoBoost) {
    if (!raisedPids.has(pid)) {
      raisedPids.add(pid);
      if (!boostLib.raisePriority(pid)) setNotice('info', `${game.name} refuse la priorité haute (anti-triche) : rien de grave.`);
    }
    const prefs = settings.get().boost.gpuPrefs;
    if (!(exe in prefs)) settings.update({ boost: { gpuPrefs: { [exe]: { previous: boostLib.preferFastGpu(exe) } } } });
  }
  if (settings.get().maintenance.ramOnGame) runRamBoost();
  if (settings.get().boost.autoOnGame && settings.get().boost.closed.length === 0) {
    boostedGamePid = pid;
    return runBoost();
  }
  return null;
}

function leaveGame(game) {
  if (game.config.autoStretch) {
    const monitor = monitorOrPrimary(game.config.monitor);
    if (activeStretch.get(monitor.id)?.reason === 'jeu') revertStretch(monitor.id);
  }
}

function pollForeground() {
  if (foreground.game) playtimePending += FOREGROUND_POLL_MS / 1000;
  const pid = processes.foregroundPid();
  if (boostedGamePid && !processes.isRunning(boostedGamePid)) {
    boostedGamePid = 0;
    if (settings.get().boost.restoreOnExit && settings.get().boost.closed.length > 0) runAction(restoreBoost);
  }
  if (pid === foreground.pid) return;
  const exe = pid ? processes.exePath(pid) : null;
  const game = exe ? allGames().find((g) => gamesLib.matches(g, exe)) ?? null : null;
  const previous = foreground.game;
  foreground = { pid, game, exe };
  if (previous?.id === game?.id) return;
  runAction(async () => {
    if (previous) leaveGame(previous);
    if (game) await enterGame(game, pid, exe);
    syncColors();
    syncOverlays();
  });
}

// ---------- Game Boost ----------

function boostSkip() {
  const choices = settings.get().boost.choices;
  return new Set(Object.entries(boostLib.CATALOG).filter(([exe, info]) => !(choices[exe] ?? info.category !== 'other')).map(([exe]) => exe));
}

async function runBoost() {
  const result = await boostLib.boost(boostSkip());
  const closed = [...settings.get().boost.closed, ...result.closed];
  settings.update({ boost: { closed } });
  lastBoost = { at: Date.now(), count: result.closed.length, freed: result.freed, failed: result.failed };
  if (result.closed.length > 0) addHistory('boost', result.freed);
  return lastBoost;
}

function restoreBoost() {
  const failed = boostLib.restore(settings.get().boost.closed);
  settings.update({ boost: { closed: [] } });
  lastBoost = null;
  if (failed.length > 0) throw new Error(`Pas rouvert : ${failed.join(', ')}`);
}

// ---------- manette ----------

function syncPad() {
  const p = settings.get().pad;
  pads.setDisabled(p.disabled);
  return pads.setFilter({ wanted: p.filter, output: p.output });
}

function setPadFilter(enabled) {
  settings.update({ pad: { filter: enabled } });
  if (enabled) pads.refresh();
  return syncPad();
}

function sendPad(channel, payload) {
  if (mainWin && !mainWin.isDestroyed() && mainWin.isVisible()) mainWin.webContents.send(channel, payload);
}

// ---------- maintenance : nettoyage, RAM Boost, bouclier, temps de jeu ----------

function addHistory(kind, value) {
  const history = [...settings.get().maintenance.history, { at: Date.now(), kind, value }].slice(-MAX_HISTORY);
  settings.update({ maintenance: { history } });
}

async function runClean(ids) {
  const result = await cleaner.clean(ids);
  settings.update({ maintenance: { lastClean: Date.now() } });
  addHistory('clean', result.freed);
  return result;
}

function isGameExe(exe) {
  return allGames().some((g) => gamesLib.matches(g, exe) || (g.exe && path.basename(g.exe).toLowerCase() === exe.toLowerCase()));
}

function runRamBoost() {
  const keep = new Set([foreground.pid, boostedGamePid].filter(Boolean));
  const result = memoryLib.boost({ keep, isGame: isGameExe });
  addHistory('ram', result.freed);
  return result;
}

function enabledStartupKeys() {
  return optimizer.startupApps().filter((a) => a.enabled).map((a) => a.key);
}

// Bouclier de démarrage : un programme qui s'ajoute au démarrage est signalé (pas coupé sans toi).
function checkStartupShield() {
  const m = settings.get().maintenance;
  const apps = optimizer.startupApps().filter((a) => a.enabled);
  const keys = apps.map((a) => a.key);
  if (m.knownStartup === null || !m.shield) {
    settings.update({ maintenance: { knownStartup: keys } });
    return;
  }
  const known = new Set(m.knownStartup);
  const fresh = apps.filter((a) => !known.has(a.key) && !shieldAlerts.some((s) => s.key === a.key));
  if (fresh.length > 0) {
    shieldAlerts = [...shieldAlerts, ...fresh.map((a) => ({ key: a.key, name: a.name, exe: a.exe, editable: a.editable, at: Date.now() }))];
    for (const a of fresh) addHistory('shield', 1);
    const text = `Nouveau au démarrage : ${fresh.map((a) => a.name).join(', ')}.`;
    setNotice('info', text);
    // Jamais de notification pendant une partie : elle attend dans l'appli.
    if (!foreground.game && mainWin && !mainWin.isVisible() && Notification.isSupported()) {
      new Notification({ title: 'Prisme · Bouclier de démarrage', body: text, icon: iconPath() }).show();
    }
  }
  settings.update({ maintenance: { knownStartup: keys } });
}

function dismissShield(key, block) {
  const alert = shieldAlerts.find((s) => s.key === key);
  if (!alert) return;
  if (block) optimizer.setStartup(key, false);
  shieldAlerts = shieldAlerts.filter((s) => s.key !== key);
  settings.update({ maintenance: { knownStartup: enabledStartupKeys() } });
}

// Nettoyage auto : une fois par semaine, jamais pendant une partie.
async function maintenanceTick() {
  const m = settings.get().maintenance;
  if (!m.autoClean || foreground.game) return;
  if (m.lastClean && Date.now() - m.lastClean < AUTO_CLEAN_EVERY_MS) return;
  const ids = Object.entries(m.targets).filter(([, on]) => on).map(([id]) => id);
  if (ids.length > 0) await runClean(ids);
}

const dayKey = (time) => {
  const d = new Date(time);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
};

function flushPlaytime() {
  if (playtimePending < 1) return;
  const today = dayKey(Date.now());
  const playtime = settings.get().maintenance.playtime;
  const keep = new Set(Array.from({ length: PLAYTIME_DAYS }, (_, i) => dayKey(Date.now() - i * 86400000)));
  // null efface un jour trop vieux (fusion des réglages)
  const patch = Object.fromEntries(Object.keys(playtime).filter((d) => !keep.has(d)).map((d) => [d, null]));
  patch[today] = Math.round((playtime[today] ?? 0) + playtimePending);
  playtimePending = 0;
  settings.update({ maintenance: { playtime: patch } });
}

/** Bilan des 7 derniers jours. */
function weekReport() {
  const m = settings.get().maintenance;
  const since = Date.now() - WEEK_MS;
  const recent = m.history.filter((e) => e.at >= since);
  const sum = (kind) => recent.filter((e) => e.kind === kind).reduce((total, e) => total + e.value, 0);
  const days = Array.from({ length: 7 }, (_, i) => {
    const key = dayKey(Date.now() - (6 - i) * 86400000);
    return { day: key, seconds: (m.playtime[key] ?? 0) + (i === 6 ? playtimePending : 0) };
  });
  return {
    cleaned: sum('clean'),
    ram: sum('ram'),
    boosts: recent.filter((e) => e.kind === 'boost').length,
    shield: sum('shield'),
    days,
  };
}

// Indice Prisme : une note simple sur 100, calculée sur ce que Prisme peut vérifier.
function healthScore(junkBytes) {
  const tweaks = optimizer.list().filter((t) => t.recommended && t.available);
  const tweakPart = tweaks.length ? tweaks.filter((t) => t.on).length / tweaks.length : 1;
  const startupCount = optimizer.startupApps().filter((a) => a.enabled).length;
  const startupPart = Math.max(0, Math.min(1, (14 - startupCount) / 10));
  const junkPart = Math.max(0, Math.min(1, 1 - (junkBytes - 200 * 2 ** 20) / (3 * 2 ** 30)));
  const m = settings.get().maintenance;
  const autoPart = [m.autoClean, m.shield, m.ramOnGame || settings.get().boost.autoOnGame].filter(Boolean).length / 3;
  const parts = [
    { id: 'tweaks', label: 'Réglages conseillés', got: Math.round(tweakPart * 40), max: 40 },
    { id: 'startup', label: 'Démarrage léger', got: Math.round(startupPart * 20), max: 20, detail: `${startupCount} programme${startupCount > 1 ? 's' : ''} au démarrage` },
    { id: 'junk', label: 'Fichiers inutiles', got: Math.round(junkPart * 20), max: 20 },
    { id: 'auto', label: 'Entretien auto', got: Math.round(autoPart * 20), max: 20 },
  ];
  return { score: parts.reduce((t, p) => t + p.got, 0), parts };
}

// ---------- fenêtres par-dessus le jeu ----------

const overlayPrefs = { preload: path.join(__dirname, 'preload-overlay.js'), contextIsolation: true, sandbox: true, nodeIntegration: false, backgroundThrottling: false };

function createOverlay(kind) {
  const win = new BrowserWindow({
    width: 200,
    height: 200,
    transparent: true,
    frame: false,
    resizable: false,
    movable: kind !== 'crosshair',
    minimizable: false,
    maximizable: false,
    fullscreenable: false,
    skipTaskbar: true,
    focusable: false,
    hasShadow: false,
    show: false,
    title: `Prisme ${kind}`,
    backgroundColor: '#00000000',
    webPreferences: overlayPrefs,
  });
  win.setAlwaysOnTop(true, 'screen-saver');
  win.setIgnoreMouseEvents(true);
  win.loadFile(path.join(__dirname, 'src', 'overlay', 'overlay.html'), { query: { kind } });
  win.webContents.once('did-finish-load', () => {
    sendOverlayData(kind);
    positionOverlay(kind);
    if (!SMOKE) win.showInactive(); // jamais de vol du focus : le jeu reste devant
  });
  win.on('moved', () => saveHudPosition(kind));
  win.on('closed', () => overlays.delete(kind));
  overlays.set(kind, win);
  return win;
}

const saveTimers = {};
function saveHudPosition(kind) {
  if (kind === 'crosshair' || !hudEditing) return;
  clearTimeout(saveTimers[kind]);
  saveTimers[kind] = setTimeout(() => runAction(() => {
    const win = overlays.get(kind);
    if (!win || win.isDestroyed()) return;
    const [x, y] = win.getPosition();
    const d = screen.getDisplayMatching(win.getBounds());
    const monitor = monitors.find((m) => electronDisplayFor(m).id === d.id);
    settings.update({ hud: { [kind]: { x, y, monitor: monitor?.id ?? null } } });
  }), SAVE_POSITION_DEBOUNCE_MS);
}

function defaultHudPosition(kind, workArea, size) {
  if (kind === 'perf') return { x: workArea.x + HUD_MARGIN, y: workArea.y + HUD_MARGIN };
  if (kind === 'music') return { x: workArea.x + HUD_MARGIN, y: workArea.y + workArea.height - size.height - HUD_MARGIN };
  return { x: workArea.x + workArea.width - size.width - HUD_MARGIN, y: workArea.y + workArea.height - size.height - HUD_MARGIN };
}

const overlaySizes = {}; // kind -> { width, height } en DIP, donné par la page

function positionOverlay(kind) {
  const win = overlays.get(kind);
  if (!win || win.isDestroyed()) return;
  const s = settings.get();
  if (kind === 'crosshair') {
    const monitor = monitorOrPrimary(s.crosshair.monitor);
    const d = electronDisplayFor(monitor);
    const physical = Crosshair.extent(s.crosshair);
    const size = Math.ceil(physical / d.scaleFactor) + 2;
    // Centre exact de l'écran (pixels physiques) + décalage choisi.
    const centerX = d.bounds.x + d.bounds.width / 2 + s.crosshair.offsetX / d.scaleFactor;
    const centerY = d.bounds.y + d.bounds.height / 2 + s.crosshair.offsetY / d.scaleFactor;
    win.setBounds({ x: Math.round(centerX - size / 2), y: Math.round(centerY - size / 2), width: size, height: size });
    return;
  }
  const cfg = s.hud[kind];
  const size = overlaySizes[kind] ?? { width: 240, height: 80 };
  const monitor = monitorOrPrimary(cfg.monitor);
  const { workArea } = electronDisplayFor(monitor);
  const pos = cfg.x === null || cfg.y === null ? defaultHudPosition(kind, workArea, size) : { x: cfg.x, y: cfg.y };
  win.setBounds({ x: Math.round(pos.x), y: Math.round(pos.y), width: Math.ceil(size.width), height: Math.ceil(size.height) });
}

function overlayPayload(kind) {
  const s = settings.get();
  const base = { kind, editing: hudEditing, theme: s.theme, accent: s.theme.accent };
  if (kind === 'crosshair') {
    const d = electronDisplayFor(monitorOrPrimary(s.crosshair.monitor));
    return { ...base, crosshair: s.crosshair, scaleFactor: d.scaleFactor };
  }
  const cfg = s.hud[kind];
  if (kind === 'perf') return { ...base, cfg, stats: lastStats };
  if (kind === 'music') return { ...base, cfg, media: lastMedia };
  return { ...base, cfg, labels: Object.fromEntries(cfg.keys.map((k) => [k, keyLabel(k)])) };
}

function sendOverlayData(kind) {
  const win = overlays.get(kind);
  if (win && !win.isDestroyed()) win.webContents.send('overlay:data', overlayPayload(kind));
}

function overlayWanted(kind) {
  const s = settings.get();
  if (kind === 'crosshair') return s.crosshair.enabled && (!s.crosshair.onlyInGame || Boolean(foreground.game));
  return s.hud[kind].enabled;
}

// Crée, met à jour ou ferme chaque fenêtre selon les réglages, et démarre les mesures qu'il faut.
function syncOverlays() {
  if (SMOKE) return;
  for (const kind of ['crosshair', ...HUD_KINDS]) {
    const win = overlays.get(kind);
    if (!overlayWanted(kind)) {
      if (win && !win.isDestroyed()) win.destroy();
      continue;
    }
    if (!win || win.isDestroyed()) createOverlay(kind);
    else {
      sendOverlayData(kind);
      positionOverlay(kind);
    }
  }
  const s = settings.get();
  sysMonitor.setPingHost(s.hud.pingHost);
  if (s.hud.perf.enabled) sysMonitor.start();
  else sysMonitor.stop();
  if (s.hud.music.enabled) media.start();
  else media.stop();
  inputs.configure({ mode: s.hud.keys.mode, keys: s.hud.keys.keys });
  if (s.hud.keys.enabled) inputs.start();
  else inputs.stop();
  rebuildTrayMenu();
}

function setOverlayEnabled(kind, enabled) {
  if (kind === 'crosshair') settings.update({ crosshair: { enabled } });
  else if (HUD_KINDS.includes(kind)) settings.update({ hud: { [kind]: { enabled } } });
  else throw new Error(`Fenêtre inconnue : ${kind}`);
  syncOverlays();
}

function setHudEditing(editing) {
  hudEditing = editing;
  for (const kind of HUD_KINDS) {
    const win = overlays.get(kind);
    if (!win || win.isDestroyed()) continue;
    win.setIgnoreMouseEvents(!editing);
    win.setFocusable(editing);
    sendOverlayData(kind);
  }
}

function reassertTopmost() {
  for (const win of overlays.values()) {
    if (!win.isDestroyed() && win.isVisible()) win.setAlwaysOnTop(true, 'screen-saver');
  }
}

// ---------- état partagé avec la fenêtre ----------

function publicSettings() {
  const s = settings.get();
  const wp = s.theme.wallpaper;
  const wallpaperUrl = wp && fs.existsSync(wp) ? `${pathToFileURL(wp).href}?v=${fs.statSync(wp).mtimeMs}` : null;
  return { ...s, wallpaperUrl };
}

function publicState() {
  return {
    version: app.getVersion(),
    settings: publicSettings(),
    defaults: DEFAULTS,
    monitors: monitors.map((m) => ({ ...m, stretched: activeStretch.get(m.id) ?? null, colored: colors.isApplied(m.gdiName) })),
    nvidia: { available: nvapi.available(), reason: nvapi.unavailableReason() },
    pending: pending && { monitorId: pending.monitorId, mode: pending.mode, deadline: pending.deadline, seconds: CONFIRM_SECONDS, label: modeLabel(pending.mode) },
    games: allGames(),
    gameErrors,
    foreground: foreground.game ? { id: foreground.game.id, name: foreground.game.name } : null,
    boost: { closed: settings.get().boost.closed, last: lastBoost, catalog: boostLib.CATALOG, categories: boostLib.CATEGORIES },
    optimizerBackup: optimizer.hasBackup(),
    hudEditing,
    notice,
    hotkeyErrors,
    update: updateState,
    pad: pads.status(),
    shield: shieldAlerts,
  };
}

function modeLabel(mode) {
  return `${mode.width} × ${mode.height} · ${mode.refresh} Hz · ${SCALING_LABELS[mode.scaling]}`;
}

function broadcastState() {
  if (!mainWin || mainWin.isDestroyed()) return;
  const state = publicState();
  mainWin.webContents.send('state', state);
  if (confirmWin && !confirmWin.isDestroyed()) confirmWin.webContents.send('state', state);
  rebuildTrayMenu();
}

// ---------- fenêtres de l'appli ----------

const securePrefs = { preload: path.join(__dirname, 'preload.js'), contextIsolation: true, sandbox: true, nodeIntegration: false };

function createMainWindow() {
  mainWin = new BrowserWindow({
    width: MAIN.width,
    height: MAIN.height,
    minWidth: MAIN.minWidth,
    minHeight: MAIN.minHeight,
    frame: false,
    show: false,
    title: 'Prisme',
    icon: iconPath(),
    backgroundColor: '#00000000',
    backgroundMaterial: 'acrylic',
    webPreferences: securePrefs,
  });
  mainWin.loadFile(path.join(__dirname, 'src', 'app.html'));
  mainWin.on('close', (event) => {
    if (quitting) return;
    event.preventDefault();
    if (settings.get().app.closeToTray) mainWin.hide();
    else app.quit();
  });
  mainWin.on('maximize', () => mainWin.webContents.send('window:maximized', true));
  mainWin.on('unmaximize', () => mainWin.webContents.send('window:maximized', false));
  mainWin.on('session-end', restoreBeforeExit);
}

function createConfirmWindow() {
  confirmWin = new BrowserWindow({
    width: CONFIRM.width,
    height: CONFIRM.height,
    frame: false,
    resizable: false,
    minimizable: false,
    maximizable: false,
    fullscreenable: false,
    skipTaskbar: true,
    show: false,
    title: 'Prisme',
    icon: iconPath(),
    backgroundColor: '#00000000',
    backgroundMaterial: 'acrylic',
    webPreferences: securePrefs,
  });
  confirmWin.setAlwaysOnTop(true, 'screen-saver');
  confirmWin.loadFile(path.join(__dirname, 'src', 'confirm.html'));
  confirmWin.on('close', (event) => {
    if (quitting) return;
    event.preventDefault();
    if (pending) runAction(() => resolvePending(false));
  });
}

function showConfirm() {
  if (!pending) return;
  const { workArea } = electronDisplayFor(monitorById(pending.monitorId));
  confirmWin.setBounds({
    x: Math.round(workArea.x + (workArea.width - CONFIRM.width) / 2),
    y: Math.round(workArea.y + (workArea.height - CONFIRM.height) / 2),
    width: CONFIRM.width,
    height: CONFIRM.height,
  });
  broadcastState();
  confirmWin.show();
  confirmWin.focus();
}

function showMain() {
  if (mainWin.isMinimized()) mainWin.restore();
  mainWin.show();
  mainWin.focus();
}

// ---------- zone de notification ----------

function rebuildTrayMenu() {
  if (!tray) return;
  const s = settings.get();
  const check = (label, checked, click, accelerator) => ({ label, type: 'checkbox', checked, click: () => runAction(click), accelerator, registerAccelerator: false });
  tray.setContextMenu(Menu.buildFromTemplate([
    { label: 'Ouvrir Prisme', click: showMain },
    { type: 'separator' },
    check('Couleurs', s.color.enabled, hotkeyActions.color, s.hotkeys.color),
    check('Viseur', s.crosshair.enabled, hotkeyActions.crosshair, s.hotkeys.crosshair),
    check('HUD performance', s.hud.perf.enabled, () => setOverlayEnabled('perf', !s.hud.perf.enabled)),
    check('HUD musique', s.hud.music.enabled, () => setOverlayEnabled('music', !s.hud.music.enabled)),
    check('HUD entrées', s.hud.keys.enabled, () => setOverlayEnabled('keys', !s.hud.keys.enabled)),
    check('Déplacer les HUD', hudEditing, hotkeyActions.hudEdit, s.hotkeys.hudEdit),
    { type: 'separator' },
    { label: 'Résolution normale', enabled: activeStretch.size > 0, click: () => runAction(revertAllStretch) },
    s.boost.closed.length > 0
      ? { label: `Rouvrir les applis fermées (${s.boost.closed.length})`, click: () => runAction(restoreBoost) }
      : { label: 'Game Boost', click: () => runAction(runBoost) },
    { type: 'separator' },
    { label: 'Quitter Prisme', click: () => app.quit() },
  ]));
}

function createTray() {
  tray = new Tray(nativeImage.createFromPath(path.join(__dirname, 'build', 'tray.png')));
  tray.setToolTip('Prisme');
  tray.on('click', showMain);
  rebuildTrayMenu();
}

// ---------- raccourcis ----------

function registerHotkeys() {
  unregisterHotkeys();
  const s = settings.get();
  for (const [name, accelerator] of Object.entries(s.hotkeys)) {
    hotkeyErrors[name] = null;
    if (!accelerator) continue;
    try {
      if (globalShortcut.register(accelerator, () => runAction(hotkeyActions[name]))) registeredHotkeys.push(accelerator);
      else hotkeyErrors[name] = 'Déjà pris par une autre appli.';
    } catch {
      hotkeyErrors[name] = 'Raccourci invalide.';
    }
  }
}

function unregisterHotkeys() {
  for (const accelerator of registeredHotkeys) globalShortcut.unregister(accelerator);
  registeredHotkeys = [];
}

function applyLoginItem(enabled) {
  const args = app.isPackaged ? ['--hidden'] : [app.getAppPath(), '--hidden'];
  app.setLoginItemSettings({ openAtLogin: enabled, path: process.execPath, args });
}

// ---------- mises à jour ----------

let autoUpdater = null;
function setupUpdater() {
  if (!app.isPackaged || SMOKE) return;
  ({ autoUpdater } = require('electron-updater'));
  autoUpdater.autoDownload = true;
  autoUpdater.autoInstallOnAppQuit = true;
  const set = (patch) => {
    updateState = { ...updateState, ...patch };
    broadcastState();
  };
  autoUpdater.on('checking-for-update', () => set({ status: 'checking', error: null }));
  autoUpdater.on('update-available', (info) => set({ status: 'downloading', version: info.version }));
  autoUpdater.on('update-not-available', () => set({ status: 'latest' }));
  autoUpdater.on('update-downloaded', (info) => set({ status: 'ready', version: info.version }));
  autoUpdater.on('error', (error) => set({ status: 'error', error: error.message.split('\n')[0] }));
  const check = () => {
    if (settings.get().app.autoUpdate) autoUpdater.checkForUpdates().catch(() => {});
  };
  check();
  timers.push(setInterval(check, UPDATE_CHECK_MS));
}

// ---------- IPC ----------

function handle(channel, fn) {
  ipcMain.handle(channel, (_event, ...args) => guarded(() => fn(...args)));
}

function registerIpc() {
  handle('init', () => null);
  handle('settings:set', (patch) => {
    if (patch.app && 'launchAtLogin' in patch.app) applyLoginItem(patch.app.launchAtLogin);
    settings.update(patch);
    if (patch.hotkeys) registerHotkeys();
    if (patch.crosshair || patch.hud || patch.theme) syncOverlays();
    if (patch.color || patch.games) syncColors();
    if (patch.pad) syncPad();
    if (patch.maintenance && 'shield' in patch.maintenance) checkStartupShield();
    return null;
  });

  handle('color:enable', (enabled) => setColorEnabled(Boolean(enabled)));
  handle('color:set', (monitorId, values) => {
    monitorById(monitorId);
    settings.update({ color: { monitors: { [monitorId]: values } } });
    syncColors();
  });
  handle('color:saturation', (value) => {
    settings.update({ color: { saturation: value } });
    syncColors();
  });
  handle('capture:screen', async (monitorId) => {
    const monitor = monitorById(monitorId);
    const d = electronDisplayFor(monitor);
    const width = Math.min(MAX_CAPTURE_WIDTH, Math.round(d.bounds.width * d.scaleFactor));
    const height = Math.round(width * (d.bounds.height / d.bounds.width));
    mainWin.setContentProtection(true); // la fenêtre de Prisme n'apparaît pas sur la capture
    try {
      const sources = await desktopCapturer.getSources({ types: ['screen'], thumbnailSize: { width, height } });
      const source = sources.find((src) => src.display_id === String(d.id)) ?? sources[0];
      if (!source) throw new Error('Capture d\'écran impossible.');
      return source.thumbnail.toDataURL();
    } finally {
      mainWin.setContentProtection(false);
    }
  });

  handle('stretch:test', (monitorId, choice) => {
    const monitor = monitorById(monitorId);
    display.testMode(monitor.gdiName, fullMode(monitor, choice), { reference: monitor.normal });
    return true;
  });
  handle('stretch:apply', (monitorId, choice) => {
    const monitor = monitorById(monitorId);
    settings.update({ stretch: { monitors: { [monitorId]: choice } } });
    applyStretch(monitor, choice, 'app');
    startPending(monitorId, activeStretch.get(monitorId).mode);
  });
  handle('stretch:revert', (monitorId) => {
    if (pending && pending.monitorId === monitorId) clearPending();
    if (monitorId) revertStretch(monitorId);
    else revertAllStretch();
  });
  handle('confirm:answer', (keep) => resolvePending(Boolean(keep)));

  handle('overlay:enable', (kind, enabled) => setOverlayEnabled(kind, Boolean(enabled)));
  handle('hud:edit', (editing) => setHudEditing(Boolean(editing)));

  handle('games:refresh', () => refreshGames());
  handle('games:add', async (exePath) => {
    let file = exePath;
    if (!file) {
      const { canceled, filePaths } = await dialog.showOpenDialog(mainWin, {
        title: 'Choisis l\'exe du jeu',
        properties: ['openFile'],
        filters: [{ name: 'Jeu', extensions: ['exe'] }],
      });
      if (canceled || filePaths.length === 0) return null;
      [file] = filePaths;
    }
    if (!fs.existsSync(file) || !file.toLowerCase().endsWith('.exe')) throw new Error('Choisis un fichier .exe.');
    const game = gamesLib.manualGame(file);
    const s = settings.get();
    settings.update({ games: { manual: [...s.games.manual.filter((g) => g.id !== game.id), game], hidden: s.games.hidden.filter((id) => id !== game.id) } });
    return game.id;
  });
  // Programmes ouverts avec une fenêtre (pour ajouter un jeu lancé sans chercher son exe).
  handle('games:running', () => {
    const windowsDir = (process.env.SystemRoot ?? 'C:\\Windows').toLowerCase();
    const known = allGames();
    const seen = new Map();
    for (const pid of processes.pidsWithVisibleWindows()) {
      if (pid === process.pid) continue;
      const exe = processes.exePath(pid);
      if (!exe || exe.toLowerCase().startsWith(windowsDir) || seen.has(exe.toLowerCase())) continue;
      if (path.basename(exe).toLowerCase().startsWith('prisme')) continue;
      seen.set(exe.toLowerCase(), { exe, name: path.basename(exe, '.exe'), known: known.some((g) => gamesLib.matches(g, exe)) });
    }
    return [...seen.values()].sort((a, b) => a.name.localeCompare(b.name, 'fr'));
  });
  handle('games:config', (id, patch) => {
    settings.update({ games: { config: { [id]: { ...gameConfig(id), ...patch } } } });
    // Auto boost coupé : la préférence de carte graphique de ce jeu revient comme avant.
    if (patch.autoBoost === false) {
      const game = allGames().find((g) => g.id === id);
      const removal = {};
      for (const [exe, entry] of Object.entries(settings.get().boost.gpuPrefs)) {
        if (!game || !gamesLib.matches(game, exe)) continue;
        boostLib.restoreGpu(exe, entry.previous);
        removal[exe] = null;
      }
      if (Object.keys(removal).length > 0) settings.update({ boost: { gpuPrefs: removal } });
    }
    syncColors();
  });
  handle('games:hide', (id) => {
    const s = settings.get();
    settings.update({ games: { hidden: [...new Set([...s.games.hidden, id])], manual: s.games.manual.filter((g) => g.id !== id) } });
  });

  handle('boost:scan', () => boostLib.scan().map(({ pids, ...rest }) => ({ ...rest, count: pids.length })));
  handle('boost:now', () => runBoost());
  handle('boost:restore', () => restoreBoost());

  handle('opt:list', () => ({ tweaks: optimizer.list(), startup: optimizer.startupApps() }));
  handle('opt:apply', (id) => optimizer.apply(id));
  handle('opt:undo', (id) => optimizer.undo(id));
  handle('opt:undoAll', () => optimizer.undoAll());
  handle('opt:startup', (key, enabled) => optimizer.setStartup(key, Boolean(enabled)));
  handle('opt:shaderSize', () => optimizer.shaderCacheSize());
  handle('opt:shaderClean', () => optimizer.cleanShaderCache());

  handle('pad:watch', (on) => pads.setWatching(Boolean(on)));
  handle('pad:refresh', () => pads.refresh());
  handle('pad:filter', (on) => setPadFilter(Boolean(on)));
  handle('pad:output', (output) => {
    settings.update({ pad: { output } });
    return syncPad();
  });
  handle('pad:disable', (id, disabled) => {
    if (!PadButtons.isButton(id)) throw new Error(`Touche inconnue : ${id}`);
    const list = settings.get().pad.disabled.filter((x) => x !== id);
    settings.update({ pad: { disabled: disabled ? [...list, id] : list } });
    pads.setDisabled(settings.get().pad.disabled);
  });
  handle('pad:enableAll', () => {
    settings.update({ pad: { disabled: [] } });
    pads.setDisabled([]);
  });
  handle('pad:paddle', (paddle, id) => {
    if (!PadButtons.PADDLES.includes(paddle)) throw new Error('Palette inconnue.');
    settings.update({ pad: { paddles: { [paddle]: id && PadButtons.isButton(id) ? id : null } } });
  });
  handle('pad:counters', () => pads.counters());

  handle('opt:overview', async () => {
    const junk = await cleaner.scan();
    const junkTotal = Object.values(junk).reduce((a, b) => a + b, 0);
    return { junk, junkTotal, health: healthScore(junkTotal), memory: memoryLib.memoryStatus(), week: weekReport(), engine: engine.list(), targets: cleaner.TARGETS };
  });
  handle('clean:run', (ids) => runClean(ids.filter((id) => cleaner.TARGETS[id])));
  handle('ram:boost', () => runRamBoost());
  handle('engine:apply', (id) => engine.apply(id));
  handle('engine:undo', (id) => engine.undo(id));
  handle('shield:answer', (key, block) => dismissShield(key, Boolean(block)));

  handle('wallpaper:pick', async () => {
    const { canceled, filePaths } = await dialog.showOpenDialog(mainWin, {
      title: 'Choisir un fond d\'écran',
      properties: ['openFile'],
      filters: [{ name: 'Images', extensions: IMAGE_EXTENSIONS }],
    });
    if (canceled || filePaths.length === 0) return null;
    settings.update({ theme: { id: 'image', wallpaper: filePaths[0] } });
    return filePaths[0];
  });
  handle('file:icon', async (file) => {
    if (!file || !fs.existsSync(file)) return null;
    return (await app.getFileIcon(file, { size: 'large' })).toDataURL();
  });
  handle('update:check', async () => {
    if (!autoUpdater) throw new Error('Les mises à jour marchent dans l\'appli installée.');
    await autoUpdater.checkForUpdates();
  });
  handle('update:install', () => {
    if (updateState.status !== 'ready') throw new Error('Pas de mise à jour prête.');
    quitting = true;
    restoreBeforeExit();
    autoUpdater.quitAndInstall(true, true);
  });
  handle('open:external', (url) => {
    if (!/^https:\/\/(github\.com|lrclib\.net|www\.xbox\.com|apps\.microsoft\.com)\//.test(url)) throw new Error('Lien refusé.');
    return shell.openExternal(url);
  });

  ipcMain.on('hotkey:capture', (_event, capturing) => {
    if (capturing) unregisterHotkeys();
    else registerHotkeys();
  });
  ipcMain.on('window:minimize', () => mainWin.minimize());
  ipcMain.on('window:maximize', () => (mainWin.isMaximized() ? mainWin.unmaximize() : mainWin.maximize()));
  ipcMain.on('window:close', () => mainWin.close());

  ipcMain.on('overlay:ready', (event) => {
    const kind = [...overlays].find(([, w]) => w.webContents === event.sender)?.[0];
    if (kind) sendOverlayData(kind);
  });
  ipcMain.on('overlay:size', (event, width, height) => {
    const kind = [...overlays].find(([, w]) => w.webContents === event.sender)?.[0];
    if (!kind || kind === 'crosshair') return;
    overlaySizes[kind] = { width, height };
    positionOverlay(kind);
  });
  ipcMain.on('overlay:scale', (event, scale) => {
    const kind = [...overlays].find(([, w]) => w.webContents === event.sender)?.[0];
    if (!kind || kind === 'crosshair' || !hudEditing) return;
    runAction(() => {
      settings.update({ hud: { [kind]: { scale: Math.round(Math.min(2.5, Math.max(0.5, scale)) * 100) / 100 } } });
      sendOverlayData(kind);
    });
  });
}

// ---------- démarrage et sortie ----------

let restored = false;
function restoreBeforeExit() {
  if (restored) return;
  restored = true;
  for (const t of timers) clearInterval(t);
  try {
    colors.restoreAll();
  } catch (error) {
    console.error('[Prisme] couleurs', error);
  }
  try {
    revertAllStretch();
  } catch (error) {
    console.error('[Prisme] résolution', error);
  }
  sysMonitor?.stop();
  media?.stop();
  inputs?.stop();
  pads?.stopAll();
  try {
    flushPlaytime();
  } catch (error) {
    console.error('[Prisme] temps de jeu', error);
  }
}

app.on('second-instance', () => showMain());
app.on('before-quit', () => {
  quitting = true;
  restoreBeforeExit();
});
app.on('will-quit', () => globalShortcut.unregisterAll());
app.on('window-all-closed', () => {});

async function smokeCheck() {
  const errors = [];
  mainWin.webContents.on('console-message', (event) => {
    if (event.level === 'error') errors.push(event.message);
  });
  await new Promise((resolve) => mainWin.webContents.once('did-finish-load', resolve));
  await new Promise((resolve) => setTimeout(resolve, 1500));
  const pages = await mainWin.webContents.executeJavaScript(`(async () => {
    const out = [];
    for (const item of document.querySelectorAll('.nav-item')) {
      item.click();
      await new Promise((r) => setTimeout(r, 250));
      const page = document.querySelector('.page.active');
      out.push({ page: item.dataset.page, children: page ? page.querySelectorAll('*').length : 0 });
    }
    return out;
  })()`);
  const padWorker = await PadService.ping().catch((error) => error.message);
  const result = { ok: errors.length === 0 && pages.every((p) => p.children > 5) && padWorker === true, errors, pages, padWorker, monitors: monitors.length, games: allGames().length, nvidia: nvapi.available(), packaged: app.isPackaged };
  console.log(`SMOKE ${JSON.stringify(result)}`);
  app.exit(result.ok ? 0 : 1);
}

app.whenReady().then(() => {
  settings = new Settings(path.join(userData, 'settings.json'));
  colors = new ColorService(path.join(userData, 'color-backup.json'));
  optimizer = new Optimizer(path.join(userData, 'optimizer-backup.json'), { registry, system: realSystem });
  if (!SMOKE && colors.recoverFromCrash()) setNotice('info', 'Prisme s\'était fermé d\'un coup : les couleurs d\'origine ont été remises.');

  sysMonitor = new SystemMonitor((sample) => {
    lastStats = sample;
    sendOverlayData('perf');
    if (mainWin && !mainWin.isDestroyed() && mainWin.isVisible()) mainWin.webContents.send('stats', sample);
  });
  let lastCoverKey = null;
  media = new MediaWatcher({
    fetchImpl: (url, init) => net.fetch(url, init),
    onUpdate: (current) => {
      // La pochette (lourde) ne part qu'au changement de morceau.
      const key = current.track?.key ?? null;
      lastMedia = { ...current, cover: key !== lastCoverKey ? current.cover : undefined };
      if (current.cover) lastCoverKey = key;
      sendOverlayData('music');
    },
  });
  engine = new EngineTweaks({
    backupFile: path.join(userData, 'engine-backup.json'),
    documents: app.getPath('documents'),
    isRunning: (exe) => processes.list().some((p) => p.exe.toLowerCase() === exe),
  });
  pads = new PadService({
    onState: (state) => sendPad('pad:state', { ...state, counters: pads.counters() }),
    onPress: (press) => sendPad('pad:press', press),
    onStatus: broadcastState,
    hidhideInstalled: () => {
      try {
        return registry.read('HKLM\\SYSTEM\\CurrentControlSet\\Services\\HidHide', 'Start') !== null;
      } catch {
        return false;
      }
    },
  });
  inputs = new InputWatcher((state) => {
    const win = overlays.get('keys');
    if (win && !win.isDestroyed()) win.webContents.send('overlay:data', { kind: 'keys', input: state });
  });

  refreshMonitors();
  refreshGames();
  registerIpc();
  createMainWindow();

  if (SMOKE) {
    smokeCheck().catch((error) => {
      console.log(`SMOKE ${JSON.stringify({ ok: false, errors: [error.message] })}`);
      app.exit(1);
    });
    return;
  }

  createConfirmWindow();
  createTray();
  registerHotkeys();
  runAction(async () => {
    await pads.refresh();
    await syncPad();
    checkStartupShield();
  });
  timers.push(setInterval(() => runAction(() => pads.poll()), PAD_POLL_MS));
  timers.push(setInterval(() => runAction(checkStartupShield), SHIELD_CHECK_MS));
  timers.push(setInterval(() => runAction(maintenanceTick), MAINTENANCE_CHECK_MS));
  timers.push(setInterval(() => runAction(flushPlaytime), PLAYTIME_FLUSH_MS));
  setTimeout(() => runAction(maintenanceTick), 5 * 60 * 1000);
  applyLoginItem(settings.get().app.launchAtLogin);
  runAction(() => {
    syncColors();
    syncOverlays();
  });
  timers.push(setInterval(pollForeground, FOREGROUND_POLL_MS));
  timers.push(setInterval(() => runAction(() => colors.reassert()), COLOR_REASSERT_MS));
  timers.push(setInterval(reassertTopmost, TOPMOST_REASSERT_MS));
  screen.on('display-added', scheduleMonitorRefresh);
  screen.on('display-removed', scheduleMonitorRefresh);
  screen.on('display-metrics-changed', scheduleMonitorRefresh);
  setupUpdater();
  if (!process.argv.includes('--hidden')) mainWin.once('ready-to-show', () => mainWin.show());
});
