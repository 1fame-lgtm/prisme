//go:build windows

package main

// WebView2 sans Electron : une liaison COM minimale, écrite pour Prisme. On n'utilise de go-webview2 que le
// chargeur (création de l'environnement) et combridge (objets COM écrits en Go). Le reste de go-webview2
// ferme le programme sur la moindre erreur (os.Exit, log.Fatal) : inacceptable quand l'écran est modifié.
//
// Un seul environnement (un processus navigateur) partagé par la fenêtre principale et la confirmation.
// Quand plus aucune fenêtre ne l'utilise, il est relâché : le navigateur se ferme et rend toute sa mémoire.

import (
	"errors"
	"fmt"
	"strings"
	"syscall"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/combridge"
	"github.com/wailsapp/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

// ---------- appels COM ----------

func comCall(obj uintptr, index int, args ...uintptr) uintptr {
	vtbl := *(*uintptr)(unsafe.Pointer(obj))
	fn := *(*uintptr)(unsafe.Pointer(vtbl + uintptr(index)*unsafe.Sizeof(uintptr(0))))
	all := make([]uintptr, 0, len(args)+1)
	all = append(all, obj)
	all = append(all, args...)
	r, _, _ := syscall.SyscallN(fn, all...)
	return r
}

func comAddRef(obj uintptr) {
	if obj != 0 {
		comCall(obj, 1)
	}
}

func comRelease(obj uintptr) {
	if obj != 0 {
		comCall(obj, 2)
	}
}

func mustGUID(s string) *windows.GUID {
	g, err := windows.GUIDFromString(s)
	if err != nil {
		panic(err)
	}
	return &g
}

func comQI(obj uintptr, iid *windows.GUID) uintptr {
	var out uintptr
	if obj == 0 || comCall(obj, 0, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out))) != 0 {
		return 0
	}
	return out
}

// Lit une chaîne LPWSTR rendue par WebView2 (à libérer avec CoTaskMemFree).
func comString(obj uintptr, index int) string {
	var p uintptr
	if comCall(obj, index, uintptr(unsafe.Pointer(&p))) != 0 || p == 0 {
		return ""
	}
	return coTaskMemFreeString(p)
}

func hresultErr(what string, hr uintptr) error {
	if hr == 0 {
		return nil
	}
	return fmt.Errorf("%s : WebView2 a répondu 0x%08x", what, uint32(hr))
}

var (
	iidController2  = mustGUID("{c979903e-d4ca-4228-92eb-47ee3fa96eab}")
	iidCoreWebView3 = mustGUID("{A0D6DF20-3B92-416D-AA0C-437A9C727857}")
	iidSettings3    = mustGUID("{fdb5ab74-af33-4854-84f0-0a631deb5eba}")
	iidSettings9    = mustGUID("{0528A73B-E92D-49F4-927A-E547DDDAA37D}")
)

// ---------- objets COM écrits en Go (rappels de WebView2) ----------

type hControllerCompleted interface {
	combridge.IUnknown
	ControllerCompleted(hr, controller uintptr) uintptr
}
type hWebMessage interface {
	combridge.IUnknown
	WebMessage(sender, args uintptr) uintptr
}
type hResource interface {
	combridge.IUnknown
	Resource(sender, args uintptr) uintptr
}
type hNavCompleted interface {
	combridge.IUnknown
	NavCompleted(sender, args uintptr) uintptr
}
type hNavStarting interface {
	combridge.IUnknown
	NavStarting(sender, args uintptr) uintptr
}
type hProcessFailed interface {
	combridge.IUnknown
	ProcessFailed(sender, args uintptr) uintptr
}
type hSuspended interface {
	combridge.IUnknown
	Suspended(hr, ok uintptr) uintptr
}
type hCaptured interface {
	combridge.IUnknown
	Captured(hr uintptr) uintptr
}
type hNewWindow interface {
	combridge.IUnknown
	NewWindow(sender, args uintptr) uintptr
}

// Un seul type Go pour tous les rappels : chacun appelle fn.
type comCallback struct{ fn func(a, b uintptr) uintptr }

func (c *comCallback) ControllerCompleted(a, b uintptr) uintptr { return c.fn(a, b) }
func (c *comCallback) WebMessage(a, b uintptr) uintptr          { return c.fn(a, b) }
func (c *comCallback) Resource(a, b uintptr) uintptr            { return c.fn(a, b) }
func (c *comCallback) NavCompleted(a, b uintptr) uintptr        { return c.fn(a, b) }
func (c *comCallback) NavStarting(a, b uintptr) uintptr         { return c.fn(a, b) }
func (c *comCallback) ProcessFailed(a, b uintptr) uintptr       { return c.fn(a, b) }
func (c *comCallback) NewWindow(a, b uintptr) uintptr           { return c.fn(a, b) }
func (c *comCallback) Suspended(a, b uintptr) uintptr           { return c.fn(a, b) }
func (c *comCallback) Captured(a uintptr) uintptr               { return c.fn(a, 0) }

func init() {
	combridge.RegisterVTable[combridge.IUnknown, hControllerCompleted]("{6c4819f3-c9b7-4260-8127-c9f5bde7f68c}",
		func(this, a, b uintptr) uintptr {
			return combridge.Resolve[hControllerCompleted](this).ControllerCompleted(a, b)
		})
	combridge.RegisterVTable[combridge.IUnknown, hWebMessage]("{57213f19-00e6-49fa-8e07-898ea01ecbd2}",
		func(this, a, b uintptr) uintptr { return combridge.Resolve[hWebMessage](this).WebMessage(a, b) })
	combridge.RegisterVTable[combridge.IUnknown, hResource]("{ab00b74c-15f1-4646-80e8-e76341d25d71}",
		func(this, a, b uintptr) uintptr { return combridge.Resolve[hResource](this).Resource(a, b) })
	combridge.RegisterVTable[combridge.IUnknown, hNavCompleted]("{d33a35bf-1c49-4f98-93ab-006e0533fe1c}",
		func(this, a, b uintptr) uintptr { return combridge.Resolve[hNavCompleted](this).NavCompleted(a, b) })
	combridge.RegisterVTable[combridge.IUnknown, hNavStarting]("{9adbe429-f36d-432b-9ddc-f8881fbd76e3}",
		func(this, a, b uintptr) uintptr { return combridge.Resolve[hNavStarting](this).NavStarting(a, b) })
	combridge.RegisterVTable[combridge.IUnknown, hProcessFailed]("{79e0aea4-990b-42d9-aa1d-0fcc2e5bc7f1}",
		func(this, a, b uintptr) uintptr { return combridge.Resolve[hProcessFailed](this).ProcessFailed(a, b) })
	combridge.RegisterVTable[combridge.IUnknown, hSuspended]("{00F206A7-9D17-4605-91F6-4E8E4DE192E3}",
		func(this, a, b uintptr) uintptr { return combridge.Resolve[hSuspended](this).Suspended(a, b) })
	combridge.RegisterVTable[combridge.IUnknown, hCaptured]("{697e05e9-3d8f-45fa-96f4-8ffe1ededaf5}",
		func(this, a uintptr) uintptr { return combridge.Resolve[hCaptured](this).Captured(a) })
	combridge.RegisterVTable[combridge.IUnknown, hNewWindow]("{d4c185fe-c81c-4989-97af-2d3fa7ab5651}",
		func(this, a, b uintptr) uintptr { return combridge.Resolve[hNewWindow](this).NewWindow(a, b) })
}

type closer interface{ Close() error }

// ---------- environnement partagé ----------

type envState struct {
	env      uintptr
	creating bool
	waiting  []func(env uintptr, err error)
	users    int
	handler  closer
	dataDir  string
}

var webEnv = &envState{}

type envCompleted struct {
	done func(hr webviewloader.HRESULT, env *combridge.IUnknownImpl)
}

func (e *envCompleted) EnvironmentCompleted(hr webviewloader.HRESULT, env *combridge.IUnknownImpl) webviewloader.HRESULT {
	e.done(hr, env)
	return 0
}

// Arguments du navigateur : rien en arrière-plan (pas de réseau ni de mise à jour de composants), un seul
// processus de page (Prisme n'a qu'un site).
const browserArgs = "--disable-background-networking --renderer-process-limit=1 --disable-features=Translate,msSmartScreenProtection"

// Mode capture : la fenêtre est hors de l'écran, Chromium doit dessiner quand même.
const shotBrowserArgs = "--disable-background-networking --renderer-process-limit=1 --disable-features=Translate,msSmartScreenProtection,CalculateNativeWinOcclusion"

func acquireEnv(cb func(env uintptr, err error)) {
	e := webEnv
	e.users++
	if e.env != 0 {
		cb(e.env, nil)
		return
	}
	e.waiting = append(e.waiting, cb)
	if e.creating {
		return
	}
	e.creating = true
	handler := &envCompleted{}
	handler.done = func(hr webviewloader.HRESULT, env *combridge.IUnknownImpl) {
		e.creating = false
		var err error
		if hr != 0 || env == nil {
			err = fmt.Errorf("WebView2 n'a pas démarré (0x%08x). Installe ou répare « Microsoft Edge WebView2 Runtime ».", uint32(hr))
		} else {
			e.env = uintptr(unsafe.Pointer(env))
			comAddRef(e.env) // le chargeur relâche le sien en sortant
		}
		waiting := e.waiting
		e.waiting = nil
		for _, w := range waiting {
			w(e.env, err)
		}
		if err != nil {
			e.users = 0
		}
	}
	err := webviewloader.CreateCoreWebView2EnvironmentWithOptions(handler,
		webviewloader.WithUserDataFolder(e.dataDir),
		webviewloader.WithAdditionalBrowserArguments(map[bool]string{false: browserArgs, true: shotBrowserArgs}[shotsDir != ""]),
		webviewloader.WithLanguage("fr-FR"))
	if err != nil {
		e.creating = false
		waiting := e.waiting
		e.waiting = nil
		e.users = 0
		for _, w := range waiting {
			w(0, fmt.Errorf("WebView2 introuvable : installe « Microsoft Edge WebView2 Runtime » (%v).", err))
		}
	}
}

func releaseEnv() {
	e := webEnv
	if e.users > 0 {
		e.users--
	}
	if e.users == 0 && e.env != 0 {
		comRelease(e.env)
		e.env = 0
	}
}

// ---------- une vue ----------

type webOptions struct {
	url        string
	script     string // injecté avant chaque page (pont window.prisme)
	serve      func(uri string) (body []byte, mime string, status int)
	onMessage  func(msg string)
	onLoaded   func()
	onFailed   func(err error)  // création impossible ou navigateur mort : la fenêtre doit se fermer
	onExternal func(uri string) // lien qui voudrait ouvrir une nouvelle fenêtre
}

type WebView struct {
	hwnd       uintptr
	opts       webOptions
	env        uintptr
	controller uintptr
	core       uintptr
	core3      uintptr
	handlers   []closer
	closed     bool
	visible    bool
	suspended  bool
	suspendCb  closer
	nativeDrag bool // WebView2 gère lui-même « -webkit-app-region: drag »
}

func newWebView(hwnd uintptr, opts webOptions) *WebView {
	w := &WebView{hwnd: hwnd, opts: opts, visible: true}
	acquireEnv(func(env uintptr, err error) {
		if w.closed {
			if err == nil {
				releaseEnv()
			}
			return
		}
		if err != nil {
			w.closed = true
			w.fail(err)
			return
		}
		w.env = env
		w.createController()
	})
	return w
}

func (w *WebView) fail(err error) {
	logError("WebView2 : %v", err)
	if w.opts.onFailed != nil {
		w.opts.onFailed(err)
	}
}

func (w *WebView) keep(c closer) { w.handlers = append(w.handlers, c) }

func (w *WebView) createController() {
	cb := combridge.New[hControllerCompleted](&comCallback{func(hr, controller uintptr) uintptr {
		if w.closed {
			if controller != 0 {
				comCall(controller, 24) // Close
			}
			return 0
		}
		if hr != 0 || controller == 0 {
			w.closed = true
			w.dropEnv()
			w.fail(hresultErr("création de la vue", hr))
			return 0
		}
		comAddRef(controller)
		w.controller = controller
		w.setup()
		return 0
	}})
	w.keep(cb)
	if hr := comCall(w.env, 3, w.hwnd, cb.Ref()); hr != 0 {
		w.closed = true
		w.dropEnv()
		w.fail(hresultErr("création de la vue", hr))
	}
}

func (w *WebView) setup() {
	var core uintptr
	comCall(w.controller, 25, uintptr(unsafe.Pointer(&core)))
	if core == 0 {
		w.fail(fmt.Errorf("WebView2 sans page"))
		return
	}
	w.core = core
	w.core3 = comQI(core, iidCoreWebView3)

	// Fond transparent : l'acrylique de la fenêtre se voit à travers la page, comme dans Electron.
	if c2 := comQI(w.controller, iidController2); c2 != 0 {
		comCall(c2, 27, 0)
		comRelease(c2)
	}

	var settings uintptr
	comCall(core, 3, uintptr(unsafe.Pointer(&settings)))
	if settings != 0 {
		comCall(settings, 10, 0) // barre d'état
		comCall(settings, 12, boolArg(devMode))
		comCall(settings, 14, boolArg(devMode)) // menu clic droit
		comCall(settings, 18, 0)                // zoom Ctrl+molette
		comCall(settings, 20, 0)                // page d'erreur
		if s3 := comQI(settings, iidSettings3); s3 != 0 {
			comCall(s3, 24, boolArg(devMode)) // F5, Ctrl+R, Ctrl+P… (comme une appli, pas un navigateur)
			comRelease(s3)
		}
		// « -webkit-app-region: drag » compris par WebView2 : la barre se déplace comme dans Electron.
		if s9 := comQI(settings, iidSettings9); s9 != 0 {
			w.nativeDrag = comCall(s9, 38, 1) == 0
			comRelease(s9)
		}
		comRelease(settings)
	}

	var token int64
	tok := uintptr(unsafe.Pointer(&token))

	msg := combridge.New[hWebMessage](&comCallback{func(_, args uintptr) uintptr {
		if w.closed || w.opts.onMessage == nil {
			return 0
		}
		var p uintptr
		if comCall(args, 5, uintptr(unsafe.Pointer(&p))) == 0 && p != 0 {
			text := coTaskMemFreeString(p)
			w.opts.onMessage(text)
		}
		return 0
	}})
	w.keep(msg)
	comCall(core, 34, msg.Ref(), tok)

	if w.opts.serve != nil {
		res := combridge.New[hResource](&comCallback{func(_, args uintptr) uintptr {
			w.serveRequest(args)
			return 0
		}})
		w.keep(res)
		comCall(core, 55, res.Ref(), tok)
		comCall(core, 57, uintptr(unsafe.Pointer(u16(appOrigin+"/*"))), 0)
	}

	nav := combridge.New[hNavStarting](&comCallback{func(_, args uintptr) uintptr {
		uri := comString(args, 3)
		if !strings.HasPrefix(uri, appOrigin+"/") {
			comCall(args, 8, 1) // Cancel : la fenêtre de Prisme ne quitte jamais ses pages
			if w.opts.onExternal != nil && strings.HasPrefix(uri, "https://") {
				w.opts.onExternal(uri)
			}
		}
		return 0
	}})
	w.keep(nav)
	comCall(core, 7, nav.Ref(), tok)

	done := combridge.New[hNavCompleted](&comCallback{func(_, _ uintptr) uintptr {
		if !w.closed && w.opts.onLoaded != nil {
			w.opts.onLoaded()
		}
		return 0
	}})
	w.keep(done)
	comCall(core, 15, done.Ref(), tok)

	popup := combridge.New[hNewWindow](&comCallback{func(_, args uintptr) uintptr {
		uri := comString(args, 3)
		comCall(args, 6, 1) // Handled : jamais de fenêtre de navigateur
		if w.opts.onExternal != nil {
			w.opts.onExternal(uri)
		}
		return 0
	}})
	w.keep(popup)
	comCall(core, 44, popup.Ref(), tok)

	failed := combridge.New[hProcessFailed](&comCallback{func(_, args uintptr) uintptr {
		var kind int32
		comCall(args, 3, uintptr(unsafe.Pointer(&kind)))
		logError("WebView2 : processus arrêté (type %d)", kind)
		if kind == 0 { // navigateur entier : la vue est morte, la fenêtre se recrée
			ui.post(func() { w.fail(fmt.Errorf("le navigateur intégré s'est arrêté")) })
			return 0
		}
		if !w.closed {
			ui.post(func() {
				if !w.closed && w.core != 0 {
					comCall(w.core, 31) // Reload
				}
			})
		}
		return 0
	}})
	w.keep(failed)
	comCall(core, 25, failed.Ref(), tok)

	if w.opts.script != "" {
		script := w.opts.script
		if w.nativeDrag {
			script = "window.__prismeNativeDrag=true;" + script
		}
		comCall(core, 27, uintptr(unsafe.Pointer(u16(script))), 0)
	}
	w.resize()
	comCall(w.controller, 4, boolArg(w.visible))
	comCall(core, 5, uintptr(unsafe.Pointer(u16(w.opts.url))))
}

func boolArg(b bool) uintptr {
	if b {
		return 1
	}
	return 0
}

const appOrigin = "https://prisme.app"

func (w *WebView) serveRequest(args uintptr) {
	var req uintptr
	comCall(args, 3, uintptr(unsafe.Pointer(&req)))
	if req == 0 {
		return
	}
	uri := comString(req, 3)
	comRelease(req)
	body, mime, status := w.opts.serve(uri)
	reason := "OK"
	if status != 200 {
		reason = "Not Found"
	}
	headers := "Content-Type: " + mime + "\r\nCache-Control: no-store\r\nX-Content-Type-Options: nosniff"
	var data uintptr
	if len(body) > 0 {
		data = uintptr(unsafe.Pointer(&body[0]))
	}
	stream, _, _ := pSHCreateMemStream.Call(data, uintptr(len(body)))
	var resp uintptr
	hr := comCall(w.env, 4, stream, uintptr(status), uintptr(unsafe.Pointer(u16(reason))), uintptr(unsafe.Pointer(u16(headers))), uintptr(unsafe.Pointer(&resp)))
	if hr == 0 && resp != 0 {
		comCall(args, 5, resp)
		comRelease(resp)
	}
	comRelease(stream)
}

// La vue occupe toute la zone client de la fenêtre (pixels réels).
func (w *WebView) resize() {
	if w.controller == 0 {
		return
	}
	r := getClientRect(w.hwnd)
	comCall(w.controller, 6, uintptr(unsafe.Pointer(&r)))
}

func (w *WebView) notifyMoved() {
	if w.controller != 0 {
		comCall(w.controller, 23)
	}
}

func (w *WebView) focus() {
	if w.controller != 0 {
		comCall(w.controller, 12, 0) // COREWEBVIEW2_MOVE_FOCUS_REASON_PROGRAMMATIC
	}
}

// Fenêtre réduite : la page s'endort (plus de dessin ni de minuteurs) et rend une partie de sa mémoire.
func (w *WebView) setVisible(visible bool) {
	w.visible = visible
	if w.controller == 0 {
		return
	}
	if visible {
		if w.suspended && w.core3 != 0 {
			comCall(w.core3, 69) // Resume
			w.suspended = false
		}
		comCall(w.controller, 4, 1)
		return
	}
	comCall(w.controller, 4, 0)
	if w.core3 != 0 {
		if w.suspendCb == nil {
			cb := combridge.New[hSuspended](&comCallback{func(_, _ uintptr) uintptr { return 0 }})
			w.suspendCb = cb
		}
		if comCall(w.core3, 68, w.suspendCb.(*combridge.ComObject[hSuspended]).Ref()) == 0 {
			w.suspended = true
		}
	}
}

// Envoie un message à la page (texte JSON). Sans effet si la vue n'est pas prête ou déjà fermée.
func (w *WebView) post(text string) {
	if w.closed || w.core == 0 {
		return
	}
	if w.suspended {
		return // la page dort : elle relira l'état complet en se réveillant
	}
	comCall(w.core, 33, uintptr(unsafe.Pointer(u16(text))))
}

func (w *WebView) ready() bool { return !w.closed && w.core != 0 }

// Image PNG de ce que montre la page (mode capture : voir le vrai rendu sans rien afficher).
func (w *WebView) capture(path string, done func(error)) {
	if !w.ready() {
		done(errors.New("page pas prête"))
		return
	}
	var stream uintptr
	// STGM_CREATE | STGM_WRITE, FILE_ATTRIBUTE_NORMAL
	if hr, _, _ := pSHCreateStreamOnFileEx.Call(uintptr(unsafe.Pointer(u16(path))), 0x1000|0x1, 0x80, 1, 0, uintptr(unsafe.Pointer(&stream))); hr != 0 || stream == 0 {
		done(hresultErr("fichier "+path, hr))
		return
	}
	cb := combridge.New[hCaptured](&comCallback{func(hr, _ uintptr) uintptr {
		comRelease(stream) // ferme le fichier
		if hr != 0 {
			done(hresultErr("capture", hr))
		} else {
			done(nil)
		}
		return 0
	}})
	w.keep(cb)
	if hr := comCall(w.core, 30, 0 /* PNG */, stream, cb.Ref()); hr != 0 { // CapturePreview
		comRelease(stream)
		done(hresultErr("capture", hr))
	}
}

// Ferme la vue et rend sa mémoire. Jamais depuis un rappel de WebView2 : passer par ui.post.
func (w *WebView) close() {
	if w.closed && w.controller == 0 {
		return
	}
	hadEnv := w.env != 0
	w.closed = true
	if w.suspendCb != nil {
		w.suspendCb.Close()
		w.suspendCb = nil
	}
	if w.core3 != 0 {
		comRelease(w.core3)
		w.core3 = 0
	}
	if w.core != 0 {
		comRelease(w.core)
		w.core = 0
	}
	if w.controller != 0 {
		comCall(w.controller, 24) // Close : arrête la page
		comRelease(w.controller)
		w.controller = 0
	}
	for _, h := range w.handlers {
		h.Close()
	}
	w.handlers = nil
	if hadEnv {
		w.dropEnv()
	}
}

func (w *WebView) dropEnv() {
	if w.env != 0 {
		w.env = 0
		releaseEnv()
	}
}
