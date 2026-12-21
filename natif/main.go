//go:build windows

package main

// Prisme sans Electron : un seul petit processus Go. Les pages (mêmes fichiers HTML/CSS/JS qu'avant) sont
// affichées par WebView2 (le moteur d'Edge déjà dans Windows), seulement quand une fenêtre est ouverte.
// Le viseur et les HUD sont dessinés en Go, sans navigateur, par-dessus le jeu.

import (
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

//go:embed all:ui
var embeddedUI embed.FS

//go:embed assets/icon.png
var assetIcon []byte

//go:embed assets/tray.png
var assetTray []byte

var (
	uiFS        fs.FS
	devMode     bool   // --dev : pages lues dans ../src (modifiables sans recompiler), outils du navigateur
	shotsDir    string // --shots <dossier> : une image PNG par page, fenêtre hors de l'écran, jamais activée
	smokeMode   bool   // --smoke : ouvre chaque page sans rien afficher, puis sort (0 = tout va bien)
	ramProbe    bool   // --ram : mesure la RAM, sans rien afficher
	hiddenStart bool   // --hidden : démarrage avec Windows, directement dans la zone de notification
	smokeOut    string
	logFile     string
	logMu       sync.Mutex
)

var (
	pGetDpiForMonitor   = shcore.NewProc("GetDpiForMonitor")
	pGetWindowPlacement = user32.NewProc("GetWindowPlacement")
)

const (
	singleInstanceMutex = `Local\Prisme.com.prisme.app`
	maxLogBytes         = 256 << 10
	memoryLimitBytes    = 64 << 20
	gcPercent           = 50
	coinitApartment     = 0x2
	dpiPerMonitorV2     = ^uintptr(3) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 (-4)
)

func errorf(format string, args ...any) error { return fmt.Errorf(format, args...) }

// Journal court dans le dossier de Prisme (aucune donnée personnelle, seulement les erreurs).
func logError(format string, args ...any) {
	line := time.Now().Format("2006-01-02 15:04:05") + " " + fmt.Sprintf(format, args...) + "\n"
	if devMode || smokeMode {
		fmt.Fprint(os.Stderr, line)
	}
	if logFile == "" {
		return
	}
	logMu.Lock()
	defer logMu.Unlock()
	if st, err := os.Stat(logFile); err == nil && st.Size() > maxLogBytes {
		_ = os.Rename(logFile, logFile+".old")
	}
	f, err := os.OpenFile(logFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	_, _ = f.WriteString(line)
	_ = f.Close()
}

func hasFlag(name string) bool {
	for _, a := range os.Args[1:] {
		if a == name {
			return true
		}
	}
	return false
}

func argValue(name string) string {
	args := os.Args[1:]
	for i, a := range args {
		if a == name && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

// Déjà lancé : on demande à l'autre Prisme d'ouvrir sa fenêtre, et on s'arrête là.
func otherInstance() bool {
	_, _, err := pCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(u16(singleInstanceMutex))))
	if err != windows.ERROR_ALREADY_EXISTS {
		return false // le mutex reste ouvert jusqu'à la sortie
	}
	for i := 0; i < 20; i++ {
		if hub, _, _ := pFindWindowW.Call(uintptr(unsafe.Pointer(u16("PrismeHub"))), 0); hub != 0 {
			var pid uint32
			pGetWindowThreadProcessId.Call(hub, uintptr(unsafe.Pointer(&pid)))
			pAllowSetForegroundWindow.Call(uintptr(pid)) // l'autre peut passer devant
			pPostMessageW.Call(hub, wmSecondStart, 0, 0)
			return true
		}
		time.Sleep(150 * time.Millisecond) // l'autre démarre encore
	}
	return true
}

func pagesFS() fs.FS {
	if devMode {
		if exe, err := os.Executable(); err == nil {
			dir := filepath.Join(filepath.Dir(exe), "..", "src")
			if st, err := os.Stat(filepath.Join(dir, "app.html")); err == nil && !st.IsDir() {
				return os.DirFS(dir)
			}
		}
	}
	sub, err := fs.Sub(embeddedUI, "ui")
	if err != nil {
		panic(err)
	}
	return sub
}

func main() {
	ramProbe = hasFlag("--ram")
	shotsDir = argValue("--shots")
	smokeMode = hasFlag("--smoke") || ramProbe || shotsDir != ""
	hiddenStart = hasFlag("--hidden")
	devMode = hasFlag("--dev")
	smokeOut = argValue("--out")

	// Peu de mémoire : le ramasse-miettes passe plus souvent et rend vite ce qui ne sert plus.
	debug.SetGCPercent(gcPercent)
	debug.SetMemoryLimit(memoryLimitBytes)

	pSetProcessDpiAwarenessContext.Call(dpiPerMonitorV2)
	pSetCurrentProcessExplicitAppUserModelID.Call(uintptr(unsafe.Pointer(u16(appID))))

	if !smokeMode && otherInstance() {
		return
	}

	var userData, webData string
	if smokeMode {
		// Mesures : dossier jetable, les vrais réglages ne sont jamais touchés.
		dir, err := os.MkdirTemp("", "prisme-smoke-")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		userData, webData = dir, filepath.Join(dir, "WebView2")
	} else {
		userData = filepath.Join(os.Getenv("APPDATA"), "Prisme")
		webData = filepath.Join(localAppData(), "Prisme", "WebView2")
	}
	_ = os.MkdirAll(userData, 0o755)
	logFile = filepath.Join(userData, "prisme.log")
	webEnv.dataDir = webData
	uiFS = pagesFS()

	ui.start() // ce fil devient celui de l'interface
	pCoInitializeEx.Call(0, coinitApartment)
	if r, _, _ := pRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(u16("TaskbarCreated")))); r != 0 {
		taskbarCreatedMsg = uint32(r)
	}

	a := newApp(userData)
	a.start(hiddenStart)
	ui.run()
	if !a.restored {
		a.restoreBeforeExit()
	}
}
