package main

// Données et calculs partagés avec l'interface (src/shared/*.js) : préréglages de couleur, viseur,
// touches de manette, touches du HUD « Entrées », rampe gamma. Mêmes valeurs, même ordre.

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// ---------- préréglages de couleur ----------

type colorPreset struct {
	ID, Name, Hint string
	Values         map[string]any
}

var curveX = []float64{0, 0.25, 0.5, 0.75, 1}

func baseColor() map[string]any {
	return map[string]any{"brightness": 0.0, "contrast": 1.0, "gamma": 1.0, "red": 1.0, "green": 1.0, "blue": 1.0, "vibrance": 50.0, "hue": 0.0, "curve": []any{0.0, 0.25, 0.5, 0.75, 1.0}}
}

func withColor(patch map[string]any) map[string]any {
	out := baseColor()
	for k, v := range patch {
		out[k] = v
	}
	return out
}

var colorPresets = []colorPreset{
	{"neutre", "Neutre", "Les couleurs de Windows", withColor(nil)},
	{"eclat", "Éclat", "Plus vif, sans forcer", withColor(map[string]any{"vibrance": 68.0, "contrast": 1.04})},
	{"terrain", "Terrain net", "Contraste et lisibilité", withColor(map[string]any{"vibrance": 62.0, "contrast": 1.1, "gamma": 1.06, "curve": []any{0.0, 0.23, 0.5, 0.77, 1.0}})},
	{"ultra", "Ultra vif", "Couleurs à fond", withColor(map[string]any{"vibrance": 84.0, "contrast": 1.08, "brightness": 0.01})},
	{"doree", "Heure dorée", "Chaud et doux", withColor(map[string]any{"vibrance": 58.0, "red": 1.04, "blue": 0.9, "contrast": 1.03})},
	{"glacier", "Glacier", "Froid et propre", withColor(map[string]any{"vibrance": 60.0, "red": 0.95, "blue": 1.04, "contrast": 1.04})},
	{"nuit", "Nuit claire", "Voir dans les coins sombres", withColor(map[string]any{"gamma": 1.28, "brightness": 0.02, "vibrance": 56.0, "curve": []any{0.0, 0.3, 0.55, 0.78, 1.0}})},
}

func presetIDs() []string {
	out := make([]string, len(colorPresets))
	for i, p := range colorPresets {
		out[i] = p.ID
	}
	return out
}

func findPreset(id string) (colorPreset, bool) {
	for _, p := range colorPresets {
		if p.ID == id {
			return p, true
		}
	}
	return colorPreset{}, false
}

// ---------- viseur ----------

var crosshairStyles = []string{"croix", "point", "croix-point", "cercle", "cercle-point", "cercle-croix", "t", "x", "x-point", "losange", "carre", "chevron", "triangle", "crochets", "anneau"}

func crosshairDefault() map[string]any {
	return map[string]any{
		"style": "croix-point", "color": "#5dff9d", "opacity": 1.0, "size": 9.0, "gap": 4.0, "thickness": 2.0, "dot": 2.0,
		"ring": 11.0, "rotation": 0.0, "outline": 1.0, "outlineColor": "#000000", "outlineOpacity": 0.75, "offsetX": 0.0, "offsetY": 0.0,
	}
}

var crosshairLimits = []struct {
	key      string
	min, max float64
}{
	{"opacity", 0.1, 1}, {"size", 0, 40}, {"gap", 0, 30}, {"thickness", 0.5, 10}, {"dot", 0, 10}, {"ring", 2, 40},
	{"rotation", 0, 359}, {"outline", 0, 4}, {"outlineOpacity", 0, 1}, {"offsetX", -600, 600}, {"offsetY", -600, 600},
}

var hexColor = regexp.MustCompile(`(?i)^#[0-9a-f]{6}$`)

var codeFields = []string{"style", "color", "opacity", "size", "gap", "thickness", "dot", "ring", "rotation", "outline", "outlineColor", "outlineOpacity", "offsetX", "offsetY"}

func crosshairValid(c map[string]any) bool {
	if c == nil {
		return false
	}
	style, _ := c["style"].(string)
	if indexOf(crosshairStyles, style) < 0 {
		return false
	}
	col, _ := c["color"].(string)
	out, _ := c["outlineColor"].(string)
	if !hexColor.MatchString(col) || !hexColor.MatchString(out) {
		return false
	}
	for _, l := range crosshairLimits {
		v, ok := c[l.key].(float64)
		if !ok || math.IsNaN(v) || math.IsInf(v, 0) || v < l.min || v > l.max {
			return false
		}
	}
	return true
}

// Viseur décodé pour le dessin natif (pixels physiques).
type crosshairCfg struct {
	Style                                                       string
	Color, OutlineColor                                         [3]uint8
	Opacity, Size, Gap, Thickness, Dot, Ring, Rotation, Outline float64
	OutlineOpacity, OffsetX, OffsetY                            float64
}

func crosshairFrom(c map[string]any) crosshairCfg {
	f := func(k string) float64 { v, _ := c[k].(float64); return v }
	s, _ := c["style"].(string)
	col, _ := c["color"].(string)
	out, _ := c["outlineColor"].(string)
	return crosshairCfg{
		Style: s, Color: parseHex(col), OutlineColor: parseHex(out),
		Opacity: f("opacity"), Size: f("size"), Gap: f("gap"), Thickness: f("thickness"), Dot: f("dot"), Ring: f("ring"),
		Rotation: f("rotation"), Outline: f("outline"), OutlineOpacity: f("outlineOpacity"), OffsetX: f("offsetX"), OffsetY: f("offsetY"),
	}
}

func parseHex(s string) [3]uint8 {
	if len(s) != 7 {
		return [3]uint8{255, 255, 255}
	}
	n, err := strconv.ParseUint(s[1:], 16, 32)
	if err != nil {
		return [3]uint8{255, 255, 255}
	}
	return [3]uint8{uint8(n >> 16), uint8(n >> 8), uint8(n)}
}

// Taille du carré qu'il faut pour dessiner le viseur sans le couper (même formule que crosshair.js).
func crosshairExtent(c crosshairCfg) int {
	reach := math.Max(math.Max(c.Gap+c.Size, c.Ring+c.Gap*0.62+c.Ring*0.62), math.Max(c.Dot, c.Ring))
	return int(math.Ceil((reach+c.Thickness+c.Outline*2)*2 + 4))
}

// Nombre au format de JavaScript String(Math.round(v*100)/100).
func jsNum(v float64) string {
	r := math.Round(v*100) / 100
	if r == math.Trunc(r) {
		return strconv.FormatFloat(r, 'f', 0, 64)
	}
	return strconv.FormatFloat(r, 'f', -1, 64)
}

func crosshairEncode(c map[string]any) string {
	parts := make([]string, len(codeFields))
	for i, key := range codeFields {
		switch key {
		case "style":
			s, _ := c[key].(string)
			parts[i] = strconv.FormatInt(int64(indexOf(crosshairStyles, s)), 36)
		case "color", "outlineColor":
			s, _ := c[key].(string)
			parts[i] = strings.ToLower(strings.TrimPrefix(s, "#"))
		default:
			v, _ := c[key].(float64)
			parts[i] = jsNum(v)
		}
	}
	return "PR1-" + strings.Join(parts, "_")
}

func crosshairDecode(code string) (map[string]any, error) {
	text := strings.TrimSpace(code)
	if !strings.HasPrefix(strings.ToUpper(text), "PR1-") {
		return nil, fmt.Errorf("Ce n'est pas un code de viseur Prisme (il commence par PR1-).")
	}
	parts := strings.Split(text[4:], "_")
	if len(parts) != len(codeFields) {
		return nil, fmt.Errorf("Code de viseur incomplet.")
	}
	c := crosshairDefault()
	for i, key := range codeFields {
		raw := parts[i]
		switch key {
		case "style":
			n, err := strconv.ParseInt(raw, 36, 32)
			if err != nil || n < 0 || int(n) >= len(crosshairStyles) {
				c["style"] = nil
			} else {
				c["style"] = crosshairStyles[n]
			}
		case "color", "outlineColor":
			c[key] = "#" + strings.ToLower(raw)
		default:
			v, err := strconv.ParseFloat(raw, 64)
			if err != nil {
				v = math.NaN()
			}
			c[key] = v
		}
	}
	if !crosshairValid(c) {
		return nil, fmt.Errorf("Code de viseur invalide.")
	}
	return c, nil
}

// ---------- touches de manette ----------

// L'ordre donne le bit : ne jamais le changer (masques enregistrés dans les réglages).
var padIDs = []string{"cross", "circle", "square", "triangle", "l1", "r1", "l2", "r2", "share", "options", "l3", "r3", "ps", "touchpad", "up", "down", "left", "right", "mute", "fnl", "fnr", "pl", "pr"}
var padPaddles = []string{"p1", "p2", "p3", "p4"}

func padBit(id string) uint32 {
	i := indexOf(padIDs, id)
	if i < 0 {
		return 0
	}
	return 1 << uint(i)
}

func isPadButton(id string) bool { return indexOf(padIDs, id) >= 0 }

func padMaskOf(ids []string) uint32 {
	var m uint32
	for _, id := range ids {
		m |= padBit(id)
	}
	return m
}

func padIdsOf(mask uint32) []string {
	out := []string{}
	for i, id := range padIDs {
		if mask&(1<<uint(i)) != 0 {
			out = append(out, id)
		}
	}
	return out
}

// ---------- touches du HUD « Entrées » ----------

type keyDef struct {
	VK    int
	Label string
}

var hudKeys = func() map[string]keyDef {
	k := map[string]keyDef{
		"Space": {0x20, "Espace"}, "ShiftLeft": {0xa0, "Maj"}, "ShiftRight": {0xa1, "Maj D"}, "ControlLeft": {0xa2, "Ctrl"},
		"ControlRight": {0xa3, "Ctrl D"}, "AltLeft": {0xa4, "Alt"}, "Tab": {0x09, "Tab"}, "CapsLock": {0x14, "Verr. maj"},
		"Enter": {0x0d, "Entrée"}, "Backspace": {0x08, "Retour"}, "ArrowUp": {0x26, "Haut"}, "ArrowDown": {0x28, "Bas"},
		"ArrowLeft": {0x25, "Gauche"}, "ArrowRight": {0x27, "Droite"}, "Mouse0": {0x01, "Clic G"}, "Mouse1": {0x04, "Clic M"},
		"Mouse2": {0x02, "Clic D"}, "Mouse3": {0x05, "X1"}, "Mouse4": {0x06, "X2"},
	}
	for i := 0; i < 26; i++ {
		c := string(rune('A' + i))
		k["Key"+c] = keyDef{0x41 + i, c}
	}
	for i := 0; i < 10; i++ {
		k["Digit"+strconv.Itoa(i)] = keyDef{0x30 + i, strconv.Itoa(i)}
	}
	for i := 1; i <= 12; i++ {
		k["F"+strconv.Itoa(i)] = keyDef{0x6f + i, "F" + strconv.Itoa(i)}
	}
	return k
}()

func keyLabel(code string) string {
	if k, ok := hudKeys[code]; ok {
		return k.Label
	}
	return code
}

func isKnownKey(code string) bool { _, ok := hudKeys[code]; return ok }

// ---------- couleurs : rampe gamma, saturation ----------

const rampSize = 256

var luma = [3]float64{0.2126, 0.7152, 0.0722}

type colorParams struct {
	Brightness, Contrast, Gamma, Red, Green, Blue, Vibrance, Hue float64
	Curve                                                        [5]float64
}

func colorParamsFrom(m map[string]any) colorParams {
	f := func(k string, def float64) float64 {
		if v, ok := m[k].(float64); ok {
			return v
		}
		return def
	}
	p := colorParams{Brightness: f("brightness", 0), Contrast: f("contrast", 1), Gamma: f("gamma", 1), Red: f("red", 1), Green: f("green", 1), Blue: f("blue", 1), Vibrance: f("vibrance", 50), Hue: f("hue", 0)}
	copy(p.Curve[:], curveX)
	if list, ok := m["curve"].([]any); ok && len(list) == 5 {
		for i, v := range list {
			if n, ok := v.(float64); ok {
				p.Curve[i] = n
			}
		}
	}
	return p
}

func clamp01(v float64) float64 { return math.Min(1, math.Max(0, v)) }

// Courbe de tons : interpolation cubique monotone (Fritsch-Carlson).
func curveFunction(ys [5]float64) func(float64) float64 {
	const n = 5
	h := curveX[1] - curveX[0]
	var delta [n - 1]float64
	for i := 0; i < n-1; i++ {
		delta[i] = (ys[i+1] - ys[i]) / h
	}
	var m [n]float64
	m[0] = delta[0]
	for i := 1; i < n-1; i++ {
		if delta[i-1]*delta[i] <= 0 {
			m[i] = 0
		} else {
			m[i] = (delta[i-1] + delta[i]) / 2
		}
	}
	m[n-1] = delta[n-2]
	for i := 0; i < n-1; i++ {
		if delta[i] == 0 {
			m[i], m[i+1] = 0, 0
			continue
		}
		a := m[i] / delta[i]
		b := m[i+1] / delta[i]
		s := a*a + b*b
		if s > 9 {
			t := 3 / math.Sqrt(s)
			m[i] = t * a * delta[i]
			m[i+1] = t * b * delta[i]
		}
	}
	return func(x float64) float64 {
		i := int(math.Min(n-2, math.Max(0, math.Floor(x/h))))
		t := (x - curveX[i]) / h
		t2 := t * t
		t3 := t2 * t
		return (2*t3-3*t2+1)*ys[i] + (t3-2*t2+t)*h*m[i] + (-2*t3+3*t2)*ys[i+1] + (t3-t2)*h*m[i+1]
	}
}

// Rampe au format de SetDeviceGammaRamp : 3 × 256 mots de 16 bits (R puis G puis B).
func gammaRamp(p colorParams) [rampSize * 3]uint16 {
	curve := curveFunction(p.Curve)
	gains := [3]float64{p.Red, p.Green, p.Blue}
	var ramp [rampSize * 3]uint16
	for i := 0; i < rampSize; i++ {
		x := clamp01(curve(float64(i) / (rampSize - 1)))
		x = clamp01((x-0.5)*p.Contrast + 0.5 + p.Brightness)
		x = math.Pow(x, 1/p.Gamma)
		for c := 0; c < 3; c++ {
			ramp[c*rampSize+i] = uint16(math.Round(clamp01(x*gains[c]) * 65535))
		}
	}
	return ramp
}

// Matrice 5 × 5 de la loupe Windows pour la saturation (vecteur ligne [r g b a 1] × M).
func saturationMatrix(s float64) [25]float32 {
	var m [25]float32
	for i := 0; i < 3; i++ {
		for j := 0; j < 3; j++ {
			v := (1 - s) * luma[i]
			if i == j {
				v += s
			}
			m[i*5+j] = float32(v)
		}
	}
	m[3*5+3] = 1
	m[4*5+4] = 1
	return m
}

func indexOf(list []string, s string) int {
	for i, v := range list {
		if v == s {
			return i
		}
	}
	return -1
}
