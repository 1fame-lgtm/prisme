//go:build windows

package main

// Fil de l'interface : tout l'état de Prisme vit sur un seul fil Windows (celui de la boucle de messages),
// comme le processus principal d'Electron. Le travail lent tourne dans des goroutines qui renvoient leur
// résultat avec ui.post(fn). Les minuteurs sont des SetTimer : aucun fil en plus, aucun réveil inutile.

import (
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

const (
	wmRunQueue    = WM_APP + 1
	wmTrayIcon    = WM_APP + 2
	wmSecondStart = WM_APP + 3
	wmQuitRequest = WM_APP + 4 // envoyé par l'installeur : fermer proprement
)

type wndHandler func(hwnd uintptr, msg uint32, wp, lp uintptr) (uintptr, bool)

type uiLoop struct {
	hub      uintptr // fenêtre cachée : file d'attente, minuteurs, icône de notification, messages diffusés
	threadID uint32

	mu      sync.Mutex
	queue   []func()
	waiting bool

	timers    map[uintptr]*uiTimer
	nextTimer uintptr

	handlers map[uintptr]wndHandler
	creating wndHandler // fenêtre en cours de création : ses premiers messages arrivent avant CreateWindowEx
	classes  map[string]bool

	onBroadcast func(msg uint32, wp, lp uintptr) // changements d'écran, fin de session…
}

type uiTimer struct {
	fn     func()
	repeat bool
}

var ui = &uiLoop{timers: map[uintptr]*uiTimer{}, handlers: map[uintptr]wndHandler{}, classes: map[string]bool{}, nextTimer: 100}

var (
	pGetCurrentThreadId = kernel32.NewProc("GetCurrentThreadId")
	wndProcCallback     = syscall.NewCallback(globalWndProc)
)

func globalWndProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	h := ui.handlers[hwnd]
	if h == nil && ui.creating != nil {
		h = ui.creating
		ui.handlers[hwnd] = h
	}
	if h != nil {
		if r, done := h(hwnd, msg, wp, lp); done {
			return r
		}
	}
	if msg == WM_DESTROY {
		delete(ui.handlers, hwnd)
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, uintptr(msg), wp, lp)
	return r
}

func (u *uiLoop) registerClass(name string, style uint32, cursor bool) {
	if u.classes[name] {
		return
	}
	wc := WNDCLASSEXW{
		Size:      uint32(unsafe.Sizeof(WNDCLASSEXW{})),
		Style:     style,
		WndProc:   wndProcCallback,
		Instance:  moduleHandle(),
		ClassName: u16(name),
		Icon:      appIcon(32),
		IconSm:    appIcon(16),
	}
	if cursor {
		wc.Cursor, _, _ = pLoadCursorW.Call(0, IDC_ARROW)
	}
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	u.classes[name] = true
}

// Crée une fenêtre dont les messages vont à handler (fil de l'interface uniquement).
func (u *uiLoop) createWindow(class string, exStyle, style uint32, title string, x, y, w, h int32, parent uintptr, handler wndHandler) uintptr {
	u.creating = handler
	hwnd, _, _ := pCreateWindowExW.Call(uintptr(exStyle), uintptr(unsafe.Pointer(u16(class))), uintptr(unsafe.Pointer(u16(title))),
		uintptr(style), uintptr(x), uintptr(y), uintptr(w), uintptr(h), parent, 0, moduleHandle(), 0)
	u.creating = nil
	if hwnd != 0 {
		u.handlers[hwnd] = handler
	}
	return hwnd
}

func (u *uiLoop) start() {
	runtime.LockOSThread()
	tid, _, _ := pGetCurrentThreadId.Call()
	u.threadID = uint32(tid)
	u.registerClass("PrismeHub", 0, false)
	u.hub = u.createWindow("PrismeHub", WS_EX_TOOLWINDOW, WS_POPUP, "Prisme", 0, 0, 0, 0, 0, u.hubProc)
}

var taskbarCreatedMsg uint32

func (u *uiLoop) hubProc(hwnd uintptr, msg uint32, wp, lp uintptr) (uintptr, bool) {
	switch msg {
	case wmRunQueue:
		u.runQueue()
		return 0, true
	case WM_TIMER:
		if t := u.timers[wp]; t != nil {
			if !t.repeat {
				pKillTimer.Call(u.hub, wp)
				delete(u.timers, wp)
			}
			safeRun(t.fn)
		}
		return 0, true
	case WM_HOTKEY:
		safeRun(func() { onHotkey(int(wp)) })
		return 0, true
	case wmTrayIcon:
		safeRun(func() { onTrayMessage(uint32(lp & 0xffff)) })
		return 0, true
	case wmSecondStart:
		safeRun(onSecondInstance)
		return 0, true
	case wmQuitRequest:
		safeRun(onQuitRequest)
		return 0, true
	case WM_DISPLAYCHANGE, WM_SETTINGCHANGE, WM_POWERBROADCAST, WM_QUERYENDSESSION, WM_ENDSESSION:
		if u.onBroadcast != nil {
			cb := u.onBroadcast
			safeRun(func() { cb(msg, wp, lp) })
		}
		if msg == WM_QUERYENDSESSION {
			return 1, true
		}
		return 0, true
	}
	if taskbarCreatedMsg != 0 && msg == taskbarCreatedMsg {
		safeRun(onTaskbarCreated)
		return 0, true
	}
	return 0, false
}

// Une erreur dans une action ne doit jamais faire tomber Prisme (ni laisser l'écran modifié).
func safeRun(fn func()) {
	defer func() {
		if r := recover(); r != nil {
			logError("plantage évité : %v\n%s", r, stackTrace())
		}
	}()
	fn()
}

func stackTrace() string {
	buf := make([]byte, 8192)
	return string(buf[:runtime.Stack(buf, false)])
}

// Depuis n'importe quel fil : fn tournera sur le fil de l'interface, dans l'ordre.
func (u *uiLoop) post(fn func()) {
	u.mu.Lock()
	u.queue = append(u.queue, fn)
	wake := !u.waiting
	u.waiting = true
	u.mu.Unlock()
	if wake {
		pPostMessageW.Call(u.hub, wmRunQueue, 0, 0)
	}
}

func (u *uiLoop) runQueue() {
	u.mu.Lock()
	batch := u.queue
	u.queue = nil
	u.waiting = false
	u.mu.Unlock()
	for _, fn := range batch {
		safeRun(fn)
	}
}

// Fil de l'interface uniquement.
func (u *uiLoop) after(ms uint32, fn func()) uintptr {
	return u.addTimer(ms, fn, false)
}

func (u *uiLoop) every(ms uint32, fn func()) uintptr {
	return u.addTimer(ms, fn, true)
}

func (u *uiLoop) addTimer(ms uint32, fn func(), repeat bool) uintptr {
	u.nextTimer++
	id := u.nextTimer
	if ms == 0 {
		ms = 1
	}
	u.timers[id] = &uiTimer{fn, repeat}
	pSetTimer.Call(u.hub, id, uintptr(ms), 0)
	return id
}

func (u *uiLoop) cancel(id uintptr) {
	if id == 0 {
		return
	}
	if _, ok := u.timers[id]; ok {
		pKillTimer.Call(u.hub, id)
		delete(u.timers, id)
	}
}

// Lance fn dans une goroutine, puis done(résultat) sur le fil de l'interface.
func background[T any](fn func() (T, error), done func(T, error)) {
	go func() {
		var v T
		var err error
		func() {
			defer func() {
				if r := recover(); r != nil {
					err = errorf("Erreur interne : %v", r)
					logError("plantage évité (tâche de fond) : %v\n%s", r, stackTrace())
				}
			}()
			v, err = fn()
		}()
		ui.post(func() { done(v, err) })
	}()
}

func (u *uiLoop) run() {
	var msg MSG
	for {
		r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

func (u *uiLoop) quit() { pPostQuitMessage.Call(0) }
