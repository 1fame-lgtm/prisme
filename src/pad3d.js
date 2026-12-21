'use strict';

// Manette en 3D (three.js) pour la page « Manette ». Le modèle est construit ici, pièce par pièce
// (aucun fichier 3D) : corps extrudé et biseauté, poignées, sticks qui s'inclinent, gâchettes qui
// s'enfoncent, palettes au dos. Chaque touche s'allume quand on l'appuie, se teinte en rouge quand
// elle est coupée, et se choisit d'un clic. Glisser pour tourner ; « dessous » montre les palettes.

(function () {
  const T = window.THREE;
  const TOP = 0.17; // hauteur de la face du dessus
  const RED = new T.Color('#ff4d5e');
  const PRESS_DEPTH = 0.018;
  const DRAG_YAW = 0.006;
  const DRAG_PITCH = 0.004;
  const MAX_YAW = 0.95;
  const MAX_PITCH = 0.45;
  const SMOOTH = 0.14;
  const FPS_INTERVAL = 1000 / 60;

  // ---------- formes ----------

  // Silhouette vue de dessus, moitié droite (x, y) : y positif = bord du haut (loin du joueur).
  const HALF = [
    { c1: [0.35, 0.52], c2: [0.7, 0.55], end: [0.92, 0.42] },
    { c1: [1.06, 0.34], c2: [1.12, 0.15], end: [1.1, -0.05] },
    { c1: [1.08, -0.3], c2: [1.02, -0.58], end: [0.86, -0.74] },
    { c1: [0.74, -0.84], c2: [0.56, -0.82], end: [0.5, -0.68] },
    { c1: [0.44, -0.52], c2: [0.4, -0.3], end: [0.24, -0.22] },
    { c1: [0.14, -0.17], c2: [0.06, -0.16], end: [0, -0.16] },
  ];
  const START = [0, 0.5];

  function bodyShape() {
    const s = new T.Shape();
    s.moveTo(...START);
    for (const seg of HALF) s.bezierCurveTo(...seg.c1, ...seg.c2, ...seg.end);
    // moitié gauche : les mêmes courbes en miroir, parcourues à l'envers
    const starts = [START, ...HALF.map((seg) => seg.end)];
    for (let i = HALF.length - 1; i >= 0; i--) {
      const seg = HALF[i];
      const from = starts[i];
      s.bezierCurveTo(-seg.c2[0], seg.c2[1], -seg.c1[0], seg.c1[1], -from[0], from[1]);
    }
    return s;
  }

  function roundedRect(w, h, r) {
    const s = new T.Shape();
    const x = -w / 2;
    const y = -h / 2;
    s.moveTo(x + r, y);
    s.lineTo(x + w - r, y);
    s.quadraticCurveTo(x + w, y, x + w, y + r);
    s.lineTo(x + w, y + h - r);
    s.quadraticCurveTo(x + w, y + h, x + w - r, y + h);
    s.lineTo(x + r, y + h);
    s.quadraticCurveTo(x, y + h, x, y + h - r);
    s.lineTo(x, y + r);
    s.quadraticCurveTo(x, y, x + r, y);
    return s;
  }

  // Extrusion couchée : la forme est dessinée vue de dessus, l'épaisseur monte en Y.
  function flatExtrude(shape, depth, bevel, segments = 6) {
    const g = new T.ExtrudeGeometry(shape, { depth, bevelEnabled: true, bevelThickness: bevel, bevelSize: bevel * 0.9, bevelSegments: segments, curveSegments: 32 });
    g.rotateX(-Math.PI / 2);
    g.translate(0, bevel, 0);
    return g;
  }

  function arrowShape() {
    // flèche de croix directionnelle, pointe vers le centre (vers -y)
    const s = new T.Shape();
    const w = 0.042;
    s.moveTo(-w, 0.12);
    s.lineTo(w, 0.12);
    s.lineTo(w, 0.04);
    s.lineTo(0, -0.005);
    s.lineTo(-w, 0.04);
    s.closePath();
    return s;
  }

  // ---------- corps modelé ----------
  // Le corps est une vraie surface : dessus plat (les touches y sont posées), bord arrondi, poignées plus
  // épaisses qui plongent vers le joueur comme sur une DualShock 4. Grille posée sur la silhouette ; les
  // points juste dehors sont ramenés sur le contour, ce qui donne un bord net.

  const BODY = { center: 0.07, top: 0.1, roundTop: 0.11, roundBottom: 0.17, step: 0.012 };

  function smooth(a, b, v) {
    const t = Math.min(1, Math.max(0, (v - a) / (b - a)));
    return t * t * (3 - 2 * t);
  }
  const gripAt = (x, z) => smooth(0.05, 0.7, z) * smooth(0.3, 0.8, Math.abs(x));
  const droopAt = (x, z) => -0.3 * smooth(0.15, 0.88, z) * smooth(0.32, 0.86, Math.abs(x));
  const roundness = (d, r) => {
    const u = 1 - Math.min(d / r, 1);
    return Math.sqrt(Math.max(0, 1 - u * u));
  };
  const bodyTop = (x, z, d = 1) => BODY.center + droopAt(x, z) + BODY.top * (1 - 0.2 * gripAt(x, z)) * roundness(d, BODY.roundTop);
  const bodyBottom = (x, z, d = 1) => BODY.center + droopAt(x, z) - (0.12 + 0.14 * gripAt(x, z)) * roundness(d, BODY.roundBottom);

  // Calculé une fois par fenêtre (≈ 0,2 s), puis recopié à chaque changement de disposition.
  let bodyData = null;

  function bodyGeometry() {
    bodyData ??= buildBody();
    const geo = new T.BufferGeometry();
    // Float32BufferAttribute n'est pas dans notre three.js réduit : on reprend la classe d'une géométrie toute faite.
    const probe = new T.PlaneGeometry(1, 1);
    const Attribute = probe.attributes.position.constructor;
    probe.dispose();
    geo.setAttribute('position', new Attribute(bodyData.pos, 3));
    geo.setAttribute('normal', new Attribute(bodyData.normal, 3));
    geo.setIndex(bodyData.index);
    return geo;
  }

  function buildBody() {
    const pts = bodyShape().getSpacedPoints(360);
    if (pts[0].distanceTo(pts.at(-1)) < 1e-6) pts.pop();
    const n = pts.length;
    const ox = new Float64Array(n);
    const oz = new Float64Array(n);
    let minX = Infinity, maxX = -Infinity, minZ = Infinity, maxZ = -Infinity;
    pts.forEach((p, j) => {
      ox[j] = p.x;
      oz[j] = -p.y;
      minX = Math.min(minX, ox[j]); maxX = Math.max(maxX, ox[j]); minZ = Math.min(minZ, oz[j]); maxZ = Math.max(maxZ, oz[j]);
    });
    const step = BODY.step;
    const x0 = minX - step;
    const z0 = minZ - step;
    const nx = Math.ceil((maxX - minX) / step) + 3;
    const nz = Math.ceil((maxZ - minZ) / step) + 3;
    const count = nx * nz;

    // dedans / dehors : une ligne à la fois, par les points où elle croise le contour
    const inside = new Uint8Array(count);
    for (let k = 0; k < nz; k++) {
      const z = z0 + k * step;
      const cross = [];
      for (let j = 0, prev = n - 1; j < n; prev = j++) {
        if ((oz[prev] > z) !== (oz[j] > z)) cross.push(ox[prev] + ((z - oz[prev]) * (ox[j] - ox[prev])) / (oz[j] - oz[prev]));
      }
      cross.sort((a, b) => a - b);
      let c = 0;
      for (let i = 0; i < nx; i++) {
        const x = x0 + i * step;
        while (c < cross.length && cross[c] < x) c++;
        inside[k * nx + i] = c % 2;
      }
    }

    // distance au contour, seulement près du bord (segments rangés par cases)
    const cell = BODY.roundBottom + 0.01;
    const cols = Math.ceil((maxX - minX + 4 * step) / cell) + 1;
    const rows = Math.ceil((maxZ - minZ + 4 * step) / cell) + 1;
    const buckets = Array.from({ length: cols * rows }, () => []);
    const cellOf = (x, z) => [Math.floor((x - x0 + step) / cell), Math.floor((z - z0 + step) / cell)];
    for (let j = 0, prev = n - 1; j < n; prev = j++) {
      const [c1, r1] = cellOf(Math.min(ox[prev], ox[j]), Math.min(oz[prev], oz[j]));
      const [c2, r2] = cellOf(Math.max(ox[prev], ox[j]), Math.max(oz[prev], oz[j]));
      for (let r = r1; r <= r2; r++) for (let c = c1; c <= c2; c++) buckets[r * cols + c].push(prev);
    }
    const dist = new Float32Array(count).fill(cell);
    const nearX = new Float32Array(count);
    const nearZ = new Float32Array(count);
    const near = (g) => {
      const x = x0 + (g % nx) * step;
      const z = z0 + Math.floor(g / nx) * step;
      const [c0, r0] = cellOf(x, z);
      let best = cell * cell;
      for (let r = Math.max(0, r0 - 1); r <= Math.min(rows - 1, r0 + 1); r++) {
        for (let c = Math.max(0, c0 - 1); c <= Math.min(cols - 1, c0 + 1); c++) {
          for (const a of buckets[r * cols + c]) {
            const b = (a + 1) % n;
            const dx = ox[b] - ox[a], dz = oz[b] - oz[a];
            const t = Math.min(1, Math.max(0, ((x - ox[a]) * dx + (z - oz[a]) * dz) / (dx * dx + dz * dz || 1)));
            const qx = ox[a] + t * dx, qz = oz[a] + t * dz;
            const d2 = (x - qx) * (x - qx) + (z - qz) * (z - qz);
            if (d2 < best) { best = d2; nearX[g] = qx; nearZ[g] = qz; }
          }
        }
      }
      dist[g] = Math.sqrt(best);
    };
    for (let g = 0; g < count; g++) {
      if (inside[g]) { near(g); continue; }
      const i = g % nx, k = Math.floor(g / nx);
      let touches = false;
      for (let dk = -1; dk <= 1 && !touches; dk++) {
        for (let di = -1; di <= 1; di++) {
          const ii = i + di, kk = k + dk;
          if (ii >= 0 && kk >= 0 && ii < nx && kk < nz && inside[kk * nx + ii]) { touches = true; break; }
        }
      }
      if (touches) near(g);
    }

    const pos = [];
    const top = new Int32Array(count).fill(-1);
    const bottom = new Int32Array(count).fill(-1);
    const rim = new Int32Array(count).fill(-1);
    const vertex = (g, up) => {
      if (!inside[g]) {
        if (rim[g] < 0) {
          rim[g] = pos.length / 3;
          pos.push(nearX[g], BODY.center + droopAt(nearX[g], nearZ[g]), nearZ[g]);
        }
        return rim[g];
      }
      const list = up ? top : bottom;
      if (list[g] < 0) {
        const x = x0 + (g % nx) * step;
        const z = z0 + Math.floor(g / nx) * step;
        list[g] = pos.length / 3;
        pos.push(x, up ? bodyTop(x, z, dist[g]) : bodyBottom(x, z, dist[g]), z);
      }
      return list[g];
    };
    // Un triangle replié au bord (vu de dessus il est à l'envers) est laissé de côté.
    const index = [];
    const tri = (a, b, c, up) => {
      const ux = pos[b * 3] - pos[a * 3], uz = pos[b * 3 + 2] - pos[a * 3 + 2];
      const vx = pos[c * 3] - pos[a * 3], vz = pos[c * 3 + 2] - pos[a * 3 + 2];
      const ny = uz * vx - ux * vz;
      if (up ? ny > 1e-12 : ny < -1e-12) index.push(a, b, c);
    };
    for (let k = 0; k < nz - 1; k++) {
      for (let i = 0; i < nx - 1; i++) {
        const a = k * nx + i, b = a + 1, c = a + nx + 1, d = a + nx;
        if (!(inside[a] || inside[b] || inside[c] || inside[d])) continue;
        const [ta, tb, tc, td] = [a, b, c, d].map((g) => vertex(g, true));
        tri(ta, tc, tb, true);
        tri(ta, td, tc, true);
        const [ba, bb, bc, bd] = [a, b, c, d].map((g) => vertex(g, false));
        tri(ba, bb, bc, false);
        tri(ba, bc, bd, false);
      }
    }
    const geo = new T.BufferGeometry();
    const probe = new T.PlaneGeometry(1, 1);
    const Attribute = probe.attributes.position.constructor;
    probe.dispose();
    geo.setAttribute('position', new Attribute(pos, 3));
    geo.setIndex(index);
    geo.computeVertexNormals();
    const data = { pos: Float32Array.from(pos), normal: Float32Array.from(geo.attributes.normal.array), index: Array.from(index) };
    geo.dispose();
    return data;
  }

  // ---------- textures ----------

  const SYMBOL_COLORS = { triangle: '#5fe0c0', circle: '#ff6f86', cross: '#8fb1ff', square: '#f59ad9', A: '#7ad97a', B: '#ff7070', X: '#70a8ff', Y: '#ffd36b' };

  function symbolTexture(kind) {
    const c = document.createElement('canvas');
    c.width = 128;
    c.height = 128;
    const g = c.getContext('2d');
    g.strokeStyle = SYMBOL_COLORS[kind] ?? '#f4f6fb';
    g.fillStyle = SYMBOL_COLORS[kind] ?? '#f4f6fb';
    g.lineWidth = 9;
    g.lineCap = 'round';
    g.lineJoin = 'round';
    g.beginPath();
    if (kind === 'triangle') {
      g.moveTo(64, 30); g.lineTo(98, 90); g.lineTo(30, 90); g.closePath(); g.stroke();
    } else if (kind === 'circle') {
      g.arc(64, 64, 32, 0, Math.PI * 2); g.stroke();
    } else if (kind === 'cross') {
      g.moveTo(36, 36); g.lineTo(92, 92); g.moveTo(92, 36); g.lineTo(36, 92); g.stroke();
    } else if (kind === 'square') {
      g.rect(36, 36, 56, 56); g.stroke();
    } else {
      g.font = '600 76px "Segoe UI", system-ui, sans-serif';
      g.textAlign = 'center';
      g.textBaseline = 'middle';
      g.fillText(kind, 64, 68);
    }
    const t = new T.CanvasTexture(c);
    t.colorSpace = T.SRGBColorSpace;
    t.anisotropy = 4;
    return t;
  }

  function grilleTexture() {
    const c = document.createElement('canvas');
    c.width = 128;
    c.height = 48;
    const g = c.getContext('2d');
    g.fillStyle = 'rgba(0, 0, 0, 0.75)';
    for (let row = 0; row < 3; row++) {
      for (let col = 0; col < 9 - (row % 2); col++) {
        g.beginPath();
        g.arc(16 + col * 12 + (row % 2) * 6, 10 + row * 14, 3.4, 0, Math.PI * 2);
        g.fill();
      }
    }
    const t = new T.CanvasTexture(c);
    t.anisotropy = 4;
    return t;
  }

  function shadowTexture() {
    const c = document.createElement('canvas');
    c.width = 256;
    c.height = 256;
    const g = c.getContext('2d');
    const grad = g.createRadialGradient(128, 128, 10, 128, 128, 128);
    grad.addColorStop(0, 'rgba(0,0,0,0.55)');
    grad.addColorStop(0.6, 'rgba(0,0,0,0.18)');
    grad.addColorStop(1, 'rgba(0,0,0,0)');
    g.fillStyle = grad;
    g.fillRect(0, 0, 256, 256);
    return new T.CanvasTexture(c);
  }

  // Studio pour les reflets : une boîte sombre avec des panneaux lumineux, réduite en carte d'environnement.
  function studioEnvironment(renderer) {
    const scene = new T.Scene();
    const room = new T.Mesh(new T.BoxGeometry(12, 8, 12), new T.MeshBasicMaterial({ color: 0x15171d, side: T.BackSide }));
    scene.add(room);
    const panel = (w, h, color, x, y, z, rx, ry) => {
      const m = new T.Mesh(new T.PlaneGeometry(w, h), new T.MeshBasicMaterial({ color, side: T.DoubleSide }));
      m.position.set(x, y, z);
      m.rotation.set(rx, ry, 0);
      scene.add(m);
    };
    panel(6, 3, 0xffffff, 0, 3.9, 0, Math.PI / 2, 0);
    panel(1.2, 5, 0xdfe2ea, -5.9, 1, 0, 0, Math.PI / 2);
    panel(1.2, 5, 0xffd9c4, 5.9, 1, 0, 0, -Math.PI / 2);
    panel(5, 1, 0x8a90a8, 0, 1, -5.9, 0, 0);
    const pmrem = new T.PMREMGenerator(renderer);
    const env = pmrem.fromScene(scene, 0.04).texture;
    pmrem.dispose();
    return env;
  }

  // ---------- matières ----------

  const bodyMaterial = () => new T.MeshPhysicalMaterial({ color: 0x1b1d22, roughness: 0.52, metalness: 0.02, clearcoat: 0.35, clearcoatRoughness: 0.45 });
  const wellMaterial = () => new T.MeshPhysicalMaterial({ color: 0x121317, roughness: 0.7, metalness: 0, polygonOffset: true, polygonOffsetFactor: -1 });
  const buttonMaterial = () => new T.MeshPhysicalMaterial({ color: 0x202227, roughness: 0.32, metalness: 0.1, clearcoat: 0.9, clearcoatRoughness: 0.18 });
  const rubberMaterial = () => new T.MeshPhysicalMaterial({ color: 0x17191f, roughness: 0.8, metalness: 0, side: T.DoubleSide });
  const glossMaterial = () => new T.MeshPhysicalMaterial({ color: 0x20242e, roughness: 0.22, metalness: 0.15, clearcoat: 1, clearcoatRoughness: 0.08 });

  // ---------- construction du modèle ----------

  const LAYOUTS = {
    ps: {
      dpad: [-0.66, -0.1], face: [0.66, -0.1], stickL: [-0.3, 0.24], stickR: [0.3, 0.24],
      select: [-0.42, -0.36], start: [0.42, -0.36], home: [0, 0.04], touchpad: true,
      symbols: { triangle: 'triangle', circle: 'circle', cross: 'cross', square: 'square' },
    },
    xbox: {
      dpad: [-0.3, 0.24], face: [0.66, -0.1], stickL: [-0.66, -0.1], stickR: [0.3, 0.24],
      select: [-0.17, -0.14], start: [0.17, -0.14], home: [0, -0.36], touchpad: false,
      symbols: { triangle: 'Y', circle: 'B', cross: 'A', square: 'X' },
    },
  };

  // Palettes au dos (sous les poignées) : x, z, angle
  const PADDLE_SPOTS = { p1: [-0.82, 0.3, 0.12], p2: [-0.55, 0.26, 0.05], p3: [0.55, 0.26, -0.05], p4: [0.82, 0.3, -0.12] };

  class Pad3D {
    constructor(container) {
      this.container = container;
      this.canvas = document.createElement('canvas');
      this.canvas.className = 'pad3d-canvas';
      this.canvas.pad3d = this; // pour les captures de test
      container.append(this.canvas);
      this.tip = document.createElement('div');
      this.tip.className = 'pad3d-tip';
      container.append(this.tip);

      this.renderer = new T.WebGLRenderer({ canvas: this.canvas, antialias: true, alpha: true, powerPreference: 'low-power' });
      this.renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2));
      this.renderer.toneMapping = T.ACESFilmicToneMapping;
      this.renderer.toneMappingExposure = 1.05;
      this.renderer.outputColorSpace = T.SRGBColorSpace;

      this.scene = new T.Scene();
      this.scene.environment = studioEnvironment(this.renderer);
      this.camera = new T.PerspectiveCamera(30, 1.6, 0.1, 50);

      const key = new T.DirectionalLight(0xffffff, 1.5);
      key.position.set(-2, 4, 3);
      this.scene.add(key);
      this.rim = new T.DirectionalLight(0x7c8cff, 0.45);
      this.rim.position.set(0, 0.25, -3);
      this.scene.add(this.rim);
      this.scene.add(new T.HemisphereLight(0xffffff, 0x101014, 0.3));

      const shadow = new T.Mesh(new T.PlaneGeometry(3.2, 2.2), new T.MeshBasicMaterial({ map: shadowTexture(), transparent: true, depthWrite: false }));
      shadow.rotation.x = -Math.PI / 2;
      shadow.position.set(0, -0.41, 0.14);
      this.scene.add(shadow);
      this.shadow = shadow;

      this.root = new T.Group();
      this.scene.add(this.root);

      this.accent = new T.Color('#7c8cff');
      this.layout = null;
      this.buttons = new Map(); // id -> { group, materials, base, kind }
      this.pickables = [];
      this.sticks = {};
      this.triggers = {};
      this.paddleMap = {}; // p1 -> id de touche
      this.disabled = new Set();
      this.selected = null;
      this.learning = null;
      this.hover = null;
      this.state = null;
      this.view = 'front';
      this.yaw = 0;
      this.pitch = 0;
      this.dragYaw = 0;
      this.dragPitch = 0;
      this.running = false;
      this.lastFrame = 0;
      this.onPick = () => {};
      this.startTime = performance.now();

      this.#bindPointer();
      this.resizeObserver = new ResizeObserver(() => this.resize());
      this.resizeObserver.observe(container);
      this.setLayout('ps');
    }

    // ---------- modèle ----------

    setLayout(layout) {
      if (this.layout === layout) return;
      this.layout = layout;
      for (const child of [...this.root.children]) {
        this.root.remove(child);
        child.traverse((o) => {
          o.geometry?.dispose();
          if (o.material) for (const m of [].concat(o.material)) { m.map?.dispose(); m.dispose(); }
        });
      }
      this.buttons.clear();
      this.pickables = [];
      this.#build(LAYOUTS[layout] ?? LAYOUTS.ps);
      this.#paint();
    }

    #register(id, group, materials, kind = 'button') {
      group.userData.base = group.position.clone();
      this.buttons.set(id, { group, materials, kind, emissive: 0 });
      group.traverse((o) => {
        if (o.isMesh) {
          o.userData.id = id;
          this.pickables.push(o);
        }
      });
      this.root.add(group);
    }

    #build(L) {
      // Corps d'une seule pièce (poignées comprises)
      this.root.add(new T.Mesh(bodyGeometry(), bodyMaterial()));

      // Cuvettes autour de la croix et des touches de façade, grille du haut-parleur
      for (const [[x, z], r] of [[L.dpad, 0.21], [L.face, 0.25]]) {
        const well = new T.Mesh(new T.CircleGeometry(r, 64), wellMaterial());
        well.rotation.x = -Math.PI / 2;
        well.position.set(x, TOP + 0.0006, z);
        this.root.add(well);
      }
      if (L.touchpad) {
        const grille = new T.Mesh(new T.PlaneGeometry(0.16, 0.06), new T.MeshBasicMaterial({ map: grilleTexture(), transparent: true, depthWrite: false }));
        grille.rotation.x = -Math.PI / 2;
        grille.position.set(0, TOP + 0.001, 0.2);
        this.root.add(grille);
      }

      // Bande lumineuse (couleur d'accent)
      this.lightMaterials = [];
      const glow = () => {
        const m = new T.MeshStandardMaterial({ color: 0x000000, emissive: this.accent.clone(), emissiveIntensity: 2.2, roughness: 0.4 });
        this.lightMaterials.push(m);
        return m;
      };
      if (L.touchpad) {
        const bar = new T.Mesh(new T.BoxGeometry(0.5, 0.03, 0.02), glow());
        bar.position.set(0, BODY.center, -0.505);
        this.root.add(bar);
      } else {
        const ring = new T.Mesh(new T.TorusGeometry(0.085, 0.008, 12, 48), glow());
        ring.rotation.x = Math.PI / 2;
        ring.position.set(L.home[0], TOP + 0.012, L.home[1]);
        this.root.add(ring);
      }

      // Pavé tactile
      if (L.touchpad) {
        const mat = glossMaterial();
        const pad = new T.Group();
        pad.add(new T.Mesh(flatExtrude(roundedRect(0.62, 0.32, 0.06), 0.01, 0.012, 4), mat));
        pad.position.set(0, TOP - 0.004, -0.24);
        this.#register('touchpad', pad, [mat]);
        const strip = new T.Mesh(new T.BoxGeometry(0.46, 0.008, 0.012), glow());
        strip.position.set(0, TOP + 0.03, -0.392);
        this.root.add(strip);
      }

      // Croix directionnelle
      const dirs = { up: 0, right: -Math.PI / 2, down: Math.PI, left: Math.PI / 2 };
      for (const [id, angle] of Object.entries(dirs)) {
        const mat = buttonMaterial();
        const g = new T.Group();
        const m = new T.Mesh(flatExtrude(arrowShape(), 0.02, 0.01, 3), mat);
        m.rotation.y = angle;
        g.add(m);
        g.position.set(L.dpad[0], TOP - 0.005, L.dpad[1]);
        this.#register(id, g, [mat]);
      }

      // Touches de façade avec leur symbole
      const facePos = { triangle: [0, -0.15], cross: [0, 0.15], square: [-0.15, 0], circle: [0.15, 0] };
      for (const [id, [dx, dz]] of Object.entries(facePos)) {
        const mat = buttonMaterial();
        const g = new T.Group();
        const cap = new T.Mesh(new T.CylinderGeometry(0.072, 0.076, 0.05, 40), mat);
        cap.position.y = 0.022;
        g.add(cap);
        const label = new T.Mesh(new T.CircleGeometry(0.058, 40), new T.MeshBasicMaterial({ map: symbolTexture(L.symbols[id]), transparent: true, depthWrite: false }));
        label.rotation.x = -Math.PI / 2;
        label.position.y = 0.0485;
        g.add(label);
        g.position.set(L.face[0] + dx, TOP - 0.005, L.face[1] + dz);
        this.#register(id, g, [mat]);
      }

      // Petites touches
      const pill = (id, [x, z], angle) => {
        const mat = buttonMaterial();
        const g = new T.Group();
        const m = new T.Mesh(new T.CapsuleGeometry(0.022, 0.055, 6, 16), mat);
        m.rotation.z = Math.PI / 2;
        m.rotation.y = angle;
        m.position.y = 0.012;
        g.add(m);
        g.position.set(x, TOP, z);
        this.#register(id, g, [mat]);
      };
      pill('share', L.select, L.touchpad ? -0.5 : 0);
      pill('options', L.start, L.touchpad ? 0.5 : 0);
      {
        const mat = glossMaterial();
        const g = new T.Group();
        const m = new T.Mesh(new T.CylinderGeometry(0.048, 0.05, 0.03, 36), mat);
        m.position.y = 0.012;
        g.add(m);
        g.position.set(L.home[0], TOP, L.home[1]);
        this.#register('ps', g, [mat]);
      }

      // Sticks : socle, tige, chapeau creusé avec bord strié ; inclinés par les axes
      for (const [side, pos, clickId] of [['l', L.stickL, 'l3'], ['r', L.stickR, 'r3']]) {
        const socket = new T.Mesh(new T.TorusGeometry(0.125, 0.02, 14, 48), rubberMaterial());
        socket.rotation.x = Math.PI / 2;
        socket.position.set(pos[0], TOP + 0.004, pos[1]);
        this.root.add(socket);
        const pivot = new T.Group();
        pivot.position.set(pos[0], TOP - 0.02, pos[1]);
        const mat = rubberMaterial();
        const shaft = new T.Mesh(new T.CylinderGeometry(0.035, 0.04, 0.1, 20), mat);
        shaft.position.y = 0.05;
        pivot.add(shaft);
        const profile = [[0, 0.075], [0.05, 0.07], [0.085, 0.082], [0.106, 0.09], [0.116, 0.075], [0.112, 0.03], [0.09, 0.0]].map(([r, y]) => new T.Vector2(r, y));
        const cap = new T.Mesh(new T.LatheGeometry(profile, 48), mat);
        cap.position.y = 0.08;
        pivot.add(cap);
        const base = new T.Mesh(new T.CircleGeometry(0.09, 40), mat);
        base.rotation.x = Math.PI / 2;
        base.position.y = 0.08;
        pivot.add(base);
        const ribs = new T.Mesh(new T.TorusGeometry(0.11, 0.009, 10, 48), mat);
        ribs.rotation.x = Math.PI / 2;
        ribs.position.y = 0.168;
        pivot.add(ribs);
        this.sticks[side] = pivot;
        this.#register(clickId, pivot, [mat], 'stick');
      }

      // Gâchettes hautes (L1/R1) et gâchettes analogiques (L2/R2)
      for (const side of [-1, 1]) {
        const bumperMat = buttonMaterial();
        const bumper = new T.Group();
        const b = new T.Mesh(flatExtrude(roundedRect(0.4, 0.1, 0.045), 0.03, 0.02, 4), bumperMat);
        b.rotation.y = side * 0.08;
        bumper.add(b);
        bumper.position.set(side * 0.7, 0.05, -0.5);
        this.#register(side < 0 ? 'l1' : 'r1', bumper, [bumperMat]);

        const trigMat = buttonMaterial();
        const pivot = new T.Group();
        pivot.position.set(side * 0.72, 0.02, -0.48);
        const t = new T.Mesh(flatExtrude(roundedRect(0.32, 0.2, 0.07), 0.05, 0.025, 5), trigMat);
        t.position.set(0, -0.06, -0.1);
        t.rotation.x = 0.55;
        pivot.add(t);
        this.triggers[side < 0 ? 'l2' : 'r2'] = pivot;
        this.#register(side < 0 ? 'l2' : 'r2', pivot, [trigMat], 'trigger');
      }

      // Palettes au dos
      for (const [id, [x, z, angle]] of Object.entries(PADDLE_SPOTS)) {
        const mat = glossMaterial();
        const g = new T.Group();
        const m = new T.Mesh(flatExtrude(roundedRect(0.085, 0.34, 0.04), 0.012, 0.01, 3), mat);
        m.rotation.y = angle;
        g.add(m);
        g.position.set(x, bodyBottom(x, z) - 0.004, z);
        g.rotation.x = Math.PI; // face vers le bas
        this.#register(id, g, [mat], 'paddle');
      }
    }

    // ---------- état ----------

    setAccent(hex) {
      this.accent.set(hex);
      this.rim.color.set(hex);
      for (const m of this.lightMaterials ?? []) m.emissive.copy(this.accent);
      this.#paint();
    }

    setDisabled(ids) {
      this.disabled = new Set(ids);
      this.#paint();
    }

    setPaddles(map) {
      this.paddleMap = { ...map };
      this.#paint();
    }

    setSelected(id) {
      this.selected = id;
      this.#paint();
    }

    setLearning(paddle) {
      this.learning = paddle;
    }

    setView(view) {
      this.view = view;
      this.dragYaw = 0;
      this.dragPitch = 0;
    }

    update(state) {
      this.state = state;
      this.#paint();
    }

    #pressed(id) {
      const s = this.state;
      if (!s) return false;
      if (id.startsWith('p') && this.paddleMap[id]) return (s.mask & PadButtons.BIT[this.paddleMap[id]]) !== 0;
      const bit = PadButtons.BIT[id];
      return bit ? (s.mask & bit) !== 0 : false;
    }

    #isOff(id) {
      if (this.disabled.has(id)) return true;
      return id.startsWith('p') && Boolean(this.paddleMap[id]) && this.disabled.has(this.paddleMap[id]);
    }

    #paint() {
      for (const [id, b] of this.buttons) {
        const pressed = this.#pressed(id);
        const off = this.#isOff(id);
        b.pressed = pressed;
        let color = null;
        let intensity = 0;
        if (off) { color = RED; intensity = pressed ? 0.9 : 0.42; }
        if (pressed && !off) { color = this.accent; intensity = 1.1; }
        if (!pressed && !off && (this.selected === id || this.hover === id)) { color = this.accent; intensity = this.selected === id ? 0.5 : 0.25; }
        for (const m of b.materials) {
          if (color) m.emissive.copy(color);
          m.emissiveIntensity = intensity;
          if (!color) m.emissive.setRGB(0, 0, 0);
        }
        if (b.kind === 'button' || b.kind === 'paddle') {
          const base = b.group.userData.base;
          b.group.position.y = base.y - (pressed ? PRESS_DEPTH * (b.kind === 'paddle' ? -1 : 1) : 0);
        }
      }
      const s = this.state;
      const axis = (v) => (v - 127.5) / 127.5;
      if (this.sticks.l) {
        const lx = s ? axis(s.lx) : 0;
        const ly = s ? axis(s.ly) : 0;
        const rx = s ? axis(s.rx) : 0;
        const ry = s ? axis(s.ry) : 0;
        this.sticks.l.rotation.set(ly * 0.38, 0, -lx * 0.38);
        this.sticks.r.rotation.set(ry * 0.38, 0, -rx * 0.38);
        const baseL = this.sticks.l.userData.base;
        const baseR = this.sticks.r.userData.base;
        this.sticks.l.position.y = baseL.y - (this.buttons.get('l3').pressed ? PRESS_DEPTH : 0);
        this.sticks.r.position.y = baseR.y - (this.buttons.get('r3').pressed ? PRESS_DEPTH : 0);
      }
      if (this.triggers.l2) {
        this.triggers.l2.rotation.x = -(s ? s.l2 / 255 : 0) * 0.45;
        this.triggers.r2.rotation.x = -(s ? s.r2 / 255 : 0) * 0.45;
      }
    }

    // ---------- souris ----------

    #bindPointer() {
      const ray = new T.Raycaster();
      const point = new T.Vector2();
      let drag = null;
      const pick = (event) => {
        const rect = this.canvas.getBoundingClientRect();
        point.set(((event.clientX - rect.left) / rect.width) * 2 - 1, -((event.clientY - rect.top) / rect.height) * 2 + 1);
        ray.setFromCamera(point, this.camera);
        const hit = ray.intersectObjects(this.pickables, false)[0];
        return hit ? hit.object.userData.id : null;
      };
      this.canvas.addEventListener('pointerdown', (event) => {
        drag = { x: event.clientX, y: event.clientY, moved: false, yaw: this.dragYaw, pitch: this.dragPitch };
        this.canvas.setPointerCapture(event.pointerId);
      });
      this.canvas.addEventListener('pointermove', (event) => {
        if (drag) {
          const dx = event.clientX - drag.x;
          const dy = event.clientY - drag.y;
          if (Math.abs(dx) + Math.abs(dy) > 4) drag.moved = true;
          this.dragYaw = Math.max(-MAX_YAW, Math.min(MAX_YAW, drag.yaw + dx * DRAG_YAW));
          this.dragPitch = Math.max(-MAX_PITCH, Math.min(MAX_PITCH, drag.pitch + dy * DRAG_PITCH));
          return;
        }
        const id = pick(event);
        if (id !== this.hover) {
          this.hover = id;
          this.canvas.style.cursor = id ? 'pointer' : 'grab';
          this.#paint();
        }
        this.#placeTip(event, id);
      });
      this.canvas.addEventListener('pointerleave', () => {
        this.hover = null;
        this.tip.classList.remove('show');
        this.#paint();
      });
      this.canvas.addEventListener('pointerup', (event) => {
        const wasDrag = drag?.moved;
        drag = null;
        if (wasDrag) return;
        const id = pick(event);
        if (id) this.onPick(id);
      });
      this.canvas.addEventListener('dblclick', () => {
        this.dragYaw = 0;
        this.dragPitch = 0;
      });
    }

    #placeTip(event, id) {
      if (!id) {
        this.tip.classList.remove('show');
        return;
      }
      const label = id.startsWith('p') && this.paddleMap[id]
        ? `${PadButtons.label(id)} · envoie ${PadButtons.label(this.paddleMap[id], this.layout)}`
        : PadButtons.label(id, this.layout);
      this.tip.textContent = this.#isOff(id) ? `${label} · coupée` : label;
      const rect = this.container.getBoundingClientRect();
      const x = Math.min(rect.width - 12, Math.max(12, event.clientX - rect.left));
      const y = Math.max(16, event.clientY - rect.top - 18);
      this.tip.style.transform = `translate(${Math.round(x)}px, ${Math.round(y)}px) translate(-50%, -100%)`;
      this.tip.classList.add('show');
    }

    // ---------- rendu ----------

    resize() {
      const { width, height } = this.container.getBoundingClientRect();
      if (width < 10 || height < 10) return;
      this.renderer.setSize(width, height, false);
      this.camera.aspect = width / height;
      // recule la caméra pour que la manette entre en largeur comme en hauteur
      const vfov = T.MathUtils.degToRad(this.camera.fov);
      const fitH = 1.15 / Math.tan(vfov / 2);
      const fitW = 1.45 / (Math.tan(vfov / 2) * this.camera.aspect);
      const distance = Math.max(fitH, fitW) * 1.06;
      this.camera.position.set(0, distance * 0.62, distance * 0.79);
      this.camera.lookAt(0, -0.04, 0.06);
      this.camera.updateProjectionMatrix();
      this.#render(performance.now());
    }

    /** Rend tout : mémoire de la carte graphique, textures, modèle et canvas. */
    dispose() {
      this.running = false;
      this.resizeObserver.disconnect();
      this.scene.traverse((o) => {
        o.geometry?.dispose();
        if (o.material) for (const m of [].concat(o.material)) { m.map?.dispose(); m.dispose(); }
      });
      this.scene.environment?.dispose();
      this.renderer.dispose();
      this.renderer.forceContextLoss();
      this.canvas.remove();
      this.tip.remove();
    }

    start() {
      if (this.running) return;
      this.running = true;
      const loop = (now) => {
        if (!this.running) return;
        requestAnimationFrame(loop);
        if (now - this.lastFrame < FPS_INTERVAL - 2) return;
        this.lastFrame = now;
        this.#render(now);
      };
      requestAnimationFrame(loop);
    }

    stop() {
      this.running = false;
    }

    #render(now) {
      const t = (now - this.startTime) / 1000;
      const idle = document.documentElement.classList.contains('no-motion') ? 0 : 1;
      const targetPitch = (this.view === 'back' ? Math.PI * 0.96 : 0) + this.dragPitch;
      const targetYaw = this.dragYaw + Math.sin(t * 0.5) * 0.06 * idle;
      this.pitch += (targetPitch - this.pitch) * SMOOTH;
      this.yaw += (targetYaw - this.yaw) * SMOOTH;
      this.root.rotation.set(this.pitch, this.yaw, 0);
      this.root.position.y = Math.sin(t * 1.3) * 0.018 * idle;
      this.shadow.material.opacity = 0.9 - Math.abs(Math.sin(this.pitch)) * 0.5;
      // le bouton choisi « respire » doucement
      const sel = this.selected && this.buttons.get(this.selected);
      if (sel && !sel.pressed && !this.#isOff(this.selected)) for (const m of sel.materials) m.emissiveIntensity = 0.35 + Math.sin(t * 3.2) * 0.18;
      this.renderer.render(this.scene, this.camera);
    }
  }

  window.Pad3D = Pad3D;
})();
