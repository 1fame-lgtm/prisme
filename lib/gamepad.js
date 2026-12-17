'use strict';

// Service manette : trouve la manette, la montre en direct à la page « Manette » et fait tourner le
// filtre qui coupe des touches (vraie manette cachée + manette virtuelle sans les touches coupées).
//
// Pour que le jeu ne voie PAS la vraie manette, il faut l'une de ces deux choses :
//  - « exclusif » : Prisme ouvre la manette en premier et seul (aucun autre programme ne la tient) ;
//  - HidHide (pilote gratuit) : il cache la manette à tout le monde sauf à Prisme.
// Sans l'une des deux, le filtre ne démarre pas : le jeu verrait les deux manettes, la palette marcherait encore.

const path = require('node:path');
const { Worker } = require('node:worker_threads');
const hid = require('./hid');
const vigem = require('./vigem');
const { readPad } = require('./input');
const { IDS, BIT } = require('../src/shared/pad-buttons');
const { CTRL, COUNTERS } = require('./pad-worker-layout');

const WORKER = path.join(__dirname, 'pad-worker.js');
const STOP_WAIT_MS = 400;
const XINPUT_POLL_MS = 16;
const RETRY_MS = 4000;

// Manette Xbox (XInput) vers les mêmes identifiants que les PlayStation.
const XINPUT_TO_ID = { a: 'cross', b: 'circle', x: 'square', y: 'triangle', lb: 'l1', rb: 'r1', back: 'share', start: 'options', ls: 'l3', rs: 'r3', up: 'up', down: 'down', left: 'left', right: 'right' };

const ERRORS = {
  busy: 'Un autre programme tient déjà ta manette (le jeu ou Steam). Ferme-les, le filtre se lancera tout seul. Pour que ça marche même jeu ouvert : installe HidHide.',
  denied: 'Windows refuse l\'accès à la manette.',
  gone: 'La manette a été débranchée : le filtre reprendra quand elle reviendra.',
  virtual: 'La manette virtuelle n\'a pas pu être branchée.',
  bus: 'Il manque le pilote ViGEmBus (celui de DS4Windows) pour créer la manette virtuelle.',
  xinput: 'Une manette Xbox ne peut pas être filtrée sans pilote : coupe la palette dans l\'appli Accessoires Xbox (elle s\'en souvient toute seule).',
  open: 'La manette n\'a pas pu être ouverte.',
  crash: 'Le filtre s\'est arrêté sur une erreur.',
};

class PadService {
  #onState;
  #onPress;
  #onStatus;
  #hidhide;
  #pads = [];
  #xinput = false;
  #bus = { installed: false, ok: false };
  #watching = false;
  #filter = { wanted: false, output: 'xbox', disabled: 0 };
  #worker = null; // { worker, shared, ctrl, config, ready }
  #filterState = { running: false, mode: null, error: null };
  #xinputTimer = null;
  #xinputPrev = 0;
  #xinputCounts = new Array(IDS.length).fill(0);
  #lastRetry = 0;
  #busy = Promise.resolve();

  /**
   * @param {{onState:(s)=>void, onPress:(p)=>void, onStatus:()=>void, hidhideInstalled:()=>boolean}} hooks
   */
  constructor({ onState, onPress, onStatus, hidhideInstalled }) {
    this.#onState = onState;
    this.#onPress = onPress ?? (() => {});
    this.#onStatus = onStatus;
    this.#hidhide = hidhideInstalled;
  }

  status() {
    const pad = this.#pads[0] ?? null;
    return {
      pad: pad ? { key: pad.key, name: pad.name, layout: pad.layout, connection: pad.connection, paddles: pad.paddles } : null,
      xinput: !pad && this.#xinput,
      bus: this.#bus,
      hidhide: this.#hidhide(),
      filter: { ...this.#filterState, wanted: this.#filter.wanted, output: this.#filter.output },
    };
  }

  /** Relit les manettes branchées et le pilote (lecture seule), puis remet le bon fil en route. */
  refresh() {
    this.#pads = hid.listPads();
    this.#xinput = this.#pads.length === 0 && readPad() !== null;
    this.#bus = vigem.busPath() ? (this.#bus.installed ? this.#bus : vigem.checkBus()) : { installed: false, ok: false };
    return this.#queue(() => this.#sync());
  }

  setWatching(on) {
    this.#watching = Boolean(on);
    if (this.#worker) Atomics.store(this.#worker.ctrl, CTRL.watch, this.#watching ? 1 : 0);
    return this.#queue(() => this.#sync());
  }

  /** Masque des touches coupées : pris en compte au rapport suivant, sans redémarrer. */
  setDisabled(ids) {
    let mask = 0;
    for (const id of ids) if (BIT[id]) mask |= BIT[id];
    this.#filter.disabled = mask >>> 0;
    if (this.#worker) Atomics.store(this.#worker.ctrl, CTRL.disabled, mask | 0);
  }

  setFilter({ wanted, output }) {
    const changed = wanted !== this.#filter.wanted || output !== this.#filter.output;
    this.#filter.wanted = Boolean(wanted);
    this.#filter.output = output;
    if (!wanted) this.#filterState = { running: false, mode: null, error: null };
    if (changed) this.#lastRetry = 0;
    return changed ? this.#queue(() => this.#sync()) : Promise.resolve();
  }

  /**
   * Appelé régulièrement quand la page est ouverte ou le filtre voulu : suit les branchements
   * et retente le filtre si la manette était prise (par le jeu, Steam…).
   */
  poll() {
    if (!this.#watching && !this.#filter.wanted) return Promise.resolve();
    const before = this.#pads.map((p) => p.path).join('|');
    const xinputBefore = this.#xinput;
    this.#pads = hid.listPads();
    this.#xinput = this.#pads.length === 0 && readPad() !== null;
    const changed = before !== this.#pads.map((p) => p.path).join('|') || xinputBefore !== this.#xinput;
    const retry = this.#filter.wanted && !this.#filterState.running && Date.now() - this.#lastRetry >= RETRY_MS;
    if (!changed && !retry) return Promise.resolve();
    if (!this.#bus.ok && vigem.busPath()) this.#bus = vigem.checkBus();
    return this.#queue(() => this.#sync());
  }

  counters() {
    if (this.#worker) return IDS.map((_, i) => Atomics.load(this.#worker.ctrl, COUNTERS + i));
    return [...this.#xinputCounts];
  }

  stopAll() {
    this.#filter.wanted = false;
    this.#watching = false;
    this.#stopXinput();
    if (this.#worker) {
      Atomics.store(this.#worker.ctrl, CTRL.stop, 1);
      this.#worker = null;
    }
  }

  /** Charge le fil de travail sans ouvrir de manette (test de l'appli installée). */
  static ping() {
    return new Promise((resolve, reject) => {
      const worker = new Worker(WORKER, { workerData: { mode: 'ping' } });
      worker.once('message', (msg) => resolve(msg.type === 'ready'));
      worker.once('error', reject);
    });
  }

  // ---------- interne ----------

  #queue(task) {
    this.#busy = this.#busy.then(task).catch((error) => {
      this.#filterState = { running: false, mode: null, error: error.message };
    }).finally(() => this.#onStatus());
    return this.#busy;
  }

  // Ce qui doit tourner : filtre (qui sert aussi à l'affichage), simple lecture, ou rien.
  async #sync() {
    const pad = this.#pads[0] ?? null;
    if (!pad) {
      await this.#stopWorker();
      if (this.#filter.wanted) this.#filterState = { running: false, mode: null, error: this.#xinput ? ERRORS.xinput : null };
      if (this.#watching && this.#xinput) this.#startXinput();
      else this.#stopXinput();
      return;
    }
    this.#stopXinput();

    if (this.#filter.wanted && !this.#bus.ok) {
      this.#filterState = { running: false, mode: null, error: ERRORS.bus };
    } else if (this.#filter.wanted) {
      const current = this.#worker?.config;
      if (current?.output && current.path === pad.path && current.output === this.#filter.output) return;
      this.#lastRetry = Date.now();
      await this.#stopWorker();
      // D'abord seul sur la manette (le jeu ne la voit plus) ; sinon via HidHide s'il est installé.
      const started = await this.#startWorker(pad, { exclusive: true, output: this.#filter.output });
      if (started === true) {
        this.#filterState = { running: true, mode: 'exclusif', error: null };
        return;
      }
      if (started === 'busy' && this.#hidhide()) {
        const shared = await this.#startWorker(pad, { exclusive: false, output: this.#filter.output });
        if (shared === true) {
          this.#filterState = { running: true, mode: 'hidhide', error: null };
          return;
        }
      }
      this.#filterState = { running: false, mode: null, error: ERRORS[started] ?? ERRORS.open };
    }

    if (this.#watching) {
      if (this.#worker?.config.path === pad.path && !this.#worker.config.output) return;
      await this.#stopWorker();
      await this.#startWorker(pad, { exclusive: false, output: null });
    } else {
      await this.#stopWorker();
    }
  }

  // Démarre le fil ; résout true quand il lit, sinon le code d'erreur ('busy', 'gone'…).
  #startWorker(pad, { exclusive, output }) {
    const shared = new SharedArrayBuffer(4 * (COUNTERS + IDS.length));
    const ctrl = new Int32Array(shared);
    ctrl[CTRL.disabled] = this.#filter.disabled | 0;
    ctrl[CTRL.watch] = this.#watching ? 1 : 0;
    const config = { path: pad.path, parser: pad.parser, inputLength: pad.inputLength, exclusive, output, shared };
    const worker = new Worker(WORKER, { workerData: config });
    const entry = { worker, ctrl, config, stopped: null };
    entry.stopped = new Promise((resolve) => {
      worker.once('exit', resolve);
    });
    return new Promise((resolve) => {
      let settled = false;
      const settle = (value) => {
        if (settled) return;
        settled = true;
        resolve(value);
      };
      worker.on('message', (msg) => {
        if (msg.type === 'ready') {
          this.#worker = entry;
          settle(true);
        } else if (msg.type === 'state') {
          if (this.#worker === entry) this.#onState({ ...msg.state, key: pad.key });
        } else if (msg.type === 'press') {
          if (this.#worker === entry) this.#onPress(msg.press);
        } else if (msg.type === 'error') {
          settle(msg.code);
          if (this.#worker === entry && output) {
            this.#filterState = { running: false, mode: null, error: ERRORS[msg.code] ?? msg.detail ?? ERRORS.crash };
            this.#worker = null;
            this.#onStatus();
          }
        }
      });
      worker.once('error', (error) => {
        settle('crash');
        if (this.#worker === entry) {
          this.#worker = null;
          if (output) this.#filterState = { running: false, mode: null, error: `${ERRORS.crash} (${error.message})` };
          this.#onStatus();
        }
      });
      worker.once('exit', () => {
        settle('crash');
        if (this.#worker === entry) {
          this.#worker = null;
          if (output) this.#filterState = { ...this.#filterState, running: false };
          this.#onStatus();
        }
      });
    });
  }

  async #stopWorker() {
    const entry = this.#worker;
    if (!entry) return;
    this.#worker = null;
    Atomics.store(entry.ctrl, CTRL.stop, 1);
    const timeout = new Promise((resolve) => setTimeout(resolve, STOP_WAIT_MS));
    await Promise.race([entry.stopped, timeout]);
  }

  #startXinput() {
    if (this.#xinputTimer) return;
    this.#xinputTimer = setInterval(() => {
      const pad = readPad();
      if (!pad) return;
      let mask = 0;
      for (const [name, id] of Object.entries(XINPUT_TO_ID)) if (pad.buttons[name]) mask |= BIT[id];
      if (pad.lt > 0.5) mask |= BIT.l2;
      if (pad.rt > 0.5) mask |= BIT.r2;
      const rising = mask & ~this.#xinputPrev;
      for (let i = 0; i < IDS.length; i++) if (rising & (1 << i)) this.#xinputCounts[i]++;
      this.#xinputPrev = mask;
      const toByte = (v) => Math.round((v + 1) * 127.5);
      if (rising) this.#onPress({ mask: rising >>> 0, lx: toByte(pad.lx), ly: 255 - toByte(pad.ly), rx: toByte(pad.rx), ry: 255 - toByte(pad.ry), at: Date.now() });
      this.#onState({ key: 'xinput', mask, lx: toByte(pad.lx), ly: 255 - toByte(pad.ly), rx: toByte(pad.rx), ry: 255 - toByte(pad.ry), l2: Math.round(pad.lt * 255), r2: Math.round(pad.rt * 255), battery: null, charging: null });
    }, XINPUT_POLL_MS);
  }

  #stopXinput() {
    clearInterval(this.#xinputTimer);
    this.#xinputTimer = null;
  }
}

module.exports = { PadService, ERRORS };
