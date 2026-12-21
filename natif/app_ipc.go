//go:build windows

package main

// Fonctions appelées par les pages (mêmes noms de canaux que preload.js).

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var externalAllowed = regexp.MustCompile(`^https://(github\.com|lrclib\.net|www\.xbox\.com|apps\.microsoft\.com)/`)

func nothing() (any, error) { return nil, nil }

// Adapte un « fini » sans valeur à la réponse d'un appel.
func doneNil(done func(any, error)) func() { return func() { done(nil, nil) } }

func (a *App) registerIpc() {
	b := a.bridge
	b.handle("init", func(ipcArgs) (any, error) { return nil, nil })
	b.handle("settings:set", func(args ipcArgs) (any, error) {
		patch := args.object(0)
		if patch == nil {
			return nil, errors.New("Réglage invalide.")
		}
		if appPatch := plainMap(patch["app"]); appPatch != nil {
			if v, ok := appPatch["launchAtLogin"].(bool); ok {
				if err := applyLoginItem(v); err != nil {
					logError("lancement avec Windows : %v", err)
				}
			}
		}
		if err := a.update(patch); err != nil {
			return nil, err
		}
		if _, ok := patch["hotkeys"]; ok {
			a.registerHotkeys()
		}
		if hasAny(patch, "crosshair", "hud", "theme") {
			a.syncOverlays()
		}
		if hasAny(patch, "color", "games") {
			if err := a.syncColors(); err != nil {
				return nil, err
			}
		}
		if _, ok := patch["pad"]; ok {
			a.syncPad(nil)
		}
		if m := plainMap(patch["maintenance"]); m != nil {
			if _, ok := m["shield"]; ok {
				if err := a.checkStartupShield(); err != nil {
					return nil, err
				}
			}
		}
		return nil, nil
	})

	b.handle("color:enable", func(args ipcArgs) (any, error) { return nil, a.setColorEnabled(args.truthy(0)) })
	b.handle("color:set", func(args ipcArgs) (any, error) {
		id := args.str(0)
		if _, err := a.monitorByID(id); err != nil {
			return nil, err
		}
		if err := a.update(obj("color", obj("monitors", obj(id, args.any(1))))); err != nil {
			return nil, err
		}
		return nil, a.syncColors()
	})
	b.handle("color:saturation", func(args ipcArgs) (any, error) {
		if err := a.update(obj("color", obj("saturation", args.any(0)))); err != nil {
			return nil, err
		}
		return nil, a.syncColors()
	})
	b.handleAsync("capture:screen", true, func(args ipcArgs, done func(any, error)) {
		m, err := a.monitorByID(args.str(0))
		if err != nil {
			done(nil, err)
			return
		}
		bounds := screenFor(m.GdiName).bounds
		hwnd := uintptr(0)
		if a.mainWin.alive() {
			hwnd = a.mainWin.hwnd
		}
		// La fenêtre de Prisme n'apparaît pas sur la capture (le temps qu'une image passe à l'écran).
		setCaptureExcluded(hwnd, true)
		ui.after(120, func() {
			background(func() (string, error) { return captureScreen(bounds, maxCaptureWidth) }, func(url string, err error) {
				if a.mainWin.alive() && a.mainWin.hwnd == hwnd {
					setCaptureExcluded(hwnd, false)
				}
				done(url, err)
			})
		})
	})

	b.handle("stretch:test", func(args ipcArgs) (any, error) {
		m, err := a.monitorByID(args.str(0))
		if err != nil {
			return nil, err
		}
		c, err := choiceFrom(args.any(1))
		if err != nil {
			return nil, err
		}
		mode, err := fullMode(m, c)
		if err != nil {
			return nil, err
		}
		return true, testMode(m.GdiName, mode, m.Normal)
	})
	b.handle("stretch:apply", func(args ipcArgs) (any, error) {
		id := args.str(0)
		m, err := a.monitorByID(id)
		if err != nil {
			return nil, err
		}
		c, err := choiceFrom(args.any(1))
		if err != nil {
			return nil, err
		}
		if err := a.update(obj("stretch", obj("monitors", obj(id, c)))); err != nil {
			return nil, err
		}
		if err := a.applyStretch(m, c, "app"); err != nil {
			return nil, err
		}
		a.startPending(id, a.activeStretch[id].Mode)
		return nil, nil
	})
	b.handle("stretch:revert", func(args ipcArgs) (any, error) {
		id := args.str(0)
		if a.pending != nil && a.pending.monitorID == id {
			a.clearPending()
		}
		if id != "" {
			return nil, a.revertStretch(id)
		}
		return nil, a.revertAllStretch()
	})
	b.handle("confirm:answer", func(args ipcArgs) (any, error) { return nil, a.resolvePending(args.truthy(0)) })

	b.handle("overlay:enable", func(args ipcArgs) (any, error) { return nil, a.setOverlayEnabled(args.str(0), args.truthy(1)) })
	b.handle("hud:edit", func(args ipcArgs) (any, error) {
		a.setHudEditing(args.truthy(0))
		return nil, nil
	})

	b.handleAsync("games:refresh", false, func(_ ipcArgs, done func(any, error)) { a.refreshGames(doneNil(done)) })
	b.handleAsync("games:add", false, func(args ipcArgs, done func(any, error)) {
		add := func(file string) {
			if file == "" {
				done(nil, nil)
				return
			}
			if st, err := os.Stat(file); err != nil || st.IsDir() || !strings.HasSuffix(strings.ToLower(file), ".exe") {
				done(nil, errors.New("Choisis un fichier .exe."))
				return
			}
			g := manualGame(file)
			manual := []any{}
			for _, v := range a.settings.List("games.manual") {
				if old, ok := gameFromJSON(v); !ok || old.ID != g.ID {
					manual = append(manual, v)
				}
			}
			manual = append(manual, jsonNormalize(g))
			hidden := []any{}
			for _, v := range a.settings.List("games.hidden") {
				if v != g.ID {
					hidden = append(hidden, v)
				}
			}
			done(g.ID, a.update(obj("games", obj("manual", manual, "hidden", hidden))))
		}
		if file := args.str(0); file != "" {
			add(file)
			return
		}
		// Hors de l'évènement de la page : la boîte de dialogue a sa propre boucle de messages.
		ui.post(func() {
			add(openFileDialog(a.mainHwnd(), "Choisis l'exe du jeu", "Jeu", []string{"exe"}))
		})
	})
	// Programmes ouverts avec une fenêtre (pour ajouter un jeu lancé sans chercher son exe).
	b.handleAsync("games:running", true, func(_ ipcArgs, done func(any, error)) {
		games := a.allGames()
		self := uint32(os.Getpid())
		background(func() (any, error) {
			windowsDir := strings.ToLower(os.Getenv("SystemRoot"))
			if windowsDir == "" {
				windowsDir = `c:\windows`
			}
			type running struct {
				Exe   string `json:"exe"`
				Name  string `json:"name"`
				Known bool   `json:"known"`
			}
			seen := map[string]running{}
			for pid := range pidsWithVisibleWindows() {
				if pid == self {
					continue
				}
				exe := exePath(pid)
				lower := strings.ToLower(exe)
				if exe == "" || strings.HasPrefix(lower, windowsDir) {
					continue
				}
				if _, dup := seen[lower]; dup || strings.HasPrefix(strings.ToLower(filepath.Base(exe)), "prisme") {
					continue
				}
				known := false
				for _, g := range games {
					if gameMatches(g.Folders, exe) {
						known = true
					}
				}
				seen[lower] = running{exe, strings.TrimSuffix(filepath.Base(exe), filepath.Ext(exe)), known}
			}
			out := make([]running, 0, len(seen))
			for _, r := range seen {
				out = append(out, r)
			}
			sort.Slice(out, func(i, j int) bool { return frLess(out[i].Name, out[j].Name) })
			return out, nil
		}, done)
	})
	b.handle("games:config", func(args ipcArgs) (any, error) {
		id := args.str(0)
		patch := args.object(1)
		cfg := a.gameConfig(id)
		for k, v := range patch {
			cfg[k] = v
		}
		if err := a.update(obj("games", obj("config", obj(id, cfg)))); err != nil {
			return nil, err
		}
		// Auto boost coupé : la préférence de carte graphique de ce jeu revient comme avant.
		if v, ok := patch["autoBoost"].(bool); ok && !v {
			var game *gameView
			for _, g := range a.allGames() {
				if g.ID == id {
					gg := g
					game = &gg
				}
			}
			removal := map[string]any{}
			for exe, entry := range a.settings.Map("boost.gpuPrefs") {
				if game == nil || !gameMatches(game.Folders, exe) {
					continue
				}
				var prev *RegValue
				if p := plainMap(entry)["previous"]; p != nil {
					var rv RegValue
					if jsonUnmarshal(jsonText(p), &rv) == nil {
						prev = &rv
					}
				}
				if err := restoreGpu(exe, prev); err != nil {
					return nil, err
				}
				removal[exe] = nil
			}
			if len(removal) > 0 {
				if err := a.update(obj("boost", obj("gpuPrefs", removal))); err != nil {
					return nil, err
				}
			}
		}
		return nil, a.syncColors()
	})
	b.handle("games:hide", func(args ipcArgs) (any, error) {
		id := args.str(0)
		hidden := []any{}
		seen := map[string]bool{}
		for _, v := range append(a.settings.List("games.hidden"), id) {
			if s, ok := v.(string); ok && !seen[s] {
				seen[s] = true
				hidden = append(hidden, s)
			}
		}
		manual := []any{}
		for _, v := range a.settings.List("games.manual") {
			if g, ok := gameFromJSON(v); !ok || g.ID != id {
				manual = append(manual, v)
			}
		}
		return nil, a.update(obj("games", obj("hidden", hidden, "manual", manual)))
	})

	b.handleAsync("boost:scan", true, func(_ ipcArgs, done func(any, error)) {
		background(func() (any, error) { return boostScan(), nil }, done)
	})
	b.handleAsync("boost:now", false, func(_ ipcArgs, done func(any, error)) { a.runBoost(done) })
	b.handle("boost:restore", func(ipcArgs) (any, error) { return nil, a.restoreBoost() })

	b.query("opt:list", func(ipcArgs) (any, error) {
		tw, err := a.optimizer.list()
		if err != nil {
			return nil, err
		}
		st, err := a.optimizer.startupApps()
		if err != nil {
			return nil, err
		}
		return map[string]any{"tweaks": tw, "startup": st}, nil
	})
	b.handle("opt:apply", func(args ipcArgs) (any, error) { return nil, a.optimizer.apply(args.str(0)) })
	b.handle("opt:undo", func(args ipcArgs) (any, error) { return nil, a.optimizer.undo(args.str(0)) })
	b.handle("opt:undoAll", func(ipcArgs) (any, error) { return nil, a.optimizer.undoAll() })
	b.handle("opt:startup", func(args ipcArgs) (any, error) { return nil, a.optimizer.setStartup(args.str(0), args.truthy(1)) })
	b.handleAsync("opt:shaderSize", true, func(_ ipcArgs, done func(any, error)) {
		background(func() (any, error) { return shaderCacheSize(), nil }, done)
	})
	b.handleAsync("opt:shaderClean", false, func(_ ipcArgs, done func(any, error)) {
		a.once("shaders", func() (any, error) { return cleanShaderCache(), nil }, done)
	})

	b.handleAsync("pad:watch", false, func(args ipcArgs, done func(any, error)) { a.pads.setWatching(args.truthy(0), doneNil(done)) })
	b.handleAsync("pad:refresh", false, func(_ ipcArgs, done func(any, error)) { a.pads.refresh(doneNil(done)) })
	// Clic sur « Autoriser Prisme » : HidHide laisse alors Prisme voir la manette (les jeux, non).
	b.handleAsync("pad:allowHidhide", false, func(_ ipcArgs, done func(any, error)) {
		if smokeMode {
			done(nil, nil)
			return
		}
		go func() {
			if err := hidhideAllowSelf(); err != nil {
				ui.post(func() { done(nil, err) })
				return
			}
			ui.post(func() { a.pads.refresh(doneNil(done)) })
		}()
	})
	b.handleAsync("pad:filter", false, func(args ipcArgs, done func(any, error)) {
		if err := a.setPadFilter(args.truthy(0), doneNil(done)); err != nil {
			done(nil, err)
		}
	})
	b.handleAsync("pad:output", false, func(args ipcArgs, done func(any, error)) {
		if err := a.update(obj("pad", obj("output", args.any(0)))); err != nil {
			done(nil, err)
			return
		}
		a.syncPad(doneNil(done))
	})
	b.handle("pad:disable", func(args ipcArgs) (any, error) {
		id := args.str(0)
		if !isPadButton(id) {
			return nil, fmt.Errorf("Touche inconnue : %s", id)
		}
		list := []any{}
		for _, v := range a.settings.List("pad.disabled") {
			if v != id {
				list = append(list, v)
			}
		}
		if args.truthy(1) {
			list = append(list, id)
		}
		if err := a.update(obj("pad", obj("disabled", list))); err != nil {
			return nil, err
		}
		a.syncPadMask()
		return nil, nil
	})
	b.handle("pad:enableAll", func(ipcArgs) (any, error) {
		if err := a.update(obj("pad", obj("disabled", []any{}))); err != nil {
			return nil, err
		}
		a.syncPadMask()
		return nil, nil
	})
	b.handle("pad:paddle", func(args ipcArgs) (any, error) {
		paddle := args.str(0)
		if indexOf(padPaddles, paddle) < 0 {
			return nil, errors.New("Palette inconnue.")
		}
		var value any
		if id := args.str(1); id != "" && isPadButton(id) {
			value = id
		}
		return nil, a.update(obj("pad", obj("paddles", obj(paddle, value))))
	})
	b.query("pad:counters", func(ipcArgs) (any, error) { return a.pads.counters(), nil })
	b.query("hud:padPreview", func(ipcArgs) (any, error) {
		return a.overlays.padPreview(a.settings.Map("hud.keys"), a.settings.Map("theme"))
	})

	b.handleAsync("opt:overview", true, func(_ ipcArgs, done func(any, error)) {
		all := cleanFolders()
		background(func() (any, error) { return cleanScan(cleanOrder, all), nil }, func(v any, _ error) {
			junk := v.(map[string]int64)
			var total int64
			for _, n := range junk {
				total += n
			}
			health, err := a.healthScore(total)
			if err != nil {
				done(nil, err)
				return
			}
			memTotal, memAvail := memoryStatus()
			done(map[string]any{
				"junk": junk, "junkTotal": total, "health": health,
				"memory": map[string]any{"total": memTotal, "available": memAvail},
				"week":   a.weekReport(), "engine": a.engine.list(), "targets": cleanTargetsJSON(),
			}, nil)
		})
	})
	b.handleAsync("clean:run", false, func(args ipcArgs, done func(any, error)) {
		var ids []string
		if list, ok := args.any(0).([]any); ok {
			for _, v := range list {
				if s, ok := v.(string); ok {
					if _, known := cleanTargetsInfo[s]; known {
						ids = append(ids, s)
					}
				}
			}
		}
		a.runClean(ids, done)
	})
	b.handleAsync("ram:boost", false, func(_ ipcArgs, done func(any, error)) { a.runRamBoost(done) })
	b.handle("engine:apply", func(args ipcArgs) (any, error) { return nil, a.engine.apply(args.str(0)) })
	b.handle("engine:undo", func(args ipcArgs) (any, error) { return nil, a.engine.undo(args.str(0)) })
	b.handle("shield:answer", func(args ipcArgs) (any, error) { return nil, a.dismissShield(args.str(0), args.truthy(1)) })

	b.handleAsync("wallpaper:pick", false, func(_ ipcArgs, done func(any, error)) {
		ui.post(func() {
			file := openFileDialog(a.mainHwnd(), "Choisir un fond d'écran", "Images", imageExtensions)
			if file == "" {
				done(nil, nil)
				return
			}
			done(file, a.update(obj("theme", obj("id", "image", "wallpaper", file))))
		})
	})
	b.handleAsync("file:icon", true, func(args ipcArgs, done func(any, error)) {
		file := args.str(0)
		background(func() (any, error) {
			if url := fileIconURL(file); url != nil {
				return *url, nil
			}
			return nil, nil
		}, done)
	})
	b.handleAsync("update:check", false, func(_ ipcArgs, done func(any, error)) { a.updater.check(done) })
	b.handle("update:install", func(ipcArgs) (any, error) {
		if a.updater.state.Status != "ready" {
			return nil, errors.New("Pas de mise à jour prête.")
		}
		ui.post(func() {
			if err := a.updater.install(); err != nil {
				a.runAction(func() error { return err }, false)
				return
			}
			a.quit()
		})
		return nil, nil
	})
	b.query("open:external", func(args ipcArgs) (any, error) {
		url := args.str(0)
		if !externalAllowed.MatchString(url) {
			return nil, errors.New("Lien refusé.")
		}
		return nil, openExternal(url)
	})

	b.on("hotkey:capture", func(args ipcArgs) {
		if args.truthy(0) {
			a.hotkeys.unregister()
		} else {
			a.registerHotkeys()
		}
	})
	b.on("window:minimize", func(ipcArgs) { a.mainWin.minimize() })
	b.on("window:maximize", func(ipcArgs) { a.mainWin.toggleMaximize() })
	b.on("window:close", func(ipcArgs) {
		if a.mainWin.alive() {
			pPostMessageW.Call(a.mainWin.hwnd, WM_CLOSE, 0, 0)
		}
	})
}

func hasAny(m map[string]any, keys ...string) bool {
	for _, k := range keys {
		if _, ok := m[k]; ok {
			return true
		}
	}
	return false
}

func (a *App) syncPadMask() {
	ids := []string{}
	for _, v := range a.settings.List("pad.disabled") {
		if s, ok := v.(string); ok {
			ids = append(ids, s)
		}
	}
	a.pads.setDisabled(ids)
}

func (a *App) mainHwnd() uintptr {
	if a.mainWin.alive() {
		return a.mainWin.hwnd
	}
	return 0
}
