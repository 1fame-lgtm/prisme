//go:build windows

package main

// Mises à jour : même flux qu'avant (latest.yml des versions GitHub), donc les Prisme déjà installés
// (version Electron) passent tout seuls à celle-ci. Téléchargé en arrière-plan, vérifié (SHA-512),
// installé à la fermeture ou tout de suite sur demande.

import (
	"bufio"
	"crypto/sha512"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	updateMaxBytes   = 300 << 20
	updateFirstMs    = 15 * 1000
	updateUserAgent  = "Prisme-updater"
	updateYmlTimeout = 30 * time.Second
	updateDlTimeout  = 15 * time.Minute
)

// Releases GitHub (le même latest.yml qu'electron-builder) ; les tests le remplacent par un serveur local.
var (
	updateFeed  = "https://github.com/1fame-lgtm/prisme/releases/latest/download/"
	updateLocal = "" // tests : dossier à la place de %LOCALAPPDATA%
)

var installerName = regexp.MustCompile(`^[A-Za-z0-9._-]+\.exe$`)

type updateState struct {
	Status  string  `json:"status"` // idle, dev, checking, downloading, latest, ready, error
	Version *string `json:"version"`
	Error   *string `json:"error"`
}

type releaseInfo struct {
	Version string
	Path    string
	SHA512  string
}

type Updater struct {
	state     updateState
	file      string // installeur téléchargé et vérifié
	busy      bool
	installed bool // installeur déjà lancé
}

func installDir() string { return filepath.Join(localAppData(), "Programs", "Prisme") }

// Seule la copie installée se met à jour (pas celle qu'on compile ou qu'on teste).
func isInstalledCopy() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	return strings.EqualFold(filepath.Clean(filepath.Dir(exe)), filepath.Clean(installDir()))
}

func newUpdater() *Updater {
	u := &Updater{state: updateState{Status: "idle"}}
	if devMode || smokeMode || !isInstalledCopy() {
		u.state.Status = "dev"
	}
	return u
}

func (u *Updater) set(status string, version *string, err error) {
	u.state.Status = status
	if version != nil {
		u.state.Version = version
	}
	u.state.Error = nil
	if err != nil {
		u.state.Error = strp(strings.SplitN(err.Error(), "\n", 2)[0])
	}
	scheduleBroadcast()
}

func pendingDir() string {
	root := localAppData()
	if updateLocal != "" {
		root = updateLocal
	}
	return filepath.Join(root, "prisme-updater", "pending")
}

func (u *Updater) start() {
	if u.state.Status == "dev" {
		return
	}
	auto := func() {
		if app.settings.Bool("app.autoUpdate") {
			u.check(nil)
		}
	}
	ui.after(updateFirstMs, func() {
		// Reste d'un téléchargement interrompu ou d'une version déjà installée (l'installeur est fermé).
		if u.file == "" && !u.busy {
			_ = os.RemoveAll(pendingDir())
		}
		auto()
	})
	app.timers = append(app.timers, ui.every(updateCheckMs, auto))
}

// done (peut être nil) : rappelé quand la recherche est finie ; le téléchargement continue ensuite.
func (u *Updater) check(done func(any, error)) {
	finish := func(err error) {
		if done != nil {
			done(nil, err)
		}
	}
	if u.state.Status == "dev" {
		finish(errors.New("Les mises à jour marchent dans l'appli installée."))
		return
	}
	if u.busy || u.state.Status == "ready" {
		finish(nil)
		return
	}
	u.busy = true
	u.set("checking", nil, nil)
	background(fetchRelease, func(info releaseInfo, err error) {
		if err != nil {
			u.busy = false
			u.set("error", nil, err)
			finish(err)
			return
		}
		if !versionNewer(info.Version, appVersion) {
			u.busy = false
			u.set("latest", nil, nil)
			finish(nil)
			return
		}
		version := info.Version
		u.set("downloading", &version, nil)
		finish(nil)
		background(func() (string, error) { return downloadRelease(info) }, func(file string, err error) {
			u.busy = false
			if err != nil {
				u.set("error", nil, err)
				return
			}
			u.file = file
			u.set("ready", &version, nil)
		})
	})
}

func updateGet(url string, timeout time.Duration) (*http.Response, error) {
	client := &http.Client{Timeout: timeout}
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", updateUserAgent)
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("Pas de connexion à GitHub.")
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("GitHub a répondu %d.", resp.StatusCode)
	}
	return resp, nil
}

// latest.yml : seules les clés du haut comptent (version, path, sha512).
func parseLatestYml(r io.Reader) (releaseInfo, error) {
	var info releaseInfo
	sc := bufio.NewScanner(io.LimitReader(r, 64<<10))
	for sc.Scan() {
		line := sc.Text()
		if line == "" || line[0] == ' ' || line[0] == '-' || line[0] == '#' {
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		value = strings.Trim(strings.TrimSpace(value), `'"`)
		switch key {
		case "version":
			info.Version = value
		case "path":
			info.Path = value
		case "sha512":
			info.SHA512 = value
		}
	}
	if info.Version == "" || !installerName.MatchString(info.Path) || info.SHA512 == "" {
		return info, errors.New("Fichier de mise à jour illisible.")
	}
	return info, nil
}

func fetchRelease() (releaseInfo, error) {
	resp, err := updateGet(updateFeed+"latest.yml", updateYmlTimeout)
	if err != nil {
		return releaseInfo{}, err
	}
	defer resp.Body.Close()
	return parseLatestYml(resp.Body)
}

func downloadRelease(info releaseInfo) (string, error) {
	want, err := base64.StdEncoding.DecodeString(info.SHA512)
	if err != nil || len(want) != sha512.Size {
		return "", errors.New("Empreinte de la mise à jour illisible.")
	}
	dir := pendingDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	resp, err := updateGet(updateFeed+info.Path, updateDlTimeout)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	tmp := filepath.Join(dir, info.Path+".part")
	f, err := os.Create(tmp)
	if err != nil {
		return "", err
	}
	h := sha512.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, updateMaxBytes+1))
	f.Close()
	if err == nil && n > updateMaxBytes {
		err = errors.New("Mise à jour trop grosse.")
	}
	if err == nil && string(h.Sum(nil)) != string(want) {
		err = errors.New("Mise à jour abîmée pendant le téléchargement (empreinte différente).")
	}
	if err != nil {
		os.Remove(tmp)
		return "", err
	}
	final := filepath.Join(dir, info.Path)
	os.Remove(final)
	if err := os.Rename(tmp, final); err != nil {
		return "", err
	}
	return final, nil
}

// "2.0.10" > "2.0.9" ; un suffixe (-beta) ne compte pas.
func versionNewer(candidate, current string) bool {
	parse := func(v string) [3]int {
		var out [3]int
		v = strings.TrimPrefix(v, "v")
		if i := strings.IndexAny(v, "-+"); i >= 0 {
			v = v[:i]
		}
		for i, part := range strings.SplitN(v, ".", 3) {
			out[i], _ = strconv.Atoi(part)
		}
		return out
	}
	a, b := parse(candidate), parse(current)
	for i := range a {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return false
}

func (u *Updater) run(args ...string) error {
	if u.file == "" || u.installed {
		return errors.New("Pas de mise à jour prête.")
	}
	if err := exec.Command(u.file, args...).Start(); err != nil {
		return fmt.Errorf("L'installation n'a pas pu démarrer : %v", err)
	}
	u.installed = true
	return nil
}

// « Redémarrer et installer » : l'installeur attend que Prisme soit fermé, puis le relance.
func (u *Updater) install() error { return u.run("/S", "--updated", "--force-run") }

// Fermeture normale avec une mise à jour prête : installée sans rien relancer.
func (u *Updater) installOnQuit() {
	if u.state.Status == "ready" && !u.installed && !app.quitForInstaller {
		if err := u.run("/S", "--updated"); err != nil {
			logError("%v", err)
		}
	}
}
