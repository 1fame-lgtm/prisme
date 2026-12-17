'use strict';

// Scène de jeu dessinée en code (pas d'image fournie) : terrain, tribunes, ballon, deux voitures.
// Elle sert d'aperçu pour les couleurs, la résolution étirée et le viseur.

(function (root) {
  const cache = new Map();

  function rand(seed) {
    let s = seed;
    return () => {
      s = (s * 16807) % 2147483647;
      return (s - 1) / 2147483646;
    };
  }

  function sky(ctx, w, h, night) {
    const g = ctx.createLinearGradient(0, 0, 0, h * 0.55);
    if (night) {
      g.addColorStop(0, '#060b1c');
      g.addColorStop(0.6, '#142650');
      g.addColorStop(1, '#2c3f78');
    } else {
      g.addColorStop(0, '#2f6fd1');
      g.addColorStop(0.55, '#86bdf5');
      g.addColorStop(1, '#ffd6a8');
    }
    ctx.fillStyle = g;
    ctx.fillRect(0, 0, w, h * 0.56);
    const sun = ctx.createRadialGradient(w * 0.78, h * 0.3, 0, w * 0.78, h * 0.3, h * 0.42);
    sun.addColorStop(0, night ? 'rgba(220,230,255,0.95)' : 'rgba(255,250,225,1)');
    sun.addColorStop(0.08, night ? 'rgba(200,215,255,0.6)' : 'rgba(255,236,180,0.85)');
    sun.addColorStop(1, 'rgba(255,220,160,0)');
    ctx.fillStyle = sun;
    ctx.fillRect(0, 0, w, h * 0.56);
    const r = rand(7);
    ctx.fillStyle = night ? 'rgba(255,255,255,0.8)' : 'rgba(255,255,255,0.55)';
    if (night) {
      for (let i = 0; i < 90; i++) ctx.fillRect(r() * w, r() * h * 0.4, 1.2, 1.2);
    } else {
      for (let i = 0; i < 6; i++) {
        const cx = r() * w;
        const cy = h * (0.08 + r() * 0.2);
        for (let k = 0; k < 4; k++) {
          ctx.beginPath();
          ctx.ellipse(cx + k * w * 0.025, cy + (k % 2) * h * 0.01, w * (0.03 + r() * 0.03), h * 0.022, 0, 0, Math.PI * 2);
          ctx.fill();
        }
      }
    }
  }

  function mountains(ctx, w, h, night) {
    const layers = night ? [['#1d2a55', 0.42, 11], ['#141d3c', 0.47, 23]] : [['#7c8fc9', 0.42, 11], ['#56689e', 0.47, 23]];
    for (const [color, base, seed] of layers) {
      const r = rand(seed);
      ctx.fillStyle = color;
      ctx.beginPath();
      ctx.moveTo(0, h * 0.56);
      for (let x = 0; x <= w; x += w / 12) ctx.lineTo(x, h * (base - r() * 0.09));
      ctx.lineTo(w, h * 0.56);
      ctx.closePath();
      ctx.fill();
    }
  }

  function stands(ctx, w, h, night) {
    const top = h * 0.455;
    const bottom = h * 0.545;
    ctx.fillStyle = night ? '#0b0f1f' : '#2a2f45';
    ctx.fillRect(0, top, w, bottom - top);
    const r = rand(42);
    const colors = night ? ['#ffb347', '#5aa9ff', '#ff6b6b', '#ffe066', '#c58cff'] : ['#ff8c42', '#3d8bff', '#ff5d5d', '#ffd23f', '#b07cff', '#f2f2f2'];
    const size = Math.max(1.5, w / 320);
    for (let y = top + size; y < bottom - size; y += size * 2.2) {
      for (let x = 0; x < w; x += size * 2.2) {
        ctx.fillStyle = colors[Math.floor(r() * colors.length)];
        ctx.globalAlpha = 0.55 + r() * 0.45;
        ctx.fillRect(x + r() * size, y, size, size);
      }
    }
    ctx.globalAlpha = 1;
    // projecteurs
    for (const fx of [0.12, 0.88]) {
      const g = ctx.createRadialGradient(w * fx, top - h * 0.02, 0, w * fx, top - h * 0.02, h * 0.16);
      g.addColorStop(0, night ? 'rgba(255,255,240,0.9)' : 'rgba(255,255,255,0.55)');
      g.addColorStop(1, 'rgba(255,255,255,0)');
      ctx.fillStyle = g;
      ctx.fillRect(w * fx - h * 0.16, top - h * 0.18, h * 0.32, h * 0.32);
    }
  }

  function pitch(ctx, w, h, night) {
    const horizon = h * 0.545;
    const stripes = 9;
    for (let i = 0; i < stripes; i++) {
      const y0 = horizon + (h - horizon) * Math.pow(i / stripes, 1.6);
      const y1 = horizon + (h - horizon) * Math.pow((i + 1) / stripes, 1.6);
      ctx.fillStyle = i % 2 ? (night ? '#1f6b3a' : '#3fa356') : (night ? '#1a5d33' : '#358f4b');
      ctx.fillRect(0, y0, w, y1 - y0 + 1);
    }
    ctx.strokeStyle = 'rgba(255,255,255,0.85)';
    ctx.lineWidth = Math.max(1.5, w / 420);
    ctx.beginPath();
    ctx.moveTo(w * 0.5, horizon);
    ctx.lineTo(w * 0.5, h);
    ctx.stroke();
    ctx.beginPath();
    ctx.ellipse(w * 0.5, h * 0.72, w * 0.16, h * 0.07, 0, 0, Math.PI * 2);
    ctx.stroke();
    // but au loin
    ctx.strokeStyle = 'rgba(255,255,255,0.9)';
    ctx.lineWidth = Math.max(1.2, w / 600);
    ctx.strokeRect(w * 0.43, h * 0.49, w * 0.14, h * 0.055);
    ctx.strokeStyle = 'rgba(255,255,255,0.25)';
    for (let x = w * 0.43; x < w * 0.57; x += w * 0.012) {
      ctx.beginPath();
      ctx.moveTo(x, h * 0.49);
      ctx.lineTo(x, h * 0.545);
      ctx.stroke();
    }
    // ombre des tribunes sur le terrain : des zones sombres pour voir l'effet du gamma
    const shade = ctx.createLinearGradient(0, horizon, 0, horizon + h * 0.12);
    shade.addColorStop(0, 'rgba(0,0,0,0.45)');
    shade.addColorStop(1, 'rgba(0,0,0,0)');
    ctx.fillStyle = shade;
    ctx.fillRect(0, horizon, w, h * 0.12);
  }

  function car(ctx, x, y, s, body, accent, flip) {
    ctx.save();
    ctx.translate(x, y);
    ctx.scale(flip ? -s : s, s);
    // traînée de boost
    const trail = ctx.createLinearGradient(-150, 0, -40, 0);
    trail.addColorStop(0, 'rgba(255,255,255,0)');
    trail.addColorStop(1, accent);
    ctx.fillStyle = trail;
    ctx.beginPath();
    ctx.moveTo(-40, -14);
    ctx.quadraticCurveTo(-110, -8, -160, -2);
    ctx.quadraticCurveTo(-110, 4, -40, 2);
    ctx.fill();
    // ombre
    ctx.fillStyle = 'rgba(0,0,0,0.35)';
    ctx.beginPath();
    ctx.ellipse(0, 16, 58, 8, 0, 0, Math.PI * 2);
    ctx.fill();
    // carrosserie
    const g = ctx.createLinearGradient(0, -30, 0, 10);
    g.addColorStop(0, body[0]);
    g.addColorStop(1, body[1]);
    ctx.fillStyle = g;
    ctx.beginPath();
    ctx.moveTo(-50, 6);
    ctx.lineTo(-48, -10);
    ctx.quadraticCurveTo(-30, -14, -16, -16);
    ctx.lineTo(-4, -30);
    ctx.lineTo(24, -30);
    ctx.lineTo(38, -14);
    ctx.quadraticCurveTo(52, -12, 54, -2);
    ctx.lineTo(54, 6);
    ctx.closePath();
    ctx.fill();
    // vitres
    ctx.fillStyle = 'rgba(20,30,50,0.85)';
    ctx.beginPath();
    ctx.moveTo(-10, -16);
    ctx.lineTo(0, -26);
    ctx.lineTo(20, -26);
    ctx.lineTo(31, -15);
    ctx.closePath();
    ctx.fill();
    ctx.fillStyle = 'rgba(255,255,255,0.35)';
    ctx.fillRect(-46, -8, 92, 2);
    // roues
    for (const wx of [-30, 34]) {
      ctx.fillStyle = '#111';
      ctx.beginPath();
      ctx.arc(wx, 8, 11, 0, Math.PI * 2);
      ctx.fill();
      ctx.fillStyle = '#8a8f9c';
      ctx.beginPath();
      ctx.arc(wx, 8, 4.5, 0, Math.PI * 2);
      ctx.fill();
    }
    ctx.restore();
  }

  function ball(ctx, x, y, r) {
    ctx.fillStyle = 'rgba(0,0,0,0.3)';
    ctx.beginPath();
    ctx.ellipse(x, y + r * 1.25, r * 0.95, r * 0.25, 0, 0, Math.PI * 2);
    ctx.fill();
    const g = ctx.createRadialGradient(x - r * 0.35, y - r * 0.4, r * 0.1, x, y, r);
    g.addColorStop(0, '#ffffff');
    g.addColorStop(0.5, '#d9dde6');
    g.addColorStop(1, '#6d7486');
    ctx.fillStyle = g;
    ctx.beginPath();
    ctx.arc(x, y, r, 0, Math.PI * 2);
    ctx.fill();
    ctx.strokeStyle = 'rgba(60,66,82,0.5)';
    ctx.lineWidth = r * 0.06;
    for (let i = 0; i < 3; i++) {
      ctx.beginPath();
      ctx.ellipse(x, y, r * (0.35 + i * 0.3), r, 0.3, 0, Math.PI * 2);
      ctx.stroke();
    }
  }

  function vignette(ctx, w, h) {
    const g = ctx.createRadialGradient(w / 2, h / 2, h * 0.35, w / 2, h / 2, h * 0.95);
    g.addColorStop(0, 'rgba(0,0,0,0)');
    g.addColorStop(1, 'rgba(0,0,0,0.45)');
    ctx.fillStyle = g;
    ctx.fillRect(0, 0, w, h);
  }

  function draw(ctx, w, h, variant = 'jour') {
    const night = variant === 'nuit';
    sky(ctx, w, h, night);
    mountains(ctx, w, h, night);
    stands(ctx, w, h, night);
    pitch(ctx, w, h, night);
    const s = h / 540;
    car(ctx, w * 0.24, h * 0.8, s * 1.25, ['#ff9a4d', '#c2410c'], 'rgba(255,150,60,0.9)', false);
    car(ctx, w * 0.8, h * 0.66, s * 0.85, ['#5aa2ff', '#1d4ed8'], 'rgba(90,160,255,0.9)', true);
    ball(ctx, w * 0.53, h * 0.66, h * 0.055);
    vignette(ctx, w, h);
  }

  /** Canvas de la scène (gardé en cache par taille). */
  function canvas(w, h, variant = 'jour') {
    const key = `${w}x${h}|${variant}`;
    if (cache.has(key)) return cache.get(key);
    const c = document.createElement('canvas');
    c.width = w;
    c.height = h;
    draw(c.getContext('2d'), w, h, variant);
    cache.set(key, c);
    return c;
  }

  root.Scene = { draw, canvas };
})(window);
