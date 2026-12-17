'use strict';

// Optimiseur : réglages Windows utiles en jeu, tous faisables SANS droits admin (registre de l'utilisateur,
// paramètres système de la session, plan d'alimentation). Avant chaque changement, la valeur d'origine est
// gardée dans optimizer-backup.json : chaque réglage s'annule seul, et « Tout annuler » remet tout comme avant.

const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');

const CDM = 'HKCU\\Software\\Microsoft\\Windows\\CurrentVersion\\ContentDeliveryManager';
const ADVANCED = 'HKCU\\Software\\Microsoft\\Windows\\CurrentVersion\\Explorer\\Advanced';
const GPU_PREFS = 'HKCU\\Software\\Microsoft\\DirectX\\UserGpuPreferences';
const GLOBAL_GPU_VALUE = 'DirectXUserGlobalSettings';
const RUN_KEY = 'HKCU\\Software\\Microsoft\\Windows\\CurrentVersion\\Run';
const RUN_KEY_MACHINE = 'HKLM\\Software\\Microsoft\\Windows\\CurrentVersion\\Run';
const APPROVED = 'HKCU\\Software\\Microsoft\\Windows\\CurrentVersion\\Explorer\\StartupApproved';
const HIGH_PERFORMANCE_PLAN = '8c5e7fda-e8bf-4a96-9a85-a6e23a8c635c';
const APPROVED_ENABLED = '02';
const APPROVED_DISABLED = '03';
const APPROVED_PADDING = '00'.repeat(11);

const dword = (path_, name, data) => ({ path: path_, name, value: { type: 'dword', data } });

// Paramètres système appliqués tout de suite (sans redémarrer la session).
const SPI = {
  mouse: 'mouse',
  stickyKeys: 'stickyKeys',
  filterKeys: 'filterKeys',
  toggleKeys: 'toggleKeys',
};
const HOTKEY_ACTIVE = 0x4; // SKF_ / FKF_ / TKF_HOTKEYACTIVE

/**
 * Chaque réglage : des valeurs de registre et/ou un paramètre système, avec la valeur visée.
 * `recommended` : coché par « Appliquer le conseillé ».
 */
const TWEAKS = [
  {
    id: 'game-mode',
    group: 'Jeu',
    title: 'Mode Jeu de Windows',
    detail: 'Windows donne la priorité au jeu et repousse ses mises à jour pendant que tu joues.',
    recommended: true,
    values: [dword('HKCU\\Software\\Microsoft\\GameBar', 'AutoGameModeEnabled', 1), dword('HKCU\\Software\\Microsoft\\GameBar', 'AllowAutoGameMode', 1)],
  },
  {
    id: 'game-dvr',
    group: 'Jeu',
    title: 'Pas d\'enregistrement en arrière-plan',
    detail: 'Coupe l\'enregistrement permanent de la Xbox Game Bar, qui coûte des images par seconde.',
    recommended: true,
    values: [dword('HKCU\\System\\GameConfigStore', 'GameDVR_Enabled', 0), dword('HKCU\\Software\\Microsoft\\Windows\\CurrentVersion\\GameDVR', 'AppCaptureEnabled', 0)],
  },
  {
    id: 'windowed-games',
    group: 'Jeu',
    title: 'Jeux en fenêtre optimisés + fréquence variable',
    detail: 'Moins de latence en plein écran fenêtré, et G-Sync / FreeSync dans les jeux qui ne le gèrent pas seuls.',
    recommended: true,
    gpuFlags: { SwapEffectUpgradeEnable: '1', VRROptimizeEnable: '1' },
  },
  {
    id: 'accessibility-keys',
    group: 'Clavier et souris',
    title: 'Pas de touches rémanentes en plein match',
    detail: 'Appuyer 5 fois sur Maj (ou garder Maj droite) n\'ouvre plus la fenêtre d\'accessibilité.',
    recommended: true,
    spi: [SPI.stickyKeys, SPI.filterKeys, SPI.toggleKeys],
  },
  {
    id: 'mouse-acceleration',
    group: 'Clavier et souris',
    title: 'Pas d\'accélération de la souris',
    detail: 'Le curseur bouge toujours de la même distance pour le même geste (« Améliorer la précision » décoché).',
    recommended: true,
    spi: [SPI.mouse],
  },
  {
    id: 'tips-ads',
    group: 'Windows',
    title: 'Pas de pubs ni d\'astuces Windows',
    detail: 'Coupe les suggestions du menu Démarrer, les applis installées en douce et les astuces pop-up.',
    recommended: true,
    values: [
      dword(CDM, 'SubscribedContent-338388Enabled', 0),
      dword(CDM, 'SubscribedContent-338389Enabled', 0),
      dword(CDM, 'SubscribedContent-353694Enabled', 0),
      dword(CDM, 'SubscribedContent-353696Enabled', 0),
      dword(CDM, 'SubscribedContent-310093Enabled', 0),
      dword(CDM, 'SystemPaneSuggestionsEnabled', 0),
      dword(CDM, 'SoftLandingEnabled', 0),
      dword(CDM, 'SilentInstalledAppsEnabled', 0),
      dword(ADVANCED, 'ShowSyncProviderNotifications', 0),
      dword(ADVANCED, 'Start_IrisRecommendations', 0),
      dword('HKCU\\Software\\Microsoft\\Windows\\CurrentVersion\\UserProfileEngagement', 'ScoobeSystemSettingEnabled', 0),
    ],
  },
  {
    id: 'background-apps',
    group: 'Windows',
    title: 'Applis du Store en pause en arrière-plan',
    detail: 'Les applis du Microsoft Store ne tournent plus quand elles sont fermées (leurs notifications peuvent attendre).',
    recommended: false,
    values: [
      dword('HKCU\\Software\\Microsoft\\Windows\\CurrentVersion\\BackgroundAccessApplications', 'GlobalUserDisabled', 1),
      dword('HKCU\\Software\\Microsoft\\Windows\\CurrentVersion\\Search', 'BackgroundAppGlobalToggle', 0),
    ],
  },
  {
    id: 'transparency',
    group: 'Windows',
    title: 'Sans effets de transparence',
    detail: 'La barre des tâches et les menus deviennent opaques : un peu moins de travail pour la carte graphique.',
    recommended: false,
    values: [dword('HKCU\\Software\\Microsoft\\Windows\\CurrentVersion\\Themes\\Personalize', 'EnableTransparency', 0)],
  },
  {
    id: 'power-plan',
    group: 'Énergie',
    title: 'Plan d\'alimentation « Performances élevées »',
    detail: 'Le processeur ne baisse plus sa vitesse pour économiser. Sur un portable, la batterie dure moins.',
    recommended: false,
    power: HIGH_PERFORMANCE_PLAN,
  },
];

// ---------- DirectXUserGlobalSettings : « Clé=Valeur; » ----------

function parseFlags(text) {
  const out = {};
  for (const part of (text ?? '').split(';')) {
    const [k, v] = part.split('=');
    if (k) out[k] = v ?? '';
  }
  return out;
}

const formatFlags = (flags) => Object.entries(flags).map(([k, v]) => `${k}=${v};`).join('');

// ---------- caches de shaders ----------

function shaderCacheFolders() {
  const local = process.env.LOCALAPPDATA ?? path.join(os.homedir(), 'AppData', 'Local');
  const localLow = path.join(os.homedir(), 'AppData', 'LocalLow');
  return [
    path.join(local, 'D3DSCache'),
    path.join(local, 'NVIDIA', 'DXCache'),
    path.join(local, 'NVIDIA', 'GLCache'),
    path.join(localLow, 'NVIDIA', 'PerDriverVersion', 'DXCache'),
    path.join(localLow, 'NVIDIA', 'PerDriverVersion', 'GLCache'),
    path.join(local, 'AMD', 'DxCache'),
    path.join(local, 'AMD', 'DxcCache'),
    path.join(local, 'AMD', 'VkCache'),
    path.join(local, 'AMD', 'GLCache'),
    path.join(local, 'Intel', 'ShaderCache'),
  ];
}

async function folderSize(dir) {
  let total = 0;
  let entries;
  try {
    entries = await fs.promises.readdir(dir, { withFileTypes: true });
  } catch (error) {
    if (error.code === 'ENOENT') return 0;
    throw error;
  }
  for (const entry of entries) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) total += await folderSize(full);
    else if (entry.isFile()) total += (await fs.promises.stat(full)).size;
  }
  return total;
}

// Fichiers en cours d'utilisation (jeu ouvert) : laissés en place, comptés à part.
async function emptyFolder(dir) {
  const result = { freed: 0, locked: 0 };
  let entries;
  try {
    entries = await fs.promises.readdir(dir, { withFileTypes: true });
  } catch (error) {
    if (error.code === 'ENOENT') return result;
    throw error;
  }
  for (const entry of entries) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      const sub = await emptyFolder(full);
      result.freed += sub.freed;
      result.locked += sub.locked;
      await fs.promises.rmdir(full).catch(() => {});
      continue;
    }
    const { size } = await fs.promises.stat(full);
    try {
      await fs.promises.unlink(full);
      result.freed += size;
    } catch (error) {
      if (error.code !== 'EBUSY' && error.code !== 'EPERM' && error.code !== 'EACCES') throw error;
      result.locked++;
    }
  }
  return result;
}

// ---------- démarrage ----------

function exeFromCommand(command) {
  const text = command.trim();
  if (text.startsWith('"')) return text.slice(1, text.indexOf('"', 1));
  const match = text.match(/^(.+?\.exe)\b/i);
  return match ? match[1] : text.split(' ')[0];
}

class Optimizer {
  #file;
  #backup;
  #registry;
  #system;

  /**
   * @param {string} backupFile
   * @param {{registry, system}} adapters system = paramètres de session (SPI) et plan d'alimentation
   */
  constructor(backupFile, { registry, system }) {
    this.#file = backupFile;
    this.#registry = registry;
    this.#system = system;
    this.#backup = fs.existsSync(backupFile) ? JSON.parse(fs.readFileSync(backupFile, 'utf8')) : { tweaks: {}, startup: {} };
  }

  #save() {
    const tmp = `${this.#file}.tmp`;
    fs.writeFileSync(tmp, JSON.stringify(this.#backup, null, 2));
    fs.renameSync(tmp, this.#file);
  }

  #tweak(id) {
    const tweak = TWEAKS.find((t) => t.id === id);
    if (!tweak) throw new Error(`Réglage inconnu : ${id}`);
    return tweak;
  }

  #isOn(t) {
    const reg = this.#registry;
    if (t.values) return t.values.every((v) => reg.read(v.path, v.name)?.data === v.value.data);
    if (t.gpuFlags) {
      const flags = parseFlags(reg.read(GPU_PREFS, GLOBAL_GPU_VALUE)?.data);
      return Object.entries(t.gpuFlags).every(([k, v]) => flags[k] === v);
    }
    if (t.spi) return t.spi.every((name) => this.#system.spiIsTarget(name));
    if (t.power) return this.#system.activePlan() === t.power;
    throw new Error(`Réglage mal défini : ${t.id}`);
  }

  #available(t) {
    return t.power ? this.#system.planExists(t.power) : true;
  }

  list() {
    return TWEAKS.map((t) => {
      const available = this.#available(t);
      return {
        id: t.id,
        group: t.group,
        title: t.title,
        detail: t.detail,
        recommended: t.recommended,
        available,
        on: available && this.#isOn(t),
        backedUp: Boolean(this.#backup.tweaks[t.id]),
      };
    });
  }

  apply(id) {
    const t = this.#tweak(id);
    if (!this.#available(t)) throw new Error(`« ${t.title} » n'existe pas sur ce PC.`);
    const reg = this.#registry;
    if (!this.#backup.tweaks[id]) {
      const saved = {};
      if (t.values) saved.values = t.values.map((v) => ({ path: v.path, name: v.name, value: reg.read(v.path, v.name) }));
      if (t.gpuFlags) saved.gpu = reg.read(GPU_PREFS, GLOBAL_GPU_VALUE);
      if (t.spi) saved.spi = Object.fromEntries(t.spi.map((name) => [name, this.#system.spiRead(name)]));
      if (t.power) saved.power = this.#system.activePlan();
      this.#backup.tweaks[id] = saved;
      this.#save();
    }
    if (t.values) for (const v of t.values) reg.write(v.path, v.name, v.value);
    if (t.gpuFlags) {
      const flags = { ...parseFlags(reg.read(GPU_PREFS, GLOBAL_GPU_VALUE)?.data), ...t.gpuFlags };
      reg.write(GPU_PREFS, GLOBAL_GPU_VALUE, { type: 'sz', data: formatFlags(flags) });
    }
    if (t.spi) for (const name of t.spi) this.#system.spiSetTarget(name);
    if (t.power) this.#system.setPlan(t.power);
  }

  undo(id) {
    const t = this.#tweak(id);
    const saved = this.#backup.tweaks[id];
    if (!saved) return;
    const reg = this.#registry;
    if (saved.values) for (const v of saved.values) reg.restore(v.path, v.name, v.value);
    if (t.gpuFlags) reg.restore(GPU_PREFS, GLOBAL_GPU_VALUE, saved.gpu);
    if (saved.spi) for (const [name, value] of Object.entries(saved.spi)) this.#system.spiWrite(name, value);
    if (saved.power) this.#system.setPlan(saved.power);
    delete this.#backup.tweaks[id];
    this.#save();
  }

  // ---------- applis au démarrage ----------

  #approvedPath(kind) {
    return `${APPROVED}\\${kind}`;
  }

  startupApps() {
    const reg = this.#registry;
    const approved = (kind, name) => {
      const v = reg.read(this.#approvedPath(kind), name);
      return !v || !v.data.startsWith(APPROVED_DISABLED);
    };
    const apps = reg.list(RUN_KEY).filter((v) => v.type === 'sz' || v.type === 'expand').map((v) => ({
      key: `Run|${v.name}`, name: v.name, exe: exeFromCommand(v.data), enabled: approved('Run', v.name), editable: true,
    }));
    const folder = path.join(process.env.APPDATA ?? '', 'Microsoft', 'Windows', 'Start Menu', 'Programs', 'Startup');
    if (fs.existsSync(folder)) {
      for (const file of fs.readdirSync(folder)) {
        if (file.toLowerCase() === 'desktop.ini') continue;
        apps.push({ key: `StartupFolder|${file}`, name: path.parse(file).name, exe: path.join(folder, file), enabled: approved('StartupFolder', file), editable: true });
      }
    }
    for (const v of reg.list(RUN_KEY_MACHINE).filter((x) => x.type === 'sz' || x.type === 'expand')) {
      apps.push({ key: `Machine|${v.name}`, name: v.name, exe: exeFromCommand(v.data), enabled: true, editable: false });
    }
    return apps;
  }

  setStartup(key, enabled) {
    const [kind, ...rest] = key.split('|');
    const name = rest.join('|');
    if (kind !== 'Run' && kind !== 'StartupFolder') throw new Error('Cette appli est lancée pour tout le PC : il faut les droits admin pour la couper.');
    const reg = this.#registry;
    const approvedPath = this.#approvedPath(kind);
    if (!(key in this.#backup.startup)) {
      this.#backup.startup[key] = reg.read(approvedPath, name);
      this.#save();
    }
    reg.write(approvedPath, name, { type: 'binary', data: `${enabled ? APPROVED_ENABLED : APPROVED_DISABLED}${APPROVED_PADDING}` });
  }

  // ---------- tout annuler ----------

  undoAll() {
    const errors = [];
    for (const id of Object.keys(this.#backup.tweaks)) {
      try {
        this.undo(id);
      } catch (error) {
        errors.push(error.message);
      }
    }
    for (const [key, value] of Object.entries(this.#backup.startup)) {
      const [kind, ...rest] = key.split('|');
      try {
        this.#registry.restore(this.#approvedPath(kind), rest.join('|'), value);
        delete this.#backup.startup[key];
      } catch (error) {
        errors.push(error.message);
      }
    }
    this.#save();
    if (errors.length > 0) throw new Error(errors.join(' '));
  }

  hasBackup() {
    return Object.keys(this.#backup.tweaks).length > 0 || Object.keys(this.#backup.startup).length > 0;
  }

  // ---------- caches de shaders ----------

  async shaderCacheSize() {
    let total = 0;
    for (const dir of shaderCacheFolders()) total += await folderSize(dir);
    return total;
  }

  async cleanShaderCache() {
    const total = { freed: 0, locked: 0 };
    for (const dir of shaderCacheFolders()) {
      const r = await emptyFolder(dir);
      total.freed += r.freed;
      total.locked += r.locked;
    }
    return total;
  }
}

module.exports = { Optimizer, TWEAKS, SPI, HOTKEY_ACTIVE, parseFlags, formatFlags, shaderCacheFolders, exeFromCommand };
