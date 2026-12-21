//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows/registry"
)

// HidHide (Nefarius) cache la vraie manette à toute appli absente de sa liste : Prisme la voit alors
// « débranchée ». Sur demande, Prisme s'ajoute à cette liste avec l'outil livré avec HidHide
// (pas besoin des droits admin : l'outil parle au pilote).

// Chemin de HidHideCLI.exe, d'après la désinstallation enregistrée (dossier choisi à l'installation).
func hidhideCLI() string {
	for _, root := range []string{`SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`, `SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall`} {
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, root, registry.ENUMERATE_SUB_KEYS)
		if err != nil {
			continue
		}
		names, _ := k.ReadSubKeyNames(-1)
		k.Close()
		for _, n := range names {
			sk, err := registry.OpenKey(registry.LOCAL_MACHINE, root+`\`+n, registry.QUERY_VALUE)
			if err != nil {
				continue
			}
			name, _, _ := sk.GetStringValue("DisplayName")
			loc, _, _ := sk.GetStringValue("InstallLocation")
			sk.Close()
			if name == "HidHide" && loc != "" {
				if p := filepath.Join(loc, "x64", "HidHideCLI.exe"); isFile(p) {
					return p
				}
			}
		}
	}
	if p := filepath.Join(os.Getenv("ProgramFiles"), "Nefarius Software Solutions", "HidHide", "x64", "HidHideCLI.exe"); isFile(p) {
		return p
	}
	return ""
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// Ajoute ce Prisme.exe aux applis autorisées de HidHide. Les manettes restent cachées aux jeux.
func hidhideAllowSelf() error {
	cli := hidhideCLI()
	if cli == "" {
		return errors.New("HidHide introuvable. Ouvre HidHide et ajoute Prisme.exe à ses applications.")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, cli, "--app-reg", exe)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	if out, err := cmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("HidHide a refusé : %s", msg)
	}
	return nil
}
