//go:build windows

package main

// Game Boost (repris de lib/boost.js) : ferme ce qui tourne pour rien pendant qu'on joue (synchro cloud,
// mises à jour, torrents, navigateurs cachés) et sait tout rouvrir en un clic. Auto boost : priorité haute
// + carte graphique rapide.

import (
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

var boostCategories = map[string]string{"cloud": "Synchro cloud", "update": "Mises à jour", "torrent": "Torrents", "browser": "Navigateurs cachés", "other": "En arrière-plan"}

type boostEntry struct {
	Name       string   `json:"name"`
	Category   string   `json:"category"`
	Args       []string `json:"args"` // nil : rien à rouvrir (mises à jour)
	HiddenOnly bool     `json:"hiddenOnly,omitempty"`
}

func ba(a ...string) []string { return append([]string{}, a...) }

var boostCatalog = map[string]boostEntry{
	"onedrive.exe":            {"OneDrive", "cloud", ba("/background"), false},
	"dropbox.exe":             {"Dropbox", "cloud", ba(), false},
	"googledrivefs.exe":       {"Google Drive", "cloud", ba(), false},
	"iclouddrive.exe":         {"iCloud Drive", "cloud", ba(), false},
	"icloudservices.exe":      {"iCloud", "cloud", ba(), false},
	"megasync.exe":            {"MEGA", "cloud", ba(), false},
	"nextcloud.exe":           {"Nextcloud", "cloud", ba("--background"), false},
	"googleupdate.exe":        {"Google Update", "update", nil, false},
	"microsoftedgeupdate.exe": {"Mise à jour Edge", "update", nil, false},
	"adobearm.exe":            {"Mise à jour Adobe", "update", nil, false},
	"creative cloud.exe":      {"Adobe Creative Cloud", "update", ba(), false},
	"ccxprocess.exe":          {"Adobe CCX", "update", nil, false},
	"coresync.exe":            {"Adobe Sync", "update", nil, false},
	"jusched.exe":             {"Mise à jour Java", "update", nil, false},
	"qbittorrent.exe":         {"qBittorrent", "torrent", ba(), false},
	"utorrent.exe":            {"µTorrent", "torrent", ba("/MINIMIZED"), false},
	"utweb.exe":               {"µTorrent Web", "torrent", ba(), false},
	"bittorrent.exe":          {"BitTorrent", "torrent", ba("/MINIMIZED"), false},
	"transmission-qt.exe":     {"Transmission", "torrent", ba(), false},
	"deluge.exe":              {"Deluge", "torrent", ba(), false},
	"tixati.exe":              {"Tixati", "torrent", ba(), false},
	"msedge.exe":              {"Edge (caché)", "browser", ba("--no-startup-window"), true},
	"chrome.exe":              {"Chrome (caché)", "browser", ba("--no-startup-window"), true},
	"brave.exe":               {"Brave (caché)", "browser", ba("--no-startup-window"), true},
	"opera.exe":               {"Opera (caché)", "browser", ba("--no-startup-window"), true},
	"phoneexperiencehost.exe": {"Lien avec le téléphone", "other", nil, false},
	"widgets.exe":             {"Widgets Windows", "other", nil, false},
}

type boostItem struct {
	Exe           string   `json:"exe"`
	Name          string   `json:"name"`
	Category      string   `json:"category"`
	CategoryLabel string   `json:"categoryLabel"`
	Pids          []uint32 `json:"-"`
	Count         int      `json:"count"`
	Path          *string  `json:"path"`
	Memory        int64    `json:"memory"`
	Closable      bool     `json:"closable"`
}

// Ce que Game Boost peut fermer maintenant.
func boostScan() []boostItem {
	byExe := map[string][]uint32{}
	for _, p := range listProcesses() {
		key := strings.ToLower(p.Exe)
		if _, ok := boostCatalog[key]; ok {
			byExe[key] = append(byExe[key], p.PID)
		}
	}
	var visible map[uint32]bool
	if len(byExe) > 0 {
		visible = pidsWithVisibleWindows()
	}
	out := []boostItem{}
	for exe, pids := range byExe {
		info := boostCatalog[exe]
		// Un navigateur ouvert à l'écran n'est jamais fermé : seulement celui qui tourne caché.
		if info.HiddenOnly {
			shown := false
			for _, pid := range pids {
				if visible[pid] {
					shown = true
				}
			}
			if shown {
				continue
			}
		}
		var path *string
		for _, pid := range pids {
			if p := exePath(pid); p != "" {
				path = strPtr(p)
				break
			}
		}
		var mem int64
		for _, pid := range pids {
			mem += processMemory(pid)
		}
		// Lancé par Windows ou un service (autre compte) : pas touchable sans droits admin.
		out = append(out, boostItem{exe, info.Name, info.Category, boostCategories[info.Category], pids, len(pids), path, mem, path != nil})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Memory > out[j].Memory })
	return out
}

func closePids(pids []uint32) []uint32 {
	for _, pid := range pids {
		askToClose(pid)
	}
	deadline := time.Now().Add(2500 * time.Millisecond)
	for time.Now().Before(deadline) {
		alive := false
		for _, pid := range pids {
			if isRunning(pid) {
				alive = true
			}
		}
		if !alive {
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	var refused []uint32
	for _, pid := range pids {
		if isRunning(pid) {
			if err := killProcess(pid); err != nil && isRunning(pid) {
				refused = append(refused, pid)
			}
		}
	}
	return refused
}

type closedApp struct {
	Exe  string   `json:"exe"`
	Name string   `json:"name"`
	Path string   `json:"path"`
	Args []string `json:"args"`
}

type boostResult struct {
	Closed []closedApp `json:"closed"`
	Freed  int64       `json:"freed"`
	Failed []string    `json:"failed"`
}

// Ferme les applis choisies (à lancer hors du fil de l'interface : on attend qu'elles se ferment).
func runBoostWork(items []boostItem, skip map[string]bool) boostResult {
	res := boostResult{Closed: []closedApp{}, Failed: []string{}}
	for _, item := range items {
		if skip[item.Exe] || !item.Closable {
			continue
		}
		if refused := closePids(item.Pids); len(refused) > 0 {
			res.Failed = append(res.Failed, item.Name)
			continue
		}
		res.Freed += item.Memory
		// Les mises à jour se relancent toutes seules quand Windows en a besoin : rien à rouvrir.
		if args := boostCatalog[item.Exe].Args; args != nil {
			res.Closed = append(res.Closed, closedApp{item.Exe, item.Name, *item.Path, args})
		}
	}
	return res
}

// Rouvre ce que Game Boost a fermé.
func restoreClosed(closed []closedApp) []string {
	failed := []string{}
	for _, c := range closed {
		cmd := exec.Command(c.Path, c.Args...)
		cmd.Dir = filepath.Dir(c.Path)
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000008 | 0x00000200} // DETACHED_PROCESS | NEW_PROCESS_GROUP
		if err := cmd.Start(); err != nil {
			failed = append(failed, c.Name+" : "+err.Error())
			continue
		}
		_ = cmd.Process.Release()
	}
	return failed
}

// ---------- auto boost d'un jeu ----------

const gpuHighPerformance = "GpuPreference=2;"

// Demande à Windows la carte graphique la plus rapide pour cet exe ; renvoie l'ancienne valeur.
func preferFastGpu(exe string) (*RegValue, error) {
	prev, err := regRead(gpuPrefsKey, exe)
	if err != nil {
		return nil, err
	}
	if regDataString(prev) != gpuHighPerformance {
		if err := regWrite(gpuPrefsKey, exe, RegValue{"sz", gpuHighPerformance}); err != nil {
			return nil, err
		}
	}
	return prev, nil
}

func restoreGpu(exe string, prev *RegValue) error { return regRestore(gpuPrefsKey, exe, prev) }
