'use strict';

// Processus Windows : liste, chemin de l'exe, fenêtre au premier plan, priorité, fermeture propre.

const { koffi, fn, EnumWindowsProc, readWString, isInvalidHandle } = require('./win32');

const TH32CS_SNAPPROCESS = 0x2;
// PROCESSENTRY32W (x64) : dwSize, ..., th32ProcessID @8, th32ParentProcessID @32, szExeFile @44 (260 caractères)
const PE = { size: 568, pid: 8, parent: 32, exe: 44 };
const PROCESS_QUERY_LIMITED_INFORMATION = 0x1000;
const PROCESS_SET_INFORMATION = 0x200;
const PROCESS_VM_READ = 0x10;
const MAX_PATH_CHARS = 32768;
const WM_CLOSE = 0x10;
// PROCESS_MEMORY_COUNTERS (x64) : WorkingSetSize @16
const PMC = { size: 72, workingSet: 16 };
const PRIORITY = { normal: 0x20, above: 0x8000, high: 0x80 };
const PRIORITY_NAMES = Object.fromEntries(Object.entries(PRIORITY).map(([k, v]) => [v, k]));

/** @returns {{pid:number,parent:number,exe:string}[]} */
function list() {
  const snapshot = fn.CreateToolhelp32Snapshot(TH32CS_SNAPPROCESS, 0);
  if (isInvalidHandle(snapshot)) throw new Error('Impossible de lister les programmes ouverts.');
  const entry = Buffer.alloc(PE.size);
  entry.writeUInt32LE(PE.size, 0);
  const out = [];
  try {
    for (let ok = fn.Process32FirstW(snapshot, entry); ok; ok = fn.Process32NextW(snapshot, entry)) {
      out.push({ pid: entry.readUInt32LE(PE.pid), parent: entry.readUInt32LE(PE.parent), exe: readWString(entry, PE.exe, 260) });
    }
  } finally {
    fn.CloseHandle(snapshot);
  }
  return out;
}

function withProcess(pid, access, work) {
  const handle = fn.OpenProcess(access, 0, pid);
  if (!handle) return null; // processus protégé (système, anti-triche) ou déjà fermé
  try {
    return work(handle);
  } finally {
    fn.CloseHandle(handle);
  }
}

/** Chemin complet de l'exe, ou null si Windows ne le donne pas (processus protégé). */
function exePath(pid) {
  return withProcess(pid, PROCESS_QUERY_LIMITED_INFORMATION, (handle) => {
    const name = Buffer.alloc(MAX_PATH_CHARS * 2);
    const size = Buffer.alloc(4);
    size.writeUInt32LE(MAX_PATH_CHARS, 0);
    if (!fn.QueryFullProcessImageNameW(handle, 0, name, size)) return null;
    return name.toString('utf16le', 0, size.readUInt32LE(0) * 2);
  });
}

/** Mémoire utilisée (octets), ou 0 si inaccessible. */
function memory(pid) {
  return withProcess(pid, PROCESS_QUERY_LIMITED_INFORMATION | PROCESS_VM_READ, (handle) => {
    const counters = Buffer.alloc(PMC.size);
    counters.writeUInt32LE(PMC.size, 0);
    return fn.K32GetProcessMemoryInfo(handle, counters, PMC.size) ? Number(counters.readBigUInt64LE(PMC.workingSet)) : 0;
  }) ?? 0;
}

function foregroundPid() {
  const hwnd = fn.GetForegroundWindow();
  if (!hwnd) return 0;
  const pid = Buffer.alloc(4);
  fn.GetWindowThreadProcessId(hwnd, pid);
  return pid.readUInt32LE(0);
}

function forEachWindow(visit) {
  const callback = koffi.register((hwnd) => {
    visit(hwnd);
    return 1;
  }, koffi.pointer(EnumWindowsProc));
  try {
    fn.EnumWindows(callback, 0);
  } finally {
    koffi.unregister(callback);
  }
}

function windowPid(hwnd) {
  const pid = Buffer.alloc(4);
  fn.GetWindowThreadProcessId(hwnd, pid);
  return pid.readUInt32LE(0);
}

/** Programmes qui ont au moins une fenêtre visible avec un titre (ce que l'utilisateur voit). */
function pidsWithVisibleWindows() {
  const pids = new Set();
  forEachWindow((hwnd) => {
    if (fn.IsWindowVisible(hwnd) && fn.GetWindowTextLengthW(hwnd) > 0) pids.add(windowPid(hwnd));
  });
  return pids;
}

/** Demande poliment à un programme de se fermer (comme cliquer sur sa croix). */
function askToClose(pid) {
  let sent = 0;
  forEachWindow((hwnd) => {
    if (windowPid(hwnd) === pid && fn.PostMessageW(hwnd, WM_CLOSE, 0, 0)) sent++;
  });
  return sent;
}

function isRunning(pid) {
  try {
    process.kill(pid, 0);
    return true;
  } catch (error) {
    return error.code === 'EPERM';
  }
}

function getPriority(pid) {
  return withProcess(pid, PROCESS_QUERY_LIMITED_INFORMATION, (h) => PRIORITY_NAMES[fn.GetPriorityClass(h)] ?? 'autre');
}

/** @returns {boolean} false si le jeu refuse (anti-triche) */
function setPriority(pid, name) {
  const value = PRIORITY[name];
  if (!value) throw new Error(`Priorité inconnue : ${name}`);
  return withProcess(pid, PROCESS_SET_INFORMATION, (h) => Boolean(fn.SetPriorityClass(h, value))) ?? false;
}

module.exports = { list, exePath, memory, foregroundPid, pidsWithVisibleWindows, askToClose, isRunning, getPriority, setPriority };
