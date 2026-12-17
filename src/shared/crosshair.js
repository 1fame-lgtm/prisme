'use strict';

// Dessin du viseur (fenêtre de superposition et aperçu de l'appli) et code de partage.
// Toutes les tailles sont en pixels physiques de l'écran : le viseur reste net, même avec une mise à l'échelle Windows.

(function (root) {
  const P = typeof module !== 'undefined' && module.exports ? require('./presets.js') : root.Presets;
  const { CROSSHAIR_STYLES, CROSSHAIR_DEFAULT } = P;

  const LIMITS = {
    opacity: [0.1, 1],
    size: [0, 40],
    gap: [0, 30],
    thickness: [0.5, 10],
    dot: [0, 10],
    ring: [2, 40],
    rotation: [0, 359],
    outline: [0, 4],
    outlineOpacity: [0, 1],
    offsetX: [-600, 600],
    offsetY: [-600, 600],
  };
  const HEX = /^#[0-9a-f]{6}$/i;
  const CODE_PREFIX = 'PR1';
  const CODE_FIELDS = ['style', 'color', 'opacity', 'size', 'gap', 'thickness', 'dot', 'ring', 'rotation', 'outline', 'outlineColor', 'outlineOpacity', 'offsetX', 'offsetY'];
  const BRACKET_FOOT = 0.4;
  const SEGMENTS = 4;
  const SEGMENT_GAP = 0.32; // radians laissés vides entre deux arcs de l'anneau

  function isValid(c) {
    if (!c || typeof c !== 'object') return false;
    if (!CROSSHAIR_STYLES.some((s) => s.id === c.style)) return false;
    if (!HEX.test(c.color) || !HEX.test(c.outlineColor)) return false;
    return Object.entries(LIMITS).every(([key, [min, max]]) => typeof c[key] === 'number' && Number.isFinite(c[key]) && c[key] >= min && c[key] <= max);
  }

  // ---------- formes ----------

  function arms(c, skipTop) {
    const { size, gap, thickness: t } = c;
    const list = [
      { kind: 'rect', x: gap, y: -t / 2, w: size, h: t },
      { kind: 'rect', x: -gap - size, y: -t / 2, w: size, h: t },
      { kind: 'rect', x: -t / 2, y: gap, w: t, h: size },
    ];
    if (!skipTop) list.push({ kind: 'rect', x: -t / 2, y: -gap - size, w: t, h: size });
    return list;
  }

  const dot = (c) => (c.dot > 0 ? [{ kind: 'rect', x: -c.dot / 2, y: -c.dot / 2, w: c.dot, h: c.dot }] : []);
  const ring = (c) => [{ kind: 'ring', r: c.ring, t: c.thickness }];

  function shapes(c) {
    const r = c.ring;
    const t = c.thickness;
    switch (c.style) {
      case 'croix': return arms(c, false);
      case 'point': return [{ kind: 'rect', x: -Math.max(c.dot, t) / 2, y: -Math.max(c.dot, t) / 2, w: Math.max(c.dot, t), h: Math.max(c.dot, t) }];
      case 'croix-point': return [...arms(c, false), ...dot(c)];
      case 'cercle': return ring(c);
      case 'cercle-point': return [...ring(c), ...dot(c)];
      case 'cercle-croix': return [...ring(c), ...arms(c, false)];
      case 't': return [...arms(c, true), ...dot(c)];
      case 'x': return arms(c, false).map((s) => ({ ...s, turn: 45 }));
      case 'x-point': return [...arms(c, false).map((s) => ({ ...s, turn: 45 })), ...dot(c)];
      case 'losange': return [{ kind: 'path', closed: true, t, pts: [[0, -r], [r, 0], [0, r], [-r, 0]] }, ...dot(c)];
      case 'carre': return [{ kind: 'path', closed: true, t, pts: [[-r, -r], [r, -r], [r, r], [-r, r]] }, ...dot(c)];
      case 'chevron': return [{ kind: 'path', closed: false, t, pts: [[-r, c.gap + r * 0.62], [0, c.gap], [r, c.gap + r * 0.62]] }, ...dot(c)];
      case 'triangle': return [{ kind: 'path', closed: true, t, pts: [[0, -r], [r * 0.866, r * 0.5], [-r * 0.866, r * 0.5]] }, ...dot(c)];
      case 'crochets': {
        const f = r * BRACKET_FOOT;
        return [
          { kind: 'path', closed: false, t, pts: [[-r + f, -r], [-r, -r], [-r, r], [-r + f, r]] },
          { kind: 'path', closed: false, t, pts: [[r - f, -r], [r, -r], [r, r], [r - f, r]] },
          ...dot(c),
        ];
      }
      case 'anneau': return [{ kind: 'arcs', r, t }, ...dot(c)];
      default: throw new Error(`Viseur inconnu : ${c.style}`);
    }
  }

  // Taille du carré qu'il faut pour dessiner le viseur sans le couper.
  function extent(c) {
    const reach = Math.max(c.gap + c.size, c.ring + c.gap * 0.62 + c.ring * 0.62, c.dot, c.ring);
    return Math.ceil((reach + c.thickness + c.outline * 2) * 2 + 4);
  }

  function hexToRgba(hex, alpha) {
    const n = parseInt(hex.slice(1), 16);
    return `rgba(${(n >> 16) & 255}, ${(n >> 8) & 255}, ${n & 255}, ${alpha})`;
  }

  function tracePath(ctx, s, grow) {
    ctx.beginPath();
    s.pts.forEach(([x, y], i) => (i === 0 ? ctx.moveTo(x, y) : ctx.lineTo(x, y)));
    if (s.closed) ctx.closePath();
    ctx.lineWidth = s.t + grow * 2;
    ctx.lineJoin = 'miter';
    ctx.lineCap = 'square';
    ctx.stroke();
  }

  function paintShape(ctx, s, grow) {
    ctx.save();
    if (s.turn) ctx.rotate((s.turn * Math.PI) / 180);
    if (s.kind === 'rect') ctx.fillRect(s.x - grow, s.y - grow, s.w + grow * 2, s.h + grow * 2);
    else if (s.kind === 'ring') {
      ctx.beginPath();
      ctx.arc(0, 0, s.r, 0, Math.PI * 2);
      ctx.lineWidth = s.t + grow * 2;
      ctx.stroke();
    } else if (s.kind === 'arcs') {
      ctx.lineWidth = s.t + grow * 2;
      ctx.lineCap = 'butt';
      const span = (Math.PI * 2) / SEGMENTS;
      for (let i = 0; i < SEGMENTS; i++) {
        ctx.beginPath();
        ctx.arc(0, 0, s.r, i * span + SEGMENT_GAP / 2 - Math.PI / 4, (i + 1) * span - SEGMENT_GAP / 2 - Math.PI / 4);
        ctx.stroke();
      }
    } else tracePath(ctx, s, grow);
    ctx.restore();
  }

  /**
   * Dessine le viseur centré en (cx, cy) ; zoom agrandit tout (aperçu), 1 = taille réelle.
   */
  function draw(ctx, c, cx, cy, zoom) {
    const list = shapes(c);
    // Centre sur un pixel (épaisseur impaire) ou entre deux pixels (paire) : les traits tombent pile sur la grille.
    const align = c.rotation === 0 && Math.round(c.thickness) % 2 === 1 ? 0.5 : 0;
    ctx.save();
    ctx.translate(Math.floor(cx) + align * zoom, Math.floor(cy) + align * zoom);
    ctx.scale(zoom, zoom);
    ctx.rotate((c.rotation * Math.PI) / 180);
    if (c.outline > 0 && c.outlineOpacity > 0) {
      ctx.fillStyle = ctx.strokeStyle = hexToRgba(c.outlineColor, c.outlineOpacity * c.opacity);
      for (const s of list) paintShape(ctx, s, c.outline);
    }
    ctx.fillStyle = ctx.strokeStyle = hexToRgba(c.color, c.opacity);
    for (const s of list) paintShape(ctx, s, 0);
    ctx.restore();
  }

  // ---------- code de partage ----------

  function encode(c) {
    const values = CODE_FIELDS.map((key) => {
      const v = c[key];
      if (key === 'style') return CROSSHAIR_STYLES.findIndex((s) => s.id === v).toString(36);
      if (key === 'color' || key === 'outlineColor') return v.slice(1).toLowerCase();
      return String(Math.round(v * 100) / 100);
    });
    return `${CODE_PREFIX}-${values.join('_')}`;
  }

  function decode(code) {
    const text = String(code).trim();
    if (!text.toUpperCase().startsWith(`${CODE_PREFIX}-`)) throw new Error('Ce n\'est pas un code de viseur Prisme (il commence par PR1-).');
    const parts = text.slice(CODE_PREFIX.length + 1).split('_');
    if (parts.length !== CODE_FIELDS.length) throw new Error('Code de viseur incomplet.');
    const c = { ...CROSSHAIR_DEFAULT };
    CODE_FIELDS.forEach((key, i) => {
      const raw = parts[i];
      if (key === 'style') c.style = CROSSHAIR_STYLES[parseInt(raw, 36)]?.id;
      else if (key === 'color' || key === 'outlineColor') c[key] = `#${raw.toLowerCase()}`;
      else c[key] = Number(raw);
    });
    if (!isValid(c)) throw new Error('Code de viseur invalide.');
    return c;
  }

  const api = { LIMITS, isValid, draw, extent, encode, decode };
  if (typeof module !== 'undefined' && module.exports) module.exports = api;
  else root.Crosshair = api;
})(typeof self !== 'undefined' ? self : this);
