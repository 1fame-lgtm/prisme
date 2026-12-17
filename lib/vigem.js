'use strict';

// Manette virtuelle via le pilote ViGEmBus (déjà utilisé par DS4Windows, gratuit, signé).
// Protocole repris de ViGEmClient (MIT, Nefarius Software Solutions e.U.) : bus trouvé par son
// interface, vérification de version, branchement d'une manette, envoi des rapports, débranchement.
// La manette virtuelle disparaît toute seule si Prisme se ferme (le pilote la lie à la poignée).

const hid = require('./hid');

const GUID_BUS = hid.guid('{96E42B22-F5E9-42F8-B043-ED0F932F014F}');
const FILE_DEVICE_BUS_EXTENDER = 0x2a;
const METHOD_BUFFERED = 0;
const FILE_WRITE_DATA = 0x2;
const IOCTL_BASE = 0x801;
const ctl = (func) => ((FILE_DEVICE_BUS_EXTENDER << 16) | (FILE_WRITE_DATA << 14) | (func << 2) | METHOD_BUFFERED) >>> 0;

const IOCTL = {
  plugin: ctl(IOCTL_BASE + 0x000),
  unplug: ctl(IOCTL_BASE + 0x001),
  checkVersion: ctl(IOCTL_BASE + 0x002),
  waitReady: ctl(IOCTL_BASE + 0x003),
  xusbSubmit: ctl(IOCTL_BASE + 0x201),
  ds4Submit: ctl(IOCTL_BASE + 0x202),
};

const COMMON_VERSION = 0x0001;
const TARGETS = {
  xbox: { type: 0, vid: 0x045e, pid: 0x028e, submit: IOCTL.xusbSubmit, reportSize: 12 }, // Xbox360Wired
  ps: { type: 2, vid: 0x054c, pid: 0x05c4, submit: IOCTL.ds4Submit, reportSize: 10 }, // DualShock4Wired
};
const MAX_SERIALS = 16;
const SETUP_TIMEOUT_MS = 4000;
const SUBMIT_TIMEOUT_MS = 500;
const ERROR_INVALID_PARAMETER = 87;

/** Le pilote est-il installé ? (lecture seule) */
const busPath = () => hid.interfacePaths(GUID_BUS)[0] ?? null;

class VirtualPad {
  #bus = null;
  #serial = 0;
  #target = null;
  #submit = null;

  /** Ouvre le bus et vérifie la version. Ne branche rien. */
  connect() {
    const path = busPath();
    if (!path) throw new Error('Le pilote ViGEmBus n\'est pas installé.');
    const { handle } = hid.openHandle(path, hid.GENERIC_READ | hid.GENERIC_WRITE, hid.FILE_SHARE_READ | hid.FILE_SHARE_WRITE, hid.FILE_FLAG_OVERLAPPED);
    if (!handle) throw new Error('Le pilote ViGEmBus refuse l\'accès.');
    const version = Buffer.alloc(8);
    version.writeUInt32LE(8, 0);
    version.writeUInt32LE(COMMON_VERSION, 4);
    if (!hid.ioctl(handle, IOCTL.checkVersion, version, SETUP_TIMEOUT_MS).ok) {
      hid.fn.CloseHandle(handle);
      throw new Error('Version de ViGEmBus trop ancienne : mets-le à jour.');
    }
    this.#bus = handle;
  }

  /** Branche la manette virtuelle (xbox ou ps). */
  plug(kind) {
    const target = TARGETS[kind];
    if (!target) throw new Error(`Manette virtuelle inconnue : ${kind}`);
    if (!this.#bus) this.connect();
    for (let serial = 1; serial <= MAX_SERIALS; serial++) {
      const plugin = Buffer.alloc(16);
      plugin.writeUInt32LE(16, 0);
      plugin.writeUInt32LE(serial, 4);
      plugin.writeUInt32LE(target.type, 8);
      plugin.writeUInt16LE(target.vid, 12);
      plugin.writeUInt16LE(target.pid, 14);
      if (!hid.ioctl(this.#bus, IOCTL.plugin, plugin, SETUP_TIMEOUT_MS).ok) continue; // numéro déjà pris
      const ready = Buffer.alloc(8);
      ready.writeUInt32LE(8, 0);
      ready.writeUInt32LE(serial, 4);
      const waited = hid.ioctl(this.#bus, IOCTL.waitReady, ready, SETUP_TIMEOUT_MS);
      // Anciens pilotes (< 1.17) : pas d'attente possible, la manette est quand même là.
      if (!waited.ok && waited.error !== ERROR_INVALID_PARAMETER) {
        this.#unplugSerial(serial);
        throw new Error('La manette virtuelle ne répond pas.');
      }
      this.#serial = serial;
      this.#target = target;
      this.#submit = Buffer.alloc(8 + target.reportSize + (target.reportSize % 4 === 0 ? 0 : 4 - (target.reportSize % 4)));
      this.#submit.writeUInt32LE(this.#submit.length, 0);
      this.#submit.writeUInt32LE(serial, 4);
      return serial;
    }
    throw new Error('Plus de place pour une manette virtuelle.');
  }

  /** Envoie un rapport déjà fabriqué (lib/pad-report.js). */
  send(report) {
    if (!this.#serial) return false;
    report.copy(this.#submit, 8, 0, this.#target.reportSize);
    return hid.ioctl(this.#bus, this.#target.submit, this.#submit, SUBMIT_TIMEOUT_MS).ok;
  }

  #unplugSerial(serial) {
    const unplug = Buffer.alloc(8);
    unplug.writeUInt32LE(8, 0);
    unplug.writeUInt32LE(serial, 4);
    hid.ioctl(this.#bus, IOCTL.unplug, unplug, SETUP_TIMEOUT_MS);
  }

  close() {
    if (this.#bus && this.#serial) this.#unplugSerial(this.#serial);
    if (this.#bus) hid.fn.CloseHandle(this.#bus);
    this.#bus = null;
    this.#serial = 0;
  }
}

/** Vérification sans rien brancher : pilote présent et version acceptée. */
function checkBus() {
  if (!busPath()) return { installed: false, ok: false };
  const pad = new VirtualPad();
  try {
    pad.connect();
    return { installed: true, ok: true };
  } catch (error) {
    return { installed: true, ok: false, error: error.message };
  } finally {
    pad.close();
  }
}

module.exports = { VirtualPad, checkBus, busPath, IOCTL, TARGETS };
