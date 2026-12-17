'use strict';

// Game Boost : ferme ce qui tourne pour rien pendant qu'on joue (synchro cloud, mises à jour, torrents,
// navigateurs cachés) et sait tout rouvrir en un clic. Auto boost : priorité haute + carte graphique rapide.

const { spawn } = require('node:child_process');
const path = require('node:path');
const processes = require('./processes');
const registry = require('./registry');

const CATEGORIES = { cloud: 'Synchro cloud', update: 'Mises à jour', torrent: 'Torrents', browser: 'Navigateurs cachés', other: 'En arrière-plan' };

// exe (minuscules) -> nom, catégorie, arguments pour le rouvrir comme il était
const CATALOG = {
  'onedrive.exe': { name: 'OneDrive', category: 'cloud', args: ['/background'] },
  'dropbox.exe': { name: 'Dropbox', category: 'cloud', args: [] },
  'googledrivefs.exe': { name: 'Google Drive', category: 'cloud', args: [] },
  'iclouddrive.exe': { name: 'iCloud Drive', category: 'cloud', args: [] },
  'icloudservices.exe': { name: 'iCloud', category: 'cloud', args: [] },
  'megasync.exe': { name: 'MEGA', category: 'cloud', args: [] },
  'nextcloud.exe': { name: 'Nextcloud', category: 'cloud', args: ['--background'] },
  'googleupdate.exe': { name: 'Google Update', category: 'update', args: null },
  'microsoftedgeupdate.exe': { name: 'Mise à jour Edge', category: 'update', args: null },
  'adobearm.exe': { name: 'Mise à jour Adobe', category: 'update', args: null },
  'creative cloud.exe': { name: 'Adobe Creative Cloud', category: 'update', args: [] },
  'ccxprocess.exe': { name: 'Adobe CCX', category: 'update', args: null },
  'coresync.exe': { name: 'Adobe Sync', category: 'update', args: null },
  'jusched.exe': { name: 'Mise à jour Java', category: 'update', args: null },
  'qbittorrent.exe': { name: 'qBittorrent', category: 'torrent', args: [] },
  'utorrent.exe': { name: 'µTorrent', category: 'torrent', args: ['/MINIMIZED'] },
  'utweb.exe': { name: 'µTorrent Web', category: 'torrent', args: [] },
  'bittorrent.exe': { name: 'BitTorrent', category: 'torrent', args: ['/MINIMIZED'] },
  'transmission-qt.exe': { name: 'Transmission', category: 'torrent', args: [] },
  'deluge.exe': { name: 'Deluge', category: 'torrent', args: [] },
  'tixati.exe': { name: 'Tixati', category: 'torrent', args: [] },
  'msedge.exe': { name: 'Edge (caché)', category: 'browser', args: ['--no-startup-window'], hiddenOnly: true },
  'chrome.exe': { name: 'Chrome (caché)', category: 'browser', args: ['--no-startup-window'], hiddenOnly: true },
  'brave.exe': { name: 'Brave (caché)', category: 'browser', args: ['--no-startup-window'], hiddenOnly: true },
  'opera.exe': { name: 'Opera (caché)', category: 'browser', args: ['--no-startup-window'], hiddenOnly: true },
  'phoneexperiencehost.exe': { name: 'Lien avec le téléphone', category: 'other', args: null },
  'widgets.exe': { name: 'Widgets Windows', category: 'other', args: null },
};

const CLOSE_WAIT_MS = 2500;
const CLOSE_POLL_MS = 150;
const GPU_PREFS = 'HKCU\\Software\\Microsoft\\DirectX\\UserGpuPreferences';
const GPU_HIGH_PERFORMANCE = 'GpuPreference=2;';

const wait = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

/** Ce que Game Boost peut fermer maintenant. */
function scan() {
  const byExe = new Map();
  for (const p of processes.list()) {
    const key = p.exe.toLowerCase();
    if (!CATALOG[key]) continue;
    if (!byExe.has(key)) byExe.set(key, []);
    byExe.get(key).push(p.pid);
  }
  const visible = byExe.size > 0 ? processes.pidsWithVisibleWindows() : new Set();
  const out = [];
  for (const [exe, pids] of byExe) {
    const info = CATALOG[exe];
    // Un navigateur ouvert à l'écran n'est jamais fermé : seulement celui qui tourne caché.
    if (info.hiddenOnly && pids.some((pid) => visible.has(pid))) continue;
    const exePathFound = pids.map(processes.exePath).find(Boolean) ?? null;
    out.push({
      exe,
      name: info.name,
      category: info.category,
      categoryLabel: CATEGORIES[info.category],
      pids,
      path: exePathFound,
      memory: pids.reduce((sum, pid) => sum + processes.memory(pid), 0),
      // Lancé par Windows ou un service (autre compte) : Prisme ne peut pas y toucher sans droits admin.
      closable: exePathFound !== null,
    });
  }
  return out.sort((a, b) => b.memory - a.memory);
}

async function closePids(pids) {
  for (const pid of pids) processes.askToClose(pid);
  const deadline = Date.now() + CLOSE_WAIT_MS;
  while (Date.now() < deadline && pids.some(processes.isRunning)) await wait(CLOSE_POLL_MS);
  const refused = [];
  for (const pid of pids.filter(processes.isRunning)) {
    try {
      process.kill(pid);
    } catch (error) {
      if (error.code !== 'ESRCH') refused.push(pid);
    }
  }
  return refused;
}

/**
 * Ferme les applis choisies.
 * @param {Set<string>} skip exe à laisser tranquilles
 * @returns {Promise<{closed:{exe,name,path,args}[], freed:number, failed:string[]}>}
 */
async function boost(skip) {
  const closed = [];
  const failed = [];
  let freed = 0;
  for (const item of scan()) {
    if (skip.has(item.exe) || !item.closable) continue;
    const refused = await closePids(item.pids);
    if (refused.length > 0) {
      failed.push(item.name);
      continue;
    }
    freed += item.memory;
    const { args } = CATALOG[item.exe];
    // Les mises à jour se relancent toutes seules quand Windows en a besoin : rien à rouvrir.
    if (args !== null) closed.push({ exe: item.exe, name: item.name, path: item.path, args });
  }
  return { closed, freed, failed };
}

/** Rouvre ce que Game Boost a fermé. */
function restore(closed) {
  const failed = [];
  for (const item of closed) {
    try {
      const child = spawn(item.path, item.args, { detached: true, stdio: 'ignore', cwd: path.dirname(item.path) });
      child.on('error', () => {});
      child.unref();
    } catch (error) {
      failed.push(`${item.name} : ${error.message}`);
    }
  }
  return failed;
}

// ---------- auto boost d'un jeu ----------

/** Priorité haute. false si le jeu refuse (anti-triche) : rien de grave. */
const raisePriority = (pid) => processes.setPriority(pid, 'high');

/** Demande à Windows la carte graphique la plus rapide pour cet exe ; renvoie l'ancienne valeur. */
function preferFastGpu(exePath) {
  const previous = registry.read(GPU_PREFS, exePath);
  if (previous?.data !== GPU_HIGH_PERFORMANCE) registry.write(GPU_PREFS, exePath, { type: 'sz', data: GPU_HIGH_PERFORMANCE });
  return previous;
}

const restoreGpu = (exePath, previous) => registry.restore(GPU_PREFS, exePath, previous);

module.exports = { CATALOG, CATEGORIES, scan, boost, restore, raisePriority, preferFastGpu, restoreGpu };
