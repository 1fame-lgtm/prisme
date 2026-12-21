//go:build windows

package main

// Processus Windows (repris de lib/processes.js et lib/memory.js) : liste, chemin de l'exe, fenêtre au
// premier plan, priorité, fermeture propre, RAM Boost.

import (
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

type procInfo struct {
	PID, Parent uint32
	Exe         string
}

func listProcesses() []procInfo {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	var out []procInfo
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		out = append(out, procInfo{PID: e.ProcessID, Parent: e.ParentProcessID, Exe: windows.UTF16ToString(e.ExeFile[:])})
	}
	return out
}

func withProcess[T any](pid uint32, access uint32, work func(h windows.Handle) T) (T, bool) {
	var zero T
	h, err := windows.OpenProcess(access, false, pid)
	if err != nil || h == 0 {
		return zero, false // processus protégé (système, anti-triche) ou déjà fermé
	}
	defer windows.CloseHandle(h)
	return work(h), true
}

// Chemin complet de l'exe, ou "" si Windows ne le donne pas (processus protégé).
func exePath(pid uint32) string {
	s, _ := withProcess(pid, windows.PROCESS_QUERY_LIMITED_INFORMATION, func(h windows.Handle) string {
		buf := make([]uint16, 32768)
		size := uint32(len(buf))
		r, _, _ := pQueryFullProcessImageNameW.Call(uintptr(h), 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
		if r == 0 {
			return ""
		}
		return windows.UTF16ToString(buf[:size])
	})
	return s
}

type processMemoryCounters struct {
	Size                       uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
	PrivateUsage               uintptr
}

func processCounters(pid uint32) (processMemoryCounters, bool) {
	return withProcess(pid, windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_VM_READ, func(h windows.Handle) processMemoryCounters {
		c := processMemoryCounters{Size: uint32(unsafe.Sizeof(processMemoryCounters{}))}
		pK32GetProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&c)), uintptr(c.Size))
		return c
	})
}

// Mémoire utilisée (octets), ou 0 si inaccessible.
func processMemory(pid uint32) int64 {
	c, ok := processCounters(pid)
	if !ok {
		return 0
	}
	return int64(c.WorkingSetSize)
}

// Jeu Direct3D en plein écran exclusif : Windows ne dessine alors aucune fenêtre par-dessus
// (HUD, viseur), seuls les overlays injectés dans le jeu (Discord, Steam) y arrivent.
func exclusiveFullscreen() bool {
	var st int32
	r, _, _ := pSHQueryUserNotificationState.Call(uintptr(unsafe.Pointer(&st)))
	return r == 0 && st == 3 // QUNS_RUNNING_D3D_FULL_SCREEN
}

// Titre de la fenêtre au premier plan, sans « (64-bit, DX11…) » : « Rocket League ».
func foregroundTitle() string {
	hwnd, _, _ := pGetForegroundWindow.Call()
	if hwnd == 0 {
		return ""
	}
	buf := make([]uint16, 256)
	n, _, _ := pGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	title := windows.UTF16ToString(buf[:n])
	if i := strings.Index(title, " ("); i > 0 {
		title = title[:i]
	}
	return strings.TrimSpace(title)
}

func foregroundPid() uint32 {
	hwnd, _, _ := pGetForegroundWindow.Call()
	if hwnd == 0 {
		return 0
	}
	return windowPid(hwnd)
}

func windowPid(hwnd uintptr) uint32 {
	var pid uint32
	pGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	return pid
}

var (
	enumMu    sync.Mutex
	enumVisit func(hwnd uintptr)
)
var enumCallback = syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
	if enumVisit != nil {
		enumVisit(hwnd)
	}
	return 1
})

// Le rappel d'EnumWindows tourne sur le fil appelant : un verrou suffit pour l'appeler de n'importe où.
func forEachWindow(visit func(hwnd uintptr)) {
	enumMu.Lock()
	defer enumMu.Unlock()
	enumVisit = visit
	pEnumWindows.Call(enumCallback, 0)
	enumVisit = nil
}

// Programmes qui ont au moins une fenêtre visible avec un titre (ce que l'utilisateur voit).
func pidsWithVisibleWindows() map[uint32]bool {
	pids := map[uint32]bool{}
	forEachWindow(func(hwnd uintptr) {
		if isWindowVisible(hwnd) {
			if n, _, _ := pGetWindowTextLengthW.Call(hwnd); n > 0 {
				pids[windowPid(hwnd)] = true
			}
		}
	})
	return pids
}

// Demande poliment à un programme de se fermer (comme cliquer sur sa croix).
func askToClose(pid uint32) int {
	sent := 0
	forEachWindow(func(hwnd uintptr) {
		if windowPid(hwnd) == pid {
			if r, _, _ := pPostMessageW.Call(hwnd, WM_CLOSE, 0, 0); r != 0 {
				sent++
			}
		}
	})
	return sent
}

func isRunning(pid uint32) bool {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		// Accès refusé : le processus existe (autre compte ou protégé).
		return err == windows.ERROR_ACCESS_DENIED
	}
	defer windows.CloseHandle(h)
	ev, _ := windows.WaitForSingleObject(h, 0)
	return ev == uint32(windows.WAIT_TIMEOUT)
}

func killProcess(pid uint32) error {
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, pid)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	return windows.TerminateProcess(h, 1)
}

// false si le jeu refuse (anti-triche).
func setPriorityHigh(pid uint32) bool {
	ok, _ := withProcess(pid, windows.PROCESS_SET_INFORMATION, func(h windows.Handle) bool {
		r, _, _ := pSetPriorityClass.Call(uintptr(h), 0x80)
		return r != 0
	})
	return ok
}

// ---------- RAM Boost ----------

// Jamais vidés : bureau, son, saisie, anti-triche, et Prisme lui-même.
var protectedExes = map[string]bool{
	"explorer.exe": true, "dwm.exe": true, "audiodg.exe": true, "ctfmon.exe": true, "textinputhost.exe": true, "searchhost.exe": true,
	"startmenuexperiencehost.exe": true, "shellexperiencehost.exe": true, "sihost.exe": true, "easyanticheat.exe": true,
	"easyanticheat_eos.exe": true, "beservice.exe": true, "vgc.exe": true, "vgtray.exe": true, "faceitclient.exe": true,
	"faceit.exe": true, "prisme.exe": true, "electron.exe": true,
}

type memStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

func memoryStatus() (total, available uint64) {
	s := memStatusEx{Length: uint32(unsafe.Sizeof(memStatusEx{}))}
	pGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&s)))
	return s.TotalPhys, s.AvailPhys
}

// Programmes à vider. Le jeu (et tout ce qu'il a lancé) et le premier plan sont protégés.
func pickTargets(list []procInfo, keep map[uint32]bool, isGame func(string) bool, self uint32) []procInfo {
	prot := map[uint32]bool{self: true, 0: true, 4: true}
	for pid := range keep {
		prot[pid] = true
	}
	for _, p := range list {
		if isGame(p.Exe) {
			prot[p.PID] = true
		}
	}
	// Les enfants d'un processus protégé (lanceur du jeu, moteur web d'un jeu…) sont protégés aussi.
	for grew := true; grew; {
		grew = false
		for _, p := range list {
			if !prot[p.PID] && prot[p.Parent] && p.Parent > 4 {
				prot[p.PID] = true
				grew = true
			}
		}
	}
	var out []procInfo
	for _, p := range list {
		if !prot[p.PID] && !protectedExes[strings.ToLower(p.Exe)] {
			out = append(out, p)
		}
	}
	return out
}

type trimResult struct {
	Before  uint64 `json:"before"`
	After   uint64 `json:"after"`
	Freed   uint64 `json:"freed"`
	Trimmed int    `json:"trimmed"`
}

func trimProcesses(pids []uint32) trimResult {
	_, before := memoryStatus()
	trimmed := 0
	for _, pid := range pids {
		h, err := windows.OpenProcess(0x400|0x100, false, pid) // QUERY_INFORMATION | SET_QUOTA
		if err != nil {
			continue
		}
		if r, _, _ := pK32EmptyWorkingSet.Call(uintptr(h)); r != 0 {
			trimmed++
		}
		windows.CloseHandle(h)
	}
	_, after := memoryStatus()
	freed := uint64(0)
	if after > before {
		freed = after - before
	}
	return trimResult{before, after, freed, trimmed}
}

func ramBoost(keep map[uint32]bool, isGame func(string) bool) trimResult {
	targets := pickTargets(listProcesses(), keep, isGame, windows.GetCurrentProcessId())
	pids := make([]uint32, len(targets))
	for i, p := range targets {
		pids[i] = p.PID
	}
	return trimProcesses(pids)
}

// Rend à Windows la mémoire de Prisme qui ne sert pas en ce moment (comme Windows quand la RAM manque).
func trimSelf() {
	h := windows.CurrentProcess()
	pK32EmptyWorkingSet.Call(uintptr(h))
}
