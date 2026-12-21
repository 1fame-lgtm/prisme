//go:build windows

package main

// Viseur et HUD posés sur le jeu, sans navigateur : fenêtres « layered » transparentes aux clics, toujours
// au-dessus, qui ne prennent jamais le focus. Le dessin reprend widgets.css, widgets.js et crosshair.js
// (mêmes tailles, mêmes couleurs) ; seule la page HUD de l'appli garde l'aperçu HTML.

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	stddraw "image/draw"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"strings"
	"sync"
	"time"
	"unsafe"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/vector"
	_ "golang.org/x/image/webp"
	"golang.org/x/sys/windows"
)

const hudMarginDip = 24

var hudKinds = []string{"perf", "music", "keys"}

// ---------- écrans ----------

type screenInfo struct {
	hmon    uintptr
	bounds  RECT
	work    RECT
	scale   float64
	gdi     string
	primary bool
}

type monitorInfoEx struct {
	Size    uint32
	Monitor RECT
	Work    RECT
	Flags   uint32
	Device  [32]uint16
}

var (
	screensMu    sync.Mutex
	screensAcc   []screenInfo
	screensCache []screenInfo
	screensAt    time.Time
	screensCb    = windows.NewCallback(func(hmon, hdc, rect, data uintptr) uintptr {
		mi := monitorInfoEx{Size: uint32(unsafe.Sizeof(monitorInfoEx{}))}
		if r, _, _ := pGetMonitorInfoW.Call(hmon, uintptr(unsafe.Pointer(&mi))); r != 0 {
			screensAcc = append(screensAcc, screenInfo{hmon: hmon, bounds: mi.Monitor, work: mi.Work, scale: monitorScale(hmon),
				gdi: windows.UTF16ToString(mi.Device[:]), primary: mi.Flags&1 != 0})
		}
		return 1
	})
)

// Écrans branchés (gardés une seconde : le HUD musique se redessine souvent).
func listScreens() []screenInfo {
	screensMu.Lock()
	defer screensMu.Unlock()
	if screensCache != nil && time.Since(screensAt) < time.Second {
		return screensCache
	}
	screensAcc = nil
	pEnumDisplayMonitors.Call(0, 0, screensCb, 0)
	screensCache, screensAt = screensAcc, time.Now()
	screensAcc = nil
	return screensCache
}

// Après un changement d'écran (résolution, branchement, échelle).
func invalidateScreens() {
	screensMu.Lock()
	screensCache = nil
	screensMu.Unlock()
}

// Écran par nom GDI (\\.\DISPLAY1) ; sinon l'écran principal.
func screenFor(gdi string) screenInfo {
	list := listScreens()
	for _, s := range list {
		if gdi != "" && strings.EqualFold(s.gdi, gdi) {
			return s
		}
	}
	for _, s := range list {
		if s.primary {
			return s
		}
	}
	if len(list) > 0 {
		return list[0]
	}
	return screenInfo{bounds: RECT{0, 0, 1920, 1080}, work: RECT{0, 0, 1920, 1040}, scale: 1}
}

func screenAt(x, y int32) screenInfo {
	hmon, _, _ := pMonitorFromPoint.Call(uintptr(uint32(x))|uintptr(uint32(y))<<32, MONITOR_DEFAULTTONEAREST)
	for _, s := range listScreens() {
		if s.hmon == hmon {
			return s
		}
	}
	return screenFor("")
}

// ---------- surface (image 32 bits posée par UpdateLayeredWindow) ----------

type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
	colors        [4]byte
}

type layeredSurface struct {
	dc, bmp, old uintptr
	bits         unsafe.Pointer
	w, h         int
}

func (s *layeredSurface) ensure(w, h int) bool {
	if s.dc != 0 && s.w == w && s.h == h {
		return true
	}
	s.free()
	screen, _, _ := pGetDC.Call(0)
	s.dc, _, _ = pCreateCompatibleDC.Call(screen)
	pReleaseDC.Call(0, screen)
	if s.dc == 0 {
		return false
	}
	bi := bitmapInfoHeader{Size: 40, Width: int32(w), Height: -int32(h), Planes: 1, BitCount: 32}
	s.bmp, _, _ = pCreateDIBSection.Call(s.dc, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&s.bits)), 0, 0)
	if s.bmp == 0 || s.bits == nil {
		s.free()
		return false
	}
	s.old, _, _ = pSelectObject.Call(s.dc, s.bmp)
	s.w, s.h = w, h
	return true
}

func (s *layeredSurface) free() {
	if s.dc != 0 && s.old != 0 {
		pSelectObject.Call(s.dc, s.old)
	}
	if s.bmp != 0 {
		pDeleteObject.Call(s.bmp)
	}
	if s.dc != 0 {
		pDeleteDC.Call(s.dc)
	}
	*s = layeredSurface{}
}

// Copie l'image (RGBA prémultiplié) en BGRA et la pose à (x, y) ; la fenêtre prend sa taille.
func (s *layeredSurface) present(hwnd uintptr, img *image.RGBA, x, y int32) bool {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	if w <= 0 || h <= 0 || !s.ensure(w, h) {
		return false
	}
	dst := unsafe.Slice((*byte)(s.bits), w*h*4)
	src := img.Pix
	for row := 0; row < h; row++ {
		so, do := row*img.Stride, row*w*4
		for i := 0; i < w*4; i += 4 {
			dst[do+i], dst[do+i+1], dst[do+i+2], dst[do+i+3] = src[so+i+2], src[so+i+1], src[so+i], src[so+i+3]
		}
	}
	pos := POINT{x, y}
	size := [2]int32{int32(w), int32(h)}
	zero := POINT{}
	blend := uint32(255<<16 | 1<<24) // AC_SRC_OVER, opacité 255, AC_SRC_ALPHA
	r, _, _ := pUpdateLayeredWindow.Call(hwnd, 0, uintptr(unsafe.Pointer(&pos)), uintptr(unsafe.Pointer(&size)), s.dc,
		uintptr(unsafe.Pointer(&zero)), 0, uintptr(unsafe.Pointer(&blend)), 2 /* ULW_ALPHA */)
	return r != 0
}

// ---------- fenêtre ----------

const (
	wmMouseActivate = 0x0021
	maNoActivate    = 3
	idcSizeAll      = 32646
	idcSizeNWSE     = 32642
)

type overlayWin struct {
	kind      string
	hwnd      uintptr
	surface   layeredSurface
	painter   *painter
	x, y      int32
	w, h      int32
	clickable bool
	shown     bool
	handle    image.Rectangle // poignée de taille, coordonnées de la fenêtre
	frameKey  string
	frame     *image.RGBA
	canvas    *image.RGBA
	drag      struct {
		mode           int // 0 : rien, 1 : déplacer, 2 : taille
		cursor, origin POINT
		scale0         float64
	}
	mgr *OverlayManager
}

func (m *OverlayManager) newWin(kind string) *overlayWin {
	o := &overlayWin{kind: kind, mgr: m}
	ui.registerClass("PrismeOverlay", 0, false)
	ex := uint32(WS_EX_LAYERED | WS_EX_TOPMOST | WS_EX_TOOLWINDOW | WS_EX_NOACTIVATE | WS_EX_TRANSPARENT)
	o.hwnd = ui.createWindow("PrismeOverlay", ex, WS_POPUP, "Prisme "+kind, 0, 0, 1, 1, 0, o.proc)
	if o.hwnd == 0 {
		logError("fenêtre %s impossible à créer", kind)
		return nil
	}
	return o
}

func (o *overlayWin) setClickable(on bool) {
	if o.clickable == on || o.hwnd == 0 {
		return
	}
	o.clickable = on
	ex := getWindowLong(o.hwnd, GWL_EXSTYLE)
	if on {
		ex &^= WS_EX_TRANSPARENT
	} else {
		ex |= WS_EX_TRANSPARENT
	}
	setWindowLong(o.hwnd, GWL_EXSTYLE, ex)
	setWindowPos(o.hwnd, 0, 0, 0, 0, 0, SWP_NOMOVE|SWP_NOSIZE|SWP_NOZORDER|SWP_NOACTIVATE|SWP_FRAMECHANGED)
}

func (o *overlayWin) present(img *image.RGBA, x, y int32) {
	if o.hwnd == 0 || !o.surface.present(o.hwnd, img, x, y) {
		return
	}
	o.x, o.y, o.w, o.h = x, y, int32(img.Rect.Dx()), int32(img.Rect.Dy())
	if !o.shown {
		o.shown = true
		// Jamais de vol du focus : le jeu reste devant.
		setWindowPos(o.hwnd, HWND_TOPMOST, 0, 0, 0, 0, SWP_NOMOVE|SWP_NOSIZE|SWP_NOACTIVATE|SWP_SHOWWINDOW)
	}
}

func (o *overlayWin) destroy() {
	if o.hwnd != 0 {
		h := o.hwnd
		o.hwnd = 0
		pDestroyWindow.Call(h)
	}
	o.surface.free()
}

func (o *overlayWin) cursorInHandle() bool {
	var p POINT
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	return image.Pt(int(p.X-o.x), int(p.Y-o.y)).In(o.handle)
}

func (o *overlayWin) proc(hwnd uintptr, msg uint32, wp, lp uintptr) (uintptr, bool) {
	switch msg {
	case wmMouseActivate:
		return maNoActivate, true
	case WM_NCHITTEST:
		if !o.clickable {
			return HTTRANSPARENT, true
		}
		return HTCLIENT, true
	case WM_SETCURSOR:
		if o.clickable {
			id := uintptr(idcSizeAll)
			if o.cursorInHandle() {
				id = idcSizeNWSE
			}
			c, _, _ := pLoadCursorW.Call(0, id)
			pSetCursor.Call(c)
			return 1, true
		}
	case WM_LBUTTONDOWN:
		if !o.clickable {
			return 0, true
		}
		var p POINT
		pGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
		o.drag.cursor, o.drag.origin = p, POINT{o.x, o.y}
		o.drag.scale0 = o.mgr.hudScale(o.kind)
		o.drag.mode = 1
		if image.Pt(int(loword(lp)), int(hiword(lp))).In(o.handle) {
			o.drag.mode = 2
		}
		pSetCapture.Call(hwnd)
		return 0, true
	case WM_MOUSEMOVE:
		if o.drag.mode == 0 {
			return 0, true
		}
		var p POINT
		pGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
		dx, dy := p.X-o.drag.cursor.X, p.Y-o.drag.cursor.Y
		if o.drag.mode == 1 {
			o.x, o.y = o.drag.origin.X+dx, o.drag.origin.Y+dy
			setWindowPos(hwnd, 0, o.x, o.y, 0, 0, SWP_NOSIZE|SWP_NOZORDER|SWP_NOACTIVATE)
		} else if o.w > 0 {
			// Glisser vers la droite agrandit (même règle que la poignée de la page).
			o.mgr.scaleFromDrag(o.kind, o.drag.scale0+float64(dx)*o.drag.scale0/float64(o.w))
		}
		return 0, true
	case WM_LBUTTONUP:
		if o.drag.mode != 0 {
			mode := o.drag.mode
			o.drag.mode = 0
			pReleaseCapture.Call()
			if mode == 1 {
				o.mgr.movedByUser(o)
			}
		}
		return 0, true
	case WM_CAPTURECHANGED:
		if o.drag.mode == 1 {
			o.drag.mode = 0
			o.mgr.movedByUser(o)
		}
		o.drag.mode = 0
	case WM_DESTROY:
		o.surface.free()
	}
	return 0, false
}

// ---------- couleurs d'accent (theme-colors.js) ----------

var themeAccents = map[string][2]string{
	"liquide": {"#7cc4ff", "#c59bff"}, "verre": {"#8ea8ff", "#b59cff"}, "aurore": {"#a08cff", "#5fd6d0"},
	"ocean": {"#4fc3f7", "#5b8cff"}, "braise": {"#ff8a5c", "#ff5f8f"}, "graphite": {"#c9cfdb", "#8e97a8"},
	"soie": {"#e7a6ff", "#ff9ec7"}, "eclipse": {"#ffb547", "#ff7a45"}, "nebuleuse": {"#b48cff", "#5fb4ff"},
	"lagune": {"#3ee6c4", "#3fa9ff"}, "onyx": {"#a5b0ff", "#e2e6f0"}, "brume": {"#a6c8ff", "#c3b4ff"},
	"hiver": {"#9fe3ff", "#7cffc8"}, "halloween": {"#ff9a3c", "#b56bff"}, "image": {"#8ea8ff", "#b59cff"},
}

var gradientColors = map[string][2]string{
	"bonbon": {"#ff7ad9", "#8b7bff"}, "couchant": {"#ffa36c", "#ff5e7e"}, "lagon": {"#3fd0ff", "#4a7dff"},
	"aurore": {"#7cffcb", "#7b8cff"}, "neon": {"#2affb0", "#25d9ff"}, "braise": {"#ff6a3d", "#ffd24a"}, "givre": {"#e8f1ff", "#9fc4ff"},
}

func mixHex(a, b string, t float64) string {
	ca, cb := parseHex(a), parseHex(b)
	var out [3]uint8
	for i := range out {
		out[i] = uint8(math.Round(float64(ca[i]) + (float64(cb[i])-float64(ca[i]))*t))
	}
	return fmt.Sprintf("#%02x%02x%02x", out[0], out[1], out[2])
}

func accentPair(theme map[string]any) (string, string) {
	accent, _ := theme["accent"].(string)
	id, _ := theme["id"].(string)
	if accent == "" || accent == "auto" {
		if p, ok := themeAccents[id]; ok {
			return p[0], p[1]
		}
		return themeAccents["verre"][0], themeAccents["verre"][1]
	}
	if strings.HasPrefix(accent, "grad:") {
		if p, ok := gradientColors[accent[5:]]; ok {
			return p[0], p[1]
		}
		return themeAccents["verre"][0], themeAccents["verre"][1]
	}
	return accent, mixHex(accent, "#ffffff", 0.28)
}

func withAlpha(c color.NRGBA, a float64) color.NRGBA {
	c.A = uint8(math.Round(clamp01(a) * 255))
	return c
}

// color-mix(in srgb, a p, b) avec transparence (mélange prémultiplié, comme le navigateur).
func colorMix(a color.NRGBA, p float64, b color.NRGBA) color.NRGBA {
	aa, ba := float64(a.A)/255*p, float64(b.A)/255*(1-p)
	alpha := aa + ba
	if alpha <= 0 {
		return color.NRGBA{}
	}
	ch := func(x, y uint8) uint8 { return uint8(math.Round((float64(x)*aa + float64(y)*ba) / alpha)) }
	return color.NRGBA{ch(a.R, b.R), ch(a.G, b.G), ch(a.B, b.B), uint8(math.Round(alpha * 255))}
}

// ---------- lecture des réglages (cartes JSON) ----------

func mNum(m map[string]any, k string, def float64) float64 {
	if v, ok := m[k].(float64); ok {
		return v
	}
	return def
}
func mStr(m map[string]any, k string) string { v, _ := m[k].(string); return v }
func mBool(m map[string]any, k string) bool  { v, _ := m[k].(bool); return v }
func mMap(m map[string]any, k string) map[string]any {
	if v, ok := m[k].(map[string]any); ok {
		return v
	}
	return map[string]any{}
}
func mStrings(m map[string]any, k string) []string {
	list, _ := m[k].([]any)
	out := make([]string, 0, len(list))
	for _, v := range list {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// ---------- gestionnaire ----------

type overlayConf struct {
	Theme     map[string]any
	Crosshair map[string]any
	Hud       map[string]any
	Wanted    map[string]bool
}

type OverlayManager struct {
	wins     map[string]*overlayWin
	conf     overlayConf
	editing  bool
	stats    *Stats
	media    *mediaCurrent
	coverSrc string
	cover    image.Image
	scaled   *image.RGBA // pochette à la bonne taille
	input    inputState

	musicTimer uintptr
	lyricIndex int
	lyricAt    time.Time
	musicKey   string

	gdiFor       func(monitor any) string // id d'écran des réglages -> nom GDI ("" : principal)
	monitorIDFor func(gdi string) any
	onMoved      func(kind string, x, y float64, monitor any)
	onScale      func(kind string, scale float64)
}

func newOverlayManager() *OverlayManager {
	return &OverlayManager{wins: map[string]*overlayWin{}, lyricIndex: -2}
}

func (m *OverlayManager) visibleCount() int {
	n := 0
	for _, o := range m.wins {
		if o.shown {
			n++
		}
	}
	return n
}

// Crée, met à jour ou ferme chaque fenêtre selon les réglages.
func (m *OverlayManager) sync(conf overlayConf) {
	m.conf = conf
	m.musicKey = ""
	for _, kind := range append([]string{"crosshair"}, hudKinds...) {
		o := m.wins[kind]
		if !conf.Wanted[kind] {
			if o != nil {
				o.destroy()
				delete(m.wins, kind)
			}
			continue
		}
		if o == nil {
			if o = m.newWin(kind); o == nil {
				continue
			}
			m.wins[kind] = o
		}
		if kind != "crosshair" {
			o.setClickable(m.editing)
		}
		m.render(kind)
	}
	m.updateMusicTimer()
}

func (m *OverlayManager) closeAll() {
	for kind, o := range m.wins {
		o.destroy()
		delete(m.wins, kind)
	}
	ui.cancel(m.musicTimer)
	m.musicTimer = 0
}

func (m *OverlayManager) setEditing(on bool) {
	m.editing = on
	m.musicKey = ""
	for _, kind := range hudKinds {
		if o := m.wins[kind]; o != nil {
			o.setClickable(on)
			m.render(kind)
		}
	}
}

func (m *OverlayManager) reassertTopmost() {
	for _, o := range m.wins {
		if o.shown && o.hwnd != 0 {
			setWindowPos(o.hwnd, HWND_TOPMOST, 0, 0, 0, 0, SWP_NOMOVE|SWP_NOSIZE|SWP_NOACTIVATE)
		}
	}
}

func (m *OverlayManager) setStats(s *Stats) {
	m.stats = s
	if m.wins["perf"] != nil {
		m.render("perf")
	}
}

func (m *OverlayManager) setInput(st inputState) {
	m.input = st
	if m.wins["keys"] != nil {
		m.render("keys")
	}
}

// Nouveau morceau ou nouvel état : la pochette n'est décodée qu'à son changement.
func (m *OverlayManager) setMedia(cur mediaCurrent) {
	m.media = &cur
	if cur.Cover != nil && *cur.Cover != m.coverSrc {
		m.coverSrc = *cur.Cover
		m.cover, m.scaled = decodeDataURL(m.coverSrc), nil
	} else if cur.Cover == nil && cur.Track == nil {
		m.coverSrc, m.cover, m.scaled = "", nil, nil
	}
	if m.wins["music"] != nil {
		m.musicKey = ""
		m.render("music")
	}
	m.updateMusicTimer()
}

func decodeDataURL(s string) image.Image {
	i := strings.Index(s, ";base64,")
	if i < 0 {
		return nil
	}
	raw, err := base64.StdEncoding.DecodeString(s[i+8:])
	if err != nil {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	return img
}

func (m *OverlayManager) hudCfg(kind string) map[string]any { return mMap(m.conf.Hud, kind) }

func (m *OverlayManager) hudScale(kind string) float64 { return mNum(m.hudCfg(kind), "scale", 1) }

func (m *OverlayManager) scaleFromDrag(kind string, s float64) {
	s = math.Round(math.Min(2.5, math.Max(0.5, s))*100) / 100
	if s == m.hudScale(kind) || m.onScale == nil {
		return
	}
	m.onScale(kind, s)
}

func (m *OverlayManager) movedByUser(o *overlayWin) {
	if m.onMoved == nil || o.kind == "crosshair" {
		return
	}
	sc := screenAt(o.x+o.w/2, o.y+o.h/2)
	var id any
	if m.monitorIDFor != nil {
		id = m.monitorIDFor(sc.gdi)
	}
	m.onMoved(o.kind, float64(o.x)/sc.scale, float64(o.y)/sc.scale, id)
}

func (m *OverlayManager) screenOf(monitor any) screenInfo {
	gdi := ""
	if m.gdiFor != nil {
		gdi = m.gdiFor(monitor)
	}
	return screenFor(gdi)
}

func (m *OverlayManager) render(kind string) {
	o := m.wins[kind]
	if o == nil || o.hwnd == 0 {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			logError("dessin %s : %v\n%s", kind, r, stackTrace())
		}
	}()
	if kind == "crosshair" {
		c := crosshairFrom(m.conf.Crosshair)
		sc := m.screenOf(m.conf.Crosshair["monitor"])
		img := renderCrosshair(c)
		size := int32(img.Rect.Dx())
		cx := sc.bounds.Left + sc.bounds.W()/2 + int32(math.Round(c.OffsetX))
		cy := sc.bounds.Top + sc.bounds.H()/2 + int32(math.Round(c.OffsetY))
		o.present(img, cx-size/2, cy-size/2)
		return
	}
	cfg := m.hudCfg(kind)
	sc := m.screenOf(cfg["monitor"])
	hp := m.hudPainterFor(o, cfg, sc.scale)
	var img *image.RGBA
	switch kind {
	case "perf":
		img = hp.perf(cfg, m.stats)
	case "music":
		img = hp.music(cfg, m)
	default:
		img = hp.keys(cfg, m.input)
	}
	if img == nil { // musique : rien n'a bougé à l'écran
		return
	}
	o.handle = hp.handleRect
	var x, y int32
	if o.drag.mode == 1 { // en train d'être déplacé : on ne le ramène pas en arrière
		x, y = o.x, o.y
	} else {
		x, y = hudPosition(kind, cfg, sc, int32(img.Rect.Dx()), int32(img.Rect.Dy()))
	}
	o.present(img, x, y)
}

// Position enregistrée (DIP, comme avant) ou coin par défaut ; toujours dans l'écran.
func hudPosition(kind string, cfg map[string]any, sc screenInfo, w, h int32) (int32, int32) {
	margin := int32(math.Round(hudMarginDip * sc.scale))
	work, b := sc.work, sc.bounds
	var x, y int32
	xv, xok := cfg["x"].(float64)
	yv, yok := cfg["y"].(float64)
	if xok && yok {
		x, y = int32(math.Round(xv*sc.scale)), int32(math.Round(yv*sc.scale))
	} else {
		switch kind {
		case "perf":
			x, y = work.Left+margin, work.Top+margin
		case "music":
			x, y = work.Left+margin, work.Bottom-h-margin
		default:
			x, y = work.Right-w-margin, work.Bottom-h-margin
		}
	}
	x = max(b.Left, min(x, b.Right-w))
	y = max(b.Top, min(y, b.Bottom-h))
	return x, y
}

// ---------- musique : avance de la barre et des paroles ----------

func (m *OverlayManager) updateMusicTimer() {
	playing := m.wins["music"] != nil && m.media != nil && m.media.Track != nil && m.media.Track.Playing
	if playing && m.musicTimer == 0 {
		m.musicTimer = ui.every(50, func() { m.render("music") })
	} else if !playing && m.musicTimer != 0 {
		ui.cancel(m.musicTimer)
		m.musicTimer = 0
	}
}

func mediaPosition(t *mediaTrack) float64 {
	if t == nil {
		return 0
	}
	if t.Playing {
		return t.Position + float64(time.Now().UnixMilli()-t.At)/1000
	}
	return t.Position
}

func fmtTime(s float64) string {
	if math.IsNaN(s) || math.IsInf(s, 0) || s < 0 {
		return "0:00"
	}
	return fmt.Sprintf("%d:%02d", int(s/60), int(math.Mod(s, 60)))
}

// ---------- dessin des HUD ----------

type hudPainter struct {
	*painter
	u, pad     float64
	accent     color.NRGBA
	accent2    color.NRGBA
	accentText color.NRGBA
	opacity    float64
	editing    bool
	o          *overlayWin
	handleRect image.Rectangle
}

var white95 = rgba(255, 255, 255, 0.95)

func (m *OverlayManager) hudPainterFor(o *overlayWin, cfg map[string]any, dpi float64) *hudPainter {
	a1, a2 := accentPair(m.conf.Theme)
	accent := hexRGBA(a1, 1)
	return &hudPainter{
		u: dpi * mNum(cfg, "scale", 1), pad: 8 * dpi,
		accent: accent, accent2: hexRGBA(a2, 1), accentText: colorMix(accent, 0.7, rgba(255, 255, 255, 1)),
		opacity: mNum(cfg, "opacity", 0.86), editing: m.editing, o: o,
	}
}

// Prépare l'image d'un corps de w×h px CSS : ombre, verre, liseré (ou cadre de déplacement), poignée.
func (h *hudPainter) begin(w, ht float64) {
	W := int(math.Ceil(w*h.u + 2*h.pad))
	H := int(math.Ceil(ht*h.u + 2*h.pad))
	key := fmt.Sprint(W, H, h.u, h.opacity, h.editing, h.accent, h.accent2)
	if h.o.painter == nil {
		h.o.painter = &painter{rast: vector.NewRasterizer(W, H)}
	}
	h.painter = h.o.painter
	h.m = identity().translate(h.pad, h.pad).scale(h.u)
	if h.o.frameKey != key || h.o.frame == nil {
		h.img = image.NewRGBA(image.Rect(0, 0, W, H))
		h.drawFrame(w, ht)
		h.o.frame, h.o.frameKey = h.img, key
	}
	// Toile réutilisée (UpdateLayeredWindow copie l'image) : pas d'allocation à chaque image.
	if h.o.canvas == nil || h.o.canvas.Rect != h.o.frame.Rect {
		h.o.canvas = image.NewRGBA(h.o.frame.Rect)
	}
	h.img = h.o.canvas
	copy(h.img.Pix, h.o.frame.Pix)
	h.m = identity().translate(h.pad, h.pad).scale(h.u)
	h.handleRect = image.Rectangle{}
	if h.editing {
		h.handleRect = image.Rect(int(h.X(w-16)), int(h.Y(ht-16)), int(math.Ceil(h.X(w+6))), int(math.Ceil(h.Y(ht+6))))
	}
}

func (h *hudPainter) drawFrame(w, ht float64) {
	body := h.roundRectPoly(0, 0, w, ht, 14)
	if h.editing {
		h.softShadow([]poly{h.roundRectPoly(4, 4, w-8, ht-8, 10)}, 12*h.u, withAlpha(h.accent, 0.6), []poly{body})
		h.fill([]poly{h.roundRectPoly(-2, -2, w+4, ht+4, 16), hole(h.roundRectPoly(0, 0, w, ht, 14))}, withAlpha(h.accent, 0.8))
	} else {
		h.softShadow([]poly{h.roundRectPoly(10, 18, w-20, ht-20, 4)}, 12*h.u, rgba(0, 0, 0, 0.6), []poly{body})
	}
	h.fill([]poly{body}, rgba(14, 15, 22, h.opacity))
	h.fillSrc([]poly{body}, &vGradient{y0: h.Y(0), y1: h.Y(0.6 * ht), c0: rgba(255, 255, 255, 0.07), c1: rgba(255, 255, 255, 0)}, false)
	if !h.editing {
		h.fill([]poly{body, hole(h.roundRectPoly(1, 1, w-2, ht-2, 13))}, rgba(255, 255, 255, 0.07))
	} else {
		h.drawHandle(w, ht)
	}
}

// Poignée de taille (mode déplacement), en bas à droite, par-dessus tout.
func (h *hudPainter) drawHandle(w, ht float64) {
	cx, cy := w-5, ht-5
	h.fill([]poly{h.circlePoly(cx, cy, 11)}, h.accent)
	h.iconCSS("resize", cx-6.5, cy-6.5, 13, rgba(0x0b, 0x0b, 0x12, 1))
}

func (h *hudPainter) X(x float64) float64 { return h.pad + x*h.u }
func (h *hudPainter) Y(y float64) float64 { return h.pad + y*h.u }

func (h *hudPainter) style(size float64, weight int) textStyle {
	return textStyle{px: size * h.u, weight: weight}
}

func (h *hudPainter) textW(s string, size float64, weight int) float64 {
	return fonts.measure(s, h.style(size, weight)) / h.u
}

// Texte dans une ligne (px CSS) : x de référence, haut de ligne, hauteur ; align 0 gauche, 0,5 centre, 1 droite.
func (h *hudPainter) label(s string, x, top, lh, size float64, weight int, col color.NRGBA, align, maxW float64) {
	st := h.style(size, weight)
	if maxW > 0 {
		s = ellipsize(s, st, maxW*h.u)
	}
	w := fonts.measure(s, st)
	h.text(s, math.Round(h.X(x)-w*align), math.Round(baseline(h.Y(top), lh*h.u, st)), st, col)
}

func (h *hudPainter) iconCSS(name string, x, y, size float64, col color.NRGBA) {
	h.icon(name, h.X(x), h.Y(y), size*h.u, col)
}

func (h *hudPainter) rr(x, y, w, ht, r float64, col color.NRGBA) {
	if w <= 0 || ht <= 0 {
		return
	}
	h.fill([]poly{h.roundRectPoly(x, y, w, ht, r)}, col)
}

// Barre à dégradé d'accent (remplissage des jauges et de la progression).
func (h *hudPainter) gradientBar(x, y, w, ht, r float64) {
	if w <= 0 {
		return
	}
	h.fillSrc([]poly{h.roundRectPoly(x, y, w, ht, r)}, &hGradient{x0: h.X(x), x1: h.X(x + w), c0: h.accent, c1: h.accent2}, false)
}

// ---------- performance ----------

type hudMetric struct {
	key, label string
	pct        bool
}

var hudMetricList = []hudMetric{{"cpu", "CPU", true}, {"gpu", "GPU", true}, {"ram", "RAM", true}, {"ping", "Ping", false}, {"download", "Débit", false}}

func speedText(b *float64) string {
	if b == nil {
		return "—"
	}
	if *b >= 1048576 {
		return strings.Replace(fmt.Sprintf("%.1f Mo/s", *b/1048576), ".", ",", 1)
	}
	return fmt.Sprintf("%d Ko/s", int(math.Round(*b/1024)))
}

func metricValue(key string, s *Stats) (string, float64) {
	if s == nil {
		return "—", 0
	}
	switch key {
	case "cpu", "gpu":
		v := s.CPU
		if key == "gpu" {
			v = s.GPU
		}
		if v == nil {
			return "—", 0
		}
		return fmt.Sprintf("%d %%", int(math.Round(*v))), *v / 100
	case "ram":
		if s.RAMUsed == nil || s.RAMTotal <= 0 {
			return "—", 0
		}
		return strings.Replace(fmt.Sprintf("%.1f Go", *s.RAMUsed/(1<<30)), ".", ",", 1), *s.RAMUsed / s.RAMTotal
	case "ping":
		if s.Ping == nil {
			return "—", 0
		}
		return fmt.Sprintf("%d ms", int(math.Round(*s.Ping))), math.Min(1, *s.Ping/150)
	}
	return speedText(s.Download), 0
}

func (h *hudPainter) sparkline(x, y, w, ht float64, s *Stats) {
	if s == nil {
		return
	}
	series := []struct {
		v   []float64
		col color.NRGBA
	}{{s.History.CPU, h.accent}, {s.History.GPU, rgba(255, 255, 255, 0.55)}}
	for _, line := range series {
		if len(line.v) < 2 {
			continue
		}
		pts := make([]pt, len(line.v))
		for k, v := range line.v {
			pts[k] = pt{x + float64(k)/59*w, y + ht - math.Min(100, v)/100*(ht-3) - 1.5}
		}
		h.fill(h.strokeRound(pts, 1.6, false), line.col)
	}
}

func (h *hudPainter) perf(cfg map[string]any, s *Stats) *image.RGBA {
	metrics := mMap(cfg, "metrics")
	var shown []hudMetric
	for _, mt := range hudMetricList {
		if mBool(metrics, mt.key) {
			shown = append(shown, mt)
		}
	}
	graph := mBool(metrics, "graph")
	empty := len(shown) == 0 && !graph
	emptyText := "Choisis des mesures"
	if mStr(cfg, "layout") == "carte" {
		const cw = 210.0
		ht := 0.0
		for i, mt := range shown {
			if i > 0 {
				ht += 9
			}
			ht += 16.9
			if mt.pct {
				ht += 8
			}
		}
		if graph {
			if len(shown) > 0 {
				ht += 9
			}
			ht += 34
		}
		if empty {
			ht = 15.6 + 8
		}
		h.begin(cw+28, ht+24)
		y := 12.0
		for _, mt := range shown {
			text, ratio := metricValue(mt.key, s)
			h.iconCSS(mt.key, 14, y+(16.9-13)/2, 13, h.accentText)
			h.label(mt.label, 14+13+7, y+(16.9-15.6)/2, 15.6, 12, 400, rgba(255, 255, 255, 0.62), 0, 0)
			h.label(text, 14+cw, y, 16.9, 13, 600, white95, 1, 0)
			y += 16.9
			if mt.pct {
				y += 5
				h.rr(14, y, cw, 3, 3, rgba(255, 255, 255, 0.1))
				h.gradientBar(14, y, cw*math.Round(clamp01(ratio)*100)/100, 3, 3)
				y += 3
			}
			y += 9
		}
		if graph {
			h.sparkline(14, y, cw, 34, s)
		}
		if empty {
			h.label(emptyText, 16, 16, 15.6, 12, 400, rgba(255, 255, 255, 0.5), 0, 0)
		}
		return h.img
	}
	// ligne
	type cell struct {
		text string
		w    float64
	}
	cells := make([]cell, len(shown))
	contentW, contentH := 0.0, 13.0
	for i, mt := range shown {
		text, _ := metricValue(mt.key, s)
		cells[i] = cell{text, 13 + 6 + math.Max(38, h.textW(text, 13, 600))}
		contentW += cells[i].w
		contentH = math.Max(contentH, 16.9)
	}
	items := len(shown)
	if graph {
		contentW += 90
		contentH = math.Max(contentH, 22)
		items++
	}
	if items > 1 {
		contentW += 14 * float64(items-1)
	}
	if empty {
		contentW, contentH = h.textW(emptyText, 12, 400)+4, 15.6+8
	}
	h.begin(contentW+28, contentH+16)
	x := 14.0
	for i, mt := range shown {
		h.iconCSS(mt.key, x, 8+(contentH-13)/2, 13, h.accentText)
		h.label(cells[i].text, x+19, 8+(contentH-16.9)/2, 16.9, 13, 600, white95, 0, 0)
		x += cells[i].w + 14
	}
	if graph {
		h.sparkline(x, 8+(contentH-22)/2, 90, 22, s)
	}
	if empty {
		h.label(emptyText, 16, 12, 15.6, 12, 400, rgba(255, 255, 255, 0.5), 0, 0)
	}
	return h.img
}

// ---------- musique ----------

func (h *hudPainter) music(cfg map[string]any, m *OverlayManager) *image.RGBA {
	var t *mediaTrack
	var lyrics *lyricsState
	if m.media != nil {
		t, lyrics = m.media.Track, m.media.Lyrics
	}
	showLyrics := t != nil && mBool(cfg, "lyrics")
	const cw = 300.0
	ht := 46.0
	if t != nil {
		ht += 8 + 3 + 4 + 13.65
	}
	if showLyrics {
		ht += 8 + 42
	}

	// État visible (barre au pixel, temps, ligne de paroles, animation) : rien à redessiner s'il n'a pas bougé.
	pos := 0.0
	lineIdx := -2
	var lines []lrcLine
	if t != nil {
		pos = mediaPosition(t)
		if t.Duration > 0 {
			pos = math.Min(pos, t.Duration)
		}
		if showLyrics && lyrics != nil && len(lyrics.Lines) > 0 {
			lines = lyrics.Lines
			lineIdx = -1
			for lineIdx+1 < len(lines) && lines[lineIdx+1].T <= pos+0.15 {
				lineIdx++
			}
		}
	}
	if lineIdx != m.lyricIndex {
		m.lyricIndex = lineIdx
		if lineIdx >= -1 && lines != nil {
			m.lyricAt = time.Now()
		}
	}
	anim := 1.0
	if !m.lyricAt.IsZero() {
		anim = clamp01(float64(time.Since(m.lyricAt).Milliseconds()) / 280)
	}
	fill := 0.0
	if t != nil && t.Duration > 0 {
		fill = pos / t.Duration
	}
	key := fmt.Sprint(int(fill*cw*h.u), fmtTime(pos), lineIdx, math.Round(anim*8), h.u, h.editing, h.opacity, t != nil, showLyrics)
	if key == m.musicKey && h.o.shown && h.o.drag.mode == 0 {
		return nil
	}
	m.musicKey = key

	h.begin(cw+24, ht+24)
	// pochette
	h.rr(12, 12, 46, 46, 9, rgba(255, 255, 255, 0.08))
	if t != nil && m.cover != nil {
		h.drawCover(m, 12, 12, 46, 9)
	} else {
		h.iconCSS("music", 12+13, 12+13, 20, h.accentText)
	}
	title, artist := "Rien en lecture", "Lance un morceau"
	if t != nil {
		title, artist = t.Title, t.Artist
		if artist == "" {
			artist = t.Album
		}
	}
	textTop := 12 + (46-(16.9+15.6))/2
	h.label(title, 12+46+11, textTop, 16.9, 13, 600, white95, 0, cw-46-11)
	h.label(artist, 12+46+11, textTop+16.9, 15.6, 12, 400, rgba(255, 255, 255, 0.6), 0, cw-46-11)
	y := 12 + 46.0
	if t != nil {
		y += 8
		h.rr(12, y, cw, 3, 3, rgba(255, 255, 255, 0.12))
		if fill > 0 {
			h.fillSrc([]poly{rectPoly(12, y, cw*clamp01(fill), 3)}, &hGradient{x0: h.X(12), x1: h.X(12 + cw*clamp01(fill)), c0: h.accent, c1: h.accent2}, false)
		}
		y += 3 + 4
		grey := rgba(255, 255, 255, 0.45)
		h.label(fmtTime(pos), 12, y, 13.65, 10.5, 400, grey, 0, 0)
		h.label(fmtTime(t.Duration), 12+cw, y, 13.65, 10.5, 400, grey, 1, 0)
		y += 13.65
	}
	if showLyrics {
		y += 8 + 2
		var line, next string
		hasLines := lines != nil
		if hasLines {
			if lineIdx >= 0 {
				line = lines[lineIdx].Text
				if line == "" {
					line = "…"
				}
			}
			if lineIdx+1 < len(lines) {
				next = lines[lineIdx+1].Text
			}
		} else if lyrics != nil && lyrics.Loading {
			line = "Recherche des paroles…"
		} else {
			line = "Pas de paroles synchronisées"
		}
		nextTop := y + 2
		if line != "" {
			alpha := 1.0
			shift := 0.0
			if hasLines {
				e := 1 - math.Pow(1-anim, 2.4)
				alpha, shift = e, 4*(1-e)
			}
			h.label(line, 12, y+shift, 17.55, 13.5, 600, rgba(255, 255, 255, alpha), 0, cw)
			nextTop = y + 17.55 + 2
		}
		if next != "" {
			h.label(next, 12, nextTop, 15.6, 12, 400, rgba(255, 255, 255, 0.42), 0, cw)
		}
	}
	return h.img
}

// Pochette recadrée en carré (object-fit: cover) et arrondie.
func (h *hudPainter) drawCover(m *OverlayManager, x, y, size, radius float64) {
	px := int(math.Round(size * h.u))
	if px <= 0 {
		return
	}
	if m.scaled == nil || m.scaled.Rect.Dx() != px {
		b := m.cover.Bounds()
		side := min(b.Dx(), b.Dy())
		corner := image.Pt(b.Min.X+(b.Dx()-side)/2, b.Min.Y+(b.Dy()-side)/2)
		crop := image.Rectangle{Min: corner, Max: corner.Add(image.Pt(side, side))}
		m.scaled = image.NewRGBA(image.Rect(0, 0, px, px))
		xdraw.CatmullRom.Scale(m.scaled, m.scaled.Rect, m.cover, crop, xdraw.Src, nil)
	}
	at := image.Pt(int(math.Round(h.X(x))), int(math.Round(h.Y(y))))
	area := image.Rectangle{Min: at, Max: at.Add(image.Pt(px, px))}
	mask := h.mask([]poly{h.roundRectPoly(x, y, size, size, radius)}, area, false)
	stddraw.DrawMask(h.img, area, m.scaled, image.Point{}, mask, area.Min, stddraw.Over)
}

// ---------- entrées ----------

func (h *hudPainter) keys(cfg map[string]any, input inputState) *image.RGBA {
	if mStr(cfg, "mode") == "manette" {
		var pad *padInput
		if input.Mode == "manette" {
			pad = input.Pad
		}
		return h.padView(pad)
	}
	codes := mStrings(cfg, "keys")
	down := map[string]bool{}
	if input.Mode != "manette" {
		for _, k := range input.Down {
			down[k] = true
		}
	}
	wasd := len(codes) > 0
	for _, k := range []string{"KeyW", "KeyA", "KeyS", "KeyD"} {
		if indexOf(codes, k) < 0 {
			wasd = false
		}
	}
	type capT struct {
		code, label string
		size, w     float64
	}
	var rest []capT
	for _, c := range codes {
		if wasd && (c == "KeyW" || c == "KeyA" || c == "KeyS" || c == "KeyD") {
			continue
		}
		size := 12.5
		if strings.HasPrefix(c, "Mouse") {
			size = 11.5
		}
		label := keyLabel(c)
		w := math.Max(40, h.textW(label, size, 600)+16)
		if c == "Space" {
			w = math.Max(w, 125)
		}
		rest = append(rest, capT{c, label, size, w})
	}
	// Retour à la ligne comme flex-wrap (220 px au plus), lignes centrées.
	var lines [][]capT
	var lineW []float64
	maxContent := 0.0
	for i, c := range rest {
		if i > 0 {
			maxContent += 5
		}
		maxContent += c.w
		if len(lines) == 0 || lineW[len(lines)-1]+5+c.w > 220 {
			lines = append(lines, []capT{c})
			lineW = append(lineW, c.w)
			continue
		}
		lines[len(lines)-1] = append(lines[len(lines)-1], c)
		lineW[len(lines)-1] += 5 + c.w
	}
	rowW := math.Min(maxContent, 220)
	for _, w := range lineW {
		rowW = math.Max(rowW, math.Min(w, 220))
	}
	contentW := 0.0
	contentH := 0.0
	if wasd {
		contentW, contentH = 130, 85
	}
	if len(lines) > 0 {
		contentW = math.Max(contentW, rowW)
		if wasd {
			contentH += 6
		}
		contentH += float64(len(lines))*40 + float64(len(lines)-1)*5
	}
	h.begin(contentW+20, contentH+20)
	y := 10.0
	if wasd {
		x0 := 10 + (contentW-130)/2
		h.keyCap(x0+45, y, 40, "W", 12.5, down["KeyW"])
		h.keyCap(x0, y+45, 40, "A", 12.5, down["KeyA"])
		h.keyCap(x0+45, y+45, 40, "S", 12.5, down["KeyS"])
		h.keyCap(x0+90, y+45, 40, "D", 12.5, down["KeyD"])
		y += 85 + 6
	}
	rowX := 10 + (contentW-rowW)/2
	for i, line := range lines {
		x := rowX + (rowW-lineW[i])/2
		for _, c := range line {
			h.keyCap(x, y, c.w, c.label, c.size, down[c.code])
			x += c.w + 5
		}
		y += 45
	}
	return h.img
}

func (h *hudPainter) keyCap(x, y, w float64, label string, size float64, isDown bool) {
	if isDown {
		y++
		cap := h.roundRectPoly(x, y, w, 40, 9)
		h.softShadow([]poly{h.roundRectPoly(x+2, y+2, w-4, 36, 7)}, 7*h.u, withAlpha(h.accent, 0.75), []poly{cap})
		h.fill([]poly{cap}, colorMix(h.accent, 0.34, rgba(255, 255, 255, 0.06)))
		h.fill([]poly{cap, hole(h.roundRectPoly(x+1, y+1, w-2, 38, 8))}, withAlpha(h.accent, 0.7))
		h.label(label, x+w/2, y, 40, size, 600, rgba(255, 255, 255, 1), 0.5, 0)
		return
	}
	cap := h.roundRectPoly(x, y, w, 40, 9)
	h.fill([]poly{cap}, rgba(255, 255, 255, 0.07))
	h.fillDifference([]poly{cap}, []poly{h.roundRectPoly(x, y-2, w, 40, 9)}, rgba(0, 0, 0, 0.25))
	h.label(label, x+w/2, y, 40, size, 600, rgba(255, 255, 255, 0.78), 0.5, 0)
}

// Manette dessinée (même SVG que widgets.js, 220×132).
const padBodyPath = "M52 32h116c20 0 34 14 38 34l8 40c3 16-12 26-25 17l-24-19H55l-24 19c-13 9-28-1-25-17l8-40c4-20 18-34 38-34z"

func (h *hudPainter) padView(pad *padInput) *image.RGBA {
	h.begin(244+24, 132+20)
	target := h.img
	layer := target
	if pad == nil { // manette absente : dessin à 35 % puis voile
		layer = image.NewRGBA(target.Rect)
		h.img = layer
	}
	ox, oy := 12.0, 10.0
	btn := func(k string) color.NRGBA {
		on := pad != nil && (pad.Buttons[k] || (k == "lt" && pad.LT > 0.1) || (k == "rt" && pad.RT > 0.1))
		if on {
			return h.accent
		}
		return rgba(255, 255, 255, 0.12)
	}
	rect := func(k string, x, y, w, ht, r float64) { h.rr(ox+x, oy+y, w, ht, r, btn(k)) }
	trig := func(k string, x float64, v float64) {
		rect(k, x, 2, 44, 10, 5)
		if v > 0 {
			h.rr(ox+x, oy+2, 44*v, 10, 5, h.accent)
		}
	}
	lt, rt := 0.0, 0.0
	if pad != nil {
		lt, rt = pad.LT, pad.RT
	}
	trig("lt", 34, lt)
	trig("rt", 142, rt)
	rect("lb", 30, 16, 52, 10, 5)
	rect("rb", 138, 16, 52, 10, 5)
	// corps : remplissage et contour
	saved := h.m
	h.m = h.m.translate(ox, oy)
	var bodyPolys []poly
	for _, sub := range svgPath(padBodyPath) {
		bodyPolys = append(bodyPolys, solid(poly(sub)))
	}
	h.fill(bodyPolys, rgba(255, 255, 255, 0.05))
	for _, sub := range svgPath(padBodyPath) {
		h.fill(h.strokeRound(sub, 1.2, true), rgba(255, 255, 255, 0.14))
	}
	h.m = saved
	stick := func(cx, cy, x, y float64) {
		h.fill([]poly{h.circlePoly(ox+cx, oy+cy, 15)}, rgba(0, 0, 0, 0.25))
		h.fill(h.ring(ox+cx, oy+cy, 15, 1), rgba(255, 255, 255, 0.12))
		h.fill([]poly{h.circlePoly(ox+cx+x*7, oy+cy-y*7, 9)}, rgba(255, 255, 255, 0.55))
	}
	lx, ly, rx, ry := 0.0, 0.0, 0.0, 0.0
	if pad != nil {
		lx, ly, rx, ry = pad.LX, pad.LY, pad.RX, pad.RY
	}
	stick(62, 62, lx, ly)
	stick(134, 88, rx, ry)
	rect("up", 80, 74, 10, 11, 2)
	rect("down", 80, 96, 10, 11, 2)
	rect("left", 68, 86, 11, 10, 2)
	rect("right", 91, 86, 11, 10, 2)
	face := func(k string, cx, cy float64) { h.fill([]poly{h.circlePoly(ox+cx, oy+cy, 8)}, btn(k)) }
	face("y", 164, 48)
	face("a", 164, 76)
	face("x", 150, 62)
	face("b", 178, 62)
	letter := func(s string, x, base float64) {
		st := h.style(8, 700)
		w := fonts.measure(s, st)
		h.text(s, h.X(ox+x)-w/2, h.Y(oy+base), st, rgba(0, 0, 0, 0.55))
	}
	letter("Y", 164, 51)
	letter("A", 164, 79)
	letter("X", 150, 65)
	letter("B", 178, 65)
	rect("back", 96, 50, 11, 7, 3.5)
	rect("start", 113, 50, 11, 7, 3.5)
	if pad == nil {
		h.img = target
		compositeOver(target, layer, 0.35)
		h.rr(0, 0, 268, 152, 14, rgba(14, 15, 22, 0.55))
		h.label("Manette non branchée", 134, (152-15.6)/2, 15.6, 12, 400, rgba(255, 255, 255, 0.6), 0.5, 0)
		if h.editing {
			h.drawHandle(268, 152)
		}
	}
	return h.img
}

// ---------- viseur ----------

type xShape struct {
	kind       string // rect, ring, arcs, path
	x, y, w, h float64
	r, t       float64
	pts        []pt
	closed     bool
	turn       float64
}

const (
	bracketFoot = 0.4
	ringSegGap  = 0.32
)

func crosshairArms(c crosshairCfg, skipTop bool) []xShape {
	s, g, t := c.Size, c.Gap, c.Thickness
	list := []xShape{
		{kind: "rect", x: g, y: -t / 2, w: s, h: t},
		{kind: "rect", x: -g - s, y: -t / 2, w: s, h: t},
		{kind: "rect", x: -t / 2, y: g, w: t, h: s},
	}
	if !skipTop {
		list = append(list, xShape{kind: "rect", x: -t / 2, y: -g - s, w: t, h: s})
	}
	return list
}

func crosshairShapes(c crosshairCfg) []xShape {
	r, t := c.Ring, c.Thickness
	dot := func() []xShape {
		if c.Dot > 0 {
			return []xShape{{kind: "rect", x: -c.Dot / 2, y: -c.Dot / 2, w: c.Dot, h: c.Dot}}
		}
		return nil
	}
	ring := []xShape{{kind: "ring", r: r, t: t}}
	turned := func() []xShape {
		a := crosshairArms(c, false)
		for i := range a {
			a[i].turn = 45
		}
		return a
	}
	path := func(closed bool, pts ...pt) xShape { return xShape{kind: "path", closed: closed, t: t, pts: pts} }
	cat := func(parts ...[]xShape) []xShape {
		var out []xShape
		for _, p := range parts {
			out = append(out, p...)
		}
		return out
	}
	switch c.Style {
	case "croix":
		return crosshairArms(c, false)
	case "point":
		d := math.Max(c.Dot, t)
		return []xShape{{kind: "rect", x: -d / 2, y: -d / 2, w: d, h: d}}
	case "croix-point":
		return cat(crosshairArms(c, false), dot())
	case "cercle":
		return ring
	case "cercle-point":
		return cat(ring, dot())
	case "cercle-croix":
		return cat(ring, crosshairArms(c, false))
	case "t":
		return cat(crosshairArms(c, true), dot())
	case "x":
		return turned()
	case "x-point":
		return cat(turned(), dot())
	case "losange":
		return cat([]xShape{path(true, pt{0, -r}, pt{r, 0}, pt{0, r}, pt{-r, 0})}, dot())
	case "carre":
		return cat([]xShape{path(true, pt{-r, -r}, pt{r, -r}, pt{r, r}, pt{-r, r})}, dot())
	case "chevron":
		return cat([]xShape{path(false, pt{-r, c.Gap + r*0.62}, pt{0, c.Gap}, pt{r, c.Gap + r*0.62})}, dot())
	case "triangle":
		return cat([]xShape{path(true, pt{0, -r}, pt{r * 0.866, r * 0.5}, pt{-r * 0.866, r * 0.5})}, dot())
	case "crochets":
		f := r * bracketFoot
		return cat([]xShape{
			path(false, pt{-r + f, -r}, pt{-r, -r}, pt{-r, r}, pt{-r + f, r}),
			path(false, pt{r - f, -r}, pt{r, -r}, pt{r, r}, pt{r - f, r}),
		}, dot())
	case "anneau":
		return cat([]xShape{{kind: "arcs", r: r, t: t}}, dot())
	}
	return crosshairArms(c, false)
}

func (p *painter) paintShape(base affine, s xShape, grow float64, col color.NRGBA) {
	p.m = base
	if s.turn != 0 {
		p.m = base.rotate(s.turn)
	}
	switch s.kind {
	case "rect":
		w, h := s.w+grow*2, s.h+grow*2
		if w > 0 && h > 0 {
			p.fill([]poly{rectPoly(s.x-grow, s.y-grow, w, h)}, col)
		}
	case "ring":
		p.fill(p.ring(0, 0, s.r, s.t+grow*2), col)
	case "arcs":
		span := 2 * math.Pi / 4
		for i := 0; i < 4; i++ {
			a0 := float64(i)*span + ringSegGap/2 - math.Pi/4
			a1 := float64(i+1)*span - ringSegGap/2 - math.Pi/4
			p.fill([]poly{p.arcBand(0, 0, s.r, s.t+grow*2, a0, a1)}, col)
		}
	default:
		p.fill(strokeMiter(s.pts, s.t+grow*2, s.closed, true), col)
	}
}

// Viseur en pixels réels de l'écran, centré dans une image carrée de côté pair.
func renderCrosshair(c crosshairCfg) *image.RGBA {
	size := crosshairExtent(c) + 4
	if size%2 == 1 {
		size++
	}
	p := newPainter(size, size)
	align := 0.0
	if c.Rotation == 0 && int(math.Round(c.Thickness))%2 == 1 {
		align = 0.5
	}
	base := identity().translate(float64(size/2)+align, float64(size/2)+align).rotate(c.Rotation)
	shapes := crosshairShapes(c)
	if c.Outline > 0 && c.OutlineOpacity > 0 {
		col := rgba(c.OutlineColor[0], c.OutlineColor[1], c.OutlineColor[2], c.OutlineOpacity*c.Opacity)
		for _, s := range shapes {
			p.paintShape(base, s, c.Outline, col)
		}
	}
	col := rgba(c.Color[0], c.Color[1], c.Color[2], c.Opacity)
	for _, s := range shapes {
		p.paintShape(base, s, 0, col)
	}
	return p.img
}
