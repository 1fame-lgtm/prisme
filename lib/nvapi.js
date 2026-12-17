'use strict';

// Éclat (« Digital Vibrance ») et teinte des cartes NVIDIA, réglés par le pilote lui-même :
// aucun coût en jeu et ça marche aussi en plein écran exclusif. Sans carte NVIDIA, available() = false.

const { koffi } = require('./win32');

const ID = {
  initialize: 0x0150e828,
  getAssociatedDisplay: 0x35c29134,
  getDvcInfoEx: 0x0e45002d,
  setDvcLevelEx: 0x4a82c2b1,
  getHueInfo: 0x95b64341,
  setHueAngle: 0xf5a0f22c,
};
const NVAPI_OK = 0;
const OUTPUT_DEFAULT = 0;
const DVC_EX = { size: 20, current: 4, min: 8, max: 12, def: 16 };
const HUE = { size: 12, current: 4, def: 8 };
const version = (size) => size | (1 << 16);

let api;
let loadError = null;

function load() {
  if (api !== undefined) return api;
  try {
    const lib = koffi.load('nvapi64.dll');
    const query = lib.func('void * __cdecl nvapi_QueryInterface(uint32_t id)');
    const bind = (id, signature) => {
      const pointer = query(id);
      if (!pointer) throw new Error(`Fonction NVIDIA absente (0x${id.toString(16)}).`);
      const proto = koffi.proto(signature);
      return (...args) => koffi.call(pointer, proto, ...args);
    };
    api = {
      initialize: bind(ID.initialize, 'int NvInit()'),
      associated: bind(ID.getAssociatedDisplay, 'int NvAssoc(str name, void *handle)'),
      getDvc: bind(ID.getDvcInfoEx, 'int NvGetDvc(uintptr_t handle, uint32_t output, void *info)'),
      setDvc: bind(ID.setDvcLevelEx, 'int NvSetDvc(uintptr_t handle, uint32_t output, void *info)'),
      getHue: bind(ID.getHueInfo, 'int NvGetHue(uintptr_t handle, uint32_t output, void *info)'),
      setHue: bind(ID.setHueAngle, 'int NvSetHue(uintptr_t handle, uint32_t output, uint32_t angle)'),
    };
    const code = api.initialize();
    if (code !== NVAPI_OK) throw new Error(`Le pilote NVIDIA ne répond pas (code ${code}).`);
  } catch (error) {
    // Pas de carte NVIDIA (ou pilote trop ancien) : l'éclat et la teinte sont simplement indisponibles.
    loadError = error.message;
    api = null;
  }
  return api;
}

function check(code, what) {
  if (code !== NVAPI_OK) throw new Error(`${what} : le pilote NVIDIA a refusé (code ${code}).`);
}

function handleFor(gdiName) {
  const nv = load();
  if (!nv) throw new Error('Éclat et teinte demandent une carte NVIDIA.');
  const out = Buffer.alloc(8);
  check(nv.associated(gdiName, out), `Écran ${gdiName}`);
  return out.readBigUInt64LE(0);
}

function readVibrance(gdiName) {
  const info = Buffer.alloc(DVC_EX.size);
  info.writeUInt32LE(version(DVC_EX.size), 0);
  check(load().getDvc(handleFor(gdiName), OUTPUT_DEFAULT, info), 'Lecture de l\'éclat');
  return {
    current: info.readInt32LE(DVC_EX.current),
    min: info.readInt32LE(DVC_EX.min),
    max: info.readInt32LE(DVC_EX.max),
    def: info.readInt32LE(DVC_EX.def),
  };
}

function setVibrance(gdiName, level) {
  const now = readVibrance(gdiName);
  if (level < now.min || level > now.max) throw new Error(`Éclat hors limites (${now.min} à ${now.max}).`);
  if (now.current === level) return;
  const info = Buffer.alloc(DVC_EX.size);
  info.writeUInt32LE(version(DVC_EX.size), 0);
  info.writeInt32LE(level, DVC_EX.current);
  info.writeInt32LE(now.min, DVC_EX.min);
  info.writeInt32LE(now.max, DVC_EX.max);
  info.writeInt32LE(now.def, DVC_EX.def);
  check(load().setDvc(handleFor(gdiName), OUTPUT_DEFAULT, info), 'Réglage de l\'éclat');
}

function readHue(gdiName) {
  const info = Buffer.alloc(HUE.size);
  info.writeUInt32LE(version(HUE.size), 0);
  check(load().getHue(handleFor(gdiName), OUTPUT_DEFAULT, info), 'Lecture de la teinte');
  return { current: info.readUInt32LE(HUE.current), def: info.readUInt32LE(HUE.def) };
}

// Angle de -180 à 180 dans l'appli, 0 à 359 pour le pilote.
function setHue(gdiName, degrees) {
  const angle = ((Math.round(degrees) % 360) + 360) % 360;
  if (readHue(gdiName).current === angle) return;
  check(load().setHue(handleFor(gdiName), OUTPUT_DEFAULT, angle), 'Réglage de la teinte');
}

const available = () => Boolean(load());
const unavailableReason = () => (load() ? null : loadError);

module.exports = { available, unavailableReason, readVibrance, setVibrance, readHue, setHue };
