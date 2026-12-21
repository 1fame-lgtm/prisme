//go:build windows

package main

// Nettoyage (repris de lib/cleaner.js) et latence moteur (lib/engine.js).

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// ---------- nettoyage ----------

type cleanTarget struct {
	dirs   []string
	minAge time.Duration
}

var cleanTargetsInfo = map[string]map[string]string{
	"temp":    {"title": "Fichiers temporaires", "detail": "Laissés par les installations et les applis. Ceux de moins d'un jour restent."},
	"shaders": {"title": "Caches de shaders", "detail": "À vider après une mise à jour du pilote graphique : les jeux les refont à leur premier lancement."},
	"crash":   {"title": "Vidages après plantage", "detail": "Copies de la mémoire des applis qui ont planté."},
	"wer":     {"title": "Rapports d'erreurs Windows", "detail": "Rapports déjà envoyés ou en attente."},
}

var cleanOrder = []string{"temp", "shaders", "crash", "wer"}

func cleanFolders() map[string]cleanTarget {
	local := localAppData()
	return map[string]cleanTarget{
		"temp":    {[]string{os.TempDir()}, 24 * time.Hour},
		"shaders": {shaderCacheFolders(), 0},
		"crash":   {[]string{filepath.Join(local, "CrashDumps")}, 0},
		"wer":     {[]string{filepath.Join(local, "Microsoft", "Windows", "WER", "ReportArchive"), filepath.Join(local, "Microsoft", "Windows", "WER", "ReportQueue")}, 0},
	}
}

// Parcours sans jamais suivre un lien vers ailleurs ; visit(chemin, info, estDossier) après le contenu d'un dossier.
func cleanWalk(dir string, visit func(full string, info fs.FileInfo, isDir bool)) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		full := filepath.Join(dir, e.Name())
		if e.Type()&fs.ModeSymlink != 0 || e.Type()&fs.ModeIrregular != 0 {
			continue
		}
		if e.IsDir() {
			// Jonction (point d'analyse) : jamais suivie.
			if info, err := os.Lstat(full); err != nil || info.Mode()&fs.ModeSymlink != 0 {
				continue
			}
			cleanWalk(full, visit)
			visit(full, nil, true)
			continue
		}
		if !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		visit(full, info, false)
	}
}

func cleanScan(ids []string, all map[string]cleanTarget) map[string]int64 {
	out := map[string]int64{}
	now := time.Now()
	for _, id := range ids {
		var total int64
		t := all[id]
		for _, dir := range t.dirs {
			cleanWalk(dir, func(_ string, info fs.FileInfo, isDir bool) {
				if !isDir && now.Sub(info.ModTime()) >= t.minAge {
					total += info.Size()
				}
			})
		}
		out[id] = total
	}
	return out
}

type cleanResult struct {
	Freed    int64            `json:"freed"`
	Locked   int              `json:"locked"`
	ByTarget map[string]int64 `json:"byTarget"`
}

func cleanRun(ids []string, all map[string]cleanTarget) (cleanResult, error) {
	now := time.Now()
	res := cleanResult{ByTarget: map[string]int64{}}
	for _, id := range ids {
		t, ok := all[id]
		if _, known := cleanTargetsInfo[id]; !known || !ok {
			return res, fmt.Errorf("Nettoyage inconnu : %s", id)
		}
		var freed int64
		for _, root := range t.dirs {
			cleanWalk(root, func(full string, info fs.FileInfo, isDir bool) {
				if isDir {
					os.Remove(full) // seulement s'il est vide
					return
				}
				if now.Sub(info.ModTime()) < t.minAge {
					return
				}
				if os.Remove(full) == nil {
					freed += info.Size()
				} else {
					res.Locked++
				}
			})
		}
		res.ByTarget[id] = freed
		res.Freed += freed
	}
	return res, nil
}

// ---------- latence moteur ----------

// Jeux à ne pas toucher : anti-triche strict ou fichiers réécrits par le jeu, et les lanceurs.
var engineSkip = map[string]bool{"fortnitegame": true, "valorant": true, "crashreportclient": true, "playtimelauncher": true, "unrealengine": true, "epicgameslauncher": true}
var engineNames = map[string]string{"pal": "Palworld", "ch4_pro": "Poppy Playtime : chapitre 4", "fortnitegame": "Fortnite"}

var (
	sepRe       = regexp.MustCompile(`[_-]+`)
	camelRe     = regexp.MustCompile(`([a-z])([A-Z0-9])`)
	platformRe  = regexp.MustCompile(`(?i)^windows(noeditor|client)?$`)
	sectionLine = regexp.MustCompile(`^\s*\[.*\]\s*$`)
)

func prettify(folder string) string {
	if n, ok := engineNames[strings.ToLower(folder)]; ok {
		return n
	}
	return strings.TrimSpace(camelRe.ReplaceAllString(sepRe.ReplaceAllString(folder, " "), "$1 $2"))
}

type engineGame struct {
	ID, Name, Engine, File, Section, Key, Target, Exe string
}

func findEngineGames(documents, local string) []engineGame {
	var out []engineGame
	rl := filepath.Join(documents, "My Games", "Rocket League", "TAGame", "Config", "TASystemSettings.ini")
	if exists(rl) {
		out = append(out, engineGame{"rocketleague", "Rocket League", "Unreal 3", rl, "SystemSettings", "OneFrameThreadLag", "False", "rocketleague.exe"})
	}
	entries, err := os.ReadDir(local)
	if err != nil {
		return out
	}
	for _, d := range entries {
		if !d.IsDir() || engineSkip[strings.ToLower(d.Name())] {
			continue
		}
		config := filepath.Join(local, d.Name(), "Saved", "Config")
		plats, err := os.ReadDir(config)
		if err != nil {
			continue
		}
		type cand struct {
			file string
			mod  time.Time
		}
		var files []cand
		for _, p := range plats {
			if !platformRe.MatchString(p.Name()) {
				continue
			}
			f := filepath.Join(config, p.Name(), "Engine.ini")
			if info, err := os.Stat(f); err == nil {
				files = append(files, cand{f, info.ModTime()})
			}
		}
		if len(files) == 0 {
			continue
		}
		// Le dossier le plus récent est celui que le jeu utilise vraiment.
		sort.SliceStable(files, func(i, j int) bool { return files[i].mod.After(files[j].mod) })
		out = append(out, engineGame{"ue:" + strings.ToLower(d.Name()), prettify(d.Name()), "Unreal 4/5", files[0].file, "SystemSettings", "r.OneFrameThreadLag", "0", ""})
	}
	return out
}

// ---------- fichiers .ini : on ne touche qu'à une ligne, le reste reste à l'octet près ----------

type iniLoc struct {
	eol        string
	lines      []string
	head, line int
}

func splitLines(text string) []string { return regexp.MustCompile(`\r?\n`).Split(text, -1) }

func iniLocate(text, section, key string) iniLoc {
	eol := "\n"
	if strings.Contains(text, "\r\n") {
		eol = "\r\n"
	}
	lines := splitLines(text)
	head := -1
	for i, l := range lines {
		if strings.ToLower(strings.TrimSpace(l)) == "["+strings.ToLower(section)+"]" {
			head = i
			break
		}
	}
	if head == -1 {
		return iniLoc{eol, lines, -1, -1}
	}
	end := len(lines)
	for i := head + 1; i < len(lines); i++ {
		if sectionLine.MatchString(lines[i]) {
			end = i
			break
		}
	}
	prefix := strings.ToLower(key) + "="
	for i := head + 1; i < end; i++ {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(lines[i])), prefix) {
			return iniLoc{eol, lines, head, i}
		}
	}
	return iniLoc{eol, lines, head, -1}
}

func iniRead(text, section, key string) *string {
	l := iniLocate(text, section, key)
	if l.line == -1 {
		return nil
	}
	s := l.lines[l.line]
	v := strings.TrimSpace(s[strings.Index(s, "=")+1:])
	return &v
}

// Pose key=value ; renvoie le texte et la ligne d'origine (nil si ajoutée).
func iniWrite(text, section, key, value string) (string, *string) {
	l := iniLocate(text, section, key)
	if l.line != -1 {
		prev := l.lines[l.line]
		l.lines[l.line] = key + "=" + value
		return strings.Join(l.lines, l.eol), &prev
	}
	if l.head != -1 {
		lines := append([]string{}, l.lines[:l.head+1]...)
		lines = append(lines, key+"="+value)
		lines = append(lines, l.lines[l.head+1:]...)
		return strings.Join(lines, l.eol), nil
	}
	base := text
	if len(text) > 0 && !strings.HasSuffix(text, l.eol) {
		base += l.eol
	}
	return base + "[" + section + "]" + l.eol + key + "=" + value + l.eol, nil
}

func iniRestore(text, section, key string, prev *string) string {
	l := iniLocate(text, section, key)
	if l.line == -1 {
		return text
	}
	if prev == nil {
		l.lines = append(l.lines[:l.line], l.lines[l.line+1:]...)
	} else {
		l.lines[l.line] = *prev
	}
	return strings.Join(l.lines, l.eol)
}

type engineBackupEntry struct {
	File     string  `json:"file"`
	Previous *string `json:"previous"`
}

type EngineTweaks struct {
	file, documents, local string
	backup                 map[string]engineBackupEntry
	isRunning              func(exe string) bool
}

func newEngineTweaks(file, documents, local string, isRunning func(string) bool) *EngineTweaks {
	e := &EngineTweaks{file: file, documents: documents, local: local, isRunning: isRunning, backup: map[string]engineBackupEntry{}}
	if raw, err := os.ReadFile(file); err == nil {
		_ = json.Unmarshal(raw, &e.backup)
	}
	if e.backup == nil {
		e.backup = map[string]engineBackupEntry{}
	}
	return e
}

func (e *EngineTweaks) save() error { return writeJSONAtomic(e.file, e.backup, true) }

func (e *EngineTweaks) game(id string) (engineGame, error) {
	for _, g := range findEngineGames(e.documents, e.local) {
		if g.ID == id {
			return g, nil
		}
	}
	return engineGame{}, fmt.Errorf("Ce jeu n'a plus de fichier de config.")
}

func (e *EngineTweaks) list() []map[string]any {
	out := []map[string]any{}
	for _, g := range findEngineGames(e.documents, e.local) {
		var v *string
		if raw, err := os.ReadFile(g.File); err == nil {
			v = iniRead(string(raw), g.Section, g.Key)
		}
		_, backed := e.backup[g.ID]
		out = append(out, map[string]any{"id": g.ID, "name": g.Name, "engine": g.Engine, "on": v != nil && strings.EqualFold(*v, g.Target), "backedUp": backed})
	}
	return out
}

func (e *EngineTweaks) apply(id string) error {
	g, err := e.game(id)
	if err != nil {
		return err
	}
	if g.Exe != "" && e.isRunning(g.Exe) {
		return fmt.Errorf("Ferme %s d'abord : le jeu réécrit ce fichier quand il tourne.", g.Name)
	}
	raw, err := os.ReadFile(g.File)
	if err != nil {
		return fmt.Errorf("Fichier de config illisible.")
	}
	next, prev := iniWrite(string(raw), g.Section, g.Key, g.Target)
	if _, saved := e.backup[id]; !saved {
		e.backup[id] = engineBackupEntry{g.File, prev}
		if err := e.save(); err != nil {
			return err
		}
	}
	return os.WriteFile(g.File, []byte(next), 0o644)
}

func (e *EngineTweaks) undo(id string) error {
	saved, ok := e.backup[id]
	if !ok {
		return nil
	}
	g, err := e.game(id)
	if err != nil {
		return err
	}
	if g.Exe != "" && e.isRunning(g.Exe) {
		return fmt.Errorf("Ferme %s d'abord : le jeu réécrit ce fichier quand il tourne.", g.Name)
	}
	raw, err := os.ReadFile(g.File)
	if err != nil {
		return fmt.Errorf("Fichier de config illisible.")
	}
	if err := os.WriteFile(g.File, []byte(iniRestore(string(raw), g.Section, g.Key, saved.Previous)), 0o644); err != nil {
		return err
	}
	delete(e.backup, id)
	return e.save()
}
