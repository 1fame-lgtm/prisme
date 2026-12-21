//go:build windows

package main

// Couleurs de l'écran (repris de lib/color.js et lib/nvapi.js) :
// - luminosité, contraste, gamma, rouge / vert / bleu, courbe : rampe gamma de chaque écran ;
// - éclat et teinte : pilote NVIDIA, par écran ;
// - saturation : matrice de couleur de la loupe Windows, sur tout le bureau.
// Avant le premier changement, l'état d'origine est écrit sur disque : si Prisme plante, il le remet au
// démarrage suivant. En quittant ou en coupant, tout revient exactement comme avant.

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ---------- NVIDIA ----------

type nvAPI struct {
	initialize, associated, getDvc, setDvc, getHue, setHue uintptr
}

var (
	nvLoaded  bool
	nv        *nvAPI
	nvLoadErr string
)

func nvLoad() *nvAPI {
	if nvLoaded {
		return nv
	}
	nvLoaded = true
	dll, err := windows.LoadDLL("nvapi64.dll")
	if err != nil {
		nvLoadErr = "Pas de pilote NVIDIA."
		return nil
	}
	q, err := dll.FindProc("nvapi_QueryInterface")
	if err != nil {
		nvLoadErr = "Pilote NVIDIA trop ancien."
		return nil
	}
	bind := func(id uint32) uintptr {
		p, _, _ := syscall.SyscallN(q.Addr(), uintptr(id))
		return p
	}
	a := &nvAPI{bind(0x0150e828), bind(0x35c29134), bind(0x0e45002d), bind(0x4a82c2b1), bind(0x95b64341), bind(0xf5a0f22c)}
	for _, p := range []uintptr{a.initialize, a.associated, a.getDvc, a.setDvc, a.getHue, a.setHue} {
		if p == 0 {
			nvLoadErr = "Fonction NVIDIA absente."
			return nil
		}
	}
	if code, _, _ := syscall.SyscallN(a.initialize); int32(code) != 0 {
		nvLoadErr = fmt.Sprintf("Le pilote NVIDIA ne répond pas (code %d).", int32(code))
		return nil
	}
	nv = a
	return nv
}

func nvAvailable() bool { return nvLoad() != nil }

func nvReason() any {
	if nvLoad() != nil {
		return nil
	}
	return nvLoadErr
}

func nvCheck(code uintptr, what string) error {
	if int32(code) != 0 {
		return fmt.Errorf("%s : le pilote NVIDIA a refusé (code %d).", what, int32(code))
	}
	return nil
}

func nvHandle(gdiName string) (uintptr, error) {
	a := nvLoad()
	if a == nil {
		return 0, fmt.Errorf("Éclat et teinte demandent une carte NVIDIA.")
	}
	name := append([]byte(gdiName), 0)
	var h uintptr
	r, _, _ := syscall.SyscallN(a.associated, uintptr(unsafe.Pointer(&name[0])), uintptr(unsafe.Pointer(&h)))
	if err := nvCheck(r, "Écran "+gdiName); err != nil {
		return 0, err
	}
	return h, nil
}

type nvVibrance struct{ Current, Min, Max, Def int32 }

func nvReadVibrance(gdiName string) (nvVibrance, error) {
	h, err := nvHandle(gdiName)
	if err != nil {
		return nvVibrance{}, err
	}
	var info [5]uint32
	info[0] = 20 | 1<<16
	r, _, _ := syscall.SyscallN(nv.getDvc, h, 0, uintptr(unsafe.Pointer(&info[0])))
	if err := nvCheck(r, "Lecture de l'éclat"); err != nil {
		return nvVibrance{}, err
	}
	return nvVibrance{int32(info[1]), int32(info[2]), int32(info[3]), int32(info[4])}, nil
}

func nvSetVibrance(gdiName string, level int32) error {
	now, err := nvReadVibrance(gdiName)
	if err != nil {
		return err
	}
	if level < now.Min || level > now.Max {
		return fmt.Errorf("Éclat hors limites (%d à %d).", now.Min, now.Max)
	}
	if now.Current == level {
		return nil
	}
	h, err := nvHandle(gdiName)
	if err != nil {
		return err
	}
	info := [5]uint32{20 | 1<<16, uint32(level), uint32(now.Min), uint32(now.Max), uint32(now.Def)}
	r, _, _ := syscall.SyscallN(nv.setDvc, h, 0, uintptr(unsafe.Pointer(&info[0])))
	return nvCheck(r, "Réglage de l'éclat")
}

func nvReadHue(gdiName string) (current, def uint32, err error) {
	h, err := nvHandle(gdiName)
	if err != nil {
		return 0, 0, err
	}
	var info [3]uint32
	info[0] = 12 | 1<<16
	r, _, _ := syscall.SyscallN(nv.getHue, h, 0, uintptr(unsafe.Pointer(&info[0])))
	if err := nvCheck(r, "Lecture de la teinte"); err != nil {
		return 0, 0, err
	}
	return info[1], info[2], nil
}

// Angle de -180 à 180 dans l'appli, 0 à 359 pour le pilote.
func nvSetHue(gdiName string, degrees float64) error {
	angle := uint32(((int(math.Round(degrees)) % 360) + 360) % 360)
	cur, _, err := nvReadHue(gdiName)
	if err != nil {
		return err
	}
	if cur == angle {
		return nil
	}
	h, err := nvHandle(gdiName)
	if err != nil {
		return err
	}
	r, _, _ := syscall.SyscallN(nv.setHue, h, 0, uintptr(angle))
	return nvCheck(r, "Réglage de la teinte")
}

// ---------- rampe gamma ----------

const rampBytes = rampSize * 3 * 2

func withDisplayDC(gdiName string, work func(dc uintptr) error) error {
	dc, _, _ := pCreateDCW.Call(uintptr(unsafe.Pointer(u16("DISPLAY"))), uintptr(unsafe.Pointer(u16(gdiName))), 0, 0)
	if dc == 0 {
		return fmt.Errorf("Écran %s introuvable.", gdiName)
	}
	defer pDeleteDC.Call(dc)
	return work(dc)
}

func readRamp(gdiName string) ([]byte, error) {
	buf := make([]byte, rampBytes)
	err := withDisplayDC(gdiName, func(dc uintptr) error {
		if r, _, _ := pGetDeviceGammaRamp.Call(dc, uintptr(unsafe.Pointer(&buf[0]))); r == 0 {
			return fmt.Errorf("Impossible de lire les couleurs de %s.", gdiName)
		}
		return nil
	})
	return buf, err
}

func writeRamp(gdiName string, buf []byte) error {
	return withDisplayDC(gdiName, func(dc uintptr) error {
		if r, _, _ := pSetDeviceGammaRamp.Call(dc, uintptr(unsafe.Pointer(&buf[0]))); r == 0 {
			return fmt.Errorf("Windows refuse un réglage aussi fort sur cet écran : baisse un peu la luminosité, le contraste ou le gamma.")
		}
		return nil
	})
}

func rampBuffer(p colorParams) []byte {
	ramp := gammaRamp(p)
	buf := make([]byte, rampBytes)
	for i, v := range ramp {
		buf[i*2] = byte(v)
		buf[i*2+1] = byte(v >> 8)
	}
	return buf
}

// ---------- saturation (loupe Windows) ----------

var (
	magnification   = windows.NewLazySystemDLL("magnification.dll")
	pMagInitialize  = magnification.NewProc("MagInitialize")
	pMagUninit      = magnification.NewProc("MagUninitialize")
	pMagSetFSEffect = magnification.NewProc("MagSetFullscreenColorEffect")
)

// ---------- service ----------

type colorBackupEntry struct {
	Ramp     string  `json:"ramp"`
	Vibrance *int32  `json:"vibrance"`
	Hue      *uint32 `json:"hue"`
}

type colorBackup struct {
	Monitors   map[string]*colorBackupEntry `json:"monitors"`
	Saturation bool                         `json:"saturation,omitempty"`
}

type ColorService struct {
	backupFile string
	backup     *colorBackup
	applied    map[string][]byte // rampe posée par Prisme, pour la reposer si Windows l'efface
	saturation float64
}

func newColorService(backupFile string) *ColorService {
	return &ColorService{backupFile: backupFile, applied: map[string][]byte{}, saturation: 1}
}

// Après un plantage : remet l'écran tel qu'il était avant Prisme.
func (c *ColorService) recoverFromCrash() bool {
	raw, err := os.ReadFile(c.backupFile)
	if err != nil {
		return false
	}
	var b colorBackup
	if json.Unmarshal(raw, &b) != nil {
		os.Remove(c.backupFile)
		return false
	}
	if b.Monitors == nil {
		b.Monitors = map[string]*colorBackupEntry{}
	}
	c.backup = &b
	if b.Saturation {
		c.saturation = 0 // la loupe a pu rester allumée : on la remet à 1
	}
	_ = c.restoreAll()
	return true
}

func (c *ColorService) saveBackup() error { return writeJSONAtomic(c.backupFile, c.backup, false) }

func (c *ColorService) remember(gdiName string) error {
	if c.backup == nil {
		c.backup = &colorBackup{Monitors: map[string]*colorBackupEntry{}}
	}
	if c.backup.Monitors[gdiName] != nil {
		return nil
	}
	ramp, err := readRamp(gdiName)
	if err != nil {
		return err
	}
	entry := &colorBackupEntry{Ramp: base64.StdEncoding.EncodeToString(ramp)}
	if nvAvailable() {
		if v, err := nvReadVibrance(gdiName); err == nil {
			entry.Vibrance = &v.Current
		}
		if h, _, err := nvReadHue(gdiName); err == nil {
			entry.Hue = &h
		}
	}
	c.backup.Monitors[gdiName] = entry
	return c.saveBackup()
}

func (c *ColorService) apply(gdiName string, p colorParams) error {
	if err := c.remember(gdiName); err != nil {
		return err
	}
	ramp := rampBuffer(p)
	if err := writeRamp(gdiName, ramp); err != nil {
		return err
	}
	c.applied[gdiName] = ramp
	if nvAvailable() {
		if err := nvSetVibrance(gdiName, int32(p.Vibrance)); err != nil {
			return err
		}
		if err := nvSetHue(gdiName, p.Hue); err != nil {
			return err
		}
	}
	return nil
}

// Saturation de tout le bureau (1 = normale : la loupe Windows est alors complètement arrêtée).
func (c *ColorService) setSaturation(value float64) error {
	if value == c.saturation {
		return nil
	}
	if pMagInitialize.Find() != nil {
		if value == 1 {
			c.saturation = 1
			return nil
		}
		return fmt.Errorf("Windows refuse la saturation (loupe indisponible).")
	}
	if value == 1 {
		pMagUninit.Call()
		c.saturation = 1
		return nil
	}
	if c.saturation == 1 {
		if r, _, _ := pMagInitialize.Call(); r == 0 {
			return fmt.Errorf("Windows refuse la saturation (loupe indisponible).")
		}
	}
	if c.backup == nil {
		c.backup = &colorBackup{Monitors: map[string]*colorBackupEntry{}}
	}
	c.backup.Saturation = true
	if err := c.saveBackup(); err != nil {
		return err
	}
	m := saturationMatrix(value)
	if r, _, _ := pMagSetFSEffect.Call(uintptr(unsafe.Pointer(&m[0]))); r == 0 {
		return fmt.Errorf("Windows a refusé la saturation.")
	}
	c.saturation = value
	return nil
}

func (c *ColorService) restore(gdiName string) error {
	delete(c.applied, gdiName)
	if c.backup == nil {
		return nil
	}
	entry := c.backup.Monitors[gdiName]
	if entry == nil {
		return nil
	}
	ramp, err := base64.StdEncoding.DecodeString(entry.Ramp)
	if err != nil || len(ramp) != rampBytes {
		return fmt.Errorf("Sauvegarde des couleurs abîmée pour %s.", gdiName)
	}
	if err := writeRamp(gdiName, ramp); err != nil {
		return err
	}
	if entry.Vibrance != nil && nvAvailable() {
		if err := nvSetVibrance(gdiName, *entry.Vibrance); err != nil {
			return err
		}
	}
	if entry.Hue != nil && nvAvailable() {
		h := float64(*entry.Hue)
		if h > 180 {
			h -= 360
		}
		if err := nvSetHue(gdiName, h); err != nil {
			return err
		}
	}
	delete(c.backup.Monitors, gdiName)
	return c.saveBackup()
}

// Tout remettre comme avant (couper les couleurs, quitter). Chaque écran est tenté même si un autre échoue.
func (c *ColorService) restoreAll() error {
	var errs []string
	if c.backup != nil {
		names := make([]string, 0, len(c.backup.Monitors))
		for n := range c.backup.Monitors {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			if err := c.restore(n); err != nil {
				errs = append(errs, n+" : "+err.Error())
			}
		}
	}
	if c.saturation != 1 {
		if pMagUninit.Find() == nil {
			if c.saturation == 0 { // après plantage : la loupe n'est pas à nous, on remet juste l'effet neutre
				pMagInitialize.Call()
				m := saturationMatrix(1)
				pMagSetFSEffect.Call(uintptr(unsafe.Pointer(&m[0])))
			}
			pMagUninit.Call()
		}
		c.saturation = 1
	}
	if len(errs) > 0 {
		return fmt.Errorf("Couleurs pas remises partout. %s", strings.Join(errs, " "))
	}
	c.backup = nil
	os.Remove(c.backupFile)
	return nil
}

// Windows efface la rampe après un changement de résolution, l'écran de verrouillage, une fenêtre UAC…
func (c *ColorService) reassert() error {
	for name, ramp := range c.applied {
		cur, err := readRamp(name)
		if err != nil {
			return err
		}
		if string(cur) != string(ramp) {
			if err := writeRamp(name, ramp); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *ColorService) isApplied(gdiName string) bool { _, ok := c.applied[gdiName]; return ok }
