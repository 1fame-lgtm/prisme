//go:build windows

package main

// Touches et manette pour le HUD « Entrées » (repris de lib/input.js) : lues ~60 fois par seconde,
// seulement quand ce HUD est affiché. Rien n'est enregistré : seules les touches choisies sont regardées.

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	xinputDLL       = windows.NewLazySystemDLL("xinput1_4.dll")
	pXInputGetState = xinputDLL.NewProc("XInputGetState")
)

var xinputButtons = []struct {
	id   string
	mask uint16
}{
	{"up", 0x0001}, {"down", 0x0002}, {"left", 0x0004}, {"right", 0x0008}, {"start", 0x0010}, {"back", 0x0020},
	{"ls", 0x0040}, {"rs", 0x0080}, {"lb", 0x0100}, {"rb", 0x0200}, {"a", 0x1000}, {"b", 0x2000}, {"x", 0x4000}, {"y", 0x8000},
}

// Sticks et gâchettes arrondis : pas d'envoi pour un tremblement.
func analogStep(v float64) float64 { return math.Round(v*20) / 20 }

type padInput struct {
	Slot    int             `json:"slot"`
	Buttons map[string]bool `json:"buttons"`
	LT      float64         `json:"lt"`
	RT      float64         `json:"rt"`
	LX      float64         `json:"lx"`
	LY      float64         `json:"ly"`
	RX      float64         `json:"rx"`
	RY      float64         `json:"ry"`
}

func readXInput() *padInput {
	if pXInputGetState.Find() != nil {
		return nil
	}
	var state [16]byte
	for i := 0; i < 4; i++ {
		if r, _, _ := pXInputGetState.Call(uintptr(i), uintptr(unsafe.Pointer(&state[0]))); r != 0 {
			continue
		}
		buttons := binary.LittleEndian.Uint16(state[4:])
		p := &padInput{Slot: i, Buttons: map[string]bool{}}
		for _, b := range xinputButtons {
			p.Buttons[b.id] = buttons&b.mask != 0
		}
		s16 := func(o int) float64 { return float64(int16(binary.LittleEndian.Uint16(state[o:]))) / 32768 }
		p.LT = analogStep(float64(state[6]) / 255)
		p.RT = analogStep(float64(state[7]) / 255)
		p.LX, p.LY, p.RX, p.RY = analogStep(s16(8)), analogStep(s16(10)), analogStep(s16(12)), analogStep(s16(14))
		return p
	}
	return nil
}

type inputState struct {
	Mode string    `json:"mode"`
	Down []string  `json:"down,omitempty"`
	Pad  *padInput `json:"pad"`
}

type InputWatcher struct {
	timer    uintptr
	codes    []string
	mode     string
	last     string
	onChange func(inputState)
}

func newInputWatcher(onChange func(inputState)) *InputWatcher {
	return &InputWatcher{mode: "clavier", onChange: onChange}
}

func (w *InputWatcher) configure(mode string, keys []string) {
	w.mode = mode
	w.codes = w.codes[:0]
	for _, k := range keys {
		if isKnownKey(k) {
			w.codes = append(w.codes, k)
		}
	}
	w.last = ""
}

func (w *InputWatcher) start() {
	if w.timer == 0 {
		w.timer = ui.every(16, w.poll)
	}
}

func (w *InputWatcher) stop() {
	ui.cancel(w.timer)
	w.timer = 0
}

func (w *InputWatcher) poll() {
	var st inputState
	if w.mode == "manette" {
		st = inputState{Mode: "manette", Pad: readXInput()}
	} else {
		down := []string{}
		for _, code := range w.codes {
			if r, _, _ := pGetAsyncKeyState.Call(uintptr(hudKeys[code].VK)); r&0x8000 != 0 {
				down = append(down, code)
			}
		}
		st = inputState{Mode: "clavier", Down: down}
	}
	b, _ := json.Marshal(st)
	if string(b) == w.last {
		return
	}
	w.last = string(b)
	w.onChange(st)
}

// État vide (HUD qui s'ouvre) au même format.
func (w *InputWatcher) current() inputState {
	if w.mode == "manette" {
		return inputState{Mode: "manette", Pad: readXInput()}
	}
	return inputState{Mode: "clavier", Down: []string{}}
}
