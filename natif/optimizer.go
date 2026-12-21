//go:build windows

package main

// Optimiseur (repris de lib/optimizer.js et lib/system.js) : réglages Windows utiles en jeu, tous faisables
// SANS droits admin. Avant chaque changement, la valeur d'origine est gardée dans optimizer-backup.json :
// chaque réglage s'annule seul, et « Tout annuler » remet tout comme avant.

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	cdmKey          = `HKCU\Software\Microsoft\Windows\CurrentVersion\ContentDeliveryManager`
	advancedKey     = `HKCU\Software\Microsoft\Windows\CurrentVersion\Explorer\Advanced`
	gpuPrefsKey     = `HKCU\Software\Microsoft\DirectX\UserGpuPreferences`
	globalGpuValue  = "DirectXUserGlobalSettings"
	runKey          = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`
	runKeyMachine   = `HKLM\Software\Microsoft\Windows\CurrentVersion\Run`
	approvedKey     = `HKCU\Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved`
	highPerfPlan    = "8c5e7fda-e8bf-4a96-9a85-a6e23a8c635c"
	hotkeyActive    = 0x4
	approvedEnabled = "02"
	approvedOff     = "03"
)

var approvedPadding = strings.Repeat("00", 11)

type regTarget struct {
	Path, Name string
	Value      RegValue
}

func dword(path, name string, data float64) regTarget {
	return regTarget{path, name, RegValue{"dword", data}}
}

type tweak struct {
	ID, Group, Title, Detail string
	Recommended              bool
	Values                   []regTarget
	GpuFlags                 [][2]string
	Spi                      []string
	Power                    string
}

var tweaks = []tweak{
	{ID: "game-mode", Group: "Jeu", Title: "Mode Jeu de Windows", Detail: "Windows donne la priorité au jeu et repousse ses mises à jour pendant que tu joues.", Recommended: true,
		Values: []regTarget{dword(`HKCU\Software\Microsoft\GameBar`, "AutoGameModeEnabled", 1), dword(`HKCU\Software\Microsoft\GameBar`, "AllowAutoGameMode", 1)}},
	{ID: "game-dvr", Group: "Jeu", Title: "Pas d'enregistrement en arrière-plan", Detail: "Coupe l'enregistrement permanent de la Xbox Game Bar, qui coûte des images par seconde.", Recommended: true,
		Values: []regTarget{dword(`HKCU\System\GameConfigStore`, "GameDVR_Enabled", 0), dword(`HKCU\Software\Microsoft\Windows\CurrentVersion\GameDVR`, "AppCaptureEnabled", 0)}},
	{ID: "windowed-games", Group: "Jeu", Title: "Jeux en fenêtre optimisés + fréquence variable", Detail: "Moins de latence en plein écran fenêtré, et G-Sync / FreeSync dans les jeux qui ne le gèrent pas seuls.", Recommended: true,
		GpuFlags: [][2]string{{"SwapEffectUpgradeEnable", "1"}, {"VRROptimizeEnable", "1"}}},
	{ID: "accessibility-keys", Group: "Clavier et souris", Title: "Pas de touches rémanentes en plein match", Detail: "Appuyer 5 fois sur Maj (ou garder Maj droite) n'ouvre plus la fenêtre d'accessibilité.", Recommended: true,
		Spi: []string{"stickyKeys", "filterKeys", "toggleKeys"}},
	{ID: "mouse-acceleration", Group: "Clavier et souris", Title: "Pas d'accélération de la souris", Detail: "Le curseur bouge toujours de la même distance pour le même geste (« Améliorer la précision » décoché).", Recommended: true,
		Spi: []string{"mouse"}},
	{ID: "tips-ads", Group: "Windows", Title: "Pas de pubs ni d'astuces Windows", Detail: "Coupe les suggestions du menu Démarrer, les applis installées en douce et les astuces pop-up.", Recommended: true,
		Values: []regTarget{
			dword(cdmKey, "SubscribedContent-338388Enabled", 0), dword(cdmKey, "SubscribedContent-338389Enabled", 0),
			dword(cdmKey, "SubscribedContent-353694Enabled", 0), dword(cdmKey, "SubscribedContent-353696Enabled", 0),
			dword(cdmKey, "SubscribedContent-310093Enabled", 0), dword(cdmKey, "SystemPaneSuggestionsEnabled", 0),
			dword(cdmKey, "SoftLandingEnabled", 0), dword(cdmKey, "SilentInstalledAppsEnabled", 0),
			dword(advancedKey, "ShowSyncProviderNotifications", 0), dword(advancedKey, "Start_IrisRecommendations", 0),
			dword(`HKCU\Software\Microsoft\Windows\CurrentVersion\UserProfileEngagement`, "ScoobeSystemSettingEnabled", 0),
		}},
	{ID: "background-apps", Group: "Windows", Title: "Applis du Store en pause en arrière-plan", Detail: "Les applis du Microsoft Store ne tournent plus quand elles sont fermées (leurs notifications peuvent attendre).",
		Values: []regTarget{dword(`HKCU\Software\Microsoft\Windows\CurrentVersion\BackgroundAccessApplications`, "GlobalUserDisabled", 1), dword(`HKCU\Software\Microsoft\Windows\CurrentVersion\Search`, "BackgroundAppGlobalToggle", 0)}},
	{ID: "transparency", Group: "Windows", Title: "Sans effets de transparence", Detail: "La barre des tâches et les menus deviennent opaques : un peu moins de travail pour la carte graphique.",
		Values: []regTarget{dword(`HKCU\Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, "EnableTransparency", 0)}},
	{ID: "power-plan", Group: "Énergie", Title: "Plan d'alimentation « Performances élevées »", Detail: "Le processeur ne baisse plus sa vitesse pour économiser. Sur un portable, la batterie dure moins.",
		Power: highPerfPlan},
}

// ---------- paramètres de session (SystemParametersInfo) et plan d'alimentation ----------

type sysAdapter interface {
	spiRead(name string) (any, error)
	spiWrite(name string, value any) error
	spiIsTarget(name string) (bool, error)
	spiSetTarget(name string) error
	activePlan() (string, error)
	planExists(guid string) bool
	setPlan(guid string) error
}

var spiAccess = map[string][3]uint32{ // get, set, taille
	"stickyKeys": {0x003a, 0x003b, 8},
	"filterKeys": {0x0032, 0x0033, 24},
	"toggleKeys": {0x0034, 0x0035, 8},
}

type realSystem struct {
	planText string
	planAt   time.Time
}

func spi(action, uiParam uint32, buf unsafe.Pointer, winIni uint32) error {
	r, _, _ := pSystemParametersInfoW.Call(uintptr(action), uintptr(uiParam), uintptr(buf), uintptr(winIni))
	if r == 0 {
		return fmt.Errorf("Windows a refusé le réglage système 0x%x.", action)
	}
	return nil
}

func readAccess(name string) ([]byte, error) {
	a := spiAccess[name]
	buf := make([]byte, a[2])
	put32(buf, 0, a[2])
	return buf, spi(a[0], a[2], unsafe.Pointer(&buf[0]), 0)
}

func readMouse() ([3]int32, error) {
	var v [3]int32
	err := spi(0x0003, 0, unsafe.Pointer(&v[0]), 0)
	return v, err
}

func writeMouse(v [3]int32) error { return spi(0x0004, 0, unsafe.Pointer(&v[0]), 3) }

func powercfg(args ...string) (string, error) {
	cmd := exec.Command("powercfg.exe", args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	out, err := cmd.Output()
	return string(out), err
}

var guidRe = regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

func (s *realSystem) spiRead(name string) (any, error) {
	if name == "mouse" {
		v, err := readMouse()
		return []any{float64(v[0]), float64(v[1]), float64(v[2])}, err
	}
	b, err := readAccess(name)
	return hex.EncodeToString(b), err
}

func (s *realSystem) spiWrite(name string, value any) error {
	if name == "mouse" {
		l, _ := value.([]any)
		var v [3]int32
		for i := 0; i < 3 && i < len(l); i++ {
			n, _ := l[i].(float64)
			v[i] = int32(n)
		}
		return writeMouse(v)
	}
	str, _ := value.(string)
	b, err := hex.DecodeString(str)
	a := spiAccess[name]
	if err != nil || len(b) != int(a[2]) {
		return fmt.Errorf("Sauvegarde du réglage %s abîmée.", name)
	}
	return spi(a[1], a[2], unsafe.Pointer(&b[0]), 3)
}

func (s *realSystem) spiIsTarget(name string) (bool, error) {
	if name == "mouse" {
		v, err := readMouse()
		return v[2] == 0, err
	}
	b, err := readAccess(name)
	return le32(b, 4)&hotkeyActive == 0, err
}

func (s *realSystem) spiSetTarget(name string) error {
	if name == "mouse" {
		return writeMouse([3]int32{0, 0, 0})
	}
	b, err := readAccess(name)
	if err != nil {
		return err
	}
	put32(b, 4, le32(b, 4)&^hotkeyActive)
	a := spiAccess[name]
	return spi(a[1], a[2], unsafe.Pointer(&b[0]), 3)
}

func (s *realSystem) activePlan() (string, error) {
	out, err := powercfg("/getactivescheme")
	m := guidRe.FindString(out)
	if err != nil || m == "" {
		return "", fmt.Errorf("Plan d'alimentation actif illisible.")
	}
	return strings.ToLower(m), nil
}

func (s *realSystem) planExists(guid string) bool {
	if time.Since(s.planAt) > time.Minute {
		out, _ := powercfg("/list")
		s.planText = strings.ToLower(out)
		s.planAt = time.Now()
	}
	return strings.Contains(s.planText, guid)
}

func (s *realSystem) setPlan(guid string) error {
	_, err := powercfg("/setactive", guid)
	s.planAt = time.Time{}
	if err != nil {
		return fmt.Errorf("Windows a refusé le plan d'alimentation.")
	}
	return nil
}

// Faux système en mémoire pour les tests : ne touche à rien.
type fakeSystem struct{ state map[string]any }

func newFakeSystem() *fakeSystem {
	return &fakeSystem{state: map[string]any{"mouse": []any{6.0, 10.0, 1.0}, "stickyKeys": "08000000fe010000", "filterKeys": "180000007e000000e803000000000000000000000000000000000000"[:48], "toggleKeys": "080000003e000000", "plan": "381b4222-f694-41f0-9685-ff5bb260df2e"}}
}
func (f *fakeSystem) flags(name string) uint32 {
	b, _ := hex.DecodeString(f.state[name].(string))
	return le32(b, 4)
}
func (f *fakeSystem) spiRead(name string) (any, error) { return deepClone(f.state[name]), nil }
func (f *fakeSystem) spiWrite(name string, value any) error {
	f.state[name] = deepClone(value)
	return nil
}
func (f *fakeSystem) spiIsTarget(name string) (bool, error) {
	if name == "mouse" {
		return f.state["mouse"].([]any)[2].(float64) == 0, nil
	}
	return f.flags(name)&hotkeyActive == 0, nil
}
func (f *fakeSystem) spiSetTarget(name string) error {
	if name == "mouse" {
		f.state["mouse"] = []any{0.0, 0.0, 0.0}
		return nil
	}
	b, _ := hex.DecodeString(f.state[name].(string))
	put32(b, 4, le32(b, 4)&^hotkeyActive)
	f.state[name] = hex.EncodeToString(b)
	return nil
}
func (f *fakeSystem) activePlan() (string, error) { return f.state["plan"].(string), nil }
func (f *fakeSystem) planExists(string) bool      { return true }
func (f *fakeSystem) setPlan(g string) error      { f.state["plan"] = g; return nil }

// ---------- DirectXUserGlobalSettings : « Clé=Valeur; » (ordre gardé) ----------

func parseFlags(text string) [][2]string {
	var out [][2]string
	for _, part := range strings.Split(text, ";") {
		kv := strings.SplitN(part, "=", 2)
		if kv[0] == "" {
			continue
		}
		v := ""
		if len(kv) == 2 {
			v = kv[1]
		}
		replaced := false
		for i := range out {
			if out[i][0] == kv[0] {
				out[i][1] = v
				replaced = true
			}
		}
		if !replaced {
			out = append(out, [2]string{kv[0], v})
		}
	}
	return out
}

func formatFlags(flags [][2]string) string {
	var b strings.Builder
	for _, f := range flags {
		b.WriteString(f[0] + "=" + f[1] + ";")
	}
	return b.String()
}

func flagValue(flags [][2]string, key string) (string, bool) {
	for _, f := range flags {
		if f[0] == key {
			return f[1], true
		}
	}
	return "", false
}

// ---------- applis au démarrage ----------

func exeFromCommand(command string) string {
	text := strings.TrimSpace(command)
	if strings.HasPrefix(text, `"`) {
		if end := strings.Index(text[1:], `"`); end >= 0 {
			return text[1 : 1+end]
		}
		return text[1:]
	}
	if m := regexp.MustCompile(`(?i)^(.+?\.exe)\b`).FindStringSubmatch(text); m != nil {
		return m[1]
	}
	return strings.SplitN(text, " ", 2)[0]
}

type StartupApp struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	Exe      string `json:"exe"`
	Enabled  bool   `json:"enabled"`
	Editable bool   `json:"editable"`
}

type TweakInfo struct {
	ID          string `json:"id"`
	Group       string `json:"group"`
	Title       string `json:"title"`
	Detail      string `json:"detail"`
	Recommended bool   `json:"recommended"`
	Available   bool   `json:"available"`
	On          bool   `json:"on"`
	BackedUp    bool   `json:"backedUp"`
}

type savedTweak struct {
	Values []struct {
		Path  string    `json:"path"`
		Name  string    `json:"name"`
		Value *RegValue `json:"value"`
	} `json:"values,omitempty"`
	Gpu      *RegValue      `json:"gpu,omitempty"`
	GpuSaved bool           `json:"-"`
	Spi      map[string]any `json:"spi,omitempty"`
	Power    string         `json:"power,omitempty"`
}

type optimizerBackup struct {
	Tweaks  map[string]*json.RawMessage `json:"tweaks"`
	Startup map[string]*RegValue        `json:"startup"`
}

type Optimizer struct {
	file   string
	backup optimizerBackup
	sys    sysAdapter
}

func newOptimizer(file string, sys sysAdapter) *Optimizer {
	o := &Optimizer{file: file, sys: sys}
	if raw, err := os.ReadFile(file); err == nil {
		_ = json.Unmarshal(raw, &o.backup)
	}
	if o.backup.Tweaks == nil {
		o.backup.Tweaks = map[string]*json.RawMessage{}
	}
	if o.backup.Startup == nil {
		o.backup.Startup = map[string]*RegValue{}
	}
	return o
}

func (o *Optimizer) save() error { return writeJSONAtomic(o.file, o.backup, true) }

func findTweak(id string) (*tweak, error) {
	for i := range tweaks {
		if tweaks[i].ID == id {
			return &tweaks[i], nil
		}
	}
	return nil, fmt.Errorf("Réglage inconnu : %s", id)
}

func (o *Optimizer) isOn(t *tweak) (bool, error) {
	switch {
	case t.Values != nil:
		for _, v := range t.Values {
			cur, err := regRead(v.Path, v.Name)
			if err != nil {
				return false, err
			}
			if cur == nil || cur.Data != v.Value.Data {
				return false, nil
			}
		}
		return true, nil
	case t.GpuFlags != nil:
		cur, err := regRead(gpuPrefsKey, globalGpuValue)
		if err != nil {
			return false, err
		}
		flags := parseFlags(regDataString(cur))
		for _, f := range t.GpuFlags {
			if v, ok := flagValue(flags, f[0]); !ok || v != f[1] {
				return false, nil
			}
		}
		return true, nil
	case t.Spi != nil:
		for _, name := range t.Spi {
			ok, err := o.sys.spiIsTarget(name)
			if err != nil || !ok {
				return false, err
			}
		}
		return true, nil
	case t.Power != "":
		plan, err := o.sys.activePlan()
		return plan == t.Power, err
	}
	return false, fmt.Errorf("Réglage mal défini : %s", t.ID)
}

func (o *Optimizer) available(t *tweak) bool {
	if t.Power != "" {
		return o.sys.planExists(t.Power)
	}
	return true
}

func (o *Optimizer) list() ([]TweakInfo, error) {
	out := make([]TweakInfo, 0, len(tweaks))
	for i := range tweaks {
		t := &tweaks[i]
		avail := o.available(t)
		on := false
		if avail {
			var err error
			if on, err = o.isOn(t); err != nil {
				return nil, err
			}
		}
		_, backed := o.backup.Tweaks[t.ID]
		out = append(out, TweakInfo{t.ID, t.Group, t.Title, t.Detail, t.Recommended, avail, on, backed})
	}
	return out, nil
}

func (o *Optimizer) apply(id string) error {
	t, err := findTweak(id)
	if err != nil {
		return err
	}
	if !o.available(t) {
		return fmt.Errorf("« %s » n'existe pas sur ce PC.", t.Title)
	}
	if _, saved := o.backup.Tweaks[id]; !saved {
		saved := map[string]any{}
		if t.Values != nil {
			list := []any{}
			for _, v := range t.Values {
				cur, err := regRead(v.Path, v.Name)
				if err != nil {
					return err
				}
				list = append(list, map[string]any{"path": v.Path, "name": v.Name, "value": cur})
			}
			saved["values"] = list
		}
		if t.GpuFlags != nil {
			cur, err := regRead(gpuPrefsKey, globalGpuValue)
			if err != nil {
				return err
			}
			saved["gpu"] = cur
		}
		if t.Spi != nil {
			m := map[string]any{}
			for _, name := range t.Spi {
				v, err := o.sys.spiRead(name)
				if err != nil {
					return err
				}
				m[name] = v
			}
			saved["spi"] = m
		}
		if t.Power != "" {
			plan, err := o.sys.activePlan()
			if err != nil {
				return err
			}
			saved["power"] = plan
		}
		raw, _ := json.Marshal(saved)
		msg := json.RawMessage(raw)
		o.backup.Tweaks[id] = &msg
		if err := o.save(); err != nil {
			return err
		}
	}
	for _, v := range t.Values {
		if err := regWrite(v.Path, v.Name, v.Value); err != nil {
			return err
		}
	}
	if t.GpuFlags != nil {
		cur, err := regRead(gpuPrefsKey, globalGpuValue)
		if err != nil {
			return err
		}
		flags := parseFlags(regDataString(cur))
		for _, f := range t.GpuFlags {
			found := false
			for i := range flags {
				if flags[i][0] == f[0] {
					flags[i][1] = f[1]
					found = true
				}
			}
			if !found {
				flags = append(flags, f)
			}
		}
		if err := regWrite(gpuPrefsKey, globalGpuValue, RegValue{"sz", formatFlags(flags)}); err != nil {
			return err
		}
	}
	for _, name := range t.Spi {
		if err := o.sys.spiSetTarget(name); err != nil {
			return err
		}
	}
	if t.Power != "" {
		return o.sys.setPlan(t.Power)
	}
	return nil
}

func (o *Optimizer) undo(id string) error {
	t, err := findTweak(id)
	if err != nil {
		return err
	}
	raw := o.backup.Tweaks[id]
	if raw == nil {
		return nil
	}
	var saved struct {
		Values []struct {
			Path  string    `json:"path"`
			Name  string    `json:"name"`
			Value *RegValue `json:"value"`
		} `json:"values"`
		Gpu   *RegValue      `json:"gpu"`
		Spi   map[string]any `json:"spi"`
		Power string         `json:"power"`
	}
	if err := json.Unmarshal(*raw, &saved); err != nil {
		return fmt.Errorf("Sauvegarde de « %s » abîmée.", t.Title)
	}
	for _, v := range saved.Values {
		if err := regRestore(v.Path, v.Name, v.Value); err != nil {
			return err
		}
	}
	if t.GpuFlags != nil {
		if err := regRestore(gpuPrefsKey, globalGpuValue, saved.Gpu); err != nil {
			return err
		}
	}
	names := make([]string, 0, len(saved.Spi))
	for name := range saved.Spi {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := o.sys.spiWrite(name, saved.Spi[name]); err != nil {
			return err
		}
	}
	if saved.Power != "" {
		if err := o.sys.setPlan(saved.Power); err != nil {
			return err
		}
	}
	delete(o.backup.Tweaks, id)
	return o.save()
}

func approvedPath(kind string) string { return approvedKey + `\` + kind }

func startupFolder() string {
	return filepath.Join(os.Getenv("APPDATA"), "Microsoft", "Windows", "Start Menu", "Programs", "Startup")
}

func (o *Optimizer) startupApps() ([]StartupApp, error) {
	approved := func(kind, name string) bool {
		v, err := regRead(approvedPath(kind), name)
		if err != nil || v == nil {
			return true
		}
		return !strings.HasPrefix(regDataString(v), approvedOff)
	}
	apps := []StartupApp{}
	run, err := regList(runKey)
	if err != nil {
		return nil, err
	}
	for _, v := range run {
		if v.Type != "sz" && v.Type != "expand" {
			continue
		}
		data, _ := v.Data.(string)
		apps = append(apps, StartupApp{Key: "Run|" + v.Name, Name: v.Name, Exe: exeFromCommand(data), Enabled: approved("Run", v.Name), Editable: true})
	}
	if entries, err := os.ReadDir(startupFolder()); err == nil {
		for _, e := range entries {
			if strings.EqualFold(e.Name(), "desktop.ini") {
				continue
			}
			name := strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
			apps = append(apps, StartupApp{Key: "StartupFolder|" + e.Name(), Name: name, Exe: filepath.Join(startupFolder(), e.Name()), Enabled: approved("StartupFolder", e.Name()), Editable: true})
		}
	}
	machine, err := regList(runKeyMachine)
	if err == nil {
		for _, v := range machine {
			if v.Type != "sz" && v.Type != "expand" {
				continue
			}
			data, _ := v.Data.(string)
			apps = append(apps, StartupApp{Key: "Machine|" + v.Name, Name: v.Name, Exe: exeFromCommand(data), Enabled: true, Editable: false})
		}
	}
	return apps, nil
}

func (o *Optimizer) setStartup(key string, enabled bool) error {
	kind, name, _ := strings.Cut(key, "|")
	if kind != "Run" && kind != "StartupFolder" {
		return fmt.Errorf("Cette appli est lancée pour tout le PC : il faut les droits admin pour la couper.")
	}
	if _, saved := o.backup.Startup[key]; !saved {
		cur, err := regRead(approvedPath(kind), name)
		if err != nil {
			return err
		}
		o.backup.Startup[key] = cur
		if err := o.save(); err != nil {
			return err
		}
	}
	code := approvedOff
	if enabled {
		code = approvedEnabled
	}
	return regWrite(approvedPath(kind), name, RegValue{"binary", code + approvedPadding})
}

func (o *Optimizer) undoAll() error {
	var errs []string
	ids := make([]string, 0, len(o.backup.Tweaks))
	for id := range o.backup.Tweaks {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if err := o.undo(id); err != nil {
			errs = append(errs, err.Error())
		}
	}
	keys := make([]string, 0, len(o.backup.Startup))
	for k := range o.backup.Startup {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		kind, name, _ := strings.Cut(key, "|")
		if err := regRestore(approvedPath(kind), name, o.backup.Startup[key]); err != nil {
			errs = append(errs, err.Error())
			continue
		}
		delete(o.backup.Startup, key)
	}
	if err := o.save(); err != nil {
		errs = append(errs, err.Error())
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, " "))
	}
	return nil
}

func (o *Optimizer) hasBackup() bool { return len(o.backup.Tweaks) > 0 || len(o.backup.Startup) > 0 }

// ---------- caches de shaders ----------

func localAppData() string {
	if v := os.Getenv("LOCALAPPDATA"); v != "" {
		return v
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "AppData", "Local")
}

func shaderCacheFolders() []string {
	local := localAppData()
	home, _ := os.UserHomeDir()
	low := filepath.Join(home, "AppData", "LocalLow")
	return []string{
		filepath.Join(local, "D3DSCache"), filepath.Join(local, "NVIDIA", "DXCache"), filepath.Join(local, "NVIDIA", "GLCache"),
		filepath.Join(low, "NVIDIA", "PerDriverVersion", "DXCache"), filepath.Join(low, "NVIDIA", "PerDriverVersion", "GLCache"),
		filepath.Join(local, "AMD", "DxCache"), filepath.Join(local, "AMD", "DxcCache"), filepath.Join(local, "AMD", "VkCache"),
		filepath.Join(local, "AMD", "GLCache"), filepath.Join(local, "Intel", "ShaderCache"),
	}
}

func folderSize(dir string) int64 {
	var total int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}

func shaderCacheSize() int64 {
	var total int64
	for _, d := range shaderCacheFolders() {
		total += folderSize(d)
	}
	return total
}

// Fichiers en cours d'utilisation (jeu ouvert) : laissés en place, comptés à part.
func emptyFolder(dir string) (freed int64, locked int) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, 0
	}
	for _, e := range entries {
		full := filepath.Join(dir, e.Name())
		if e.Type()&fs.ModeSymlink != 0 {
			continue
		}
		if e.IsDir() {
			f, l := emptyFolder(full)
			freed += f
			locked += l
			os.Remove(full)
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if os.Remove(full) == nil {
			freed += info.Size()
		} else {
			locked++
		}
	}
	return
}

func cleanShaderCache() map[string]any {
	var freed int64
	locked := 0
	for _, d := range shaderCacheFolders() {
		f, l := emptyFolder(d)
		freed += f
		locked += l
	}
	return map[string]any{"freed": freed, "locked": locked}
}
