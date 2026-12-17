'use strict';

// Mesures pour le HUD performance, prises directement dans Windows (compteurs PDH, ping ICMP) :
// pas de programme lancé en plus, presque aucun coût. Ne tourne que quand le HUD est affiché.

const os = require('node:os');
const dns = require('node:dns').promises;
const net = require('node:net');
const { koffi } = require('./win32');

const pdh = koffi.load('pdh.dll');
const PdhOpenQueryW = pdh.func('uint32_t __stdcall PdhOpenQueryW(str16 source, uintptr_t user, void *query)');
const PdhAddEnglishCounterW = pdh.func('uint32_t __stdcall PdhAddEnglishCounterW(uintptr_t query, str16 path, uintptr_t user, void *counter)');
const PdhCollectQueryData = pdh.func('uint32_t __stdcall PdhCollectQueryData(uintptr_t query)');
const PdhGetFormattedCounterArrayW = pdh.func('uint32_t __stdcall PdhGetFormattedCounterArrayW(uintptr_t counter, uint32_t format, void *size, void *count, void *items)');
const PdhCloseQuery = pdh.func('uint32_t __stdcall PdhCloseQuery(uintptr_t query)');

const iphlpapi = koffi.load('iphlpapi.dll');
const IcmpCreateFile = iphlpapi.func('void * __stdcall IcmpCreateFile()');
const IcmpCloseHandle = iphlpapi.func('int __stdcall IcmpCloseHandle(void *handle)');
const IcmpSendEcho = iphlpapi.func('uint32_t __stdcall IcmpSendEcho(void *handle, uint32_t dest, void *data, uint16_t size, void *options, void *reply, uint32_t replySize, uint32_t timeout)');

const COUNTERS = {
  cpu: '\\Processor Information(_Total)\\% Processor Utility',
  gpu: '\\GPU Engine(*engtype_3D)\\Utilization Percentage',
  download: '\\Network Interface(*)\\Bytes Received/sec',
};
const PDH_FMT_DOUBLE = 0x200;
const PDH_FMT_NOCAP100 = 0x8000;
const PDH_MORE_DATA = 0x800007d2;
const PDH_CSTATUS_VALID = 0;
const PDH_CSTATUS_NEW_DATA = 1;
const ITEM_SIZE = 24; // PDH_FMT_COUNTERVALUE_ITEM_W : nom (8) + statut (4 + 4) + valeur (8)
const ITEM_STATUS = 8;
const ITEM_VALUE = 16;
const PING_PAYLOAD = 32;
const PING_REPLY_SIZE = 128;
const PING_TIMEOUT_MS = 1000;
const ICMP_REPLY_STATUS = 4;
const ICMP_REPLY_RTT = 8;
const SAMPLE_MS = 1000;
const PING_EVERY = 2; // un ping toutes les 2 mesures
const HISTORY = 60;

function check(code, what) {
  if (code !== 0) throw new Error(`${what} : compteur Windows indisponible (code 0x${code.toString(16)}).`);
}

function sumCounter(counter) {
  const size = Buffer.alloc(4);
  const count = Buffer.alloc(4);
  const format = PDH_FMT_DOUBLE | PDH_FMT_NOCAP100;
  let code = PdhGetFormattedCounterArrayW(counter, format, size, count, null);
  if (code !== PDH_MORE_DATA) return null; // pas encore deux mesures, ou aucune instance (pas de réseau…)
  const items = Buffer.alloc(size.readUInt32LE(0));
  code = PdhGetFormattedCounterArrayW(counter, format, size, count, items);
  if (code !== 0) return null;
  let sum = 0;
  for (let i = 0; i < count.readUInt32LE(0); i++) {
    const status = items.readUInt32LE(i * ITEM_SIZE + ITEM_STATUS);
    if (status === PDH_CSTATUS_VALID || status === PDH_CSTATUS_NEW_DATA) sum += items.readDoubleLE(i * ITEM_SIZE + ITEM_VALUE);
  }
  return sum;
}

async function resolveIpv4(host) {
  if (net.isIPv4(host)) return host;
  const { address } = await dns.lookup(host, { family: 4 });
  return address;
}

class SystemMonitor {
  #query = null;
  #counters = {};
  #timer = null;
  #icmp = null;
  #pingHost = '1.1.1.1';
  #pingIp = null;
  #tick = 0;
  #onSample;
  #last = { cpu: null, gpu: null, ramUsed: null, ramTotal: os.totalmem(), ping: null, download: null, history: { cpu: [], gpu: [], ping: [] } };

  constructor(onSample) {
    this.#onSample = onSample;
  }

  get running() {
    return this.#timer !== null;
  }

  setPingHost(host) {
    this.#pingHost = host;
    this.#pingIp = null;
  }

  start() {
    if (this.#timer) return;
    const q = Buffer.alloc(8);
    check(PdhOpenQueryW(null, 0, q), 'Ouverture des compteurs');
    this.#query = q.readBigUInt64LE(0);
    for (const [key, counterPath] of Object.entries(COUNTERS)) {
      const c = Buffer.alloc(8);
      check(PdhAddEnglishCounterW(this.#query, counterPath, 0, c), key);
      this.#counters[key] = c.readBigUInt64LE(0);
    }
    PdhCollectQueryData(this.#query);
    this.#icmp = IcmpCreateFile();
    this.#timer = setInterval(() => this.#sample(), SAMPLE_MS);
  }

  stop() {
    if (!this.#timer) return;
    clearInterval(this.#timer);
    this.#timer = null;
    PdhCloseQuery(this.#query);
    this.#query = null;
    this.#counters = {};
    IcmpCloseHandle(this.#icmp);
    this.#icmp = null;
  }

  #push(key, value) {
    const list = this.#last.history[key];
    list.push(value);
    if (list.length > HISTORY) list.shift();
  }

  #sample() {
    PdhCollectQueryData(this.#query);
    const cpu = sumCounter(this.#counters.cpu);
    const gpu = sumCounter(this.#counters.gpu);
    const download = sumCounter(this.#counters.download);
    const last = this.#last;
    last.cpu = cpu === null ? null : Math.min(100, cpu);
    last.gpu = gpu === null ? null : Math.min(100, gpu);
    last.download = download;
    last.ramTotal = os.totalmem();
    last.ramUsed = last.ramTotal - os.freemem();
    if (last.cpu !== null) this.#push('cpu', last.cpu);
    if (last.gpu !== null) this.#push('gpu', last.gpu);
    if (this.#tick++ % PING_EVERY === 0) this.#ping();
    this.#onSample(this.snapshot());
  }

  #ping() {
    const icmp = this.#icmp;
    (async () => {
      if (!this.#pingIp) this.#pingIp = await resolveIpv4(this.#pingHost);
      const dest = Buffer.from(this.#pingIp.split('.').map(Number)).readUInt32LE(0);
      const reply = Buffer.alloc(PING_REPLY_SIZE);
      const data = Buffer.alloc(PING_PAYLOAD, 0x70);
      // Appel asynchrone : le ping attend sur un fil à part, jamais sur celui de l'appli.
      const count = await new Promise((resolve, reject) => {
        IcmpSendEcho.async(icmp, dest, data, PING_PAYLOAD, null, reply, PING_REPLY_SIZE, PING_TIMEOUT_MS, (error, n) => (error ? reject(error) : resolve(n)));
      });
      if (this.#icmp !== icmp) return;
      const ok = count > 0 && reply.readUInt32LE(ICMP_REPLY_STATUS) === 0;
      this.#last.ping = ok ? reply.readUInt32LE(ICMP_REPLY_RTT) : null;
      if (ok) this.#push('ping', this.#last.ping);
    })().catch(() => {
      this.#last.ping = null; // hors ligne ou hôte introuvable : le HUD affiche « — »
    });
  }

  snapshot() {
    return structuredClone(this.#last);
  }
}

module.exports = { SystemMonitor };
