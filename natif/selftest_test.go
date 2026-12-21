//go:build windows

package main

// Auto-tests (reprise de scripts/selftest.js) SANS RIEN CHANGER au PC : lectures seules, résolutions en
// mode « test » (CDS_TEST), registre dans une branche jetable (HKCU\Software\Prisme-Test, effacée à la
// fin), système simulé, fichiers dans un dossier temporaire. Jamais pendant une partie.
//
//   go test -count=1 -v .

import (
	"bytes"
	"crypto/sha512"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

var uiReady = make(chan struct{})

func TestMain(m *testing.M) {
	for _, p := range listProcesses() {
		if strings.EqualFold(p.Exe, "RocketLeague.exe") && os.Getenv("PRISME_TEST_FORCE") == "" {
			fmt.Println("Rocket League tourne : tests remis à plus tard.")
			os.Exit(2)
		}
	}
	uiFS = pagesFS()
	go func() {
		ui.start() // fil de l'interface des tests (minuteurs, messages)
		close(uiReady)
		ui.run()
	}()
	<-uiReady
	code := m.Run()
	os.Exit(code)
}

// Lance fn sur le fil de l'interface et attend la fin.
func onUI(fn func()) {
	done := make(chan struct{})
	ui.post(func() {
		defer close(done)
		fn()
	})
	<-done
}

func monitorsOrFail(t *testing.T) []Monitor {
	t.Helper()
	list, err := listMonitors()
	if err != nil || len(list) == 0 {
		t.Fatalf("écrans illisibles : %v", err)
	}
	return list
}

func screenLine(list []Monitor) string {
	parts := make([]string, len(list))
	for i, m := range list {
		parts[i] = fmt.Sprintf("%s %dx%d@%d", m.GdiName, m.Current.Width, m.Current.Height, m.Current.Refresh)
	}
	return strings.Join(parts, ", ")
}

func TestSelf(t *testing.T) {
	before := screenLine(monitorsOrFail(t))
	tmp := t.TempDir()

	t.Run("écrans : liste + résolution normale", func(t *testing.T) {
		for _, m := range monitorsOrFail(t) {
			if m.Normal.Width <= 0 || len(m.Modes) == 0 {
				t.Fatalf("%s : résolution normale ou modes manquants", m.GdiName)
			}
			t.Logf("%s « %s » %dx%d@%d (normale %dx%d)", m.GdiName, m.Name, m.Current.Width, m.Current.Height, m.Current.Refresh, m.Normal.Width, m.Normal.Height)
		}
	})

	t.Run("résolution étirée : Windows accepte 1440x1080 (validation seule)", func(t *testing.T) {
		for _, m := range monitorsOrFail(t) {
			refresh := bestRefresh(m, 1440, 1080)
			if refresh == 0 {
				t.Logf("%s : 1440x1080 absente", m.GdiName)
				continue
			}
			for _, scaling := range []string{"stretch", "center"} {
				if err := testMode(m.GdiName, stretchMode{1440, 1080, refresh, scaling}, m.Normal); err != nil {
					t.Fatalf("%s %s : %v", m.GdiName, scaling, err)
				}
			}
			t.Logf("%s : ok @%d Hz", m.GdiName, refresh)
		}
	})

	t.Run("résolution inexistante refusée", func(t *testing.T) {
		m := monitorsOrFail(t)[0]
		if err := testMode(m.GdiName, stretchMode{1234, 567, 61, "stretch"}, m.Normal); err == nil {
			t.Fatal("1234x567@61 aurait dû être refusée")
		}
	})

	t.Run("couleurs : rampe neutre = identité, réglages bornés", func(t *testing.T) {
		ramp := gammaRamp(colorParamsFrom(baseColor()))
		for i := 0; i < 256; i++ {
			if int(ramp[i]) != i*257 {
				t.Fatalf("rampe neutre : %d -> %d", i, ramp[i])
			}
		}
		bright := gammaRamp(colorParamsFrom(withColor(map[string]any{"gamma": 1.3, "contrast": 1.1})))
		for i := 1; i < 768; i++ {
			if i%256 != 0 && bright[i] < bright[i-1] {
				t.Fatalf("rampe décroissante en %d", i)
			}
		}
	})

	t.Run("couleurs : lecture de la rampe de chaque écran", func(t *testing.T) {
		for _, m := range monitorsOrFail(t) {
			r, err := readRamp(m.GdiName)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("%s %d→%d", m.GdiName, binary.LittleEndian.Uint16(r[0:]), binary.LittleEndian.Uint16(r[510:]))
		}
	})

	t.Run("NVIDIA : éclat et teinte (lecture)", func(t *testing.T) {
		if !nvAvailable() {
			t.Logf("indisponible (%v)", nvReason())
			return
		}
		for _, m := range monitorsOrFail(t) {
			v, err := nvReadVibrance(m.GdiName)
			if err != nil {
				t.Fatal(err)
			}
			h, _, err := nvReadHue(m.GdiName)
			if err != nil {
				t.Fatal(err)
			}
			if v.Max <= v.Min {
				t.Fatalf("éclat : bornes %d-%d", v.Min, v.Max)
			}
			t.Logf("%s éclat %d (%d-%d, défaut %d) teinte %d°", m.GdiName, v.Current, v.Min, v.Max, v.Def, h)
		}
	})

	regTestRoot = `Software\Prisme-Test`
	t.Run("registre : écrire / lire / lister / remettre (branche jetable)", func(t *testing.T) {
		key := `HKCU\Software\Demo`
		must := func(err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
		}
		if v, _ := regRead(key, "A"); v != nil {
			t.Fatal("A existe déjà")
		}
		must(regWrite(key, "A", RegValue{"dword", 7.0}))
		must(regWrite(key, "B", RegValue{"sz", "texte é"}))
		must(regWrite(key, "C", RegValue{"binary", "0300ff"}))
		for name, want := range map[string]RegValue{"A": {"dword", 7.0}, "B": {"sz", "texte é"}, "C": {"binary", "0300ff"}} {
			got, err := regRead(key, name)
			must(err)
			if got == nil || !reflect.DeepEqual(*got, want) {
				t.Fatalf("%s : %v au lieu de %v", name, got, want)
			}
		}
		list, err := regList(key)
		must(err)
		if len(list) != 3 {
			t.Fatalf("%d valeurs listées", len(list))
		}
		must(regRestore(key, "A", nil))
		if v, _ := regRead(key, "A"); v != nil {
			t.Fatal("A n'a pas été effacée")
		}
		if regWrite(`HKLM\Software\X`, "Y", RegValue{"dword", 1.0}) == nil {
			t.Fatal("HKLM aurait dû être refusé")
		}
	})

	t.Run("optimiseur : appliquer puis annuler remet tout exactement", func(t *testing.T) {
		sys := newFakeSystem()
		initial := deepClone(map[string]any(sys.state))
		gameBar := `HKCU\Software\Microsoft\GameBar`
		gpu := `HKCU\Software\Microsoft\DirectX\UserGpuPreferences`
		_ = regWrite(gameBar, "AutoGameModeEnabled", RegValue{"dword", 0.0})
		_ = regWrite(gpu, "DirectXUserGlobalSettings", RegValue{"sz", "AutoHDREnable=1;"})
		file := filepath.Join(tmp, "backup.json")
		opt := newOptimizer(file, sys)
		list, err := opt.list()
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, tw := range list {
			if tw.Available {
				ids = append(ids, tw.ID)
			}
		}
		if len(ids) != len(tweaks) {
			t.Fatalf("%d réglages disponibles sur %d", len(ids), len(tweaks))
		}
		for _, id := range ids {
			if err := opt.apply(id); err != nil {
				t.Fatalf("%s : %v", id, err)
			}
		}
		list, _ = opt.list()
		for _, tw := range list {
			if !tw.On {
				t.Fatalf("%s pas actif", tw.ID)
			}
		}
		if v, _ := regRead(gpu, "DirectXUserGlobalSettings"); v == nil || v.Data != "AutoHDREnable=1;SwapEffectUpgradeEnable=1;VRROptimizeEnable=1;" {
			t.Fatalf("DirectX : %v", v)
		}
		again := newOptimizer(file, sys) // Prisme relancé entre-temps : relit la sauvegarde
		if err := again.undoAll(); err != nil {
			t.Fatal(err)
		}
		list, _ = again.list()
		for _, tw := range list {
			if tw.On {
				t.Fatalf("%s encore actif", tw.ID)
			}
		}
		if v, _ := regRead(gameBar, "AutoGameModeEnabled"); v == nil || v.Data != 0.0 {
			t.Fatalf("AutoGameModeEnabled : %v", v)
		}
		if v, _ := regRead(gameBar, "AllowAutoGameMode"); v != nil {
			t.Fatalf("AllowAutoGameMode : %v", v)
		}
		if v, _ := regRead(gpu, "DirectXUserGlobalSettings"); v == nil || v.Data != "AutoHDREnable=1;" {
			t.Fatalf("DirectX après : %v", v)
		}
		if !reflect.DeepEqual(map[string]any(sys.state), initial) {
			t.Fatalf("système simulé changé : %v", sys.state)
		}
		if again.hasBackup() {
			t.Fatal("sauvegarde restante")
		}
		t.Logf("%d réglages", len(ids))
	})

	t.Run("optimiseur : applis au démarrage (couper / remettre)", func(t *testing.T) {
		_ = regWrite(`HKCU\Software\Microsoft\Windows\CurrentVersion\Run`, "DemoApp", RegValue{"sz", `"C:\Demo\demo.exe" --tray`})
		opt := newOptimizer(filepath.Join(tmp, "backup2.json"), newFakeSystem())
		find := func() *StartupApp {
			apps, err := opt.startupApps()
			if err != nil {
				t.Fatal(err)
			}
			for i := range apps {
				if apps[i].Name == "DemoApp" {
					return &apps[i]
				}
			}
			return nil
		}
		a := find()
		if a == nil || !a.Enabled || a.Exe != `C:\Demo\demo.exe` {
			t.Fatalf("DemoApp : %+v", a)
		}
		if err := opt.setStartup(a.Key, false); err != nil {
			t.Fatal(err)
		}
		if find().Enabled {
			t.Fatal("toujours actif")
		}
		if err := opt.undoAll(); err != nil {
			t.Fatal(err)
		}
		if !find().Enabled {
			t.Fatal("pas remis")
		}
	})
	if err := regDeleteTestRoot(); err != nil {
		t.Errorf("branche de test : %v", err)
	}
	regTestRoot = ""

	t.Run("optimiseur : état réel du PC (lecture seule)", func(t *testing.T) {
		file := filepath.Join(tmp, "real.json")
		opt := newOptimizer(file, &realSystem{})
		list, err := opt.list()
		if err != nil {
			t.Fatal(err)
		}
		startup, err := opt.startupApps()
		if err != nil {
			t.Fatal(err)
		}
		cache := shaderCacheSize()
		if _, err := os.Stat(file); err == nil {
			t.Fatal("une sauvegarde a été écrite : quelque chose a changé")
		}
		on := 0
		for _, tw := range list {
			if tw.On {
				on++
			}
		}
		t.Logf("%d/%d déjà actifs, %d applis au démarrage, caches %d Mo", on, len(list), len(startup), cache>>20)
	})

	t.Run("jeux installés", func(t *testing.T) {
		found, errs := detectGames()
		if len(errs) > 0 {
			t.Fatal(strings.Join(errs, " "))
		}
		var names []string
		for _, g := range found {
			names = append(names, fmt.Sprintf("%s (%s)", g.Name, g.Source))
		}
		t.Log(strings.Join(names, ", "))
	})

	t.Run("programmes : liste, premier plan, fenêtres visibles", func(t *testing.T) {
		list := listProcesses()
		if len(list) <= 10 {
			t.Fatalf("%d programmes", len(list))
		}
		self := exePath(uint32(os.Getpid()))
		if !strings.HasSuffix(strings.ToLower(self), ".exe") {
			t.Fatalf("exe de ce test : %q", self)
		}
		if processMemory(uint32(os.Getpid())) <= 0 {
			t.Fatal("mémoire de ce test illisible")
		}
		fg := foregroundPid()
		t.Logf("%d programmes, %d avec fenêtre, premier plan : %s", len(list), len(pidsWithVisibleWindows()), filepath.Base(exePath(fg)))
	})

	t.Run("Game Boost : ce qui serait fermé (rien n'est fermé)", func(t *testing.T) {
		for _, f := range boostScan() {
			t.Logf("%s%s %d Mo", f.Name, map[bool]string{true: "", false: " (protégé)"}[f.Closable], f.Memory>>20)
		}
	})

	t.Run("HUD performance : CPU, GPU, RAM, ping, débit", func(t *testing.T) {
		var mu sync.Mutex
		var last *Stats
		var m *SystemMonitor
		var startErr error
		onUI(func() {
			m = newSystemMonitor(func(s Stats) { mu.Lock(); last = &s; mu.Unlock() })
			startErr = m.start()
		})
		if startErr != nil {
			t.Fatal(startErr)
		}
		time.Sleep(4300 * time.Millisecond)
		onUI(m.stop)
		mu.Lock()
		defer mu.Unlock()
		if last == nil || last.CPU == nil || last.RAMUsed == nil || *last.RAMUsed <= 0 {
			t.Fatalf("mesures incomplètes : %+v", last)
		}
		gpu, ping := "—", "—"
		if last.GPU != nil {
			gpu = fmt.Sprintf("%.0f", *last.GPU)
		}
		if last.Ping != nil {
			ping = fmt.Sprintf("%.0f", *last.Ping)
		}
		t.Logf("CPU %.0f %%, GPU %s %%, RAM %.1f Go, ping %s ms", *last.CPU, gpu, *last.RAMUsed/(1<<30), ping)
	})

	t.Run("paroles LRC", func(t *testing.T) {
		lines := parseLrc("[00:12.50]Bonjour\n[01:02.00][01:30.10]Refrain\n[ar:x]")
		want := []lrcLine{{12.5, "Bonjour"}, {62, "Refrain"}, {90.1, "Refrain"}}
		if !reflect.DeepEqual(lines, want) {
			t.Fatalf("%v", lines)
		}
	})

	t.Run("musique en cours (contrôles multimédias Windows)", func(t *testing.T) {
		got := make(chan mediaCurrent, 64)
		var w *MediaWatcher
		onUI(func() {
			w = newMediaWatcher(func(c mediaCurrent) { got <- c })
			w.start()
		})
		defer onUI(w.stop)
		var last *mediaCurrent
		select {
		case c := <-got:
			last = &c
		case <-time.After(10 * time.Second):
			t.Fatal("le lecteur PowerShell n'a pas répondu")
		}
		time.Sleep(2500 * time.Millisecond)
		for len(got) > 0 {
			c := <-got
			last = &c
		}
		if last.Track == nil {
			t.Log("aucune musique en cours")
			return
		}
		t.Logf("« %s » — %s (lecture %v), pochette %v", last.Track.Title, last.Track.Artist, last.Track.Playing, last.Cover != nil)
	})

	t.Run("manette (lecture)", func(t *testing.T) {
		if pad := readXInput(); pad != nil {
			t.Logf("manette %d", pad.Slot)
		} else {
			t.Log("aucune manette XInput branchée")
		}
	})

	t.Run("viseur : 15 styles, code de partage aller-retour", func(t *testing.T) {
		if len(crosshairStyles) != 15 {
			t.Fatalf("%d styles", len(crosshairStyles))
		}
		for _, style := range crosshairStyles {
			c := crosshairDefault()
			c["style"], c["color"], c["rotation"], c["gap"] = style, "#ff00aa", 45.0, 3.5
			if !crosshairValid(c) {
				t.Fatalf("%s invalide", style)
			}
			back, err := crosshairDecode(crosshairEncode(c))
			if err != nil || !reflect.DeepEqual(back, c) {
				t.Fatalf("%s : aller-retour %v -> %v (%v)", style, c, back, err)
			}
			if crosshairExtent(crosshairFrom(c)) <= 8 {
				t.Fatalf("%s trop petit", style)
			}
			if img := renderCrosshair(crosshairFrom(c)); img == nil || img.Bounds().Empty() {
				t.Fatalf("%s : dessin vide", style)
			}
		}
		if _, err := crosshairDecode("PR1-zz"); err == nil {
			t.Fatal("code abîmé accepté")
		}
		t.Log(crosshairEncode(crosshairDefault()))
	})

	t.Run("réglages : défauts, fusion, refus d'une valeur invalide", func(t *testing.T) {
		file := filepath.Join(tmp, "settings.json")
		s, _ := loadSettings(file)
		eclat := deepClone(colorPresets[1].Values).(map[string]any)
		eclat["preset"] = "eclat"
		mustUpdate(t, s, obj("color", obj("monitors", obj("a", eclat))))
		mustUpdate(t, s, obj("hud", obj("perf", obj("metrics", obj("graph", true)))))
		if !s.Bool("hud.perf.metrics.cpu") {
			t.Fatal("défaut perdu à la fusion")
		}
		if s.Update(obj("crosshair", obj("size", 999.0))) == nil {
			t.Fatal("taille 999 acceptée")
		}
		if s.Num("crosshair.size") != crosshairDefault()["size"] {
			t.Fatal("valeur refusée enregistrée quand même")
		}
		mustUpdate(t, s, obj("color", obj("monitors", obj("a", nil))))
		if len(s.Map("color.monitors")) != 0 {
			t.Fatal("null n'efface pas")
		}
		again, _ := loadSettings(file)
		if !again.Bool("hud.perf.metrics.graph") {
			t.Fatal("pas relu depuis le disque")
		}
	})

	t.Run("manette : lecture DS4/DualSense, touches coupées, rapports Xbox et PS", func(t *testing.T) {
		buf := make([]byte, 64)
		copy(buf, []byte{0x01, 0, 0, 128, 128, 0x07 | 0x20, 0x01 | 0x08, 0x01, 0, 200})
		s := parseDs4(buf, len(buf))
		if s == nil {
			t.Fatal("rapport DS4 refusé")
		}
		if got := padIdsOf(s.Mask); !reflect.DeepEqual(got, []string{"cross", "l1", "r2", "ps", "up", "left"}) {
			t.Fatalf("touches : %v", got)
		}
		if s.LX != 0 || s.R2 != 200 {
			t.Fatalf("axes : lx %d r2 %d", s.LX, s.R2)
		}
		cut := applyPadMask(*s, padMaskOf([]string{"r2", "left"}))
		if got := padIdsOf(cut.Mask); !reflect.DeepEqual(got, []string{"cross", "l1", "ps", "up"}) {
			t.Fatalf("coupées : %v", got)
		}
		if cut.R2 != 0 {
			t.Fatal("gâchette coupée encore active")
		}
		x := make([]byte, 12)
		xusbReport(cut, x)
		if binary.LittleEndian.Uint16(x) != 0x0001|0x1000|0x0100|0x0400 {
			t.Fatalf("boutons Xbox %04x", binary.LittleEndian.Uint16(x))
		}
		if int16(binary.LittleEndian.Uint16(x[4:])) != -32768 || int16(binary.LittleEndian.Uint16(x[6:])) != 32767 {
			t.Fatal("axes Xbox")
		}
		d := make([]byte, 10)
		ds4Report(cut, d)
		if binary.LittleEndian.Uint16(d[4:])&0x0f != 0 {
			t.Fatal("chapeau PS : haut attendu")
		}
		ds4Report(padState{LX: 128, LY: 128, RX: 128, RY: 128}, d)
		if binary.LittleEndian.Uint16(d[4:])&0x0f != 8 {
			t.Fatal("chapeau PS : neutre attendu")
		}
		edge := make([]byte, 64)
		copy(edge, []byte{0x01, 128, 128, 128, 128, 0, 0, 0, 0x08, 0, 0x40})
		if ds := parseDualSense(edge, len(edge)); ds == nil || !reflect.DeepEqual(padIdsOf(ds.Mask), []string{"pl"}) {
			t.Fatalf("DualSense Edge : %+v", ds)
		}
		if parseDs4([]byte{0x05, 1, 2}, 3) != nil {
			t.Fatal("rapport inconnu accepté")
		}
		t.Logf("%d touches", len(padIDs))
	})

	t.Run("réglages : manette et entretien validés", func(t *testing.T) {
		s, _ := loadSettings(filepath.Join(tmp, "settings-pad.json"))
		mustUpdate(t, s, obj("pad", obj("disabled", []any{"cross", "pl"}, "paddles", obj("p1", "cross"), "output", "ps")))
		for _, bad := range []map[string]any{
			obj("pad", obj("disabled", []any{"nope"})),
			obj("pad", obj("disabled", []any{"cross", "cross"})),
			obj("pad", obj("paddles", obj("p9", "cross"))),
			obj("pad", obj("output", "wii")),
			obj("maintenance", obj("playtime", obj("hier", 1.0))),
			obj("maintenance", obj("history", []any{obj("at", 1.0, "kind", "pirate", "value", 1.0)})),
		} {
			if s.Update(bad) == nil {
				t.Fatalf("accepté : %v", bad)
			}
		}
		mustUpdate(t, s, obj("pad", obj("paddles", obj("p1", nil))))
		if len(s.Map("pad.paddles")) != 0 {
			t.Fatal("palette pas effacée")
		}
		mustUpdate(t, s, obj("maintenance", obj("playtime", obj("2026-12-10", 3600.0, "2026-12-11", 60.0))))
		mustUpdate(t, s, obj("maintenance", obj("playtime", obj("2026-12-10", nil))))
		if !reflect.DeepEqual(s.Map("maintenance.playtime"), map[string]any{"2026-12-11": 60.0}) {
			t.Fatalf("temps de jeu : %v", s.Map("maintenance.playtime"))
		}
		if s.Bool("maintenance.targets.shaders") {
			t.Fatal("caches de shaders cochés par défaut")
		}
		mustUpdate(t, s, obj("hud", obj("perf", obj("monitor", nil)))) // ailleurs, null reste une valeur
		if _, ok := s.Map("hud.perf")["monitor"]; !ok {
			t.Fatal("monitor effacé")
		}
	})

	t.Run("nettoyage : vieux fichiers seulement, dossier de test", func(t *testing.T) {
		dir := filepath.Join(tmp, "junk")
		_ = os.MkdirAll(filepath.Join(dir, "sub"), 0o755)
		write := func(name string, size int, old bool) {
			p := filepath.Join(dir, name)
			_ = os.WriteFile(p, make([]byte, size), 0o644)
			if old {
				at := time.Now().Add(-72 * time.Hour)
				_ = os.Chtimes(p, at, at)
			}
		}
		write("old.tmp", 5000, true)
		write(filepath.Join("sub", "old2.tmp"), 3000, true)
		write("new.tmp", 700, false)
		all := map[string]cleanTarget{"temp": {dirs: []string{dir}, minAge: 24 * time.Hour}}
		if got := cleanScan([]string{"temp"}, all); got["temp"] != 8000 {
			t.Fatalf("taille : %v", got)
		}
		r, err := cleanRun([]string{"temp"}, all)
		if err != nil || r.Freed != 8000 {
			t.Fatalf("nettoyé : %+v %v", r, err)
		}
		if _, err := os.Stat(filepath.Join(dir, "new.tmp")); err != nil {
			t.Fatal("fichier récent effacé")
		}
		if _, err := os.Stat(filepath.Join(dir, "sub")); err == nil {
			t.Fatal("dossier vide resté")
		}
		if _, err := cleanRun([]string{"system32"}, all); err == nil {
			t.Fatal("cible inconnue acceptée")
		}
		sizes := cleanScan(cleanOrder, cleanFolders())
		var parts []string
		for _, id := range cleanOrder {
			parts = append(parts, fmt.Sprintf("%s %d Mo", id, sizes[id]>>20))
		}
		t.Logf("sur ce PC (lecture seule) : %s", strings.Join(parts, ", "))
	})

	t.Run("RAM Boost : jeu, ses enfants et Windows protégés (liste simulée)", func(t *testing.T) {
		list := []procInfo{
			{10, 1, "RocketLeague.exe"}, {11, 10, "CrashHelper.exe"}, {12, 11, "webhelper.exe"},
			{20, 1, "explorer.exe"}, {21, 1, "chrome.exe"}, {22, 1, "Discord.exe"}, {30, 1, "prisme.exe"},
		}
		picked := pickTargets(list, map[uint32]bool{22: true}, func(exe string) bool { return exe == "RocketLeague.exe" }, 30)
		if len(picked) != 1 || picked[0].PID != 21 {
			t.Fatalf("choisis : %+v", picked)
		}
		total, avail := memoryStatus()
		if !(total > avail && avail > 0) {
			t.Fatalf("mémoire %d / %d", avail, total)
		}
		t.Logf("mémoire libre %d / %d Go (rien vidé)", avail>>30, total>>30)
	})

	t.Run("latence moteur : une ligne changée puis remise à l'octet près (fichiers de test)", func(t *testing.T) {
		ini := "[Core.System]\r\nPaths=..\r\n\r\n[SystemSettings]\r\nFullscreen=True\r\nOneFrameThreadLag=True\r\nVSync=False\r\n"
		if v := iniRead(ini, "SystemSettings", "OneFrameThreadLag"); v == nil || *v != "True" {
			t.Fatalf("lecture : %v", v)
		}
		text, prev := iniWrite(ini, "SystemSettings", "OneFrameThreadLag", "False")
		if text != strings.Replace(ini, "OneFrameThreadLag=True", "OneFrameThreadLag=False", 1) {
			t.Fatalf("écriture : %q", text)
		}
		if iniRestore(text, "SystemSettings", "OneFrameThreadLag", prev) != ini {
			t.Fatal("pas remis à l'octet près")
		}
		added, prevAdded := iniWrite("[/Script/Engine.RendererSettings]\nr.X=1\n", "SystemSettings", "r.OneFrameThreadLag", "0")
		if added != "[/Script/Engine.RendererSettings]\nr.X=1\n[SystemSettings]\nr.OneFrameThreadLag=0\n" {
			t.Fatalf("ajout : %q", added)
		}
		if got := iniRestore(added, "SystemSettings", "r.OneFrameThreadLag", prevAdded); got != "[/Script/Engine.RendererSettings]\nr.X=1\n[SystemSettings]\n" {
			t.Fatalf("retrait : %q", got)
		}

		docs, local := filepath.Join(tmp, "docs"), filepath.Join(tmp, "local")
		rlFile := filepath.Join(docs, "My Games", "Rocket League", "TAGame", "Config", "TASystemSettings.ini")
		ueFile := filepath.Join(local, "MonJeu", "Saved", "Config", "Windows", "Engine.ini")
		skipFile := filepath.Join(local, "FortniteGame", "Saved", "Config", "Windows", "Engine.ini")
		for _, f := range []string{rlFile, ueFile, skipFile} {
			_ = os.MkdirAll(filepath.Dir(f), 0o755)
		}
		_ = os.WriteFile(rlFile, []byte(ini), 0o644)
		_ = os.WriteFile(ueFile, []byte("[Core.Log]\n"), 0o644)
		_ = os.WriteFile(skipFile, nil, 0o644)
		running := true
		e := newEngineTweaks(filepath.Join(tmp, "engine-backup.json"), docs, local, func(string) bool { return running })
		var ids []string
		for _, g := range e.list() {
			ids = append(ids, g["id"].(string))
		}
		if !reflect.DeepEqual(ids, []string{"rocketleague", "ue:monjeu"}) {
			t.Fatalf("jeux : %v", ids)
		}
		if err := e.apply("rocketleague"); err == nil || !regexp.MustCompile(`Ferme Rocket League`).MatchString(err.Error()) {
			t.Fatalf("jeu ouvert : %v", err)
		}
		running = false
		for _, id := range ids {
			if err := e.apply(id); err != nil {
				t.Fatal(err)
			}
		}
		for _, g := range e.list() {
			if g["on"] != true || g["backedUp"] != true {
				t.Fatalf("%v", g)
			}
		}
		for _, id := range ids {
			if err := e.undo(id); err != nil {
				t.Fatal(err)
			}
		}
		if raw, _ := os.ReadFile(rlFile); string(raw) != ini {
			t.Fatalf("Rocket League : %q", raw)
		}
		if raw, _ := os.ReadFile(ueFile); string(raw) != "[Core.Log]\n[SystemSettings]\n" {
			t.Fatalf("Unreal : %q", raw)
		}
		realDocs, _ := windows.KnownFolderPath(windows.FOLDERID_Documents, 0)
		var names []string
		for _, g := range findEngineGames(realDocs, localAppData()) {
			names = append(names, g.Name)
		}
		t.Logf("sur ce PC (lecture seule) : %s", strings.Join(names, ", "))
	})

	t.Run("manette : service en arrière-plan (sans ouvrir la manette)", func(t *testing.T) {
		done := make(chan struct{})
		var p *PadService
		onUI(func() {
			p = newPadService(func(padState) {}, func(padPress) {}, func() {}, func() bool { return false })
			p.refresh(func() { close(done) })
		})
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("le fil de la manette ne répond pas")
		}
		onUI(p.stopAll)
		st, _ := json.Marshal(p.status())
		t.Logf("%s", st)
	})

	t.Run("manette virtuelle : pilote ViGEmBus (lecture seule)", func(t *testing.T) {
		bus := checkBus()
		t.Logf("installé %v, prêt %v", bus.Installed, bus.OK)
	})

	t.Run("manettes HID branchées (liste seule, rien ouvert)", func(t *testing.T) {
		var names []string
		for _, p := range listPads() {
			names = append(names, p.Name)
		}
		t.Logf("%s", strings.Join(names, ", "))
	})

	after := screenLine(monitorsOrFail(t))
	t.Run("écran inchangé après les tests", func(t *testing.T) {
		if after != before {
			t.Fatalf("avant %s, après %s", before, after)
		}
		t.Log(after)
	})
}

func mustUpdate(t *testing.T, s *Settings, patch map[string]any) {
	t.Helper()
	if err := s.Update(patch); err != nil {
		t.Fatalf("%v : %v", patch, err)
	}
}

// ---------- propres à la version sans Electron ----------

// HUD entrées en mode manette : dessin hors écran (aucune fenêtre, aucune manette ouverte). PRISME_PAD_SHOTS=<dossier>
// y écrit les images pour les regarder.
func TestPadOverlay(t *testing.T) {
	m := newOverlayManager()
	m.conf.Theme = settingsDefaults()["theme"].(map[string]any)
	cfg := deepClone(settingsDefaults()["hud"].(map[string]any)["keys"]).(map[string]any)
	cfg["mode"] = "manette"
	if err := validateSettings(withDefaults(settingsDefaults(), map[string]any{"hud": map[string]any{"keys": map[string]any{"mode": "manette", "style": "xbox", "capture": true}}}, true).(map[string]any)); err != nil {
		t.Fatalf("réglage valide refusé : %v", err)
	}
	if err := validateSettings(withDefaults(settingsDefaults(), map[string]any{"hud": map[string]any{"keys": map[string]any{"style": "nes"}}}, true).(map[string]any)); err == nil {
		t.Fatal("style inconnu accepté")
	}
	// Ancien réglage « hud.pad » d'une version de test : ignoré, sans remettre le HUD à zéro.
	old := withDefaults(settingsDefaults(), map[string]any{"hud": map[string]any{"pad": map[string]any{"enabled": true}, "keys": map[string]any{"enabled": true}}}, true).(map[string]any)
	if err := validateSettings(old); err != nil || !old["hud"].(map[string]any)["keys"].(map[string]any)["enabled"].(bool) {
		t.Fatalf("ancien réglage : %v", err)
	}
	dir := os.Getenv("PRISME_PAD_SHOTS")
	draw := func(name string, o *overlayWin, cfg map[string]any, live padLive, scale float64) *image.RGBA {
		hp := m.hudPainterFor(o, cfg, scale)
		img := hp.padHud(cfg, live)
		want := int(math.Ceil(padHudW*scale + 16*scale))
		if img.Rect.Dx() != want {
			t.Fatalf("%s : largeur %d au lieu de %d", name, img.Rect.Dx(), want)
		}
		out := image.NewRGBA(img.Rect)
		copy(out.Pix, img.Pix)
		if dir != "" {
			f, err := os.Create(filepath.Join(dir, name+".png"))
			if err == nil {
				_ = png.Encode(f, out)
				f.Close()
			}
		}
		return out
	}
	rest := &padState{LX: 128, LY: 128, RX: 128, RY: 128}
	for _, style := range []string{"ps", "xbox"} {
		c := mergeMaps(cfg, map[string]any{"style": style})
		o := &overlayWin{kind: "test"} // même fenêtre : le cadre gardé en cache doit rester juste
		idle := draw(style+"-repos", o, c, padLive{connected: true, layout: "ps", state: rest}, 1.5)
		busy := draw(style+"-appuis", o, c, padLive{connected: true, layout: "ps", state: &padState{
			Mask: padBit("cross") | padBit("r1") | padBit("up") | padBit("l3"), LX: 20, LY: 40, RX: 240, RY: 128, L2: 255, R2: 90}}, 1.5)
		if bytes.Equal(idle.Pix, busy.Pix) {
			t.Fatalf("%s : appuis invisibles", style)
		}
		again := draw(style+"-repos2", o, c, padLive{connected: true, layout: "ps", state: rest}, 1.5)
		if !bytes.Equal(idle.Pix, again.Pix) {
			t.Fatalf("%s : le dessin au repos change après des appuis (cache du cadre)", style)
		}
	}
	draw("edge-palettes", &overlayWin{}, mergeMaps(cfg, map[string]any{"style": "auto"}), padLive{connected: true, layout: "ps", paddles: []string{"fnl", "fnr", "pl", "pr"},
		state: &padState{Mask: padBit("pl") | padBit("triangle"), LX: 128, LY: 128, RX: 128, RY: 128}}, 1.5)
	off := draw("absente", &overlayWin{}, cfg, padLive{}, 1.5)
	hidden := draw("cachee-hidhide", &overlayWin{}, cfg, padLive{cloaked: true}, 1.5)
	if bytes.Equal(off.Pix, hidden.Pix) {
		t.Fatal("manette cachée par HidHide : même message que débranchée")
	}
	// Fenêtre pour OBS : opaque, vert là où l'overlay est transparent.
	px := chromaPixels(off, nil)
	if px[3] != 255 || px[0] != captureGreen[0] || px[1] != captureGreen[1] || px[2] != captureGreen[2] {
		t.Fatalf("coin de la capture : %v", px[:4])
	}
	prev, err := m.padPreview(cfg, m.conf.Theme)
	if err != nil {
		t.Fatal(err)
	}
	url, _ := prev["url"].(string)
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(url, "data:image/png;base64,"))
	if err != nil {
		t.Fatal(err)
	}
	if pimg, err := png.Decode(bytes.NewReader(raw)); err != nil || pimg.Bounds().Dx() != prev["w"].(int)*2 {
		t.Fatalf("aperçu : %v", err)
	}
}

func TestBridgeReplies(t *testing.T) {
	b := newBridge()
	b.handle("ok", func(args ipcArgs) (any, error) { return args.str(0) + "!", nil })
	b.query("read", func(ipcArgs) (any, error) { return 3, nil })
	b.handle("fail", func(ipcArgs) (any, error) { return nil, fmt.Errorf("Raté.") })
	var got []map[string]any
	reply := func(s string) {
		var m map[string]any
		_ = json.Unmarshal([]byte(s), &m)
		got = append(got, m)
	}
	onUI(func() {
		b.dispatch(`{"id":1,"ch":"read","args":[]}`, reply)
		b.dispatch(`{"id":2,"ch":"fail","args":[]}`, reply)
		b.dispatch(`{"id":3,"ch":"nope","args":[]}`, reply)
	})
	r := func(i int) map[string]any { return got[i]["r"].(map[string]any) }
	if len(got) != 3 || r(0)["ok"] != true || r(0)["value"] != 3.0 || r(0)["state"] != nil {
		t.Fatalf("lecture : %v", got)
	}
	if r(1)["ok"] != false || r(1)["error"] != "Raté." {
		t.Fatalf("erreur : %v", r(1))
	}
	if r(2)["ok"] != false || !strings.Contains(r(2)["error"].(string), "inconnue") {
		t.Fatalf("inconnue : %v", r(2))
	}
}

func TestUpdaterFeed(t *testing.T) {
	yml := "version: 2.0.1\nfiles:\n  - url: Prisme-Setup.exe\n    sha512: abc\n    size: 3\npath: Prisme-Setup.exe\nsha512: AAAA\nreleaseDate: '2026-12-19T00:00:00.000Z'\n"
	info, err := parseLatestYml(strings.NewReader(yml))
	if err != nil || info.Version != "2.0.1" || info.Path != "Prisme-Setup.exe" || info.SHA512 != "AAAA" {
		t.Fatalf("%+v %v", info, err)
	}
	if _, err := parseLatestYml(strings.NewReader("version: 9\npath: ../../evil.exe\nsha512: x\n")); err == nil {
		t.Fatal("chemin dangereux accepté")
	}
	for _, c := range []struct {
		a, b string
		want bool
	}{{"2.0.0", "1.2.0", true}, {"2.0.10", "2.0.9", true}, {"2.0.0", "2.0.0", false}, {"1.9.9", "2.0.0", false}, {"v2.1.0-beta", "2.0.5", true}} {
		if versionNewer(c.a, c.b) != c.want {
			t.Fatalf("%s > %s ?", c.a, c.b)
		}
	}
}

// Téléchargement depuis un faux GitHub local : empreinte vérifiée, fichier abîmé refusé et effacé.
func TestUpdaterDownload(t *testing.T) {
	body := []byte("installeur de test")
	sum := sha512.Sum512(body)
	good := base64.StdEncoding.EncodeToString(sum[:])
	yml := "version: 9.9.9\nfiles:\n  - url: Prisme-Setup.exe\n    sha512: " + good + "\n    size: 18\npath: Prisme-Setup.exe\nsha512: " + good + "\nreleaseDate: '2026-12-19T00:00:00.000Z'\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != updateUserAgent {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/latest.yml":
			io.WriteString(w, yml)
		case "/Prisme-Setup.exe":
			w.Write(body)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	oldFeed, oldLocal := updateFeed, updateLocal
	updateFeed, updateLocal = srv.URL+"/", t.TempDir()
	defer func() { updateFeed, updateLocal = oldFeed, oldLocal }()

	info, err := fetchRelease()
	if err != nil || info.Version != "9.9.9" || !versionNewer(info.Version, appVersion) {
		t.Fatalf("%+v %v", info, err)
	}
	file, err := downloadRelease(info)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(file); string(got) != string(body) || filepath.Dir(file) != pendingDir() {
		t.Fatalf("%s : %q", file, got)
	}
	bad := info
	other := sha512.Sum512([]byte("autre"))
	bad.SHA512 = base64.StdEncoding.EncodeToString(other[:])
	os.Remove(file)
	if _, err := downloadRelease(bad); err == nil {
		t.Fatal("fichier abîmé accepté")
	}
	if left, _ := os.ReadDir(pendingDir()); len(left) != 0 {
		t.Fatalf("restes : %v", left)
	}
	if _, err := downloadRelease(releaseInfo{Version: "9.9.9", Path: "absent.exe", SHA512: good}); err == nil {
		t.Fatal("404 accepté")
	}
}

func TestServePages(t *testing.T) {
	a := &App{}
	a.settings, _ = loadSettings(filepath.Join(t.TempDir(), "s.json"))
	body, mime, status := a.serve("https://prisme.app/app.html")
	if status != 200 || !strings.HasPrefix(mime, "text/html") || !strings.Contains(string(body), "<script") {
		t.Fatalf("app.html : %d %s", status, mime)
	}
	if _, mime, status := a.serve("https://prisme.app/shared/presets.js"); status != 200 || !strings.HasPrefix(mime, "text/javascript") {
		t.Fatalf("js : %d %s", status, mime)
	}
	for _, bad := range []string{"https://prisme.app/../main.go", "https://prisme.app/%2e%2e/main.go", "https://autre.site/app.html", "https://prisme.app/__fond"} {
		if _, _, status := a.serve(bad); status != 404 {
			t.Fatalf("%s servi (%d)", bad, status)
		}
	}
}

func TestAccelerators(t *testing.T) {
	for _, acc := range []string{"Control+Alt+C", "Control+Shift+F12", "Alt+Space", "CommandOrControl+Alt+X"} {
		if _, _, err := parseAccelerator(acc); err != nil {
			t.Fatalf("%s refusé : %v", acc, err)
		}
	}
	if _, _, err := parseAccelerator("Control+Alt+Truc"); err == nil {
		t.Fatal("touche inconnue acceptée")
	}
}

// Coins choisis dans la page : chaque HUD va au bon endroit, une place glissée à la main reste prioritaire.
func TestHudAnchors(t *testing.T) {
	sc := screenInfo{bounds: RECT{0, 0, 1920, 1080}, work: RECT{0, 0, 1920, 1040}, scale: 1}
	const w, h = 200, 100
	want := map[string][2]int32{
		"tl": {24, 24}, "tc": {860, 24}, "tr": {1696, 24},
		"bl": {24, 916}, "bc": {860, 916}, "br": {1696, 916},
	}
	for anchor, p := range want {
		if x, y := hudPosition("keys", map[string]any{"anchor": anchor}, sc, w, h); x != p[0] || y != p[1] {
			t.Errorf("%s : %d,%d au lieu de %d,%d", anchor, x, y, p[0], p[1])
		}
	}
	defaults := map[string][2]int32{"perf": want["tl"], "music": want["bl"], "keys": want["br"]}
	for kind, p := range defaults {
		if x, y := hudPosition(kind, map[string]any{"anchor": "auto"}, sc, w, h); x != p[0] || y != p[1] {
			t.Errorf("%s par défaut : %d,%d au lieu de %d,%d", kind, x, y, p[0], p[1])
		}
	}
	if x, y := hudPosition("keys", map[string]any{"anchor": "tl", "x": 500.0, "y": 300.0}, sc, w, h); x != 500 || y != 300 {
		t.Errorf("place glissée ignorée : %d,%d", x, y)
	}
	good := withDefaults(settingsDefaults(), map[string]any{"hud": map[string]any{"music": map[string]any{"anchor": "tc"}}}, true).(map[string]any)
	if err := validateSettings(good); err != nil {
		t.Fatalf("coin valide refusé : %v", err)
	}
	bad := withDefaults(settingsDefaults(), map[string]any{"hud": map[string]any{"perf": map[string]any{"anchor": "milieu"}}}, true).(map[string]any)
	if err := validateSettings(bad); err == nil {
		t.Fatal("coin inconnu accepté")
	}
}
