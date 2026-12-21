//go:build windows

package main

// Manette (repris de lib/hid.js, lib/pad-report.js, lib/vigem.js, lib/gamepad.js et pad-worker.js) :
// liste des manettes HID, lecture des rapports, manette virtuelle ViGEmBus sans les touches coupées.
// Le fil de lecture est une goroutine à part : rien dans l'appli (fenêtres, minuteurs) ne retarde une entrée.
// Prisme ne fait que lire la vraie manette (jamais d'écriture vers elle).

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	hidDLL                  = windows.NewLazySystemDLL("hid.dll")
	pHidDGetAttributes      = hidDLL.NewProc("HidD_GetAttributes")
	pHidDGetPreparsedData   = hidDLL.NewProc("HidD_GetPreparsedData")
	pHidDFreePreparsedData  = hidDLL.NewProc("HidD_FreePreparsedData")
	pHidPGetCaps            = hidDLL.NewProc("HidP_GetCaps")
	pHidDSetNumInputBuffers = hidDLL.NewProc("HidD_SetNumInputBuffers")
	pSetThreadPriority      = kernel32.NewProc("SetThreadPriority")
	pGetCurrentThread       = kernel32.NewProc("GetCurrentThread")
)

var (
	guidHID      = windows.GUID{Data1: 0x4D1E55B2, Data2: 0xF16F, Data3: 0x11CF, Data4: [8]byte{0x88, 0xCB, 0x00, 0x11, 0x11, 0x00, 0x00, 0x30}}
	guidViGEmBus = windows.GUID{Data1: 0x96E42B22, Data2: 0xF5E9, Data3: 0x42F8, Data4: [8]byte{0xB0, 0x43, 0xED, 0x0F, 0x93, 0x2F, 0x01, 0x4F}}
)

const bluetoothHID = "{00001124-0000-1000-8000-00805f9b34fb}"

type padModel struct {
	name, layout, parser string
	paddles              []string
}

var padModels = map[string]padModel{
	"054c:05c4": {"DualShock 4", "ps", "ds4", nil},
	"054c:09cc": {"DualShock 4", "ps", "ds4", nil},
	"054c:0ba0": {"DualShock 4 (adaptateur sans fil)", "ps", "ds4", nil},
	"054c:0ce6": {"DualSense", "ps", "dualsense", nil},
	"054c:0df2": {"DualSense Edge", "ps", "dualsense", []string{"pl", "pr"}},
	"146b:0d01": {"Nacon Revolution Pro (mode PS4)", "ps", "ds4", nil},
	"146b:0d02": {"Nacon Revolution Pro 2 (mode PS4)", "ps", "ds4", nil},
	"146b:0d08": {"Nacon Revolution Unlimited (mode PS4)", "ps", "ds4", nil},
	"146b:0d10": {"Nacon Revolution Infinite (mode PS4)", "ps", "ds4", nil},
	"146b:0d13": {"Nacon Revolution Pro 3 (mode PS4)", "ps", "ds4", nil},
}

type padDevice struct {
	Path        string   `json:"path"`
	VID         uint16   `json:"vid"`
	PID         uint16   `json:"pid"`
	Key         string   `json:"key"`
	Name        string   `json:"name"`
	Layout      string   `json:"layout"`
	Parser      string   `json:"parser"`
	Paddles     []string `json:"paddles"`
	Connection  string   `json:"connection"`
	InputLength int      `json:"inputLength"`
}

func interfacePaths(g *windows.GUID) []string {
	list, err := windows.CM_Get_Device_Interface_List("", g, windows.CM_GET_DEVICE_INTERFACE_LIST_PRESENT)
	if err != nil {
		return nil
	}
	return list
}

func openDevice(path string, access, share, flags uint32) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return windows.InvalidHandle, err
	}
	return windows.CreateFile(p, access, share, nil, windows.OPEN_EXISTING, flags, 0)
}

var vidPidRe = regexp.MustCompile(`vid[_&](?:0002)?([0-9a-f]{4})[&_]pid[_&]([0-9a-f]{4})`)

// Manettes connues que Windows refuse d'ouvrir : HidHide les cache à Prisme (Prisme absent de ses applis).
var padsCloaked atomic.Int32

// Manettes reconnues branchées maintenant. Ouverture « sans accès » : marche même si un jeu tient la manette.
func listPads() []padDevice {
	out := []padDevice{}
	cloaked := int32(0)
	defer func() { padsCloaked.Store(cloaked) }()
	for _, path := range interfacePaths(&guidHID) {
		lower := strings.ToLower(path)
		known := false
		if m := vidPidRe.FindStringSubmatch(lower); m != nil {
			if _, ok := padModels[m[1]+":"+m[2]]; !ok {
				continue
			}
			known = true
		}
		h, err := openDevice(path, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, 0)
		if err != nil {
			if known && errors.Is(err, windows.ERROR_ACCESS_DENIED) {
				cloaked++
			}
			continue
		}
		func() {
			defer windows.CloseHandle(h)
			var attrs [12]byte
			binary.LittleEndian.PutUint32(attrs[:], 12)
			if r, _, _ := pHidDGetAttributes.Call(uintptr(h), uintptr(unsafe.Pointer(&attrs[0]))); r == 0 {
				return
			}
			vid, pid := binary.LittleEndian.Uint16(attrs[4:]), binary.LittleEndian.Uint16(attrs[6:])
			key := fmt.Sprintf("%04x:%04x", vid, pid)
			model, ok := padModels[key]
			if !ok {
				return
			}
			var prep uintptr
			if r, _, _ := pHidDGetPreparsedData.Call(uintptr(h), uintptr(unsafe.Pointer(&prep))); r == 0 {
				return
			}
			defer pHidDFreePreparsedData.Call(prep)
			var caps [64]byte
			if r, _, _ := pHidPGetCaps.Call(prep, uintptr(unsafe.Pointer(&caps[0]))); uint32(r) != 0x00110000 {
				return
			}
			usage, page := binary.LittleEndian.Uint16(caps[0:]), binary.LittleEndian.Uint16(caps[2:])
			// Seule la collection « manette » (page 1, usage 5) envoie les touches.
			if page != 1 || usage != 5 {
				return
			}
			conn := "usb"
			if strings.Contains(lower, bluetoothHID) {
				conn = "bluetooth"
			}
			paddles := model.paddles
			if paddles == nil {
				paddles = []string{}
			}
			out = append(out, padDevice{path, vid, pid, key, model.name, model.layout, model.parser, paddles, conn, int(binary.LittleEndian.Uint16(caps[4:]))})
		}()
	}
	return out
}

// Ouvre une manette pour lire ses rapports. exclusive : personne d'autre (jeu, Steam) ne peut l'ouvrir.
func openPad(path string, exclusive bool) (windows.Handle, string) {
	share := uint32(windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE)
	if exclusive {
		share = 0
	}
	access := uint32(windows.GENERIC_READ | windows.GENERIC_WRITE)
	h, err := openDevice(path, access, share, windows.FILE_FLAG_OVERLAPPED)
	if err != nil {
		switch {
		case errors.Is(err, windows.ERROR_SHARING_VIOLATION):
			return 0, "busy"
		case errors.Is(err, windows.ERROR_ACCESS_DENIED):
			return 0, "denied"
		}
		if exclusive { // code flou : si l'ouverture partagée passe, un autre programme tient la manette
			if s, err2 := openDevice(path, access, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, windows.FILE_FLAG_OVERLAPPED); err2 == nil {
				windows.CloseHandle(s)
				return 0, "busy"
			}
		}
		return 0, "open"
	}
	pHidDSetNumInputBuffers.Call(uintptr(h), 4) // file courte : jamais de vieux rapports en retard
	return h, ""
}

type reportReader struct {
	h       windows.Handle
	buf     []byte
	ov      *windows.Overlapped
	pending bool
}

func newReportReader(h windows.Handle, length int) (*reportReader, error) {
	ev, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return nil, err
	}
	if length < 64 {
		length = 64
	}
	return &reportReader{h: h, buf: make([]byte, length), ov: &windows.Overlapped{HEvent: ev}}, nil
}

// Octets lus, 0 si rien reçu à temps, -1 si la manette est partie.
func (r *reportReader) read(timeoutMs uint32) int {
	if !r.pending {
		ev := r.ov.HEvent
		*r.ov = windows.Overlapped{HEvent: ev}
		var n uint32
		err := windows.ReadFile(r.h, r.buf, &n, r.ov)
		if err == nil {
			return r.finish()
		}
		if !errors.Is(err, windows.ERROR_IO_PENDING) {
			return -1
		}
		r.pending = true
	}
	w, _ := windows.WaitForSingleObject(r.ov.HEvent, timeoutMs)
	if w == uint32(windows.WAIT_TIMEOUT) {
		return 0
	}
	if w != windows.WAIT_OBJECT_0 {
		return -1
	}
	r.pending = false
	return r.finish()
}

func (r *reportReader) finish() int {
	var n uint32
	if windows.GetOverlappedResult(r.h, r.ov, &n, false) != nil {
		return -1
	}
	return int(n)
}

func (r *reportReader) close() {
	if r.pending {
		windows.CancelIoEx(r.h, r.ov)
		var n uint32
		windows.GetOverlappedResult(r.h, r.ov, &n, true)
		r.pending = false
	}
	windows.CloseHandle(r.ov.HEvent)
}

// Contrôle d'un périphérique en I/O overlapped, avec délai.
func ioctl(h windows.Handle, code uint32, input []byte, timeoutMs uint32) (bool, error) {
	ev, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(ev)
	ov := &windows.Overlapped{HEvent: ev}
	var n uint32
	var in *byte
	if len(input) > 0 {
		in = &input[0]
	}
	err = windows.DeviceIoControl(h, code, in, uint32(len(input)), nil, 0, &n, ov)
	if err != nil {
		if !errors.Is(err, windows.ERROR_IO_PENDING) {
			return false, err
		}
		if w, _ := windows.WaitForSingleObject(ev, timeoutMs); w != windows.WAIT_OBJECT_0 {
			windows.CancelIoEx(h, ov)
			windows.GetOverlappedResult(h, ov, &n, true)
			return false, fmt.Errorf("timeout")
		}
	}
	if err := windows.GetOverlappedResult(h, ov, &n, false); err != nil {
		return false, err
	}
	return true, nil
}

// ---------- rapports ----------

type padState struct {
	Key      string `json:"key,omitempty"`
	Mask     uint32 `json:"mask"`
	LX       int    `json:"lx"`
	LY       int    `json:"ly"`
	RX       int    `json:"rx"`
	RY       int    `json:"ry"`
	L2       int    `json:"l2"`
	R2       int    `json:"r2"`
	Battery  *int   `json:"battery"`
	Charging *bool  `json:"charging"`
}

type padPress struct {
	Mask uint32 `json:"mask"`
	LX   int    `json:"lx"`
	LY   int    `json:"ly"`
	RX   int    `json:"rx"`
	RY   int    `json:"ry"`
	At   int64  `json:"at"`
}

var hatDirs = [][]string{{"up"}, {"up", "right"}, {"right"}, {"down", "right"}, {"down"}, {"down", "left"}, {"left"}, {"up", "left"}}

func hatMask(hat byte) uint32 {
	if int(hat) >= len(hatDirs) {
		return 0
	}
	return padMaskOf(hatDirs[hat])
}

func faceAndShoulders(b0, b1 byte) uint32 {
	m := hatMask(b0 & 0x0f)
	pairs := []struct {
		b   byte
		bit byte
		id  string
	}{{b0, 0x10, "square"}, {b0, 0x20, "cross"}, {b0, 0x40, "circle"}, {b0, 0x80, "triangle"},
		{b1, 0x01, "l1"}, {b1, 0x02, "r1"}, {b1, 0x04, "l2"}, {b1, 0x08, "r2"}, {b1, 0x10, "share"}, {b1, 0x20, "options"}, {b1, 0x40, "l3"}, {b1, 0x80, "r3"}}
	for _, p := range pairs {
		if p.b&p.bit != 0 {
			m |= padBit(p.id)
		}
	}
	return m
}

func parseDs4(buf []byte, length int) *padState {
	var o int
	switch {
	case buf[0] == 0x01 && length >= 10:
		o = 1
	case buf[0] == 0x11 && length >= 12:
		o = 3
	default:
		return nil
	}
	mask := faceAndShoulders(buf[o+4], buf[o+5])
	if b2 := buf[o+6]; b2&0x01 != 0 {
		mask |= padBit("ps")
	}
	if buf[o+6]&0x02 != 0 {
		mask |= padBit("touchpad")
	}
	s := &padState{Mask: mask, LX: int(buf[o]), LY: int(buf[o+1]), RX: int(buf[o+2]), RY: int(buf[o+3]), L2: int(buf[o+7]), R2: int(buf[o+8])}
	if length >= o+30 {
		status := buf[o+29]
		charging := status&0x10 != 0
		k := 10
		if charging {
			k = 9
		}
		battery := int(math.Min(100, float64(int(status&0x0f)*k)))
		s.Battery, s.Charging = &battery, &charging
	}
	return s
}

func parseDualSense(buf []byte, length int) *padState {
	if buf[0] == 0x01 && length < 20 {
		return parseDs4(buf, length)
	}
	var o int
	switch {
	case buf[0] == 0x01:
		o = 1
	case buf[0] == 0x31 && length >= 12:
		o = 2
	default:
		return nil
	}
	if length < o+10 {
		return nil
	}
	mask := faceAndShoulders(buf[o+7], buf[o+8])
	b2 := buf[o+9]
	for bit, id := range map[byte]string{0x01: "ps", 0x02: "touchpad", 0x04: "mute", 0x10: "fnl", 0x20: "fnr", 0x40: "pl", 0x80: "pr"} {
		if b2&bit != 0 {
			mask |= padBit(id)
		}
	}
	s := &padState{Mask: mask, LX: int(buf[o]), LY: int(buf[o+1]), RX: int(buf[o+2]), RY: int(buf[o+3]), L2: int(buf[o+4]), R2: int(buf[o+5])}
	if length >= o+53 {
		status := buf[o+52]
		battery := int(math.Min(100, float64(int(status&0x0f)*10)))
		charging := status>>4 == 1
		s.Battery, s.Charging = &battery, &charging
	}
	return s
}

func parseReport(parser string, buf []byte, length int) *padState {
	if length <= 0 || length > len(buf) {
		return nil
	}
	if parser == "dualsense" {
		return parseDualSense(buf, length)
	}
	return parseDs4(buf, length)
}

// Coupe les touches choisies : bits à zéro, gâchettes à zéro.
func applyPadMask(s padState, disabled uint32) padState {
	s.Mask &^= disabled
	if disabled&padBit("l2") != 0 {
		s.L2 = 0
	}
	if disabled&padBit("r2") != 0 {
		s.R2 = 0
	}
	return s
}

var xusbBits = []struct {
	id  string
	bit uint16
}{{"up", 0x0001}, {"down", 0x0002}, {"left", 0x0004}, {"right", 0x0008}, {"options", 0x0010}, {"share", 0x0020}, {"touchpad", 0x0020},
	{"l3", 0x0040}, {"r3", 0x0080}, {"l1", 0x0100}, {"r1", 0x0200}, {"ps", 0x0400}, {"cross", 0x1000}, {"circle", 0x2000}, {"square", 0x4000}, {"triangle", 0x8000}}

// 0..255 (128 au centre) vers -32768..32767 ; vertical inversé (haut = positif chez Xbox).
func xAxis(v int) int16 {
	return int16(math.Max(-32768, math.Min(32767, math.Round(float64(v)/255*65535-32768))))
}

func xusbReport(s padState, out []byte) {
	var b uint16
	for _, x := range xusbBits {
		if s.Mask&padBit(x.id) != 0 {
			b |= x.bit
		}
	}
	binary.LittleEndian.PutUint16(out[0:], b)
	out[2], out[3] = byte(s.L2), byte(s.R2)
	binary.LittleEndian.PutUint16(out[4:], uint16(xAxis(s.LX)))
	binary.LittleEndian.PutUint16(out[6:], uint16(xAxis(255-s.LY)))
	binary.LittleEndian.PutUint16(out[8:], uint16(xAxis(s.RX)))
	binary.LittleEndian.PutUint16(out[10:], uint16(xAxis(255-s.RY)))
}

var ds4Buttons = []struct {
	id  string
	bit uint16
}{{"square", 1 << 4}, {"cross", 1 << 5}, {"circle", 1 << 6}, {"triangle", 1 << 7}, {"l1", 1 << 8}, {"r1", 1 << 9}, {"l2", 1 << 10}, {"r2", 1 << 11},
	{"share", 1 << 12}, {"options", 1 << 13}, {"l3", 1 << 14}, {"r3", 1 << 15}}

func hatFrom(mask uint32) uint16 {
	up, down := mask&padBit("up") != 0, mask&padBit("down") != 0
	left, right := mask&padBit("left") != 0, mask&padBit("right") != 0
	switch {
	case up && right:
		return 1
	case down && right:
		return 3
	case down && left:
		return 5
	case up && left:
		return 7
	case up:
		return 0
	case right:
		return 2
	case down:
		return 4
	case left:
		return 6
	}
	return 8
}

func ds4Report(s padState, out []byte) {
	b := hatFrom(s.Mask)
	for _, x := range ds4Buttons {
		if s.Mask&padBit(x.id) != 0 {
			b |= x.bit
		}
	}
	var special byte
	if s.Mask&padBit("ps") != 0 {
		special |= 1
	}
	if s.Mask&padBit("touchpad") != 0 {
		special |= 2
	}
	out[0], out[1], out[2], out[3] = byte(s.LX), byte(s.LY), byte(s.RX), byte(s.RY)
	binary.LittleEndian.PutUint16(out[4:], b)
	out[6], out[7], out[8], out[9] = special, byte(s.L2), byte(s.R2), 0
}

// ---------- manette virtuelle (ViGEmBus, protocole de ViGEmClient, MIT) ----------

func vigemCtl(fn uint32) uint32 { return (0x2a << 16) | (0x2 << 14) | (fn << 2) }

var (
	ioctlPlugin    = vigemCtl(0x801)
	ioctlUnplug    = vigemCtl(0x802)
	ioctlCheckVer  = vigemCtl(0x803)
	ioctlWaitReady = vigemCtl(0x804)
	ioctlXusb      = vigemCtl(0x801 + 0x201)
	ioctlDs4       = vigemCtl(0x801 + 0x202)
)

type vigemTarget struct {
	typ, vid, pid uint32
	submit        uint32
	reportSize    int
}

var vigemTargets = map[string]vigemTarget{
	"xbox": {0, 0x045e, 0x028e, ioctlXusb, 12},
	"ps":   {2, 0x054c, 0x05c4, ioctlDs4, 10},
}

func vigemBusPath() string {
	if p := interfacePaths(&guidViGEmBus); len(p) > 0 {
		return p[0]
	}
	return ""
}

type virtualPad struct {
	bus    windows.Handle
	serial uint32
	target vigemTarget
	submit []byte
}

func (v *virtualPad) connect() error {
	path := vigemBusPath()
	if path == "" {
		return fmt.Errorf("Le pilote ViGEmBus n'est pas installé.")
	}
	h, err := openDevice(path, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, windows.FILE_FLAG_OVERLAPPED)
	if err != nil {
		return fmt.Errorf("Le pilote ViGEmBus refuse l'accès.")
	}
	ver := make([]byte, 8)
	binary.LittleEndian.PutUint32(ver[0:], 8)
	binary.LittleEndian.PutUint32(ver[4:], 1)
	if ok, _ := ioctl(h, ioctlCheckVer, ver, 4000); !ok {
		windows.CloseHandle(h)
		return fmt.Errorf("Version de ViGEmBus trop ancienne : mets-le à jour.")
	}
	v.bus = h
	return nil
}

func (v *virtualPad) plug(kind string) error {
	t, ok := vigemTargets[kind]
	if !ok {
		return fmt.Errorf("Manette virtuelle inconnue : %s", kind)
	}
	if v.bus == 0 {
		if err := v.connect(); err != nil {
			return err
		}
	}
	for serial := uint32(1); serial <= 16; serial++ {
		plugin := make([]byte, 16)
		binary.LittleEndian.PutUint32(plugin[0:], 16)
		binary.LittleEndian.PutUint32(plugin[4:], serial)
		binary.LittleEndian.PutUint32(plugin[8:], t.typ)
		binary.LittleEndian.PutUint16(plugin[12:], uint16(t.vid))
		binary.LittleEndian.PutUint16(plugin[14:], uint16(t.pid))
		if ok, _ := ioctl(v.bus, ioctlPlugin, plugin, 4000); !ok {
			continue // numéro déjà pris
		}
		ready := make([]byte, 8)
		binary.LittleEndian.PutUint32(ready[0:], 8)
		binary.LittleEndian.PutUint32(ready[4:], serial)
		// Anciens pilotes (< 1.17) : pas d'attente possible, la manette est quand même là.
		if ok, err := ioctl(v.bus, ioctlWaitReady, ready, 4000); !ok && !errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			v.unplugSerial(serial)
			return fmt.Errorf("La manette virtuelle ne répond pas.")
		}
		v.serial, v.target = serial, t
		size := 8 + t.reportSize
		if t.reportSize%4 != 0 {
			size += 4 - t.reportSize%4
		}
		v.submit = make([]byte, size)
		binary.LittleEndian.PutUint32(v.submit[0:], uint32(size))
		binary.LittleEndian.PutUint32(v.submit[4:], serial)
		return nil
	}
	return fmt.Errorf("Plus de place pour une manette virtuelle.")
}

func (v *virtualPad) send(report []byte) bool {
	if v.serial == 0 {
		return false
	}
	copy(v.submit[8:], report[:v.target.reportSize])
	ok, _ := ioctl(v.bus, v.target.submit, v.submit, 500)
	return ok
}

func (v *virtualPad) unplugSerial(serial uint32) {
	b := make([]byte, 8)
	binary.LittleEndian.PutUint32(b[0:], 8)
	binary.LittleEndian.PutUint32(b[4:], serial)
	ioctl(v.bus, ioctlUnplug, b, 4000)
}

func (v *virtualPad) close() {
	if v.bus != 0 && v.serial != 0 {
		v.unplugSerial(v.serial)
	}
	if v.bus != 0 {
		windows.CloseHandle(v.bus)
	}
	v.bus, v.serial = 0, 0
}

type busState struct {
	Installed bool   `json:"installed"`
	OK        bool   `json:"ok"`
	Error     string `json:"error,omitempty"`
}

// Vérification sans rien brancher : pilote présent et version acceptée.
func checkBus() busState {
	if vigemBusPath() == "" {
		return busState{}
	}
	v := &virtualPad{}
	defer v.close()
	if err := v.connect(); err != nil {
		return busState{Installed: true, Error: err.Error()}
	}
	return busState{Installed: true, OK: true}
}

// ---------- fil de lecture ----------

var padErrors = map[string]string{
	"busy":    "Un autre programme tient déjà ta manette (le jeu ou Steam). Ferme-les, le filtre se lancera tout seul. Pour que ça marche même jeu ouvert : installe HidHide.",
	"denied":  "Windows refuse l'accès à la manette.",
	"gone":    "La manette a été débranchée : le filtre reprendra quand elle reviendra.",
	"virtual": "La manette virtuelle n'a pas pu être branchée.",
	"bus":     "Il manque le pilote ViGEmBus (celui de DS4Windows) pour créer la manette virtuelle.",
	"xinput":  "Une manette Xbox ne peut pas être filtrée sans pilote : coupe la palette dans l'appli Accessoires Xbox (elle s'en souvient toute seule).",
	"open":    "La manette n'a pas pu être ouverte.",
	"crash":   "Le filtre s'est arrêté sur une erreur.",
}

type workerConfig struct {
	path, parser string
	inputLength  int
	exclusive    bool
	output       string // "" : simple lecture
}

type padWorker struct {
	config   workerConfig
	stop     atomic.Bool
	disabled atomic.Uint32
	watch    atomic.Bool
	counters [32]atomic.Int32
	done     chan struct{}
}

type workerEvent struct {
	kind   string // ready, state, press, error
	code   string
	detail string
	state  padState
	press  padPress
}

func padAxisChanged(a *padState, b padState) bool {
	if a == nil || a.Mask != b.Mask {
		return true
	}
	if (a.Battery == nil) != (b.Battery == nil) || (a.Battery != nil && *a.Battery != *b.Battery) {
		return true
	}
	d := func(x, y int) bool { return x-y > 2 || y-x > 2 }
	return d(a.LX, b.LX) || d(a.LY, b.LY) || d(a.RX, b.RX) || d(a.RY, b.RY) || d(a.L2, b.L2) || d(a.R2, b.R2)
}

func (w *padWorker) run(events func(workerEvent)) {
	defer close(w.done)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	th, _, _ := pGetCurrentThread.Call()
	pSetThreadPriority.Call(th, 2) // THREAD_PRIORITY_HIGHEST : une entrée n'attend jamais
	defer func() {
		if r := recover(); r != nil {
			events(workerEvent{kind: "error", code: "crash", detail: fmt.Sprint(r)})
		}
	}()
	h, code := openPad(w.config.path, w.config.exclusive)
	if code != "" {
		events(workerEvent{kind: "error", code: code})
		return
	}
	defer windows.CloseHandle(h)
	reader, err := newReportReader(h, w.config.inputLength)
	if err != nil {
		events(workerEvent{kind: "error", code: "open", detail: err.Error()})
		return
	}
	defer reader.close()
	var virtual *virtualPad
	if w.config.output != "" {
		virtual = &virtualPad{}
		if err := virtual.plug(w.config.output); err != nil {
			virtual.close()
			events(workerEvent{kind: "error", code: "virtual", detail: err.Error()})
			return
		}
		defer virtual.close()
	}
	events(workerEvent{kind: "ready"})
	packed := make([]byte, 12)
	var previous uint32
	var posted *padState
	var latest *padState
	lastPost := time.Time{}
	for !w.stop.Load() {
		n := reader.read(50)
		if n < 0 {
			events(workerEvent{kind: "error", code: "gone"})
			return
		}
		if n > 0 {
			if s := parseReport(w.config.parser, reader.buf, n); s != nil {
				rising := s.Mask &^ previous
				if rising != 0 {
					for i := 0; i < len(padIDs); i++ {
						if rising&(1<<uint(i)) != 0 {
							w.counters[i].Add(1)
						}
					}
					// Chaque appui part tout de suite avec la position des sticks (testeur de flips).
					if w.watch.Load() {
						events(workerEvent{kind: "press", press: padPress{rising, s.LX, s.LY, s.RX, s.RY, time.Now().UnixMilli()}})
					}
				}
				previous = s.Mask
				if virtual != nil {
					out := applyPadMask(*s, w.disabled.Load())
					if w.config.output == "ps" {
						ds4Report(out, packed)
					} else {
						xusbReport(out, packed)
					}
					virtual.send(packed)
				}
				latest = s
			}
		}
		if latest != nil && w.watch.Load() && time.Since(lastPost) >= 16*time.Millisecond && padAxisChanged(posted, *latest) {
			cp := *latest
			posted = &cp
			lastPost = time.Now()
			events(workerEvent{kind: "state", state: cp})
		}
	}
}

// ---------- service ----------

var xinputToID = map[string]string{"a": "cross", "b": "circle", "x": "square", "y": "triangle", "lb": "l1", "rb": "r1", "back": "share", "start": "options", "ls": "l3", "rs": "r3", "up": "up", "down": "down", "left": "left", "right": "right"}

type padFilterState struct {
	Running bool    `json:"running"`
	Mode    *string `json:"mode"`
	Error   *string `json:"error"`
}

type PadService struct {
	mu          sync.Mutex
	pads        []padDevice
	xinput      bool
	bus         busState
	watching    bool
	hudWatch    bool // HUD entrées en mode manette : lecture simple, jamais exclusive
	cloaked     bool // une manette est branchée mais HidHide la cache à Prisme
	wanted      bool
	output      string
	disabled    uint32
	worker      *padWorker
	filterState padFilterState
	lastRetry   time.Time
	tasks       chan func()

	// fil de l'interface
	xinputTimer  uintptr
	xinputPrev   uint32
	xinputCounts [32]int

	onState  func(padState)
	onPress  func(padPress)
	onStatus func()
	hidhide  func() bool
}

func newPadService(onState func(padState), onPress func(padPress), onStatus func(), hidhide func() bool) *PadService {
	p := &PadService{output: "xbox", onState: onState, onPress: onPress, onStatus: onStatus, hidhide: hidhide, tasks: make(chan func(), 64), pads: []padDevice{}}
	go func() {
		for task := range p.tasks {
			func() {
				defer func() {
					if r := recover(); r != nil {
						p.mu.Lock()
						msg := fmt.Sprint(r)
						p.filterState = padFilterState{Error: &msg}
						p.mu.Unlock()
					}
				}()
				task()
			}()
			ui.post(p.onStatus)
		}
	}()
	return p
}

func strp(s string) *string { return &s }

func (p *PadService) status() map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	var pad any
	if len(p.pads) > 0 {
		d := p.pads[0]
		pad = map[string]any{"key": d.Key, "name": d.Name, "layout": d.Layout, "connection": d.Connection, "paddles": d.Paddles}
	}
	return map[string]any{
		"pad":     pad,
		"xinput":  len(p.pads) == 0 && p.xinput,
		"cloaked": len(p.pads) == 0 && !p.xinput && p.cloaked,
		"bus":     p.bus,
		"hidhide": p.hidhide(),
		"filter":  map[string]any{"running": p.filterState.Running, "mode": p.filterState.Mode, "error": p.filterState.Error, "wanted": p.wanted, "output": p.output},
	}
}

func (p *PadService) filterRunning() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.filterState.Running
}

// Met une tâche dans la file (une à la fois) ; done (facultatif) est rappelé sur le fil de l'interface.
func (p *PadService) queue(task func(), done func()) {
	select {
	case p.tasks <- func() {
		task()
		if done != nil {
			ui.post(done)
		}
	}:
	default: // file pleine (ne devrait pas arriver) : on répond quand même
		if done != nil {
			done()
		}
	}
}

// Relit les manettes branchées et le pilote (lecture seule), puis remet le bon fil en route.
func (p *PadService) refresh(done func()) {
	p.queue(func() {
		pads := listPads()
		xin := len(pads) == 0 && readXInput() != nil
		cloaked := padsCloaked.Load() > 0
		p.mu.Lock()
		p.cloaked = cloaked
		installed := p.bus.Installed
		p.mu.Unlock()
		var bus busState
		if vigemBusPath() != "" {
			if installed {
				p.mu.Lock()
				bus = p.bus
				p.mu.Unlock()
			} else {
				bus = checkBus()
			}
		}
		p.mu.Lock()
		p.pads, p.xinput, p.bus = pads, xin, bus
		p.mu.Unlock()
		p.sync()
	}, done)
}

func (p *PadService) setWatching(on bool, done func()) {
	p.mu.Lock()
	p.watching = on
	if p.worker != nil {
		p.worker.watch.Store(on || p.hudWatch)
	}
	p.mu.Unlock()
	p.queue(p.sync, done)
}

// L'overlay manette a besoin des entrées (même fil que la page Manette, en simple lecture).
func (p *PadService) setHudWatch(on bool) {
	p.mu.Lock()
	changed := on != p.hudWatch
	p.hudWatch = on
	if p.worker != nil {
		p.worker.watch.Store(on || p.watching)
	}
	p.mu.Unlock()
	if changed {
		p.queue(p.sync, nil)
	}
}

// Manette vue (HID ou XInput) et sa disposition, pour l'overlay.
func (p *PadService) connected() (ok bool, layout string, paddles []string, cloaked bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.pads) > 0 {
		return true, p.pads[0].Layout, p.pads[0].Paddles, false
	}
	return p.xinput, "xbox", nil, !p.xinput && p.cloaked
}

// Masque des touches coupées : pris en compte au rapport suivant, sans redémarrer.
func (p *PadService) setDisabled(ids []string) {
	mask := padMaskOf(ids)
	p.mu.Lock()
	p.disabled = mask
	if p.worker != nil {
		p.worker.disabled.Store(mask)
	}
	p.mu.Unlock()
}

func (p *PadService) setFilter(wanted bool, output string, done func()) {
	p.mu.Lock()
	changed := wanted != p.wanted || output != p.output
	p.wanted, p.output = wanted, output
	if !wanted {
		p.filterState = padFilterState{}
	}
	if changed {
		p.lastRetry = time.Time{}
	}
	p.mu.Unlock()
	if changed {
		p.queue(p.sync, done)
	} else if done != nil {
		done()
	}
}

// Régulier quand la page est ouverte ou le filtre voulu : suit les branchements, retente le filtre.
func (p *PadService) poll() {
	p.mu.Lock()
	active := p.watching || p.wanted || p.hudWatch
	p.mu.Unlock()
	if !active {
		return
	}
	p.queue(func() {
		pads := listPads()
		xin := len(pads) == 0 && readXInput() != nil
		cloaked := padsCloaked.Load() > 0
		p.mu.Lock()
		before := padPaths(p.pads)
		changed := before != padPaths(pads) || xin != p.xinput || cloaked != p.cloaked
		p.pads, p.xinput, p.cloaked = pads, xin, cloaked
		retry := p.wanted && !p.filterState.Running && time.Since(p.lastRetry) >= 4*time.Second
		needBus := !p.bus.OK
		p.mu.Unlock()
		if !changed && !retry {
			return
		}
		if needBus && vigemBusPath() != "" {
			b := checkBus()
			p.mu.Lock()
			p.bus = b
			p.mu.Unlock()
		}
		p.sync()
	}, nil)
}

func padPaths(list []padDevice) string {
	parts := make([]string, len(list))
	for i, d := range list {
		parts[i] = d.Path
	}
	return strings.Join(parts, "|")
}

func (p *PadService) counters() []int {
	p.mu.Lock()
	w := p.worker
	p.mu.Unlock()
	out := make([]int, len(padIDs))
	for i := range out {
		if w != nil {
			out[i] = int(w.counters[i].Load())
		} else {
			out[i] = p.xinputCounts[i]
		}
	}
	return out
}

func (p *PadService) stopAll() {
	p.mu.Lock()
	p.wanted, p.watching = false, false
	w := p.worker
	p.worker = nil
	p.mu.Unlock()
	p.stopXinput()
	if w != nil {
		w.stop.Store(true)
		select { // la manette virtuelle se débranche avant que Prisme ne quitte
		case <-w.done:
		case <-time.After(600 * time.Millisecond):
		}
	}
}

// Ce qui doit tourner : filtre (qui sert aussi à l'affichage), simple lecture, ou rien. File de tâches uniquement.
func (p *PadService) sync() {
	p.mu.Lock()
	var pad *padDevice
	if len(p.pads) > 0 {
		d := p.pads[0]
		pad = &d
	}
	wanted, output, watching, xin, busOK := p.wanted, p.output, p.watching || p.hudWatch, p.xinput, p.bus.OK
	current := p.worker
	p.mu.Unlock()

	if pad == nil {
		p.stopWorker()
		p.mu.Lock()
		if wanted {
			p.filterState = padFilterState{}
			if xin {
				p.filterState.Error = strp(padErrors["xinput"])
			}
		}
		p.mu.Unlock()
		if watching && xin {
			ui.post(p.startXinput)
		} else {
			ui.post(p.stopXinput)
		}
		return
	}
	ui.post(p.stopXinput)

	if wanted && !busOK {
		p.mu.Lock()
		p.filterState = padFilterState{Error: strp(padErrors["bus"])}
		p.mu.Unlock()
	} else if wanted {
		if current != nil && current.config.output != "" && current.config.path == pad.Path && current.config.output == output {
			return
		}
		p.mu.Lock()
		p.lastRetry = time.Now()
		p.mu.Unlock()
		p.stopWorker()
		// D'abord seul sur la manette (le jeu ne la voit plus) ; sinon via HidHide s'il est installé.
		started := p.startWorker(*pad, true, output)
		if started == "" {
			p.mu.Lock()
			p.filterState = padFilterState{Running: true, Mode: strp("exclusif")}
			p.mu.Unlock()
			return
		}
		if started == "busy" && p.hidhide() {
			if p.startWorker(*pad, false, output) == "" {
				p.mu.Lock()
				p.filterState = padFilterState{Running: true, Mode: strp("hidhide")}
				p.mu.Unlock()
				return
			}
		}
		msg, ok := padErrors[started]
		if !ok {
			msg = padErrors["open"]
		}
		p.mu.Lock()
		p.filterState = padFilterState{Error: &msg}
		p.mu.Unlock()
	}

	if watching {
		p.mu.Lock()
		cur := p.worker
		p.mu.Unlock()
		if cur != nil && cur.config.path == pad.Path && cur.config.output == "" {
			return
		}
		p.stopWorker()
		p.startWorker(*pad, false, "")
	} else {
		p.stopWorker()
	}
}

// Démarre le fil ; "" quand il lit, sinon le code d'erreur ('busy', 'gone'…).
func (p *PadService) startWorker(pad padDevice, exclusive bool, output string) string {
	p.mu.Lock()
	w := &padWorker{config: workerConfig{pad.Path, pad.Parser, pad.InputLength, exclusive, output}, done: make(chan struct{})}
	w.disabled.Store(p.disabled)
	w.watch.Store(p.watching || p.hudWatch)
	p.mu.Unlock()
	result := make(chan string, 1)
	var settled atomic.Bool
	settle := func(code string) {
		if settled.CompareAndSwap(false, true) {
			result <- code
		}
	}
	key := pad.Key
	go func() {
		w.run(func(ev workerEvent) {
			switch ev.kind {
			case "ready":
				p.mu.Lock()
				p.worker = w
				p.mu.Unlock()
				settle("")
			case "state":
				st := ev.state
				st.Key = key
				ui.post(func() {
					p.mu.Lock()
					mine := p.worker == w
					p.mu.Unlock()
					if mine {
						p.onState(st)
					}
				})
			case "press":
				press := ev.press
				ui.post(func() {
					p.mu.Lock()
					mine := p.worker == w
					p.mu.Unlock()
					if mine {
						p.onPress(press)
					}
				})
			case "error":
				settle(ev.code)
				p.mu.Lock()
				if p.worker == w && output != "" {
					msg, ok := padErrors[ev.code]
					if !ok {
						msg = ev.detail
						if msg == "" {
							msg = padErrors["crash"]
						}
					}
					p.filterState = padFilterState{Error: &msg}
					p.worker = nil
					p.mu.Unlock()
					ui.post(p.onStatus)
					return
				}
				p.mu.Unlock()
			}
		})
		settle("crash")
		p.mu.Lock()
		if p.worker == w {
			p.worker = nil
			if output != "" {
				p.filterState.Running = false
			}
			p.mu.Unlock()
			ui.post(p.onStatus)
			return
		}
		p.mu.Unlock()
	}()
	return <-result
}

func (p *PadService) stopWorker() {
	p.mu.Lock()
	w := p.worker
	p.worker = nil
	p.mu.Unlock()
	if w == nil {
		return
	}
	w.stop.Store(true)
	select {
	case <-w.done:
	case <-time.After(400 * time.Millisecond):
	}
}

// Manette Xbox : simple affichage via XInput (fil de l'interface).
func (p *PadService) startXinput() {
	if p.xinputTimer != 0 {
		return
	}
	p.xinputTimer = ui.every(16, func() {
		pad := readXInput()
		if pad == nil {
			return
		}
		var mask uint32
		for name, id := range xinputToID {
			if pad.Buttons[name] {
				mask |= padBit(id)
			}
		}
		if pad.LT > 0.5 {
			mask |= padBit("l2")
		}
		if pad.RT > 0.5 {
			mask |= padBit("r2")
		}
		rising := mask &^ p.xinputPrev
		for i := range padIDs {
			if rising&(1<<uint(i)) != 0 {
				p.xinputCounts[i]++
			}
		}
		p.xinputPrev = mask
		toByte := func(v float64) int { return int(math.Round((v + 1) * 127.5)) }
		if rising != 0 {
			p.onPress(padPress{rising, toByte(pad.LX), 255 - toByte(pad.LY), toByte(pad.RX), 255 - toByte(pad.RY), time.Now().UnixMilli()})
		}
		p.onState(padState{Key: "xinput", Mask: mask, LX: toByte(pad.LX), LY: 255 - toByte(pad.LY), RX: toByte(pad.RX), RY: 255 - toByte(pad.RY),
			L2: int(math.Round(pad.LT * 255)), R2: int(math.Round(pad.RT * 255))})
	})
}

func (p *PadService) stopXinput() {
	ui.cancel(p.xinputTimer)
	p.xinputTimer = 0
}
