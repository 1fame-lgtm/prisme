'use strict';

// Lecture / écriture du registre de l'utilisateur (HKCU) via advapi32. Aucun droit admin nécessaire.
// Une valeur est représentée par { type, data } ou null si elle n'existe pas :
//   dword -> nombre, sz / expand -> texte, binary -> texte hexadécimal.
// En test, setTestRoot() redirige toutes les écritures HKCU vers une branche jetable.

const { koffi } = require('./win32');

const advapi32 = koffi.load('advapi32.dll');
const RegGetValueW = advapi32.func('int32_t __stdcall RegGetValueW(intptr_t key, str16 subKey, str16 value, uint32_t flags, void *type, void *data, void *size)');
const RegSetKeyValueW = advapi32.func('int32_t __stdcall RegSetKeyValueW(intptr_t key, str16 subKey, str16 value, uint32_t type, void *data, uint32_t size)');
const RegDeleteKeyValueW = advapi32.func('int32_t __stdcall RegDeleteKeyValueW(intptr_t key, str16 subKey, str16 value)');
const RegOpenKeyExW = advapi32.func('int32_t __stdcall RegOpenKeyExW(intptr_t key, str16 subKey, uint32_t options, uint32_t access, void *result)');
const RegEnumValueW = advapi32.func('int32_t __stdcall RegEnumValueW(uintptr_t key, uint32_t index, void *name, void *nameLength, void *reserved, void *type, void *data, void *dataSize)');
const RegCloseKey = advapi32.func('int32_t __stdcall RegCloseKey(uintptr_t key)');
const RegDeleteTreeW = advapi32.func('int32_t __stdcall RegDeleteTreeW(intptr_t key, str16 subKey)');

// Les clés prédéfinies valent (LONG)0x8000000X, étendues en signe sur 64 bits.
const ROOTS = { HKCU: -2147483647, HKLM: -2147483646 };
const TYPES = { sz: 1, expand: 2, binary: 3, dword: 4 };
const TYPE_NAMES = Object.fromEntries(Object.entries(TYPES).map(([k, v]) => [v, k]));
const RRF_RT_ANY = 0xffff;
const RRF_NOEXPAND = 0x10000000;
const KEY_READ = 0x20019;
const ERROR_SUCCESS = 0;
const ERROR_FILE_NOT_FOUND = 2;
const ERROR_MORE_DATA = 234;
const ERROR_NO_MORE_ITEMS = 259;
const MAX_NAME_CHARS = 16384;
const MAX_DATA_BYTES = 65536;

let testRoot = null;

function setTestRoot(subKey) {
  testRoot = subKey;
}

function resolve(path) {
  const [rootName, ...rest] = path.split('\\');
  const root = ROOTS[rootName];
  if (root === undefined) throw new Error(`Racine de registre inconnue : ${rootName}`);
  const subKey = rest.join('\\');
  if (rootName === 'HKCU' && testRoot) return { root, subKey: `${testRoot}\\${subKey}`, rootName };
  return { root, subKey, rootName };
}

function fail(code, what, path) {
  const error = new Error(`Registre : ${what} « ${path} » a échoué (code ${code}).`);
  error.code = code;
  return error;
}

function decodeValue(type, data) {
  const name = TYPE_NAMES[type];
  if (name === 'dword') return { type: name, data: data.readUInt32LE(0) };
  if (name === 'sz' || name === 'expand') return { type: name, data: data.toString('utf16le').replace(/\0+$/, '') };
  if (name === 'binary') return { type: name, data: data.toString('hex') };
  return { type: `raw${type}`, data: data.toString('hex') };
}

function encodeValue(value) {
  if (value.type === 'dword') {
    const b = Buffer.alloc(4);
    b.writeUInt32LE(value.data >>> 0, 0);
    return b;
  }
  if (value.type === 'sz' || value.type === 'expand') return Buffer.from(`${value.data}\0`, 'utf16le');
  if (value.type === 'binary') return Buffer.from(value.data, 'hex');
  throw new Error(`Type de valeur non géré : ${value.type}`);
}

/** @returns {{type:string,data:any}|null} */
function read(path, name) {
  const { root, subKey } = resolve(path);
  const type = Buffer.alloc(4);
  const size = Buffer.alloc(4);
  size.writeUInt32LE(MAX_DATA_BYTES, 0);
  const data = Buffer.alloc(MAX_DATA_BYTES);
  const code = RegGetValueW(root, subKey, name, RRF_RT_ANY | RRF_NOEXPAND, type, data, size);
  if (code === ERROR_FILE_NOT_FOUND) return null;
  if (code !== ERROR_SUCCESS) throw fail(code, 'lecture de', `${path}\\${name}`);
  return decodeValue(type.readUInt32LE(0), data.subarray(0, size.readUInt32LE(0)));
}

function write(path, name, value) {
  const { root, subKey, rootName } = resolve(path);
  if (rootName !== 'HKCU') throw new Error('Prisme n\'écrit que dans le registre de l\'utilisateur.');
  const data = encodeValue(value);
  const code = RegSetKeyValueW(root, subKey, name, TYPES[value.type], data, data.length);
  if (code !== ERROR_SUCCESS) throw fail(code, 'écriture de', `${path}\\${name}`);
}

function remove(path, name) {
  const { root, subKey, rootName } = resolve(path);
  if (rootName !== 'HKCU') throw new Error('Prisme n\'écrit que dans le registre de l\'utilisateur.');
  const code = RegDeleteKeyValueW(root, subKey, name);
  if (code !== ERROR_SUCCESS && code !== ERROR_FILE_NOT_FOUND) throw fail(code, 'suppression de', `${path}\\${name}`);
}

// Remet une valeur exactement comme elle était (null = elle n'existait pas).
function restore(path, name, value) {
  if (value === null) remove(path, name);
  else write(path, name, value);
}

/** Toutes les valeurs d'une clé : [{ name, type, data }]. Clé absente -> []. */
function list(path) {
  const { root, subKey } = resolve(path);
  const out = Buffer.alloc(8);
  const code = RegOpenKeyExW(root, subKey, 0, KEY_READ, out);
  if (code === ERROR_FILE_NOT_FOUND) return [];
  if (code !== ERROR_SUCCESS) throw fail(code, 'ouverture de', path);
  const key = out.readBigUInt64LE(0);
  const values = [];
  try {
    for (let index = 0; ; index++) {
      const name = Buffer.alloc(MAX_NAME_CHARS * 2);
      const nameLength = Buffer.alloc(4);
      nameLength.writeUInt32LE(MAX_NAME_CHARS, 0);
      const type = Buffer.alloc(4);
      const data = Buffer.alloc(MAX_DATA_BYTES);
      const dataSize = Buffer.alloc(4);
      dataSize.writeUInt32LE(MAX_DATA_BYTES, 0);
      const r = RegEnumValueW(key, index, name, nameLength, null, type, data, dataSize);
      if (r === ERROR_NO_MORE_ITEMS) break;
      if (r === ERROR_MORE_DATA) continue; // valeur géante : jamais une entrée de démarrage
      if (r !== ERROR_SUCCESS) throw fail(r, 'lecture de', path);
      values.push({
        name: name.toString('utf16le', 0, nameLength.readUInt32LE(0) * 2),
        ...decodeValue(type.readUInt32LE(0), data.subarray(0, dataSize.readUInt32LE(0))),
      });
    }
  } finally {
    RegCloseKey(key);
  }
  return values;
}

// Uniquement pour les tests : efface la branche jetable.
function deleteTestRoot() {
  if (!testRoot) throw new Error('Pas de branche de test.');
  const code = RegDeleteTreeW(ROOTS.HKCU, testRoot);
  if (code !== ERROR_SUCCESS && code !== ERROR_FILE_NOT_FOUND) throw fail(code, 'suppression de', testRoot);
}

module.exports = { read, write, remove, restore, list, setTestRoot, deleteTestRoot };
