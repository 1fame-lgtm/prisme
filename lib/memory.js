'use strict';

// RAM Boost : demande aux programmes de fond de rendre la mémoire qu'ils n'utilisent pas en ce moment
// (EmptyWorkingSet, comme le fait Windows quand la mémoire manque). Protection en jeu : le jeu, son
// anti-triche, ce qui est au premier plan et le bureau ne sont jamais touchés.

const { koffi } = require('./win32');
const processes = require('./processes');

const kernel32 = koffi.load('kernel32.dll');
const fn = {
  OpenProcess: kernel32.func('void * __stdcall OpenProcess(uint32_t access, int inherit, uint32_t pid)'),
  CloseHandle: kernel32.func('int __stdcall CloseHandle(void *handle)'),
  K32EmptyWorkingSet: kernel32.func('int __stdcall K32EmptyWorkingSet(void *process)'),
  GlobalMemoryStatusEx: kernel32.func('int __stdcall GlobalMemoryStatusEx(void *status)'),
};

const PROCESS_QUERY_INFORMATION = 0x400;
const PROCESS_SET_QUOTA = 0x100;
// MEMORYSTATUSEX : dwLength, dwMemoryLoad, ullTotalPhys @8, ullAvailPhys @16 (64 octets)
const MEMSTATUS_SIZE = 64;

// Jamais vidés : bureau, son, saisie, anti-triche, et Prisme lui-même.
const PROTECTED = new Set([
  'explorer.exe', 'dwm.exe', 'audiodg.exe', 'ctfmon.exe', 'textinputhost.exe', 'searchhost.exe', 'startmenuexperiencehost.exe',
  'shellexperiencehost.exe', 'sihost.exe', 'easyanticheat.exe', 'easyanticheat_eos.exe', 'beservice.exe', 'vgc.exe', 'vgtray.exe',
  'faceitclient.exe', 'faceit.exe', 'prisme.exe', 'electron.exe',
]);

function memoryStatus() {
  const status = Buffer.alloc(MEMSTATUS_SIZE);
  status.writeUInt32LE(MEMSTATUS_SIZE, 0);
  if (!fn.GlobalMemoryStatusEx(status)) throw new Error('Mémoire illisible.');
  return { total: Number(status.readBigUInt64LE(8)), available: Number(status.readBigUInt64LE(16)) };
}

/**
 * Programmes à vider. Le jeu (et tout ce qu'il a lancé) et le premier plan sont protégés.
 * @param {{pid, parent, exe}[]} list
 * @param {{keep:Set<number>, isGame:(exe)=>boolean, self:number}} rules
 */
function pickTargets(list, { keep, isGame, self }) {
  const protectedPids = new Set([...keep, self, 0, 4]);
  for (const p of list) if (isGame(p.exe)) protectedPids.add(p.pid);
  // Les enfants d'un processus protégé (lanceur du jeu, moteur web d'un jeu…) sont protégés aussi.
  let grew = true;
  while (grew) {
    grew = false;
    for (const p of list) {
      if (!protectedPids.has(p.pid) && protectedPids.has(p.parent) && p.parent > 4) {
        protectedPids.add(p.pid);
        grew = true;
      }
    }
  }
  return list.filter((p) => !protectedPids.has(p.pid) && !PROTECTED.has(p.exe.toLowerCase()));
}

/** Vide les programmes choisis. @returns {{before, after, freed, trimmed}} */
function trim(targets) {
  const before = memoryStatus().available;
  let trimmed = 0;
  for (const p of targets) {
    const handle = fn.OpenProcess(PROCESS_QUERY_INFORMATION | PROCESS_SET_QUOTA, 0, p.pid);
    if (!handle) continue; // autre compte ou protégé : on n'y touche pas
    try {
      if (fn.K32EmptyWorkingSet(handle)) trimmed++;
    } finally {
      fn.CloseHandle(handle);
    }
  }
  const after = memoryStatus().available;
  return { before, after, freed: Math.max(0, after - before), trimmed };
}

/** RAM Boost complet. */
function boost({ keep = new Set(), isGame = () => false } = {}) {
  return trim(pickTargets(processes.list(), { keep, isGame, self: process.pid }));
}

module.exports = { memoryStatus, pickTargets, trim, boost, PROTECTED };
