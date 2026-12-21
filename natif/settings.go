package main

// Réglages de Prisme, même fichier et mêmes règles que lib/store.js : %APPDATA%\Prisme\settings.json
// (écriture atomique). Chaque changement est un « patch » fusionné en profondeur puis vérifié en entier :
// une valeur invalide est refusée avec un message, l'ancien réglage reste.

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"regexp"
	"sort"
	"strings"
)

var themes = []string{"liquide", "verre", "aurore", "ocean", "braise", "graphite", "soie", "eclipse", "nebuleuse", "lagune", "onyx", "brume", "hiver", "halloween", "image"}
var gradients = []string{"bonbon", "couchant", "lagon", "aurore", "neon", "braise", "givre"}
var scalings = []string{"stretch", "aspect", "center"}

const maxHistory = 200

var dayRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
var hostRe = regexp.MustCompile(`(?i)^[a-z0-9.-]{1,253}$`)

func settingsDefaults() map[string]any {
	crosshair := map[string]any{"enabled": false, "monitor": nil, "onlyInGame": false}
	for k, v := range crosshairDefault() {
		crosshair[k] = v
	}
	return map[string]any{
		"selectedMonitor": nil,
		"color":           map[string]any{"enabled": false, "saturation": 1.0, "monitors": map[string]any{}},
		"stretch":         map[string]any{"monitors": map[string]any{}},
		"crosshair":       crosshair,
		"hud": map[string]any{
			"pingHost": "1.1.1.1",
			"perf":     map[string]any{"enabled": false, "monitor": nil, "x": nil, "y": nil, "anchor": "auto", "scale": 1.0, "opacity": 0.86, "layout": "ligne", "metrics": map[string]any{"cpu": true, "gpu": true, "ram": true, "ping": true, "download": true, "graph": false}},
			"music":    map[string]any{"enabled": false, "monitor": nil, "x": nil, "y": nil, "anchor": "auto", "scale": 1.0, "opacity": 0.86, "lyrics": true},
			"keys":     map[string]any{"enabled": false, "monitor": nil, "x": nil, "y": nil, "anchor": "auto", "scale": 1.0, "opacity": 0.86, "mode": "clavier", "keys": []any{"KeyW", "KeyA", "KeyS", "KeyD", "ShiftLeft", "Space", "Mouse0", "Mouse2"}, "style": "auto", "capture": false},
		},
		"games": map[string]any{"manual": []any{}, "hidden": []any{}, "config": map[string]any{}},
		"boost": map[string]any{"choices": map[string]any{}, "autoOnGame": false, "restoreOnExit": true, "closed": []any{}, "gpuPrefs": map[string]any{}},
		"theme": map[string]any{"id": "verre", "accent": "auto", "glass": 0.6, "wallpaper": nil, "wallpaperDim": 0.45, "wallpaperBlur": 14.0, "motion": true},
		"pad":   map[string]any{"filter": false, "output": "xbox", "disabled": []any{}, "paddles": map[string]any{}},
		"maintenance": map[string]any{
			"autoClean": false, "targets": map[string]any{"temp": true, "shaders": false, "crash": true, "wer": true},
			"ramOnGame": false, "shield": true, "knownStartup": nil, "lastClean": nil, "history": []any{}, "playtime": map[string]any{},
		},
		"hotkeys": map[string]any{"color": "Control+Alt+C", "crosshair": "Control+Alt+X", "hud": "Control+Alt+H", "hudEdit": "Control+Alt+E", "stretch": "Control+Alt+S", "pad": "Control+Alt+M"},
		"app":     map[string]any{"launchAtLogin": false, "closeToTray": true, "autoUpdate": true},
	}
}

// ---------- JSON dynamique ----------

func isPlain(v any) bool { _, ok := v.(map[string]any); return ok }

func deepClone(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[k] = deepClone(x)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = deepClone(x)
		}
		return out
	default:
		return v
	}
}

// Les objets se fusionnent ; les tableaux et les valeurs simples remplacent. null efface une entrée des
// dictionnaires (écrans, jeux). Dictionnaires dont les valeurs ne sont pas des objets : là, null efface
// la clé (ailleurs, null est une valeur).
var nullDeletes = map[string]bool{"pad.paddles": true, "maintenance.playtime": true}

func mergeJSON(target map[string]any, patch map[string]any, at string) map[string]any {
	out := deepClone(target).(map[string]any)
	for key, value := range patch {
		if value == nil && (isPlain(out[key]) || nullDeletes[at]) {
			delete(out, key)
			continue
		}
		pv, pok := value.(map[string]any)
		ov, ook := out[key].(map[string]any)
		if pok && ook {
			next := key
			if at != "" {
				next = at + "." + key
			}
			out[key] = mergeJSON(ov, pv, next)
		} else {
			out[key] = deepClone(value)
		}
	}
	return out
}

// Les réglages d'une ancienne version gardent leurs valeurs, les nouveaux prennent leur défaut.
func withDefaults(defaults any, stored any, present bool) any {
	dm, dok := defaults.(map[string]any)
	sm, sok := stored.(map[string]any)
	if !dok || !sok {
		if !present {
			return deepClone(defaults)
		}
		return stored
	}
	out := deepClone(dm).(map[string]any)
	for key, value := range sm {
		def, known := dm[key]
		if !known {
			continue
		}
		if sub, ok := def.(map[string]any); ok && len(sub) > 0 {
			out[key] = withDefaults(def, value, true)
		} else {
			out[key] = value
		}
	}
	return out
}

// ---------- vérifications ----------

type rule func(any) bool

func isBool(v any) bool { _, ok := v.(bool); return ok }
func isStr(v any) bool  { _, ok := v.(string); return ok }
func isFinite(v any) bool {
	n, ok := v.(float64)
	return ok && !math.IsNaN(n) && !math.IsInf(n, 0)
}
func num(min, max float64) rule {
	return func(v any) bool { n, ok := v.(float64); return ok && isFinite(v) && n >= min && n <= max }
}
func intIn(min, max float64) rule {
	return func(v any) bool { n, ok := v.(float64); return ok && n == math.Trunc(n) && n >= min && n <= max }
}
func optional(r rule) rule { return func(v any) bool { return v == nil || r(v) } }
func oneOf(list []string) rule {
	return func(v any) bool { s, ok := v.(string); return ok && indexOf(list, s) >= 0 }
}

type invalidSetting struct{ what string }

func (e invalidSetting) Error() string { return "Réglage invalide : " + e.what }

func expect(ok bool, what string) {
	if !ok {
		panic(invalidSetting{what})
	}
}

func jsonText(v any) string {
	b, err := json.Marshal(v)
	if err != nil || v == nil && b == nil {
		return "undefined"
	}
	return string(b)
}

type rules = []struct {
	key  string
	rule rule
}

func checkObject(obj any, r rules, where string) {
	m, ok := obj.(map[string]any)
	expect(ok, where)
	for _, x := range r {
		v, present := m[x.key]
		if !present {
			expect(false, fmt.Sprintf("%s.%s = undefined", where, x.key))
		}
		expect(x.rule(v), fmt.Sprintf("%s.%s = %s", where, x.key, jsonText(v)))
	}
}

func plainMap(v any) map[string]any { m, _ := v.(map[string]any); return m }

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

var colorRules = rules{
	{"brightness", num(-0.3, 0.3)}, {"contrast", num(0.5, 1.6)}, {"gamma", num(0.5, 2.2)}, {"red", num(0.5, 1.5)},
	{"green", num(0.5, 1.5)}, {"blue", num(0.5, 1.5)}, {"vibrance", intIn(0, 100)}, {"hue", num(-180, 180)},
	{"curve", func(v any) bool {
		l, ok := v.([]any)
		if !ok || len(l) != 5 {
			return false
		}
		for _, x := range l {
			if !num(0, 1)(x) {
				return false
			}
		}
		return true
	}},
	{"preset", optional(oneOf(presetIDs()))},
}

var stretchRules = rules{{"width", intIn(1, 16384)}, {"height", intIn(1, 16384)}, {"scaling", oneOf(scalings)}}

// Coin choisi dans la page quand le HUD n'a pas été glissé à la main (x, y vides).
var hudAnchors = []string{"auto", "tl", "tc", "tr", "bl", "bc", "br"}

func posRules(extra ...struct {
	key  string
	rule rule
}) rules {
	base := rules{{"enabled", isBool}, {"monitor", optional(isStr)}, {"x", optional(isFinite)}, {"y", optional(isFinite)},
		{"anchor", oneOf(hudAnchors)}, {"scale", num(0.5, 2.5)}, {"opacity", num(0.2, 1)}}
	return append(base, extra...)
}

func strList(v any, each func(string) bool) bool {
	l, ok := v.([]any)
	if !ok {
		return false
	}
	for _, x := range l {
		s, ok := x.(string)
		if !ok || (each != nil && !each(s)) {
			return false
		}
	}
	return true
}

func uniqueStrings(v any) bool {
	l, _ := v.([]any)
	seen := map[string]bool{}
	for _, x := range l {
		s, _ := x.(string)
		if seen[s] {
			return false
		}
		seen[s] = true
	}
	return true
}

func isGameEntry(v any) bool {
	g, ok := v.(map[string]any)
	if !ok {
		return false
	}
	return isStr(g["id"]) && isStr(g["name"]) && isStr(g["source"]) && strList(g["folders"], nil) && optional(isStr)(g["exe"])
}

// Chaque partie est vérifiée à part : au chargement, une partie abîmée reprend son défaut sans perdre le reste.
var settingsSections = map[string]func(s map[string]any){
	"selectedMonitor": func(s map[string]any) { expect(optional(isStr)(s["selectedMonitor"]), "selectedMonitor") },
	"color": func(s map[string]any) {
		checkObject(s["color"], rules{{"enabled", isBool}, {"saturation", num(0, 2)}}, "color")
		mons, ok := plainMap(s["color"])["monitors"].(map[string]any)
		expect(ok, "color.monitors")
		for _, id := range sortedKeys(mons) {
			checkObject(mons[id], colorRules, "color.monitors["+id+"]")
		}
	},
	"stretch": func(s map[string]any) {
		mons, ok := plainMap(s["stretch"])["monitors"].(map[string]any)
		expect(ok, "stretch.monitors")
		for _, id := range sortedKeys(mons) {
			checkObject(mons[id], stretchRules, "stretch.monitors["+id+"]")
		}
	},
	"crosshair": func(s map[string]any) {
		c := plainMap(s["crosshair"])
		expect(c != nil, "crosshair")
		checkObject(c, rules{{"enabled", isBool}, {"monitor", optional(isStr)}, {"onlyInGame", isBool}}, "crosshair")
		expect(crosshairValid(c), "crosshair (forme)")
	},
	"hud": func(s map[string]any) {
		h := plainMap(s["hud"])
		expect(h != nil, "hud")
		host, _ := h["pingHost"].(string)
		expect(hostRe.MatchString(host), "hud.pingHost")
		checkObject(h["perf"], posRules(struct {
			key  string
			rule rule
		}{"layout", oneOf([]string{"ligne", "carte"})}), "hud.perf")
		checkObject(plainMap(h["perf"])["metrics"], rules{{"cpu", isBool}, {"gpu", isBool}, {"ram", isBool}, {"ping", isBool}, {"download", isBool}, {"graph", isBool}}, "hud.perf.metrics")
		checkObject(h["music"], posRules(struct {
			key  string
			rule rule
		}{"lyrics", isBool}), "hud.music")
		checkObject(h["keys"], posRules(struct {
			key  string
			rule rule
		}{"mode", oneOf([]string{"clavier", "manette"})}, struct {
			key  string
			rule rule
		}{"keys", func(v any) bool {
			l, ok := v.([]any)
			return ok && len(l) >= 1 && len(l) <= 16 && strList(v, isKnownKey) && uniqueStrings(v)
		}}, struct {
			key  string
			rule rule
		}{"style", oneOf([]string{"auto", "ps", "xbox"})}, struct {
			key  string
			rule rule
		}{"capture", isBool}), "hud.keys")
	},
	"games": func(s map[string]any) {
		g := plainMap(s["games"])
		expect(g != nil, "games")
		manual, ok := g["manual"].([]any)
		expect(ok, "games.manual")
		for _, m := range manual {
			expect(isGameEntry(m), "games.manual")
		}
		expect(strList(g["hidden"], nil), "games.hidden")
		cfg, ok := g["config"].(map[string]any)
		expect(ok, "games.config")
		for _, id := range sortedKeys(cfg) {
			checkObject(cfg[id], rules{{"autoStretch", isBool}, {"monitor", optional(isStr)}, {"colorPreset", optional(oneOf(presetIDs()))}, {"autoBoost", isBool}}, "games.config["+id+"]")
			st := plainMap(cfg[id])["stretch"]
			ok := st == nil
			if m, isMap := st.(map[string]any); isMap {
				ok = stretchRules[0].rule(m["width"]) && stretchRules[1].rule(m["height"]) && stretchRules[2].rule(m["scaling"])
			}
			expect(ok, "games.config["+id+"].stretch")
		}
	},
	"boost": func(s map[string]any) {
		checkObject(s["boost"], rules{{"autoOnGame", isBool}, {"restoreOnExit", isBool}}, "boost")
		b := plainMap(s["boost"])
		choices, ok := b["choices"].(map[string]any)
		expect(ok, "boost.choices")
		for _, v := range choices {
			expect(isBool(v), "boost.choices")
		}
		closed, ok := b["closed"].([]any)
		expect(ok, "boost.closed")
		for _, c := range closed {
			m, isMap := c.(map[string]any)
			_, argsOK := m["args"].([]any)
			expect(isMap && isStr(m["path"]) && isStr(m["name"]) && argsOK, "boost.closed")
		}
		prefs, ok := b["gpuPrefs"].(map[string]any)
		expect(ok, "boost.gpuPrefs")
		for _, e := range prefs {
			m, isMap := e.(map[string]any)
			_, has := m["previous"]
			expect(isMap && has, "boost.gpuPrefs")
		}
	},
	"theme": func(s map[string]any) {
		checkObject(s["theme"], rules{
			{"id", oneOf(themes)},
			{"accent", func(v any) bool {
				a, ok := v.(string)
				return ok && (a == "auto" || hexColor.MatchString(a) || (strings.HasPrefix(a, "grad:") && indexOf(gradients, a[5:]) >= 0))
			}},
			{"glass", num(0.2, 1)}, {"wallpaper", optional(isStr)}, {"wallpaperDim", num(0, 0.9)}, {"wallpaperBlur", num(0, 40)}, {"motion", isBool},
		}, "theme")
	},
	"pad": func(s map[string]any) {
		checkObject(s["pad"], rules{{"filter", isBool}, {"output", oneOf([]string{"xbox", "ps"})}}, "pad")
		p := plainMap(s["pad"])
		expect(strList(p["disabled"], isPadButton) && uniqueStrings(p["disabled"]), "pad.disabled")
		paddles, ok := p["paddles"].(map[string]any)
		expect(ok, "pad.paddles")
		for k, v := range paddles {
			id, _ := v.(string)
			expect(indexOf(padPaddles, k) >= 0 && isPadButton(id), "pad.paddles")
		}
	},
	"maintenance": func(s map[string]any) {
		checkObject(s["maintenance"], rules{{"autoClean", isBool}, {"ramOnGame", isBool}, {"shield", isBool}, {"lastClean", optional(isFinite)}}, "maintenance")
		m := plainMap(s["maintenance"])
		checkObject(m["targets"], rules{{"temp", isBool}, {"shaders", isBool}, {"crash", isBool}, {"wer", isBool}}, "maintenance.targets")
		expect(m["knownStartup"] == nil || strList(m["knownStartup"], nil), "maintenance.knownStartup")
		hist, ok := m["history"].([]any)
		expect(ok && len(hist) <= maxHistory, "maintenance.history")
		for _, e := range hist {
			h, isMap := e.(map[string]any)
			kind, _ := h["kind"].(string)
			expect(isMap && isFinite(h["at"]) && indexOf([]string{"clean", "ram", "boost", "shield"}, kind) >= 0 && isFinite(h["value"]), "maintenance.history")
		}
		play, ok := m["playtime"].(map[string]any)
		expect(ok, "maintenance.playtime")
		for d, v := range play {
			n, _ := v.(float64)
			expect(dayRe.MatchString(d) && isFinite(v) && n >= 0, "maintenance.playtime")
		}
	},
	"hotkeys": func(s map[string]any) {
		r := rules{}
		for _, k := range []string{"color", "crosshair", "hud", "hudEdit", "stretch", "pad"} {
			r = append(r, struct {
				key  string
				rule rule
			}{k, isStr})
		}
		checkObject(s["hotkeys"], r, "hotkeys")
	},
	"app": func(s map[string]any) {
		checkObject(s["app"], rules{{"launchAtLogin", isBool}, {"closeToTray", isBool}, {"autoUpdate", isBool}}, "app")
	},
}

var sectionOrder = []string{"selectedMonitor", "color", "stretch", "crosshair", "hud", "games", "boost", "theme", "pad", "maintenance", "hotkeys", "app"}

func checkSection(name string, s map[string]any) (err error) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(invalidSetting); ok {
				err = e
				return
			}
			err = fmt.Errorf("Réglage invalide : %v", r)
		}
	}()
	settingsSections[name](s)
	return nil
}

func validateSettings(s map[string]any) error {
	for _, name := range sectionOrder {
		if err := checkSection(name, s); err != nil {
			return err
		}
	}
	return nil
}

// ---------- fichier ----------

type Settings struct {
	file string
	data map[string]any
}

// Lit le fichier ; une partie illisible reprend son défaut (renvoyé dans repaired) au lieu d'empêcher Prisme de démarrer.
func loadSettings(file string) (*Settings, []string) {
	defaults := settingsDefaults()
	stored := map[string]any{}
	var repaired []string
	if raw, err := os.ReadFile(file); err == nil {
		if err := json.Unmarshal(raw, &stored); err != nil {
			_ = os.WriteFile(file+".illisible", raw, 0o644)
			stored = map[string]any{}
			repaired = append(repaired, "fichier")
		}
	}
	data := withDefaults(defaults, stored, true).(map[string]any)
	for _, name := range sectionOrder {
		if err := checkSection(name, data); err != nil {
			data[name] = deepClone(defaults[name])
			repaired = append(repaired, name)
		}
	}
	return &Settings{file: file, data: data}, repaired
}

// Lecture sans copie : ne jamais modifier ce qui est renvoyé.
func (s *Settings) Raw() map[string]any { return s.data }

func (s *Settings) Get() map[string]any { return deepClone(s.data).(map[string]any) }

func (s *Settings) Update(patch map[string]any) error {
	next := mergeJSON(s.data, patch, "")
	if err := validateSettings(next); err != nil {
		return err
	}
	s.data = next
	return writeJSONAtomic(s.file, next, true)
}

func writeJSONAtomic(file string, v any, pretty bool) error {
	var b []byte
	var err error
	if pretty {
		b, err = json.MarshalIndent(v, "", "  ")
	} else {
		b, err = json.Marshal(v)
	}
	if err != nil {
		return err
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

// ---------- lecture pratique par chemin (« hud.perf.enabled ») ----------

func pathGet(root map[string]any, path string) any {
	var cur any = root
	for _, part := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[part]
	}
	return cur
}

func (s *Settings) Any(path string) any     { return pathGet(s.data, path) }
func (s *Settings) Bool(path string) bool   { b, _ := s.Any(path).(bool); return b }
func (s *Settings) Str(path string) string  { v, _ := s.Any(path).(string); return v }
func (s *Settings) Num(path string) float64 { v, _ := s.Any(path).(float64); return v }
func (s *Settings) Map(path string) map[string]any {
	m, _ := s.Any(path).(map[string]any)
	return m
}
func (s *Settings) List(path string) []any { l, _ := s.Any(path).([]any); return l }

// Petit constructeur de patch : obj("color", obj("enabled", true)).
func obj(kv ...any) map[string]any {
	m := make(map[string]any, len(kv)/2)
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i].(string)] = kv[i+1]
	}
	return m
}
