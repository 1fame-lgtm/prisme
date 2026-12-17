'use strict';

// Fenêtre posée sur le jeu : le viseur, ou un widget HUD. Elle ne prend jamais le focus ni les clics
// (sauf en mode « Déplacer les HUD »).

(function () {
  const kind = new URLSearchParams(location.search).get('kind');
  const wrap = document.getElementById('wrap');
  let widget = null;
  let last = {};

  function drawCrosshair(c) {
    let canvas = document.getElementById('crosshair');
    if (!canvas) {
      canvas = document.createElement('canvas');
      canvas.id = 'crosshair';
      document.body.append(canvas);
      wrap.remove();
    }
    const dpr = window.devicePixelRatio || 1;
    canvas.width = Math.round(window.innerWidth * dpr);
    canvas.height = Math.round(window.innerHeight * dpr);
    const ctx = canvas.getContext('2d');
    ctx.clearRect(0, 0, canvas.width, canvas.height);
    Crosshair.draw(ctx, c, canvas.width / 2, canvas.height / 2, 1);
  }

  function reportSize() {
    const rect = wrap.getBoundingClientRect();
    window.overlay.reportSize(Math.ceil(rect.width), Math.ceil(rect.height));
  }

  function ensureWidget() {
    if (widget) return;
    const root = document.createElement('div');
    wrap.append(root);
    widget = Widgets[kind](root);
    new ResizeObserver(reportSize).observe(wrap);
    // Poignée de taille : glisser vers le bas à droite agrandit.
    const handle = root.querySelector('.w-handle');
    handle.addEventListener('pointerdown', (event) => {
      handle.setPointerCapture(event.pointerId);
      const startX = event.screenX;
      const startScale = last.cfg.scale;
      const width = wrap.getBoundingClientRect().width / startScale;
      const move = (e) => window.overlay.setScale(startScale + (e.screenX - startX) / width);
      handle.addEventListener('pointermove', move);
      handle.addEventListener('pointerup', () => handle.removeEventListener('pointermove', move), { once: true });
    });
  }

  window.overlay.onData((data) => {
    if (kind === 'crosshair') {
      if (data.crosshair) {
        last.crosshair = data.crosshair;
        drawCrosshair(data.crosshair);
      }
      return;
    }
    if (data.input) {
      widget?.input(data.input);
      return;
    }
    last = { ...last, ...data };
    document.body.classList.toggle('editing', Boolean(data.editing));
    ensureWidget();
    if (kind === 'perf') widget.update(data.cfg, data.theme, data.stats);
    else if (kind === 'music') widget.update(data.cfg, data.theme, data.media);
    else widget.update(data.cfg, data.theme, data.labels);
  });

  window.addEventListener('resize', () => {
    if (kind === 'crosshair' && last.crosshair) drawCrosshair(last.crosshair);
  });
  window.overlay.ready();
})();
