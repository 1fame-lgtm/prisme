'use strict';

// Fenêtres posées par-dessus le jeu (viseur, HUD) : elles reçoivent leurs données et donnent leur taille.

const { contextBridge, ipcRenderer } = require('electron');

contextBridge.exposeInMainWorld('overlay', {
  onData: (cb) => ipcRenderer.on('overlay:data', (_event, payload) => cb(payload)),
  ready: () => ipcRenderer.send('overlay:ready'),
  reportSize: (width, height) => ipcRenderer.send('overlay:size', width, height),
  setScale: (scale) => ipcRenderer.send('overlay:scale', scale),
});
