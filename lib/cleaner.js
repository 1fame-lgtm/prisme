'use strict';

// Nettoyage : fichiers temporaires, caches de shaders, vidages après plantage et rapports d'erreurs
// Windows. Tout est dans le dossier de l'utilisateur (aucun droit admin). Un fichier en cours
// d'utilisation est laissé en place ; les fichiers temporaires récents (moins d'un jour) aussi,
// pour ne pas casser une installation en cours.

const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');

const DAY_MS = 24 * 60 * 60 * 1000;

function folders() {
  const local = process.env.LOCALAPPDATA ?? path.join(os.homedir(), 'AppData', 'Local');
  const localLow = path.join(os.homedir(), 'AppData', 'LocalLow');
  return {
    temp: { dirs: [os.tmpdir()], minAgeMs: DAY_MS },
    shaders: {
      dirs: [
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
      ],
      minAgeMs: 0,
    },
    crash: { dirs: [path.join(local, 'CrashDumps')], minAgeMs: 0 },
    wer: { dirs: [path.join(local, 'Microsoft', 'Windows', 'WER', 'ReportArchive'), path.join(local, 'Microsoft', 'Windows', 'WER', 'ReportQueue')], minAgeMs: 0 },
  };
}

const TARGETS = {
  temp: { title: 'Fichiers temporaires', detail: 'Laissés par les installations et les applis. Ceux de moins d\'un jour restent.' },
  shaders: { title: 'Caches de shaders', detail: 'À vider après une mise à jour du pilote graphique : les jeux les refont à leur premier lancement.' },
  crash: { title: 'Vidages après plantage', detail: 'Copies de la mémoire des applis qui ont planté.' },
  wer: { title: 'Rapports d\'erreurs Windows', detail: 'Rapports déjà envoyés ou en attente.' },
};

async function walk(dir, visit) {
  let entries;
  try {
    entries = await fs.promises.readdir(dir, { withFileTypes: true });
  } catch (error) {
    if (['ENOENT', 'EPERM', 'EACCES', 'ENOTDIR'].includes(error.code)) return;
    throw error;
  }
  for (const entry of entries) {
    const full = path.join(dir, entry.name);
    if (entry.isSymbolicLink()) continue; // jamais suivre un lien vers ailleurs
    if (entry.isDirectory()) {
      await walk(full, visit);
      await visit(full, null, true);
    } else if (entry.isFile()) {
      let stat;
      try {
        stat = await fs.promises.stat(full);
      } catch {
        continue;
      }
      await visit(full, stat, false);
    }
  }
}

/** Taille nettoyable de chaque cible (octets). */
async function scan(ids = Object.keys(TARGETS), all = folders()) {
  const out = {};
  const now = Date.now();
  for (const id of ids) {
    let total = 0;
    for (const dir of all[id].dirs) {
      await walk(dir, (_full, stat, isDir) => {
        if (!isDir && now - stat.mtimeMs >= all[id].minAgeMs) total += stat.size;
      });
    }
    out[id] = total;
  }
  return out;
}

/** Vide les cibles choisies. @returns {{freed, locked, byTarget}} */
async function clean(ids, all = folders()) {
  const now = Date.now();
  const result = { freed: 0, locked: 0, byTarget: {} };
  for (const id of ids) {
    if (!TARGETS[id]) throw new Error(`Nettoyage inconnu : ${id}`);
    let freed = 0;
    for (const root of all[id].dirs) {
      await walk(root, async (full, stat, isDir) => {
        if (isDir) {
          await fs.promises.rmdir(full).catch(() => {}); // seulement s'il est vide
          return;
        }
        if (now - stat.mtimeMs < all[id].minAgeMs) return;
        try {
          await fs.promises.unlink(full);
          freed += stat.size;
        } catch {
          result.locked++;
        }
      });
    }
    result.byTarget[id] = freed;
    result.freed += freed;
  }
  return result;
}

module.exports = { TARGETS, scan, clean, folders };
