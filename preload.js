'use strict';

const { contextBridge, ipcRenderer } = require('electron');

function listen(channel, callback) {
  const handler = (_event, payload) => callback(payload);
  ipcRenderer.on(channel, handler);
  return () => ipcRenderer.removeListener(channel, handler);
}

const call = (channel) => (...args) => ipcRenderer.invoke(channel, ...args);

// Chaque appel renvoie { ok, error?, value?, state }.
contextBridge.exposeInMainWorld('prisme', {
  init: call('init'),
  onState: (cb) => listen('state', cb),
  onStats: (cb) => listen('stats', cb),
  set: call('settings:set'),

  colorEnable: call('color:enable'),
  colorSet: call('color:set'),
  colorSaturation: call('color:saturation'),
  captureScreen: call('capture:screen'),

  stretchApply: call('stretch:apply'),
  stretchTest: call('stretch:test'),
  stretchRevert: call('stretch:revert'),
  confirmAnswer: call('confirm:answer'),

  overlayEnable: call('overlay:enable'),
  hudEdit: call('hud:edit'),

  gamesRefresh: call('games:refresh'),
  gameAdd: call('games:add'),
  gamesRunning: call('games:running'),
  gameConfig: call('games:config'),
  gameHide: call('games:hide'),

  boostScan: call('boost:scan'),
  boostNow: call('boost:now'),
  boostRestore: call('boost:restore'),

  optList: call('opt:list'),
  optApply: call('opt:apply'),
  optUndo: call('opt:undo'),
  optUndoAll: call('opt:undoAll'),
  startupSet: call('opt:startup'),
  shaderSize: call('opt:shaderSize'),
  shaderClean: call('opt:shaderClean'),

  padWatch: call('pad:watch'),
  padRefresh: call('pad:refresh'),
  padFilter: call('pad:filter'),
  padOutput: call('pad:output'),
  padDisable: call('pad:disable'),
  padEnableAll: call('pad:enableAll'),
  padPaddle: call('pad:paddle'),
  padCounters: call('pad:counters'),
  onPad: (cb) => listen('pad:state', cb),
  onPadPress: (cb) => listen('pad:press', cb),

  optOverview: call('opt:overview'),
  cleanRun: call('clean:run'),
  ramBoost: call('ram:boost'),
  engineApply: call('engine:apply'),
  engineUndo: call('engine:undo'),
  shieldAnswer: call('shield:answer'),

  pickWallpaper: call('wallpaper:pick'),
  fileIcon: call('file:icon'),
  captureHotkey: (capturing) => ipcRenderer.send('hotkey:capture', capturing),
  checkUpdate: call('update:check'),
  installUpdate: call('update:install'),
  openExternal: call('open:external'),

  minimize: () => ipcRenderer.send('window:minimize'),
  maximize: () => ipcRenderer.send('window:maximize'),
  close: () => ipcRenderer.send('window:close'),
  onMaximized: (cb) => listen('window:maximized', cb),
});
