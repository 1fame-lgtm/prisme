//go:build windows

package main

// Jeux installés (repris de lib/games.js) : Steam, Epic Games, Riot et Roblox. Un jeu = un ou plusieurs
// dossiers ; un programme au premier plan dont l'exe est dans un de ces dossiers, c'est ce jeu.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type Game struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Source  string   `json:"source"`
	Folders []string `json:"folders"`
	Exe     *string  `json:"exe"`
}

var (
	steamToolName = regexp.MustCompile(`(?i)redistributable|proton|steam linux runtime|steamworks|steamvr|wallpaper engine|source sdk|dedicated server`)
	epicNonGame   = []string{"engines", "plugins", "digitalextras"}
	riotNames     = map[string]string{"valorant": "VALORANT", "league_of_legends": "League of Legends", "bacon": "Legends of Runeterra", "lion": "2XKO"}
	vdfToken      = regexp.MustCompile(`"(?:[^"\\]|\\.)*"|[{}]`)
	skipDirRe     = regexp.MustCompile(`(?i)^(redist|_commonredist|directx|vcredist|support|installers?)$`)
	skipExeRe     = regexp.MustCompile(`(?i)unins|crash|setup|launcher|helper|redist|report`)
	nonAlnum      = regexp.MustCompile(`[^a-z0-9]`)
	riotPathRe    = regexp.MustCompile(`product_install_full_path:\s*"?([^"\r\n]+)"?`)
)

// Ordre alphabétique « à la française » : sans tenir compte des majuscules ni des accents.
var accentFold = strings.NewReplacer("à", "a", "â", "a", "ä", "a", "á", "a", "ã", "a", "å", "a", "ç", "c", "é", "e", "è", "e", "ê", "e", "ë", "e",
	"î", "i", "ï", "i", "í", "i", "ì", "i", "ô", "o", "ö", "o", "ó", "o", "ò", "o", "õ", "o", "ù", "u", "û", "u", "ü", "u", "ú", "u", "ÿ", "y", "ñ", "n", "œ", "oe", "æ", "ae")

func frLess(a, b string) bool {
	fa, fb := accentFold.Replace(strings.ToLower(a)), accentFold.Replace(strings.ToLower(b))
	if fa != fb {
		return fa < fb
	}
	return a < b
}

// ---------- VDF (format texte de Steam) ----------

func parseVdf(text string) map[string]any {
	tokens := vdfToken.FindAllString(text, -1)
	i := 0
	unquote := func(t string) string {
		if len(t) < 2 {
			return t
		}
		return strings.ReplaceAll(t[1:len(t)-1], `\\`, `\`)
	}
	var object func() map[string]any
	object = func() map[string]any {
		out := map[string]any{}
		for i < len(tokens) {
			tok := tokens[i]
			i++
			if tok == "}" {
				return out
			}
			key := strings.ToLower(unquote(tok))
			if i >= len(tokens) {
				break
			}
			next := tokens[i]
			i++
			if next == "{" {
				out[key] = object()
			} else {
				out[key] = unquote(next)
			}
		}
		return out
	}
	return object()
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func listDir(dir string) []os.DirEntry {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	if len(entries) > 400 {
		entries = entries[:400]
	}
	return entries
}

// L'exe qui sert d'icône : celui dont le nom ressemble le plus au jeu, sinon le plus gros.
func guessExe(folder, gameName string) *string {
	wanted := nonAlnum.ReplaceAllString(strings.ToLower(gameName), "")
	if len(wanted) > 6 {
		wanted = wanted[:6]
	}
	type cand struct {
		full  string
		score int
		size  int64
	}
	var found []cand
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		for _, e := range listDir(dir) {
			full := filepath.Join(dir, e.Name())
			if e.IsDir() {
				if depth < 3 && !skipDirRe.MatchString(e.Name()) {
					walk(full, depth+1)
				}
				continue
			}
			name := strings.ToLower(e.Name())
			if !e.Type().IsRegular() || !strings.HasSuffix(name, ".exe") || skipExeRe.MatchString(e.Name()) {
				continue
			}
			score := 0
			if strings.Contains(nonAlnum.ReplaceAllString(name, ""), wanted) {
				score = 1
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			found = append(found, cand{full, score, info.Size()})
		}
	}
	walk(folder, 0)
	sort.SliceStable(found, func(i, j int) bool {
		if found[i].score != found[j].score {
			return found[i].score > found[j].score
		}
		return found[i].size > found[j].size
	})
	if len(found) == 0 {
		return nil
	}
	return &found[0].full
}

func strPtr(s string) *string { return &s }

func steamGames() ([]Game, error) {
	v, err := regRead(`HKCU\Software\Valve\Steam`, "SteamPath")
	if err != nil || v == nil {
		return nil, err
	}
	steamPath := filepath.FromSlash(regDataString(v))
	libs := filepath.Join(steamPath, "steamapps", "libraryfolders.vdf")
	raw, err := os.ReadFile(libs)
	if err != nil {
		return nil, nil
	}
	lf, _ := parseVdf(string(raw))["libraryfolders"].(map[string]any)
	keys := sortedKeys(lf)
	var games []Game
	for _, k := range keys {
		entry, _ := lf[k].(map[string]any)
		lib, _ := entry["path"].(string)
		if lib == "" {
			continue
		}
		apps := filepath.Join(filepath.FromSlash(lib), "steamapps")
		for _, e := range listDir(apps) {
			if !regexp.MustCompile(`^appmanifest_\d+\.acf$`).MatchString(e.Name()) {
				continue
			}
			text, err := os.ReadFile(filepath.Join(apps, e.Name()))
			if err != nil {
				continue
			}
			m, _ := parseVdf(string(text))["appstate"].(map[string]any)
			installdir, _ := m["installdir"].(string)
			name, _ := m["name"].(string)
			appid, _ := m["appid"].(string)
			if installdir == "" || steamToolName.MatchString(name) {
				continue
			}
			folder := filepath.Join(apps, "common", installdir)
			if !exists(folder) {
				continue
			}
			games = append(games, Game{ID: "steam:" + appid, Name: name, Source: "Steam", Folders: []string{folder}, Exe: guessExe(folder, name)})
		}
	}
	return games, nil
}

func programData() string {
	if v := os.Getenv("ProgramData"); v != "" {
		return v
	}
	return `C:\ProgramData`
}

func epicGames() ([]Game, error) {
	dir := filepath.Join(programData(), "Epic", "EpicGamesLauncher", "Data", "Manifests")
	var games []Game
	for _, e := range listDir(dir) {
		if !strings.HasSuffix(e.Name(), ".item") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var item struct {
			AppCategories    []string
			InstallLocation  string
			LaunchExecutable string
			AppName          string
			DisplayName      string
		}
		if err := json.Unmarshal(raw, &item); err != nil {
			return nil, fmt.Errorf("manifeste %s illisible", e.Name())
		}
		skip := false
		for _, c := range item.AppCategories {
			if indexOf(epicNonGame, c) >= 0 {
				skip = true
			}
		}
		if skip || item.InstallLocation == "" || !exists(item.InstallLocation) {
			continue
		}
		var exe *string
		if item.LaunchExecutable != "" {
			if p := filepath.Join(item.InstallLocation, item.LaunchExecutable); exists(p) {
				exe = &p
			}
		}
		if exe == nil {
			exe = guessExe(item.InstallLocation, item.DisplayName)
		}
		games = append(games, Game{ID: "epic:" + item.AppName, Name: item.DisplayName, Source: "Epic Games", Folders: []string{item.InstallLocation}, Exe: exe})
	}
	return games, nil
}

func riotGames() ([]Game, error) {
	meta := filepath.Join(programData(), "Riot Games", "Metadata")
	var games []Game
	for _, p := range listDir(meta) {
		if !p.IsDir() || strings.HasPrefix(p.Name(), "Riot Client") {
			continue
		}
		file := filepath.Join(meta, p.Name(), p.Name()+".product_settings.yaml")
		raw, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		m := riotPathRe.FindStringSubmatch(string(raw))
		if m == nil {
			continue
		}
		folder := filepath.Clean(filepath.FromSlash(m[1]))
		if !exists(folder) {
			continue
		}
		key := strings.SplitN(p.Name(), ".", 2)[0]
		name := riotNames[key]
		if name == "" {
			name = key
		}
		games = append(games, Game{ID: "riot:" + key, Name: name, Source: "Riot", Folders: []string{folder}, Exe: guessExe(folder, name)})
	}
	return games, nil
}

func robloxGames() ([]Game, error) {
	local := os.Getenv("LOCALAPPDATA")
	if local == "" {
		return nil, nil
	}
	var folders []string
	for _, n := range []string{"Roblox", "Bloxstrap", "Fishstrap"} {
		if f := filepath.Join(local, n, "Versions"); exists(f) {
			folders = append(folders, f)
		}
	}
	if len(folders) == 0 {
		return nil, nil
	}
	var exe *string
	for _, f := range folders {
		for _, v := range listDir(f) {
			c := filepath.Join(f, v.Name(), "RobloxPlayerBeta.exe")
			if v.IsDir() && exists(c) {
				exe = strPtr(c)
			}
		}
	}
	return []Game{{ID: "roblox", Name: "Roblox", Source: "Roblox", Folders: folders, Exe: exe}}, nil
}

// Jeu ajouté à la main à partir de son exe.
func manualGame(exe string) Game {
	folder := filepath.Dir(exe)
	name := strings.TrimSuffix(filepath.Base(exe), filepath.Ext(exe))
	return Game{ID: "manuel:" + strings.ToLower(folder), Name: name, Source: "Ajouté", Folders: []string{folder}, Exe: strPtr(exe)}
}

// Chaque source est lue à part : une source illisible n'empêche pas de voir les autres.
func detectGames() ([]Game, []string) {
	var found []Game
	errs := []string{}
	for _, src := range []struct {
		name string
		fn   func() ([]Game, error)
	}{{"Steam", steamGames}, {"Epic Games", epicGames}, {"Riot", riotGames}, {"Roblox", robloxGames}} {
		g, err := src.fn()
		if err != nil {
			errs = append(errs, src.name+" : "+err.Error())
			continue
		}
		found = append(found, g...)
	}
	sort.SliceStable(found, func(i, j int) bool { return frLess(found[i].Name, found[j].Name) })
	if found == nil {
		found = []Game{}
	}
	return found, errs
}

func gameMatches(folders []string, exe string) bool {
	lower := strings.ToLower(exe)
	for _, f := range folders {
		prefix := strings.TrimRight(strings.ToLower(filepath.Clean(f)), `\`) + `\`
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}
