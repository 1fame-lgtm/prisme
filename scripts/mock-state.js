'use strict';

// État de l'appli fabriqué à partir des vraies données du PC, en LECTURE SEULE (écrans, jeux, applis,
// réglages Windows), pour les captures sans fenêtre de scripts/shots.py. Ne change rien sur le PC.

const os = require('node:os');
const path = require('node:path');
const display = require('../lib/display');
const games = require('../lib/games');
const boost = require('../lib/boost');
const registry = require('../lib/registry');
const { Optimizer } = require('../lib/optimizer');
const { realSystem } = require('../lib/system');
const { DEFAULTS } = require('../lib/store');
const cleanerLib = require('../lib/cleaner');
const memoryLib = require('../lib/memory');
const engineLib = require('../lib/engine');
const pkg = require('../package.json');

const monitors = display.listMonitors().map((m) => ({ ...m, stretched: null, colored: false }));
const detected = games.detect();
const all = detected.games.map((g) => ({ ...g, config: { autoStretch: false, stretch: null, monitor: null, colorPreset: null, autoBoost: false } }));
if (all[0]) all[0].config = { autoStretch: true, stretch: { width: 1440, height: 1080, scaling: 'stretch' }, monitor: null, colorPreset: 'eclat', autoBoost: true };

// fichier de sauvegarde jamais écrit : on ne fait que lire
const optimizer = new Optimizer(path.join(os.tmpdir(), 'prisme-shots-backup.json'), { registry, system: realSystem });

const settings = structuredClone(DEFAULTS);
settings.selectedMonitor = monitors.find((m) => m.primary)?.id ?? monitors[0].id;

const state = {
  version: pkg.version,
  settings: { ...settings, wallpaperUrl: null },
  defaults: DEFAULTS,
  monitors,
  nvidia: { available: true, reason: null },
  pending: null,
  games: all,
  gameErrors: detected.errors,
  foreground: all[0] ? { id: all[0].id, name: all[0].name } : null,
  boost: { closed: [], last: null, catalog: boost.CATALOG, categories: boost.CATEGORIES },
  optimizerBackup: false,
  hudEditing: false,
  notice: null,
  hotkeyErrors: { color: null, crosshair: null, hud: null, hudEdit: 'Déjà pris par une autre appli.', stretch: null },
  update: { status: 'latest', version: null, error: null },
  pad: {
    pad: { key: '054c:09cc', name: 'DualShock 4', layout: 'ps', connection: 'usb', paddles: [] },
    xinput: false,
    bus: { installed: true, ok: true },
    hidhide: false,
    filter: { running: false, mode: null, error: null, wanted: false, output: 'xbox' },
  },
  shield: [{ key: 'HKCU|Run|Exemple', name: 'Exemple Updater', exe: null, editable: true, at: Date.now() }],
};
state.settings.pad = { ...settings.pad, disabled: ['l3'], paddles: { p2: 'r1' } };

// Indice, nettoyage, mémoire, moteur : vraies valeurs lues, semaine inventée (aucun historique écrit).
async function overview() {
  const junk = await cleanerLib.scan();
  const junkTotal = Object.values(junk).reduce((a, b) => a + b, 0);
  const day = (i) => new Date(Date.now() - (6 - i) * 86400000).toISOString().slice(0, 10);
  const oneDrive = path.join(os.homedir(), 'OneDrive', 'Documents');
  const documents = require('node:fs').existsSync(oneDrive) ? oneDrive : path.join(os.homedir(), 'Documents');
  const engine = new engineLib.EngineTweaks({ backupFile: path.join(os.tmpdir(), 'prisme-shots-engine.json'), documents, isRunning: () => false });
  return {
    junk,
    junkTotal,
    health: { score: 64, parts: [
      { id: 'tweaks', label: 'Réglages conseillés', got: 31, max: 40 },
      { id: 'startup', label: 'Démarrage léger', got: 0, max: 20, detail: '21 programmes au démarrage' },
      { id: 'junk', label: 'Fichiers inutiles', got: 13, max: 20 },
      { id: 'auto', label: 'Entretien auto', got: 20, max: 20 },
    ] },
    memory: memoryLib.memoryStatus(),
    week: { cleaned: 1.3 * 2 ** 30, ram: 2.1 * 2 ** 30, boosts: 5, shield: 1, days: [0, 2.4, 1.1, 0, 3.6, 4.2, 1.5].map((h, i) => ({ day: day(i), seconds: Math.round(h * 3600) })) },
    engine: engine.list(),
    targets: cleanerLib.TARGETS,
  };
}

(async () => {
const out = {
  state,
  optOverview: await overview(),
  optList: { tweaks: optimizer.list(), startup: optimizer.startupApps() },
  boostScan: boost.scan().map(({ pids, ...rest }) => ({ ...rest, count: pids.length })),
  gamesRunning: [],
};
process.stdout.write(JSON.stringify(out));
})();
