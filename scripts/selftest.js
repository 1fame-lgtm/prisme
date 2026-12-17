'use strict';

// Auto-test SANS RIEN CHANGER au PC : lectures seules, résolutions en mode « test » (CDS_TEST),
// registre dans une branche jetable (HKCU\Software\Prisme-Test, effacée à la fin), système simulé.
// Lancer : npm test

const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');

const results = [];
async function test(name, fn) {
  const started = Date.now();
  try {
    const info = await fn();
    results.push({ name, ok: true });
    console.log(`OK   ${name}${info ? ` — ${info}` : ''} (${Date.now() - started} ms)`);
  } catch (error) {
    results.push({ name, ok: false });
    console.log(`FAIL ${name} — ${error.stack}`);
  }
}

const wait = (ms) => new Promise((r) => setTimeout(r, ms));

(async () => {
  const display = require('../lib/display');
  const before = display.listMonitors().map((m) => `${m.gdiName} ${m.current.width}x${m.current.height}@${m.current.refresh}`);

  await test('écrans : liste + résolution normale', () => {
    const list = display.listMonitors();
    assert.ok(list.length > 0);
    for (const m of list) {
      assert.ok(m.normal.width > 0 && m.modes.length > 0);
    }
    return list.map((m) => `${m.gdiName} « ${m.name} » ${m.current.width}x${m.current.height}@${m.current.refresh} (normale ${m.normal.width}x${m.normal.height})`).join(' | ');
  });

  await test('résolution étirée : Windows accepte 1440x1080 (validation seule)', () => {
    const out = [];
    for (const m of display.listMonitors()) {
      const refresh = display.bestRefresh(m, 1440, 1080);
      if (!refresh) {
        out.push(`${m.gdiName}: 1440x1080 absente`);
        continue;
      }
      for (const scaling of ['stretch', 'center']) display.testMode(m.gdiName, { width: 1440, height: 1080, refresh, scaling }, { reference: m.normal });
      out.push(`${m.gdiName}: ok @${refresh} Hz`);
    }
    return out.join(', ');
  });

  await test('résolution inexistante refusée', () => {
    const m = display.listMonitors()[0];
    assert.throws(() => display.testMode(m.gdiName, { width: 1234, height: 567, refresh: 61, scaling: 'stretch' }, { reference: m.normal }));
  });

  const ColorMath = require('../src/shared/color-math');
  await test('couleurs : rampe neutre = identité, réglages bornés', () => {
    const ramp = ColorMath.gammaRamp(ColorMath.NEUTRAL);
    for (let i = 0; i < 256; i++) assert.equal(ramp[i], i * 257);
    const bright = ColorMath.gammaRamp({ ...ColorMath.NEUTRAL, gamma: 1.3, contrast: 1.1 });
    for (let i = 1; i < 768; i++) if (i % 256) assert.ok(bright[i] >= bright[i - 1], 'rampe croissante');
    const px = new Uint8ClampedArray([200, 100, 50, 255]);
    ColorMath.processPixels(px, { ...ColorMath.NEUTRAL, vibrance: 80 }, 1.2);
    assert.ok(px[0] > 200 && px[2] < 50, `plus vif : ${[...px]}`);
  });

  const { readRamp } = require('../lib/color');
  await test('couleurs : lecture de la rampe de chaque écran', () => display.listMonitors().map((m) => {
    const r = readRamp(m.gdiName);
    return `${m.gdiName} ${r.readUInt16LE(0)}→${r.readUInt16LE(510)}`;
  }).join(', '));

  const nvapi = require('../lib/nvapi');
  await test('NVIDIA : éclat et teinte (lecture)', () => {
    if (!nvapi.available()) return `indisponible (${nvapi.unavailableReason()})`;
    return display.listMonitors().map((m) => {
      const v = nvapi.readVibrance(m.gdiName);
      const h = nvapi.readHue(m.gdiName);
      assert.ok(v.max > v.min);
      return `${m.gdiName} éclat ${v.current} (${v.min}-${v.max}, défaut ${v.def}) teinte ${h.current}°`;
    }).join(', ');
  });

  const registry = require('../lib/registry');
  const TEST_ROOT = 'Software\\Prisme-Test';
  registry.setTestRoot(TEST_ROOT);
  await test('registre : écrire / lire / lister / remettre (branche jetable)', () => {
    const key = 'HKCU\\Software\\Demo';
    assert.equal(registry.read(key, 'A'), null);
    registry.write(key, 'A', { type: 'dword', data: 7 });
    registry.write(key, 'B', { type: 'sz', data: 'texte é' });
    registry.write(key, 'C', { type: 'binary', data: '0300ff' });
    assert.deepEqual(registry.read(key, 'A'), { type: 'dword', data: 7 });
    assert.deepEqual(registry.read(key, 'B'), { type: 'sz', data: 'texte é' });
    assert.deepEqual(registry.read(key, 'C'), { type: 'binary', data: '0300ff' });
    assert.equal(registry.list(key).length, 3);
    registry.restore(key, 'A', null);
    assert.equal(registry.read(key, 'A'), null);
    assert.throws(() => registry.write('HKLM\\Software\\X', 'Y', { type: 'dword', data: 1 }));
  });

  const { Optimizer, TWEAKS } = require('../lib/optimizer');
  const { fakeSystem } = require('../lib/system');
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'prisme-test-'));
  await test('optimiseur : appliquer puis annuler remet tout exactement', () => {
    const system = fakeSystem();
    const initialSystem = structuredClone(system.state);
    // Des valeurs « d'avant » existent déjà pour certains réglages, d'autres non.
    registry.write('HKCU\\Software\\Microsoft\\GameBar', 'AutoGameModeEnabled', { type: 'dword', data: 0 });
    registry.write('HKCU\\Software\\Microsoft\\DirectX\\UserGpuPreferences', 'DirectXUserGlobalSettings', { type: 'sz', data: 'AutoHDREnable=1;' });
    const opt = new Optimizer(path.join(tmp, 'backup.json'), { registry, system });
    const ids = opt.list().filter((t) => t.available).map((t) => t.id);
    assert.equal(ids.length, TWEAKS.length);
    for (const id of ids) opt.apply(id);
    assert.ok(opt.list().every((t) => t.on), 'tout est actif');
    assert.equal(registry.read('HKCU\\Software\\Microsoft\\DirectX\\UserGpuPreferences', 'DirectXUserGlobalSettings').data, 'AutoHDREnable=1;SwapEffectUpgradeEnable=1;VRROptimizeEnable=1;');
    // Une nouvelle instance relit la sauvegarde sur disque (Prisme relancé entre-temps).
    const again = new Optimizer(path.join(tmp, 'backup.json'), { registry, system });
    again.undoAll();
    assert.ok(again.list().every((t) => !t.on), 'tout est annulé');
    assert.deepEqual(registry.read('HKCU\\Software\\Microsoft\\GameBar', 'AutoGameModeEnabled'), { type: 'dword', data: 0 });
    assert.equal(registry.read('HKCU\\Software\\Microsoft\\GameBar', 'AllowAutoGameMode'), null);
    assert.equal(registry.read('HKCU\\Software\\Microsoft\\DirectX\\UserGpuPreferences', 'DirectXUserGlobalSettings').data, 'AutoHDREnable=1;');
    assert.deepEqual(system.state, initialSystem);
    assert.equal(again.hasBackup(), false);
    return `${ids.length} réglages`;
  });

  await test('optimiseur : applis au démarrage (couper / remettre)', () => {
    registry.write('HKCU\\Software\\Microsoft\\Windows\\CurrentVersion\\Run', 'DemoApp', { type: 'sz', data: '"C:\\Demo\\demo.exe" --tray' });
    const opt = new Optimizer(path.join(tmp, 'backup2.json'), { registry, system: fakeSystem() });
    const app = opt.startupApps().find((a) => a.name === 'DemoApp');
    assert.ok(app && app.enabled && app.exe === 'C:\\Demo\\demo.exe');
    opt.setStartup(app.key, false);
    assert.equal(opt.startupApps().find((a) => a.name === 'DemoApp').enabled, false);
    opt.undoAll();
    assert.equal(opt.startupApps().find((a) => a.name === 'DemoApp').enabled, true);
  });
  registry.deleteTestRoot();
  registry.setTestRoot(null);

  await test('optimiseur : état réel du PC (lecture seule)', async () => {
    const { realSystem } = require('../lib/system');
    const opt = new Optimizer(path.join(tmp, 'real.json'), { registry, system: realSystem });
    const list = opt.list();
    const startup = opt.startupApps();
    const cache = await opt.shaderCacheSize();
    assert.ok(!fs.existsSync(path.join(tmp, 'real.json')), 'aucune sauvegarde : rien n\'a été changé');
    return `${list.filter((t) => t.on).length}/${list.length} déjà actifs, ${startup.length} applis au démarrage, caches ${(cache / 1048576).toFixed(0)} Mo`;
  });

  const games = require('../lib/games');
  await test('jeux installés', () => {
    const { games: found, errors } = games.detect();
    assert.equal(errors.length, 0, errors.join(' '));
    return found.map((g) => `${g.name} (${g.source}${g.exe ? '' : ', sans exe'})`).join(', ') || 'aucun';
  });

  const processes = require('../lib/processes');
  await test('programmes : liste, premier plan, fenêtres visibles', () => {
    const list = processes.list();
    assert.ok(list.length > 10);
    const fg = processes.foregroundPid();
    const exe = fg ? processes.exePath(fg) : null;
    const visible = processes.pidsWithVisibleWindows();
    const self = processes.exePath(process.pid);
    assert.ok(self && self.toLowerCase().endsWith('.exe'));
    assert.ok(processes.memory(process.pid) > 0);
    return `${list.length} programmes, ${visible.size} avec fenêtre, premier plan : ${exe ? path.basename(exe) : '—'}`;
  });

  const boost = require('../lib/boost');
  await test('Game Boost : ce qui serait fermé (rien n\'est fermé)', () => {
    const found = boost.scan();
    return found.map((f) => `${f.name}${f.closable ? '' : ' (protégé)'} ${(f.memory / 1048576).toFixed(0)} Mo`).join(', ') || 'rien à fermer';
  });

  const { SystemMonitor } = require('../lib/sysinfo');
  await test('HUD performance : CPU, GPU, RAM, ping, débit', async () => {
    let last = null;
    const monitor = new SystemMonitor((s) => { last = s; });
    monitor.start();
    await wait(4300);
    monitor.stop();
    assert.ok(last && last.cpu !== null && last.ramUsed > 0);
    return `CPU ${last.cpu?.toFixed(0)} %, GPU ${last.gpu?.toFixed(0)} %, RAM ${(last.ramUsed / 2 ** 30).toFixed(1)} Go, ping ${last.ping ?? '—'} ms, débit ${((last.download ?? 0) / 1024).toFixed(0)} Ko/s`;
  });

  const { MediaWatcher, parseLrc } = require('../lib/media');
  await test('paroles LRC', () => {
    const lines = parseLrc('[00:12.50]Bonjour\n[01:02.00][01:30.10]Refrain\n[ar:x]');
    assert.deepEqual(lines.map((l) => [l.t, l.text]), [[12.5, 'Bonjour'], [62, 'Refrain'], [90.1, 'Refrain']]);
  });

  await test('musique en cours (contrôles multimédias Windows)', async () => {
    let last = null;
    const watcher = new MediaWatcher({ fetchImpl: fetch, onUpdate: (c) => { last = c; } });
    watcher.start();
    for (let i = 0; i < 40 && !last; i++) await wait(250);
    await wait(2500);
    watcher.stop();
    assert.ok(last, 'le lecteur PowerShell a répondu');
    if (!last.track) return 'aucune musique en cours';
    return `« ${last.track.title} » — ${last.track.artist} (${last.track.playing ? 'lecture' : 'pause'}), pochette ${last.cover ? 'oui' : 'non'}, paroles ${last.lyrics.lines ? `${last.lyrics.lines.length} lignes` : (last.lyrics.loading ? 'en chargement' : 'aucune')}`;
  });

  const { readPad } = require('../lib/input');
  await test('manette (lecture)', () => {
    const pad = readPad();
    return pad ? `manette ${pad.slot}` : 'aucune manette XInput branchée';
  });

  const Crosshair = require('../src/shared/crosshair');
  const { CROSSHAIR_STYLES, CROSSHAIR_DEFAULT, COLOR_PRESETS } = require('../src/shared/presets');
  await test('viseur : 15 styles, code de partage aller-retour', () => {
    assert.equal(CROSSHAIR_STYLES.length, 15);
    for (const style of CROSSHAIR_STYLES) {
      const c = { ...CROSSHAIR_DEFAULT, style: style.id, color: '#ff00aa', rotation: 45, gap: 3.5 };
      assert.ok(Crosshair.isValid(c));
      assert.deepEqual(Crosshair.decode(Crosshair.encode(c)), c);
      assert.ok(Crosshair.extent(c) > 8);
    }
    assert.throws(() => Crosshair.decode('PR1-zz'));
    return Crosshair.encode(CROSSHAIR_DEFAULT);
  });

  const { Settings } = require('../lib/store');
  await test('réglages : défauts, fusion, refus d\'une valeur invalide', () => {
    const file = path.join(tmp, 'settings.json');
    const s = new Settings(file);
    s.update({ color: { monitors: { a: { ...COLOR_PRESETS[1].values, preset: 'eclat' } } } });
    s.update({ hud: { perf: { metrics: { graph: true } } } });
    assert.equal(s.get().hud.perf.metrics.cpu, true);
    assert.throws(() => s.update({ crosshair: { size: 999 } }));
    assert.equal(s.get().crosshair.size, CROSSHAIR_DEFAULT.size);
    s.update({ color: { monitors: { a: null } } });
    assert.deepEqual(s.get().color.monitors, {});
    assert.equal(new Settings(file).get().hud.perf.metrics.graph, true);
  });

  const PadButtons = require('../src/shared/pad-buttons');
  const report = require('../lib/pad-report');
  await test('manette : lecture DS4/DualSense, touches coupées, rapports Xbox et PS', () => {
    const buf = Buffer.alloc(64);
    buf.set([0x01, 0, 0, 128, 128, 0x07 | 0x20, 0x01 | 0x08, 0x01, 0, 200]);
    const s = report.parseDs4(buf);
    assert.deepEqual(PadButtons.idsOf(s.mask), ['cross', 'l1', 'r2', 'ps', 'up', 'left']);
    assert.equal(s.lx, 0);
    assert.equal(s.r2, 200);
    const cut = report.applyMask(s, PadButtons.maskOf(['r2', 'left']));
    assert.deepEqual(PadButtons.idsOf(cut.mask), ['cross', 'l1', 'ps', 'up']);
    assert.equal(cut.r2, 0);
    const x = report.xusbReport(cut);
    assert.equal(x.readUInt16LE(0), 0x0001 | 0x1000 | 0x0100 | 0x0400);
    assert.equal(x.readInt16LE(4), -32768);
    assert.equal(x.readInt16LE(6), 32767); // haut = positif chez Xbox
    const d = report.ds4Report(cut);
    assert.equal(d.readUInt16LE(4) & 0x0f, 0); // chapeau : haut
    assert.equal(report.ds4Report(report.NEUTRAL).readUInt16LE(4) & 0x0f, 8);
    const edge = Buffer.alloc(64);
    edge.set([0x01, 128, 128, 128, 128, 0, 0, 0, 0x08, 0, 0x40]);
    assert.deepEqual(PadButtons.idsOf(report.parseDualSense(edge).mask), ['pl']); // chapeau 8 = croix relâchée
    assert.equal(report.parseDs4(Buffer.from([0x05, 1, 2])), null);
    assert.equal(PadButtons.label('cross', 'xbox'), 'A');
    return `${PadButtons.IDS.length} touches`;
  });

  await test('réglages : manette et entretien validés', () => {
    const s = new Settings(path.join(tmp, 'settings-pad.json'));
    s.update({ pad: { disabled: ['cross', 'pl'], paddles: { p1: 'cross' }, output: 'ps' } });
    assert.throws(() => s.update({ pad: { disabled: ['nope'] } }));
    assert.throws(() => s.update({ pad: { disabled: ['cross', 'cross'] } }));
    assert.throws(() => s.update({ pad: { paddles: { p9: 'cross' } } }));
    assert.throws(() => s.update({ pad: { output: 'wii' } }));
    s.update({ pad: { paddles: { p1: null } } });
    assert.deepEqual(s.get().pad.paddles, {});
    s.update({ maintenance: { playtime: { '2026-12-10': 3600, '2026-12-11': 60 } } });
    s.update({ maintenance: { playtime: { '2026-12-10': null } } });
    assert.deepEqual(s.get().maintenance.playtime, { '2026-12-11': 60 });
    assert.throws(() => s.update({ maintenance: { playtime: { hier: 1 } } }));
    assert.throws(() => s.update({ maintenance: { history: [{ at: 1, kind: 'pirate', value: 1 }] } }));
    assert.equal(s.get().maintenance.targets.shaders, false);
    s.update({ hud: { perf: { monitor: null } } }); // ailleurs, null reste une valeur
    assert.ok('monitor' in s.get().hud.perf);
  });

  const cleaner = require('../lib/cleaner');
  await test('nettoyage : vieux fichiers seulement, dossier de test', async () => {
    const dir = path.join(tmp, 'junk');
    fs.mkdirSync(path.join(dir, 'sub'), { recursive: true });
    fs.writeFileSync(path.join(dir, 'old.tmp'), Buffer.alloc(5000));
    fs.writeFileSync(path.join(dir, 'sub', 'old2.tmp'), Buffer.alloc(3000));
    fs.writeFileSync(path.join(dir, 'new.tmp'), Buffer.alloc(700));
    const old = new Date(Date.now() - 3 * 86400000);
    fs.utimesSync(path.join(dir, 'old.tmp'), old, old);
    fs.utimesSync(path.join(dir, 'sub', 'old2.tmp'), old, old);
    const all = { temp: { dirs: [dir], minAgeMs: 86400000 } };
    assert.deepEqual(await cleaner.scan(['temp'], all), { temp: 8000 });
    const r = await cleaner.clean(['temp'], all);
    assert.equal(r.freed, 8000);
    assert.ok(fs.existsSync(path.join(dir, 'new.tmp')));
    assert.ok(!fs.existsSync(path.join(dir, 'sub')));
    await assert.rejects(() => cleaner.clean(['system32'], all));
    const sizes = await cleaner.scan();
    return `sur ce PC (lecture seule) : ${Object.entries(sizes).map(([k, v]) => `${k} ${Math.round(v / 2 ** 20)} Mo`).join(', ')}`;
  });

  const memory = require('../lib/memory');
  await test('RAM Boost : jeu, ses enfants et Windows protégés (liste simulée)', () => {
    const list = [
      { pid: 10, parent: 1, exe: 'RocketLeague.exe' },
      { pid: 11, parent: 10, exe: 'CrashHelper.exe' },
      { pid: 12, parent: 11, exe: 'webhelper.exe' },
      { pid: 20, parent: 1, exe: 'explorer.exe' },
      { pid: 21, parent: 1, exe: 'chrome.exe' },
      { pid: 22, parent: 1, exe: 'Discord.exe' },
      { pid: 30, parent: 1, exe: 'prisme.exe' },
    ];
    const picked = memory.pickTargets(list, { keep: new Set([22]), isGame: (exe) => exe === 'RocketLeague.exe', self: 30 });
    assert.deepEqual(picked.map((p) => p.pid), [21]);
    const m = memory.memoryStatus();
    assert.ok(m.total > m.available && m.available > 0);
    return `mémoire libre ${Math.round(m.available / 2 ** 30)} / ${Math.round(m.total / 2 ** 30)} Go (rien vidé)`;
  });

  const engineLib = require('../lib/engine');
  await test('latence moteur : une ligne changée puis remise à l\'octet près (fichiers de test)', () => {
    const ini = '[Core.System]\r\nPaths=..\r\n\r\n[SystemSettings]\r\nFullscreen=True\r\nOneFrameThreadLag=True\r\nVSync=False\r\n';
    assert.equal(engineLib.readValue(ini, 'SystemSettings', 'OneFrameThreadLag'), 'True');
    const w = engineLib.writeValue(ini, 'SystemSettings', 'OneFrameThreadLag', 'False');
    assert.equal(w.text, ini.replace('OneFrameThreadLag=True', 'OneFrameThreadLag=False'));
    assert.equal(engineLib.restoreValue(w.text, 'SystemSettings', 'OneFrameThreadLag', w.previous), ini);
    const added = engineLib.writeValue('[/Script/Engine.RendererSettings]\nr.X=1\n', 'SystemSettings', 'r.OneFrameThreadLag', '0');
    assert.equal(added.text, '[/Script/Engine.RendererSettings]\nr.X=1\n[SystemSettings]\nr.OneFrameThreadLag=0\n');
    assert.equal(engineLib.restoreValue(added.text, 'SystemSettings', 'r.OneFrameThreadLag', null), '[/Script/Engine.RendererSettings]\nr.X=1\n[SystemSettings]\n');

    const docs = path.join(tmp, 'docs');
    const local = path.join(tmp, 'local');
    const rlFile = path.join(docs, 'My Games', 'Rocket League', 'TAGame', 'Config', 'TASystemSettings.ini');
    const ueFile = path.join(local, 'MonJeu', 'Saved', 'Config', 'Windows', 'Engine.ini');
    const skipFile = path.join(local, 'FortniteGame', 'Saved', 'Config', 'Windows', 'Engine.ini');
    for (const f of [rlFile, ueFile, skipFile]) fs.mkdirSync(path.dirname(f), { recursive: true });
    fs.writeFileSync(rlFile, ini);
    fs.writeFileSync(ueFile, '[Core.Log]\n');
    fs.writeFileSync(skipFile, '');
    let running = true;
    const e = new engineLib.EngineTweaks({ backupFile: path.join(tmp, 'engine-backup.json'), documents: docs, local, isRunning: () => running });
    assert.deepEqual(e.list().map((g) => g.id), ['rocketleague', 'ue:monjeu']);
    assert.throws(() => e.apply('rocketleague'), /Ferme Rocket League/);
    running = false;
    e.apply('rocketleague');
    e.apply('ue:monjeu');
    assert.ok(e.list().every((g) => g.on && g.backedUp));
    e.undo('rocketleague');
    e.undo('ue:monjeu');
    assert.equal(fs.readFileSync(rlFile, 'utf8'), ini);
    assert.equal(fs.readFileSync(ueFile, 'utf8'), '[Core.Log]\n[SystemSettings]\n');
    const real = engineLib.findGames({ documents: path.join(os.homedir(), 'Documents') });
    return `sur ce PC (lecture seule) : ${real.map((g) => g.name).join(', ') || 'aucun'}`;
  });

  const { PadService } = require('../lib/gamepad');
  await test('manette : le lecteur en arrière-plan démarre (sans ouvrir la manette)', async () => {
    assert.equal(await PadService.ping(), true);
  });

  const vigem = require('../lib/vigem');
  await test('manette virtuelle : pilote ViGEmBus (lecture seule)', () => {
    const bus = vigem.checkBus();
    return bus.installed ? `installé, ${bus.ok ? 'prêt' : 'version trop ancienne'}` : 'non installé';
  });

  const hid = require('../lib/hid');
  await test('manettes HID branchées (liste seule, rien ouvert)', () => {
    const pads = hid.listPads();
    return pads.length ? pads.map((p) => `${p.name} (${p.connection})`).join(', ') : 'aucune';
  });

  fs.rmSync(tmp, { recursive: true, force: true });
  const after = display.listMonitors().map((m) => `${m.gdiName} ${m.current.width}x${m.current.height}@${m.current.refresh}`);
  await test('écran inchangé après les tests', () => {
    assert.deepEqual(after, before);
    return after.join(', ');
  });

  const failed = results.filter((r) => !r.ok).length;
  console.log(`\n${results.length - failed}/${results.length} réussis`);
  process.exit(failed ? 1 : 0);
})();
