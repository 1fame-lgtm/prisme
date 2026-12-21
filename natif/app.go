//go:build windows

package main

// Cœur de Prisme (reprise de main.js) : état partagé avec les fenêtres, couleurs, résolution, jeux,
// Game Boost, manette, entretien. Tout tourne sur le fil de l'interface ; le travail lent (disque,
// fermeture d'applis) part en tâche de fond et revient sur ce fil.

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"time"
)

const (
	appVersion         = "2.1.1"
	appID              = "com.prisme.app"
	mainWDip, mainHDip = 1280, 800
	mainMinW, mainMinH = 1000, 640
	confirmWDip        = 440
	confirmHDip        = 208
	confirmSeconds     = 15
	displaySettleMs    = 600
	monitorRefreshMs   = 300
	foregroundPollMs   = 500
	colorReassertMs    = 3000
	topmostReassertMs  = 2000
	updateCheckMs      = 4 * 3600 * 1000
	maxCaptureWidth    = 1920
	padPollMs          = 2500
	shieldCheckMs      = 60 * 1000
	maintenanceCheckMs = 3600 * 1000
	autoCleanEvery     = 7 * 24 * time.Hour
	playtimeFlushMs    = 60 * 1000
	selfTrimDelayMs    = 5000
	selfTrimMs         = 3 * 60 * 1000
	playtimeDays       = 14
	week               = 7 * 24 * time.Hour
	broadcastMinMs     = 33
)

var scalingLabels = map[string]string{"stretch": "étirée", "aspect": "bandes noires", "center": "centrée"}
var imageExtensions = []string{"png", "jpg", "jpeg", "webp"}

type noticeT struct {
	Tone string `json:"tone"`
	Text string `json:"text"`
	At   int64  `json:"at"`
}

type stretchState struct {
	Mode   stretchMode `json:"mode"`
	Reason string      `json:"reason"` // app, jeu, raccourci
}

type pendingT struct {
	monitorID string
	mode      stretchMode
	deadline  int64
	timer     uintptr
}

type gameView struct {
	Game
	Config map[string]any `json:"config"`
}

type foregroundT struct {
	pid  uint32
	game *gameView
	exe  string
}

type shieldAlert struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	Exe      string `json:"exe"`
	Editable bool   `json:"editable"`
	At       int64  `json:"at"`
}

type App struct {
	userData  string
	settings  *Settings
	colors    *ColorService
	optimizer *Optimizer
	engine    *EngineTweaks
	bridge    *bridge
	hotkeys   *Hotkeys
	tray      *Tray
	overlays  *OverlayManager
	sys       *SystemMonitor
	media     *MediaWatcher
	inputs    *InputWatcher
	pads      *PadService
	updater   *Updater

	mainWin    *appWindow
	confirmWin *appWindow
	mainBounds *RECT
	mainMax    bool

	monitors         []Monitor
	detectedGames    []Game
	gameErrors       []string
	notice           *noticeT
	quitting         bool
	quitForInstaller bool // l'installeur demande la fermeture : pas d'installation en sortant
	restored         bool
	hudEditing       bool
	exclusiveGame    string // jeu en plein écran exclusif au premier plan (rien ne s'affiche par-dessus)
	foreground       foregroundT
	lastBoost        map[string]any
	boostedPid       uint32
	pending          *pendingT
	activeStretch    map[string]stretchState
	raisedPids       map[uint32]bool
	lastStats        *Stats
	shieldAlerts     []shieldAlert
	playtimeSecs     float64
	refreshTimer     uintptr
	trimTimer        uintptr
	timers           []uintptr
	busy             map[string]bool // travaux de fond en cours (un seul à la fois par sorte)

	broadcastQueued bool
	lastBroadcast   time.Time
	trayKey         string
}

var app *App

// ---------- utilitaires ----------

// Objet JSON dont l'ordre des clés compte pour la page (ordre d'affichage), au lieu de l'ordre
// alphabétique des tables de Go.
type orderedMap struct {
	keys   []string
	values func(key string) any
}

func (o orderedMap) MarshalJSON() ([]byte, error) {
	buf := []byte{'{'}
	for i, k := range o.keys {
		if i > 0 {
			buf = append(buf, ',')
		}
		name, _ := json.Marshal(k)
		value, err := json.Marshal(o.values(k))
		if err != nil {
			return nil, err
		}
		buf = append(append(append(buf, name...), ':'), value...)
	}
	return append(buf, '}'), nil
}

var boostCategoryOrder = []string{"cloud", "update", "torrent", "browser", "other"}

func boostCategoriesJSON() orderedMap {
	return orderedMap{boostCategoryOrder, func(k string) any { return boostCategories[k] }}
}

func cleanTargetsJSON() orderedMap {
	return orderedMap{cleanOrder, func(k string) any { return cleanTargetsInfo[k] }}
}

func (a *App) s() map[string]any { return a.settings.Raw() }

// Normalise un patch en types JSON (listes et objets génériques) avant la fusion des réglages.
func jsonNormalize(v any) any {
	raw, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var out any
	if json.Unmarshal(raw, &out) != nil {
		return v
	}
	return out
}

func (a *App) update(patch map[string]any) error {
	norm, _ := jsonNormalize(patch).(map[string]any)
	if norm == nil {
		return errors.New("Réglage invalide.")
	}
	return a.settings.Update(norm)
}

func (a *App) setNotice(tone, text string) {
	if text == "" {
		a.notice = nil
		return
	}
	a.notice = &noticeT{tone, text, time.Now().UnixMilli()}
}

func (a *App) mainVisible() bool { return a.mainWin.alive() && a.mainWin.visible() }

func (a *App) notify(title, body string) {
	if a.tray != nil && !smokeMode {
		a.tray.notify(title, body)
	}
}

// Action hors fenêtre (raccourci, jeu détecté, minuteur) : l'erreur est montrée, jamais avalée.
// quiet : minuteur qui ne change rien d'habitude, l'état n'est renvoyé qu'en cas d'erreur.
func (a *App) runAction(fn func() error, quiet bool) {
	var err error
	func() {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("Erreur interne : %v", r)
				logError("plantage évité : %v\n%s", r, stackTrace())
			}
		}()
		err = fn()
	}()
	if err != nil {
		logError("%v", err)
		a.setNotice("error", err.Error())
		if !a.mainVisible() {
			a.notify("Prisme", err.Error())
		}
		scheduleBroadcast()
		return
	}
	if !quiet {
		scheduleBroadcast()
	}
}

// Travail lent hors du fil de l'interface, une seule fois à la fois par sorte.
func (a *App) once(kind string, work func() (any, error), done func(any, error)) {
	if a.busy[kind] {
		done(nil, errors.New("Déjà en cours."))
		return
	}
	a.busy[kind] = true
	background(work, func(v any, err error) {
		delete(a.busy, kind)
		done(v, err)
	})
}

// ---------- écrans ----------

func (a *App) refreshMonitors() error {
	list, err := listMonitors()
	if err != nil {
		return err
	}
	a.monitors = list
	invalidateScreens()
	sel, _ := a.s()["selectedMonitor"].(string)
	if len(list) > 0 {
		found := false
		for _, m := range list {
			if m.ID == sel {
				found = true
			}
		}
		if !found {
			return a.update(obj("selectedMonitor", a.primaryMonitor().ID))
		}
	}
	return nil
}

func (a *App) monitorByID(id string) (Monitor, error) {
	for _, m := range a.monitors {
		if m.ID == id {
			return m, nil
		}
	}
	return Monitor{}, errors.New("Cet écran n'est plus branché.")
}

func (a *App) primaryMonitor() *Monitor {
	for i := range a.monitors {
		if a.monitors[i].Primary {
			return &a.monitors[i]
		}
	}
	if len(a.monitors) > 0 {
		return &a.monitors[0]
	}
	return nil
}

func (a *App) monitorOrPrimary(id any) *Monitor {
	if s, ok := id.(string); ok {
		for i := range a.monitors {
			if a.monitors[i].ID == s {
				return &a.monitors[i]
			}
		}
	}
	return a.primaryMonitor()
}

func (a *App) gdiForMonitor(id any) string {
	if m := a.monitorOrPrimary(id); m != nil {
		return m.GdiName
	}
	return ""
}

func (a *App) scheduleMonitorRefresh() {
	ui.cancel(a.refreshTimer)
	a.refreshTimer = ui.after(monitorRefreshMs, func() {
		a.refreshTimer = 0
		invalidateScreens()
		a.runAction(func() error {
			if err := a.refreshMonitors(); err != nil {
				return err
			}
			if err := a.syncColors(); err != nil {
				return err
			}
			a.syncOverlays()
			return nil
		}, false)
	})
}

// ---------- couleurs ----------

func neutralValues() map[string]any {
	v := deepClone(baseColor()).(map[string]any)
	v["preset"] = "neutre"
	return v
}

func (a *App) colorValuesFor(monitorID string) map[string]any {
	out := neutralValues()
	saved := plainMap(pathGet(a.s(), "color.monitors"))
	for k, v := range plainMap(saved[monitorID]) {
		out[k] = v
	}
	return out
}

func presetValues(id string) (map[string]any, error) {
	p, ok := findPreset(id)
	if !ok {
		return nil, fmt.Errorf("Préréglage inconnu : %s", id)
	}
	v := deepClone(p.Values).(map[string]any)
	v["preset"] = id
	return v, nil
}

// Ce que chaque écran doit afficher : préréglage du jeu au premier plan, sinon les réglages de l'écran
// si les couleurs sont allumées, sinon rien (couleurs d'origine).
func (a *App) desiredColors() (map[string]map[string]any, []string, error) {
	out := map[string]map[string]any{}
	var order []string
	enabled := a.settings.Bool("color.enabled")
	for _, m := range a.monitors {
		order = append(order, m.GdiName)
		if enabled {
			out[m.GdiName] = a.colorValuesFor(m.ID)
		} else {
			out[m.GdiName] = nil
		}
	}
	if g := a.foreground.game; g != nil {
		if preset, _ := g.Config["colorPreset"].(string); preset != "" {
			values, err := presetValues(preset)
			if err != nil {
				return nil, nil, err
			}
			if m := a.monitorOrPrimary(g.Config["monitor"]); m != nil {
				out[m.GdiName] = values
			}
		}
	}
	return out, order, nil
}

func (a *App) syncColors() error {
	if smokeMode {
		return nil
	}
	desired, order, err := a.desiredColors()
	if err != nil {
		return err
	}
	var errs []string
	for _, gdi := range order {
		values := desired[gdi]
		var e error
		if values != nil {
			e = a.colors.apply(gdi, colorParamsFrom(values))
		} else if a.colors.isApplied(gdi) {
			e = a.colors.restore(gdi)
		}
		if e != nil {
			errs = append(errs, e.Error())
		}
	}
	sat := 1.0
	if a.settings.Bool("color.enabled") {
		sat = a.settings.Num("color.saturation")
	}
	if e := a.colors.setSaturation(sat); e != nil {
		errs = append(errs, e.Error())
	}
	if len(errs) > 0 {
		return errors.New(errs[0])
	}
	return nil
}

func (a *App) setColorEnabled(enabled bool) error {
	if err := a.update(obj("color", obj("enabled", enabled))); err != nil {
		return err
	}
	return a.syncColors()
}

// ---------- résolution ----------

type stretchChoiceT struct {
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	Scaling string `json:"scaling"`
}

func choiceFrom(v any) (stretchChoiceT, error) {
	m := plainMap(v)
	w, okW := m["width"].(float64)
	h, okH := m["height"].(float64)
	sc, _ := m["scaling"].(string)
	if !okW || !okH || w < 1 || h < 1 || w > 16384 || h > 16384 || w != math.Trunc(w) || h != math.Trunc(h) || indexOf(scalings, sc) < 0 {
		return stretchChoiceT{}, errors.New("Réglage invalide : résolution")
	}
	return stretchChoiceT{int(w), int(h), sc}, nil
}

func (a *App) stretchChoice(m Monitor) stretchChoiceT {
	saved := plainMap(pathGet(a.s(), "stretch.monitors"))[m.ID]
	if c, err := choiceFrom(saved); err == nil {
		return c
	}
	return stretchChoiceT{1440, 1080, "stretch"}
}

func fullMode(m Monitor, c stretchChoiceT) (stretchMode, error) {
	refresh := bestRefresh(m, c.Width, c.Height)
	if refresh == 0 {
		return stretchMode{}, fmt.Errorf("%d × %d n'existe pas pour cet écran. Crée-la d'abord en résolution personnalisée (panneau NVIDIA, AMD ou Intel).", c.Width, c.Height)
	}
	return stretchMode{Width: c.Width, Height: c.Height, Refresh: refresh, Scaling: c.Scaling}, nil
}

func (a *App) reassertColorsSoon() {
	ui.after(displaySettleMs, func() { a.runAction(func() error { return a.colors.reassert() }, false) })
}

func (a *App) applyStretch(m Monitor, c stretchChoiceT, reason string) error {
	mode, err := fullMode(m, c)
	if err != nil {
		return err
	}
	if err := applyTemporary(m.GdiName, mode, m.Normal); err != nil {
		return err
	}
	a.activeStretch[m.ID] = stretchState{mode, reason}
	err = a.refreshMonitors()
	a.reassertColorsSoon()
	return err
}

func (a *App) revertStretch(id string) error {
	m, err := a.monitorByID(id)
	if err != nil {
		return err
	}
	if err := revertDisplay(m.GdiName); err != nil {
		return err
	}
	delete(a.activeStretch, id)
	err = a.refreshMonitors()
	a.reassertColorsSoon()
	return err
}

func (a *App) revertAllStretch() error {
	var errs []string
	ids := make([]string, 0, len(a.activeStretch))
	for id := range a.activeStretch {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if err := a.revertStretch(id); err != nil {
			errs = append(errs, err.Error())
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, " "))
	}
	return nil
}

func (a *App) toggleStretchHotkey() error {
	sel, _ := a.s()["selectedMonitor"].(string)
	m, err := a.monitorByID(sel)
	if err != nil {
		return err
	}
	if _, on := a.activeStretch[m.ID]; on {
		return a.revertStretch(m.ID)
	}
	return a.applyStretch(m, a.stretchChoice(m), "raccourci")
}

func (a *App) startPending(monitorID string, mode stretchMode) {
	a.clearPending()
	p := &pendingT{monitorID: monitorID, mode: mode, deadline: time.Now().Add(confirmSeconds * time.Second).UnixMilli()}
	p.timer = ui.after(confirmSeconds*1000, func() {
		p.timer = 0
		a.runAction(func() error { return a.resolvePending(false) }, false)
	})
	a.pending = p
	ui.after(displaySettleMs, a.showConfirm)
}

func (a *App) clearPending() {
	if a.pending != nil {
		ui.cancel(a.pending.timer)
	}
	a.pending = nil
	if a.confirmWin.alive() {
		w := a.confirmWin
		a.confirmWin = nil
		w.destroy()
	}
}

func (a *App) resolvePending(keep bool) error {
	if a.pending == nil {
		return nil
	}
	id := a.pending.monitorID
	a.clearPending()
	if !keep {
		return a.revertStretch(id)
	}
	return nil
}

func modeLabel(m stretchMode) string {
	return fmt.Sprintf("%d × %d · %d Hz · %s", m.Width, m.Height, m.Refresh, scalingLabels[m.Scaling])
}

// ---------- jeux ----------

func (a *App) gameConfig(id string) map[string]any {
	out := map[string]any{"autoStretch": false, "stretch": nil, "monitor": nil, "colorPreset": nil, "autoBoost": false}
	for k, v := range plainMap(plainMap(pathGet(a.s(), "games.config"))[id]) {
		out[k] = deepClone(v)
	}
	return out
}

func gameFromJSON(v any) (Game, bool) {
	raw, err := json.Marshal(v)
	if err != nil {
		return Game{}, false
	}
	var g Game
	if json.Unmarshal(raw, &g) != nil || g.ID == "" {
		return Game{}, false
	}
	if g.Folders == nil {
		g.Folders = []string{}
	}
	return g, true
}

func (a *App) allGames() []gameView {
	hidden := map[string]bool{}
	for _, id := range a.settings.List("games.hidden") {
		if s, ok := id.(string); ok {
			hidden[s] = true
		}
	}
	var order []string
	byID := map[string]Game{}
	add := func(g Game) {
		if hidden[g.ID] {
			return
		}
		if _, seen := byID[g.ID]; !seen {
			order = append(order, g.ID)
		}
		byID[g.ID] = g
	}
	for _, g := range a.detectedGames {
		add(g)
	}
	for _, v := range a.settings.List("games.manual") {
		if g, ok := gameFromJSON(v); ok {
			add(g)
		}
	}
	out := make([]gameView, 0, len(order))
	for _, id := range order {
		out = append(out, gameView{byID[id], a.gameConfig(id)})
	}
	return out
}

func (a *App) refreshGames(done func()) {
	background(func() (struct {
		g []Game
		e []string
	}, error) {
		g, e := detectGames()
		return struct {
			g []Game
			e []string
		}{g, e}, nil
	}, func(r struct {
		g []Game
		e []string
	}, _ error) {
		a.detectedGames, a.gameErrors = r.g, r.e
		if done != nil {
			done()
		}
	})
}

func (a *App) enterGame(g *gameView, pid uint32, exe string) error {
	cfg := g.Config
	if b, _ := cfg["autoStretch"].(bool); b && cfg["stretch"] != nil {
		if c, err := choiceFrom(cfg["stretch"]); err == nil {
			if m := a.monitorOrPrimary(cfg["monitor"]); m != nil {
				if err := a.applyStretch(*m, c, "jeu"); err != nil {
					return err
				}
			}
		}
	}
	if b, _ := cfg["autoBoost"].(bool); b {
		if !a.raisedPids[pid] {
			a.raisedPids[pid] = true
			if !setPriorityHigh(pid) {
				a.setNotice("info", g.Name+" refuse la priorité haute (anti-triche) : rien de grave.")
			}
		}
		prefs := a.settings.Map("boost.gpuPrefs")
		if _, done := prefs[exe]; !done {
			prev, err := preferFastGpu(exe)
			if err != nil {
				return err
			}
			if err := a.update(obj("boost", obj("gpuPrefs", obj(exe, obj("previous", prev))))); err != nil {
				return err
			}
		}
	}
	if a.settings.Bool("maintenance.ramOnGame") {
		a.runRamBoost(nil)
	}
	if a.settings.Bool("boost.autoOnGame") && len(a.settings.List("boost.closed")) == 0 {
		a.boostedPid = pid
		a.runBoost(nil)
	}
	return nil
}

func (a *App) leaveGame(g *gameView) error {
	if b, _ := g.Config["autoStretch"].(bool); b {
		if m := a.monitorOrPrimary(g.Config["monitor"]); m != nil {
			if st, ok := a.activeStretch[m.ID]; ok && st.Reason == "jeu" {
				return a.revertStretch(m.ID)
			}
		}
	}
	return nil
}

// Prévient les pages quand un jeu passe en plein écran exclusif ou en sort.
func (a *App) checkExclusive() {
	name := ""
	if exclusiveFullscreen() {
		if g := a.foreground.game; g != nil && g.Name != "" {
			name = g.Name
		} else if name = foregroundTitle(); name == "" {
			name = "Le jeu"
		}
	}
	if name != a.exclusiveGame {
		a.exclusiveGame = name
		scheduleBroadcast()
	}
}

func (a *App) pollForeground() {
	a.checkExclusive()
	if a.foreground.game != nil {
		a.playtimeSecs += foregroundPollMs / 1000.0
	}
	pid := foregroundPid()
	if a.boostedPid != 0 && !isRunning(a.boostedPid) {
		a.boostedPid = 0
		if a.settings.Bool("boost.restoreOnExit") && len(a.settings.List("boost.closed")) > 0 {
			a.runAction(a.restoreBoost, false)
		}
	}
	if pid == a.foreground.pid {
		return
	}
	exe := ""
	if pid != 0 {
		exe = exePath(pid)
	}
	var game *gameView
	if exe != "" {
		for _, g := range a.allGames() {
			if gameMatches(g.Folders, exe) {
				gg := g
				game = &gg
				break
			}
		}
	}
	previous := a.foreground.game
	a.foreground = foregroundT{pid, game, exe}
	if (previous == nil && game == nil) || (previous != nil && game != nil && previous.ID == game.ID) {
		return
	}
	a.runAction(func() error {
		if previous != nil {
			if err := a.leaveGame(previous); err != nil {
				return err
			}
		}
		if game != nil {
			if err := a.enterGame(game, pid, exe); err != nil {
				return err
			}
		}
		err := a.syncColors()
		a.syncOverlays()
		return err
	}, false)
}

func (a *App) isGameExe(exe string) bool {
	base := strings.ToLower(filepath.Base(exe))
	for _, g := range a.allGames() {
		if gameMatches(g.Folders, exe) {
			return true
		}
		if g.Exe != nil && strings.ToLower(filepath.Base(*g.Exe)) == base {
			return true
		}
	}
	return false
}

// ---------- Game Boost ----------

func (a *App) boostSkip() map[string]bool {
	choices := a.settings.Map("boost.choices")
	skip := map[string]bool{}
	for exe, info := range boostCatalog {
		on := info.Category != "other"
		if v, ok := choices[exe].(bool); ok {
			on = v
		}
		if !on {
			skip[exe] = true
		}
	}
	return skip
}

// Ferme les applis choisies (tâche de fond : on attend qu'elles se ferment). done peut être nil.
func (a *App) runBoost(done func(any, error)) {
	skip := a.boostSkip()
	a.once("boost", func() (any, error) {
		return runBoostWork(boostScan(), skip), nil
	}, func(v any, err error) {
		if err == nil {
			res := v.(boostResult)
			fresh, _ := jsonNormalize(res.Closed).([]any)
			closed := append(append([]any{}, a.settings.List("boost.closed")...), fresh...)
			err = a.update(obj("boost", obj("closed", closed)))
			failed := res.Failed
			if failed == nil {
				failed = []string{}
			}
			a.lastBoost = map[string]any{"at": time.Now().UnixMilli(), "count": len(res.Closed), "freed": res.Freed, "failed": failed}
			if err == nil && len(res.Closed) > 0 {
				err = a.addHistory("boost", float64(res.Freed))
			}
		}
		if done != nil {
			done(a.lastBoost, err)
			return
		}
		a.runAction(func() error { return err }, false)
	})
}

func (a *App) restoreBoost() error {
	var closed []closedApp
	raw, _ := json.Marshal(a.settings.List("boost.closed"))
	_ = json.Unmarshal(raw, &closed)
	failed := restoreClosed(closed)
	if err := a.update(obj("boost", obj("closed", []any{}))); err != nil {
		return err
	}
	a.lastBoost = nil
	if len(failed) > 0 {
		return fmt.Errorf("Pas rouvert : %s", strings.Join(failed, ", "))
	}
	return nil
}

// ---------- manette ----------

func (a *App) syncPad(done func()) {
	ids := []string{}
	for _, v := range a.settings.List("pad.disabled") {
		if s, ok := v.(string); ok {
			ids = append(ids, s)
		}
	}
	a.pads.setDisabled(ids)
	a.pads.setFilter(a.settings.Bool("pad.filter"), a.settings.Str("pad.output"), done)
}

func (a *App) setPadFilter(enabled bool, done func()) error {
	if err := a.update(obj("pad", obj("filter", enabled))); err != nil {
		return err
	}
	if enabled {
		a.pads.refresh(func() { a.syncPad(done) })
		return nil
	}
	a.syncPad(done)
	return nil
}

func (a *App) sendPad(ev string, payload any) {
	if a.mainVisible() {
		if text := eventJSON(ev, payload); text != "" {
			a.mainWin.post(text)
		}
	}
}

// ---------- entretien : nettoyage, RAM, bouclier, temps de jeu ----------

func (a *App) addHistory(kind string, value float64) error {
	list := append(append([]any{}, a.settings.List("maintenance.history")...), map[string]any{"at": float64(time.Now().UnixMilli()), "kind": kind, "value": value})
	if len(list) > maxHistory {
		list = list[len(list)-maxHistory:]
	}
	return a.update(obj("maintenance", obj("history", list)))
}

func (a *App) runClean(ids []string, done func(any, error)) {
	all := cleanFolders()
	a.once("clean", func() (any, error) {
		return cleanRun(ids, all)
	}, func(v any, err error) {
		if err == nil {
			res := v.(cleanResult)
			err = a.update(obj("maintenance", obj("lastClean", float64(time.Now().UnixMilli()))))
			if err == nil {
				err = a.addHistory("clean", float64(res.Freed))
			}
		}
		if done != nil {
			done(v, err)
			return
		}
		a.runAction(func() error { return err }, false)
	})
}

// RAM Boost : le jeu, le premier plan et Prisme ne sont jamais touchés.
func (a *App) runRamBoost(done func(any, error)) {
	keep := map[uint32]bool{}
	if a.foreground.pid != 0 {
		keep[a.foreground.pid] = true
	}
	if a.boostedPid != 0 {
		keep[a.boostedPid] = true
	}
	games := a.allGames()
	isGame := func(exe string) bool {
		base := strings.ToLower(filepath.Base(exe))
		for _, g := range games {
			if gameMatches(g.Folders, exe) || (g.Exe != nil && strings.ToLower(filepath.Base(*g.Exe)) == base) {
				return true
			}
		}
		return false
	}
	a.once("ram", func() (any, error) {
		return ramBoost(keep, isGame), nil
	}, func(v any, err error) {
		if err == nil {
			err = a.addHistory("ram", float64(v.(trimResult).Freed))
		}
		if done != nil {
			done(v, err)
			return
		}
		a.runAction(func() error { return err }, false)
	})
}

func (a *App) enabledStartupKeys() ([]any, []StartupApp, error) {
	apps, err := a.optimizer.startupApps()
	if err != nil {
		return nil, nil, err
	}
	keys := []any{}
	var on []StartupApp
	for _, ap := range apps {
		if ap.Enabled {
			keys = append(keys, ap.Key)
			on = append(on, ap)
		}
	}
	return keys, on, nil
}

// Bouclier de démarrage : un programme qui s'ajoute au démarrage est signalé (pas coupé sans toi).
func (a *App) checkStartupShield() error {
	keys, apps, err := a.enabledStartupKeys()
	if err != nil {
		return err
	}
	known := a.settings.Any("maintenance.knownStartup")
	if known == nil || !a.settings.Bool("maintenance.shield") {
		return a.update(obj("maintenance", obj("knownStartup", keys)))
	}
	knownSet := map[string]bool{}
	knownList, _ := known.([]any)
	for _, k := range knownList {
		if s, ok := k.(string); ok {
			knownSet[s] = true
		}
	}
	var fresh []StartupApp
	for _, ap := range apps {
		if knownSet[ap.Key] {
			continue
		}
		already := false
		for _, s := range a.shieldAlerts {
			if s.Key == ap.Key {
				already = true
			}
		}
		if !already {
			fresh = append(fresh, ap)
		}
	}
	if len(fresh) > 0 {
		names := make([]string, len(fresh))
		for i, ap := range fresh {
			a.shieldAlerts = append(a.shieldAlerts, shieldAlert{ap.Key, ap.Name, ap.Exe, ap.Editable, time.Now().UnixMilli()})
			names[i] = ap.Name
			if err := a.addHistory("shield", 1); err != nil {
				return err
			}
		}
		text := "Nouveau au démarrage : " + strings.Join(names, ", ") + "."
		a.setNotice("info", text)
		// Jamais de notification pendant une partie : elle attend dans l'appli.
		if a.foreground.game == nil && !a.mainVisible() {
			a.notify("Prisme · Bouclier de démarrage", text)
		}
	}
	return a.update(obj("maintenance", obj("knownStartup", keys)))
}

func (a *App) dismissShield(key string, block bool) error {
	idx := -1
	for i, s := range a.shieldAlerts {
		if s.Key == key {
			idx = i
		}
	}
	if idx < 0 {
		return nil
	}
	if block {
		if err := a.optimizer.setStartup(key, false); err != nil {
			return err
		}
	}
	a.shieldAlerts = append(a.shieldAlerts[:idx:idx], a.shieldAlerts[idx+1:]...)
	keys, _, err := a.enabledStartupKeys()
	if err != nil {
		return err
	}
	return a.update(obj("maintenance", obj("knownStartup", keys)))
}

// Nettoyage auto : une fois par semaine, jamais pendant une partie.
func (a *App) maintenanceTick() {
	if !a.settings.Bool("maintenance.autoClean") || a.foreground.game != nil {
		return
	}
	if last, ok := a.settings.Any("maintenance.lastClean").(float64); ok && time.Since(time.UnixMilli(int64(last))) < autoCleanEvery {
		return
	}
	var ids []string
	for id, on := range a.settings.Map("maintenance.targets") {
		if b, _ := on.(bool); b {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	if len(ids) > 0 {
		a.runClean(ids, nil)
	}
}

func dayKey(t time.Time) string { return t.Format("2006-01-02") }

func (a *App) flushPlaytime() error {
	if a.playtimeSecs < 1 {
		return nil
	}
	now := time.Now()
	today := dayKey(now)
	playtime := a.settings.Map("maintenance.playtime")
	keep := map[string]bool{}
	for i := 0; i < playtimeDays; i++ {
		keep[dayKey(now.AddDate(0, 0, -i))] = true
	}
	patch := map[string]any{}
	for d := range playtime {
		if !keep[d] {
			patch[d] = nil // null efface un jour trop vieux (fusion des réglages)
		}
	}
	prev, _ := playtime[today].(float64)
	patch[today] = math.Round(prev + a.playtimeSecs)
	a.playtimeSecs = 0
	return a.update(obj("maintenance", obj("playtime", patch)))
}

// Bilan des 7 derniers jours.
func (a *App) weekReport() map[string]any {
	since := time.Now().Add(-week).UnixMilli()
	var cleaned, ram, shield float64
	boosts := 0
	for _, e := range a.settings.List("maintenance.history") {
		m := plainMap(e)
		at, _ := m["at"].(float64)
		if int64(at) < since {
			continue
		}
		v, _ := m["value"].(float64)
		switch m["kind"] {
		case "clean":
			cleaned += v
		case "ram":
			ram += v
		case "boost":
			boosts++
		case "shield":
			shield += v
		}
	}
	playtime := a.settings.Map("maintenance.playtime")
	days := make([]map[string]any, 7)
	now := time.Now()
	for i := 0; i < 7; i++ {
		key := dayKey(now.AddDate(0, 0, -(6 - i)))
		secs, _ := playtime[key].(float64)
		if i == 6 {
			secs += a.playtimeSecs
		}
		days[i] = map[string]any{"day": key, "seconds": secs}
	}
	return map[string]any{"cleaned": cleaned, "ram": ram, "boosts": boosts, "shield": shield, "days": days}
}

// Indice Prisme : une note simple sur 100, calculée sur ce que Prisme peut vérifier.
func (a *App) healthScore(junk int64) (map[string]any, error) {
	list, err := a.optimizer.list()
	if err != nil {
		return nil, err
	}
	rec, on := 0, 0
	for _, t := range list {
		if t.Recommended && t.Available {
			rec++
			if t.On {
				on++
			}
		}
	}
	tweakPart := 1.0
	if rec > 0 {
		tweakPart = float64(on) / float64(rec)
	}
	_, enabled, err := a.enabledStartupKeys()
	if err != nil {
		return nil, err
	}
	count := len(enabled)
	startupPart := math.Max(0, math.Min(1, float64(14-count)/10))
	junkPart := math.Max(0, math.Min(1, 1-(float64(junk)-200*(1<<20))/(3*(1<<30))))
	autoOn := 0
	for _, b := range []bool{a.settings.Bool("maintenance.autoClean"), a.settings.Bool("maintenance.shield"), a.settings.Bool("maintenance.ramOnGame") || a.settings.Bool("boost.autoOnGame")} {
		if b {
			autoOn++
		}
	}
	plural := ""
	if count > 1 {
		plural = "s"
	}
	jsRound := func(v float64) int { return int(math.Floor(v + 0.5)) }
	parts := []map[string]any{
		{"id": "tweaks", "label": "Réglages conseillés", "got": jsRound(tweakPart * 40), "max": 40},
		{"id": "startup", "label": "Démarrage léger", "got": jsRound(startupPart * 20), "max": 20, "detail": fmt.Sprintf("%d programme%s au démarrage", count, plural)},
		{"id": "junk", "label": "Fichiers inutiles", "got": jsRound(junkPart * 20), "max": 20},
		{"id": "auto", "label": "Entretien auto", "got": jsRound(float64(autoOn) / 3 * 20), "max": 20},
	}
	score := 0
	for _, p := range parts {
		score += p["got"].(int)
	}
	return map[string]any{"score": score, "parts": parts}, nil
}

// ---------- fenêtres par-dessus le jeu ----------

func (a *App) overlayWanted(kind string) bool {
	if kind == "crosshair" {
		return a.settings.Bool("crosshair.enabled") && (!a.settings.Bool("crosshair.onlyInGame") || a.foreground.game != nil)
	}
	return a.settings.Bool("hud." + kind + ".enabled")
}

// Crée, met à jour ou ferme chaque fenêtre selon les réglages, et démarre les mesures qu'il faut.
func (a *App) syncOverlays() {
	if smokeMode {
		return
	}
	wanted := map[string]bool{}
	for _, k := range append([]string{"crosshair"}, hudKinds...) {
		wanted[k] = a.overlayWanted(k)
	}
	a.overlays.setPadConnected(a.pads.connected())
	a.overlays.sync(overlayConf{
		Theme: a.settings.Map("theme"), Crosshair: a.settings.Map("crosshair"), Hud: a.settings.Map("hud"), Wanted: wanted,
	})
	a.sys.setPingHost(a.settings.Str("hud.pingHost"))
	if a.settings.Bool("hud.perf.enabled") {
		if err := a.sys.start(); err != nil {
			logError("mesures : %v", err)
		}
	} else {
		a.sys.stop()
	}
	if a.settings.Bool("hud.music.enabled") {
		a.media.start()
	} else {
		a.media.stop()
	}
	keys := []string{}
	for _, v := range a.settings.List("hud.keys.keys") {
		if s, ok := v.(string); ok {
			keys = append(keys, s)
		}
	}
	// Touches : lues ici ; manette (overlay ou HUD entrées en mode manette) : par le service manette.
	keysOn := a.settings.Bool("hud.keys.enabled")
	keysPad := a.settings.Str("hud.keys.mode") == "manette"
	a.inputs.configure("clavier", keys)
	if keysOn && !keysPad {
		a.inputs.start()
	} else {
		a.inputs.stop()
	}
	a.pads.setHudWatch(keysOn && keysPad)
	a.rebuildTrayMenu()
}

func (a *App) setOverlayEnabled(kind string, enabled bool) error {
	var err error
	switch {
	case kind == "crosshair":
		err = a.update(obj("crosshair", obj("enabled", enabled)))
	case indexOf(hudKinds, kind) >= 0:
		err = a.update(obj("hud", obj(kind, obj("enabled", enabled))))
	default:
		return fmt.Errorf("Fenêtre inconnue : %s", kind)
	}
	if err != nil {
		return err
	}
	a.syncOverlays()
	return nil
}

func (a *App) setHudEditing(editing bool) {
	a.hudEditing = editing
	a.overlays.setEditing(editing)
}

func (a *App) toggleAllHud() error {
	anyOn := false
	for _, k := range hudKinds {
		if a.settings.Bool("hud." + k + ".enabled") {
			anyOn = true
		}
	}
	patch := map[string]any{}
	for _, k := range hudKinds {
		patch[k] = obj("enabled", !anyOn)
	}
	if err := a.update(obj("hud", patch)); err != nil {
		return err
	}
	a.syncOverlays()
	return nil
}

// ---------- état partagé avec les fenêtres ----------

func (a *App) publicSettings() map[string]any {
	s := a.settings.Get()
	var url any
	if wp, ok := pathGet(s, "theme.wallpaper").(string); ok && wp != "" {
		if st, err := os.Stat(wp); err == nil && !st.IsDir() {
			url = fmt.Sprintf("%s/__fond?v=%d", appOrigin, st.ModTime().UnixMilli())
		}
	}
	s["wallpaperUrl"] = url
	return s
}

type monitorView struct {
	Monitor
	Stretched *stretchState `json:"stretched"`
	Colored   bool          `json:"colored"`
}

func (a *App) publicState() map[string]any {
	mons := make([]monitorView, len(a.monitors))
	for i, m := range a.monitors {
		var st *stretchState
		if v, ok := a.activeStretch[m.ID]; ok {
			vv := v
			st = &vv
		}
		mons[i] = monitorView{m, st, a.colors.isApplied(m.GdiName)}
	}
	var pending any
	if p := a.pending; p != nil {
		pending = map[string]any{"monitorId": p.monitorID, "mode": p.mode, "deadline": p.deadline, "seconds": confirmSeconds, "label": modeLabel(p.mode)}
	}
	var fg any
	if g := a.foreground.game; g != nil {
		fg = map[string]any{"id": g.ID, "name": g.Name}
	}
	var last any
	if a.lastBoost != nil {
		last = a.lastBoost
	}
	var notice any
	if a.notice != nil {
		notice = a.notice
	}
	shield := a.shieldAlerts
	if shield == nil {
		shield = []shieldAlert{}
	}
	gameErrors := a.gameErrors
	if gameErrors == nil {
		gameErrors = []string{}
	}
	return map[string]any{
		"version":         appVersion,
		"settings":        a.publicSettings(),
		"defaults":        settingsDefaults(),
		"monitors":        mons,
		"nvidia":          map[string]any{"available": nvAvailable(), "reason": nvReason()},
		"pending":         pending,
		"games":           a.allGames(),
		"gameErrors":      gameErrors,
		"foreground":      fg,
		"boost":           map[string]any{"closed": a.settings.List("boost.closed"), "last": last, "catalog": boostCatalog, "categories": boostCategoriesJSON()},
		"optimizerBackup": a.optimizer.hasBackup(),
		"hudEditing":      a.hudEditing,
		"exclusiveGame":   a.exclusiveGame,
		"notice":          notice,
		"hotkeyErrors":    a.hotkeys.Errors,
		"update":          a.updater.state,
		"pad":             a.pads.status(),
		"shield":          shield,
	}
}

// Appelé par le pont (réponses) : l'état complet.
func publicState() any {
	if app == nil {
		return nil
	}
	return app.publicState()
}

func (a *App) broadcastState() {
	a.rebuildTrayMenu()
	var targets []*appWindow
	for _, w := range []*appWindow{a.mainWin, a.confirmWin} {
		if w.alive() {
			targets = append(targets, w)
		}
	}
	if len(targets) == 0 {
		return // fenêtre fermée : personne à prévenir, rien à calculer
	}
	text := eventJSON("state", a.publicState())
	if text == "" {
		return
	}
	for _, w := range targets {
		w.post(text)
	}
}

// Plusieurs changements d'affilée ne font qu'un seul envoi, et jamais plus de 30 envois par seconde.
func scheduleBroadcast() {
	a := app
	if a == nil || a.broadcastQueued {
		return
	}
	a.broadcastQueued = true
	wait := time.Until(a.lastBroadcast.Add(broadcastMinMs * time.Millisecond))
	run := func() {
		a.broadcastQueued = false
		a.lastBroadcast = time.Now()
		a.broadcastState()
	}
	if wait <= 0 {
		ui.post(run)
	} else {
		ui.after(uint32(wait.Milliseconds())+1, run)
	}
}

// ---------- RAM de Prisme ----------

// Sans fenêtre ouverte, la mémoire qui ne sert pas est rendue à Windows (le jeu en profite). Prisme n'a
// qu'un processus (plus le navigateur quand une fenêtre est ouverte) : on le vide, ainsi que l'aide musique.
func (a *App) trimSelf() {
	if smokeMode && !ramProbe {
		return
	}
	if a.mainWin.alive() || a.confirmWin.alive() {
		return
	}
	debug.FreeOSMemory() // le tas de Go d'abord, puis la mémoire du processus
	trimSelf()
	if pid := a.media.pid(); pid != 0 {
		trimProcesses([]uint32{uint32(pid)})
	}
}

// ---------- sortie ----------

func (a *App) restoreBeforeExit() {
	if a.restored {
		return
	}
	a.restored = true
	for _, t := range a.timers {
		ui.cancel(t)
	}
	if err := a.colors.restoreAll(); err != nil {
		logError("couleurs : %v", err)
	}
	if err := a.revertAllStretch(); err != nil {
		logError("résolution : %v", err)
	}
	a.sys.stop()
	a.media.stop()
	a.inputs.stop()
	a.pads.stopAll()
	a.overlays.closeAll()
	if err := a.flushPlaytime(); err != nil {
		logError("temps de jeu : %v", err)
	}
	a.hotkeys.unregister()
	if a.tray != nil {
		a.tray.remove()
	}
}

func (a *App) quit() {
	if a.quitting {
		return
	}
	a.quitting = true
	a.restoreBeforeExit()
	for _, w := range []*appWindow{a.confirmWin, a.mainWin} {
		if w.alive() {
			w.destroy()
		}
	}
	a.updater.installOnQuit()
	ui.quit()
}
