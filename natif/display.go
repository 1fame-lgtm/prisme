//go:build windows

package main

// Écrans et résolutions (repris de lib/display.js). Prisme n'écrit JAMAIS une résolution dans le registre :
// les changements sont temporaires (CDS_FULLSCREEN), Windows remet la résolution normale si Prisme se
// ferme ou plante. Mise à l'échelle et noms des écrans : API « CCD ».

import (
	"encoding/binary"
	"fmt"
	"sort"
	"unsafe"
)

var (
	pEnumDisplayDevicesW         = user32.NewProc("EnumDisplayDevicesW")
	pEnumDisplaySettingsExW      = user32.NewProc("EnumDisplaySettingsExW")
	pChangeDisplaySettingsExW    = user32.NewProc("ChangeDisplaySettingsExW")
	pGetDisplayConfigBufferSizes = user32.NewProc("GetDisplayConfigBufferSizes")
	pQueryDisplayConfig          = user32.NewProc("QueryDisplayConfig")
	pSetDisplayConfig            = user32.NewProc("SetDisplayConfig")
	pDisplayConfigGetDeviceInfo  = user32.NewProc("DisplayConfigGetDeviceInfo")
)

const (
	ddSize       = 840
	ddName       = 4
	ddString     = 68
	ddStateFlags = 324

	dmSize        = 220
	dmSizeField   = 68
	dmFields      = 72
	dmPositionX   = 76
	dmPositionY   = 80
	dmFixedOutput = 88
	dmBitsPerPel  = 168
	dmWidth       = 172
	dmHeight      = 176
	dmDisplayFlag = 180
	dmFrequency   = 184

	DM_DISPLAYFIXEDOUTPUT = 0x20000000
	DM_BITSPERPEL         = 0x40000
	DM_PELSWIDTH          = 0x80000
	DM_PELSHEIGHT         = 0x100000
	DM_DISPLAYFREQUENCY   = 0x400000
	DM_INTERLACED         = 0x2

	ENUM_CURRENT_SETTINGS  = 0xffffffff
	ENUM_REGISTRY_SETTINGS = 0xfffffffe
	CDS_TEST               = 0x2
	CDS_FULLSCREEN         = 0x4

	QDC_ONLY_ACTIVE_PATHS           = 0x2
	SDC_USE_SUPPLIED_DISPLAY_CONFIG = 0x20
	SDC_VALIDATE                    = 0x40
	SDC_APPLY                       = 0x80
	SDC_ALLOW_CHANGES               = 0x400

	pathSize          = 72
	pathSourceAdapter = 0
	pathSourceID      = 8
	pathTargetAdapter = 20
	pathTargetID      = 28
	pathScaling       = 44
	modeInfoSize      = 64
)

var dispChangeMessages = map[int32]string{
	1:  "Windows demande un redémarrage pour appliquer cette résolution.",
	-1: "Le pilote de la carte graphique a refusé le changement.",
	-2: "Cette résolution n'existe pas pour cet écran. Crée-la d'abord en « résolution personnalisée » dans le panneau NVIDIA, AMD ou Intel, puis actualise la liste.",
	-3: "Windows n'a pas pu enregistrer la résolution.",
	-4: "Paramètres refusés par Windows (options invalides).",
	-5: "Paramètres refusés par Windows (valeurs invalides).",
	-6: "Cet écran fait partie d'un groupe d'écrans qui doit changer ensemble.",
}

var scalingCodes = map[string]uint32{"identity": 1, "center": 2, "stretch": 3, "aspect": 4, "custom": 5, "preferred": 128}
var fixedOutputCodes = map[string]uint32{"stretch": 1, "center": 2}

type displayMode struct {
	Width     int   `json:"width"`
	Height    int   `json:"height"`
	Refreshes []int `json:"refreshes"`
}

type modeNow struct {
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	Refresh int    `json:"refresh"`
	X       int    `json:"x"`
	Y       int    `json:"y"`
	Scaling string `json:"scaling,omitempty"`
}

type Monitor struct {
	ID      string        `json:"id"`
	GdiName string        `json:"gdiName"`
	Name    string        `json:"name"`
	GPU     string        `json:"gpu"`
	Primary bool          `json:"primary"`
	Current modeNow       `json:"current"`
	Normal  modeNow       `json:"normal"`
	Modes   []displayMode `json:"modes"`
}

type stretchMode struct {
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	Refresh int    `json:"refresh"`
	Scaling string `json:"scaling"`
}

func le32(b []byte, o int) uint32     { return binary.LittleEndian.Uint32(b[o:]) }
func put32(b []byte, o int, v uint32) { binary.LittleEndian.PutUint32(b[o:], v) }

type displayConfig struct {
	paths, modes         []byte
	pathCount, modeCount uint32
}

func queryConfig() (*displayConfig, error) {
	for attempt := 0; attempt < 4; attempt++ {
		var np, nm uint32
		r, _, _ := pGetDisplayConfigBufferSizes.Call(QDC_ONLY_ACTIVE_PATHS, uintptr(unsafe.Pointer(&np)), uintptr(unsafe.Pointer(&nm)))
		if r != 0 {
			return nil, fmt.Errorf("GetDisplayConfigBufferSizes a échoué (code Windows %d).", r)
		}
		paths := make([]byte, int(np)*pathSize+pathSize)
		modes := make([]byte, int(nm)*modeInfoSize+modeInfoSize)
		r, _, _ = pQueryDisplayConfig.Call(QDC_ONLY_ACTIVE_PATHS, uintptr(unsafe.Pointer(&np)), uintptr(unsafe.Pointer(&paths[0])), uintptr(unsafe.Pointer(&nm)), uintptr(unsafe.Pointer(&modes[0])), 0)
		if r == 122 { // ERROR_INSUFFICIENT_BUFFER : un écran vient d'être branché
			continue
		}
		if r != 0 {
			return nil, fmt.Errorf("QueryDisplayConfig a échoué (code Windows %d).", r)
		}
		return &displayConfig{paths: paths, modes: modes, pathCount: np, modeCount: nm}, nil
	}
	return nil, fmt.Errorf("La configuration d'écrans change sans arrêt, réessaie dans un instant.")
}

func deviceInfo(kind uint32, size int, paths []byte, adapterOffset int, id uint32) ([]byte, error) {
	req := make([]byte, size)
	put32(req, 0, kind)
	put32(req, 4, uint32(size))
	copy(req[8:16], paths[adapterOffset:adapterOffset+8])
	put32(req, 16, id)
	r, _, _ := pDisplayConfigGetDeviceInfo.Call(uintptr(unsafe.Pointer(&req[0])))
	if r != 0 {
		return nil, fmt.Errorf("DisplayConfigGetDeviceInfo a échoué (code Windows %d).", r)
	}
	return req, nil
}

type pathDesc struct{ gdiName, name, devicePath, scaling string }

func describePath(c *displayConfig, i int) (pathDesc, error) {
	o := i * pathSize
	src, err := deviceInfo(1, 84, c.paths, o+pathSourceAdapter, le32(c.paths, o+pathSourceID))
	if err != nil {
		return pathDesc{}, err
	}
	tgt, err := deviceInfo(2, 420, c.paths, o+pathTargetAdapter, le32(c.paths, o+pathTargetID))
	if err != nil {
		return pathDesc{}, err
	}
	scaling := "custom"
	code := le32(c.paths, o+pathScaling)
	for name, v := range scalingCodes {
		if v == code {
			scaling = name
		}
	}
	return pathDesc{gdiName: utf16At(src, 20, 32), name: utf16At(tgt, 36, 64), devicePath: utf16At(tgt, 164, 128), scaling: scaling}, nil
}

func findPathIndex(c *displayConfig, gdiName string) (int, error) {
	for i := 0; i < int(c.pathCount); i++ {
		o := i * pathSize
		src, err := deviceInfo(1, 84, c.paths, o+pathSourceAdapter, le32(c.paths, o+pathSourceID))
		if err != nil {
			return 0, err
		}
		if utf16At(src, 20, 32) == gdiName {
			return i, nil
		}
	}
	return 0, fmt.Errorf("Écran %s introuvable (débranché ?).", gdiName)
}

func newDevmode() []byte {
	dm := make([]byte, dmSize)
	binary.LittleEndian.PutUint16(dm[dmSizeField:], dmSize)
	return dm
}

func enumSettings(gdiName string, which uint32, dm []byte) bool {
	r, _, _ := pEnumDisplaySettingsExW.Call(uintptr(unsafe.Pointer(u16(gdiName))), uintptr(which), uintptr(unsafe.Pointer(&dm[0])), 0)
	return r != 0
}

func readMode(gdiName string, which uint32) (modeNow, error) {
	dm := newDevmode()
	if !enumSettings(gdiName, which, dm) {
		return modeNow{}, fmt.Errorf("Impossible de lire la résolution de %s.", gdiName)
	}
	return modeNow{
		Width: int(le32(dm, dmWidth)), Height: int(le32(dm, dmHeight)), Refresh: int(le32(dm, dmFrequency)),
		X: int(int32(le32(dm, dmPositionX))), Y: int(int32(le32(dm, dmPositionY))),
	}, nil
}

func listModes(gdiName string) []displayMode {
	type acc struct {
		w, h int
		r    map[int]bool
	}
	byRes := map[[2]int]*acc{}
	order := [][2]int{}
	dm := newDevmode()
	for i := uint32(0); enumSettings(gdiName, i, dm); i++ {
		if le32(dm, dmBitsPerPel) != 32 || le32(dm, dmDisplayFlag)&DM_INTERLACED != 0 {
			continue
		}
		w, h := int(le32(dm, dmWidth)), int(le32(dm, dmHeight))
		key := [2]int{w, h}
		if byRes[key] == nil {
			byRes[key] = &acc{w, h, map[int]bool{}}
			order = append(order, key)
		}
		byRes[key].r[int(le32(dm, dmFrequency))] = true
	}
	out := make([]displayMode, 0, len(order))
	for _, k := range order {
		a := byRes[k]
		rs := make([]int, 0, len(a.r))
		for r := range a.r {
			rs = append(rs, r)
		}
		sort.Sort(sort.Reverse(sort.IntSlice(rs)))
		out = append(out, displayMode{Width: a.w, Height: a.h, Refreshes: rs})
	}
	sort.SliceStable(out, func(i, j int) bool {
		ai, aj := out[i].Width*out[i].Height, out[j].Width*out[j].Height
		if ai != aj {
			return ai > aj
		}
		return out[i].Width > out[j].Width
	})
	return out
}

type displayDevice struct {
	gdiName, gpu string
	primary      bool
}

func listDevices() []displayDevice {
	var out []displayDevice
	for i := uint32(0); ; i++ {
		dd := make([]byte, ddSize)
		put32(dd, 0, ddSize)
		r, _, _ := pEnumDisplayDevicesW.Call(0, uintptr(i), uintptr(unsafe.Pointer(&dd[0])), 0)
		if r == 0 {
			break
		}
		flags := le32(dd, ddStateFlags)
		if flags&0x1 == 0 { // pas relié au bureau
			continue
		}
		out = append(out, displayDevice{gdiName: utf16At(dd, ddName, 32), gpu: utf16At(dd, ddString, 128), primary: flags&0x4 != 0})
	}
	return out
}

func listMonitors() ([]Monitor, error) {
	c, err := queryConfig()
	if err != nil {
		return nil, err
	}
	paths := map[string]pathDesc{}
	for i := 0; i < int(c.pathCount); i++ {
		p, err := describePath(c, i)
		if err != nil {
			return nil, err
		}
		if _, seen := paths[p.gdiName]; !seen { // mode « dupliquer » : on garde la première cible
			paths[p.gdiName] = p
		}
	}
	out := []Monitor{}
	for _, d := range listDevices() {
		p, ok := paths[d.gdiName]
		if !ok {
			continue
		}
		cur, err := readMode(d.gdiName, ENUM_CURRENT_SETTINGS)
		if err != nil {
			return nil, err
		}
		cur.Scaling = p.scaling
		normal, err := readMode(d.gdiName, ENUM_REGISTRY_SETTINGS)
		if err != nil {
			return nil, err
		}
		out = append(out, Monitor{ID: d.gdiName + "|" + p.devicePath, GdiName: d.gdiName, Name: p.name, GPU: d.gpu, Primary: d.primary, Current: cur, Normal: normal, Modes: listModes(d.gdiName)})
	}
	return out, nil
}

func changeMode(gdiName string, mode stretchMode, flags uint32, fixedOutput int64) error {
	dm := newDevmode()
	fields := uint32(DM_PELSWIDTH | DM_PELSHEIGHT | DM_DISPLAYFREQUENCY | DM_BITSPERPEL)
	if fixedOutput >= 0 {
		fields |= DM_DISPLAYFIXEDOUTPUT
		put32(dm, dmFixedOutput, uint32(fixedOutput))
	}
	put32(dm, dmFields, fields)
	put32(dm, dmBitsPerPel, 32)
	put32(dm, dmWidth, uint32(mode.Width))
	put32(dm, dmHeight, uint32(mode.Height))
	put32(dm, dmFrequency, uint32(mode.Refresh))
	r, _, _ := pChangeDisplaySettingsExW.Call(uintptr(unsafe.Pointer(u16(gdiName))), uintptr(unsafe.Pointer(&dm[0])), 0, uintptr(flags), 0)
	if code := int32(r); code != 0 {
		if msg, ok := dispChangeMessages[code]; ok {
			return fmt.Errorf("%s", msg)
		}
		return fmt.Errorf("Changement refusé (code %d).", code)
	}
	return nil
}

func setScaling(gdiName, scaling string, validateOnly bool) error {
	code, ok := scalingCodes[scaling]
	if !ok || scaling == "custom" {
		return fmt.Errorf("Mise à l'échelle inconnue : %s", scaling)
	}
	c, err := queryConfig()
	if err != nil {
		return err
	}
	i, err := findPathIndex(c, gdiName)
	if err != nil {
		return err
	}
	off := i*pathSize + pathScaling
	if le32(c.paths, off) == code {
		return nil
	}
	put32(c.paths, off, code)
	flags := uintptr(SDC_USE_SUPPLIED_DISPLAY_CONFIG | SDC_ALLOW_CHANGES)
	if validateOnly {
		flags |= SDC_VALIDATE
	} else {
		flags |= SDC_APPLY
	}
	r, _, _ := pSetDisplayConfig.Call(uintptr(c.pathCount), uintptr(unsafe.Pointer(&c.paths[0])), uintptr(c.modeCount), uintptr(unsafe.Pointer(&c.modes[0])), flags)
	if r != 0 {
		return fmt.Errorf("La carte graphique a refusé la mise à l'échelle « %s » (code Windows %d).", scaling, r)
	}
	return nil
}

// Code de mise à l'échelle à glisser dans l'appel de changement de résolution (-1 : aucun).
func fixedOutputFor(mode stretchMode, ref modeNow) int64 {
	if mode.Width == ref.Width && mode.Height == ref.Height {
		return -1
	}
	if v, ok := fixedOutputCodes[mode.Scaling]; ok {
		return int64(v)
	}
	return -1
}

// Vérifie sans rien changer à l'écran que le pilote accepte ce mode, tel qu'il serait appliqué.
func testMode(gdiName string, mode stretchMode, ref modeNow) error {
	return changeMode(gdiName, mode, CDS_TEST, fixedOutputFor(mode, ref))
}

// Résolution TEMPORAIRE et sa mise à l'échelle, en un seul changement quand c'est possible. Rien dans le registre.
func applyTemporary(gdiName string, mode stretchMode, ref modeNow) error {
	fixed := fixedOutputFor(mode, ref)
	if err := changeMode(gdiName, mode, CDS_TEST, fixed); err != nil {
		return err
	}
	if err := changeMode(gdiName, mode, CDS_FULLSCREEN, fixed); err != nil {
		return err
	}
	full := mode.Width == ref.Width && mode.Height == ref.Height
	if !full && fixed < 0 {
		return setScaling(gdiName, mode.Scaling, false)
	}
	return nil
}

// Retour à la résolution normale enregistrée par Windows (annule tout changement temporaire).
func revertDisplay(gdiName string) error {
	r, _, _ := pChangeDisplaySettingsExW.Call(uintptr(unsafe.Pointer(u16(gdiName))), 0, 0, 0, 0)
	if code := int32(r); code != 0 {
		if msg, ok := dispChangeMessages[code]; ok {
			return fmt.Errorf("%s", msg)
		}
		return fmt.Errorf("Retour à la normale refusé (code %d).", code)
	}
	return nil
}

// Même fréquence que la normale si le pilote l'a, sinon la plus haute.
func bestRefresh(m Monitor, w, h int) int {
	for _, mode := range m.Modes {
		if mode.Width == w && mode.Height == h {
			for _, r := range mode.Refreshes {
				if r == m.Normal.Refresh {
					return r
				}
			}
			if len(mode.Refreshes) > 0 {
				return mode.Refreshes[0]
			}
		}
	}
	return 0
}
