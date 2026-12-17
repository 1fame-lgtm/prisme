'use strict';

// Manettes branchées en HID (PlayStation et compatibles) : liste, ouverture partagée ou exclusive,
// lecture des rapports avec délai d'attente (I/O « overlapped »). Aussi utilisé par lib/vigem.js.
// Aucune écriture vers la manette : Prisme ne fait que lire ce qu'elle envoie.

const { koffi } = require('./win32');

const setupapi = koffi.load('setupapi.dll');
const kernel32 = koffi.load('kernel32.dll');
const hidDll = koffi.load('hid.dll');

const fn = {
  SetupDiGetClassDevsW: setupapi.func('void * __stdcall SetupDiGetClassDevsW(void *guid, void *enumerator, void *hwnd, uint32_t flags)'),
  SetupDiEnumDeviceInterfaces: setupapi.func('int __stdcall SetupDiEnumDeviceInterfaces(void *set, void *info, void *guid, uint32_t index, void *data)'),
  SetupDiGetDeviceInterfaceDetailW: setupapi.func('int __stdcall SetupDiGetDeviceInterfaceDetailW(void *set, void *data, void *detail, uint32_t size, void *required, void *info)'),
  SetupDiDestroyDeviceInfoList: setupapi.func('int __stdcall SetupDiDestroyDeviceInfoList(void *set)'),
  CreateFileW: kernel32.func('void * __stdcall CreateFileW(str16 name, uint32_t access, uint32_t share, void *security, uint32_t disposition, uint32_t flags, void *template)'),
  CloseHandle: kernel32.func('int __stdcall CloseHandle(void *handle)'),
  ReadFile: kernel32.func('int __stdcall ReadFile(void *handle, void *buffer, uint32_t size, void *read, void *overlapped)'),
  DeviceIoControl: kernel32.func('int __stdcall DeviceIoControl(void *handle, uint32_t code, void *in, uint32_t inSize, void *out, uint32_t outSize, void *returned, void *overlapped)'),
  GetOverlappedResult: kernel32.func('int __stdcall GetOverlappedResult(void *handle, void *overlapped, void *transferred, int wait)'),
  CancelIoEx: kernel32.func('int __stdcall CancelIoEx(void *handle, void *overlapped)'),
  CreateEventW: kernel32.func('void * __stdcall CreateEventW(void *security, int manualReset, int initialState, void *name)'),
  WaitForSingleObject: kernel32.func('uint32_t __stdcall WaitForSingleObject(void *handle, uint32_t ms)'),
  GetLastError: kernel32.func('uint32_t __stdcall GetLastError()'),
  HidD_GetAttributes: hidDll.func('int __stdcall HidD_GetAttributes(void *handle, void *attributes)'),
  HidD_GetProductString: hidDll.func('int __stdcall HidD_GetProductString(void *handle, void *buffer, uint32_t size)'),
  HidD_GetPreparsedData: hidDll.func('int __stdcall HidD_GetPreparsedData(void *handle, _Out_ void **data)'),
  HidD_FreePreparsedData: hidDll.func('int __stdcall HidD_FreePreparsedData(void *data)'),
  HidP_GetCaps: hidDll.func('int32_t __stdcall HidP_GetCaps(void *data, void *caps)'),
  HidD_SetNumInputBuffers: hidDll.func('int __stdcall HidD_SetNumInputBuffers(void *handle, uint32_t count)'),
};

const DIGCF_PRESENT = 0x2;
const DIGCF_DEVICEINTERFACE = 0x10;
const GENERIC_READ = 0x80000000;
const GENERIC_WRITE = 0x40000000;
const FILE_SHARE_READ = 0x1;
const FILE_SHARE_WRITE = 0x2;
const OPEN_EXISTING = 3;
const FILE_FLAG_OVERLAPPED = 0x40000000;
const WAIT_OBJECT_0 = 0;
const WAIT_TIMEOUT = 0x102;
const ERROR_IO_PENDING = 997;
const ERROR_SHARING_VIOLATION = 32;
const ERROR_ACCESS_DENIED = 5;
const HIDP_STATUS_SUCCESS = 0x00110000;
const INPUT_BUFFERS = 4; // file d'attente courte : jamais de vieux rapports en retard
// SP_DEVICE_INTERFACE_DATA (x64) : cbSize, GUID, Flags, Reserved (pointeur) = 32 octets
const IFACE_DATA_SIZE = 32;
// SP_DEVICE_INTERFACE_DETAIL_DATA_W : cbSize vaut 8 en x64, le chemin commence à l'octet 4
const DETAIL_CB_SIZE = 8;
const DETAIL_PATH_OFFSET = 4;
const DETAIL_BUFFER = 4096;
// OVERLAPPED (x64) : Internal, InternalHigh, Offset/OffsetHigh, hEvent @24 = 32 octets
const OVERLAPPED_SIZE = 32;
const OVERLAPPED_EVENT = 24;

/** « {4D1E55B2-F16F-11CF-88CB-001111000030} » vers les 16 octets d'un GUID Windows. */
function guid(text) {
  const hex = text.replace(/[{}-]/g, '');
  const b = Buffer.alloc(16);
  b.writeUInt32LE(parseInt(hex.slice(0, 8), 16), 0);
  b.writeUInt16LE(parseInt(hex.slice(8, 12), 16), 4);
  b.writeUInt16LE(parseInt(hex.slice(12, 16), 16), 6);
  Buffer.from(hex.slice(16), 'hex').copy(b, 8);
  return b;
}

const GUID_HID = guid('{4D1E55B2-F16F-11CF-88CB-001111000030}');
const BLUETOOTH_HID = '{00001124-0000-1000-8000-00805f9b34fb}';

const isInvalid = (h) => !h || koffi.address(h) === 0xffffffffffffffffn;

/** Chemins de toutes les interfaces d'un GUID (manettes HID, bus ViGEm…). */
function interfacePaths(guidBuffer) {
  const set = fn.SetupDiGetClassDevsW(guidBuffer, null, null, DIGCF_PRESENT | DIGCF_DEVICEINTERFACE);
  if (isInvalid(set)) return [];
  const out = [];
  try {
    const data = Buffer.alloc(IFACE_DATA_SIZE);
    const detail = Buffer.alloc(DETAIL_BUFFER);
    for (let i = 0; ; i++) {
      data.fill(0);
      data.writeUInt32LE(IFACE_DATA_SIZE, 0);
      if (!fn.SetupDiEnumDeviceInterfaces(set, null, guidBuffer, i, data)) break;
      detail.fill(0);
      detail.writeUInt32LE(DETAIL_CB_SIZE, 0);
      if (!fn.SetupDiGetDeviceInterfaceDetailW(set, data, detail, DETAIL_BUFFER, null, null)) continue;
      const text = detail.toString('utf16le', DETAIL_PATH_OFFSET);
      out.push(text.slice(0, text.indexOf('\0')));
    }
  } finally {
    fn.SetupDiDestroyDeviceInfoList(set);
  }
  return out;
}

// Manettes connues (vid:pid) : format de rapport et dessin à afficher.
const MODELS = {
  '054c:05c4': { name: 'DualShock 4', layout: 'ps', parser: 'ds4' },
  '054c:09cc': { name: 'DualShock 4', layout: 'ps', parser: 'ds4' },
  '054c:0ba0': { name: 'DualShock 4 (adaptateur sans fil)', layout: 'ps', parser: 'ds4' },
  '054c:0ce6': { name: 'DualSense', layout: 'ps', parser: 'dualsense' },
  '054c:0df2': { name: 'DualSense Edge', layout: 'ps', parser: 'dualsense', paddles: ['pl', 'pr'] },
  '146b:0d01': { name: 'Nacon Revolution Pro (mode PS4)', layout: 'ps', parser: 'ds4' },
  '146b:0d02': { name: 'Nacon Revolution Pro 2 (mode PS4)', layout: 'ps', parser: 'ds4' },
  '146b:0d08': { name: 'Nacon Revolution Unlimited (mode PS4)', layout: 'ps', parser: 'ds4' },
  '146b:0d10': { name: 'Nacon Revolution Infinite (mode PS4)', layout: 'ps', parser: 'ds4' },
  '146b:0d13': { name: 'Nacon Revolution Pro 3 (mode PS4)', layout: 'ps', parser: 'ds4' },
};

function openHandle(path, access, share, flags = 0) {
  const h = fn.CreateFileW(path, access, share, null, OPEN_EXISTING, flags, null);
  if (isInvalid(h)) return { handle: null, error: fn.GetLastError() };
  return { handle: h, error: 0 };
}

function readAttributes(handle) {
  const attrs = Buffer.alloc(12);
  attrs.writeUInt32LE(12, 0);
  if (!fn.HidD_GetAttributes(handle, attrs)) return null;
  return { vid: attrs.readUInt16LE(4), pid: attrs.readUInt16LE(6) };
}

function readCaps(handle) {
  const out = [null];
  if (!fn.HidD_GetPreparsedData(handle, out)) return null;
  try {
    const caps = Buffer.alloc(64);
    if (fn.HidP_GetCaps(out[0], caps) !== HIDP_STATUS_SUCCESS) return null;
    return { usage: caps.readUInt16LE(0), usagePage: caps.readUInt16LE(2), inputLength: caps.readUInt16LE(4) };
  } finally {
    fn.HidD_FreePreparsedData(out[0]);
  }
}

const hex4 = (n) => n.toString(16).padStart(4, '0');

/**
 * Manettes HID reconnues, branchées maintenant. Ouverture « sans accès » : ça marche même si
 * un jeu tient déjà la manette, et ça ne la dérange pas.
 * @returns {{path, vid, pid, key, name, layout, parser, paddles, connection, inputLength}[]}
 */
function listPads() {
  const out = [];
  for (const path of interfacePaths(GUID_HID)) {
    const quick = path.toLowerCase().match(/vid[_&](?:0002)?([0-9a-f]{4})[&_]pid[_&]([0-9a-f]{4})/);
    if (quick && !MODELS[`${quick[1]}:${quick[2]}`]) continue;
    const { handle } = openHandle(path, 0, FILE_SHARE_READ | FILE_SHARE_WRITE);
    if (!handle) continue;
    try {
      const attrs = readAttributes(handle);
      if (!attrs) continue;
      const key = `${hex4(attrs.vid)}:${hex4(attrs.pid)}`;
      const model = MODELS[key];
      if (!model) continue;
      const caps = readCaps(handle);
      // Une manette expose parfois plusieurs collections : seule celle « manette » (page 1, usage 5) envoie les touches.
      if (!caps || caps.usagePage !== 1 || caps.usage !== 5) continue;
      out.push({
        path,
        vid: attrs.vid,
        pid: attrs.pid,
        key,
        name: model.name,
        layout: model.layout,
        parser: model.parser,
        paddles: model.paddles ?? [],
        connection: path.toLowerCase().includes(BLUETOOTH_HID) ? 'bluetooth' : 'usb',
        inputLength: caps.inputLength,
      });
    } finally {
      fn.CloseHandle(handle);
    }
  }
  return out;
}

/**
 * Ouvre une manette pour lire ses rapports.
 * exclusive : personne d'autre (jeu, Steam) ne peut l'ouvrir tant que Prisme la tient.
 * @returns {{handle, error: 0 | 'busy' | 'denied' | number}}
 */
function openPad(path, { exclusive }) {
  const share = exclusive ? 0 : FILE_SHARE_READ | FILE_SHARE_WRITE;
  const { handle, error } = openHandle(path, GENERIC_READ | GENERIC_WRITE, share, FILE_FLAG_OVERLAPPED);
  if (!handle) {
    if (error === ERROR_SHARING_VIOLATION) return { handle: null, error: 'busy' };
    if (error === ERROR_ACCESS_DENIED) return { handle: null, error: 'denied' };
    // Code d'erreur flou : si l'ouverture partagée passe, c'est qu'un autre programme tient la manette.
    if (exclusive) {
      const shared = openHandle(path, GENERIC_READ | GENERIC_WRITE, FILE_SHARE_READ | FILE_SHARE_WRITE, FILE_FLAG_OVERLAPPED);
      if (shared.handle) {
        fn.CloseHandle(shared.handle);
        return { handle: null, error: 'busy' };
      }
    }
    return { handle: null, error };
  }
  fn.HidD_SetNumInputBuffers(handle, INPUT_BUFFERS);
  return { handle, error: 0 };
}

/** Lecteur de rapports avec délai : read(ms) -> nombre d'octets, 0 si rien reçu, -1 si la manette est partie. */
class ReportReader {
  #handle;
  #buffer;
  #overlapped = Buffer.alloc(OVERLAPPED_SIZE);
  #event;
  #transferred = Buffer.alloc(4);
  #pending = false;

  constructor(handle, length) {
    this.#handle = handle;
    this.#buffer = Buffer.alloc(Math.max(length, 64));
    this.#event = fn.CreateEventW(null, 1, 0, null);
    this.#overlapped.writeBigUInt64LE(koffi.address(this.#event), OVERLAPPED_EVENT);
  }

  get buffer() {
    return this.#buffer;
  }

  read(timeoutMs) {
    if (!this.#pending) {
      this.#overlapped.fill(0, 0, OVERLAPPED_EVENT);
      if (fn.ReadFile(this.#handle, this.#buffer, this.#buffer.length, null, this.#overlapped)) return this.#finish();
      if (fn.GetLastError() !== ERROR_IO_PENDING) return -1;
      this.#pending = true;
    }
    const wait = fn.WaitForSingleObject(this.#event, timeoutMs);
    if (wait === WAIT_TIMEOUT) return 0;
    if (wait !== WAIT_OBJECT_0) return -1;
    this.#pending = false;
    return this.#finish();
  }

  #finish() {
    if (!fn.GetOverlappedResult(this.#handle, this.#overlapped, this.#transferred, 0)) return -1;
    return this.#transferred.readUInt32LE(0);
  }

  close() {
    if (this.#pending) {
      fn.CancelIoEx(this.#handle, this.#overlapped);
      fn.GetOverlappedResult(this.#handle, this.#overlapped, this.#transferred, 1);
      this.#pending = false;
    }
    fn.CloseHandle(this.#event);
  }
}

/** Contrôle d'un périphérique en I/O overlapped, avec délai (ms). */
function ioctl(handle, code, input, timeoutMs) {
  const overlapped = Buffer.alloc(OVERLAPPED_SIZE);
  const event = fn.CreateEventW(null, 1, 0, null);
  const transferred = Buffer.alloc(4);
  overlapped.writeBigUInt64LE(koffi.address(event), OVERLAPPED_EVENT);
  try {
    if (!fn.DeviceIoControl(handle, code, input, input.length, null, 0, null, overlapped)) {
      const error = fn.GetLastError();
      if (error !== ERROR_IO_PENDING) return { ok: false, error };
      if (fn.WaitForSingleObject(event, timeoutMs) !== WAIT_OBJECT_0) {
        fn.CancelIoEx(handle, overlapped);
        fn.GetOverlappedResult(handle, overlapped, transferred, 1);
        return { ok: false, error: 'timeout' };
      }
    }
    if (!fn.GetOverlappedResult(handle, overlapped, transferred, 0)) return { ok: false, error: fn.GetLastError() };
    return { ok: true, error: 0 };
  } finally {
    fn.CloseHandle(event);
  }
}

module.exports = {
  fn, guid, interfacePaths, listPads, openPad, openHandle, ReportReader, ioctl, isInvalid, MODELS,
  GENERIC_READ, GENERIC_WRITE, FILE_SHARE_READ, FILE_SHARE_WRITE, FILE_FLAG_OVERLAPPED,
};
