'use strict';

// Couleurs de l'écran :
// - luminosité, contraste, gamma, rouge / vert / bleu, courbe : rampe gamma de chaque écran (toutes cartes) ;
// - éclat et teinte : pilote NVIDIA, par écran (voir nvapi.js) ;
// - saturation : matrice de couleur de la loupe Windows, sur tous les écrans d'un coup.
// Avant le premier changement, l'état d'origine est écrit sur disque : si Prisme plante, il le remet au
// démarrage suivant. En quittant ou en coupant, tout revient exactement comme avant.

const fs = require('node:fs');
const { koffi, fn } = require('./win32');
const nvapi = require('./nvapi');
const ColorMath = require('../src/shared/color-math');

const RAMP_BYTES = 256 * 3 * 2;
const MAG_EFFECT_BYTES = 5 * 5 * 4;

let magnification = null;
function mag() {
  if (magnification) return magnification;
  const lib = koffi.load('magnification.dll');
  magnification = {
    initialize: lib.func('int __stdcall MagInitialize()'),
    uninitialize: lib.func('int __stdcall MagUninitialize()'),
    setEffect: lib.func('int __stdcall MagSetFullscreenColorEffect(void *effect)'),
  };
  return magnification;
}

function withDisplayDc(gdiName, work) {
  const dc = fn.CreateDCW('DISPLAY', gdiName, null, null);
  if (!dc) throw new Error(`Écran ${gdiName} introuvable.`);
  try {
    return work(dc);
  } finally {
    fn.DeleteDC(dc);
  }
}

function readRamp(gdiName) {
  const buffer = Buffer.alloc(RAMP_BYTES);
  return withDisplayDc(gdiName, (dc) => {
    if (!fn.GetDeviceGammaRamp(dc, buffer)) throw new Error(`Impossible de lire les couleurs de ${gdiName}.`);
    return buffer;
  });
}

function writeRamp(gdiName, buffer) {
  withDisplayDc(gdiName, (dc) => {
    if (!fn.SetDeviceGammaRamp(dc, buffer)) {
      throw new Error('Windows refuse un réglage aussi fort sur cet écran : baisse un peu la luminosité, le contraste ou le gamma.');
    }
  });
}

const rampBuffer = (params) => Buffer.from(ColorMath.gammaRamp(params).buffer);

class ColorService {
  #backupFile;
  #backup; // { monitors: { [gdiName]: { ramp, vibrance, hue } }, saturation }
  #applied = new Map(); // gdiName -> rampe posée par Prisme (Buffer), pour la reposer si Windows l'efface
  #saturation = 1;

  constructor(backupFile) {
    this.#backupFile = backupFile;
    this.#backup = null;
  }

  // Après un plantage : remet l'écran tel qu'il était avant Prisme.
  recoverFromCrash() {
    if (!fs.existsSync(this.#backupFile)) return false;
    this.#backup = JSON.parse(fs.readFileSync(this.#backupFile, 'utf8'));
    this.restoreAll();
    return true;
  }

  #remember(gdiName) {
    if (!this.#backup) this.#backup = { monitors: {} };
    if (this.#backup.monitors[gdiName]) return;
    const entry = { ramp: readRamp(gdiName).toString('base64'), vibrance: null, hue: null };
    if (nvapi.available()) {
      entry.vibrance = nvapi.readVibrance(gdiName).current;
      entry.hue = nvapi.readHue(gdiName).current;
    }
    this.#backup.monitors[gdiName] = entry;
    this.#saveBackup();
  }

  #saveBackup() {
    const tmp = `${this.#backupFile}.tmp`;
    fs.writeFileSync(tmp, JSON.stringify(this.#backup));
    fs.renameSync(tmp, this.#backupFile);
  }

  /** Pose tous les réglages d'un écran. */
  apply(gdiName, params) {
    this.#remember(gdiName);
    const ramp = rampBuffer(params);
    writeRamp(gdiName, ramp);
    this.#applied.set(gdiName, ramp);
    if (nvapi.available()) {
      nvapi.setVibrance(gdiName, params.vibrance);
      nvapi.setHue(gdiName, params.hue);
    }
  }

  /** Saturation de tout le bureau (1 = normale : la loupe Windows est alors complètement arrêtée). */
  setSaturation(value) {
    if (value === this.#saturation) return;
    const m = mag();
    if (value === 1) {
      m.uninitialize();
      this.#saturation = 1;
      return;
    }
    if (this.#saturation === 1 && !m.initialize()) throw new Error('Windows refuse la saturation (loupe indisponible).');
    if (!this.#backup) this.#backup = { monitors: {} };
    this.#backup.saturation = true;
    this.#saveBackup();
    const effect = Buffer.alloc(MAG_EFFECT_BYTES);
    ColorMath.saturationMatrix(value).flat().forEach((v, i) => effect.writeFloatLE(v, i * 4));
    if (!m.setEffect(effect)) throw new Error('Windows a refusé la saturation.');
    this.#saturation = value;
  }

  /** Remet un écran comme avant Prisme. */
  restore(gdiName) {
    const entry = this.#backup?.monitors[gdiName];
    this.#applied.delete(gdiName);
    if (!entry) return;
    writeRamp(gdiName, Buffer.from(entry.ramp, 'base64'));
    if (entry.vibrance !== null && nvapi.available()) nvapi.setVibrance(gdiName, entry.vibrance);
    if (entry.hue !== null && nvapi.available()) nvapi.setHue(gdiName, entry.hue);
    delete this.#backup.monitors[gdiName];
    this.#saveBackup();
  }

  /** Tout remettre comme avant (couper les couleurs, quitter). Chaque écran est tenté même si un autre échoue. */
  restoreAll() {
    const errors = [];
    for (const gdiName of Object.keys(this.#backup?.monitors ?? {})) {
      try {
        this.restore(gdiName);
      } catch (error) {
        errors.push(`${gdiName} : ${error.message}`);
      }
    }
    if (this.#saturation !== 1) this.setSaturation(1);
    if (errors.length > 0) throw new Error(`Couleurs pas remises partout. ${errors.join(' ')}`);
    this.#backup = null;
    fs.rmSync(this.#backupFile, { force: true });
  }

  // Windows efface la rampe après un changement de résolution, l'écran de verrouillage, une fenêtre UAC…
  reassert() {
    for (const [gdiName, ramp] of this.#applied) {
      if (!readRamp(gdiName).equals(ramp)) writeRamp(gdiName, ramp);
    }
  }

  isApplied(gdiName) {
    return this.#applied.has(gdiName);
  }

  get saturation() {
    return this.#saturation;
  }
}

module.exports = { ColorService, readRamp };
