'use strict';

// Trouve les jeux installés : Steam, Epic Games, Riot et Roblox. Un jeu = un ou plusieurs dossiers ;
// un programme au premier plan dont l'exe est dans un de ces dossiers, c'est ce jeu.

const fs = require('node:fs');
const path = require('node:path');
const registry = require('./registry');

const STEAM_TOOL_NAME = /redistributable|proton|steam linux runtime|steamworks|steamvr|wallpaper engine|source sdk|dedicated server/i;
const EPIC_NON_GAME = ['engines', 'plugins', 'digitalextras'];
const RIOT_NAMES = { valorant: 'VALORANT', league_of_legends: 'League of Legends', bacon: 'Legends of Runeterra', lion: '2XKO' };
const EXE_SEARCH_DEPTH = 3;
const MAX_DIR_ENTRIES = 400;

// ---------- VDF (format texte de Steam) ----------

function parseVdf(text) {
  const tokens = text.match(/"(?:[^"\\]|\\.)*"|[{}]/g) ?? [];
  let i = 0;
  const unquote = (t) => t.slice(1, -1).replace(/\\\\/g, '\\');
  function object() {
    const out = {};
    while (i < tokens.length) {
      const token = tokens[i++];
      if (token === '}') return out;
      const key = unquote(token).toLowerCase();
      const next = tokens[i++];
      out[key] = next === '{' ? object() : unquote(next);
    }
    return out;
  }
  return object();
}

const readText = (file) => fs.readFileSync(file, 'utf8');
const exists = (p) => fs.existsSync(p);

function listDir(dir) {
  try {
    return fs.readdirSync(dir, { withFileTypes: true }).slice(0, MAX_DIR_ENTRIES);
  } catch (error) {
    if (error.code === 'ENOENT' || error.code === 'EPERM' || error.code === 'EACCES') return [];
    throw error;
  }
}

// L'exe qui sert d'icône : celui dont le nom ressemble le plus au jeu, sinon le plus gros.
function guessExe(folder, gameName) {
  const wanted = gameName.toLowerCase().replace(/[^a-z0-9]/g, '');
  const found = [];
  const walk = (dir, depth) => {
    for (const entry of listDir(dir)) {
      const full = path.join(dir, entry.name);
      if (entry.isDirectory() && depth < EXE_SEARCH_DEPTH && !/^(redist|_commonredist|directx|vcredist|support|installers?)$/i.test(entry.name)) walk(full, depth + 1);
      else if (entry.isFile() && entry.name.toLowerCase().endsWith('.exe') && !/unins|crash|setup|launcher|helper|redist|report/i.test(entry.name)) {
        found.push({ full, score: entry.name.toLowerCase().replace(/[^a-z0-9]/g, '').includes(wanted.slice(0, 6)) ? 1 : 0, size: fs.statSync(full).size });
      }
    }
  };
  walk(folder, 0);
  found.sort((a, b) => b.score - a.score || b.size - a.size);
  return found[0]?.full ?? null;
}

// ---------- sources ----------

function steamGames() {
  const steamPath = registry.read('HKCU\\Software\\Valve\\Steam', 'SteamPath')?.data;
  if (!steamPath) return [];
  const libraries = path.join(steamPath, 'steamapps', 'libraryfolders.vdf');
  if (!exists(libraries)) return [];
  const folders = Object.values(parseVdf(readText(libraries)).libraryfolders ?? {}).map((entry) => entry.path).filter(Boolean);
  const games = [];
  for (const library of folders) {
    const apps = path.join(library, 'steamapps');
    for (const entry of listDir(apps)) {
      if (!/^appmanifest_\d+\.acf$/.test(entry.name)) continue;
      const manifest = parseVdf(readText(path.join(apps, entry.name))).appstate;
      if (!manifest?.installdir || STEAM_TOOL_NAME.test(manifest.name ?? '')) continue;
      const folder = path.join(apps, 'common', manifest.installdir);
      if (!exists(folder)) continue;
      games.push({ id: `steam:${manifest.appid}`, name: manifest.name, source: 'Steam', folders: [folder], exe: guessExe(folder, manifest.name) });
    }
  }
  return games;
}

function epicGames() {
  const manifests = path.join(process.env.ProgramData ?? 'C:\\ProgramData', 'Epic', 'EpicGamesLauncher', 'Data', 'Manifests');
  const games = [];
  for (const entry of listDir(manifests)) {
    if (!entry.name.endsWith('.item')) continue;
    const item = JSON.parse(readText(path.join(manifests, entry.name)));
    const categories = item.AppCategories ?? [];
    if (categories.some((c) => EPIC_NON_GAME.includes(c)) || !item.InstallLocation || !exists(item.InstallLocation)) continue;
    const exe = item.LaunchExecutable ? path.join(item.InstallLocation, item.LaunchExecutable) : null;
    games.push({ id: `epic:${item.AppName}`, name: item.DisplayName, source: 'Epic Games', folders: [item.InstallLocation], exe: exe && exists(exe) ? exe : guessExe(item.InstallLocation, item.DisplayName) });
  }
  return games;
}

function riotGames() {
  const metadata = path.join(process.env.ProgramData ?? 'C:\\ProgramData', 'Riot Games', 'Metadata');
  const games = [];
  for (const product of listDir(metadata)) {
    if (!product.isDirectory() || product.name.startsWith('Riot Client')) continue;
    const settingsFile = path.join(metadata, product.name, `${product.name}.product_settings.yaml`);
    if (!exists(settingsFile)) continue;
    const match = readText(settingsFile).match(/product_install_full_path:\s*"?([^"\r\n]+)"?/);
    if (!match) continue;
    const folder = path.normalize(match[1]);
    if (!exists(folder)) continue;
    const key = product.name.split('.')[0];
    const name = RIOT_NAMES[key] ?? key;
    games.push({ id: `riot:${key}`, name, source: 'Riot', folders: [folder], exe: guessExe(folder, name) });
  }
  return games;
}

function robloxGames() {
  const local = process.env.LOCALAPPDATA;
  if (!local) return [];
  const folders = ['Roblox', 'Bloxstrap', 'Fishstrap'].map((name) => path.join(local, name, 'Versions')).filter(exists);
  if (folders.length === 0) return [];
  let exe = null;
  for (const folder of folders) {
    for (const version of listDir(folder)) {
      const candidate = path.join(folder, version.name, 'RobloxPlayerBeta.exe');
      if (version.isDirectory() && exists(candidate)) exe = candidate;
    }
  }
  return [{ id: 'roblox', name: 'Roblox', source: 'Roblox', folders, exe }];
}

/** Jeu ajouté à la main à partir de son exe. */
function manualGame(exePath) {
  const folder = path.dirname(exePath);
  const name = path.basename(exePath, '.exe');
  return { id: `manuel:${folder.toLowerCase()}`, name, source: 'Ajouté', folders: [folder], exe: exePath };
}

/** Chaque source est lue à part : une source illisible n'empêche pas de voir les autres. */
function detect() {
  const found = [];
  const errors = [];
  for (const [source, finder] of [['Steam', steamGames], ['Epic Games', epicGames], ['Riot', riotGames], ['Roblox', robloxGames]]) {
    try {
      found.push(...finder());
    } catch (error) {
      errors.push(`${source} : ${error.message}`);
    }
  }
  found.sort((a, b) => a.name.localeCompare(b.name, 'fr'));
  return { games: found, errors };
}

function matches(game, exe) {
  const lower = exe.toLowerCase();
  return game.folders.some((folder) => lower.startsWith(`${path.normalize(folder).toLowerCase().replace(/\\+$/, '')}\\`));
}

module.exports = { detect, manualGame, matches, parseVdf };
