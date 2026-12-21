'use strict';

// Fonds animés des thèmes (canvas 2D). Chaque scène est une fonction pure du temps : la même image sort
// pour un instant donné, ce qui sert aussi aux miniatures de la page Thème.
// 30 images/s au plus, en pause quand la fenêtre est cachée ou n'est pas au premier plan (en jeu).

(function () {
  const FPS = 30;
  const STILL_T = 7.5; // instant montré quand les animations sont coupées et pour les miniatures

  // ---------- outils ----------

  function rng(seed) {
    let s = seed >>> 0;
    return () => {
      s = (s + 0x6d2b79f5) >>> 0;
      let t = s;
      t = Math.imul(t ^ (t >>> 15), t | 1);
      t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
      return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
    };
  }

  const rgba = (hex, a) => {
    const n = parseInt(hex.slice(1), 16);
    return `rgba(${n >> 16}, ${(n >> 8) & 255}, ${n & 255}, ${a})`;
  };

  function layer(w, hgt, paint) {
    const c = document.createElement('canvas');
    c.width = Math.max(1, Math.round(w));
    c.height = Math.max(1, Math.round(hgt));
    paint(c.getContext('2d'), c.width, c.height);
    return c;
  }

  function linear(ctx, x0, y0, x1, y1, stops) {
    const g = ctx.createLinearGradient(x0, y0, x1, y1);
    for (const [at, color] of stops) g.addColorStop(at, color);
    return g;
  }

  function glow(ctx, x, y, r, color, alpha) {
    const g = ctx.createRadialGradient(x, y, 0, x, y, r);
    g.addColorStop(0, rgba(color, alpha));
    g.addColorStop(1, rgba(color, 0));
    ctx.fillStyle = g;
    ctx.fillRect(x - r, y - r, r * 2, r * 2);
  }

  function makeStars(rand, count, w, maxY) {
    return Array.from({ length: count }, () => ({
      x: rand() * w,
      y: rand() ** 1.4 * maxY,
      r: rand() < 0.12 ? 2 : 1,
      a: 0.25 + rand() * 0.65,
      sp: 0.6 + rand() * 2.2,
      ph: rand() * Math.PI * 2,
    }));
  }

  function drawStars(ctx, stars, t, color = '#ffffff') {
    ctx.fillStyle = color;
    for (const s of stars) {
      ctx.globalAlpha = s.a * (0.6 + 0.4 * Math.sin(t * s.sp + s.ph));
      ctx.fillRect(s.x, s.y, s.r, s.r);
    }
    ctx.globalAlpha = 1;
  }

  /** Ligne de crête par déplacement du point milieu. */
  function ridge(rand, w, baseY, amp, rough = 0.55, levels = 7) {
    let pts = [[0, baseY - rand() * amp], [w, baseY - rand() * amp]];
    let spread = amp;
    for (let l = 0; l < levels; l++) {
      const next = [];
      for (let i = 0; i < pts.length - 1; i++) {
        const [x0, y0] = pts[i];
        const [x1, y1] = pts[i + 1];
        next.push(pts[i], [(x0 + x1) / 2, (y0 + y1) / 2 + (rand() - 0.5) * spread]);
      }
      next.push(pts[pts.length - 1]);
      pts = next;
      spread *= rough;
    }
    return pts;
  }

  function fillRidge(ctx, pts, bottom, style) {
    ctx.beginPath();
    ctx.moveTo(pts[0][0], bottom);
    for (const [x, y] of pts) ctx.lineTo(x, y);
    ctx.lineTo(pts[pts.length - 1][0], bottom);
    ctx.closePath();
    ctx.fillStyle = style;
    ctx.fill();
  }

  // ---------- scènes simples ----------

  const soie = {
    scale: 0.5,
    setup: () => ({}),
    frame(ctx, w, hgt, t) {
      ctx.globalCompositeOperation = 'source-over';
      ctx.fillStyle = linear(ctx, 0, 0, w, hgt, [[0, '#1b0f27'], [1, '#0b0814']]);
      ctx.fillRect(0, 0, w, hgt);
      ctx.globalCompositeOperation = 'lighter';
      const colors = [['#e7a6ff', '#7b5cff'], ['#ff9ec7', '#c06bff'], ['#9b7bff', '#ff7ad9'], ['#ff7ad9', '#6a8cff'], ['#c9a2ff', '#ff9ec7']];
      colors.forEach(([a, b], i) => {
        const base = hgt * (0.18 + i * 0.16);
        const amp = hgt * 0.11;
        const ph = t * 0.12 + i * 1.3;
        const top = [];
        const bottom = [];
        for (let k = 0; k <= 48; k++) {
          const u = k / 48;
          const x = -0.1 * w + u * 1.2 * w;
          const y = base + amp * Math.sin(u * 5 + ph) + amp * 0.45 * Math.sin(u * 11 - ph * 1.4);
          const thick = hgt * (0.035 + 0.03 * Math.sin(u * 4 + ph * 0.8 + i));
          top.push([x, y]);
          bottom.push([x, y + thick]);
        }
        ctx.beginPath();
        top.forEach(([x, y], k) => (k ? ctx.lineTo(x, y) : ctx.moveTo(x, y)));
        for (let k = bottom.length - 1; k >= 0; k--) ctx.lineTo(bottom[k][0], bottom[k][1]);
        ctx.closePath();
        ctx.fillStyle = linear(ctx, 0, 0, w, 0, [[0, rgba(a, 0.05)], [0.5, rgba(b, 0.22)], [1, rgba(a, 0.05)]]);
        ctx.fill();
      });
      ctx.globalCompositeOperation = 'source-over';
    },
  };

  const eclipse = {
    scale: 0.75,
    setup: (w, hgt) => ({ stars: makeStars(rng(11), Math.round((w * hgt) / 5200), w, hgt) }),
    frame(ctx, w, hgt, t, s) {
      ctx.fillStyle = linear(ctx, 0, 0, 0, hgt, [[0, '#07050a'], [1, '#170b06']]);
      ctx.fillRect(0, 0, w, hgt);
      drawStars(ctx, s.stars, t);
      const cx = w * 0.7;
      const cy = hgt * 0.38;
      const r = Math.min(w, hgt) * 0.16;
      ctx.globalCompositeOperation = 'lighter';
      const corona = ctx.createRadialGradient(cx, cy, r * 0.95, cx, cy, r * 3);
      corona.addColorStop(0, rgba('#ffd28a', 0.55));
      corona.addColorStop(0.25, rgba('#ff9a3c', 0.22));
      corona.addColorStop(1, rgba('#ff7a45', 0));
      ctx.fillStyle = corona;
      ctx.fillRect(0, 0, w, hgt);
      ctx.strokeStyle = rgba('#ffc27a', 0.13);
      ctx.lineWidth = Math.max(1, r * 0.012);
      for (let i = 0; i < 64; i++) {
        const a = (i / 64) * Math.PI * 2 + t * 0.03;
        const len = r * (1.35 + 0.45 * Math.sin(i * 7.3 + t * 0.5) * Math.sin(i * 2.1));
        ctx.beginPath();
        ctx.moveTo(cx + Math.cos(a) * r * 1.02, cy + Math.sin(a) * r * 1.02);
        ctx.lineTo(cx + Math.cos(a) * len, cy + Math.sin(a) * len);
        ctx.stroke();
      }
      const ring = t * 0.05;
      glow(ctx, cx + Math.cos(ring) * r, cy + Math.sin(ring) * r, r * 0.35, '#fff1d6', 0.55);
      ctx.globalCompositeOperation = 'source-over';
      ctx.beginPath();
      ctx.arc(cx, cy, r, 0, Math.PI * 2);
      ctx.fillStyle = '#030204';
      ctx.fill();
      ctx.strokeStyle = rgba('#ffe2b0', 0.75);
      ctx.lineWidth = Math.max(1, r * 0.015);
      ctx.stroke();
      ctx.fillStyle = linear(ctx, 0, hgt * 0.7, 0, hgt, [[0, rgba('#ff7a45', 0)], [1, rgba('#ff7a45', 0.12)]]);
      ctx.fillRect(0, hgt * 0.7, w, hgt * 0.3);
    },
  };

  const nebuleuse = {
    scale: 0.75,
    setup: (w, hgt) => ({ stars: makeStars(rng(23), Math.round((w * hgt) / 3600), w, hgt) }),
    frame(ctx, w, hgt, t, s) {
      ctx.fillStyle = '#05050d';
      ctx.fillRect(0, 0, w, hgt);
      ctx.globalCompositeOperation = 'lighter';
      const blobs = [['#6b3fd1', 0.25, 0.3, 0.55], ['#2d6bff', 0.72, 0.62, 0.5], ['#c04fd8', 0.55, 0.22, 0.38], ['#2bb3c9', 0.18, 0.8, 0.42], ['#5a2fb0', 0.88, 0.2, 0.36], ['#3f7bff', 0.42, 0.55, 0.3]];
      blobs.forEach(([color, bx, by, br], i) => {
        const x = w * (bx + 0.05 * Math.sin(t * 0.05 + i * 2));
        const y = hgt * (by + 0.05 * Math.cos(t * 0.04 + i));
        const r = Math.max(w, hgt) * br;
        const g = ctx.createRadialGradient(x, y, 0, x, y, r);
        g.addColorStop(0, rgba(color, 0.32));
        g.addColorStop(0.5, rgba(color, 0.1));
        g.addColorStop(1, rgba(color, 0));
        ctx.fillStyle = g;
        ctx.fillRect(0, 0, w, hgt);
      });
      ctx.globalCompositeOperation = 'source-over';
      drawStars(ctx, s.stars, t);
      // étoile filante toutes les 9 s
      const cycle = (t % 9) / 1.1;
      if (cycle < 1) {
        const k = Math.floor(t / 9);
        const rand = rng(100 + k);
        const x0 = w * (0.3 + rand() * 0.6);
        const y0 = hgt * (0.05 + rand() * 0.3);
        const len = w * 0.18;
        const x = x0 - cycle * len * 1.6;
        const y = y0 + cycle * len * 0.6;
        ctx.strokeStyle = linear(ctx, x, y, x + len * 0.5, y - len * 0.19, [[0, 'rgba(255,255,255,0.9)'], [1, 'rgba(255,255,255,0)']]);
        ctx.lineWidth = 1.5;
        ctx.globalAlpha = Math.sin(cycle * Math.PI);
        ctx.beginPath();
        ctx.moveTo(x, y);
        ctx.lineTo(x + len * 0.5, y - len * 0.19);
        ctx.stroke();
        ctx.globalAlpha = 1;
      }
    },
  };

  const lagune = {
    scale: 0.5,
    setup: (w, hgt) => {
      const rand = rng(31);
      return { bubbles: Array.from({ length: 34 }, () => ({ x: rand(), sp: 0.02 + rand() * 0.05, r: 1 + rand() * 2.5, ph: rand() })) };
    },
    frame(ctx, w, hgt, t, s) {
      ctx.fillStyle = linear(ctx, 0, 0, 0, hgt, [[0, '#08394a'], [0.55, '#05263a'], [1, '#02121f']]);
      ctx.fillRect(0, 0, w, hgt);
      ctx.globalCompositeOperation = 'lighter';
      for (let i = 0; i < 5; i++) {
        const x = w * (0.12 + i * 0.2) + Math.sin(t * 0.2 + i) * w * 0.03;
        const spread = w * (0.06 + 0.02 * Math.sin(t * 0.3 + i * 2));
        ctx.beginPath();
        ctx.moveTo(x - spread * 0.3, 0);
        ctx.lineTo(x + spread * 0.3, 0);
        ctx.lineTo(x + spread * 1.6 + w * 0.1, hgt);
        ctx.lineTo(x - spread * 0.4 + w * 0.1, hgt);
        ctx.closePath();
        ctx.fillStyle = linear(ctx, 0, 0, 0, hgt, [[0, rgba('#7fffe0', 0.1)], [1, rgba('#7fffe0', 0)]]);
        ctx.fill();
      }
      ctx.lineWidth = 2;
      for (let i = 0; i < 16; i++) {
        ctx.strokeStyle = rgba(i % 2 ? '#3ee6c4' : '#3fa9ff', 0.07);
        ctx.beginPath();
        for (let k = 0; k <= 40; k++) {
          const u = k / 40;
          const x = u * w;
          const y = hgt * (i / 16) + Math.sin(u * 9 + t * 0.6 + i) * hgt * 0.025 + Math.sin(u * 23 - t * 0.9 + i * 3) * hgt * 0.008;
          if (k) ctx.lineTo(x, y);
          else ctx.moveTo(x, y);
        }
        ctx.stroke();
      }
      ctx.strokeStyle = rgba('#bffcf0', 0.35);
      ctx.lineWidth = 1;
      for (const b of s.bubbles) {
        const y = hgt - ((t * b.sp + b.ph) % 1) * (hgt + 20);
        const x = b.x * w + Math.sin(t + b.ph * 9) * 6;
        ctx.beginPath();
        ctx.arc(x, y, b.r, 0, Math.PI * 2);
        ctx.stroke();
      }
      ctx.globalCompositeOperation = 'source-over';
    },
  };

  const onyx = {
    scale: 0.5,
    setup: (w, hgt) => {
      const rand = rng(41);
      const veins = layer(w, hgt, (c) => {
        c.strokeStyle = 'rgba(255,255,255,0.045)';
        for (let i = 0; i < 18; i++) {
          c.lineWidth = 0.5 + rand() * 1.5;
          c.beginPath();
          let x = rand() * w;
          let y = rand() * hgt;
          c.moveTo(x, y);
          for (let k = 0; k < 6; k++) {
            const nx = x + (rand() - 0.3) * w * 0.25;
            const ny = y + (rand() - 0.5) * hgt * 0.25;
            c.quadraticCurveTo((x + nx) / 2 + (rand() - 0.5) * 40, (y + ny) / 2 + (rand() - 0.5) * 40, nx, ny);
            x = nx;
            y = ny;
          }
          c.stroke();
        }
      });
      return { veins, dust: Array.from({ length: 40 }, () => ({ x: rand(), y: rand(), sp: 0.004 + rand() * 0.01, ph: rand() * 6 })) };
    },
    frame(ctx, w, hgt, t, s) {
      ctx.fillStyle = '#050507';
      ctx.fillRect(0, 0, w, hgt);
      glow(ctx, w * 0.15, hgt * 0.05, Math.max(w, hgt) * 0.7, '#1c1e2a', 0.9);
      ctx.drawImage(s.veins, 0, 0);
      ctx.globalCompositeOperation = 'lighter';
      for (let i = 0; i < 2; i++) {
        const p = ((t * 0.025 + i * 0.5) % 1) * 1.6 - 0.3;
        const x = w * p;
        ctx.fillStyle = linear(ctx, x - w * 0.25, 0, x + w * 0.25, hgt * 0.4, [[0, rgba('#a5b0ff', 0)], [0.5, rgba(i ? '#e2e6f0' : '#a5b0ff', 0.07)], [1, rgba('#a5b0ff', 0)]]);
        ctx.fillRect(0, 0, w, hgt);
      }
      ctx.fillStyle = '#dfe4ff';
      for (const d of s.dust) {
        ctx.globalAlpha = 0.12 + 0.12 * Math.sin(t + d.ph);
        ctx.fillRect(((d.x + t * d.sp) % 1) * w, d.y * hgt + Math.sin(t * 0.3 + d.ph) * 8, 1.2, 1.2);
      }
      ctx.globalAlpha = 1;
      ctx.globalCompositeOperation = 'source-over';
    },
  };

  const brume = {
    scale: 0.5,
    setup: (w, hgt) => {
      const rand = rng(53);
      const hills = layer(w, hgt, (c) => {
        fillRidge(c, ridge(rand, w, hgt * 0.62, hgt * 0.22), hgt, '#1a2136');
        fillRidge(c, ridge(rand, w, hgt * 0.78, hgt * 0.16), hgt, '#20283f');
        fillRidge(c, ridge(rand, w, hgt * 0.92, hgt * 0.1), hgt, '#262f49');
      });
      return { hills };
    },
    frame(ctx, w, hgt, t, s) {
      ctx.fillStyle = linear(ctx, 0, 0, 0, hgt, [[0, '#0b1020'], [0.6, '#161d33'], [1, '#1d253c']]);
      ctx.fillRect(0, 0, w, hgt);
      glow(ctx, w * 0.8, hgt * 0.2, hgt * 0.5, '#c3d4ff', 0.18);
      ctx.drawImage(s.hills, 0, 0);
      ctx.globalCompositeOperation = 'lighter';
      for (let i = 0; i < 7; i++) {
        const y = hgt * (0.45 + i * 0.08);
        const x = (((t * (0.008 + i * 0.002) + i * 0.37) % 1.6) - 0.3) * w;
        ctx.save();
        ctx.translate(x, y);
        ctx.scale(1, 0.28);
        const r = w * 0.45;
        const g = ctx.createRadialGradient(0, 0, 0, 0, 0, r);
        g.addColorStop(0, rgba(i % 2 ? '#c3b4ff' : '#a6c8ff', 0.09));
        g.addColorStop(1, rgba('#a6c8ff', 0));
        ctx.fillStyle = g;
        ctx.fillRect(-r, -r, r * 2, r * 2);
        ctx.restore();
      }
      ctx.globalCompositeOperation = 'source-over';
    },
  };

  // ---------- Hiver : aurore, montagnes enneigées, chalet illuminé, sapins, neige ----------

  function firTree(c, x, groundY, height, rand) {
    const tiers = 4;
    const bulbs = [];
    c.fillStyle = '#2a1a12';
    c.fillRect(x - height * 0.035, groundY - height * 0.12, height * 0.07, height * 0.12);
    for (let i = 0; i < tiers; i++) {
      const bottomY = groundY - height * (0.1 + i * 0.2);
      const topY = bottomY - height * 0.36;
      const half = height * 0.3 * (1 - i * 0.2);
      c.beginPath();
      c.moveTo(x - half, bottomY);
      c.lineTo(x, topY);
      c.lineTo(x + half, bottomY);
      c.closePath();
      c.fillStyle = i % 2 ? '#123329' : '#0f2b23';
      c.fill();
      // neige posée sur l'étage
      const capY = topY + (bottomY - topY) * 0.42;
      const capHalf = half * 0.42;
      c.beginPath();
      c.moveTo(x - capHalf, capY);
      c.lineTo(x, topY);
      c.lineTo(x + capHalf, capY);
      for (let k = 3; k >= 0; k--) c.lineTo(x - capHalf + (capHalf * 2 * k) / 3, capY + (k % 2 ? height * 0.02 : 0));
      c.closePath();
      c.fillStyle = '#e4edf8';
      c.fill();
      c.fillStyle = 'rgba(228, 237, 248, 0.75)';
      c.fillRect(x - half, bottomY - height * 0.012, half * 2, height * 0.012);
      // guirlande : quelques ampoules sur le bas de l'étage
      for (let k = 0; k < 4; k++) {
        const u = (k + 0.5 + (rand() - 0.5) * 0.4) / 4;
        bulbs.push([x - half * 0.85 + half * 1.7 * u, bottomY - height * (0.04 + 0.05 * Math.sin(u * Math.PI))]);
      }
    }
    return { bulbs, top: [x, groundY - height * (0.1 + (tiers - 1) * 0.2) - height * 0.36] };
  }

  function cabin(c, cx, groundY, s) {
    const wallTop = groundY - s * 0.55;
    c.fillStyle = '#4a2c1c';
    c.fillRect(cx - s / 2, wallTop, s, s * 0.55);
    c.strokeStyle = 'rgba(20, 10, 5, 0.45)';
    c.lineWidth = Math.max(1, s * 0.012);
    for (let i = 1; i < 6; i++) {
      c.beginPath();
      c.moveTo(cx - s / 2, wallTop + (s * 0.55 * i) / 6);
      c.lineTo(cx + s / 2, wallTop + (s * 0.55 * i) / 6);
      c.stroke();
    }
    // cheminée
    c.fillStyle = '#3a3a44';
    c.fillRect(cx + s * 0.2, groundY - s * 1.0, s * 0.11, s * 0.3);
    c.fillStyle = '#eef4fb';
    c.fillRect(cx + s * 0.19, groundY - s * 1.02, s * 0.13, s * 0.035);
    // toit + neige
    const apex = [cx, groundY - s * 1.02];
    const left = [cx - s * 0.64, wallTop + s * 0.02];
    const right = [cx + s * 0.64, wallTop + s * 0.02];
    c.beginPath();
    c.moveTo(...left);
    c.lineTo(...apex);
    c.lineTo(...right);
    c.closePath();
    c.fillStyle = '#2b1810';
    c.fill();
    c.beginPath();
    c.moveTo(left[0] - s * 0.02, left[1] - s * 0.015);
    c.lineTo(apex[0], apex[1] - s * 0.06);
    c.lineTo(right[0] + s * 0.02, right[1] - s * 0.015);
    c.lineTo(right[0] - s * 0.02, right[1] + s * 0.03);
    c.lineTo(apex[0], apex[1] + s * 0.02);
    c.lineTo(left[0] + s * 0.02, left[1] + s * 0.03);
    c.closePath();
    c.fillStyle = '#eef4fb';
    c.fill();
    // porte
    c.fillStyle = '#2a170e';
    c.fillRect(cx - s * 0.07, groundY - s * 0.34, s * 0.14, s * 0.34);
    // fil de la guirlande du toit
    const bulbs = [];
    c.strokeStyle = 'rgba(10, 10, 14, 0.8)';
    c.lineWidth = Math.max(1, s * 0.006);
    c.beginPath();
    const n = 16;
    for (let i = 0; i <= n; i++) {
      const u = i / n;
      const [ax, ay] = u < 0.5 ? left : apex;
      const [bx, by] = u < 0.5 ? apex : right;
      const k = u < 0.5 ? u * 2 : (u - 0.5) * 2;
      const x = ax + (bx - ax) * k;
      const y = ay + (by - ay) * k + s * 0.035;
      if (i) {
        const [px, py] = bulbs[bulbs.length - 1];
        c.quadraticCurveTo((px + x) / 2, (py + y) / 2 + s * 0.02, x, y);
      } else c.moveTo(x, y);
      bulbs.push([x, y]);
    }
    c.stroke();
    const windows = [[cx - s * 0.36, groundY - s * 0.43, s * 0.2, s * 0.17], [cx + s * 0.16, groundY - s * 0.43, s * 0.2, s * 0.17]];
    return { bulbs, windows, chimney: [cx + s * 0.255, groundY - s * 1.02] };
  }

  const BULB_COLORS = ['#ff5a5a', '#ffd24a', '#5dff9d', '#5fb4ff'];

  function drawBulbs(ctx, bulbs, t, size, seed) {
    bulbs.forEach(([x, y], i) => {
      const color = BULB_COLORS[(i + seed) % BULB_COLORS.length];
      const on = 0.45 + 0.55 * Math.max(0, Math.sin(t * 2.2 + i * 1.9 + seed));
      ctx.globalCompositeOperation = 'lighter';
      glow(ctx, x, y, size * 4, color, 0.35 * on);
      ctx.globalCompositeOperation = 'source-over';
      ctx.fillStyle = rgba(color, 0.55 + 0.45 * on);
      ctx.beginPath();
      ctx.arc(x, y, size, 0, Math.PI * 2);
      ctx.fill();
    });
  }

  const hiver = {
    scale: 1,
    setup(w, hgt) {
      const rand = rng(71);
      const groundY = hgt * 0.8;
      const sky = layer(w, hgt, (c) => {
        c.fillStyle = linear(c, 0, 0, 0, hgt, [[0, '#040a1c'], [0.45, '#0d2244'], [0.8, '#1c3d66'], [1, '#22476f']]);
        c.fillRect(0, 0, w, hgt);
      });
      // bande de dégradé pour un rideau d'aurore (clair en bas, s'efface en haut)
      const curtain = layer(4, 128, (c, cw, ch) => {
        c.fillStyle = linear(c, 0, 0, 0, ch, [[0, 'rgba(160, 110, 255, 0)'], [0.45, 'rgba(110, 220, 255, 0.25)'], [0.88, 'rgba(124, 255, 200, 0.9)'], [1, 'rgba(124, 255, 200, 0)']]);
        c.fillRect(0, 0, cw, ch);
      });
      let trees = [];
      let house = null;
      const land = layer(w, hgt, (c) => {
        const ranges = [[hgt * 0.56, hgt * 0.3, '#1b3354', '#c8dbf1'], [hgt * 0.66, hgt * 0.24, '#16294a', '#b7cde8'], [hgt * 0.74, hgt * 0.14, '#132240', '#a9c1e0']];
        for (const [base, amp, color, snow] of ranges) {
          const pts = ridge(rand, w, base, amp, 0.52);
          const peak = Math.min(...pts.map((p) => p[1]));
          fillRidge(c, pts, hgt, color);
          c.save();
          c.globalCompositeOperation = 'source-atop';
          c.fillStyle = linear(c, 0, peak, 0, peak + amp * 0.55, [[0, snow], [0.7, rgba(snow, 0.35)], [1, rgba(snow, 0)]]);
          c.fillRect(0, peak, w, amp);
          c.restore();
        }
        // sol enneigé
        c.beginPath();
        c.moveTo(0, groundY + hgt * 0.02);
        c.bezierCurveTo(w * 0.3, groundY - hgt * 0.03, w * 0.6, groundY + hgt * 0.03, w, groundY - hgt * 0.01);
        c.lineTo(w, hgt);
        c.lineTo(0, hgt);
        c.closePath();
        c.fillStyle = linear(c, 0, groundY - hgt * 0.03, 0, hgt, [[0, '#e3ecf8'], [1, '#9fb6d6']]);
        c.fill();
        const s = Math.min(hgt * 0.3, w * 0.2);
        house = cabin(c, w * 0.74, groundY + hgt * 0.005, s);
        trees = [[0.06, 0.36], [0.15, 0.26], [0.57, 0.2], [0.89, 0.34], [0.97, 0.24]].map(([x, size]) => firTree(c, w * x, groundY + hgt * 0.01, hgt * size, rand));
      });
      const flakes = Array.from({ length: Math.round((w * hgt) / 4200) }, () => {
        const depth = rand();
        return { x: rand(), y: rand(), r: 0.6 + depth * 2.2, v: 0.025 + depth * 0.06, amp: 4 + rand() * 14, ph: rand() * 6.3, a: 0.45 + depth * 0.5 };
      });
      return { sky, curtain, land, house, trees, flakes, stars: makeStars(rand, Math.round((w * hgt) / 6500), w, hgt * 0.55), groundY };
    },
    frame(ctx, w, hgt, t, s) {
      ctx.drawImage(s.sky, 0, 0);
      drawStars(ctx, s.stars, t);
      // aurore boréale
      ctx.globalCompositeOperation = 'lighter';
      const step = Math.max(3, Math.round(w / 320));
      for (let i = 0; i < 3; i++) {
        for (let x = 0; x < w; x += step) {
          const u = x / w;
          const base = hgt * (0.16 + i * 0.07) + hgt * 0.06 * Math.sin(u * 4 + t * 0.22 + i) + hgt * 0.02 * Math.sin(u * 13 - t * 0.4 + i * 2);
          const len = hgt * (0.16 + 0.07 * Math.sin(u * 6 + t * 0.3 + i * 2));
          ctx.globalAlpha = Math.max(0, 0.28 * (0.55 + 0.45 * Math.sin(u * 9 + t * 0.7 + i)) * Math.sin(Math.min(1, u * 1.4 + 0.1) * Math.PI));
          ctx.drawImage(s.curtain, x, base - len, step + 1, len);
        }
      }
      ctx.globalAlpha = 1;
      ctx.globalCompositeOperation = 'source-over';
      ctx.drawImage(s.land, 0, 0);
      // fenêtres chaudes + fumée
      const sz = Math.max(1.2, hgt * 0.004);
      for (const [x, y, ww, wh] of s.house.windows) {
        const flick = 0.85 + 0.15 * Math.sin(t * 7 + x) * Math.sin(t * 3.1);
        ctx.globalCompositeOperation = 'lighter';
        glow(ctx, x + ww / 2, y + wh / 2, ww * 1.6, '#ffb54a', 0.4 * flick);
        ctx.globalCompositeOperation = 'source-over';
        ctx.fillStyle = rgba('#ffcf7a', 0.9 * flick);
        ctx.fillRect(x, y, ww, wh);
        ctx.fillStyle = '#2b1810';
        ctx.fillRect(x + ww / 2 - ww * 0.04, y, ww * 0.08, wh);
        ctx.fillRect(x, y + wh / 2 - wh * 0.05, ww, wh * 0.1);
      }
      const [chx, chy] = s.house.chimney;
      for (let k = 0; k < 7; k++) {
        const age = (t * 0.18 + k / 7) % 1;
        ctx.fillStyle = rgba('#c8d3e6', 0.22 * (1 - age));
        ctx.beginPath();
        ctx.arc(chx + Math.sin(age * 5 + k) * hgt * 0.012 + age * hgt * 0.06, chy - age * hgt * 0.22, hgt * (0.008 + age * 0.03), 0, Math.PI * 2);
        ctx.fill();
      }
      drawBulbs(ctx, s.house.bulbs, t, sz, 0);
      drawBulbs(ctx, s.trees[0].bulbs, t, sz * 0.9, 1);
      drawBulbs(ctx, s.trees[3].bulbs, t, sz * 0.9, 2);
      const [sx, sy] = s.trees[3].top;
      ctx.globalCompositeOperation = 'lighter';
      glow(ctx, sx, sy, hgt * 0.03, '#ffd24a', 0.6 + 0.25 * Math.sin(t * 2));
      ctx.globalCompositeOperation = 'source-over';
      ctx.fillStyle = '#ffe48a';
      ctx.beginPath();
      for (let k = 0; k < 10; k++) {
        const a = -Math.PI / 2 + (k * Math.PI) / 5;
        const r = k % 2 ? hgt * 0.006 : hgt * 0.015;
        ctx.lineTo(sx + Math.cos(a) * r, sy + Math.sin(a) * r);
      }
      ctx.fill();
      // neige qui tombe
      ctx.fillStyle = '#ffffff';
      for (const f of s.flakes) {
        const y = ((f.y + t * f.v) % 1) * (hgt + 10) - 5;
        const x = ((f.x * w + Math.sin(t * 0.6 + f.ph) * f.amp + t * f.v * 80) % (w + 10) + w + 10) % (w + 10) - 5;
        ctx.globalAlpha = f.a;
        ctx.beginPath();
        ctx.arc(x, y, f.r, 0, Math.PI * 2);
        ctx.fill();
      }
      ctx.globalAlpha = 1;
    },
  };

  // ---------- Halloween : lune géante, manoir hanté, arbres morts, citrouilles, araignée ----------

  function deadTree(c, x, y, len, angle, width, depth, rand) {
    const x2 = x + Math.cos(angle) * len;
    const y2 = y + Math.sin(angle) * len;
    c.lineWidth = width;
    c.beginPath();
    c.moveTo(x, y);
    c.quadraticCurveTo(x + (x2 - x) / 2 + (rand() - 0.5) * len * 0.3, y + (y2 - y) / 2, x2, y2);
    c.stroke();
    if (depth === 0) return;
    const branches = 2 + (rand() < 0.35 ? 1 : 0);
    for (let i = 0; i < branches; i++) {
      deadTree(c, x2, y2, len * (0.62 + rand() * 0.18), angle + (rand() - 0.5) * 1.3, width * 0.66, depth - 1, rand);
    }
  }

  function manor(c, cx, baseY, s) {
    const windows = [];
    const win = (x, y, ww, wh) => windows.push([cx + x * s, baseY - y * s, ww * s, wh * s]);
    c.fillStyle = '#12081a';
    const rect = (x, y, ww, wh) => c.fillRect(cx + x * s, baseY - y * s, ww * s, wh * s);
    const roof = (x, y, ww, hh) => {
      c.beginPath();
      c.moveTo(cx + x * s, baseY - y * s);
      c.lineTo(cx + (x + ww / 2) * s, baseY - (y + hh) * s);
      c.lineTo(cx + (x + ww) * s, baseY - y * s);
      c.closePath();
      c.fill();
    };
    rect(-0.5, 0.42, 1, 0.42); // corps
    roof(-0.54, 0.42, 1.08, 0.2);
    rect(-0.14, 0.78, 0.28, 0.78); // tour centrale
    roof(-0.18, 0.78, 0.36, 0.34);
    rect(0.5, 0.3, 0.32, 0.3); // aile
    roof(0.47, 0.3, 0.38, 0.16);
    rect(-0.78, 0.58, 0.2, 0.58); // petite tour
    roof(-0.81, 0.58, 0.26, 0.3);
    rect(0.28, 0.72, 0.06, 0.16); // cheminées
    rect(-0.36, 0.68, 0.05, 0.12);
    // grille
    c.fillRect(cx - s * 1.2, baseY - s * 0.02, s * 2.4, s * 0.02);
    for (let i = 0; i <= 24; i++) c.fillRect(cx - s * 1.2 + (s * 2.4 * i) / 24, baseY - s * 0.1, s * 0.012, s * 0.1);
    win(-0.05, 0.64, 0.1, 0.12);
    win(-0.05, 0.44, 0.1, 0.1);
    win(-0.4, 0.32, 0.1, 0.12);
    win(-0.25, 0.32, 0.1, 0.12);
    win(0.15, 0.32, 0.1, 0.12);
    win(0.3, 0.32, 0.1, 0.12);
    win(0.6, 0.22, 0.09, 0.1);
    win(-0.72, 0.46, 0.08, 0.1);
    win(-0.72, 0.28, 0.08, 0.1);
    return windows;
  }

  function pumpkin(ctx, x, y, r, t, seed) {
    const flick = 0.75 + 0.25 * Math.sin(t * 9 + seed) * Math.sin(t * 4.3 + seed * 2);
    ctx.globalCompositeOperation = 'lighter';
    glow(ctx, x, y - r * 0.2, r * 3.2, '#ff8a1f', 0.28 * flick);
    ctx.globalCompositeOperation = 'source-over';
    const body = ctx.createRadialGradient(x - r * 0.3, y - r * 0.5, r * 0.1, x, y - r * 0.2, r * 1.3);
    body.addColorStop(0, '#ffa040');
    body.addColorStop(1, '#a8360b');
    ctx.fillStyle = body;
    for (const [dx, sx] of [[-0.45, 0.62], [0.45, 0.62], [0, 0.7]]) {
      ctx.beginPath();
      ctx.ellipse(x + dx * r, y - r * 0.55, r * sx, r * 0.6, 0, 0, Math.PI * 2);
      ctx.fill();
    }
    ctx.fillStyle = '#4b5320';
    ctx.fillRect(x - r * 0.07, y - r * 1.35, r * 0.14, r * 0.3);
    ctx.fillStyle = rgba('#ffd36b', flick);
    const eye = (ex) => {
      ctx.beginPath();
      ctx.moveTo(x + ex - r * 0.16, y - r * 0.6);
      ctx.lineTo(x + ex, y - r * 0.85);
      ctx.lineTo(x + ex + r * 0.16, y - r * 0.6);
      ctx.closePath();
      ctx.fill();
    };
    eye(-r * 0.35);
    eye(r * 0.35);
    ctx.beginPath();
    ctx.moveTo(x - r * 0.55, y - r * 0.42);
    for (let k = 0; k <= 6; k++) ctx.lineTo(x - r * 0.55 + (r * 1.1 * k) / 6, y - r * (k % 2 ? 0.3 : 0.42));
    ctx.lineTo(x + r * 0.4, y - r * 0.18);
    ctx.lineTo(x - r * 0.4, y - r * 0.18);
    ctx.closePath();
    ctx.fill();
  }

  function bat(ctx, x, y, size, flap) {
    const wing = size * (0.4 + 0.6 * Math.abs(flap));
    ctx.beginPath();
    ctx.moveTo(x, y);
    ctx.quadraticCurveTo(x - size * 0.5, y - wing, x - size, y - wing * 0.4);
    ctx.quadraticCurveTo(x - size * 0.7, y - size * 0.05, x - size * 0.45, y + size * 0.05);
    ctx.quadraticCurveTo(x - size * 0.25, y - size * 0.05, x, y + size * 0.15);
    ctx.quadraticCurveTo(x + size * 0.25, y - size * 0.05, x + size * 0.45, y + size * 0.05);
    ctx.quadraticCurveTo(x + size * 0.7, y - size * 0.05, x + size, y - wing * 0.4);
    ctx.quadraticCurveTo(x + size * 0.5, y - wing, x, y);
    ctx.fill();
  }

  const halloween = {
    scale: 1,
    setup(w, hgt) {
      const rand = rng(97);
      const groundY = hgt * 0.82;
      const moon = { x: w * 0.68, y: hgt * 0.32, r: Math.min(hgt * 0.22, w * 0.16) };
      const sky = layer(w, hgt, (c) => {
        c.fillStyle = linear(c, 0, 0, 0, hgt, [[0, '#14082a'], [0.45, '#43175a'], [0.78, '#b4463a'], [1, '#ff8a3a']]);
        c.fillRect(0, 0, w, hgt);
        glow(c, moon.x, moon.y, moon.r * 3.2, '#ffd9a0', 0.35);
        const disc = c.createRadialGradient(moon.x - moon.r * 0.3, moon.y - moon.r * 0.3, moon.r * 0.1, moon.x, moon.y, moon.r);
        disc.addColorStop(0, '#fff8e2');
        disc.addColorStop(1, '#ffd08a');
        c.fillStyle = disc;
        c.beginPath();
        c.arc(moon.x, moon.y, moon.r, 0, Math.PI * 2);
        c.fill();
        c.fillStyle = 'rgba(160, 100, 60, 0.12)';
        for (const [dx, dy, rr] of [[-0.3, -0.2, 0.18], [0.25, 0.1, 0.24], [-0.1, 0.4, 0.12], [0.4, -0.35, 0.1], [-0.45, 0.25, 0.08]]) {
          c.beginPath();
          c.arc(moon.x + dx * moon.r, moon.y + dy * moon.r, rr * moon.r, 0, Math.PI * 2);
          c.fill();
        }
      });
      let windows = [];
      const land = layer(w, hgt, (c) => {
        fillRidge(c, ridge(rand, w, hgt * 0.76, hgt * 0.1, 0.5), hgt, '#2a0f30');
        // colline du manoir
        const mx = w * 0.62;
        const s = Math.min(hgt * 0.42, w * 0.22);
        c.beginPath();
        c.moveTo(mx - s * 2.2, groundY);
        c.quadraticCurveTo(mx, hgt * 0.6, mx + s * 2.2, groundY);
        c.closePath();
        c.fillStyle = '#170a1e';
        c.fill();
        windows = manor(c, mx, hgt * 0.66, s);
        // sol
        c.fillStyle = '#0d0612';
        c.beginPath();
        c.moveTo(0, groundY);
        c.bezierCurveTo(w * 0.25, groundY - hgt * 0.04, w * 0.7, groundY + hgt * 0.03, w, groundY - hgt * 0.02);
        c.lineTo(w, hgt);
        c.lineTo(0, hgt);
        c.closePath();
        c.fill();
        // tombes
        for (const gx of [0.36, 0.42, 0.47]) {
          const gw = hgt * 0.035;
          c.beginPath();
          c.moveTo(w * gx - gw / 2, groundY + hgt * 0.02);
          c.lineTo(w * gx - gw / 2, groundY - gw * 0.7);
          c.arc(w * gx, groundY - gw * 0.7, gw / 2, Math.PI, 0);
          c.lineTo(w * gx + gw / 2, groundY + hgt * 0.02);
          c.fill();
        }
        // arbres morts
        c.strokeStyle = '#0b0510';
        c.lineCap = 'round';
        deadTree(c, w * 0.08, hgt, hgt * 0.3, -Math.PI / 2 + 0.08, hgt * 0.035, 6, rand);
        deadTree(c, w * 0.96, hgt, hgt * 0.22, -Math.PI / 2 - 0.12, hgt * 0.026, 5, rand);
      });
      const bats = Array.from({ length: 7 }, () => ({ off: rand(), sp: 0.025 + rand() * 0.03, y: 0.12 + rand() * 0.35, size: 0.012 + rand() * 0.02, ph: rand() * 6.3 }));
      const pumpkins = [[0.2, 0.07], [0.29, 0.045], [0.8, 0.06], [0.88, 0.042]].map(([x, r], i) => ({ x: w * x, y: hgt * (0.93 + (i % 2) * 0.02), r: hgt * r, seed: i * 1.7 }));
      return { sky, land, windows, bats, pumpkins, moon, groundY };
    },
    frame(ctx, w, hgt, t, s) {
      ctx.drawImage(s.sky, 0, 0);
      // nuages qui passent devant la lune
      ctx.fillStyle = 'rgba(40, 14, 52, 0.55)';
      for (let i = 0; i < 3; i++) {
        const x = (((t * (0.012 + i * 0.005) + i * 0.33) % 1.5) - 0.25) * w;
        const y = s.moon.y + (i - 1) * s.moon.r * 0.55;
        ctx.beginPath();
        ctx.ellipse(x, y, s.moon.r * (1.4 + i * 0.3), s.moon.r * 0.14, 0, 0, Math.PI * 2);
        ctx.fill();
      }
      ctx.fillStyle = '#0d0612';
      for (const b of s.bats) {
        const p = ((t * b.sp + b.off) % 1.3) - 0.15;
        bat(ctx, p * w, hgt * b.y + Math.sin(t * 1.3 + b.ph) * hgt * 0.04, hgt * b.size, Math.sin(t * 11 + b.ph));
      }
      ctx.drawImage(s.land, 0, 0);
      // fenêtres du manoir
      s.windows.forEach(([x, y, ww, wh], i) => {
        const lit = Math.sin(i * 12.9) > -0.3;
        if (!lit) return;
        const flick = 0.7 + 0.3 * Math.sin(t * (3 + i) + i) * Math.sin(t * 1.7 + i * 2);
        ctx.globalCompositeOperation = 'lighter';
        glow(ctx, x + ww / 2, y + wh / 2, ww * 2, '#ff9a3c', 0.25 * flick);
        ctx.globalCompositeOperation = 'source-over';
        ctx.fillStyle = rgba('#ffb347', 0.85 * flick);
        ctx.fillRect(x, y, ww, wh);
      });
      // brume au sol
      ctx.globalCompositeOperation = 'lighter';
      for (let i = 0; i < 4; i++) {
        const x = (((t * 0.01 + i * 0.3) % 1.4) - 0.2) * w;
        ctx.save();
        ctx.translate(x, s.groundY + hgt * 0.06);
        ctx.scale(1, 0.25);
        const r = w * 0.35;
        const g = ctx.createRadialGradient(0, 0, 0, 0, 0, r);
        g.addColorStop(0, rgba('#9b6bd6', 0.12));
        g.addColorStop(1, rgba('#9b6bd6', 0));
        ctx.fillStyle = g;
        ctx.fillRect(-r, -r, r * 2, r * 2);
        ctx.restore();
      }
      ctx.globalCompositeOperation = 'source-over';
      for (const p of s.pumpkins) pumpkin(ctx, p.x, p.y, p.r, t, p.seed);
      // araignée qui descend et remonte
      const sx = w * 0.42 + Math.sin(t * 0.5) * hgt * 0.01;
      const sy = hgt * (0.2 + 0.14 * (0.5 + 0.5 * Math.sin(t * 0.45)));
      const sr = Math.max(3, hgt * 0.012);
      ctx.strokeStyle = 'rgba(230, 220, 255, 0.35)';
      ctx.lineWidth = 1;
      ctx.beginPath();
      ctx.moveTo(w * 0.42, 0);
      ctx.lineTo(sx, sy - sr);
      ctx.stroke();
      ctx.strokeStyle = '#0d0612';
      ctx.lineWidth = Math.max(1, sr * 0.22);
      for (let k = 0; k < 4; k++) {
        const wig = Math.sin(t * 6 + k) * sr * 0.15;
        for (const side of [-1, 1]) {
          ctx.beginPath();
          ctx.moveTo(sx, sy);
          ctx.quadraticCurveTo(sx + side * sr * 1.4, sy - sr * (0.9 - k * 0.45) + wig, sx + side * sr * 2, sy + sr * (k * 0.45 - 0.2) + wig);
          ctx.stroke();
        }
      }
      ctx.fillStyle = '#0d0612';
      ctx.beginPath();
      ctx.arc(sx, sy, sr, 0, Math.PI * 2);
      ctx.arc(sx, sy - sr * 1.1, sr * 0.6, 0, Math.PI * 2);
      ctx.fill();
      ctx.fillStyle = '#ff5a3c';
      ctx.fillRect(sx - sr * 0.3, sy - sr * 1.25, sr * 0.18, sr * 0.18);
      ctx.fillRect(sx + sr * 0.12, sy - sr * 1.25, sr * 0.18, sr * 0.18);
    },
  };

  // Liquid Glass : de grandes couleurs vives qui coulent lentement, traversées de rubans brillants aux
  // bords nets. Le verre a besoin de détails derrière lui : c'est en tordant ces rubans qu'on le voit.
  const LIQUID_BLOBS = ['#2f6bff', '#8a3ffc', '#ff4fa3', '#ff9f43', '#22d3ee', '#6d5bff'];
  const LIQUID_RIBBONS = [['#7cc4ff', '#c59bff'], ['#ff8fc7', '#ffb86b'], ['#5ef2e0', '#6d8bff'], ['#c59bff', '#ff8fc7']];

  const liquide = {
    scale: 0.5,
    fps: 24,
    setup: () => {
      const rand = rng(2026);
      return {
        blobs: LIQUID_BLOBS.map((color, i) => ({ color, x: 0.15 + rand() * 0.7, y: 0.15 + rand() * 0.7, r: 0.34 + rand() * 0.22, sx: 0.05 + rand() * 0.07, sy: 0.04 + rand() * 0.06, ph: i * 1.7 + rand() })),
        sparks: Array.from({ length: 70 }, () => ({ x: rand(), y: rand(), r: 0.6 + rand() * 1.4, sp: 0.4 + rand() * 1.6, ph: rand() * Math.PI * 2 })),
      };
    },
    frame(ctx, w, hgt, t, s) {
      ctx.fillStyle = linear(ctx, 0, 0, w, hgt, [[0, '#060a24'], [0.5, '#0b0626'], [1, '#12051c']]);
      ctx.fillRect(0, 0, w, hgt);
      const big = Math.max(w, hgt);
      ctx.globalCompositeOperation = 'lighter';
      for (const b of s.blobs) {
        const x = w * (b.x + Math.sin(t * b.sx * 2 + b.ph) * 0.2);
        const y = hgt * (b.y + Math.cos(t * b.sy * 2 + b.ph * 1.3) * 0.22);
        glow(ctx, x, y, big * b.r, b.color, 0.42);
      }
      ctx.globalCompositeOperation = 'source-over';
      // rubans : une bande ondulée pleine, avec un liseré clair sur le dessus
      LIQUID_RIBBONS.forEach(([a, b], i) => {
        const base = hgt * (0.18 + i * 0.22);
        const amp = hgt * (0.07 + 0.02 * i);
        const thick = hgt * (0.05 + 0.015 * Math.sin(t * 0.4 + i));
        const edge = (u) => base + Math.sin(u * 5.2 + t * (0.22 + i * 0.05) + i * 2.1) * amp + Math.sin(u * 11 - t * 0.31 + i) * amp * 0.25;
        const steps = 48;
        ctx.beginPath();
        for (let k = 0; k <= steps; k++) {
          const u = k / steps;
          if (k) ctx.lineTo(u * w, edge(u));
          else ctx.moveTo(0, edge(0));
        }
        for (let k = steps; k >= 0; k--) {
          const u = k / steps;
          ctx.lineTo(u * w, edge(u) + thick * (0.6 + 0.4 * Math.sin(u * 3 + t * 0.5 + i)));
        }
        ctx.closePath();
        ctx.fillStyle = linear(ctx, 0, 0, w, 0, [[0, rgba(a, 0.55)], [0.5, rgba(b, 0.75)], [1, rgba(a, 0.5)]]);
        ctx.fill();
        ctx.beginPath();
        for (let k = 0; k <= steps; k++) {
          const u = k / steps;
          if (k) ctx.lineTo(u * w, edge(u));
          else ctx.moveTo(0, edge(0));
        }
        ctx.strokeStyle = rgba('#ffffff', 0.65);
        ctx.lineWidth = 1.5;
        ctx.stroke();
      });
      // petites étincelles
      ctx.globalCompositeOperation = 'lighter';
      for (const p of s.sparks) {
        ctx.globalAlpha = 0.25 + 0.55 * (0.5 + 0.5 * Math.sin(t * p.sp + p.ph));
        ctx.fillStyle = '#ffffff';
        ctx.beginPath();
        ctx.arc(p.x * w, p.y * hgt, p.r, 0, Math.PI * 2);
        ctx.fill();
      }
      ctx.globalAlpha = 1;
      ctx.globalCompositeOperation = 'source-over';
    },
  };

  const SCENES = { liquide, soie, eclipse, nebuleuse, lagune, onyx, brume, hiver, halloween };

  // ---------- lecture ----------

  let current = null;

  function run(canvas, scene, motion) {
    const ctx = canvas.getContext('2d');
    let state = null;
    let w = 0;
    let hgt = 0;
    let raf = 0;
    let last = 0;
    let stopped = false;
    let paused = false;
    const t0 = performance.now();

    const draw = (t) => scene.frame(ctx, w, hgt, t, state);
    const resize = () => {
      const cw = canvas.clientWidth || window.innerWidth;
      const ch = canvas.clientHeight || window.innerHeight;
      const nw = Math.max(1, Math.round(cw * scene.scale));
      const nh = Math.max(1, Math.round(ch * scene.scale));
      if (nw === w && nh === hgt) return;
      w = nw;
      hgt = nh;
      canvas.width = w;
      canvas.height = hgt;
      state = scene.setup(w, hgt);
      draw(motion ? (performance.now() - t0) / 1000 : STILL_T);
    };
    const tick = (now) => {
      if (stopped || paused) return;
      raf = requestAnimationFrame(tick);
      if (now - last < 1000 / (scene.fps ?? FPS) - 2) return;
      last = now;
      draw((now - t0) / 1000);
    };
    const pause = () => {
      paused = true;
      cancelAnimationFrame(raf);
    };
    const resume = () => {
      if (!motion || stopped || !paused) return;
      paused = false;
      raf = requestAnimationFrame(tick);
    };
    const onVisibility = () => (document.hidden ? pause() : resume());
    const observer = new ResizeObserver(() => resize());
    observer.observe(canvas);
    resize();
    if (motion) raf = requestAnimationFrame(tick);
    // En jeu, Prisme n'est pas au premier plan : le fond se fige pour ne rien coûter.
    window.addEventListener('blur', pause);
    window.addEventListener('focus', resume);
    document.addEventListener('visibilitychange', onVisibility);
    return {
      stop() {
        stopped = true;
        cancelAnimationFrame(raf);
        observer.disconnect();
        window.removeEventListener('blur', pause);
        window.removeEventListener('focus', resume);
        document.removeEventListener('visibilitychange', onVisibility);
      },
    };
  }

  function mount(canvas, id, { motion = true } = {}) {
    current?.stop();
    current = null;
    const scene = SCENES[id];
    if (!scene) {
      canvas.classList.remove('on');
      return;
    }
    current = run(canvas, scene, motion);
    canvas.classList.add('on');
  }

  /** Une image fixe d'une scène, pour les miniatures. */
  function still(canvas, id, w, hgt) {
    const scene = SCENES[id];
    canvas.width = w;
    canvas.height = hgt;
    scene.frame(canvas.getContext('2d'), w, hgt, STILL_T, scene.setup(w, hgt));
  }

  window.Backgrounds = { mount, still, ANIMATED: Object.keys(SCENES) };
})();
