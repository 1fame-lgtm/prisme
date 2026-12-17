'use strict';

// Fil de travail de la manette (worker_threads) : lit la vraie manette en continu, compte les appuis,
// et en mode filtre renvoie chaque rapport à la manette virtuelle sans les touches coupées.
// Tourne à part pour que rien dans l'appli (fenêtres, minuteurs) ne retarde une entrée.
// Commande par mémoire partagée (pas de messages à attendre) : voir pad-worker-layout.js.

const { parentPort, workerData } = require('node:worker_threads');

const { CTRL, COUNTERS } = require('./pad-worker-layout');
const READ_TIMEOUT_MS = 50;
const POST_EVERY_MS = 16; // ~60 envois par seconde au plus vers la fenêtre
const AXIS_NOISE = 2;

function run() {
  if (workerData.mode === 'ping') {
    require('./hid');
    require('./vigem');
    require('./pad-report');
    parentPort.postMessage({ type: 'ready', mode: 'ping' });
    return;
  }

  const hid = require('./hid');
  const { VirtualPad } = require('./vigem');
  const report = require('./pad-report');
  const { IDS } = require('../src/shared/pad-buttons');

  const ctrl = new Int32Array(workerData.shared);
  const { path, parser, inputLength, exclusive, output } = workerData;
  const parse = report.PARSERS[parser];

  const opened = hid.openPad(path, { exclusive });
  if (!opened.handle) {
    parentPort.postMessage({ type: 'error', code: typeof opened.error === 'string' ? opened.error : 'open', detail: opened.error });
    return;
  }
  const reader = new hid.ReportReader(opened.handle, inputLength);
  let virtual = null;
  try {
    if (output) {
      virtual = new VirtualPad();
      virtual.plug(output);
    }
    parentPort.postMessage({ type: 'ready', exclusive, output: output ?? null });

    const pack = output === 'ps' ? report.ds4Report : report.xusbReport;
    const packed = Buffer.alloc(output === 'ps' ? 10 : 12);
    let previous = 0;
    let posted = null;
    let lastPost = 0;
    let latest = null;

    while (Atomics.load(ctrl, CTRL.stop) === 0) {
      const length = reader.read(READ_TIMEOUT_MS);
      if (length < 0) {
        parentPort.postMessage({ type: 'error', code: 'gone' });
        break;
      }
      if (length > 0) {
        const s = parse(reader.buffer, length);
        if (s) {
          const rising = s.mask & ~previous;
          if (rising) {
            for (let i = 0; i < IDS.length; i++) if (rising & (1 << i)) Atomics.add(ctrl, COUNTERS + i, 1);
            // Chaque appui part tout de suite avec la position des sticks (testeur de flips).
            if (Atomics.load(ctrl, CTRL.watch) === 1) parentPort.postMessage({ type: 'press', press: { mask: rising >>> 0, lx: s.lx, ly: s.ly, rx: s.rx, ry: s.ry, at: Date.now() } });
          }
          previous = s.mask;
          if (virtual) virtual.send(pack(report.applyMask(s, Atomics.load(ctrl, CTRL.disabled) >>> 0), packed));
          latest = s;
        }
      }
      if (latest && Atomics.load(ctrl, CTRL.watch) === 1 && Date.now() - lastPost >= POST_EVERY_MS && changed(posted, latest)) {
        posted = latest;
        lastPost = Date.now();
        parentPort.postMessage({ type: 'state', state: latest });
      }
    }
  } catch (error) {
    parentPort.postMessage({ type: 'error', code: 'virtual', detail: error.message });
  } finally {
    virtual?.close();
    reader.close();
    hid.fn.CloseHandle(opened.handle);
    parentPort.postMessage({ type: 'stopped' });
  }
}

function changed(a, b) {
  if (!a) return true;
  if (a.mask !== b.mask || a.battery !== b.battery) return true;
  return ['lx', 'ly', 'rx', 'ry', 'l2', 'r2'].some((k) => Math.abs(a[k] - b[k]) > AXIS_NOISE);
}

try {
  run();
} catch (error) {
  parentPort.postMessage({ type: 'error', code: 'crash', detail: error.message });
}
