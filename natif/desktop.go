//go:build windows

package main

// Intégration au bureau : icône près de l'horloge et son menu, notifications, raccourcis globaux,
// choix de fichier, icônes des applis, capture d'écran, liens, lancement avec Windows.

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"strings"
	"sync"
	"unsafe"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	pGetOpenFileNameW     = comdlg32.NewProc("GetOpenFileNameW")
	pCommDlgExtendedError = comdlg32.NewProc("CommDlgExtendedError")
	pPrivateExtractIconsW = user32.NewProc("PrivateExtractIconsW")
	pGetSystemMetrics     = user32.NewProc("GetSystemMetrics")
	pSetMenuDefaultItem   = user32.NewProc("SetMenuDefaultItem")
	pGetDpiForSystem      = user32.NewProc("GetDpiForSystem")
)

// ---------- icônes de l'appli (PNG intégrés -> HICON) ----------

var (
	iconMu    sync.Mutex
	iconCache = map[string]uintptr{}
)

// HICON d'une image PNG à la taille demandée (cache : jamais détruit, il y en a peu).
func iconFromPNG(name string, data []byte, size int) uintptr {
	key := fmt.Sprint(name, size)
	iconMu.Lock()
	defer iconMu.Unlock()
	if h, ok := iconCache[key]; ok {
		return h
	}
	src, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return 0
	}
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	xdraw.CatmullRom.Scale(img, img.Rect, src, src.Bounds(), xdraw.Src, nil)
	h := hiconFromNRGBA(img)
	if h != 0 {
		iconCache[key] = h
	}
	return h
}

type iconInfo struct {
	FIcon    int32
	XHotspot uint32
	YHotspot uint32
	HbmMask  uintptr
	HbmColor uintptr
}

func hiconFromNRGBA(img *image.NRGBA) uintptr {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	bi := bitmapInfoHeader{Size: 40, Width: int32(w), Height: -int32(h), Planes: 1, BitCount: 32}
	var bits unsafe.Pointer
	color, _, _ := pCreateDIBSection.Call(0, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if color == 0 || bits == nil {
		return 0
	}
	defer pDeleteObject.Call(color)
	dst := unsafe.Slice((*byte)(bits), w*h*4)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			s := img.PixOffset(x, y)
			d := (y*w + x) * 4
			dst[d], dst[d+1], dst[d+2], dst[d+3] = img.Pix[s+2], img.Pix[s+1], img.Pix[s], img.Pix[s+3]
		}
	}
	mask, _, _ := pCreateBitmap.Call(uintptr(w), uintptr(h), 1, 1, 0)
	if mask == 0 {
		return 0
	}
	defer pDeleteObject.Call(mask)
	ii := iconInfo{FIcon: 1, HbmMask: mask, HbmColor: color}
	hicon, _, _ := pCreateIconIndirect.Call(uintptr(unsafe.Pointer(&ii)))
	return hicon
}

// Icône de Prisme (fenêtres, barre des tâches) ; taille en pixels.
func appIcon(size int) uintptr { return iconFromPNG("icon", assetIcon, size) }

func systemScale() float64 {
	if pGetDpiForSystem.Find() == nil {
		if d, _, _ := pGetDpiForSystem.Call(); d > 0 {
			return float64(d) / 96
		}
	}
	return 1
}

// ---------- icône près de l'horloge ----------

type notifyIconData struct {
	Size            uint32
	Wnd             uintptr
	ID              uint32
	Flags           uint32
	CallbackMessage uint32
	Icon            uintptr
	Tip             [128]uint16
	State           uint32
	StateMask       uint32
	Info            [256]uint16
	Version         uint32
	InfoTitle       [64]uint16
	InfoFlags       uint32
	GuidItem        windows.GUID
	BalloonIcon     uintptr
}

const (
	nimAdd        = 0
	nimModify     = 1
	nimDelete     = 2
	nimSetVersion = 4
	nifMessage    = 0x01
	nifIcon       = 0x02
	nifTip        = 0x04
	nifInfo       = 0x10
	nifShowTip    = 0x80
	niifUser      = 0x04
	niifLargeIcon = 0x20
	ninSelect     = 0x400
	ninKeySelect  = 0x401
	wmContextMenu = 0x007B

	mfString       = 0x0000
	mfGrayed       = 0x0001
	mfChecked      = 0x0008
	mfSeparator    = 0x0800
	tpmReturnCmd   = 0x0100
	tpmRightButton = 0x0002
	tpmBottomAlign = 0x0020
	wmNull         = 0x0000
)

type trayItem struct {
	label     string
	accel     string
	checked   bool
	checkable bool
	disabled  bool
	separator bool
	isDefault bool
	click     func()
}

type Tray struct {
	added   bool
	items   []trayItem
	onClick func()
}

func copyUTF16(dst []uint16, s string) {
	u, _ := windows.UTF16FromString(s)
	if len(u) > len(dst) {
		u = u[:len(dst)]
		u[len(u)-1] = 0
	}
	copy(dst, u)
}

func (t *Tray) data() notifyIconData {
	d := notifyIconData{Wnd: ui.hub, ID: 1}
	d.Size = uint32(unsafe.Sizeof(d))
	return d
}

func (t *Tray) add() {
	size := int(math.Round(16 * systemScale()))
	d := t.data()
	d.Flags = nifMessage | nifIcon | nifTip | nifShowTip
	d.CallbackMessage = wmTrayIcon
	d.Icon = iconFromPNG("tray", assetTray, size)
	copyUTF16(d.Tip[:], "Prisme")
	if r, _, _ := pShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&d))); r == 0 {
		return
	}
	d.Version = 4 // NOTIFYICON_VERSION_4 : l'événement arrive dans le mot bas de lParam
	pShellNotifyIconW.Call(nimSetVersion, uintptr(unsafe.Pointer(&d)))
	t.added = true
}

// L'explorateur a redémarré : l'icône a disparu, on la remet.
func (t *Tray) readd() {
	t.added = false
	t.add()
}

func (t *Tray) remove() {
	if !t.added {
		return
	}
	d := t.data()
	pShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&d)))
	t.added = false
}

// Bulle de Windows (devient une notification dans le centre de notifications).
func (t *Tray) notify(title, body string) {
	if !t.added {
		return
	}
	d := t.data()
	d.Flags = nifInfo
	copyUTF16(d.InfoTitle[:], title)
	copyUTF16(d.Info[:], body)
	d.InfoFlags = niifUser | niifLargeIcon
	d.BalloonIcon = appIcon(int(math.Round(32 * systemScale())))
	pShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&d)))
}

func (t *Tray) message(event uint32) {
	switch event {
	case ninSelect, ninKeySelect, WM_LBUTTONUP:
		if t.onClick != nil {
			t.onClick()
		}
	case wmContextMenu, WM_RBUTTONUP:
		t.showMenu()
	}
}

func (t *Tray) showMenu() {
	menu, _, _ := pCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer pDestroyMenu.Call(menu)
	for i, it := range t.items {
		if it.separator {
			pAppendMenuW.Call(menu, mfSeparator, 0, 0)
			continue
		}
		flags := uintptr(mfString)
		if it.checked {
			flags |= mfChecked
		}
		if it.disabled {
			flags |= mfGrayed
		}
		label := it.label
		if it.accel != "" {
			label += "\t" + prettyAccel(it.accel)
		}
		pAppendMenuW.Call(menu, flags, uintptr(i+1), uintptr(unsafe.Pointer(u16(label))))
		if it.isDefault {
			pSetMenuDefaultItem.Call(menu, uintptr(i+1), 0)
		}
	}
	var p POINT
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	// Sans ça, le menu ne se ferme pas quand on clique ailleurs (règle connue de Windows).
	pSetForegroundWindow.Call(ui.hub)
	cmd, _, _ := pTrackPopupMenu.Call(menu, tpmReturnCmd|tpmRightButton|tpmBottomAlign, uintptr(p.X), uintptr(p.Y), 0, ui.hub, 0)
	pPostMessageW.Call(ui.hub, wmNull, 0, 0)
	if i := int(cmd) - 1; i >= 0 && i < len(t.items) && t.items[i].click != nil {
		t.items[i].click()
	}
}

// ---------- raccourcis globaux ----------

const (
	modAlt      = 0x0001
	modControl  = 0x0002
	modShift    = 0x0004
	modWin      = 0x0008
	modNoRepeat = 0x4000
)

var accelKeys = map[string]uint32{
	"space": 0x20, "tab": 0x09, "enter": 0x0D, "return": 0x0D, "insert": 0x2D, "home": 0x24, "end": 0x23, "pageup": 0x21,
	"pagedown": 0x22, "up": 0x26, "down": 0x28, "left": 0x25, "right": 0x27, "-": 0xBD, "=": 0xBB, ",": 0xBC, ".": 0xBE,
	"/": 0xBF, ";": 0xBA, "'": 0xDE, "[": 0xDB, "]": 0xDD, "\\": 0xDC, "`": 0xC0, "plus": 0xBB, "numadd": 0x6B, "numsub": 0x6D,
	"nummult": 0x6A, "numdiv": 0x6F, "numdec": 0x6E, "pause": 0x13, "scrolllock": 0x91, "escape": 0x1B, "esc": 0x1B,
	"backspace": 0x08, "delete": 0x2E, "printscreen": 0x2C,
}

// « Control+Alt+C » (format des réglages, hérité d'Electron) -> modificateurs et touche Windows.
func parseAccelerator(acc string) (mods, vk uint32, err error) {
	parts := strings.Split(acc, "+")
	if len(parts) == 0 || acc == "" {
		return 0, 0, errors.New("vide")
	}
	// « Control++ » : la touche est le plus
	if strings.HasSuffix(acc, "++") {
		parts = append(parts[:len(parts)-2], "Plus")
	}
	for i, raw := range parts {
		p := strings.ToLower(strings.TrimSpace(raw))
		last := i == len(parts)-1
		switch p {
		case "control", "ctrl", "commandorcontrol", "cmdorctrl":
			mods |= modControl
			continue
		case "alt", "option", "altgr":
			mods |= modAlt
			continue
		case "shift":
			mods |= modShift
			continue
		case "super", "meta", "win":
			mods |= modWin
			continue
		}
		if !last || vk != 0 {
			return 0, 0, errors.New("touche en trop")
		}
		switch {
		case len(p) == 1 && p[0] >= 'a' && p[0] <= 'z':
			vk = uint32(strings.ToUpper(p)[0])
		case len(p) == 1 && p[0] >= '0' && p[0] <= '9':
			vk = uint32(p[0])
		case len(p) >= 2 && p[0] == 'f' && isDigits(p[1:]):
			n := atoi(p[1:])
			if n < 1 || n > 24 {
				return 0, 0, errors.New("touche F inconnue")
			}
			vk = 0x6F + uint32(n)
		case strings.HasPrefix(p, "num") && len(p) == 4 && p[3] >= '0' && p[3] <= '9':
			vk = 0x60 + uint32(p[3]-'0')
		default:
			v, ok := accelKeys[p]
			if !ok {
				return 0, 0, errors.New("touche inconnue")
			}
			vk = v
		}
	}
	if vk == 0 {
		return 0, 0, errors.New("pas de touche")
	}
	return mods, vk, nil
}

func isDigits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return s != ""
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		n = n*10 + int(c-'0')
	}
	return n
}

var accelLabels = map[string]string{"Control": "Ctrl", "Shift": "Maj", "Super": "Win", "Space": "Espace", "Up": "Haut", "Down": "Bas",
	"Left": "Gauche", "Right": "Droite", "Enter": "Entrée", "PageUp": "Page haut", "PageDown": "Page bas", "Home": "Début", "End": "Fin", "Insert": "Inser"}

// Comme pretty() de la page Réglages (texte du menu).
func prettyAccel(acc string) string {
	parts := strings.Split(acc, "+")
	for i, p := range parts {
		if l, ok := accelLabels[p]; ok {
			parts[i] = l
		} else if strings.HasPrefix(p, "num") {
			parts[i] = "Pavé " + p[3:]
		}
	}
	return strings.Join(parts, "+")
}

type Hotkeys struct {
	ids    map[int]string // identifiant Windows -> action
	next   int
	Errors map[string]*string
}

func newHotkeys() *Hotkeys {
	return &Hotkeys{ids: map[int]string{}, next: 1, Errors: map[string]*string{}}
}

// Enregistre tous les raccourcis ; ceux qui échouent ont un message (déjà pris, invalide).
func (h *Hotkeys) register(all map[string]string, names []string) {
	h.unregister()
	for _, name := range names {
		h.Errors[name] = nil
		acc := all[name]
		if acc == "" {
			continue
		}
		mods, vk, err := parseAccelerator(acc)
		if err != nil {
			h.Errors[name] = strp("Raccourci invalide.")
			continue
		}
		id := h.next
		h.next++
		if r, _, _ := pRegisterHotKey.Call(ui.hub, uintptr(id), uintptr(mods|modNoRepeat), uintptr(vk)); r == 0 {
			h.Errors[name] = strp("Déjà pris par une autre appli.")
			continue
		}
		h.ids[id] = name
	}
}

func (h *Hotkeys) unregister() {
	for id := range h.ids {
		pUnregisterHotKey.Call(ui.hub, uintptr(id))
	}
	h.ids = map[int]string{}
}

func (h *Hotkeys) action(id int) string { return h.ids[id] }

// ---------- choix d'un fichier ----------

type openFileNameW struct {
	StructSize    uint32
	Owner         uintptr
	Instance      uintptr
	Filter        *uint16
	CustomFilter  *uint16
	MaxCustFilter uint32
	FilterIndex   uint32
	File          *uint16
	MaxFile       uint32
	FileTitle     *uint16
	MaxFileTitle  uint32
	InitialDir    *uint16
	Title         *uint16
	Flags         uint32
	FileOffset    uint16
	FileExtension uint16
	DefExt        *uint16
	CustData      uintptr
	FnHook        uintptr
	TemplateName  *uint16
	Reserved      uintptr
	Reserved2     uint32
	FlagsEx       uint32
}

// Boîte « Ouvrir » de Windows ; "" si annulé. extensions sans point (exe, png…).
func openFileDialog(owner uintptr, title, filterName string, extensions []string) string {
	patterns := make([]string, len(extensions))
	for i, e := range extensions {
		patterns[i] = "*." + e
	}
	filter := filterName + "\x00" + strings.Join(patterns, ";") + "\x00\x00"
	filterU := utf16NoTerm(filter)
	buf := make([]uint16, 32768)
	ofn := openFileNameW{
		Owner: owner, Filter: &filterU[0], FilterIndex: 1, File: &buf[0], MaxFile: uint32(len(buf)), Title: u16(title),
		Flags: 0x00001000 | 0x00000800 | 0x00000008 | 0x00080000 | 0x00000004, // fichier existant, dossier existant, NOCHANGEDIR, EXPLORER, HIDEREADONLY
	}
	ofn.StructSize = uint32(unsafe.Sizeof(ofn))
	if r, _, _ := pGetOpenFileNameW.Call(uintptr(unsafe.Pointer(&ofn))); r == 0 {
		return ""
	}
	return windows.UTF16ToString(buf)
}

// Conversion qui garde les \x00 intérieurs (filtres de la boîte de dialogue).
func utf16NoTerm(s string) []uint16 {
	out := make([]uint16, 0, len(s)+1)
	for _, r := range s {
		if r >= 0x10000 {
			r -= 0x10000
			out = append(out, uint16(0xD800+(r>>10)), uint16(0xDC00+(r&0x3FF)))
			continue
		}
		out = append(out, uint16(r))
	}
	return append(out, 0)
}

// ---------- icônes des applis ----------

type shFileInfoW struct {
	Icon        uintptr
	IconIndex   int32
	Attributes  uint32
	DisplayName [260]uint16
	TypeName    [80]uint16
}

type iconCacheT struct {
	mu    sync.Mutex
	items map[string]*string
	order []string
}

var fileIcons = &iconCacheT{items: map[string]*string{}}

// Icône 48 px d'un exe en image PNG (data URL), lue une seule fois par fichier.
func fileIconURL(file string) *string {
	if file == "" {
		return nil
	}
	key := strings.ToLower(file)
	fileIcons.mu.Lock()
	if v, ok := fileIcons.items[key]; ok {
		fileIcons.mu.Unlock()
		return v
	}
	fileIcons.mu.Unlock()
	var out *string
	if _, err := os.Stat(file); err == nil {
		if url := readFileIcon(file); url != "" {
			out = &url
		}
	}
	fileIcons.mu.Lock()
	defer fileIcons.mu.Unlock()
	if _, ok := fileIcons.items[key]; !ok {
		fileIcons.items[key] = out
		fileIcons.order = append(fileIcons.order, key)
		if len(fileIcons.order) > 300 {
			delete(fileIcons.items, fileIcons.order[0])
			fileIcons.order = fileIcons.order[1:]
		}
	}
	return out
}

func readFileIcon(file string) string {
	var hicon uintptr
	var iconID uint32
	if n, _, _ := pPrivateExtractIconsW.Call(uintptr(unsafe.Pointer(u16(file))), 0, 48, 48, uintptr(unsafe.Pointer(&hicon)), uintptr(unsafe.Pointer(&iconID)), 1, 0); n == 0 || n == 0xFFFFFFFF || hicon == 0 {
		var info shFileInfoW
		if r, _, _ := pSHGetFileInfoW.Call(uintptr(unsafe.Pointer(u16(file))), 0, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info), 0x100 /* SHGFI_ICON */); r == 0 || info.Icon == 0 {
			return ""
		}
		hicon = info.Icon
	}
	defer pDestroyIcon.Call(hicon)
	img := imageFromHicon(hicon)
	if img == nil {
		return ""
	}
	var b bytes.Buffer
	if png.Encode(&b, img) != nil {
		return ""
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b.Bytes())
}

func imageFromHicon(hicon uintptr) *image.NRGBA {
	var ii iconInfo
	if r, _, _ := pGetIconInfo.Call(hicon, uintptr(unsafe.Pointer(&ii))); r == 0 {
		return nil
	}
	defer pDeleteObject.Call(ii.HbmMask)
	if ii.HbmColor == 0 {
		return nil
	}
	defer pDeleteObject.Call(ii.HbmColor)
	dc, _, _ := pCreateCompatibleDC.Call(0)
	defer pDeleteDC.Call(dc)
	bi := bitmapInfoHeader{Size: 40}
	if r, _, _ := pGetDIBits.Call(dc, ii.HbmColor, 0, 0, 0, uintptr(unsafe.Pointer(&bi)), 0); r == 0 || bi.Width <= 0 {
		return nil
	}
	w, h := int(bi.Width), int(bi.Height)
	if h < 0 {
		h = -h
	}
	bi = bitmapInfoHeader{Size: 40, Width: int32(w), Height: -int32(h), Planes: 1, BitCount: 32}
	px := make([]byte, w*h*4)
	if r, _, _ := pGetDIBits.Call(dc, ii.HbmColor, 0, uintptr(h), uintptr(unsafe.Pointer(&px[0])), uintptr(unsafe.Pointer(&bi)), 0); r == 0 {
		return nil
	}
	hasAlpha := false
	for i := 3; i < len(px); i += 4 {
		if px[i] != 0 {
			hasAlpha = true
			break
		}
	}
	var mask []byte
	if !hasAlpha { // vieille icône sans transparence : le masque dit quels points sont vides
		mi := bitmapInfoHeader{Size: 40, Width: int32(w), Height: -int32(h), Planes: 1, BitCount: 32}
		mask = make([]byte, w*h*4)
		pGetDIBits.Call(dc, ii.HbmMask, 0, uintptr(h), uintptr(unsafe.Pointer(&mask[0])), uintptr(unsafe.Pointer(&mi)), 0)
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < w*h; i++ {
		a := px[i*4+3]
		if !hasAlpha {
			a = 255
			if mask[i*4] != 0 {
				a = 0
			}
		}
		img.Pix[i*4], img.Pix[i*4+1], img.Pix[i*4+2], img.Pix[i*4+3] = px[i*4+2], px[i*4+1], px[i*4], a
	}
	return img
}

// ---------- capture d'écran (sans la fenêtre de Prisme) ----------

const (
	wdaNone               = 0
	wdaExcludeFromCapture = 0x11
	srcCopy               = 0x00CC0020
	captureBlt            = 0x40000000
	halftone              = 4
)

// Capture un écran (pixels réels), réduit à 1920 de large au plus ; image PNG en data URL.
func captureScreen(b RECT, maxWidth int) (string, error) {
	sw, sh := int(b.W()), int(b.H())
	if sw <= 0 || sh <= 0 {
		return "", errors.New("Capture d'écran impossible.")
	}
	w := min(maxWidth, sw)
	h := int(math.Round(float64(w) * float64(sh) / float64(sw)))
	screen, _, _ := pGetDC.Call(0)
	if screen == 0 {
		return "", errors.New("Capture d'écran impossible.")
	}
	defer pReleaseDC.Call(0, screen)
	mem, _, _ := pCreateCompatibleDC.Call(screen)
	defer pDeleteDC.Call(mem)
	bi := bitmapInfoHeader{Size: 40, Width: int32(w), Height: -int32(h), Planes: 1, BitCount: 32}
	var bits unsafe.Pointer
	bmp, _, _ := pCreateDIBSection.Call(mem, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 || bits == nil {
		return "", errors.New("Capture d'écran impossible.")
	}
	defer pDeleteObject.Call(bmp)
	old, _, _ := pSelectObject.Call(mem, bmp)
	defer pSelectObject.Call(mem, old)
	var ok uintptr
	if w == sw {
		ok, _, _ = pBitBlt.Call(mem, 0, 0, uintptr(w), uintptr(h), screen, uintptr(b.Left), uintptr(b.Top), srcCopy|captureBlt)
	} else {
		pSetStretchBltMode.Call(mem, halftone)
		ok, _, _ = pStretchBlt.Call(mem, 0, 0, uintptr(w), uintptr(h), screen, uintptr(b.Left), uintptr(b.Top), uintptr(sw), uintptr(sh), srcCopy|captureBlt)
	}
	if ok == 0 {
		return "", errors.New("Capture d'écran impossible.")
	}
	src := unsafe.Slice((*byte)(bits), w*h*4)
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < w*h*4; i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = src[i+2], src[i+1], src[i], 255
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}

func setCaptureExcluded(hwnd uintptr, excluded bool) {
	if hwnd == 0 {
		return
	}
	v := uintptr(wdaNone)
	if excluded {
		v = wdaExcludeFromCapture
	}
	pSetWindowDisplayAffinity.Call(hwnd, v)
}

// ---------- liens et lancement avec Windows ----------

func openExternal(url string) error {
	r, _, _ := pShellExecuteW.Call(0, uintptr(unsafe.Pointer(u16("open"))), uintptr(unsafe.Pointer(u16(url))), 0, 0, SW_SHOWNORMAL)
	if r <= 32 {
		return errors.New("Lien impossible à ouvrir.")
	}
	return nil
}

const loginRunKey = `Software\Microsoft\Windows\CurrentVersion\Run`
const loginValueName = "com.prisme.app" // même nom qu'avant (Electron) : l'ancienne entrée est remplacée

// Lance Prisme (caché, dans la zone de notification) à l'ouverture de session.
// Seule la copie installée s'inscrit : un exe de test ne remplace jamais l'entrée de l'utilisateur.
func applyLoginItem(enabled bool) error {
	if !isInstalledCopy() {
		return nil
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, loginRunKey, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if !enabled {
		if err := k.DeleteValue(loginValueName); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return err
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return k.SetStringValue(loginValueName, `"`+exe+`" --hidden`)
}
