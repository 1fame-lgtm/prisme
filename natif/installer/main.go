//go:build windows

// Installeur de Prisme (remplace celui d'Electron) : pour l'utilisateur courant, sans droits admin, sans
// fenêtre. Mêmes options que l'ancien (/S, --updated, --force-run), donc les Prisme déjà installés se
// mettent à jour tout seuls vers cette version. Copié sous le nom « Uninstall Prisme.exe », il désinstalle.
package main

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

//go:embed payload/Prisme.exe
var payload []byte

var version = "2.0.0" // -ldflags "-X main.version=…"

const (
	exeName         = "Prisme.exe"
	uninstallerName = "Uninstall Prisme.exe"
	shortcutName    = "Prisme.lnk"
	appID           = "com.prisme.app"
	uninstallPath   = `Software\Microsoft\Windows\CurrentVersion\Uninstall`
	runPath         = `Software\Microsoft\Windows\CurrentVersion\Run`
	approvedRunPath = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run`
	wmQuitRequest   = 0x8000 + 4 // WM_APP + 4 : Prisme se ferme proprement (écran remis comme avant)
	quitWaitMs      = 8000
	electronWaitMs  = 3000
	createNoWindow  = 0x08000000
	mbIconError     = 0x10
)

// Dossiers de cache laissés par l'ancienne version (Chromium) dans %APPDATA%\Prisme. Les réglages restent.
var electronCaches = []string{"Cache", "Code Cache", "GPUCache", "DawnCache", "DawnGraphiteCache", "DawnWebGPUCache",
	"blob_storage", "Crashpad", "Local Storage", "Session Storage", "Shared Dictionary", "SharedStorage", "Network",
	"Service Worker", "VideoDecodeStats", "WebStorage", "IndexedDB", "Partitions", "Dictionaries", "Trust Tokens",
	"Local State", "Preferences", "TransportSecurity", "Network Persistent State", "Cookies", "Cookies-journal"}

var (
	user32                    = windows.NewLazySystemDLL("user32.dll")
	ole32                     = windows.NewLazySystemDLL("ole32.dll")
	pFindWindowExW            = user32.NewProc("FindWindowExW")
	pPostMessageW             = user32.NewProc("PostMessageW")
	pGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")
	pMessageBoxW              = user32.NewProc("MessageBoxW")
	pCoInitializeEx           = ole32.NewProc("CoInitializeEx")
	pCoCreateInstance         = ole32.NewProc("CoCreateInstance")
	clsidShellLink            = windows.GUID{Data1: 0x00021401, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidShellLinkW             = windows.GUID{Data1: 0x000214F9, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidPersistFile            = windows.GUID{Data1: 0x0000010B, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidPropertyStore          = windows.GUID{Data1: 0x886D8EEB, Data2: 0x8CF2, Data3: 0x4446, Data4: [8]byte{0x8D, 0x02, 0xCD, 0xBA, 0x1D, 0xBD, 0xCF, 0x99}}
	pkeyAppUserModelID        = propertyKey{windows.GUID{Data1: 0x9F4C2855, Data2: 0x9F79, Data3: 0x4B39, Data4: [8]byte{0xA8, 0xD0, 0xE1, 0xD4, 0x2D, 0xE1, 0xD5, 0xF3}}, 5}
)

func hasArg(name string) bool {
	for _, a := range os.Args[1:] {
		if strings.EqualFold(a, name) {
			return true
		}
	}
	return false
}

// Tests seulement : tout se passe dans ce dossier jetable et sous HKCU\Software\Prisme-Test.
var sandbox string

func regPath(p string) string {
	if sandbox != "" {
		return `Software\Prisme-Test\` + p
	}
	return p
}

func localAppData() string {
	if sandbox != "" {
		return filepath.Join(sandbox, "Local")
	}
	if dir, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0); err == nil {
		return dir
	}
	return os.Getenv("LOCALAPPDATA")
}

func roamingAppData() string {
	if sandbox != "" {
		return filepath.Join(sandbox, "Roaming")
	}
	if dir, err := windows.KnownFolderPath(windows.FOLDERID_RoamingAppData, 0); err == nil {
		return dir
	}
	return os.Getenv("APPDATA")
}

func installDir() string { return filepath.Join(localAppData(), "Programs", "Prisme") }

func messageBox(text string, flags uintptr) {
	pMessageBoxW.Call(0, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(text))), uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("Prisme"))), flags)
}

func inside(file, dir string) bool {
	rel, err := filepath.Rel(dir, file)
	return err == nil && rel != "." && !strings.HasPrefix(rel, "..")
}

func main() {
	runtime.LockOSThread()
	silent := hasArg("/S")
	self, _ := os.Executable()
	if hasArg("--uninstall") || strings.HasPrefix(strings.ToLower(filepath.Base(self)), "uninstall") {
		if err := uninstall(self, silent); err != nil {
			if !silent {
				messageBox("Prisme n'a pas pu être désinstallé :\n"+err.Error(), mbIconError)
			}
			os.Exit(1)
		}
		return
	}
	if err := install(self, hasArg("--updated")); err != nil {
		if !silent {
			messageBox("Prisme n'a pas pu s'installer :\n"+err.Error(), mbIconError)
		}
		os.Exit(1)
	}
	if hasArg("--force-run") || !silent {
		_ = exec.Command(filepath.Join(installDir(), exeName)).Start()
	}
}

// ---------- fermer Prisme ----------

// Processus dont l'exe est dans le dossier d'installation (Prisme, et ses processus Electron s'il est ancien).
func runningIn(dir string) []uint32 {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snap)
	var out []uint32
	self := uint32(os.Getpid())
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if e.ProcessID == self || e.ProcessID == 0 {
			continue
		}
		if inside(exeOf(e.ProcessID), dir) {
			out = append(out, e.ProcessID)
		}
	}
	return out
}

func exeOf(pid uint32) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &n) != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

// Demande au Prisme de ce dossier de se fermer (il remet l'écran comme avant), puis termine ce qui reste.
// Un Prisme lancé d'ailleurs (copie de test) n'est pas concerné.
func closeRunning(dir string) {
	asked := false
	class := windows.StringToUTF16Ptr("PrismeHub")
	for hub := uintptr(0); ; {
		hub, _, _ = pFindWindowExW.Call(0, hub, uintptr(unsafe.Pointer(class)), 0)
		if hub == 0 {
			break
		}
		var pid uint32
		pGetWindowThreadProcessId.Call(hub, uintptr(unsafe.Pointer(&pid)))
		if !inside(exeOf(pid), dir) {
			continue
		}
		pPostMessageW.Call(hub, wmQuitRequest, 0, 0)
		asked = true
	}
	wait := electronWaitMs
	if asked {
		wait = quitWaitMs
	}
	for deadline := time.Now().Add(time.Duration(wait) * time.Millisecond); time.Now().Before(deadline); {
		if len(runningIn(dir)) == 0 {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	for _, pid := range runningIn(dir) {
		if h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, pid); err == nil {
			_ = windows.TerminateProcess(h, 1)
			windows.WaitForSingleObject(h, 3000)
			windows.CloseHandle(h)
		}
	}
}

// ---------- installer ----------

// Écrit à côté puis remplace : un exe encore verrouillé est renommé et effacé plus tard.
func writeReplace(target string, data []byte) error {
	tmp := target + ".new"
	if err := os.WriteFile(tmp, data, 0o755); err != nil {
		return err
	}
	if err := os.Rename(tmp, target); err == nil {
		return nil
	}
	old := fmt.Sprintf("%s.old-%d", target, time.Now().UnixNano())
	if err := os.Rename(target, old); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("%s est encore ouvert : ferme Prisme puis recommence.", filepath.Base(target))
	}
	return os.Rename(tmp, target)
}

func removeLeftovers(dir string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.Contains(e.Name(), ".old-") || strings.HasSuffix(e.Name(), ".new") {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

func install(self string, updated bool) error {
	dir := installDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	closeRunning(dir)
	removeLeftovers(dir)

	// Ancienne version (Electron) : ses fichiers (~300 Mo) et ses caches partent, les réglages restent.
	if _, err := os.Stat(filepath.Join(dir, "resources", "app.asar")); err == nil && strings.EqualFold(filepath.Base(dir), "Prisme") {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			full := filepath.Join(dir, e.Name())
			if !strings.EqualFold(full, self) {
				os.RemoveAll(full)
			}
		}
		data := filepath.Join(roamingAppData(), "Prisme")
		for _, name := range electronCaches {
			os.RemoveAll(filepath.Join(data, name))
		}
	}

	exe := filepath.Join(dir, exeName)
	if err := writeReplace(exe, payload); err != nil {
		return err
	}
	if uninst := filepath.Join(dir, uninstallerName); !strings.EqualFold(self, uninst) {
		if data, err := os.ReadFile(self); err == nil {
			_ = writeReplace(uninst, data)
		}
	}
	shortcuts(exe, updated)
	return writeUninstallEntry(dir, exe)
}

func shortcutPaths() []string {
	if sandbox != "" {
		return []string{filepath.Join(sandbox, "Programs", shortcutName), filepath.Join(sandbox, "Desktop", shortcutName)}
	}
	var out []string
	for _, id := range []*windows.KNOWNFOLDERID{windows.FOLDERID_Programs, windows.FOLDERID_Desktop} {
		if dir, err := windows.KnownFolderPath(id, 0); err == nil {
			out = append(out, filepath.Join(dir, shortcutName))
		}
	}
	return out
}

// Menu Démarrer et Bureau. Une mise à jour ne recrée pas un raccourci que tu as effacé.
func shortcuts(exe string, updated bool) {
	pCoInitializeEx.Call(0, 0x2)
	for _, lnk := range shortcutPaths() {
		if updated {
			if _, err := os.Stat(lnk); err != nil {
				continue
			}
		}
		_ = os.MkdirAll(filepath.Dir(lnk), 0o755)
		_ = createShortcut(lnk, exe)
	}
}

func writeUninstallEntry(dir, exe string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, regPath(uninstallPath+`\Prisme`), registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("Inscription dans Windows impossible : %v", err)
	}
	defer k.Close()
	uninst := filepath.Join(dir, uninstallerName)
	size := uint32((len(payload)*2)/1024 + 1)
	strs := map[string]string{
		"DisplayName": "Prisme", "DisplayVersion": version, "Publisher": "Prisme", "DisplayIcon": exe + ",0",
		"InstallLocation": dir, "UninstallString": `"` + uninst + `" --uninstall`, "QuietUninstallString": `"` + uninst + `" --uninstall /S`,
	}
	for name, v := range strs {
		if err := k.SetStringValue(name, v); err != nil {
			return err
		}
	}
	_ = k.SetDWordValue("NoModify", 1)
	_ = k.SetDWordValue("NoRepair", 1)
	_ = k.SetDWordValue("EstimatedSize", size)

	// Entrée laissée par l'ancien installeur (même dossier) : une seule « Prisme » dans les applis.
	parent, err := registry.OpenKey(registry.CURRENT_USER, regPath(uninstallPath), registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return nil
	}
	names, _ := parent.ReadSubKeyNames(-1)
	parent.Close()
	for _, name := range names {
		if name == "Prisme" {
			continue
		}
		sub, err := registry.OpenKey(registry.CURRENT_USER, regPath(uninstallPath+`\`+name), registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		display, _, _ := sub.GetStringValue("DisplayName")
		uninstall, _, _ := sub.GetStringValue("UninstallString")
		sub.Close()
		if strings.HasPrefix(display, "Prisme") && strings.Contains(strings.ToLower(uninstall), strings.ToLower(dir)) {
			_ = registry.DeleteKey(registry.CURRENT_USER, regPath(uninstallPath+`\`+name))
		}
	}
	return nil
}

// ---------- raccourci (.lnk) ----------

type propertyKey struct {
	fmtid windows.GUID
	pid   uint32
}

type propVariant struct {
	vt       uint16
	reserved [3]uint16
	ptr      uintptr
	pad      uintptr
}

func comCall(obj uintptr, index int, args ...uintptr) uintptr {
	vtbl := *(*uintptr)(unsafe.Pointer(obj))
	fn := *(*uintptr)(unsafe.Pointer(vtbl + uintptr(index)*unsafe.Sizeof(uintptr(0))))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{obj}, args...)...)
	return r
}

func comRelease(obj uintptr) {
	if obj != 0 {
		comCall(obj, 2)
	}
}

func createShortcut(lnk, target string) error {
	var link uintptr
	if hr, _, _ := pCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidShellLink)), 0, 1, uintptr(unsafe.Pointer(&iidShellLinkW)), uintptr(unsafe.Pointer(&link))); hr != 0 || link == 0 {
		return fmt.Errorf("raccourci impossible (0x%08x)", uint32(hr))
	}
	defer comRelease(link)
	path := windows.StringToUTF16Ptr(target)
	workDir := windows.StringToUTF16Ptr(filepath.Dir(target))
	desc := windows.StringToUTF16Ptr("Prisme : couleurs, viseur, HUD et boost pour tes jeux")
	comCall(link, 20, uintptr(unsafe.Pointer(path)))    // SetPath
	comCall(link, 9, uintptr(unsafe.Pointer(workDir)))  // SetWorkingDirectory
	comCall(link, 7, uintptr(unsafe.Pointer(desc)))     // SetDescription
	comCall(link, 17, uintptr(unsafe.Pointer(path)), 0) // SetIconLocation

	// Même identité que l'appli : notifications et barre des tâches regroupées sous Prisme.
	var store uintptr
	if comCall(link, 0, uintptr(unsafe.Pointer(&iidPropertyStore)), uintptr(unsafe.Pointer(&store))) == 0 && store != 0 {
		id := windows.StringToUTF16Ptr(appID)
		pv := propVariant{vt: 31 /* VT_LPWSTR */, ptr: uintptr(unsafe.Pointer(id))}
		comCall(store, 6, uintptr(unsafe.Pointer(&pkeyAppUserModelID)), uintptr(unsafe.Pointer(&pv))) // SetValue (copie)
		comCall(store, 7)                                                                             // Commit
		comRelease(store)
		runtime.KeepAlive(id)
	}
	var file uintptr
	if comCall(link, 0, uintptr(unsafe.Pointer(&iidPersistFile)), uintptr(unsafe.Pointer(&file))) != 0 || file == 0 {
		return errors.New("raccourci impossible à enregistrer")
	}
	defer comRelease(file)
	out := windows.StringToUTF16Ptr(lnk)
	if hr := comCall(file, 6, uintptr(unsafe.Pointer(out)), 1); hr != 0 { // Save
		return fmt.Errorf("raccourci impossible à enregistrer (0x%08x)", uint32(hr))
	}
	runtime.KeepAlive(path)
	runtime.KeepAlive(workDir)
	runtime.KeepAlive(desc)
	runtime.KeepAlive(out)
	return nil
}

// ---------- désinstaller ----------

func uninstall(self string, silent bool) error {
	dir := installDir()
	// On ne peut pas effacer l'exe qui tourne : une copie temporaire fait le travail.
	if inside(self, dir) {
		tmp := filepath.Join(os.TempDir(), fmt.Sprintf("prisme-uninstall-%d.exe", os.Getpid()))
		data, err := os.ReadFile(self)
		if err != nil {
			return err
		}
		if err := os.WriteFile(tmp, data, 0o755); err != nil {
			return err
		}
		args := []string{"--uninstall"}
		if silent {
			args = append(args, "/S")
		}
		return exec.Command(tmp, args...).Start()
	}
	closeRunning(dir)

	// Lancement avec Windows : seulement si c'est bien ce Prisme-là.
	if k, err := registry.OpenKey(registry.CURRENT_USER, regPath(runPath), registry.QUERY_VALUE|registry.SET_VALUE); err == nil {
		if v, _, err := k.GetStringValue(appID); err == nil && strings.Contains(strings.ToLower(v), strings.ToLower(dir)) {
			_ = k.DeleteValue(appID)
			if a, err := registry.OpenKey(registry.CURRENT_USER, regPath(approvedRunPath), registry.SET_VALUE); err == nil {
				_ = a.DeleteValue(appID)
				a.Close()
			}
		}
		k.Close()
	}
	for _, lnk := range shortcutPaths() {
		os.Remove(lnk)
	}
	_ = registry.DeleteKey(registry.CURRENT_USER, regPath(uninstallPath+`\Prisme`))
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	// Caches seulement (navigateur des fenêtres, mises à jour) : les réglages restent dans %APPDATA%\Prisme.
	os.RemoveAll(filepath.Join(localAppData(), "Prisme"))
	os.RemoveAll(filepath.Join(localAppData(), "prisme-updater"))

	// La copie temporaire s'efface juste après sa fermeture.
	if sandbox != "" {
		return nil
	}
	cmd := exec.Command("cmd.exe", "/c", "ping 127.0.0.1 -n 3 >nul & del /f /q \""+self+"\"")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	_ = cmd.Start()
	return nil
}
