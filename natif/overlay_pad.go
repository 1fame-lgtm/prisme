//go:build windows

package main

// HUD « Entrées » en mode manette : la manette dessinée par-dessus le jeu, boutons qui s'allument, sticks et gâchettes en
// direct (pour les clips de freestyle). Lue comme la page Manette : DualShock 4 / DualSense directement (HID,
// en simple lecture, le jeu la voit toujours), manettes Xbox par XInput.
//
// Le cadre, la manette et les touches au repos sont dessinés une fois et gardés ; à chaque entrée, seuls les
// éléments appuyés, les sticks et les gâchettes sont redessinés par-dessus.
//
// Fenêtre « pour OBS » (réglage) : la même image sur fond vert, dans une fenêtre normale qui peut rester
// derrière le jeu. Medal et OBS en capture de jeu n'enregistrent que le jeu, pas les fenêtres posées dessus.

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"unsafe"
)

const (
	padHudW, padHudH = 300.0, 186.0
	padOX, padOY     = 20.0, 18.0 // corps de la manette (260×162) dans le cadre
)

// Corps façon DualShock (aussi utilisé en style Xbox, seule la disposition change).
const padHudBody = "M62 24L198 24C220 24 232 30 238 44L252 112C258 138 240 156 220 150C206 146 198 132 188 120" +
	"C160 108 100 108 72 120C62 132 54 146 40 150C20 156 2 138 8 112L22 44C28 30 40 24 62 24Z"

type padLive struct {
	state     *padState
	connected bool
	cloaked   bool   // branchée mais cachée à Prisme par HidHide
	layout    string // ps, xbox
	paddles   []string
}

type padGeom struct {
	ps                         bool
	lStick, rStick, dpad, face pt
}

func padGeomFor(ps bool) padGeom {
	if ps {
		return padGeom{ps: true, lStick: pt{92, 92}, rStick: pt{168, 92}, dpad: pt{52, 62}, face: pt{208, 62}}
	}
	return padGeom{lStick: pt{52, 62}, rStick: pt{168, 92}, dpad: pt{92, 92}, face: pt{208, 62}}
}

// Coordonnées du corps -> coordonnées du cadre.
func bp(x, y float64) pt { return pt{padOX + x, padOY + y} }

func padIsPS(cfg map[string]any, live padLive) bool {
	switch mStr(cfg, "style") {
	case "ps":
		return true
	case "xbox":
		return false
	}
	return live.layout != "xbox"
}

func (h *hudPainter) padHud(cfg map[string]any, live padLive) *image.RGBA {
	g := padGeomFor(padIsPS(cfg, live))
	paddles := hasPaddles(live.paddles)
	h.staticKey = fmt.Sprint("pad", g.ps, live.connected, live.cloaked, paddles)
	h.static = func() {
		if live.connected {
			h.padStatic(g, paddles)
			return
		}
		// Pas de manette : dessin atténué et message.
		target := h.img
		layer := image.NewRGBA(target.Rect)
		h.img = layer
		h.padStatic(g, paddles)
		h.img = target
		compositeOver(target, layer, 0.35)
		msg := "Manette non branchée"
		if live.cloaked {
			msg = "Cachée par HidHide : Prisme › Manette › Autoriser"
		}
		w := math.Min(h.textW(msg, 12, 600), padHudW-48) + 24
		h.rr((padHudW-w)/2, padHudH/2-13, w, 26, 13, rgba(14, 15, 22, 0.85))
		h.label(msg, padHudW/2, padHudH/2-13, 26, 12, 600, rgba(255, 255, 255, 0.75), 0.5, padHudW-48)
	}
	h.begin(padHudW, padHudH)
	h.static, h.staticKey = nil, ""
	if !live.connected {
		return h.img
	}
	st := live.state
	if st == nil {
		st = &padState{LX: 128, LY: 128, RX: 128, RY: 128}
	}
	h.padDynamic(g, st, paddles)
	return h.img
}

func hasPaddles(list []string) bool {
	for _, p := range list {
		if p == "pl" || p == "pr" {
			return true
		}
	}
	return false
}

var (
	padIdle    = rgba(255, 255, 255, 0.11)
	padSymbol  = rgba(255, 255, 255, 0.55)
	padOutline = rgba(255, 255, 255, 0.16)
)

type padRect struct{ x, y, w, ht, r float64 }

func (r padRect) at() padRect { p := bp(r.x, r.y); return padRect{p.X, p.Y, r.w, r.ht, r.r} }

var (
	padBumperL  = padRect{52, 13, 58, 9, 4.5}
	padBumperR  = padRect{150, 13, 58, 9, 4.5}
	padTouch    = padRect{96, 30, 68, 36, 7}
	padShare    = padRect{82, 32, 7, 14, 3.5}
	padOptions  = padRect{171, 32, 7, 14, 3.5}
	padView     = padRect{110, 60, 10, 7, 3.5}
	padMenu     = padRect{140, 60, 10, 7, 3.5}
	padPaddleL  = padRect{26, 156, 22, 6, 3}
	padPaddleR  = padRect{212, 156, 22, 6, 3}
	padTrigLX   = 58.0
	padTrigRX   = 172.0
	padTrigY    = 12.0
	padTrigW    = 70.0
	padTrigH    = 8.0
	padStickR   = 17.0
	padThumbR   = 9.5
	padThumbMax = 7.5
	padFaceR    = 8.5
	padPSButton = pt{130, 84}
)

func (h *hudPainter) rect(r padRect, col color.NRGBA) {
	a := r.at()
	h.rr(a.x, a.y, a.w, a.ht, a.r, col)
}

// Les 4 flèches de la croix (coordonnées du corps).
func dpadArms(c pt) map[string]padRect {
	return map[string]padRect{
		"up":    {c.X - 6, c.Y - 16, 12, 13, 3},
		"down":  {c.X - 6, c.Y + 3, 12, 13, 3},
		"left":  {c.X - 16, c.Y - 6, 13, 12, 3},
		"right": {c.X + 3, c.Y - 6, 13, 12, 3},
	}
}

// Boutons de façade : id PlayStation -> centre (coordonnées du corps).
func faceButtons(c pt) map[string]pt {
	return map[string]pt{
		"triangle": {c.X, c.Y - 16},
		"cross":    {c.X, c.Y + 16},
		"square":   {c.X - 16, c.Y},
		"circle":   {c.X + 16, c.Y},
	}
}

var xboxFace = map[string]string{"triangle": "Y", "circle": "B", "cross": "A", "square": "X"}

func (h *hudPainter) padStatic(g padGeom, paddles bool) {
	// Gâchettes : barres au-dessus des épaules, avec leur nom.
	l2, r2 := "L2", "R2"
	if !g.ps {
		l2, r2 = "LT", "RT"
	}
	h.rr(padTrigLX, padTrigY, padTrigW, padTrigH, padTrigH/2, padIdle)
	h.rr(padTrigRX, padTrigY, padTrigW, padTrigH, padTrigH/2, padIdle)
	h.label(l2, padTrigLX-6, padTrigY-3, padTrigH+6, 9, 600, rgba(255, 255, 255, 0.5), 1, 0)
	h.label(r2, padTrigRX+padTrigW+6, padTrigY-3, padTrigH+6, 9, 600, rgba(255, 255, 255, 0.5), 0, 0)
	h.rect(padBumperL, padIdle)
	h.rect(padBumperR, padIdle)

	// Corps : verre très léger et liseré fin.
	saved := h.m
	h.m = h.m.translate(padOX, padOY)
	var body []poly
	for _, sub := range svgPath(padHudBody) {
		body = append(body, solid(poly(sub)))
	}
	h.fill(body, rgba(255, 255, 255, 0.05))
	for _, sub := range svgPath(padHudBody) {
		h.fill(h.strokeRound(sub, 1.2, true), padOutline)
	}
	h.m = saved

	if g.ps {
		h.rect(padTouch, rgba(255, 255, 255, 0.07))
		h.rect(padShare, padIdle)
		h.rect(padOptions, padIdle)
		c := bp(padPSButton.X, padPSButton.Y)
		h.fill([]poly{h.circlePoly(c.X, c.Y, 5.5)}, padIdle)
	} else {
		c := bp(130, 40)
		h.fill([]poly{h.circlePoly(c.X, c.Y, 8)}, rgba(255, 255, 255, 0.08))
		h.rect(padView, padIdle)
		h.rect(padMenu, padIdle)
	}
	for _, s := range []pt{g.lStick, g.rStick} {
		c := bp(s.X, s.Y)
		h.fill([]poly{h.circlePoly(c.X, c.Y, padStickR)}, rgba(0, 0, 0, 0.28))
		h.fill(h.ring(c.X, c.Y, padStickR, 1), rgba(255, 255, 255, 0.12))
	}
	for _, r := range dpadArms(g.dpad) {
		h.rect(r, padIdle)
	}
	for id, c := range faceButtons(g.face) {
		p := bp(c.X, c.Y)
		h.fill([]poly{h.circlePoly(p.X, p.Y, padFaceR)}, padIdle)
		h.faceSymbol(g.ps, id, p, padSymbol)
	}
	if paddles {
		h.rect(padPaddleL, padIdle)
		h.rect(padPaddleR, padIdle)
	}
}

// Symbole PlayStation (traits fins) ou lettre Xbox, centré sur c (coordonnées du cadre).
func (h *hudPainter) faceSymbol(ps bool, id string, c pt, col color.NRGBA) {
	if !ps {
		h.label(xboxFace[id], c.X, c.Y-6, 12, 9, 700, col, 0.5, 0)
		return
	}
	const t = 1.4
	switch id {
	case "triangle":
		h.fill(h.strokeRound([]pt{{c.X, c.Y - 4.2}, {c.X + 4, c.Y + 2.8}, {c.X - 4, c.Y + 2.8}}, t, true), col)
	case "circle":
		h.fill(h.ring(c.X, c.Y, 3.9, t), col)
	case "cross":
		h.fill(h.strokeRound([]pt{{c.X - 3.4, c.Y - 3.4}, {c.X + 3.4, c.Y + 3.4}}, t, false), col)
		h.fill(h.strokeRound([]pt{{c.X + 3.4, c.Y - 3.4}, {c.X - 3.4, c.Y + 3.4}}, t, false), col)
	case "square":
		h.fill(h.strokeRound([]pt{{c.X - 3.5, c.Y - 3.5}, {c.X + 3.5, c.Y - 3.5}, {c.X + 3.5, c.Y + 3.5}, {c.X - 3.5, c.Y + 3.5}}, t, true), col)
	}
}

// Élément appuyé : accent et léger halo.
func (h *hudPainter) lit(p poly) {
	h.softShadow([]poly{p}, 4*h.u, withAlpha(h.accent, 0.65), nil)
	h.fill([]poly{p}, h.accent)
}

func (h *hudPainter) litRect(r padRect) {
	a := r.at()
	h.lit(h.roundRectPoly(a.x, a.y, a.w, a.ht, a.r))
}

func padAxis(v int) float64 { return math.Max(-1, math.Min(1, (float64(v)-128)/127.5)) }

func (h *hudPainter) padDynamic(g padGeom, st *padState, paddles bool) {
	on := func(id string) bool { return st.Mask&padBit(id) != 0 }
	if v := float64(st.L2) / 255; v > 0.02 {
		h.gradientBar(padTrigLX, padTrigY, padTrigW*v, padTrigH, padTrigH/2)
	}
	if v := float64(st.R2) / 255; v > 0.02 {
		h.gradientBar(padTrigRX, padTrigY, padTrigW*v, padTrigH, padTrigH/2)
	}
	if on("l1") {
		h.litRect(padBumperL)
	}
	if on("r1") {
		h.litRect(padBumperR)
	}
	if g.ps {
		if on("touchpad") {
			h.litRect(padTouch)
		}
		if on("share") {
			h.litRect(padShare)
		}
		if on("options") {
			h.litRect(padOptions)
		}
		if on("ps") {
			c := bp(padPSButton.X, padPSButton.Y)
			h.lit(h.circlePoly(c.X, c.Y, 5.5))
		}
	} else {
		if on("share") {
			h.litRect(padView)
		}
		if on("options") {
			h.litRect(padMenu)
		}
	}
	for id, r := range dpadArms(g.dpad) {
		if on(id) {
			h.litRect(r)
		}
	}
	for id, c := range faceButtons(g.face) {
		if on(id) {
			p := bp(c.X, c.Y)
			h.lit(h.circlePoly(p.X, p.Y, padFaceR))
			h.faceSymbol(g.ps, id, p, rgba(255, 255, 255, 1))
		}
	}
	if paddles {
		if on("pl") {
			h.litRect(padPaddleL)
		}
		if on("pr") {
			h.litRect(padPaddleR)
		}
	}
	// Sticks : le capuchon suit le stick, son point d'accent marque le centre du pouce.
	stick := func(s pt, x, y float64, pressed bool) {
		c := bp(s.X, s.Y)
		tip := pt{c.X + x*padThumbMax, c.Y + y*padThumbMax}
		cap := h.circlePoly(tip.X, tip.Y, padThumbR)
		if pressed {
			h.lit(cap)
			return
		}
		h.fill([]poly{cap}, rgba(255, 255, 255, 0.62))
		h.fill([]poly{h.circlePoly(tip.X, tip.Y, 2.2)}, h.accent)
	}
	stick(g.lStick, padAxis(st.LX), padAxis(st.LY), on("l3"))
	stick(g.rStick, padAxis(st.RX), padAxis(st.RY), on("r3"))
}

func (m *OverlayManager) setPad(st padState) {
	m.pad.state = &st
	m.renderPadViews()
}

func (m *OverlayManager) setPadConnected(ok bool, layout string, paddles []string, cloaked bool) {
	if ok == m.pad.connected && layout == m.pad.layout && cloaked == m.pad.cloaked && fmt.Sprint(paddles) == fmt.Sprint(m.pad.paddles) {
		return
	}
	m.pad.connected, m.pad.layout, m.pad.paddles, m.pad.cloaked = ok, layout, paddles, cloaked
	if !ok {
		m.pad.state = nil
	}
	m.renderPadViews()
}

func (m *OverlayManager) renderPadViews() {
	if m.wins["keys"] != nil && mStr(m.hudCfg("keys"), "mode") == "manette" {
		m.render("keys")
	}
}

// Image de la page HUD : l'overlay tel qu'il sera, avec une pose d'exemple (PNG, deux fois plus fin).
func (m *OverlayManager) padPreview(cfg map[string]any, theme map[string]any) (map[string]any, error) {
	saved := m.conf.Theme
	m.conf.Theme = theme
	defer func() { m.conf.Theme = saved }()
	cfg = mergeMaps(cfg, map[string]any{"scale": 1.0, "mode": "manette"})
	o := &overlayWin{kind: "pad-preview"}
	hp := m.hudPainterFor(o, cfg, 2)
	hp.editing = false
	live := padLive{connected: true, layout: m.pad.layout, paddles: m.pad.paddles,
		state: &padState{Mask: padBit("cross") | padBit("r1"), LX: 70, LY: 60, RX: 128, RY: 190, L2: 0, R2: 180}}
	if live.layout == "" {
		live.layout = "ps"
	}
	img := hp.padHud(cfg, live)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return map[string]any{"url": "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes()), "w": img.Rect.Dx() / 2, "h": img.Rect.Dy() / 2}, nil
}

func mergeMaps(a, b map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}

// ---------- fenêtre pour OBS (fond vert) ----------

type captureWin struct {
	hwnd  uintptr
	cache *overlayWin // caches de dessin (pas une vraie fenêtre)
	pix   []byte      // BGRA, de haut en bas
	w, h  int32
	mgr   *OverlayManager
}

var captureGreen = [3]byte{0x40, 0xb1, 0x00} // B, G, R : vert d'incrustation (#00B140)

const captureTitle = "Prisme · Manette (capture)"

func (m *OverlayManager) syncCapture(wanted bool) {
	if !wanted {
		if m.capture != nil {
			c := m.capture
			m.capture = nil
			if c.hwnd != 0 {
				pDestroyWindow.Call(c.hwnd)
			}
		}
		return
	}
	if m.capture == nil {
		m.capture = &captureWin{cache: &overlayWin{kind: "pad-capture"}, mgr: m}
	}
}

// Recopie l'overlay (cadre opaque, sans ombre) sur fond vert dans la fenêtre de capture.
func (m *OverlayManager) renderCapture(cfg map[string]any, scale float64) {
	c := m.capture
	if c == nil {
		return
	}
	hp := m.hudPainterFor(c.cache, cfg, scale)
	hp.editing, hp.capture, hp.opacity = false, true, 1
	img := hp.padHud(cfg, m.pad)
	w, ht := int32(img.Rect.Dx()), int32(img.Rect.Dy())
	c.pix = chromaPixels(img, c.pix)
	if c.hwnd == 0 {
		c.create(w, ht)
	} else if w != c.w || ht != c.h {
		c.resize(w, ht)
	}
	c.w, c.h = w, ht
	if c.hwnd != 0 {
		pInvalidateRect.Call(c.hwnd, 0, 0)
	}
}

// Image RGBA (prémultipliée) posée sur le vert, en BGRA opaque pour SetDIBitsToDevice.
func chromaPixels(img *image.RGBA, buf []byte) []byte {
	src := img.Pix
	if len(buf) != len(src) {
		buf = make([]byte, len(src))
	}
	for i := 0; i < len(src); i += 4 {
		a := 255 - int(src[i+3])
		buf[i] = byte(int(src[i+2]) + int(captureGreen[0])*a/255)
		buf[i+1] = byte(int(src[i+1]) + int(captureGreen[1])*a/255)
		buf[i+2] = byte(int(src[i]) + int(captureGreen[2])*a/255)
		buf[i+3] = 255
	}
	return buf
}

const captureStyle = WS_CAPTION | WS_SYSMENU | WS_MINIMIZEBOX

func (c *captureWin) outerSize(w, ht int32) (int32, int32) {
	r := RECT{0, 0, w, ht}
	_, scale := primaryWorkArea()
	pAdjustWindowRectExForDpi.Call(uintptr(unsafe.Pointer(&r)), captureStyle, 0, 0, uintptr(math.Round(96*scale)))
	return r.W(), r.Bottom - r.Top
}

func (c *captureWin) create(w, ht int32) {
	ui.registerClass("PrismeCapture", 0, true)
	ow, oh := c.outerSize(w, ht)
	work, _ := primaryWorkArea()
	c.hwnd = ui.createWindow("PrismeCapture", 0, captureStyle, captureTitle, work.Left+40, work.Bottom-oh-40, ow, oh, 0, c.proc)
	if c.hwnd == 0 {
		logError("fenêtre de capture impossible à créer")
		return
	}
	// Montrée sans prendre la main, puis rangée tout en dessous : OBS la capture même cachée derrière le jeu.
	pShowWindow.Call(c.hwnd, SW_SHOWNOACTIVATE)
	setWindowPos(c.hwnd, hwndBottom, 0, 0, 0, 0, SWP_NOMOVE|SWP_NOSIZE|SWP_NOACTIVATE)
}

func (c *captureWin) resize(w, ht int32) {
	ow, oh := c.outerSize(w, ht)
	setWindowPos(c.hwnd, 0, 0, 0, ow, oh, SWP_NOMOVE|SWP_NOZORDER|SWP_NOACTIVATE)
}

const (
	wmPaint    = 0x000F
	hwndBottom = 1
)

type paintStruct struct {
	hdc         uintptr
	erase       int32
	rc          RECT
	restore     int32
	incUpdate   int32
	rgbReserved [32]byte
}

func (c *captureWin) proc(hwnd uintptr, msg uint32, wp, lp uintptr) (uintptr, bool) {
	switch msg {
	case WM_ERASEBKGND:
		return 1, true
	case wmPaint:
		var ps paintStruct
		hdc, _, _ := pBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		if hdc != 0 && len(c.pix) == int(c.w*c.h*4) && c.w > 0 {
			bi := bitmapInfoHeader{Size: 40, Width: c.w, Height: -c.h, Planes: 1, BitCount: 32}
			pSetDIBitsToDevice.Call(hdc, 0, 0, uintptr(c.w), uintptr(c.h), 0, 0, 0, uintptr(c.h),
				uintptr(unsafe.Pointer(&c.pix[0])), uintptr(unsafe.Pointer(&bi)), 0)
		}
		pEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		return 0, true
	case WM_CLOSE: // la croix coupe le réglage (la fenêtre se ferme avec)
		if c.mgr.onCaptureClosed != nil {
			c.mgr.onCaptureClosed()
		}
		return 0, true
	case WM_DESTROY:
		if c.hwnd == hwnd {
			c.hwnd = 0
		}
	}
	return 0, false
}
