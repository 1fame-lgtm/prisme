'use strict';

// Latence moteur : une seule ligne de réglage dans le fichier de config du jeu,
// qui empêche le moteur de garder une image d'avance (moins de retard entre le stick et l'écran,
// parfois quelques images par seconde en moins). Rocket League (Unreal 3) et les jeux Unreal 4/5.
// La ligne d'origine est gardée dans engine-backup.json : chaque jeu se remet comme avant en un clic.

const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');

// Jeux à ne pas toucher : anti-triche strict ou fichiers réécrits par le jeu, et les lanceurs.
const SKIP = new Set(['fortnitegame', 'valorant', 'crashreportclient', 'playtimelauncher', 'unrealengine', 'epicgameslauncher']);
const NAMES = { pal: 'Palworld', ch4_pro: 'Poppy Playtime : chapitre 4', fortnitegame: 'Fortnite' };

const prettify = (folder) => NAMES[folder.toLowerCase()] ?? folder.replace(/[_-]+/g, ' ').replace(/([a-z])([A-Z0-9])/g, '$1 $2').trim();

/** Jeux dont on peut régler la latence, trouvés sur ce PC (lecture seule). */
function findGames({ documents, local = process.env.LOCALAPPDATA ?? path.join(os.homedir(), 'AppData', 'Local') }) {
  const out = [];
  const rl = path.join(documents, 'My Games', 'Rocket League', 'TAGame', 'Config', 'TASystemSettings.ini');
  if (fs.existsSync(rl)) {
    out.push({ id: 'rocketleague', name: 'Rocket League', engine: 'Unreal 3', file: rl, section: 'SystemSettings', key: 'OneFrameThreadLag', target: 'False', exe: 'rocketleague.exe' });
  }
  let folders = [];
  try {
    folders = fs.readdirSync(local, { withFileTypes: true }).filter((d) => d.isDirectory()).map((d) => d.name);
  } catch {
    return out;
  }
  for (const folder of folders) {
    if (SKIP.has(folder.toLowerCase())) continue;
    const config = path.join(local, folder, 'Saved', 'Config');
    let platforms;
    try {
      platforms = fs.readdirSync(config).filter((n) => /^windows(noeditor|client)?$/i.test(n));
    } catch {
      continue;
    }
    // Le dossier le plus récent est celui que le jeu utilise vraiment.
    const files = platforms.map((p) => path.join(config, p, 'Engine.ini')).filter((f) => fs.existsSync(f))
      .sort((a, b) => fs.statSync(b).mtimeMs - fs.statSync(a).mtimeMs);
    if (files.length === 0) continue;
    out.push({ id: `ue:${folder.toLowerCase()}`, name: prettify(folder), engine: 'Unreal 4/5', file: files[0], section: 'SystemSettings', key: 'r.OneFrameThreadLag', target: '0', exe: null });
  }
  return out;
}

// ---------- fichiers .ini : on ne touche qu'à une ligne, le reste reste à l'octet près ----------

function locate(text, section, key) {
  const eol = text.includes('\r\n') ? '\r\n' : '\n';
  const lines = text.split(/\r?\n/);
  const head = lines.findIndex((l) => l.trim().toLowerCase() === `[${section.toLowerCase()}]`);
  if (head === -1) return { eol, lines, head: -1, line: -1 };
  let end = lines.length;
  for (let i = head + 1; i < lines.length; i++) {
    if (/^\s*\[.*\]\s*$/.test(lines[i])) {
      end = i;
      break;
    }
  }
  const prefix = `${key.toLowerCase()}=`;
  const line = lines.slice(head + 1, end).findIndex((l) => l.trim().toLowerCase().startsWith(prefix));
  return { eol, lines, head, line: line === -1 ? -1 : head + 1 + line };
}

function readValue(text, section, key) {
  const { lines, line } = locate(text, section, key);
  return line === -1 ? null : lines[line].slice(lines[line].indexOf('=') + 1).trim();
}

/** Pose key=value ; renvoie { text, previous } (previous = ligne d'origine ou null si ajoutée). */
function writeValue(text, section, key, value) {
  const { eol, lines, head, line } = locate(text, section, key);
  if (line !== -1) {
    const previous = lines[line];
    lines[line] = `${key}=${value}`;
    return { text: lines.join(eol), previous };
  }
  if (head !== -1) {
    lines.splice(head + 1, 0, `${key}=${value}`);
    return { text: lines.join(eol), previous: null };
  }
  const base = text.length === 0 || text.endsWith(eol) ? text : text + eol;
  return { text: `${base}[${section}]${eol}${key}=${value}${eol}`, previous: null };
}

function restoreValue(text, section, key, previous) {
  const { eol, lines, line } = locate(text, section, key);
  if (line === -1) return text;
  if (previous === null) lines.splice(line, 1);
  else lines[line] = previous;
  return lines.join(eol);
}

class EngineTweaks {
  #file;
  #backup;
  #documents;
  #isRunning;
  #local;

  /** @param {{backupFile, documents, isRunning:(exe)=>boolean, local?:string}} options */
  constructor({ backupFile, documents, isRunning, local }) {
    this.#local = local;
    this.#file = backupFile;
    this.#documents = documents;
    this.#isRunning = isRunning;
    this.#backup = fs.existsSync(backupFile) ? JSON.parse(fs.readFileSync(backupFile, 'utf8')) : {};
  }

  #save() {
    const tmp = `${this.#file}.tmp`;
    fs.writeFileSync(tmp, JSON.stringify(this.#backup, null, 2));
    fs.renameSync(tmp, this.#file);
  }

  #game(id) {
    const game = findGames({ documents: this.#documents, local: this.#local }).find((g) => g.id === id);
    if (!game) throw new Error('Ce jeu n\'a plus de fichier de config.');
    return game;
  }

  list() {
    return findGames({ documents: this.#documents, local: this.#local }).map((g) => {
      let value = null;
      try {
        value = readValue(fs.readFileSync(g.file, 'utf8'), g.section, g.key);
      } catch {
        // fichier verrouillé un instant : affiché comme « pas fait »
      }
      return { id: g.id, name: g.name, engine: g.engine, on: value !== null && value.toLowerCase() === g.target.toLowerCase(), backedUp: Boolean(this.#backup[g.id]) };
    });
  }

  apply(id) {
    const g = this.#game(id);
    if (g.exe && this.#isRunning(g.exe)) throw new Error(`Ferme ${g.name} d'abord : le jeu réécrit ce fichier quand il tourne.`);
    const text = fs.readFileSync(g.file, 'utf8');
    const { text: next, previous } = writeValue(text, g.section, g.key, g.target);
    if (!this.#backup[id]) {
      this.#backup[id] = { file: g.file, previous };
      this.#save();
    }
    fs.writeFileSync(g.file, next);
  }

  undo(id) {
    const saved = this.#backup[id];
    if (!saved) return;
    const g = this.#game(id);
    if (g.exe && this.#isRunning(g.exe)) throw new Error(`Ferme ${g.name} d'abord : le jeu réécrit ce fichier quand il tourne.`);
    fs.writeFileSync(g.file, restoreValue(fs.readFileSync(g.file, 'utf8'), g.section, g.key, saved.previous));
    delete this.#backup[id];
    this.#save();
  }
}

module.exports = { EngineTweaks, findGames, readValue, writeValue, restoreValue, prettify };
