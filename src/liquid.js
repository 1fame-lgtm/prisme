'use strict';

// Thème Liquid Glass. Chaque grande surface en verre tord ce qu'il y a derrière elle sur ses bords,
// comme une lentille épaisse, avec une légère séparation des couleurs (rouge, vert, bleu décalés).
// Un filtre SVG par taille de surface, calculé ici et partagé entre les surfaces de même taille.
// Le reflet suit la souris, et une goutte de verre glisse d'un onglet à l'autre dans le menu.
// Avec les autres thèmes, rien ne tourne : pas d'observateur, pas de filtre, pas d'écouteur.

(function () {
  const THEME = 'liquide';
  const LENS = '.sidebar, .status-card, .page.active .card, .page.active .banner, .toast';
  const LIGHT_SURFACE = '.card, .sidebar, .banner, .toast';
  const LIGHT_CONTROL = '.btn, .chip, .seg button, .status-card, .theme-tile';
  const MAX_FILTERS = 40;
  const MAP_SCALE = 0.5; // carte calculée à mi-résolution puis étirée (elle est lisse)
  const REFIT_MS = 140;
  const SVG_NS = 'http://www.w3.org/2000/svg';

  let active = false;
  let svg = null;
  let seq = 0;
  const filters = new Map(); // "LxHrR" -> { id, node }
  const lensed = new Map(); // élément -> clé du filtre posé
  let resizes = null;
  let mutations = null;
  let scanQueued = false;
  const refits = new Set();
  let refitTimer = 0;
  let indicator = null;
  let indicatorAt = null;
  let lit = [];
  let pointer = null;
  let pointerQueued = false;

  // ---------- carte de réfraction ----------

  // Rectangle arrondi : rouge = décalage en x, vert = en y (128 = aucun). Près du bord, on va chercher
  // l'image plus vers l'intérieur, de plus en plus fort : le bord grossit et se courbe, comme du verre épais.
  function lensMap(w, hgt, radius, bezel) {
    const cw = Math.max(2, Math.round(w * MAP_SCALE));
    const ch = Math.max(2, Math.round(hgt * MAP_SCALE));
    const canvas = document.createElement('canvas');
    canvas.width = cw;
    canvas.height = ch;
    const ctx = canvas.getContext('2d');
    const img = ctx.createImageData(cw, ch);
    const data = img.data;
    const hw = w / 2;
    const hh = hgt / 2;
    const r = Math.min(radius, hw, hh);
    for (let j = 0; j < ch; j++) {
      const py = (j + 0.5) / MAP_SCALE - hh;
      for (let i = 0; i < cw; i++) {
        const px = (i + 0.5) / MAP_SCALE - hw;
        const qx = Math.abs(px) - (hw - r);
        const qy = Math.abs(py) - (hh - r);
        let dist;
        let nx = 0;
        let ny = 0;
        if (qx > 0 && qy > 0) {
          const len = Math.hypot(qx, qy) || 1;
          dist = r - len;
          nx = qx / len;
          ny = qy / len;
        } else if (qx > qy) {
          dist = r - qx;
          nx = 1;
        } else {
          dist = r - qy;
          ny = 1;
        }
        if (px < 0) nx = -nx;
        if (py < 0) ny = -ny;
        const t = Math.min(1, Math.max(0, 1 - dist / bezel));
        const m = 1 - Math.sqrt(1 - t * t); // pente d'un bord bombé : nulle au centre, forte au bord
        const o = (j * cw + i) * 4;
        data[o] = 128 - nx * m * 127;
        data[o + 1] = 128 - ny * m * 127;
        data[o + 2] = 128;
        data[o + 3] = 255;
      }
    }
    ctx.putImageData(img, 0, 0);
    return canvas.toDataURL();
  }

  // Trois décalages un peu différents pour le rouge, le vert et le bleu : le bord se teinte d'arc-en-ciel.
  function channel(scale, matrix, name) {
    return `<feDisplacementMap in="SourceGraphic" in2="map" scale="${scale}" xChannelSelector="R" yChannelSelector="G" result="${name}0"/>`
      + `<feColorMatrix in="${name}0" type="matrix" values="${matrix}" result="${name}"/>`;
  }

  function filterFor(w, hgt, radius) {
    const key = `${w}x${hgt}r${radius}`;
    const known = filters.get(key);
    if (known) return known;
    if (filters.size >= MAX_FILTERS) prune();
    const bezel = Math.max(10, Math.min(34, Math.min(w, hgt) * 0.22));
    const scale = Math.round(bezel * 2);
    const id = `liquid-${++seq}`;
    const node = document.createElementNS(SVG_NS, 'filter');
    for (const [k, v] of Object.entries({ id, x: 0, y: 0, width: w, height: hgt, filterUnits: 'userSpaceOnUse', primitiveUnits: 'userSpaceOnUse', 'color-interpolation-filters': 'sRGB' })) {
      node.setAttribute(k, String(v));
    }
    node.innerHTML = `<feImage href="${lensMap(w, hgt, radius, bezel)}" x="0" y="0" width="${w}" height="${hgt}" preserveAspectRatio="none" result="map"/>`
      + channel(scale, '1 0 0 0 0  0 0 0 0 0  0 0 0 0 0  0 0 0 1 0', 'r')
      + channel(Math.round(scale * 0.9), '0 0 0 0 0  0 1 0 0 0  0 0 0 0 0  0 0 0 1 0', 'g')
      + channel(Math.round(scale * 0.8), '0 0 0 0 0  0 0 0 0 0  0 0 1 0 0  0 0 0 1 0', 'b')
      + '<feBlend in="r" in2="g" mode="screen" result="rg"/><feBlend in="rg" in2="b" mode="screen"/>';
    svg.append(node);
    const filter = { id, node };
    filters.set(key, filter);
    return filter;
  }

  // Retire les filtres qui ne servent plus à aucune surface.
  function prune() {
    const used = new Set(lensed.values());
    for (const [key, f] of filters) {
      if (used.has(key)) continue;
      f.node.remove();
      filters.delete(key);
    }
  }

  // ---------- surfaces ----------

  function fit(el) {
    const w = Math.round(el.offsetWidth);
    const hgt = Math.round(el.offsetHeight);
    if (w < 12 || hgt < 12) return;
    const radius = Math.round(parseFloat(getComputedStyle(el).borderTopLeftRadius) || 0);
    const key = `${w}x${hgt}r${radius}`;
    if (lensed.get(el) === key) return;
    const filter = filterFor(w, hgt, radius);
    lensed.set(el, key);
    el.style.backdropFilter = `url(#${filter.id}) var(--lg-tail)`;
  }

  function release(el) {
    lensed.delete(el);
    resizes?.unobserve(el);
    el.style.removeProperty('backdrop-filter');
  }

  function scan() {
    scanQueued = false;
    if (!active) return;
    const wanted = new Set(document.querySelectorAll(LENS));
    for (const el of [...lensed.keys()]) if (!wanted.has(el) || !el.isConnected) release(el);
    for (const el of wanted) {
      if (!lensed.has(el)) {
        lensed.set(el, null);
        resizes.observe(el);
      }
      fit(el);
    }
    placeIndicator(false);
  }

  function queueScan() {
    if (scanQueued || !active) return;
    scanQueued = true;
    requestAnimationFrame(scan);
  }

  // Pendant un redimensionnement, la surface garde un verre simple, puis reprend sa lentille.
  function onResize(entries) {
    for (const entry of entries) {
      const el = entry.target;
      if (!lensed.has(el)) continue;
      const key = `${Math.round(el.offsetWidth)}x${Math.round(el.offsetHeight)}`;
      if (lensed.get(el)?.startsWith(`${key}r`)) continue;
      lensed.set(el, null);
      el.style.removeProperty('backdrop-filter');
      refits.add(el);
    }
    if (!refits.size) return;
    clearTimeout(refitTimer);
    refitTimer = setTimeout(() => {
      for (const el of refits) if (lensed.has(el)) fit(el);
      refits.clear();
      prune();
      placeIndicator(false);
    }, REFIT_MS);
  }

  // ---------- goutte du menu ----------

  function placeIndicator(animate) {
    if (!active) return;
    const side = document.querySelector('.sidebar');
    const item = document.querySelector('.nav-item.active');
    if (!side || !item) return;
    if (!indicator || !indicator.isConnected) {
      indicator = document.createElement('div');
      indicator.className = 'nav-glass';
      side.append(indicator);
      indicatorAt = null;
    }
    const s = side.getBoundingClientRect();
    const r = item.getBoundingClientRect();
    const to = { x: r.left - s.left, y: r.top - s.top, w: r.width, h: r.height };
    indicator.style.width = `${to.w}px`;
    indicator.style.height = `${to.h}px`;
    indicator.style.transform = `translate(${to.x}px, ${to.y}px)`;
    const from = indicatorAt;
    indicatorAt = to;
    const still = document.documentElement.classList.contains('no-motion');
    if (!animate || !from || still || (from.x === to.x && from.y === to.y)) return;
    // La goutte s'étire en glissant puis rebondit en place.
    const mid = { x: (from.x + to.x) / 2, y: (from.y + to.y) / 2 };
    indicator.animate([
      { transform: `translate(${from.x}px, ${from.y}px)` },
      { transform: `translate(${mid.x}px, ${mid.y}px) scale(0.94, ${Math.min(1.5, 1 + Math.abs(to.y - from.y) / 260)})`, offset: 0.45 },
      { transform: `translate(${to.x}px, ${to.y}px) scale(1.04, 0.92)`, offset: 0.78 },
      { transform: `translate(${to.x}px, ${to.y}px)` },
    ], { duration: 560, easing: 'cubic-bezier(0.3, 0.9, 0.35, 1)' });
  }

  // ---------- reflet qui suit la souris ----------

  function onPointer(event) {
    pointer = event;
    if (pointerQueued) return;
    pointerQueued = true;
    requestAnimationFrame(applyPointer);
  }

  function applyPointer() {
    pointerQueued = false;
    const target = pointer?.target instanceof Element ? pointer.target : null;
    const next = target ? [target.closest(LIGHT_CONTROL), target.closest(LIGHT_SURFACE)].filter(Boolean) : [];
    for (const el of lit) if (!next.includes(el)) el.style.removeProperty('--lx'), el.style.removeProperty('--ly');
    lit = next;
    for (const el of next) {
      const r = el.getBoundingClientRect();
      el.style.setProperty('--lx', `${Math.round(pointer.clientX - r.left)}px`);
      el.style.setProperty('--ly', `${Math.round(pointer.clientY - r.top)}px`);
    }
  }

  function onLeave() {
    pointer = null;
    applyPointer();
  }

  // ---------- marche / arrêt ----------

  function start() {
    active = true;
    svg = document.createElementNS(SVG_NS, 'svg');
    svg.setAttribute('aria-hidden', 'true');
    svg.setAttribute('width', '0');
    svg.setAttribute('height', '0');
    svg.style.position = 'absolute';
    svg.style.pointerEvents = 'none';
    document.body.append(svg);
    resizes = new ResizeObserver(onResize);
    mutations = new MutationObserver(queueScan);
    mutations.observe(document.body, { childList: true, subtree: true });
    document.addEventListener('pointermove', onPointer, { passive: true });
    document.addEventListener('pointerleave', onLeave);
    queueScan();
  }

  function stop() {
    active = false;
    for (const el of [...lensed.keys()]) release(el);
    resizes?.disconnect();
    mutations?.disconnect();
    resizes = null;
    mutations = null;
    clearTimeout(refitTimer);
    refits.clear();
    document.removeEventListener('pointermove', onPointer);
    document.removeEventListener('pointerleave', onLeave);
    onLeave();
    filters.clear();
    svg?.remove();
    svg = null;
    indicator?.remove();
    indicator = null;
    indicatorAt = null;
  }

  window.Liquid = {
    /** Appelé à chaque thème appliqué : démarre ou arrête tout. */
    setTheme(id) {
      if (id === THEME && !active) start();
      else if (id !== THEME && active) stop();
    },
    /** Appelé au changement de page : la goutte glisse vers l'onglet choisi. */
    pageChanged() {
      if (!active) return;
      placeIndicator(true);
      queueScan();
    },
    get active() {
      return active;
    },
  };
})();
