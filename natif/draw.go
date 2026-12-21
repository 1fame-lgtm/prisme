//go:build windows

package main

// Petit moteur de dessin pour le viseur et les HUD (fenêtres posées sur le jeu) : formes lissées,
// traits (angles vifs ou arrondis), dégradés, texte Segoe UI, icônes SVG. Aucun navigateur en jeu.
// Les images sont en RGBA prémultiplié (image.RGBA), copiées en BGRA pour UpdateLayeredWindow.

import (
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

type pt struct{ X, Y float64 }

func (a pt) add(b pt) pt        { return pt{a.X + b.X, a.Y + b.Y} }
func (a pt) sub(b pt) pt        { return pt{a.X - b.X, a.Y - b.Y} }
func (a pt) mul(k float64) pt   { return pt{a.X * k, a.Y * k} }
func (a pt) dot(b pt) float64   { return a.X*b.X + a.Y*b.Y }
func (a pt) cross(b pt) float64 { return a.X*b.Y - a.Y*b.X }
func (a pt) length() float64    { return math.Hypot(a.X, a.Y) }
func (a pt) unit() pt {
	l := a.length()
	if l == 0 {
		return pt{}
	}
	return pt{a.X / l, a.Y / l}
}
func (a pt) normal() pt { return pt{-a.Y, a.X} }

// Transformation affine (comme le contexte 2D d'un canvas).
type affine struct{ a, b, c, d, e, f float64 }

func identity() affine { return affine{1, 0, 0, 1, 0, 0} }

func (m affine) apply(p pt) pt { return pt{m.a*p.X + m.c*p.Y + m.e, m.b*p.X + m.d*p.Y + m.f} }

// m.then(n) : n s'applique d'abord, puis m (comme ctx.translate / ctx.rotate).
func (m affine) then(n affine) affine {
	return affine{
		a: m.a*n.a + m.c*n.b, b: m.b*n.a + m.d*n.b,
		c: m.a*n.c + m.c*n.d, d: m.b*n.c + m.d*n.d,
		e: m.a*n.e + m.c*n.f + m.e, f: m.b*n.e + m.d*n.f + m.f,
	}
}
func (m affine) translate(x, y float64) affine { return m.then(affine{1, 0, 0, 1, x, y}) }
func (m affine) scale(s float64) affine        { return m.then(affine{s, 0, 0, s, 0, 0}) }
func (m affine) rotate(deg float64) affine {
	r := deg * math.Pi / 180
	c, s := math.Cos(r), math.Sin(r)
	return m.then(affine{c, s, -s, c, 0, 0})
}
func (m affine) zoom() float64 { return math.Sqrt(math.Abs(m.a*m.d - m.b*m.c)) }

type poly []pt

func (p poly) area() float64 {
	s := 0.0
	for i := range p {
		j := (i + 1) % len(p)
		s += p[i].X*p[j].Y - p[j].X*p[i].Y
	}
	return s / 2
}

func (p poly) reversed() poly {
	out := make(poly, len(p))
	for i := range p {
		out[i] = p[len(p)-1-i]
	}
	return out
}

// Toutes les formes « pleines » tournent dans le même sens (union), les trous dans l'autre.
func solid(p poly) poly {
	if p.area() > 0 {
		return p.reversed()
	}
	return p
}
func hole(p poly) poly {
	if p.area() < 0 {
		return p.reversed()
	}
	return p
}

type painter struct {
	img  *image.RGBA
	rast *vector.Rasterizer
	m    affine
}

func newPainter(w, h int) *painter {
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	return &painter{img: image.NewRGBA(image.Rect(0, 0, w, h)), rast: vector.NewRasterizer(w, h), m: identity()}
}

func rgba(r, g, b uint8, a float64) color.NRGBA {
	return color.NRGBA{r, g, b, uint8(math.Round(clamp01(a) * 255))}
}

func hexRGBA(hex string, a float64) color.NRGBA {
	c := parseHex(hex)
	return rgba(c[0], c[1], c[2], a)
}

// Remplit des polygones (déjà dans le repère de l'image si raw, sinon transformés) avec une source.
func (p *painter) fillSrc(polys []poly, src image.Image, raw bool) {
	b := p.img.Bounds()
	p.rast.Reset(b.Dx(), b.Dy())
	drawn := false
	for _, pl := range polys {
		if len(pl) < 3 {
			continue
		}
		for i, q := range pl {
			if !raw {
				q = p.m.apply(q)
			}
			if i == 0 {
				p.rast.MoveTo(float32(q.X), float32(q.Y))
			} else {
				p.rast.LineTo(float32(q.X), float32(q.Y))
			}
		}
		p.rast.ClosePath()
		drawn = true
	}
	if drawn {
		p.rast.Draw(p.img, b, src, image.Point{})
	}
}

func (p *painter) fill(polys []poly, c color.NRGBA) {
	if c.A == 0 {
		return
	}
	p.fillSrc(polys, image.NewUniform(c), false)
}

// ---------- formes de base (coordonnées avant transformation) ----------

func segmentsFor(r, zoom float64) int {
	n := int(math.Ceil(r * zoom * 0.9))
	if n < 8 {
		n = 8
	}
	if n > 96 {
		n = 96
	}
	return n
}

func rectPoly(x, y, w, h float64) poly {
	return solid(poly{{x, y}, {x + w, y}, {x + w, y + h}, {x, y + h}})
}

func arcPoints(cx, cy, r, a0, a1 float64, n int) []pt {
	out := make([]pt, 0, n+1)
	for i := 0; i <= n; i++ {
		a := a0 + (a1-a0)*float64(i)/float64(n)
		out = append(out, pt{cx + r*math.Cos(a), cy + r*math.Sin(a)})
	}
	return out
}

func (p *painter) roundRectPoly(x, y, w, h, r float64) poly {
	r = math.Max(0, math.Min(r, math.Min(w, h)/2))
	if r == 0 {
		return rectPoly(x, y, w, h)
	}
	n := segmentsFor(r, p.m.zoom()) / 4
	if n < 3 {
		n = 3
	}
	var out poly
	out = append(out, arcPoints(x+w-r, y+r, r, -math.Pi/2, 0, n)...)
	out = append(out, arcPoints(x+w-r, y+h-r, r, 0, math.Pi/2, n)...)
	out = append(out, arcPoints(x+r, y+h-r, r, math.Pi/2, math.Pi, n)...)
	out = append(out, arcPoints(x+r, y+r, r, math.Pi, 1.5*math.Pi, n)...)
	return solid(out)
}

func (p *painter) circlePoly(cx, cy, r float64) poly {
	n := segmentsFor(r, p.m.zoom())
	pts := arcPoints(cx, cy, r, 0, 2*math.Pi, n)
	return solid(poly(pts[:n]))
}

// Bande d'arc (bouts coupés net), de a0 à a1 (radians).
func (p *painter) arcBand(cx, cy, r, t, a0, a1 float64) poly {
	n := int(math.Max(4, float64(segmentsFor(r+t, p.m.zoom()))*math.Abs(a1-a0)/(2*math.Pi)))
	outer := arcPoints(cx, cy, r+t/2, a0, a1, n)
	inner := arcPoints(cx, cy, math.Max(0, r-t/2), a1, a0, n)
	return solid(append(poly(outer), inner...))
}

func (p *painter) ring(cx, cy, r, t float64) []poly {
	out := []poly{p.circlePoly(cx, cy, r+t/2)}
	if r-t/2 > 0 {
		out = append(out, hole(p.circlePoly(cx, cy, r-t/2)))
	}
	return out
}

// Trait à angles vifs (limite d'onglet 10, comme un canvas), bouts carrés ou nets.
func strokeMiter(pts []pt, w float64, closed, squareCap bool) []poly {
	hw := w / 2
	n := len(pts)
	if n < 2 {
		return nil
	}
	if closed && pts[0] == pts[n-1] {
		pts = pts[:n-1]
		n--
	}
	dir := func(i int) pt { // direction du segment i -> i+1
		j := i + 1
		if j == n {
			j = 0
		}
		return pts[j].sub(pts[i]).unit()
	}
	left := make([]pt, 0, n*2)
	right := make([]pt, 0, n*2)
	for i := 0; i < n; i++ {
		var d0, d1 pt
		switch {
		case closed:
			d0, d1 = dir((i-1+n)%n), dir(i)
		case i == 0:
			d0, d1 = dir(0), dir(0)
		case i == n-1:
			d0, d1 = dir(n-2), dir(n-2)
		default:
			d0, d1 = dir(i-1), dir(i)
		}
		p0 := pts[i]
		if !closed && squareCap {
			if i == 0 {
				p0 = p0.sub(d0.mul(hw))
			} else if i == n-1 {
				p0 = p0.add(d1.mul(hw))
			}
		}
		n0, n1 := d0.normal(), d1.normal()
		mid := n0.add(n1)
		if mid.length() < 1e-9 {
			left = append(left, p0.add(n0.mul(hw)))
			right = append(right, p0.sub(n0.mul(hw)))
			continue
		}
		m := mid.unit()
		cosHalf := m.dot(n0)
		ratio := 1 / math.Max(cosHalf, 1e-6)
		turn := d0.cross(d1)
		if ratio > 10 { // biseau du côté extérieur
			if turn > 0 {
				right = append(right, p0.sub(n0.mul(hw)), p0.sub(n1.mul(hw)))
				left = append(left, p0.add(m.mul(hw*ratio)))
			} else {
				left = append(left, p0.add(n0.mul(hw)), p0.add(n1.mul(hw)))
				right = append(right, p0.sub(m.mul(hw*ratio)))
			}
			continue
		}
		left = append(left, p0.add(m.mul(hw*ratio)))
		right = append(right, p0.sub(m.mul(hw*ratio)))
	}
	if closed {
		outer, inner := poly(left), poly(right)
		if math.Abs(inner.area()) > math.Abs(outer.area()) {
			outer, inner = inner, outer
		}
		// Trait plus épais que la forme : le contour intérieur se retourne, il n'y a pas de trou.
		if inner.area()*outer.area() <= 0 || math.Abs(inner.area()) < 1e-6 {
			return []poly{solid(outer)}
		}
		return []poly{solid(outer), hole(inner)}
	}
	out := append(poly{}, left...)
	for i := len(right) - 1; i >= 0; i-- {
		out = append(out, right[i])
	}
	return []poly{solid(out)}
}

// Trait arrondi (icônes, courbes) : segments + disques aux jointures et aux bouts.
func (p *painter) strokeRound(pts []pt, w float64, closed bool) []poly {
	hw := w / 2
	var out []poly
	n := len(pts)
	for i := 0; i+1 < n; i++ {
		a, b := pts[i], pts[i+1]
		d := b.sub(a).unit()
		if d == (pt{}) {
			continue
		}
		nv := d.normal().mul(hw)
		out = append(out, solid(poly{a.add(nv), b.add(nv), b.sub(nv), a.sub(nv)}))
	}
	if closed && n > 2 {
		a, b := pts[n-1], pts[0]
		if d := b.sub(a).unit(); d != (pt{}) {
			nv := d.normal().mul(hw)
			out = append(out, solid(poly{a.add(nv), b.add(nv), b.sub(nv), a.sub(nv)}))
		}
	}
	for _, q := range pts {
		out = append(out, p.circlePoly(q.X, q.Y, hw))
	}
	return out
}

// ---------- dégradé horizontal ----------

type hGradient struct {
	x0, x1 float64
	c0, c1 color.NRGBA
}

func (g *hGradient) ColorModel() color.Model { return color.NRGBAModel }
func (g *hGradient) Bounds() image.Rectangle {
	return image.Rect(-1e9, -1e9, 1e9, 1e9)
}
func (g *hGradient) At(x, y int) color.Color {
	t := 0.0
	if g.x1 > g.x0 {
		t = clamp01((float64(x) + 0.5 - g.x0) / (g.x1 - g.x0))
	}
	l := func(a, b uint8) uint8 { return uint8(math.Round(float64(a) + (float64(b)-float64(a))*t)) }
	return color.NRGBA{l(g.c0.R, g.c1.R), l(g.c0.G, g.c1.G), l(g.c0.B, g.c1.B), l(g.c0.A, g.c1.A)}
}

// Dégradé vertical (haut -> bas) pour le reflet du verre.
type vGradient struct {
	y0, y1 float64
	c0, c1 color.NRGBA
}

func (g *vGradient) ColorModel() color.Model { return color.NRGBAModel }
func (g *vGradient) Bounds() image.Rectangle { return image.Rect(-1e9, -1e9, 1e9, 1e9) }
func (g *vGradient) At(x, y int) color.Color {
	t := 0.0
	if g.y1 > g.y0 {
		t = clamp01((float64(y) + 0.5 - g.y0) / (g.y1 - g.y0))
	}
	l := func(a, b uint8) uint8 { return uint8(math.Round(float64(a) + (float64(b)-float64(a))*t)) }
	return color.NRGBA{l(g.c0.R, g.c1.R), l(g.c0.G, g.c1.G), l(g.c0.B, g.c1.B), l(g.c0.A, g.c1.A)}
}

// ---------- ombre douce (flou en boîte, trois passes ≈ gaussien) ----------

// Rasterise des polygones (déjà transformés si raw) dans un masque alpha limité à r.
func (p *painter) mask(polys []poly, r image.Rectangle, raw bool) *image.Alpha {
	m := image.NewAlpha(r)
	rast := vector.NewRasterizer(r.Dx(), r.Dy())
	for _, pl := range polys {
		if len(pl) < 3 {
			continue
		}
		for i, q := range pl {
			if !raw {
				q = p.m.apply(q)
			}
			x, y := float32(q.X)-float32(r.Min.X), float32(q.Y)-float32(r.Min.Y)
			if i == 0 {
				rast.MoveTo(x, y)
			} else {
				rast.LineTo(x, y)
			}
		}
		rast.ClosePath()
	}
	// Le rasteriseur écrit en coordonnées locales : même mémoire, origine à 0 (m garde r pour DrawMask).
	local := &image.Alpha{Pix: m.Pix, Stride: m.Stride, Rect: image.Rect(0, 0, r.Dx(), r.Dy())}
	rast.Draw(local, local.Bounds(), image.Opaque, image.Point{})
	return m
}

func (p *painter) bounds(polys []poly) image.Rectangle {
	minX, minY, maxX, maxY := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, pl := range polys {
		for _, q := range pl {
			q = p.m.apply(q)
			minX, minY = math.Min(minX, q.X), math.Min(minY, q.Y)
			maxX, maxY = math.Max(maxX, q.X), math.Max(maxY, q.Y)
		}
	}
	if minX > maxX {
		return image.Rectangle{}
	}
	return image.Rect(int(math.Floor(minX)), int(math.Floor(minY)), int(math.Ceil(maxX)), int(math.Ceil(maxY)))
}

// Ombre floue (sigma en pixels réels) des formes ; clipOut : zone où l'ombre ne se voit pas (sous l'élément,
// comme box-shadow).
func (p *painter) softShadow(polys []poly, sigma float64, c color.NRGBA, clipOut []poly) {
	if c.A == 0 {
		return
	}
	r := int(math.Round(sigma))
	area := p.bounds(polys).Inset(-3 * (r + 1)).Intersect(p.img.Bounds())
	if area.Empty() {
		return
	}
	m := p.mask(polys, area, false)
	if r > 0 {
		for pass := 0; pass < 3; pass++ {
			boxBlur(m.Pix, area.Dx(), area.Dy(), r)
		}
	}
	var clip *image.Alpha
	if clipOut != nil {
		clip = p.mask(clipOut, area, false)
	}
	for y := 0; y < area.Dy(); y++ {
		for x := 0; x < area.Dx(); x++ {
			a := float64(m.Pix[y*m.Stride+x]) / 255
			if clip != nil {
				a *= 1 - float64(clip.Pix[y*clip.Stride+x])/255
			}
			if a > 0 {
				blendPixel(p.img, area.Min.X+x, area.Min.Y+y, c, a)
			}
		}
	}
}

// Remplit a privé de b (ex. ombre intérieure en bas d'une touche).
func (p *painter) fillDifference(a, b []poly, c color.NRGBA) {
	area := p.bounds(a).Inset(-1).Intersect(p.img.Bounds())
	if area.Empty() || c.A == 0 {
		return
	}
	ma, mb := p.mask(a, area, false), p.mask(b, area, false)
	for y := 0; y < area.Dy(); y++ {
		for x := 0; x < area.Dx(); x++ {
			v := float64(ma.Pix[y*ma.Stride+x]) / 255 * (1 - float64(mb.Pix[y*mb.Stride+x])/255)
			if v > 0 {
				blendPixel(p.img, area.Min.X+x, area.Min.Y+y, c, v)
			}
		}
	}
}

// Pose src par-dessus dst avec une opacité de groupe (opacity CSS).
func compositeOver(dst, src *image.RGBA, alpha float64) {
	n := len(src.Pix)
	if len(dst.Pix) < n {
		n = len(dst.Pix)
	}
	for i := 0; i < n; i += 4 {
		sa := float64(src.Pix[i+3]) * alpha
		if sa == 0 {
			continue
		}
		inv := 1 - sa/255
		for k := 0; k < 3; k++ {
			dst.Pix[i+k] = uint8(math.Min(255, float64(src.Pix[i+k])*alpha+float64(dst.Pix[i+k])*inv))
		}
		dst.Pix[i+3] = uint8(math.Min(255, sa+float64(dst.Pix[i+3])*inv))
	}
}

func boxBlur(pix []byte, w, h, r int) {
	tmp := make([]int, max(w, h))
	line := make([]byte, max(w, h))
	win := 2*r + 1
	for y := 0; y < h; y++ {
		row := pix[y*w : y*w+w]
		copy(line, row)
		sum := 0
		for i := -r; i <= r; i++ {
			sum += int(line[clampInt(i, 0, w-1)])
		}
		for x := 0; x < w; x++ {
			tmp[x] = sum / win
			sum += int(line[clampInt(x+r+1, 0, w-1)]) - int(line[clampInt(x-r, 0, w-1)])
		}
		for x := 0; x < w; x++ {
			row[x] = byte(tmp[x])
		}
	}
	for x := 0; x < w; x++ {
		for y := 0; y < h; y++ {
			line[y] = pix[y*w+x]
		}
		sum := 0
		for i := -r; i <= r; i++ {
			sum += int(line[clampInt(i, 0, h-1)])
		}
		for y := 0; y < h; y++ {
			tmp[y] = sum / win
			sum += int(line[clampInt(y+r+1, 0, h-1)]) - int(line[clampInt(y-r, 0, h-1)])
		}
		for y := 0; y < h; y++ {
			pix[y*w+x] = byte(tmp[y])
		}
	}
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// Pose une couleur (non prémultipliée) avec une couverture, par-dessus le pixel.
func blendPixel(img *image.RGBA, x, y int, c color.NRGBA, cover float64) {
	i := img.PixOffset(x, y)
	a := float64(c.A) / 255 * cover
	if a <= 0 {
		return
	}
	inv := 1 - a
	img.Pix[i+0] = uint8(math.Min(255, float64(c.R)*a+float64(img.Pix[i+0])*inv))
	img.Pix[i+1] = uint8(math.Min(255, float64(c.G)*a+float64(img.Pix[i+1])*inv))
	img.Pix[i+2] = uint8(math.Min(255, float64(c.B)*a+float64(img.Pix[i+2])*inv))
	img.Pix[i+3] = uint8(math.Min(255, 255*a+float64(img.Pix[i+3])*inv))
}

// ---------- texte ----------

type fontSet struct {
	mu        sync.Mutex
	regular   *opentype.Font
	semibold  *opentype.Font
	bold      *opentype.Font
	fallbacks []*opentype.Font
	fbLoaded  bool
	faces     map[string]font.Face
	failed    bool
}

var fonts = &fontSet{faces: map[string]font.Face{}}

func fontsDir() string {
	root := os.Getenv("WINDIR")
	if root == "" {
		root = `C:\Windows`
	}
	return filepath.Join(root, "Fonts")
}

func loadFontFile(name string) []*opentype.Font {
	raw, err := os.ReadFile(filepath.Join(fontsDir(), name))
	if err != nil {
		return nil
	}
	if strings.HasSuffix(strings.ToLower(name), ".ttc") {
		col, err := opentype.ParseCollection(raw)
		if err != nil || col.NumFonts() == 0 {
			return nil
		}
		f, err := col.Font(0)
		if err != nil {
			return nil
		}
		return []*opentype.Font{f}
	}
	f, err := opentype.Parse(raw)
	if err != nil {
		return nil
	}
	return []*opentype.Font{f}
}

func (fs *fontSet) ensure() bool {
	if fs.regular != nil || fs.failed {
		return !fs.failed
	}
	if l := loadFontFile("segoeui.ttf"); l != nil {
		fs.regular = l[0]
	}
	if l := loadFontFile("seguisb.ttf"); l != nil {
		fs.semibold = l[0]
	} else {
		fs.semibold = fs.regular
	}
	if l := loadFontFile("segoeuib.ttf"); l != nil {
		fs.bold = l[0]
	} else {
		fs.bold = fs.semibold
	}
	if fs.regular == nil {
		fs.failed = true
		logError("police Segoe UI introuvable")
		return false
	}
	return true
}

// Polices de secours (japonais, coréen, chinois, symboles) chargées seulement si une lettre manque.
func (fs *fontSet) ensureFallbacks() {
	if fs.fbLoaded {
		return
	}
	fs.fbLoaded = true
	for _, name := range []string{"seguisym.ttf", "YuGothR.ttc", "meiryo.ttc", "msgothic.ttc", "malgun.ttf", "msyh.ttc", "simsun.ttc", "seguiemj.ttf", "Nirmala.ttc", "ebrima.ttf"} {
		fs.fallbacks = append(fs.fallbacks, loadFontFile(name)...)
	}
}

func (fs *fontSet) face(f *opentype.Font, tag string, px float64) font.Face {
	key := tag + ":" + strconv.FormatFloat(math.Round(px*4)/4, 'f', 2, 64)
	if face, ok := fs.faces[key]; ok {
		return face
	}
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: px, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		return nil
	}
	if len(fs.faces) > 64 { // tailles changées en boucle (réglage d'échelle) : on repart de zéro
		for k, old := range fs.faces {
			old.Close()
			delete(fs.faces, k)
		}
	}
	fs.faces[key] = face
	return face
}

type textStyle struct {
	px     float64 // taille en pixels réels
	weight int     // 400, 600 (semi-gras) ou 700
}

// Face principale + secours pour une lettre absente.
func (fs *fontSet) faceFor(st textStyle, r rune) font.Face {
	main, tag := fs.regular, "r"
	if st.weight >= 700 {
		main, tag = fs.bold, "b"
	} else if st.weight >= 600 {
		main, tag = fs.semibold, "s"
	}
	face := fs.face(main, tag, st.px)
	if face == nil {
		return nil
	}
	if _, ok := face.GlyphAdvance(r); ok || unicode.IsSpace(r) || r < 0x2000 {
		return face
	}
	fs.ensureFallbacks()
	for i, f := range fs.fallbacks {
		fb := fs.face(f, "fb"+strconv.Itoa(i), st.px)
		if fb == nil {
			continue
		}
		if _, ok := fb.GlyphAdvance(r); ok {
			return fb
		}
	}
	return face
}

func (fs *fontSet) measure(s string, st textStyle) float64 {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if !fs.ensure() {
		return float64(len(s)) * st.px * 0.5
	}
	var w fixed.Int26_6
	for _, r := range s {
		face := fs.faceFor(st, r)
		if face == nil {
			continue
		}
		adv, _ := face.GlyphAdvance(r)
		w += adv
	}
	return float64(w) / 64
}

// Hauteur des lettres (ascendante, descendante) pour placer la ligne de base comme le navigateur.
func (fs *fontSet) metrics(st textStyle) (ascent, descent float64) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if !fs.ensure() {
		return st.px * 1.08, st.px * 0.25
	}
	face := fs.faceFor(st, 'a')
	if face == nil {
		return st.px * 1.08, st.px * 0.25
	}
	m := face.Metrics()
	return float64(m.Ascent) / 64, float64(m.Descent) / 64
}

// Écrit s avec sa ligne de base en (x, y), pixels réels.
func (p *painter) text(s string, x, y float64, st textStyle, c color.NRGBA) {
	if c.A == 0 || s == "" {
		return
	}
	fonts.mu.Lock()
	defer fonts.mu.Unlock()
	if !fonts.ensure() {
		return
	}
	d := font.Drawer{Dst: p.img, Src: image.NewUniform(c), Dot: fixed.Point26_6{X: fixed.Int26_6(math.Round(x * 64)), Y: fixed.Int26_6(math.Round(y * 64))}}
	for _, r := range s {
		face := fonts.faceFor(st, r)
		if face == nil {
			continue
		}
		d.Face = face
		d.DrawString(string(r))
	}
}

// Raccourcit avec « … » pour tenir dans maxW (comme text-overflow: ellipsis).
func ellipsize(s string, st textStyle, maxW float64) string {
	if fonts.measure(s, st) <= maxW {
		return s
	}
	runes := []rune(s)
	for len(runes) > 0 {
		runes = runes[:len(runes)-1]
		t := strings.TrimRight(string(runes), " ") + "…"
		if fonts.measure(t, st) <= maxW {
			return t
		}
	}
	return "…"
}

// Ligne de base d'un texte posé dans une boîte de hauteur de ligne lh commençant en top.
func baseline(top, lh float64, st textStyle) float64 {
	a, d := fonts.metrics(st)
	return top + (lh-(a+d))/2 + a
}

// ---------- icônes SVG (traits) ----------

// Lit un chemin SVG simple (M L H V A Z, absolus et relatifs) en sous-chemins de points.
func svgPath(d string) [][]pt {
	var paths [][]pt
	var cur []pt
	var pos, start pt
	toks := tokenizeSVG(d)
	i := 0
	cmd := byte('M')
	num := func() float64 {
		if i >= len(toks) {
			return 0
		}
		v, _ := strconv.ParseFloat(toks[i], 64)
		i++
		return v
	}
	isNum := func() bool {
		return i < len(toks) && (toks[i][0] == '-' || toks[i][0] == '.' || (toks[i][0] >= '0' && toks[i][0] <= '9'))
	}
	flush := func() {
		if len(cur) > 1 {
			paths = append(paths, cur)
		}
		cur = nil
	}
	for i < len(toks) {
		before := i
		if !isNum() {
			cmd = toks[i][0]
			i++
		}
		rel := cmd >= 'a'
		base := pt{}
		if rel {
			base = pos
		}
		switch cmd | 0x20 {
		case 'm':
			flush()
			pos = base.add(pt{num(), num()})
			start = pos
			cur = []pt{pos}
			if rel {
				cmd = 'l'
			} else {
				cmd = 'L'
			}
		case 'l':
			pos = base.add(pt{num(), num()})
			cur = append(cur, pos)
		case 'h':
			x := num()
			if rel {
				pos.X += x
			} else {
				pos.X = x
			}
			cur = append(cur, pos)
		case 'v':
			y := num()
			if rel {
				pos.Y += y
			} else {
				pos.Y = y
			}
			cur = append(cur, pos)
		case 'c':
			c1, c2, end := base.add(pt{num(), num()}), base.add(pt{num(), num()}), base.add(pt{num(), num()})
			for k := 1; k <= 12; k++ {
				t := float64(k) / 12
				u := 1 - t
				cur = append(cur, pos.mul(u*u*u).add(c1.mul(3*u*u*t)).add(c2.mul(3*u*t*t)).add(end.mul(t*t*t)))
			}
			pos = end
		case 'a':
			rx, ry, rot := num(), num(), num()
			large, sweep := num() != 0, num() != 0
			end := base.add(pt{num(), num()})
			cur = append(cur, arcToPoints(pos, end, rx, ry, rot, large, sweep)...)
			pos = end
		case 'z':
			cur = append(cur, start)
			pos = start
			flush()
		default:
			i++
		}
		if i == before { // commande sans nombre attendu : on avance quand même
			i++
		}
	}
	flush()
	return paths
}

func tokenizeSVG(d string) []string {
	var out []string
	var b strings.Builder
	push := func() {
		if b.Len() > 0 {
			out = append(out, b.String())
			b.Reset()
		}
	}
	for idx := 0; idx < len(d); idx++ {
		c := d[idx]
		switch {
		case (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z'):
			if c == 'e' || c == 'E' {
				b.WriteByte(c)
				continue
			}
			push()
			out = append(out, string(c))
		case c == ',' || c == ' ' || c == '\n' || c == '\t':
			push()
		case c == '-':
			if b.Len() > 0 && !strings.HasSuffix(b.String(), "e") {
				push()
			}
			b.WriteByte(c)
		case c == '.':
			if strings.Contains(b.String(), ".") {
				push()
			}
			b.WriteByte(c)
		default:
			b.WriteByte(c)
		}
	}
	push()
	return out
}

// Arc SVG (forme « extrémités ») vers des points (rotation ignorée : cercles des icônes).
func arcToPoints(p0, p1 pt, rx, ry, _ float64, large, sweep bool) []pt {
	r := math.Max(rx, ry)
	mid := p0.add(p1).mul(0.5)
	half := p1.sub(p0).mul(0.5)
	dl := half.length()
	if dl == 0 {
		return []pt{p1}
	}
	if r < dl {
		r = dl
	}
	h := math.Sqrt(math.Max(0, r*r-dl*dl))
	n := half.unit().normal()
	if large == sweep {
		n = n.mul(-1)
	}
	c := mid.add(n.mul(h))
	a0 := math.Atan2(p0.Y-c.Y, p0.X-c.X)
	a1 := math.Atan2(p1.Y-c.Y, p1.X-c.X)
	if sweep && a1 < a0 {
		a1 += 2 * math.Pi
	}
	if !sweep && a1 > a0 {
		a1 -= 2 * math.Pi
	}
	steps := int(math.Max(6, math.Abs(a1-a0)*r))
	return arcPoints(c.X, c.Y, r, a0, a1, steps)[1:]
}

type iconPart struct {
	path   string
	closed bool
}

// Icônes des HUD (mêmes dessins que widgets.js, grille 24×24, trait 1,8).
var hudIcons = map[string][]iconPart{
	"cpu":      append(rrect(6, 6, 12, 12, 2), append(rrect(9.5, 9.5, 5, 5, 1), iconPart{path: "M9 3v3M15 3v3M9 18v3M15 18v3M3 9h3M3 15h3M18 9h3M18 15h3"})...),
	"gpu":      append(rrect(2.5, 6.5, 19, 11, 2), iconPart{path: "M11.6 12a2.6 2.6 0 1 1 -5.2 0a2.6 2.6 0 1 1 5.2 0z"}, iconPart{path: "M18.6 12a2.6 2.6 0 1 1 -5.2 0a2.6 2.6 0 1 1 5.2 0z"}),
	"ram":      append(rrect(3, 7, 18, 9, 1.5), iconPart{path: "M7 16v2.5M11 16v2.5M15 16v2.5"}),
	"ping":     {{path: "M4 9a11.5 11.5 0 0 1 16 0M7 12.3a7 7 0 0 1 10 0M10 15.5a2.8 2.8 0 0 1 4 0"}},
	"download": {{path: "M12 4v11M7.5 10.5L12 15l4.5-4.5M5 19.5h14"}},
	"music":    {{path: "M9.5 17.5V5.8l10-2.3v11.7"}, {path: "M9.5 17.5a2.5 2.5 0 1 1 -5 0a2.5 2.5 0 1 1 5 0z"}, {path: "M19.5 15.2a2.5 2.5 0 1 1 -5 0a2.5 2.5 0 1 1 5 0z"}},
	"resize":   {{path: "M20 11v9h-9M20 20L11 11"}},
}

func rrect(x, y, w, h, r float64) []iconPart {
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	d := "M" + f(x+r) + " " + f(y) + "H" + f(x+w-r) + "a" + f(r) + " " + f(r) + " 0 0 1 " + f(r) + " " + f(r) +
		"V" + f(y+h-r) + "a" + f(r) + " " + f(r) + " 0 0 1 " + f(-r) + " " + f(r) +
		"H" + f(x+r) + "a" + f(r) + " " + f(r) + " 0 0 1 " + f(-r) + " " + f(-r) +
		"V" + f(y+r) + "a" + f(r) + " " + f(r) + " 0 0 1 " + f(r) + " " + f(-r) + "z"
	return []iconPart{{path: d, closed: true}}
}

// Dessine une icône de size pixels (CSS × échelle) en (x, y), pixels réels.
func (p *painter) icon(name string, x, y, size float64, c color.NRGBA) {
	parts, ok := hudIcons[name]
	if !ok {
		return
	}
	saved := p.m
	p.m = identity().translate(x, y).scale(size / 24)
	var polys []poly
	for _, part := range parts {
		for _, sub := range svgPath(part.path) {
			polys = append(polys, p.strokeRound(sub, 1.8, false)...)
		}
	}
	p.fill(polys, c)
	p.m = saved
}
