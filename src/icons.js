'use strict';

// Icônes maison, traits fins blancs (24 x 24). Aucune icône emoji dans l'appli.

(function (root) {
  const PATHS = {
    couleurs: '<circle cx="12" cy="12" r="8.5"/><path d="M12 3.5a8.5 8.5 0 0 0 0 17c1.2 0 1.7-.8 1.7-1.6 0-1.2-1-1.5-1-2.6 0-.9.7-1.5 1.6-1.5h2.2c2.2 0 3.9-1.6 3.9-3.8"/><circle cx="7.8" cy="11" r="1.1"/><circle cx="10.6" cy="7.4" r="1.1"/><circle cx="15" cy="7.6" r="1.1"/>',
    resolution: '<rect x="3" y="5" width="18" height="12" rx="2"/><path d="M9 21h6M12 17v4M7.5 11h9M7.5 11l2-2M7.5 11l2 2M16.5 11l-2-2M16.5 11l-2 2"/>',
    viseur: '<circle cx="12" cy="12" r="7"/><path d="M12 2.5v4M12 17.5v4M2.5 12h4M17.5 12h4"/><circle cx="12" cy="12" r="1" fill="currentColor"/>',
    hud: '<path d="M4.5 16.5a8 8 0 1 1 15 0"/><path d="M12 12.5l3.5-4"/><circle cx="12" cy="13" r="1.4"/><path d="M7 20h10"/>',
    jeux: '<path d="M7.5 8h9a4 4 0 0 1 3.9 4.9l-.8 3.6a2.3 2.3 0 0 1-4 .9L14 16h-4l-1.6 1.4a2.3 2.3 0 0 1-4-.9l-.8-3.6A4 4 0 0 1 7.5 8z"/><path d="M8 11v3M6.5 12.5h3"/><circle cx="15.5" cy="11.5" r=".6" fill="currentColor"/><circle cx="17" cy="13.5" r=".6" fill="currentColor"/>',
    boost: '<path d="M13 2.8L5.5 13.3h5.6L10 21.2l7.6-10.6H12z"/>',
    optimiseur: '<path d="M4 7h10M18 7h2M4 17h4M12 17h8"/><circle cx="16" cy="7" r="2"/><circle cx="10" cy="17" r="2"/><path d="M4 12h3M11 12h9"/><circle cx="9" cy="12" r="2"/>',
    theme: '<path d="M12 3.2c3.7 4.2 6 7.3 6 10.3a6 6 0 0 1-12 0c0-3 2.3-6.1 6-10.3z"/><path d="M9.2 14.5a2.8 2.8 0 0 0 2.8 2.8"/>',
    reglages: '<circle cx="12" cy="12" r="3"/><path d="M19.4 13.5a7.6 7.6 0 0 0 0-3l2-1.6-2-3.4-2.4 1a7.6 7.6 0 0 0-2.6-1.5L14 2.5h-4l-.4 2.5A7.6 7.6 0 0 0 7 6.5l-2.4-1-2 3.4 2 1.6a7.6 7.6 0 0 0 0 3l-2 1.6 2 3.4 2.4-1a7.6 7.6 0 0 0 2.6 1.5l.4 2.5h4l.4-2.5a7.6 7.6 0 0 0 2.6-1.5l2.4 1 2-3.4z"/>',
    check: '<path d="M5 12.5l4.2 4.2L19 7"/>',
    close: '<path d="M6.5 6.5l11 11M17.5 6.5l-11 11"/>',
    plus: '<path d="M12 5.5v13M5.5 12h13"/>',
    refresh: '<path d="M19.5 12a7.5 7.5 0 1 1-2.2-5.3"/><path d="M19.5 4.5v4h-4"/>',
    copy: '<rect x="8.5" y="8.5" width="11" height="11" rx="2.5"/><path d="M15.5 8.5V6a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v7.5a2 2 0 0 0 2 2h2.5"/>',
    download: '<path d="M12 4v11M7.5 10.5L12 15l4.5-4.5M5 19.5h14"/>',
    move: '<path d="M12 3v18M3 12h18M12 3l-2.5 2.5M12 3l2.5 2.5M12 21l-2.5-2.5M12 21l2.5-2.5M3 12l2.5-2.5M3 12l2.5 2.5M21 12l-2.5-2.5M21 12l-2.5 2.5"/>',
    compare: '<path d="M9 7l-5 5 5 5M15 7l5 5-5 5"/>',
    folder: '<path d="M3.5 7.5a2 2 0 0 1 2-2h4l2 2h7a2 2 0 0 1 2 2v7a2 2 0 0 1-2 2h-13a2 2 0 0 1-2-2z"/>',
    info: '<circle cx="12" cy="12" r="8.5"/><path d="M12 11v5.5M12 7.8v.2"/>',
    alert: '<path d="M12 4l9 15.5H3z"/><path d="M12 10v4.5M12 17.2v.1"/>',
    music: '<path d="M9.5 17.5V5.8l10-2.3v11.7"/><circle cx="7" cy="17.5" r="2.5"/><circle cx="17" cy="15.2" r="2.5"/>',
    keyboard: '<rect x="2.5" y="6" width="19" height="12" rx="2.5"/><path d="M6 10h.01M9 10h.01M12 10h.01M15 10h.01M18 10h.01M7 14h10"/>',
    gamepad: '<path d="M7.5 8h9a4 4 0 0 1 3.9 4.9l-.8 3.6a2.3 2.3 0 0 1-4 .9L14 16h-4l-1.6 1.4a2.3 2.3 0 0 1-4-.9l-.8-3.6A4 4 0 0 1 7.5 8z"/>',
    monitor: '<rect x="3" y="4.5" width="18" height="12.5" rx="2"/><path d="M9 20.5h6M12 17v3.5"/>',
    sparkle: '<path d="M12 3.5l1.9 5.2 5.1 1.9-5.1 1.9-1.9 5.2-1.9-5.2L5 10.6l5.1-1.9z"/><path d="M18.5 16.5l.7 1.8 1.8.7-1.8.7-.7 1.8-.7-1.8-1.8-.7 1.8-.7z"/>',
    trash: '<path d="M5 7h14M10 7V5h4v2M7 7l.8 12a1.5 1.5 0 0 0 1.5 1.4h5.4a1.5 1.5 0 0 0 1.5-1.4L17 7"/>',
    eyeOff: '<path d="M3 3l18 18M10.6 6.2A9.6 9.6 0 0 1 12 6c5 0 8.5 4.5 9 6-.3.9-1.4 2.6-3.2 4M6.4 7.6C4.4 9 3.3 10.9 3 12c.5 1.5 4 6 9 6 1.5 0 2.9-.4 4-1"/><path d="M9.9 10a3 3 0 0 0 4.1 4.1"/>',
    image: '<rect x="3.5" y="4.5" width="17" height="15" rx="2.5"/><circle cx="9" cy="9.5" r="1.6"/><path d="M4 17l5-4.5 3.5 3 3-2.5 4.5 4"/>',
    shield: '<path d="M12 3.5l7 2.6v5.5c0 4.4-3 7.6-7 8.9-4-1.3-7-4.5-7-8.9V6.1z"/><path d="M9 12l2.2 2.2L15.5 10"/>',
    clock: '<circle cx="12" cy="12" r="8.5"/><path d="M12 7.5V12l3 2"/>',
    power: '<path d="M12 3.5v8"/><path d="M7 6.5a7 7 0 1 0 10 0"/>',
    cpu: '<rect x="6" y="6" width="12" height="12" rx="2"/><rect x="9.5" y="9.5" width="5" height="5" rx="1"/><path d="M9 3v3M15 3v3M9 18v3M15 18v3M3 9h3M3 15h3M18 9h3M18 15h3"/>',
    gpu: '<rect x="2.5" y="6.5" width="19" height="11" rx="2"/><circle cx="9" cy="12" r="2.6"/><circle cx="16" cy="12" r="2.6"/><path d="M5 17.5v2"/>',
    ram: '<rect x="3" y="7" width="18" height="9" rx="1.5"/><path d="M7 16v2.5M11 16v2.5M15 16v2.5M7 10v3M11 10v3M15 10v3"/>',
    ping: '<path d="M4 9a11.5 11.5 0 0 1 16 0M7 12.3a7 7 0 0 1 10 0M10 15.5a2.8 2.8 0 0 1 4 0"/><circle cx="12" cy="18.5" r=".9" fill="currentColor"/>',
    hotkey: '<rect x="3" y="7" width="18" height="10" rx="2.5"/><path d="M7 12h3M14 12h3"/>',
    chevron: '<path d="M9 6l6 6-6 6"/>',
  };

  function svg(name, cls = 'icon') {
    const body = PATHS[name];
    if (!body) throw new Error(`Icône inconnue : ${name}`);
    return `<svg class="${cls}" viewBox="0 0 24 24" aria-hidden="true">${body}</svg>`;
  }

  root.Icons = { svg, PATHS };
})(window);
