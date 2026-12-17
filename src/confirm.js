'use strict';

// Compte à rebours de la fenêtre de confirmation. Le processus principal revient lui-même à l'ancienne
// résolution à la fin du délai : cette fenêtre ne fait qu'afficher et répondre.

(function () {
  const api = window.prisme;
  const fill = document.getElementById('confirmFill');
  const count = document.getElementById('confirmCount');
  const mode = document.getElementById('confirmMode');
  let pending = null;
  let raf = 0;

  document.getElementById('confirmIcon').innerHTML = Icons.svg('resolution');
  document.getElementById('confirmYes').addEventListener('click', () => api.confirmAnswer(true));
  document.getElementById('confirmNo').addEventListener('click', () => api.confirmAnswer(false));
  window.addEventListener('keydown', (event) => {
    if (event.key === 'Enter') api.confirmAnswer(true);
    if (event.key === 'Escape') api.confirmAnswer(false);
  });

  function tick() {
    if (!pending) return;
    const left = Math.max(0, pending.deadline - Date.now());
    fill.style.transform = `scaleX(${left / (pending.seconds * 1000)})`;
    const s = Math.ceil(left / 1000);
    count.textContent = `Retour automatique dans ${s} s`;
    raf = requestAnimationFrame(tick);
  }

  function apply(state) {
    const [a, b] = ThemeColors.accentPair(state.settings.theme);
    document.documentElement.style.setProperty('--accent', a);
    document.documentElement.style.setProperty('--accent-2', b);
    cancelAnimationFrame(raf);
    pending = state.pending;
    if (!pending) return;
    mode.textContent = pending.label;
    tick();
  }

  api.onState(apply);
  api.init().then((result) => apply(result.state));
})();
