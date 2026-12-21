//go:build windows

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Tout se passe dans un dossier jetable et sous HKCU\Software\Prisme-Test : ni le vrai Prisme, ni ses
// raccourcis, ni le vrai registre ne sont touchés.

var pRegDeleteTreeW = windows.NewLazySystemDLL("advapi32.dll").NewProc("RegDeleteTreeW")

func dropTestKeys() {
	pRegDeleteTreeW.Call(uintptr(registry.CURRENT_USER), uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(`Software\Prisme-Test`))))
}

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

func setValues(t *testing.T, path string, values map[string]string) {
	t.Helper()
	k, _, err := registry.CreateKey(registry.CURRENT_USER, regPath(path), registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	for n, v := range values {
		if err := k.SetStringValue(n, v); err != nil {
			t.Fatal(err)
		}
	}
}

func value(path, name string) (string, bool) {
	k, err := registry.OpenKey(registry.CURRENT_USER, regPath(path), registry.QUERY_VALUE)
	if err != nil {
		return "", false
	}
	defer k.Close()
	v, _, err := k.GetStringValue(name)
	return v, err == nil
}

// Cible d'un raccourci, lue par Windows lui-même.
func shortcutTarget(t *testing.T, lnk string) string {
	t.Helper()
	pCoInitializeEx.Call(0, 0x2)
	var link uintptr
	if hr, _, _ := pCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidShellLink)), 0, 1, uintptr(unsafe.Pointer(&iidShellLinkW)), uintptr(unsafe.Pointer(&link))); hr != 0 {
		t.Fatalf("ShellLink 0x%08x", uint32(hr))
	}
	defer comRelease(link)
	var file uintptr
	comCall(link, 0, uintptr(unsafe.Pointer(&iidPersistFile)), uintptr(unsafe.Pointer(&file)))
	defer comRelease(file)
	if hr := comCall(file, 5, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(lnk))), 0); hr != 0 { // Load
		t.Fatalf("%s illisible (0x%08x)", lnk, uint32(hr))
	}
	buf := make([]uint16, windows.MAX_PATH)
	comCall(link, 3, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0, 0) // GetPath
	return windows.UTF16ToString(buf)
}

func TestElectronUpdateThenUninstall(t *testing.T) {
	if len(payload) < 1<<20 {
		t.Skip("payload\\Prisme.exe vide : lancer build.ps1 d'abord")
	}
	sandbox = t.TempDir()
	dropTestKeys()
	t.Cleanup(func() { dropTestKeys(); sandbox = "" })

	dir := installDir()
	keyOld := uninstallPath + `\7c0f3c2e-1d3b-5c63-9a3e-prisme-electron`
	keyOther := uninstallPath + `\AutreAppli`
	// Prisme 1.x installé par electron-builder, tel qu'il est chez l'utilisateur.
	write(t, filepath.Join(dir, "Prisme.exe"), "ancien electron")
	write(t, filepath.Join(dir, "resources", "app.asar"), "asar")
	write(t, filepath.Join(dir, "ffmpeg.dll"), "dll")
	write(t, filepath.Join(dir, "locales", "fr.pak"), "pak")
	write(t, filepath.Join(dir, uninstallerName), "ancien désinstalleur")
	roaming := filepath.Join(roamingAppData(), "Prisme")
	write(t, filepath.Join(roaming, "settings.json"), `{"app":{"theme":"liquide"}}`)
	write(t, filepath.Join(roaming, "Cache", "data_0"), "cache")
	write(t, filepath.Join(roaming, "Local State"), "{}")
	desktop := shortcutPaths()[1]
	write(t, desktop, "ancien raccourci")
	setValues(t, keyOld, map[string]string{"DisplayName": "Prisme 1.2.0", "UninstallString": `"` + dir + `\Uninstall Prisme.exe" /currentuser`})
	setValues(t, keyOther, map[string]string{"DisplayName": "Prisme Outils", "UninstallString": `"C:\Ailleurs\uninst.exe"`})
	setValues(t, runPath, map[string]string{appID: `"` + filepath.Join(dir, exeName) + `" --hidden`})

	setup := filepath.Join(t.TempDir(), "Prisme-Setup.exe")
	write(t, setup, "installeur 2.0")

	// Mise à jour lancée par l'ancien Prisme : « --updated /S ».
	if err := install(setup, true); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, exeName)); !bytes.Equal(got, payload) {
		t.Fatal("Prisme.exe n'est pas la nouvelle version")
	}
	if got, _ := os.ReadFile(filepath.Join(dir, uninstallerName)); string(got) != "installeur 2.0" {
		t.Fatalf("désinstalleur : %q", got)
	}
	for _, gone := range []string{filepath.Join(dir, "resources"), filepath.Join(dir, "ffmpeg.dll"), filepath.Join(dir, "locales"),
		filepath.Join(roaming, "Cache"), filepath.Join(roaming, "Local State")} {
		if exists(gone) {
			t.Fatalf("reste d'Electron : %s", gone)
		}
	}
	if got, _ := os.ReadFile(filepath.Join(roaming, "settings.json")); !strings.Contains(string(got), "liquide") {
		t.Fatal("réglages perdus")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 2 {
		t.Fatalf("dossier : %d fichiers (%v)", len(entries), entries)
	}
	if got := shortcutTarget(t, desktop); !strings.EqualFold(got, filepath.Join(dir, exeName)) {
		t.Fatalf("raccourci du Bureau -> %q", got)
	}
	if exists(shortcutPaths()[0]) {
		t.Fatal("une mise à jour a recréé un raccourci que l'utilisateur n'avait pas")
	}
	if v, _ := value(uninstallPath+`\Prisme`, "DisplayVersion"); v != version {
		t.Fatalf("version dans les applis : %q", v)
	}
	if v, _ := value(uninstallPath+`\Prisme`, "UninstallString"); !strings.Contains(v, uninstallerName) {
		t.Fatalf("UninstallString : %q", v)
	}
	if _, ok := value(keyOld, "DisplayName"); ok {
		t.Fatal("l'ancienne entrée « Prisme » est restée dans les applis")
	}
	if _, ok := value(keyOther, "DisplayName"); !ok {
		t.Fatal("une autre appli a été retirée")
	}

	// Installation normale (double-clic) : raccourcis créés.
	if err := install(setup, false); err != nil {
		t.Fatal(err)
	}
	if got := shortcutTarget(t, shortcutPaths()[0]); !strings.EqualFold(got, filepath.Join(dir, exeName)) {
		t.Fatalf("raccourci du menu Démarrer -> %q", got)
	}

	// Désinstallation : tout part sauf les réglages.
	write(t, filepath.Join(localAppData(), "Prisme", "WebView2", "x"), "cache")
	if err := uninstall(setup, true); err != nil {
		t.Fatal(err)
	}
	for _, gone := range append(shortcutPaths(), dir, filepath.Join(localAppData(), "Prisme")) {
		if exists(gone) {
			t.Fatalf("reste après désinstallation : %s", gone)
		}
	}
	if _, ok := value(runPath, appID); ok {
		t.Fatal("lancement avec Windows resté")
	}
	if _, ok := value(uninstallPath+`\Prisme`, "DisplayName"); ok {
		t.Fatal("entrée des applis restée")
	}
	if !exists(filepath.Join(roaming, "settings.json")) {
		t.Fatal("réglages effacés")
	}
}

// Le lancement avec Windows d'un autre programme (ou d'un Prisme ailleurs) n'est jamais retiré.
func TestUninstallKeepsForeignRunValue(t *testing.T) {
	sandbox = t.TempDir()
	dropTestKeys()
	t.Cleanup(func() { dropTestKeys(); sandbox = "" })
	setValues(t, runPath, map[string]string{appID: `"D:\Autre\Prisme.exe" --hidden`})
	if err := uninstall(filepath.Join(t.TempDir(), "x.exe"), true); err != nil {
		t.Fatal(err)
	}
	if _, ok := value(runPath, appID); !ok {
		t.Fatal("valeur d'un autre Prisme retirée")
	}
}
