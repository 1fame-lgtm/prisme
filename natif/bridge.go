//go:build windows

package main

// Pont entre la page et Prisme : rebâtit window.prisme exactement comme preload.js (mêmes fonctions,
// mêmes réponses { ok, value, state }). Les messages passent en JSON par chrome.webview.postMessage.
// Une lecture (« query ») ne renvoie jamais l'état et ne déclenche aucun envoi : c'est ce qui évite la
// boucle de 1.1.0 (page qui lit → envoi d'état → page qui se redessine → relit…).

import (
	"encoding/json"
	"fmt"
	"strings"
)

const bridgeScript = `(() => {
  'use strict';
  const wv = window.chrome && window.chrome.webview;
  if (!wv || window.prisme) return;
  let nextId = 1;
  const waiting = new Map();
  const listeners = new Map();
  const post = (msg) => wv.postMessage(JSON.stringify(msg));
  wv.addEventListener('message', (event) => {
    let msg;
    try { msg = typeof event.data === 'string' ? JSON.parse(event.data) : event.data; } catch { return; }
    if (!msg) return;
    if (msg.id) {
      const resolve = waiting.get(msg.id);
      if (resolve) { waiting.delete(msg.id); resolve(msg.r); }
      return;
    }
    const set = listeners.get(msg.ev);
    if (!set) return;
    for (const cb of [...set]) {
      try { cb(msg.p); } catch (error) { console.error(error); }
    }
  });
  const call = (ch) => (...args) => new Promise((resolve) => {
    const id = nextId++;
    waiting.set(id, resolve);
    post({ id, ch, args });
  });
  const send = (ch) => (...args) => post({ ch, args });
  const listen = (ev) => (cb) => {
    if (!listeners.has(ev)) listeners.set(ev, new Set());
    const set = listeners.get(ev);
    const one = (payload) => cb(payload);
    set.add(one);
    return () => set.delete(one);
  };
  const api = {
    init: call('init'),
    onState: listen('state'),
    onStats: listen('stats'),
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
    hudPadPreview: call('hud:padPreview'),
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
    padAllowHidhide: call('pad:allowHidhide'),
    padFilter: call('pad:filter'),
    padOutput: call('pad:output'),
    padDisable: call('pad:disable'),
    padEnableAll: call('pad:enableAll'),
    padPaddle: call('pad:paddle'),
    padCounters: call('pad:counters'),
    onPad: listen('pad:state'),
    onPadPress: listen('pad:press'),
    optOverview: call('opt:overview'),
    cleanRun: call('clean:run'),
    ramBoost: call('ram:boost'),
    engineApply: call('engine:apply'),
    engineUndo: call('engine:undo'),
    shieldAnswer: call('shield:answer'),
    pickWallpaper: call('wallpaper:pick'),
    fileIcon: call('file:icon'),
    captureHotkey: (capturing) => post({ ch: 'hotkey:capture', args: [Boolean(capturing)] }),
    checkUpdate: call('update:check'),
    installUpdate: call('update:install'),
    openExternal: call('open:external'),
    minimize: send('window:minimize'),
    maximize: send('window:maximize'),
    close: send('window:close'),
    onMaximized: listen('window:maximized'),
  };
  Object.defineProperty(window, 'prisme', { value: Object.freeze(api), writable: false, configurable: false });

  // ----- cadre de la fenêtre : bords pour redimensionner, et déplacement si WebView2 ne le fait pas -----
  const frame = () => {
    const body = document.body;
    if (!body) return;
    const resizable = !body.classList.contains('confirm');
    if (resizable) {
      const css = document.createElement('style');
      css.textContent = '.__prisme-edge{position:fixed;z-index:2147483647;-webkit-app-region:no-drag;app-region:no-drag}' +
        'html.__prisme-max .__prisme-edge{display:none}';
      document.head.appendChild(css);
      const edges = { t: 'top:0;left:6px;right:6px;height:4px;cursor:ns-resize', b: 'bottom:0;left:6px;right:6px;height:4px;cursor:ns-resize',
        l: 'left:0;top:6px;bottom:6px;width:4px;cursor:ew-resize', r: 'right:0;top:6px;bottom:6px;width:4px;cursor:ew-resize',
        tl: 'left:0;top:0;width:6px;height:6px;cursor:nwse-resize', br: 'right:0;bottom:0;width:6px;height:6px;cursor:nwse-resize',
        tr: 'right:0;top:0;width:6px;height:6px;cursor:nesw-resize', bl: 'left:0;bottom:0;width:6px;height:6px;cursor:nesw-resize' };
      for (const [edge, style] of Object.entries(edges)) {
        const div = document.createElement('div');
        div.className = '__prisme-edge';
        div.style.cssText = style;
        div.addEventListener('mousedown', (event) => {
          if (event.button !== 0) return;
          event.preventDefault();
          wv.postMessage(JSON.stringify({ w: 'resize', edge }));
        });
        body.appendChild(div);
      }
      listen('window:maximized')((max) => document.documentElement.classList.toggle('__prisme-max', Boolean(max)));
    }
    if (window.__prismeNativeDrag) return;
    const interactive = 'button,input,select,textarea,a,label,[role=button],[contenteditable],.status-card';
    const region = (el) => {
      for (; el && el.nodeType === 1; el = el.parentElement) {
        if (el.matches(interactive)) return false;
        const cs = getComputedStyle(el);
        const v = cs.getPropertyValue('-webkit-app-region') || cs.getPropertyValue('app-region');
        if (v === 'no-drag') return false;
        if (v === 'drag') return true;
        if (el.matches('.sidebar,.topbar,body.confirm')) return true;
      }
      return false;
    };
    window.addEventListener('mousedown', (event) => {
      if (event.button !== 0 || !region(event.target)) return;
      event.preventDefault();
      if (event.detail === 2 && resizable) wv.postMessage(JSON.stringify({ w: 'toggleMax' }));
      else wv.postMessage(JSON.stringify({ w: 'drag' }));
    }, true);
  };
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', frame, { once: true });
  else frame();
})();`

// ---------- côté Go ----------

type ipcArgs []json.RawMessage

func (a ipcArgs) raw(i int) json.RawMessage {
	if i >= len(a) {
		return nil
	}
	return a[i]
}

func (a ipcArgs) isNull(i int) bool {
	r := strings.TrimSpace(string(a.raw(i)))
	return r == "" || r == "null"
}

func (a ipcArgs) str(i int) string {
	var s string
	_ = json.Unmarshal(a.raw(i), &s)
	return s
}

// Vrai au sens JavaScript (Boolean(x)).
func (a ipcArgs) truthy(i int) bool {
	var v any
	if json.Unmarshal(a.raw(i), &v) != nil {
		return false
	}
	switch t := v.(type) {
	case bool:
		return t
	case float64:
		return t != 0
	case string:
		return t != ""
	case nil:
		return false
	default:
		return true
	}
}

func (a ipcArgs) num(i int) (float64, bool) {
	var n float64
	err := json.Unmarshal(a.raw(i), &n)
	return n, err == nil
}

func (a ipcArgs) any(i int) any {
	var v any
	_ = json.Unmarshal(a.raw(i), &v)
	return v
}

func (a ipcArgs) object(i int) map[string]any {
	m, _ := a.any(i).(map[string]any)
	return m
}

type ipcHandler struct {
	quiet bool
	sync  func(args ipcArgs) (any, error)
	async func(args ipcArgs, done func(any, error))
	send  func(args ipcArgs)
}

type bridge struct {
	handlers map[string]ipcHandler
}

func newBridge() *bridge { return &bridge{handlers: map[string]ipcHandler{}} }

// Action qui change quelque chose : la réponse contient l'état, et toutes les fenêtres sont prévenues.
func (b *bridge) handle(ch string, fn func(args ipcArgs) (any, error)) {
	b.handlers[ch] = ipcHandler{sync: fn}
}

// Lecture : ni état dans la réponse, ni envoi aux fenêtres.
func (b *bridge) query(ch string, fn func(args ipcArgs) (any, error)) {
	b.handlers[ch] = ipcHandler{sync: fn, quiet: true}
}

// Travail lent (disque, processus) : tourne hors du fil de l'interface ; done est rappelé sur ce fil.
func (b *bridge) handleAsync(ch string, quiet bool, fn func(args ipcArgs, done func(any, error))) {
	b.handlers[ch] = ipcHandler{async: fn, quiet: quiet}
}

func (b *bridge) on(ch string, fn func(args ipcArgs)) {
	b.handlers[ch] = ipcHandler{send: fn}
}

type ipcReply struct {
	OK    bool   `json:"ok"`
	Value any    `json:"value"`
	Error string `json:"error,omitempty"`
	State any    `json:"state,omitempty"`
}

// Un message de la page. reply renvoie la réponse à la même fenêtre.
func (b *bridge) dispatch(text string, reply func(string)) {
	var msg struct {
		ID   int64   `json:"id"`
		Ch   string  `json:"ch"`
		Args ipcArgs `json:"args"`
	}
	if err := json.Unmarshal([]byte(text), &msg); err != nil {
		return
	}
	h, ok := b.handlers[msg.Ch]
	if !ok {
		if msg.ID != 0 {
			b.answer(msg.ID, true, nil, fmt.Errorf("Fonction inconnue : %s", msg.Ch), reply)
		}
		return
	}
	if h.send != nil {
		safeRun(func() { h.send(msg.Args) })
		return
	}
	finish := func(value any, err error) {
		if msg.ID != 0 {
			b.answer(msg.ID, h.quiet, value, err, reply)
		}
		if !h.quiet {
			scheduleBroadcast()
		}
	}
	if h.async != nil {
		safeRun(func() { h.async(msg.Args, finish) })
		return
	}
	var value any
	var err error
	func() {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("Erreur interne : %v", r)
				logError("plantage évité (%s) : %v\n%s", msg.Ch, r, stackTrace())
			}
		}()
		value, err = h.sync(msg.Args)
	}()
	finish(value, err)
}

func (b *bridge) answer(id int64, quiet bool, value any, err error, reply func(string)) {
	r := ipcReply{OK: err == nil, Value: value}
	if err != nil {
		logError("%v", err)
		r.Error = err.Error()
		r.Value = nil
	}
	if !quiet {
		r.State = publicState()
	}
	out, mErr := json.Marshal(map[string]any{"id": id, "r": r})
	if mErr != nil {
		out, _ = json.Marshal(map[string]any{"id": id, "r": ipcReply{OK: false, Error: "Réponse illisible : " + mErr.Error()}})
	}
	reply(string(out))
}

// Évènement poussé vers une page (state, stats, pad:state…).
func eventJSON(ev string, payload any) string {
	out, err := json.Marshal(map[string]any{"ev": ev, "p": payload})
	if err != nil {
		logError("évènement %s illisible : %v", ev, err)
		return ""
	}
	return string(out)
}

func jsonUnmarshal(text string, v any) error { return json.Unmarshal([]byte(text), v) }
