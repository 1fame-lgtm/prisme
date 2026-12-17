'use strict';

// Calculs de couleur partagés : le processus principal s'en sert pour l'écran, la fenêtre pour l'aperçu.
// Ordre réel à l'écran : saturation (Windows, matrice) -> éclat et teinte (carte NVIDIA) -> rampe gamma.

(function (root) {
  const RAMP_SIZE = 256;
  const MAX_16 = 65535;
  const LUMA = [0.2126, 0.7152, 0.0722];
  const CURVE_X = [0, 0.25, 0.5, 0.75, 1];
  const NV_VIBRANCE_DEFAULT = 50;

  const NEUTRAL = Object.freeze({
    brightness: 0,
    contrast: 1,
    gamma: 1,
    red: 1,
    green: 1,
    blue: 1,
    vibrance: NV_VIBRANCE_DEFAULT,
    hue: 0,
    curve: CURVE_X.slice(),
  });

  const clamp01 = (v) => Math.min(1, Math.max(0, v));

  // Courbe de tons : interpolation cubique monotone (Fritsch-Carlson), elle ne « rebondit » jamais.
  function curveFunction(ys) {
    const n = CURVE_X.length;
    const h = CURVE_X[1] - CURVE_X[0];
    const delta = [];
    for (let i = 0; i < n - 1; i++) delta.push((ys[i + 1] - ys[i]) / h);
    const m = [delta[0]];
    for (let i = 1; i < n - 1; i++) m.push(delta[i - 1] * delta[i] <= 0 ? 0 : (delta[i - 1] + delta[i]) / 2);
    m.push(delta[n - 2]);
    for (let i = 0; i < n - 1; i++) {
      if (delta[i] === 0) {
        m[i] = 0;
        m[i + 1] = 0;
        continue;
      }
      const a = m[i] / delta[i];
      const b = m[i + 1] / delta[i];
      const s = a * a + b * b;
      if (s > 9) {
        const t = 3 / Math.sqrt(s);
        m[i] = t * a * delta[i];
        m[i + 1] = t * b * delta[i];
      }
    }
    return (x) => {
      const i = Math.min(n - 2, Math.max(0, Math.floor(x / h)));
      const t = (x - CURVE_X[i]) / h;
      const t2 = t * t;
      const t3 = t2 * t;
      return (2 * t3 - 3 * t2 + 1) * ys[i] + (t3 - 2 * t2 + t) * h * m[i] + (-2 * t3 + 3 * t2) * ys[i + 1] + (t3 - t2) * h * m[i + 1];
    };
  }

  // Une table par canal (R, G, B), valeurs 0..1.
  function rampTables(p) {
    const curve = curveFunction(p.curve);
    const gains = [p.red, p.green, p.blue];
    const tables = [new Float32Array(RAMP_SIZE), new Float32Array(RAMP_SIZE), new Float32Array(RAMP_SIZE)];
    for (let i = 0; i < RAMP_SIZE; i++) {
      let x = clamp01(curve(i / (RAMP_SIZE - 1)));
      x = clamp01((x - 0.5) * p.contrast + 0.5 + p.brightness);
      x = Math.pow(x, 1 / p.gamma);
      for (let c = 0; c < 3; c++) tables[c][i] = clamp01(x * gains[c]);
    }
    return tables;
  }

  // Rampe au format de SetDeviceGammaRamp : 3 x 256 mots de 16 bits (R puis G puis B).
  function gammaRamp(p) {
    const tables = rampTables(p);
    const ramp = new Uint16Array(RAMP_SIZE * 3);
    for (let c = 0; c < 3; c++) {
      for (let i = 0; i < RAMP_SIZE; i++) ramp[c * RAMP_SIZE + i] = Math.round(tables[c][i] * MAX_16);
    }
    return ramp;
  }

  // Matrice 5 x 5 (vecteur ligne [r g b a 1] x M) de la loupe Windows pour la saturation.
  function saturationMatrix(s) {
    const m = [];
    for (let i = 0; i < 5; i++) m.push([0, 0, 0, 0, 0]);
    for (let i = 0; i < 3; i++) {
      for (let j = 0; j < 3; j++) m[i][j] = (1 - s) * LUMA[i] + (i === j ? s : 0);
    }
    m[3][3] = 1;
    m[4][4] = 1;
    return m;
  }

  // Rotation de teinte autour de l'axe des gris (approximation de la teinte NVIDIA pour l'aperçu).
  function hueMatrix(degrees) {
    const a = (degrees * Math.PI) / 180;
    const cos = Math.cos(a);
    const sin = Math.sin(a);
    const k = 1 / 3;
    const sq = Math.sqrt(k);
    const c1 = cos + (1 - cos) * k;
    const c2 = k * (1 - cos) - sq * sin;
    const c3 = k * (1 - cos) + sq * sin;
    return [
      [c1, c3, c2],
      [c2, c1, c3],
      [c3, c2, c1],
    ];
  }

  const isNeutralRamp = (p) => p.brightness === 0 && p.contrast === 1 && p.gamma === 1
    && p.red === 1 && p.green === 1 && p.blue === 1 && p.curve.every((y, i) => y === CURVE_X[i]);

  /**
   * Applique tous les réglages sur une image (aperçu dans l'appli) : RGBA en place.
   * @param {Uint8ClampedArray} px
   * @param {object} p réglages d'un écran
   * @param {number} saturation saturation globale (1 = normale)
   */
  function processPixels(px, p, saturation) {
    const tables = rampTables(p);
    const lut = [new Uint8Array(RAMP_SIZE), new Uint8Array(RAMP_SIZE), new Uint8Array(RAMP_SIZE)];
    for (let c = 0; c < 3; c++) for (let i = 0; i < RAMP_SIZE; i++) lut[c][i] = Math.round(tables[c][i] * 255);
    const sat = saturationMatrix(saturation);
    const hue = hueMatrix(p.hue);
    const vib = p.vibrance / NV_VIBRANCE_DEFAULT - 1;
    const doSat = saturation !== 1;
    const doHue = p.hue !== 0;
    const doVib = vib !== 0;
    for (let i = 0; i < px.length; i += 4) {
      let r = px[i] / 255;
      let g = px[i + 1] / 255;
      let b = px[i + 2] / 255;
      if (doSat) {
        const nr = r * sat[0][0] + g * sat[1][0] + b * sat[2][0];
        const ng = r * sat[0][1] + g * sat[1][1] + b * sat[2][1];
        const nb = r * sat[0][2] + g * sat[1][2] + b * sat[2][2];
        r = nr; g = ng; b = nb;
      }
      if (doVib) {
        // L'éclat pousse surtout les couleurs ternes, comme le « vibrance » des pilotes.
        const max = Math.max(r, g, b);
        const min = Math.min(r, g, b);
        const chroma = max > 0 ? (max - min) / max : 0;
        const amount = 1 + vib * (vib > 0 ? 1.15 - chroma * 0.6 : 1);
        const y = r * LUMA[0] + g * LUMA[1] + b * LUMA[2];
        r = y + (r - y) * amount;
        g = y + (g - y) * amount;
        b = y + (b - y) * amount;
      }
      if (doHue) {
        const nr = r * hue[0][0] + g * hue[0][1] + b * hue[0][2];
        const ng = r * hue[1][0] + g * hue[1][1] + b * hue[1][2];
        const nb = r * hue[2][0] + g * hue[2][1] + b * hue[2][2];
        r = nr; g = ng; b = nb;
      }
      px[i] = lut[0][Math.round(clamp01(r) * 255)];
      px[i + 1] = lut[1][Math.round(clamp01(g) * 255)];
      px[i + 2] = lut[2][Math.round(clamp01(b) * 255)];
    }
  }

  const api = { NEUTRAL, CURVE_X, NV_VIBRANCE_DEFAULT, gammaRamp, rampTables, saturationMatrix, hueMatrix, curveFunction, isNeutralRamp, processPixels };
  if (typeof module !== 'undefined' && module.exports) module.exports = api;
  else root.ColorMath = api;
})(typeof self !== 'undefined' ? self : this);
