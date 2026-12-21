//go:build windows

package main

// Fenêtres de l'appli (principale et confirmation) : sans cadre, fond acrylique de Windows 11 derrière une
// page transparente, coins arrondis, ombre. Même rendu que « frame: false, backgroundMaterial: 'acrylic' ».

import (
	"unsafe"
)

const (
	dwmaUseImmersiveDarkMode = 20
	dwmaCornerPreference     = 33
	dwmaSystemBackdropType   = 38
	dwmsbtTransientWindow    = 3 // acrylique
	smCxSizeFrame            = 32
	smCxPaddedBorder         = 92
	sizeMinimized            = 1
	sizeMaximized            = 2
	sizeRestored             = 0
	resizeBorderDip          = 6
)

type appWindow struct {
	hwnd       uintptr
	view       *WebView
	kind       string
	minW, minH int32 // en DIP (0 : pas redimensionnable)
	maximized  bool
	minimized  bool
	shown      bool
	onClose    func()           // croix, Alt+F4
	onDestroy  func()           // fenêtre détruite
	onMaxState func(bool)       // agrandie / restaurée
	onLoaded   func()           // première page prête
	onMessage  func(msg string) // message du pont
}

type windowSpec struct {
	kind       string
	title      string
	x, y, w, h int32 // pixels réels
	minW, minH int32 // DIP
	topmost    bool
	toolWindow bool // pas de bouton dans la barre des tâches
	resizable  bool
	url        string
}

func dwmSetInt(hwnd uintptr, attr uint32, value int32) {
	pDwmSetWindowAttribute.Call(hwnd, uintptr(attr), uintptr(unsafe.Pointer(&value)), 4)
}

func newAppWindow(spec windowSpec, opts webOptions) *appWindow {
	win := &appWindow{kind: spec.kind, minW: spec.minW, minH: spec.minH}
	ui.registerClass("PrismeWindow", 0x0008 /* CS_DBLCLKS */, true)
	style := uint32(WS_POPUP | WS_CAPTION | WS_SYSMENU | WS_MINIMIZEBOX | WS_CLIPCHILDREN)
	if spec.resizable {
		style |= WS_THICKFRAME | WS_MAXIMIZEBOX
	}
	ex := uint32(WS_EX_APPWINDOW)
	if spec.toolWindow {
		ex = WS_EX_TOOLWINDOW
	}
	if spec.topmost {
		ex |= WS_EX_TOPMOST
	}
	win.hwnd = ui.createWindow("PrismeWindow", ex, style, spec.title, spec.x, spec.y, spec.w, spec.h, 0, win.proc)
	if win.hwnd == 0 {
		return nil
	}
	dwmSetInt(win.hwnd, dwmaUseImmersiveDarkMode, 1)
	dwmSetInt(win.hwnd, dwmaCornerPreference, 2)
	dwmSetInt(win.hwnd, dwmaSystemBackdropType, dwmsbtTransientWindow)
	margins := [4]int32{-1, -1, -1, -1}
	pDwmExtendFrameIntoClientArea.Call(win.hwnd, uintptr(unsafe.Pointer(&margins)))
	// Recalcule le cadre maintenant que WM_NCCALCSIZE l'enlève.
	setWindowPos(win.hwnd, 0, 0, 0, 0, 0, SWP_NOMOVE|SWP_NOSIZE|SWP_NOZORDER|SWP_NOACTIVATE|SWP_FRAMECHANGED)

	userLoaded := opts.onLoaded
	loadedOnce := false
	opts.onLoaded = func() {
		if !loadedOnce {
			loadedOnce = true
			if win.onLoaded != nil {
				win.onLoaded()
			}
		}
		if userLoaded != nil {
			userLoaded()
		}
	}
	userMsg := opts.onMessage
	opts.onMessage = func(msg string) {
		if win.handleWindowMessage(msg) {
			return
		}
		if userMsg != nil {
			userMsg(msg)
		}
	}
	win.view = newWebView(win.hwnd, opts)
	return win
}

func (win *appWindow) alive() bool { return win != nil && win.hwnd != 0 }

func (win *appWindow) scale() float64 { return float64(dpiForWindow(win.hwnd)) / 96 }

func (win *appWindow) proc(hwnd uintptr, msg uint32, wp, lp uintptr) (uintptr, bool) {
	switch msg {
	case WM_NCCALCSIZE:
		if wp == 0 {
			return 0, false
		}
		if isZoomed(hwnd) {
			// Agrandie, Windows déborde du cadre : on le retire pour coller pile à l'écran.
			params := (*NCCALCSIZE_PARAMS)(unsafe.Pointer(lp))
			dpi := uintptr(dpiForWindow(hwnd))
			fx, _, _ := pGetSystemMetricsForDpi.Call(smCxSizeFrame, dpi)
			pad, _, _ := pGetSystemMetricsForDpi.Call(smCxPaddedBorder, dpi)
			b := int32(fx + pad)
			params.Rgrc[0].Left += b
			params.Rgrc[0].Top += b
			params.Rgrc[0].Right -= b
			params.Rgrc[0].Bottom -= b
		}
		return 0, true
	case WM_NCHITTEST:
		// La page couvre toute la fenêtre : ce message n'arrive ici que pour une zone « drag » de la page.
		x, y := loword(lp), hiword(lp)
		r := getWindowRect(hwnd)
		if win.minW > 0 && !isZoomed(hwnd) {
			b := int32(float64(resizeBorderDip) * win.scale())
			left, right := x < r.Left+b, x >= r.Right-b
			top, bottom := y < r.Top+b, y >= r.Bottom-b
			switch {
			case top && left:
				return HTTOPLEFT, true
			case top && right:
				return HTTOPRIGHT, true
			case bottom && left:
				return HTBOTTOMLEFT, true
			case bottom && right:
				return HTBOTTOMRIGHT, true
			case left:
				return HTLEFT, true
			case right:
				return HTRIGHT, true
			case top:
				return HTTOP, true
			case bottom:
				return HTBOTTOM, true
			}
		}
		return HTCAPTION, true
	case WM_NCACTIVATE:
		// Sans cadre visible : rien à redessiner (évite un liseré clignotant).
		return 1, true
	case WM_ERASEBKGND:
		return 1, true
	case WM_GETMINMAXINFO:
		if win.minW > 0 {
			mmi := (*MINMAXINFO)(unsafe.Pointer(lp))
			s := float64(dpiForWindow(hwnd)) / 96
			mmi.MinTrackSize.X = int32(float64(win.minW) * s)
			mmi.MinTrackSize.Y = int32(float64(win.minH) * s)
		}
		return 0, true
	case WM_SIZE:
		state := wp
		if win.view != nil {
			win.view.resize()
		}
		wasMin := win.minimized
		win.minimized = state == sizeMinimized
		if win.view != nil && wasMin != win.minimized {
			win.view.setVisible(!win.minimized)
			if !win.minimized && win.onMaxState != nil {
				win.onMaxState(win.maximized) // réveil : la page relit l'état
			}
		}
		if state != sizeMinimized {
			max := state == sizeMaximized
			if max != win.maximized {
				win.maximized = max
				if win.onMaxState != nil {
					win.onMaxState(max)
				}
			}
		}
		return 0, true
	case WM_MOVE, WM_WINDOWPOSCHANGED:
		if win.view != nil {
			win.view.notifyMoved()
		}
		return 0, false
	case WM_DPICHANGED:
		r := (*RECT)(unsafe.Pointer(lp))
		setWindowPos(hwnd, 0, r.Left, r.Top, r.W(), r.H(), SWP_NOZORDER|SWP_NOACTIVATE)
		return 0, true
	case WM_ACTIVATE:
		if loword(wp) != 0 && win.view != nil {
			win.view.focus()
		}
		return 0, false
	case WM_CLOSE:
		if win.onClose != nil {
			win.onClose()
		} else {
			win.destroy()
		}
		return 0, true
	case WM_DESTROY:
		if win.view != nil {
			win.view.close()
			win.view = nil
		}
		win.hwnd = 0
		if win.onDestroy != nil {
			win.onDestroy()
		}
		return 0, false
	}
	return 0, false
}

// Messages réservés du pont : déplacer, agrandir, réduire (repli si WebView2 ne gère pas les zones « drag »).
func (win *appWindow) handleWindowMessage(msg string) bool {
	if len(msg) < 4 || msg[:4] != `{"w"` {
		return false
	}
	var m struct {
		W    string `json:"w"`
		Edge string `json:"edge"`
	}
	if jsonUnmarshal(msg, &m) != nil {
		return true
	}
	hwnd := win.hwnd
	if hwnd == 0 {
		return true
	}
	switch m.W {
	case "drag":
		pReleaseCapture.Call()
		pPostMessageW.Call(hwnd, WM_NCLBUTTONDOWN, HTCAPTION, 0)
	case "resize":
		codes := map[string]uintptr{"l": HTLEFT, "r": HTRIGHT, "t": HTTOP, "b": HTBOTTOM, "tl": HTTOPLEFT, "tr": HTTOPRIGHT, "bl": HTBOTTOMLEFT, "br": HTBOTTOMRIGHT}
		if code, ok := codes[m.Edge]; ok && win.minW > 0 && !isZoomed(hwnd) {
			pReleaseCapture.Call()
			pPostMessageW.Call(hwnd, WM_NCLBUTTONDOWN, code, 0)
		}
	case "toggleMax":
		win.toggleMaximize()
	}
	return true
}

func (win *appWindow) show(activate bool) {
	if !win.alive() {
		return
	}
	cmd := uintptr(SW_SHOWNOACTIVATE)
	if activate {
		cmd = SW_SHOW
	}
	if isIconic(win.hwnd) {
		cmd = SW_RESTORE
	}
	pShowWindow.Call(win.hwnd, cmd)
	win.shown = true
	if activate {
		pSetForegroundWindow.Call(win.hwnd)
		if win.view != nil {
			win.view.focus()
		}
	}
}

func (win *appWindow) showMaximized() {
	if win.alive() {
		pShowWindow.Call(win.hwnd, SW_SHOWMAXIMIZED)
		win.shown = true
		pSetForegroundWindow.Call(win.hwnd)
	}
}

func (win *appWindow) minimize() {
	if win.alive() {
		pShowWindow.Call(win.hwnd, SW_MINIMIZE)
	}
}

func (win *appWindow) toggleMaximize() {
	if !win.alive() || win.minW == 0 {
		return
	}
	if isZoomed(win.hwnd) {
		pShowWindow.Call(win.hwnd, SW_RESTORE)
	} else {
		pShowWindow.Call(win.hwnd, SW_SHOWMAXIMIZED)
	}
}

func (win *appWindow) visible() bool {
	return win.alive() && isWindowVisible(win.hwnd) && !isIconic(win.hwnd)
}

func (win *appWindow) destroy() {
	if win.alive() {
		pDestroyWindow.Call(win.hwnd)
	}
}

// Place normale de la fenêtre (même agrandie), en pixels réels.
func (win *appWindow) normalBounds() RECT {
	var wp struct {
		Length  uint32
		Flags   uint32
		ShowCmd uint32
		MinPos  POINT
		MaxPos  POINT
		Normal  RECT
		Device  RECT
	}
	wp.Length = uint32(unsafe.Sizeof(wp))
	pGetWindowPlacement.Call(win.hwnd, uintptr(unsafe.Pointer(&wp)))
	return wp.Normal
}

func (win *appWindow) post(text string) {
	if win.alive() && win.view != nil {
		win.view.post(text)
	}
}

// ---------- placement ----------

func primaryWorkArea() (RECT, float64) {
	hmon, _, _ := pMonitorFromPoint.Call(0, 1 /* MONITOR_DEFAULTTOPRIMARY */)
	mi := monitorInfoFor(hmon)
	return mi.Work, monitorScale(hmon)
}

func monitorScale(hmon uintptr) float64 {
	var dx, dy uint32
	if r, _, _ := pGetDpiForMonitor.Call(hmon, 0, uintptr(unsafe.Pointer(&dx)), uintptr(unsafe.Pointer(&dy))); r != 0 || dx == 0 {
		return 1
	}
	return float64(dx) / 96
}

// Centre une fenêtre de w×h DIP dans une zone de travail (pixels réels).
func centeredIn(work RECT, scale float64, wDip, hDip int32) (x, y, w, h int32) {
	w = int32(float64(wDip) * scale)
	h = int32(float64(hDip) * scale)
	if w > work.W() {
		w = work.W()
	}
	if h > work.H() {
		h = work.H()
	}
	x = work.Left + (work.W()-w)/2
	y = work.Top + (work.H()-h)/2
	return
}
