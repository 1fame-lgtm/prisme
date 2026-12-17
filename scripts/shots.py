"""Captures de toutes les pages de Prisme, SANS fenêtre (Chromium headless) et sans Electron.

La fenêtre reçoit un faux `window.prisme` rempli avec l'état lu (en lecture seule) par mock-state.js :
rien n'est appliqué sur le PC. Cherche aussi les textes qui se chevauchent et les erreurs JS.
Usage : python -I scripts/shots.py [dossier de sortie]
"""

import json
import subprocess
import sys
from pathlib import Path

from playwright.sync_api import sync_playwright

ROOT = Path(__file__).resolve().parent.parent
OUT = Path(sys.argv[1]) if len(sys.argv) > 1 else ROOT / "captures"
SIZES = [(1567, 695), (1000, 640)]
THEMES = ["hiver", "halloween", "nebuleuse", "aurore"]

MOCK = r"""
(() => {
  const DATA = __DATA__;
  const S = DATA.state;
  const plain = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
  function merge(t, p) {
    for (const [k, v] of Object.entries(p)) {
      if (v === null && plain(t)) delete t[k];
      else if (plain(v) && plain(t[k])) merge(t[k], v);
      else t[k] = v;
    }
  }
  const listeners = [];
  const ok = (value = null) => Promise.resolve({ ok: true, value, state: structuredClone(S) });
  const values = {
    optList: DATA.optList, boostScan: DATA.boostScan, gamesRunning: DATA.gamesRunning, optOverview: DATA.optOverview,
    shaderSize: 4.6 * 2 ** 30, fileIcon: null, shaderClean: { freed: 0, locked: 0 },
  };
  window.__setState = (patch) => { merge(S, patch); listeners.forEach((cb) => cb(structuredClone(S))); };
  window.prisme = new Proxy({}, {
    get(_, name) {
      if (name === 'onState') return (cb) => listeners.push(cb);
      if (name === 'onStats' || name === 'onMaximized') return () => {};
      if (name === 'onPad') return (cb) => { window.__pad = cb; };
      if (name === 'onPadPress') return (cb) => { window.__press = cb; };
      if (name === 'captureHotkey' || name === 'minimize' || name === 'maximize' || name === 'close') return () => {};
      if (name === 'set') return (patch) => { merge(S.settings, patch); return ok(); };
      return () => ok(values[name] ?? null);
    },
  });
})();
"""

# Textes visibles qui se chevauchent (hors parent/enfant), et textes coupés sans points de suspension.
CHECK = r"""
(() => {
  const page = document.querySelector('.page.active');
  const leaves = [...page.querySelectorAll('*')].filter((el) => {
    if (!el.offsetParent && getComputedStyle(el).position !== 'fixed') return false;
    return [...el.childNodes].some((n) => n.nodeType === 3 && n.textContent.trim());
  });
  // rectangle réellement visible : coupé par les parents qui masquent leur débordement (listes défilantes)
  const visible = (el, rect) => {
    let r = { left: rect.left, right: rect.right, top: rect.top, bottom: rect.bottom };
    for (let p = el; p && p !== document.body; p = p.parentElement) {
      if (getComputedStyle(p).overflow === 'visible') continue;
      const c = p.getBoundingClientRect();
      r = { left: Math.max(r.left, c.left), right: Math.min(r.right, c.right), top: Math.max(r.top, c.top), bottom: Math.min(r.bottom, c.bottom) };
    }
    return { ...r, width: r.right - r.left, height: r.bottom - r.top };
  };
  const rects = leaves.map((el) => {
    const r = document.createRange();
    r.selectNodeContents(el);
    return { el, r: visible(el, r.getBoundingClientRect()) };
  }).filter((x) => x.r.width > 0 && x.r.height > 0);
  const name = (el) => `${el.tagName.toLowerCase()}.${[...el.classList].join('.')} « ${el.textContent.trim().slice(0, 30)} »`;
  const overlaps = [];
  for (let i = 0; i < rects.length; i++) {
    for (let j = i + 1; j < rects.length; j++) {
      const a = rects[i], b = rects[j];
      if (a.el.contains(b.el) || b.el.contains(a.el)) continue;
      const w = Math.min(a.r.right, b.r.right) - Math.max(a.r.left, b.r.left);
      const h = Math.min(a.r.bottom, b.r.bottom) - Math.max(a.r.top, b.r.top);
      if (w > 2 && h > 2) overlaps.push(`${name(a.el)}  ×  ${name(b.el)}`);
    }
  }
  const clipped = leaves.filter((el) => {
    const cs = getComputedStyle(el);
    return el.scrollWidth > el.clientWidth + 1 && cs.textOverflow !== 'ellipsis' && cs.overflow !== 'visible' && el.clientWidth > 0;
  }).map(name);
  const wide = page.scrollWidth > page.clientWidth + 1;
  return { overlaps: overlaps.slice(0, 12), clipped: clipped.slice(0, 12), horizontalScroll: wide };
})()
"""


# Manette simulée : deux flips (un raté en haut à gauche, un réussi en haut à droite), Croix tenue,
# stick gauche en haut à gauche, puis on choisit la palette 1 en cliquant dessus.
PAD_DEMO = r"""
(() => {
  const B = PadButtons.BIT;
  const counters = new Array(PadButtons.IDS.length).fill(0);
  const t = performance.now();
  window.__press({ mask: B.cross, lx: 128, ly: 128, rx: 128, ry: 128, at: t });
  window.__press({ mask: B.cross, lx: 214, ly: 40, rx: 128, ry: 128, at: t + 300 });
  window.__press({ mask: B.cross, lx: 128, ly: 128, rx: 128, ry: 128, at: t + 2000 });
  window.__press({ mask: B.cross, lx: 95, ly: 4, rx: 128, ry: 128, at: t + 2300 });
  window.__pad({ mask: B.cross | B.r1, lx: 60, ly: 30, rx: 150, ry: 128, l2: 0, r2: 180, battery: null, charging: null, counters });
  document.querySelector('.pad3d-canvas')?.pad3d.onPick(__PICK__);
})()
"""

OVERLAY_MOCK = r"""
(() => {
  const DATA = __DATA__;
  let cb = null;
  window.__send = (payload) => cb && cb(payload);
  window.overlay = { onData: (f) => { cb = f; }, ready: () => {}, reportSize: (w, h) => { window.__size = [w, h]; }, setScale: () => {} };
})();
"""

STATS = {"cpu": 34, "gpu": 71, "ramUsed": 9.8 * 2**30, "ramTotal": 32 * 2**30, "ping": 7, "download": 2.4e6,
         "history": {"cpu": [20 + (i * 7) % 30 for i in range(60)], "gpu": [50 + (i * 11) % 40 for i in range(60)]}}


def overlays(browser, settings, problems) -> None:
    """Les fenêtres posées sur le jeu, rendues ici sans fenêtre : sans données, puis avec."""
    theme = settings["theme"]
    hud = settings["hud"]
    cases = [
        ("crosshair", [{"kind": "crosshair", "crosshair": settings["crosshair"], "theme": theme}]),
        ("perf", [{"kind": "perf", "cfg": hud["perf"], "theme": theme, "stats": None, "editing": False},
                  {"kind": "perf", "cfg": hud["perf"], "theme": theme, "stats": STATS, "editing": True}]),
        ("music", [{"kind": "music", "cfg": hud["music"], "theme": theme, "media": None, "editing": False}]),
        ("keys", [{"kind": "keys", "cfg": hud["keys"], "theme": theme, "labels": {k: k for k in hud["keys"]["keys"]}, "editing": False},
                  {"input": {"mode": "clavier", "down": ["KeyW", "Space"]}}]),
    ]
    for kind, payloads in cases:
        page = browser.new_page(viewport={"width": 420, "height": 260})
        errors = []
        page.on("pageerror", lambda e: errors.append(str(e)))
        page.add_init_script(OVERLAY_MOCK.replace("__DATA__", "null"))
        page.goto((ROOT / "src" / "overlay" / "overlay.html").as_uri() + f"?kind={kind}")
        for payload in payloads:
            page.evaluate("p => window.__send(p)", payload)
            page.wait_for_timeout(150)
        page.screenshot(path=str(OUT / f"overlay-{kind}.png"), omit_background=True)
        for e in errors:
            problems.append(f"overlay {kind} erreur JS : {e}")
        page.close()


def main() -> None:
    data = subprocess.run(["node", str(ROOT / "scripts" / "mock-state.js")], capture_output=True, check=True, cwd=ROOT).stdout.decode("utf-8")
    json.loads(data)
    OUT.mkdir(parents=True, exist_ok=True)
    problems = []
    with sync_playwright() as p:
        browser = p.chromium.launch(headless=True, args=["--enable-unsafe-swiftshader"])
        for width, height in SIZES:
            page = browser.new_page(viewport={"width": width, "height": height})
            errors = []
            page.on("pageerror", lambda e: errors.append(str(e)))
            page.on("console", lambda m: errors.append(m.text) if m.type == "error" else None)
            page.add_init_script(MOCK.replace("__DATA__", data))
            page.goto((ROOT / "src" / "app.html").as_uri())
            page.wait_for_selector(".nav-item")
            ids = page.eval_on_selector_all(".nav-item", "els => els.map(e => e.dataset.page)")
            for pid in ids:
                page.click(f'.nav-item[data-page="{pid}"]')
                page.wait_for_timeout(450)
                if pid == "manette":
                    page.evaluate(PAD_DEMO.replace("__PICK__", "'r1'"))
                    page.wait_for_timeout(900)
                    if width == SIZES[0][0]:
                        page.evaluate(PAD_DEMO.replace("__PICK__", "'p1'"))
                        page.wait_for_timeout(1500)
                        page.screenshot(path=str(OUT / f"{width}x{height}-manette-dessous.png"))
                        page.evaluate(PAD_DEMO.replace("__PICK__", "'r1'"))
                        page.click('.pad-overlay .seg button[data-value="front"]')
                        page.wait_for_timeout(1500)
                page.screenshot(path=str(OUT / f"{width}x{height}-{pid}.png"))
                full = page.evaluate("document.querySelector('.page.active').scrollHeight")
                if full > height:
                    page.set_viewport_size({"width": width, "height": full + 40})
                    page.wait_for_timeout(250)
                    page.screenshot(path=str(OUT / f"{width}x{height}-{pid}-entier.png"))
                result = page.evaluate(CHECK)
                page.set_viewport_size({"width": width, "height": height})
                for kind in ("overlaps", "clipped"):
                    for item in result[kind]:
                        problems.append(f"{width}x{height} {pid} {kind} : {item}")
                if result["horizontalScroll"]:
                    problems.append(f"{width}x{height} {pid} : défilement horizontal")
            if width == SIZES[0][0]:
                for theme in THEMES:
                    page.click('.nav-item[data-page="couleurs"]')
                    page.evaluate(f"window.__setState({{ settings: {{ theme: {{ id: '{theme}' }} }} }})")
                    page.wait_for_timeout(700)
                    page.screenshot(path=str(OUT / f"theme-{theme}.png"))
            for e in errors:
                problems.append(f"{width}x{height} erreur JS : {e}")
            page.close()
        overlays(browser, json.loads(data)["state"]["settings"], problems)
        browser.close()
    report = "\n".join(problems) if problems else "Aucun chevauchement, aucune erreur."
    (OUT / "rapport.txt").write_text(report, encoding="utf-8")
    sys.stdout.reconfigure(encoding="utf-8")
    print(f"Captures dans {OUT}")
    print(report)


if __name__ == "__main__":
    main()
