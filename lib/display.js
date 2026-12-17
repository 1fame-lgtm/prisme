'use strict';

// Accès direct à l'API d'affichage de Windows (user32.dll) via koffi, sans compilation.
// Repris de ResoStretch. Prisme n'écrit JAMAIS une résolution dans le registre : les changements
// sont temporaires (CDS_FULLSCREEN), Windows remet la résolution normale si Prisme se ferme ou plante.
// - Résolution et fréquence : EnumDisplaySettingsExW / ChangeDisplaySettingsExW (structure DEVMODEW).
// - Mise à l'échelle (étirée, bandes noires, centrée), nom des écrans, résolution native :
//   API « CCD » (QueryDisplayConfig / SetDisplayConfig / DisplayConfigGetDeviceInfo).
// Les structures Win32 sont lues et écrites octet par octet dans des Buffer (offsets x64 ci-dessous).

const koffi = require('koffi');

if (process.platform !== 'win32') throw new Error('Prisme ne tourne que sous Windows.');

const user32 = koffi.load('user32.dll');
const EnumDisplayDevicesW = user32.func('int __stdcall EnumDisplayDevicesW(str16 lpDevice, uint32_t iDevNum, void *lpDisplayDevice, uint32_t dwFlags)');
const EnumDisplaySettingsExW = user32.func('int __stdcall EnumDisplaySettingsExW(str16 lpszDeviceName, uint32_t iModeNum, void *lpDevMode, uint32_t dwFlags)');
const ChangeDisplaySettingsExW = user32.func('int32_t __stdcall ChangeDisplaySettingsExW(str16 lpszDeviceName, void *lpDevMode, void *hwnd, uint32_t dwflags, void *lParam)');
const GetDisplayConfigBufferSizes = user32.func('int32_t __stdcall GetDisplayConfigBufferSizes(uint32_t flags, void *numPathArrayElements, void *numModeInfoArrayElements)');
const QueryDisplayConfig = user32.func('int32_t __stdcall QueryDisplayConfig(uint32_t flags, void *numPathArrayElements, void *pathArray, void *numModeInfoArrayElements, void *modeInfoArray, void *currentTopologyId)');
const SetDisplayConfig = user32.func('int32_t __stdcall SetDisplayConfig(uint32_t numPathArrayElements, void *pathArray, uint32_t numModeInfoArrayElements, void *modeInfoArray, uint32_t flags)');
const DisplayConfigGetDeviceInfo = user32.func('int32_t __stdcall DisplayConfigGetDeviceInfo(void *requestPacket)');

// ---------- DISPLAY_DEVICEW ----------
const DD = { size: 840, name: 4, string: 68, stateFlags: 324 };
const DISPLAY_DEVICE_ATTACHED_TO_DESKTOP = 0x1;
const DISPLAY_DEVICE_PRIMARY_DEVICE = 0x4;

// ---------- DEVMODEW ----------
const DM = { size: 220, sizeField: 68, fields: 72, positionX: 76, positionY: 80, fixedOutput: 88, bitsPerPel: 168, width: 172, height: 176, displayFlags: 180, frequency: 184 };
const DM_DISPLAYFIXEDOUTPUT = 0x20000000;
// Mise à l'échelle comprise par l'ancien appel (DEVMODE). « Bandes noires » n'y existe pas.
const FIXED_OUTPUT = { stretch: 1, center: 2 };
const DM_BITSPERPEL = 0x40000;
const DM_PELSWIDTH = 0x80000;
const DM_PELSHEIGHT = 0x100000;
const DM_DISPLAYFREQUENCY = 0x400000;
const DM_INTERLACED = 0x2;
const ENUM_CURRENT_SETTINGS = 0xffffffff;
const ENUM_REGISTRY_SETTINGS = 0xfffffffe;
const CDS_TEST = 0x2;
const CDS_FULLSCREEN = 0x4;
const TRUE_COLOR_BITS = 32;

const DISP_CHANGE_MESSAGES = {
  1: 'Windows demande un redémarrage pour appliquer cette résolution.',
  [-1]: 'Le pilote de la carte graphique a refusé le changement.',
  [-2]: "Cette résolution n'existe pas pour cet écran. Crée-la d'abord en « résolution personnalisée » dans le panneau NVIDIA, AMD ou Intel, puis actualise la liste.",
  [-3]: "Windows n'a pas pu enregistrer la résolution.",
  [-4]: 'Paramètres refusés par Windows (options invalides).',
  [-5]: 'Paramètres refusés par Windows (valeurs invalides).',
  [-6]: "Cet écran fait partie d'un groupe d'écrans qui doit changer ensemble.",
};

// ---------- CCD ----------
const QDC_ONLY_ACTIVE_PATHS = 0x2;
const SDC_USE_SUPPLIED_DISPLAY_CONFIG = 0x20;
const SDC_VALIDATE = 0x40;
const SDC_APPLY = 0x80;
const SDC_ALLOW_CHANGES = 0x400;
const ERROR_SUCCESS = 0;
const ERROR_INSUFFICIENT_BUFFER = 122;
const QUERY_ATTEMPTS = 4;

// DISPLAYCONFIG_PATH_INFO (72 octets)
const PATH = { size: 72, sourceAdapter: 0, sourceId: 8, targetAdapter: 20, targetId: 28, scaling: 44 };
// DISPLAYCONFIG_MODE_INFO (64 octets)
const MODE_INFO_SIZE = 64;

// DisplayConfigGetDeviceInfo : en-tête de 20 octets (type, taille, LUID de l'adaptateur, id).
// La résolution « préférée » de l'écran n'est volontairement PAS lue : sans EDID (écran générique,
// adaptateur, accès à distance), Windows annonce n'importe quoi, par exemple 1024 × 768.
const INFO = {
  source: { type: 1, size: 84, gdiName: 20 },
  target: { type: 2, size: 420, friendlyName: 36, devicePath: 164 },
};

const SCALING_CODES = { identity: 1, center: 2, stretch: 3, aspect: 4, custom: 5, preferred: 128 };
const SCALING_NAMES = Object.fromEntries(Object.entries(SCALING_CODES).map(([name, code]) => [code, name]));
const USER_SCALINGS = ['stretch', 'aspect', 'center'];

// ---------- utilitaires ----------

function readWString(buffer, offset, maxChars) {
  const text = buffer.toString('utf16le', offset, offset + maxChars * 2);
  const end = text.indexOf('\0');
  return end === -1 ? text : text.slice(0, end);
}

function win32Error(code, what) {
  const error = new Error(`${what} a échoué (code Windows ${code}).`);
  error.code = code;
  return error;
}

function check(code, what) {
  if (code !== ERROR_SUCCESS) throw win32Error(code, what);
}

function newDevmode() {
  const dm = Buffer.alloc(DM.size);
  dm.writeUInt16LE(DM.size, DM.sizeField);
  return dm;
}

function sameMode(a, b) {
  return a.width === b.width && a.height === b.height && a.refresh === b.refresh;
}

// ---------- CCD : configuration active ----------

function queryConfig() {
  for (let attempt = 0; attempt < QUERY_ATTEMPTS; attempt++) {
    const pathCount = Buffer.alloc(4);
    const modeCount = Buffer.alloc(4);
    check(GetDisplayConfigBufferSizes(QDC_ONLY_ACTIVE_PATHS, pathCount, modeCount), 'GetDisplayConfigBufferSizes');
    const paths = Buffer.alloc(pathCount.readUInt32LE(0) * PATH.size);
    const modes = Buffer.alloc(modeCount.readUInt32LE(0) * MODE_INFO_SIZE);
    const code = QueryDisplayConfig(QDC_ONLY_ACTIVE_PATHS, pathCount, paths, modeCount, modes, null);
    // La configuration a changé entre les deux appels (écran branché…) : on recommence.
    if (code === ERROR_INSUFFICIENT_BUFFER) continue;
    check(code, 'QueryDisplayConfig');
    return { paths, modes, pathCount: pathCount.readUInt32LE(0), modeCount: modeCount.readUInt32LE(0) };
  }
  throw new Error("La configuration d'écrans change sans arrêt, réessaie dans un instant.");
}

function deviceInfo(kind, paths, adapterOffset, id) {
  const request = Buffer.alloc(kind.size);
  request.writeUInt32LE(kind.type, 0);
  request.writeUInt32LE(kind.size, 4);
  paths.copy(request, 8, adapterOffset, adapterOffset + 8); // LUID de l'adaptateur
  request.writeUInt32LE(id, 16);
  check(DisplayConfigGetDeviceInfo(request), 'DisplayConfigGetDeviceInfo');
  return request;
}

function describePath(config, index) {
  const { paths } = config;
  const o = index * PATH.size;
  const source = deviceInfo(INFO.source, paths, o + PATH.sourceAdapter, paths.readUInt32LE(o + PATH.sourceId));
  const target = deviceInfo(INFO.target, paths, o + PATH.targetAdapter, paths.readUInt32LE(o + PATH.targetId));
  return {
    gdiName: readWString(source, INFO.source.gdiName, 32),
    name: readWString(target, INFO.target.friendlyName, 64),
    devicePath: readWString(target, INFO.target.devicePath, 128),
    scaling: SCALING_NAMES[paths.readUInt32LE(o + PATH.scaling)] ?? 'custom',
  };
}

function findPathIndex(config, gdiName) {
  for (let i = 0; i < config.pathCount; i++) {
    const o = i * PATH.size;
    const source = deviceInfo(INFO.source, config.paths, o + PATH.sourceAdapter, config.paths.readUInt32LE(o + PATH.sourceId));
    if (readWString(source, INFO.source.gdiName, 32) === gdiName) return i;
  }
  throw new Error(`Écran ${gdiName} introuvable (débranché ?).`);
}

// ---------- GDI : modes ----------

function readMode(gdiName, which) {
  const dm = newDevmode();
  if (!EnumDisplaySettingsExW(gdiName, which, dm, 0)) {
    throw new Error(`Impossible de lire la résolution de ${gdiName}.`);
  }
  return {
    width: dm.readUInt32LE(DM.width),
    height: dm.readUInt32LE(DM.height),
    refresh: dm.readUInt32LE(DM.frequency),
    x: dm.readInt32LE(DM.positionX),
    y: dm.readInt32LE(DM.positionY),
  };
}

const readCurrent = (gdiName) => readMode(gdiName, ENUM_CURRENT_SETTINGS);
// La résolution « normale » de l'écran, celle que Windows a enregistrée (Paramètres > Affichage).
const readNormal = (gdiName) => readMode(gdiName, ENUM_REGISTRY_SETTINGS);

// Toutes les résolutions que le pilote propose, en couleurs 32 bits, sans les modes entrelacés.
function listModes(gdiName) {
  const byResolution = new Map();
  const dm = newDevmode();
  for (let i = 0; EnumDisplaySettingsExW(gdiName, i, dm, 0); i++) {
    if (dm.readUInt32LE(DM.bitsPerPel) !== TRUE_COLOR_BITS) continue;
    if (dm.readUInt32LE(DM.displayFlags) & DM_INTERLACED) continue;
    const width = dm.readUInt32LE(DM.width);
    const height = dm.readUInt32LE(DM.height);
    const key = `${width}x${height}`;
    if (!byResolution.has(key)) byResolution.set(key, { width, height, refreshes: new Set() });
    byResolution.get(key).refreshes.add(dm.readUInt32LE(DM.frequency));
  }
  return [...byResolution.values()]
    .map((mode) => ({ ...mode, refreshes: [...mode.refreshes].sort((a, b) => b - a) }))
    .sort((a, b) => b.width * b.height - a.width * a.height || b.width - a.width);
}

function listDevices() {
  const devices = [];
  for (let i = 0; ; i++) {
    const dd = Buffer.alloc(DD.size);
    dd.writeUInt32LE(DD.size, 0);
    if (!EnumDisplayDevicesW(null, i, dd, 0)) break;
    const flags = dd.readUInt32LE(DD.stateFlags);
    if (!(flags & DISPLAY_DEVICE_ATTACHED_TO_DESKTOP)) continue;
    devices.push({
      gdiName: readWString(dd, DD.name, 32),
      gpu: readWString(dd, DD.string, 128),
      primary: Boolean(flags & DISPLAY_DEVICE_PRIMARY_DEVICE),
    });
  }
  return devices;
}

// ---------- API publique ----------

function listMonitors() {
  const config = queryConfig();
  const paths = new Map();
  for (let i = 0; i < config.pathCount; i++) {
    const path = describePath(config, i);
    // Écrans en mode « dupliquer » : une seule source pour plusieurs cibles, on garde la première.
    if (!paths.has(path.gdiName)) paths.set(path.gdiName, path);
  }

  return listDevices()
    .filter((device) => paths.has(device.gdiName))
    .map((device) => {
      const path = paths.get(device.gdiName);
      return {
        // Un écran sans EDID (générique) n'a pas de chemin de périphérique : sortie + chemin restent uniques.
        id: `${device.gdiName}|${path.devicePath}`,
        gdiName: device.gdiName,
        name: path.name,
        gpu: device.gpu,
        primary: device.primary,
        current: { ...readCurrent(device.gdiName), scaling: path.scaling },
        normal: readNormal(device.gdiName),
        modes: listModes(device.gdiName),
      };
    });
}

// fixedOutput : code FIXED_OUTPUT à envoyer dans le même appel, ou null pour ne pas y toucher.
function changeMode(gdiName, mode, flags, fixedOutput) {
  const dm = newDevmode();
  let fields = DM_PELSWIDTH | DM_PELSHEIGHT | DM_DISPLAYFREQUENCY | DM_BITSPERPEL;
  if (fixedOutput !== null) {
    fields |= DM_DISPLAYFIXEDOUTPUT;
    dm.writeUInt32LE(fixedOutput, DM.fixedOutput);
  }
  dm.writeUInt32LE(fields, DM.fields);
  dm.writeUInt32LE(TRUE_COLOR_BITS, DM.bitsPerPel);
  dm.writeUInt32LE(mode.width, DM.width);
  dm.writeUInt32LE(mode.height, DM.height);
  dm.writeUInt32LE(mode.refresh, DM.frequency);
  const code = ChangeDisplaySettingsExW(gdiName, dm, null, flags, null);
  if (code !== 0) {
    const error = new Error(DISP_CHANGE_MESSAGES[code] ?? `Changement refusé (code ${code}).`);
    error.code = code;
    throw error;
  }
}

function setScaling(gdiName, scaling, { validateOnly }) {
  if (!USER_SCALINGS.includes(scaling) && scaling !== 'identity' && scaling !== 'preferred') {
    throw new Error(`Mise à l'échelle inconnue : ${scaling}`);
  }
  const config = queryConfig();
  const offset = findPathIndex(config, gdiName) * PATH.size + PATH.scaling;
  if (config.paths.readUInt32LE(offset) === SCALING_CODES[scaling]) return;
  config.paths.writeUInt32LE(SCALING_CODES[scaling], offset);
  const flags = SDC_USE_SUPPLIED_DISPLAY_CONFIG | SDC_ALLOW_CHANGES | (validateOnly ? SDC_VALIDATE : SDC_APPLY);
  const code = SetDisplayConfig(config.pathCount, config.paths, config.modeCount, config.modes, flags);
  if (code !== ERROR_SUCCESS) {
    const error = new Error(`La carte graphique a refusé la mise à l'échelle « ${scaling} » (code Windows ${code}).`);
    error.code = code;
    throw error;
  }
}

// Code de mise à l'échelle à glisser dans l'appel de changement de résolution (null : aucun).
function fixedOutputFor(mode, reference) {
  const fullSize = mode.width === reference.width && mode.height === reference.height;
  return fullSize ? null : (FIXED_OUTPUT[mode.scaling] ?? null);
}

// Vérifie sans rien changer à l'écran que le pilote accepte ce mode, tel qu'il serait appliqué.
function testMode(gdiName, mode, { reference }) {
  changeMode(gdiName, mode, CDS_TEST, fixedOutputFor(mode, reference));
}

/**
 * Applique une résolution TEMPORAIRE et sa mise à l'échelle, en un seul changement quand c'est possible
 * (chaque changement coupe un instant l'image). Rien n'est écrit dans le registre.
 * @param {string} gdiName  ex. \\.\DISPLAY1
 * @param {{width:number,height:number,refresh:number,scaling:string}} mode
 * @param {{width:number,height:number}} reference  la résolution normale de l'écran
 */
function applyTemporary(gdiName, mode, reference) {
  const fixedOutput = fixedOutputFor(mode, reference);
  changeMode(gdiName, mode, CDS_TEST, fixedOutput);
  changeMode(gdiName, mode, CDS_FULLSCREEN, fixedOutput);
  const fullSize = mode.width === reference.width && mode.height === reference.height;
  if (!fullSize && fixedOutput === null) setScaling(gdiName, mode.scaling, { validateOnly: false });
}

// Retour à la résolution normale enregistrée par Windows (annule tout changement temporaire).
function revert(gdiName) {
  const code = ChangeDisplaySettingsExW(gdiName, null, null, 0, null);
  if (code !== 0) throw new Error(DISP_CHANGE_MESSAGES[code] ?? `Retour à la normale refusé (code ${code}).`);
}

// Le mode qu'il faut pour cette résolution : même fréquence que la normale si le pilote l'a, sinon la plus haute.
function bestRefresh(monitor, width, height) {
  const mode = monitor.modes.find((m) => m.width === width && m.height === height);
  if (!mode) return null;
  return mode.refreshes.includes(monitor.normal.refresh) ? monitor.normal.refresh : mode.refreshes[0];
}

module.exports = { listMonitors, listModes, readCurrent, readNormal, applyTemporary, testMode, revert, sameMode, bestRefresh, USER_SCALINGS };
