//go:build windows

package main

// Démarrage, fenêtres de l'appli, zone de notification, raccourcis, messages de Windows, et les mesures
// --smoke / --ram (sans rien afficher).

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime/debug"
	"strings"

	"golang.org/x/sys/windows"
)

var hotkeyNames = []string{"color", "crosshair", "hud", "hudEdit", "stretch", "pad"}

const (
	spiSetWorkArea     = 0x002F
	pbtResumeAutomatic = 0x0012
	smokePageDelayMs   = 250
	ramPageDelayMs     = 400
	smokeTimeoutMs     = 90 * 1000
	smokeMaxProcesses  = 8
	smokeMaxGrowthMb   = 120
)

func newApp(userData string) *App {
	a := &App{
		userData:      userData,
		activeStretch: map[string]stretchState{},
		raisedPids:    map[uint32]bool{},
		busy:          map[string]bool{},
	}
	app = a
	var repaired []string
	a.settings, repaired = loadSettings(filepath.Join(userData, "settings.json"))
	// --smoke-theme hiver, --smoke-set '{"hud":{"keys":{"mode":"manette"}}}' : mêmes contrôles cachés
	// avec d'autres réglages (réglages jetables du contrôle).
	if theme := argValue("--smoke-theme"); smokeMode && theme != "" {
		if err := a.settings.Update(obj("theme", obj("id", theme))); err != nil {
			fmt.Fprintln(os.Stderr, "thème :", err)
		}
	}
	// --smoke-exclusive "Rocket League" : les pages comme si ce jeu était en plein écran exclusif.
	if name := argValue("--smoke-exclusive"); smokeMode && name != "" {
		a.exclusiveGame = name
	}
	if raw := argValue("--smoke-set"); smokeMode && raw != "" {
		var patch map[string]any
		err := json.Unmarshal([]byte(raw), &patch)
		if err == nil {
			err = a.settings.Update(patch)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "réglages :", err)
		}
	}
	if len(repaired) > 0 {
		logError("réglages abîmés remis par défaut : %s", strings.Join(repaired, ", "))
	}
	a.colors = newColorService(filepath.Join(userData, "color-backup.json"))
	a.optimizer = newOptimizer(filepath.Join(userData, "optimizer-backup.json"), &realSystem{})
	if !smokeMode && a.colors.recoverFromCrash() {
		a.setNotice("info", "Prisme s'était fermé d'un coup : les couleurs d'origine ont été remises.")
	}
	a.bridge = newBridge()
	a.hotkeys = newHotkeys()
	a.updater = newUpdater()

	a.overlays = newOverlayManager()
	a.overlays.gdiFor = a.gdiForMonitor
	a.overlays.monitorIDFor = func(gdi string) any {
		for _, m := range a.monitors {
			if m.GdiName == gdi {
				return m.ID
			}
		}
		return nil
	}
	// Déplacés à la souris (mode « Déplacer les HUD ») : la place est gardée en DIP, comme avant.
	a.overlays.onMoved = func(kind string, x, y float64, monitor any) {
		if !a.hudEditing {
			return
		}
		a.runAction(func() error {
			return a.update(obj("hud", obj(kind, obj("x", math.Round(x), "y", math.Round(y), "monitor", monitor))))
		}, false)
	}
	a.overlays.onScale = func(kind string, scale float64) {
		if !a.hudEditing {
			return
		}
		a.runAction(func() error {
			if err := a.update(obj("hud", obj(kind, obj("scale", scale)))); err != nil {
				return err
			}
			a.syncOverlays()
			return nil
		}, false)
	}

	// Croix de la fenêtre pour OBS : le réglage se coupe.
	a.overlays.onCaptureClosed = func() {
		a.runAction(func() error {
			if err := a.update(obj("hud", obj("keys", obj("capture", false)))); err != nil {
				return err
			}
			a.syncOverlays()
			return nil
		}, false)
	}

	a.sys = newSystemMonitor(func(s Stats) {
		a.lastStats = &s
		a.overlays.setStats(&s)
		if a.mainVisible() {
			if text := eventJSON("stats", s); text != "" {
				a.mainWin.post(text)
			}
		}
	})
	a.media = newMediaWatcher(func(cur mediaCurrent) { a.overlays.setMedia(cur) })
	a.inputs = newInputWatcher(func(st inputState) { a.overlays.setInput(st) })

	documents, _ := windows.KnownFolderPath(windows.FOLDERID_Documents, 0)
	a.engine = newEngineTweaks(filepath.Join(userData, "engine-backup.json"), documents, localAppData(), func(exe string) bool {
		for _, p := range listProcesses() {
			if strings.EqualFold(p.Exe, exe) {
				return true
			}
		}
		return false
	})

	type padStateOut struct {
		padState
		Counters []int `json:"counters"`
	}
	a.pads = newPadService(
		func(st padState) {
			a.sendPad("pad:state", padStateOut{st, a.pads.counters()})
			a.overlays.setPad(st)
		},
		func(p padPress) { a.sendPad("pad:press", p) },
		func() {
			scheduleBroadcast()
			a.overlays.setPadConnected(a.pads.connected())
		},
		func() bool {
			v, err := regRead(`HKLM\SYSTEM\CurrentControlSet\Services\HidHide`, "Start")
			return err == nil && v != nil
		},
	)
	return a
}

func (a *App) start(hidden bool) {
	if err := a.refreshMonitors(); err != nil {
		logError("écrans : %v", err)
	}
	a.refreshGames(scheduleBroadcast)
	a.registerIpc()
	ui.onBroadcast = a.onSystemMessage
	if smokeMode || !hidden {
		a.mainWin = a.createMainWindow()
	}
	if smokeMode {
		a.startSmoke()
		return
	}

	a.tray = &Tray{onClick: a.showMain}
	a.rebuildTrayMenu()
	a.tray.add()
	a.registerHotkeys()
	a.pads.refresh(func() {
		a.syncPad(func() { a.runAction(a.checkStartupShield, false) })
	})
	every := func(ms uint32, fn func()) { a.timers = append(a.timers, ui.every(ms, fn)) }
	every(padPollMs, func() { a.pads.poll() })
	every(shieldCheckMs, func() { a.runAction(a.checkStartupShield, false) })
	every(maintenanceCheckMs, a.maintenanceTick)
	every(playtimeFlushMs, func() { a.runAction(a.flushPlaytime, true) })
	every(selfTrimMs, a.trimSelf)
	if a.mainWin == nil {
		a.trimTimer = ui.after(selfTrimDelayMs, a.trimSelf)
	}
	a.timers = append(a.timers, ui.after(5*60*1000, a.maintenanceTick))
	if err := applyLoginItem(a.settings.Bool("app.launchAtLogin")); err != nil {
		logError("lancement avec Windows : %v", err)
	}
	a.runAction(func() error {
		err := a.syncColors()
		a.syncOverlays()
		return err
	}, false)
	every(foregroundPollMs, a.pollForeground)
	every(colorReassertMs, func() { a.runAction(a.colors.reassert, true) })
	every(topmostReassertMs, a.overlays.reassertTopmost)
	a.updater.start()
}

// ---------- pages ----------

var mimeTypes = map[string]string{
	".html": "text/html; charset=utf-8", ".css": "text/css; charset=utf-8", ".js": "text/javascript; charset=utf-8",
	".json": "application/json", ".svg": "image/svg+xml", ".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg",
	".webp": "image/webp", ".gif": "image/gif", ".ico": "image/x-icon", ".woff2": "font/woff2", ".ttf": "font/ttf",
}

// Pages servies depuis l'exe (https://prisme.app/…), et le fond d'écran choisi (/__fond).
func (a *App) serve(uri string) ([]byte, string, int) {
	notFound := func() ([]byte, string, int) { return []byte("introuvable"), "text/plain; charset=utf-8", 404 }
	u, err := url.Parse(uri)
	if err != nil || !strings.EqualFold(u.Host, "prisme.app") {
		return notFound()
	}
	p := strings.TrimPrefix(path.Clean("/"+u.Path), "/")
	if p == "__fond" {
		file := a.settings.Str("theme.wallpaper")
		ext := strings.ToLower(filepath.Ext(file))
		if file == "" || indexOf(imageExtensions, strings.TrimPrefix(ext, ".")) < 0 {
			return notFound()
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return notFound()
		}
		return data, mimeTypes[ext], 200
	}
	if p == "" {
		p = "app.html"
	}
	data, err := fs.ReadFile(uiFS, p)
	if err != nil {
		return notFound()
	}
	mime := mimeTypes[strings.ToLower(path.Ext(p))]
	if mime == "" {
		mime = "application/octet-stream"
	}
	return data, mime, 200
}

func (a *App) webOptions(page string, onMessage func(string)) webOptions {
	script := bridgeScript
	if smokeMode {
		script += smokeScript
	}
	return webOptions{
		url:       appOrigin + "/" + page,
		script:    script,
		serve:     a.serve,
		onMessage: onMessage,
		onExternal: func(uri string) {
			if externalAllowed.MatchString(uri) {
				_ = openExternal(uri)
			}
		},
	}
}

// ---------- fenêtres ----------

// Fermée dans la zone de notification, la fenêtre est détruite pour de vrai : la page et son navigateur
// rendent toute leur mémoire à Windows. Elle se recrée en une seconde quand on la rouvre.
func (a *App) createMainWindow() *appWindow {
	var x, y, w, h int32
	if a.mainBounds != nil {
		r := *a.mainBounds
		x, y, w, h = r.Left, r.Top, r.W(), r.H()
	} else {
		work, scale := primaryWorkArea()
		x, y, w, h = centeredIn(work, scale, mainWDip, mainHDip)
	}
	var win *appWindow
	opts := a.webOptions("app.html", func(msg string) {
		a.bridge.dispatch(msg, func(reply string) { win.post(reply) })
	})
	opts.onFailed = func(err error) {
		a.setNotice("error", "La fenêtre n'a pas pu s'ouvrir : "+err.Error())
		a.notify("Prisme", "La fenêtre n'a pas pu s'ouvrir (WebView2).")
		if win.alive() {
			win.destroy()
		}
	}
	win = newAppWindow(windowSpec{kind: "main", title: "Prisme", x: x, y: y, w: w, h: h, minW: mainMinW, minH: mainMinH, resizable: true}, opts)
	if win == nil {
		logError("fenêtre principale : création impossible")
		return nil
	}
	setWindowIcons(win.hwnd)
	win.onClose = func() {
		if a.quitting {
			win.destroy()
			return
		}
		if !a.settings.Bool("app.closeToTray") {
			a.quit()
			return
		}
		a.mainMax = isZoomed(win.hwnd)
		if !a.mainMax && !isIconic(win.hwnd) {
			r := getWindowRect(win.hwnd)
			a.mainBounds = &r
		}
		win.destroy()
	}
	win.onDestroy = func() {
		if a.mainWin == win {
			a.mainWin = nil
		}
		a.onMainClosed()
	}
	win.onMaxState = func(max bool) {
		if text := eventJSON("window:maximized", max); text != "" {
			win.post(text)
		}
	}
	win.onLoaded = func() {
		if smokeMode {
			return // mesures : rien ne s'affiche
		}
		if a.mainMax {
			win.showMaximized()
		} else {
			win.show(true)
		}
	}
	return win
}

func (a *App) onMainClosed() {
	if a.quitting {
		return
	}
	a.pads.setWatching(false, nil) // la page Manette ne regarde plus
	ui.cancel(a.trimTimer)
	a.trimTimer = ui.after(selfTrimDelayMs, func() {
		a.trimTimer = 0
		a.trimSelf()
	})
}

func (a *App) showMain() {
	if a.quitting {
		return
	}
	if !a.mainWin.alive() {
		a.mainWin = a.createMainWindow() // s'affiche quand la page est prête
		return
	}
	a.mainWin.show(true)
}

// La fenêtre de confirmation n'existe que le temps de répondre.
func (a *App) showConfirm() {
	p := a.pending
	if p == nil || a.quitting {
		return
	}
	gdi := ""
	if m, err := a.monitorByID(p.monitorID); err == nil {
		gdi = m.GdiName
	}
	invalidateScreens() // la résolution vient de changer
	sc := screenFor(gdi)
	x, y, w, h := centeredIn(sc.work, sc.scale, confirmWDip, confirmHDip)
	if a.confirmWin.alive() {
		setWindowPos(a.confirmWin.hwnd, 0, x, y, w, h, SWP_NOZORDER|SWP_NOACTIVATE)
		scheduleBroadcast()
		a.confirmWin.show(true)
		return
	}
	var win *appWindow
	opts := a.webOptions("confirm.html", func(msg string) {
		a.bridge.dispatch(msg, func(reply string) { win.post(reply) })
	})
	opts.onFailed = func(error) {
		if win.alive() {
			win.destroy()
		}
	}
	win = newAppWindow(windowSpec{kind: "confirm", title: "Prisme", x: x, y: y, w: w, h: h, topmost: true, toolWindow: true}, opts)
	if win == nil {
		return
	}
	setWindowIcons(win.hwnd)
	a.confirmWin = win
	win.onClose = func() {
		if a.quitting || a.pending == nil {
			win.destroy()
			return
		}
		a.runAction(func() error { return a.resolvePending(false) }, false)
	}
	win.onDestroy = func() {
		if a.confirmWin == win {
			a.confirmWin = nil
		}
	}
	win.onLoaded = func() {
		if a.pending != nil && win.alive() {
			win.show(true)
		}
	}
}

func setWindowIcons(hwnd uintptr) {
	const wmSetIcon = 0x0080
	s := systemScale()
	pSendMessageW.Call(hwnd, wmSetIcon, 0 /* ICON_SMALL */, appIcon(int(16*s)))
	pSendMessageW.Call(hwnd, wmSetIcon, 1 /* ICON_BIG */, appIcon(int(32*s)))
}

// ---------- zone de notification ----------

func (a *App) rebuildTrayMenu() {
	if a.tray == nil {
		return
	}
	s := a.settings
	hk := s.Map("hotkeys")
	key := jsonText([]any{s.Bool("color.enabled"), s.Bool("crosshair.enabled"), s.Bool("hud.perf.enabled"), s.Bool("hud.music.enabled"),
		s.Bool("hud.keys.enabled"), a.hudEditing, hk, len(a.activeStretch) > 0, len(s.List("boost.closed"))})
	if key == a.trayKey {
		return
	}
	a.trayKey = key
	accel := func(name string) string { v, _ := hk[name].(string); return v }
	check := func(label string, checked bool, fn func() error, acc string) trayItem {
		return trayItem{label: label, accel: acc, checked: checked, checkable: true, click: func() { a.runAction(fn, false) }}
	}
	toggleHud := func(kind string) func() error {
		return func() error { return a.setOverlayEnabled(kind, !s.Bool("hud."+kind+".enabled")) }
	}
	closed := len(s.List("boost.closed"))
	boost := trayItem{label: "Game Boost", click: func() { a.runBoost(nil) }}
	if closed > 0 {
		boost = trayItem{label: fmt.Sprintf("Rouvrir les applis fermées (%d)", closed), click: func() { a.runAction(a.restoreBoost, false) }}
	}
	a.tray.items = []trayItem{
		{label: "Ouvrir Prisme", isDefault: true, click: a.showMain},
		{separator: true},
		check("Couleurs", s.Bool("color.enabled"), a.hotkeyAction("color"), accel("color")),
		check("Viseur", s.Bool("crosshair.enabled"), a.hotkeyAction("crosshair"), accel("crosshair")),
		check("HUD performance", s.Bool("hud.perf.enabled"), toggleHud("perf"), ""),
		check("HUD musique", s.Bool("hud.music.enabled"), toggleHud("music"), ""),
		check("HUD entrées", s.Bool("hud.keys.enabled"), toggleHud("keys"), ""),
		check("Déplacer les HUD", a.hudEditing, a.hotkeyAction("hudEdit"), accel("hudEdit")),
		{separator: true},
		{label: "Résolution normale", disabled: len(a.activeStretch) == 0, click: func() { a.runAction(a.revertAllStretch, false) }},
		boost,
		{separator: true},
		{label: "Quitter Prisme", click: a.quit},
	}
}

// ---------- raccourcis ----------

func (a *App) hotkeyAction(name string) func() error {
	switch name {
	case "color":
		return func() error { return a.setColorEnabled(!a.settings.Bool("color.enabled")) }
	case "crosshair":
		return func() error { return a.setOverlayEnabled("crosshair", !a.settings.Bool("crosshair.enabled")) }
	case "hud":
		return a.toggleAllHud
	case "hudEdit":
		return func() error {
			a.setHudEditing(!a.hudEditing)
			return nil
		}
	case "stretch":
		return a.toggleStretchHotkey
	case "pad":
		return func() error { return a.setPadFilter(!a.settings.Bool("pad.filter"), nil) }
	}
	return func() error { return nil }
}

func (a *App) registerHotkeys() {
	all := map[string]string{}
	for k, v := range a.settings.Map("hotkeys") {
		if s, ok := v.(string); ok {
			all[k] = s
		}
	}
	a.hotkeys.register(all, hotkeyNames)
}

// ---------- messages de Windows (fenêtre cachée) ----------

func onHotkey(id int) {
	if app == nil {
		return
	}
	if name := app.hotkeys.action(id); name != "" {
		app.runAction(app.hotkeyAction(name), false)
	}
}

func onTrayMessage(event uint32) {
	if app != nil && app.tray != nil {
		app.tray.message(event)
	}
}

func onSecondInstance() {
	if app != nil {
		app.showMain()
	}
}

// L'installeur remplace Prisme : tout est remis comme avant, puis on se ferme.
func onQuitRequest() {
	if app != nil {
		app.quitForInstaller = true
		app.quit()
	}
}

// Explorer redémarré : l'icône de la zone de notification a disparu, on la remet.
func onTaskbarCreated() {
	if app != nil && app.tray != nil {
		app.tray.readd()
	}
}

func (a *App) onSystemMessage(msg uint32, wp, lp uintptr) {
	switch msg {
	case WM_DISPLAYCHANGE:
		a.scheduleMonitorRefresh()
	case WM_SETTINGCHANGE:
		if wp == spiSetWorkArea {
			a.scheduleMonitorRefresh()
		}
	case WM_POWERBROADCAST:
		if wp == pbtResumeAutomatic {
			a.scheduleMonitorRefresh() // sortie de veille : les couleurs sont remises par le rafraîchissement
		}
	case WM_ENDSESSION:
		if wp != 0 {
			a.restoreBeforeExit() // Windows s'éteint : l'écran revient comme avant
		}
	}
}

// ---------- mesures sans fenêtre visible (--smoke, --ram) ----------

// Ajouté aux pages en mode mesure : note les erreurs et ouvre chaque page sur demande.
const smokeScript = `
;(() => {
  const wv = window.chrome && window.chrome.webview;
  if (!wv || location.pathname !== '/app.html') return;
  const errors = [];
  const original = console.error.bind(console);
  console.error = (...args) => { errors.push(args.map((a) => (a && a.message) || String(a)).join(' ')); original(...args); };
  window.addEventListener('error', (e) => errors.push(String(e.message)));
  window.addEventListener('unhandledrejection', (e) => errors.push(String((e.reason && e.reason.message) || e.reason)));
  wv.addEventListener('message', async (event) => {
    let msg;
    try { msg = JSON.parse(event.data); } catch { return; }
    if (!msg || msg.ev !== '__smoke:run') return;
    const pages = [];
    for (const item of document.querySelectorAll('.nav-item')) {
      item.click();
      await new Promise((r) => setTimeout(r, msg.p));
      const page = document.querySelector('.page.active');
      pages.push({ page: item.dataset.page, children: page ? page.querySelectorAll('*').length : 0 });
    }
    const first = document.querySelector('.nav-item');
    if (first) first.click();
    wv.postMessage(JSON.stringify({ ch: '__smoke', args: [{ pages, errors }] }));
  });
  // Mode capture : une page à la fois, puis Prisme prend l'image.
  wv.addEventListener('message', async (event) => {
    let msg;
    try { msg = JSON.parse(event.data); } catch { return; }
    if (!msg) return;
    const items = [...document.querySelectorAll('.nav-item')];
    if (msg.ev === '__shot:list') {
      wv.postMessage(JSON.stringify({ ch: '__shot:list', args: [items.map((i) => i.dataset.page)] }));
    } else if (msg.ev === '__shot:go') {
      items[msg.p].click();
      await new Promise((r) => setTimeout(r, 1800));
      await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
      wv.postMessage(JSON.stringify({ ch: '__shot:ready', args: [msg.p, errors] }));
    }
  });
})();`

type ramSnapshot struct {
	Label     string         `json:"label"`
	Total     int            `json:"total"`
	Privee    int            `json:"privee"`
	Processus int            `json:"processus"`
	Detail    map[string]int `json:"detail"`
}

// Prisme et tout ce qu'il a lancé (navigateur WebView2, aide musique).
func processTree() []procInfo {
	list := listProcesses()
	self := uint32(os.Getpid())
	in := map[uint32]bool{self: true}
	for changed := true; changed; {
		changed = false
		for _, p := range list {
			if !in[p.PID] && in[p.Parent] && p.PID != p.Parent {
				in[p.PID] = true
				changed = true
			}
		}
	}
	var out []procInfo
	for _, p := range list {
		if in[p.PID] {
			out = append(out, p)
		}
	}
	return out
}

func takeRamSnapshot(label string) ramSnapshot {
	mb := func(b uintptr) int { return int(math.Round(float64(b) / (1 << 20))) }
	snap := ramSnapshot{Label: label, Detail: map[string]int{}}
	var total, private uintptr
	self := uint32(os.Getpid())
	for _, p := range processTree() {
		c, ok := processCounters(p.PID)
		if !ok {
			continue
		}
		kind := strings.ToLower(strings.TrimSuffix(p.Exe, filepath.Ext(p.Exe)))
		if p.PID == self {
			kind = "principal"
		}
		snap.Detail[kind] += mb(c.WorkingSetSize)
		total += c.WorkingSetSize
		private += c.PrivateUsage
		snap.Processus++
	}
	snap.Total, snap.Privee = mb(total), mb(private)
	return snap
}

func smokePrint(prefix string, v any) {
	out, _ := json.Marshal(v)
	fmt.Fprintf(os.Stdout, "%s %s\n", prefix, out)
	if smokeOut != "" {
		_ = os.WriteFile(smokeOut, append([]byte(prefix+" "), out...), 0o644)
	}
}

func smokeExit(code int) {
	os.Stdout.Sync()
	os.Exit(code)
}

// Une image par page de la vraie fenêtre (WebView2), posée hors de l'écran : rien ne s'affiche, rien n'est activé.
func (a *App) runShots() {
	win := a.mainWin
	fail := func(err string) {
		smokePrint("SHOTS", map[string]any{"ok": false, "errors": []string{err}})
		smokeExit(1)
	}
	if win == nil {
		fail("Fenêtre principale impossible à créer.")
		return
	}
	if err := os.MkdirAll(shotsDir, 0o755); err != nil {
		fail(err.Error())
		return
	}
	var names, files []string
	win.onLoaded = func() {
		setWindowLong(win.hwnd, GWL_EXSTYLE, getWindowLong(win.hwnd, GWL_EXSTYLE)|WS_EX_TOOLWINDOW|WS_EX_NOACTIVATE)
		x, _, _ := pGetSystemMetrics.Call(76) // SM_XVIRTUALSCREEN
		cx, _, _ := pGetSystemMetrics.Call(78)
		r := getWindowRect(win.hwnd)
		w, ht := r.W(), r.H()
		// --shots-size 1567x695 : zone de page de cette taille (px CSS), comme une capture « bureau ».
		var sw, sh int32
		if n, _ := fmt.Sscanf(argValue("--shots-size"), "%dx%d", &sw, &sh); n == 2 && sw > 0 && sh > 0 {
			s := float64(dpiForWindow(win.hwnd)) / 96
			c := getClientRect(win.hwnd)
			w = int32(math.Round(float64(sw)*s)) + r.W() - c.W()
			ht = int32(math.Round(float64(sh)*s)) + r.H() - (c.Bottom - c.Top)
		}
		pSetWindowPos.Call(win.hwnd, 0, uintptr(int32(x)+int32(cx)+200), 0, uintptr(w), uintptr(ht),
			SWP_NOACTIVATE|SWP_NOZORDER|SWP_SHOWWINDOW|SWP_FRAMECHANGED)
		ui.after(2500, func() { win.post(eventJSON("__shot:list", 0)) })
	}
	var next func(i int)
	next = func(i int) {
		if i >= len(names) {
			smokePrint("SHOTS", map[string]any{"ok": true, "files": files})
			smokeExit(0)
			return
		}
		win.post(eventJSON("__shot:go", i))
	}
	a.bridge.on("__shot:list", func(args ipcArgs) {
		_ = json.Unmarshal(args.raw(0), &names)
		next(0)
	})
	a.bridge.on("__shot:ready", func(args ipcArgs) {
		var i int
		var errs []string
		_ = json.Unmarshal(args.raw(0), &i)
		_ = json.Unmarshal(args.raw(1), &errs)
		if len(errs) > 0 {
			fail("Page " + names[i] + " : " + strings.Join(errs, " | "))
			return
		}
		file := filepath.Join(shotsDir, fmt.Sprintf("%02d-%s.png", i+1, names[i]))
		win.view.capture(file, func(err error) {
			if err != nil {
				fail(err.Error())
				return
			}
			files = append(files, file)
			next(i + 1)
		})
	})
}

func (a *App) startSmoke() {
	ui.after(smokeTimeoutMs, func() {
		smokePrint("SMOKE", map[string]any{"ok": false, "errors": []string{"Délai dépassé : la page n'a pas répondu."}})
		smokeExit(1)
	})
	if ramProbe {
		a.runRamProbe()
		return
	}
	if shotsDir != "" {
		a.pads.refresh(nil) // liste seule (manette jamais ouverte) : les pages montrent l'état réel
		a.runShots()
		return
	}
	win := a.mainWin
	if win == nil {
		smokePrint("SMOKE", map[string]any{"ok": false, "errors": []string{"Fenêtre principale impossible à créer."}})
		smokeExit(1)
	}
	win.onLoaded = func() {
		ui.after(1500, func() { win.post(eventJSON("__smoke:run", smokePageDelayMs)) })
	}
	a.bridge.on("__smoke", func(args ipcArgs) {
		var res struct {
			Pages []struct {
				Page     string `json:"page"`
				Children int    `json:"children"`
			} `json:"pages"`
			Errors []string `json:"errors"`
		}
		_ = json.Unmarshal(args.raw(0), &res)
		// Toutes les pages ont été ouvertes : rien ne doit s'emballer ensuite.
		ui.after(3000, func() {
			first := takeRamSnapshot("")
			ui.after(5000, func() {
				second := takeRamSnapshot("")
				growth := second.Privee - first.Privee
				stable := second.Processus <= smokeMaxProcesses && growth < smokeMaxGrowthMb
				pagesOK := len(res.Pages) > 0
				for _, p := range res.Pages {
					if p.Children <= 5 {
						pagesOK = false
					}
				}
				if res.Errors == nil {
					res.Errors = []string{}
				}
				ok := len(res.Errors) == 0 && pagesOK && stable
				smokePrint("SMOKE", map[string]any{
					"ok": ok, "errors": res.Errors, "pages": res.Pages, "padWorker": true,
					"ram":      map[string]any{"processes": second.Processus, "mb": second.Privee, "growthMb": growth, "stable": stable},
					"monitors": len(a.monitors), "games": len(a.allGames()), "nvidia": nvAvailable(), "packaged": !devMode,
				})
				if ok {
					smokeExit(0)
				}
				smokeExit(1)
			})
		})
	})
}

// Mesure de la RAM de Prisme (fenêtre ouverte, puis fermée dans la zone de notification), sans rien afficher.
func (a *App) runRamProbe() {
	var out []ramSnapshot
	snap := func(label string) { out = append(out, takeRamSnapshot(label)) }
	tail := func() {
		ui.after(10000, func() {
			debug.FreeOSMemory()
			snap("zone de notification (13 s)")
			ui.after(40000, func() {
				snap("zone de notification (50 s)")
				smokePrint("RAM", out)
				smokeExit(0)
			})
		})
	}
	win := a.mainWin
	if win == nil || hiddenStart {
		if win != nil {
			win.destroy()
		}
		ui.after(3000, tail)
		return
	}
	win.onLoaded = func() {
		ui.after(3000, func() {
			snap("fenêtre ouverte")
			win.post(eventJSON("__smoke:run", ramPageDelayMs))
		})
	}
	a.bridge.on("__smoke", func(ipcArgs) {
		ui.after(3000, func() {
			snap("après toutes les pages")
			pPostMessageW.Call(win.hwnd, WM_CLOSE, 0, 0) // comme la croix : Prisme part dans la zone de notification
			ui.after(3000, func() {
				snap("zone de notification (3 s)")
				tail()
			})
		})
	})
}
