package tray

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
)

// IconPixmap is the StatusNotifierItem icon representation.
type IconPixmap struct {
	Width  int32
	Height int32
	Data   []byte
}

var (
	inkColor     = color.NRGBA{R: 20, G: 25, B: 36, A: 255}
	whiteColor   = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	tileTopColor = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	tileBotColor = color.NRGBA{R: 229, G: 237, B: 247, A: 255}
	tileRimColor = color.NRGBA{R: 199, G: 212, B: 230, A: 255}
	mintColor    = color.NRGBA{R: 127, G: 209, B: 174, A: 255}
	mintGlow     = color.NRGBA{R: 159, G: 240, B: 205, A: 255}
	mintDeep     = color.NRGBA{R: 96, G: 189, B: 150, A: 255}
	amberColor   = color.NRGBA{R: 232, G: 184, B: 109, A: 255}
	amberGlow    = color.NRGBA{R: 250, G: 224, B: 176, A: 255}
	coralColor   = color.NRGBA{R: 224, G: 122, B: 95, A: 255}
	coralGlow    = color.NRGBA{R: 245, G: 168, B: 147, A: 255}
	mutedColor   = color.NRGBA{R: 154, G: 163, B: 181, A: 255}
	mutedGlow    = color.NRGBA{R: 207, G: 214, B: 227, A: 255}
	deskTop      = color.NRGBA{R: 44, G: 112, B: 204, A: 255}
	deskMid      = color.NRGBA{R: 28, G: 74, B: 141, A: 255}
	deskBot      = color.NRGBA{R: 18, G: 49, B: 97, A: 255}
	deskTail     = color.NRGBA{R: 21, G: 55, B: 109, A: 255}
	coatTopRun   = color.NRGBA{R: 57, G: 131, B: 230, A: 255}
	coatMidRun   = color.NRGBA{R: 35, G: 90, B: 168, A: 255}
	coatBotRun   = color.NRGBA{R: 23, G: 62, B: 120, A: 255}
	tailRun      = color.NRGBA{R: 27, G: 72, B: 138, A: 255}
	coatTopErr   = color.NRGBA{R: 108, G: 62, B: 78, A: 255}
	coatMidErr   = color.NRGBA{R: 84, G: 47, B: 60, A: 255}
	coatBotErr   = color.NRGBA{R: 64, G: 35, B: 46, A: 255}
	coatTopStop  = color.NRGBA{R: 102, G: 116, B: 142, A: 255}
	coatMidStop  = color.NRGBA{R: 78, G: 90, B: 114, A: 255}
	coatBotStop  = color.NRGBA{R: 60, G: 70, B: 90, A: 255}
)

// BuildPixmaps returns 22/32/48 px icons for the current state.
func BuildPixmaps(state string) []IconPixmap {
	sizes := []int{22, 32, 48}
	out := make([]IconPixmap, 0, len(sizes))
	for _, size := range sizes {
		out = append(out, IconPixmap{Width: int32(size), Height: int32(size), Data: argb32(drawIcon(size, state))})
	}
	return out
}

type pt struct{ x, y float64 }

type canvas struct {
	w, h  int
	scale float64
	buf   []color.NRGBA
}

func newCanvas(size, ss int) *canvas {
	n := size * ss
	return &canvas{
		w:     n,
		h:     n,
		scale: float64(n) / 64.0,
		buf:   make([]color.NRGBA, n*n),
	}
}

func (c *canvas) blendPixel(x, y int, col color.NRGBA) {
	if x < 0 || y < 0 || x >= c.w || y >= c.h || col.A == 0 {
		return
	}
	idx := y*c.w + x
	dst := c.buf[idx]
	sa := float64(col.A) / 255.0
	da := float64(dst.A) / 255.0
	outA := sa + da*(1-sa)
	if outA <= 0 {
		return
	}
	r := (float64(col.R)*sa + float64(dst.R)*da*(1-sa)) / outA
	g := (float64(col.G)*sa + float64(dst.G)*da*(1-sa)) / outA
	b := (float64(col.B)*sa + float64(dst.B)*da*(1-sa)) / outA
	c.buf[idx] = color.NRGBA{
		R: uint8(math.Round(r)),
		G: uint8(math.Round(g)),
		B: uint8(math.Round(b)),
		A: uint8(math.Round(outA * 255.0)),
	}
}

func lerpColor(a, b color.NRGBA, t float64) color.NRGBA {
	if t <= 0 {
		return a
	}
	if t >= 1 {
		return b
	}
	return color.NRGBA{
		R: uint8(math.Round(float64(a.R)*(1-t) + float64(b.R)*t)),
		G: uint8(math.Round(float64(a.G)*(1-t) + float64(b.G)*t)),
		B: uint8(math.Round(float64(a.B)*(1-t) + float64(b.B)*t)),
		A: uint8(math.Round(float64(a.A)*(1-t) + float64(b.A)*t)),
	}
}

func (c *canvas) fillPolyGrad(poly []pt, colorAt func(y64 float64) color.NRGBA) {
	if len(poly) < 3 {
		return
	}
	pts := make([]pt, len(poly))
	minX, maxX := math.Inf(1), math.Inf(-1)
	minY, maxY := math.Inf(1), math.Inf(-1)
	for i, p := range poly {
		sp := pt{p.x * c.scale, p.y * c.scale}
		pts[i] = sp
		if sp.x < minX {
			minX = sp.x
		}
		if sp.x > maxX {
			maxX = sp.x
		}
		if sp.y < minY {
			minY = sp.y
		}
		if sp.y > maxY {
			maxY = sp.y
		}
	}
	y0 := clampInt(int(math.Floor(minY)), 0, c.h-1)
	y1 := clampInt(int(math.Ceil(maxY)), 0, c.h-1)
	x0 := clampInt(int(math.Floor(minX)), 0, c.w-1)
	x1 := clampInt(int(math.Ceil(maxX)), 0, c.w-1)
	for y := y0; y <= y1; y++ {
		py := float64(y) + 0.5
		col := colorAt(py / c.scale)
		for x := x0; x <= x1; x++ {
			px := float64(x) + 0.5
			if pointInPoly(px, py, pts) {
				c.blendPixel(x, y, col)
			}
		}
	}
}

func (c *canvas) fillPoly(poly []pt, col color.NRGBA) {
	c.fillPolyGrad(poly, func(float64) color.NRGBA { return col })
}

func (c *canvas) strokePoly(poly []pt, closed bool, width float64, col color.NRGBA) {
	if len(poly) < 2 {
		return
	}
	r := (width * c.scale) / 2.0
	if r < 0.5 {
		r = 0.5
	}
	r2 := r * r
	pts := make([]pt, len(poly))
	minX, maxX := math.Inf(1), math.Inf(-1)
	minY, maxY := math.Inf(1), math.Inf(-1)
	for i, p := range poly {
		sp := pt{p.x * c.scale, p.y * c.scale}
		pts[i] = sp
		if sp.x < minX {
			minX = sp.x
		}
		if sp.x > maxX {
			maxX = sp.x
		}
		if sp.y < minY {
			minY = sp.y
		}
		if sp.y > maxY {
			maxY = sp.y
		}
	}
	pad := int(math.Ceil(r)) + 1
	y0 := clampInt(int(math.Floor(minY))-pad, 0, c.h-1)
	y1 := clampInt(int(math.Ceil(maxY))+pad, 0, c.h-1)
	x0 := clampInt(int(math.Floor(minX))-pad, 0, c.w-1)
	x1 := clampInt(int(math.Ceil(maxX))+pad, 0, c.w-1)

	segCount := len(pts) - 1
	if closed {
		segCount = len(pts)
	}
	for y := y0; y <= y1; y++ {
		py := float64(y) + 0.5
		for x := x0; x <= x1; x++ {
			px := float64(x) + 0.5
			for i := 0; i < segCount; i++ {
				a := pts[i]
				b := pts[(i+1)%len(pts)]
				if distSegSq(px, py, a.x, a.y, b.x, b.y) <= r2 {
					c.blendPixel(x, y, col)
					break
				}
			}
		}
	}
}

func (c *canvas) fillEllipse(cx, cy, rx, ry float64, col color.NRGBA) {
	scx, scy := cx*c.scale, cy*c.scale
	srx, sry := rx*c.scale, ry*c.scale
	if srx <= 0 || sry <= 0 {
		return
	}
	y0 := clampInt(int(math.Floor(scy-sry))-1, 0, c.h-1)
	y1 := clampInt(int(math.Ceil(scy+sry))+1, 0, c.h-1)
	x0 := clampInt(int(math.Floor(scx-srx))-1, 0, c.w-1)
	x1 := clampInt(int(math.Ceil(scx+srx))+1, 0, c.w-1)
	for y := y0; y <= y1; y++ {
		dy := (float64(y) + 0.5 - scy) / sry
		for x := x0; x <= x1; x++ {
			dx := (float64(x) + 0.5 - scx) / srx
			if dx*dx+dy*dy <= 1.0 {
				c.blendPixel(x, y, col)
			}
		}
	}
}

func (c *canvas) downsample(size, ss int) *image.NRGBA {
	out := image.NewNRGBA(image.Rect(0, 0, size, size))
	samples := ss * ss
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var rSum, gSum, bSum, aSum int
			for sy := 0; sy < ss; sy++ {
				row := (y*ss + sy) * c.w
				for sx := 0; sx < ss; sx++ {
					p := c.buf[row+x*ss+sx]
					rSum += int(p.R) * int(p.A)
					gSum += int(p.G) * int(p.A)
					bSum += int(p.B) * int(p.A)
					aSum += int(p.A)
				}
			}
			aAvg := float64(aSum) / float64(samples)
			if aAvg < 0.5 {
				continue
			}
			out.SetNRGBA(x, y, color.NRGBA{
				R: uint8(clampInt(int(math.Round(float64(rSum)/float64(aSum))), 0, 255)),
				G: uint8(clampInt(int(math.Round(float64(gSum)/float64(aSum))), 0, 255)),
				B: uint8(clampInt(int(math.Round(float64(bSum)/float64(aSum))), 0, 255)),
				A: uint8(clampInt(int(math.Round(aAvg)), 0, 255)),
			})
		}
	}
	return out
}

type pathBuilder struct {
	pts []pt
}

func (pb *pathBuilder) move(x, y float64) {
	pb.pts = append(pb.pts, pt{x, y})
}

func (pb *pathBuilder) line(x, y float64) {
	pb.pts = append(pb.pts, pt{x, y})
}

func (pb *pathBuilder) quad(cx, cy, x, y float64) {
	if len(pb.pts) == 0 {
		pb.pts = append(pb.pts, pt{x, y})
		return
	}
	p0 := pb.pts[len(pb.pts)-1]
	const steps = 12
	for i := 1; i <= steps; i++ {
		t := float64(i) / steps
		u := 1 - t
		pb.pts = append(pb.pts, pt{
			x: u*u*p0.x + 2*u*t*cx + t*t*x,
			y: u*u*p0.y + 2*u*t*cy + t*t*y,
		})
	}
}

func (pb *pathBuilder) cubic(c1x, c1y, c2x, c2y, x, y float64) {
	if len(pb.pts) == 0 {
		pb.pts = append(pb.pts, pt{x, y})
		return
	}
	p0 := pb.pts[len(pb.pts)-1]
	const steps = 14
	for i := 1; i <= steps; i++ {
		t := float64(i) / steps
		u := 1 - t
		u2, t2 := u*u, t*t
		pb.pts = append(pb.pts, pt{
			x: u2*u*p0.x + 3*u2*t*c1x + 3*u*t2*c2x + t2*t*x,
			y: u2*u*p0.y + 3*u2*t*c1y + 3*u*t2*c2y + t2*t*y,
		})
	}
}

type catPalette struct {
	top, mid, bot color.NRGBA
	tail          color.NRGBA
	collar        color.NRGBA
	charm         color.NRGBA
	dot           color.NRGBA
}

func roundedRectPoly(x, y, w, h, r float64) []pt {
	const steps = 8
	var pts []pt
	arc := func(cx, cy, a0, a1 float64) {
		for i := 0; i <= steps; i++ {
			a := a0 + (a1-a0)*float64(i)/steps
			pts = append(pts, pt{cx + r*math.Cos(a), cy + r*math.Sin(a)})
		}
	}
	arc(x+w-r, y+r, -math.Pi/2, 0)
	arc(x+w-r, y+h-r, 0, math.Pi/2)
	arc(x+r, y+h-r, math.Pi/2, math.Pi)
	arc(x+r, y+r, math.Pi, 3*math.Pi/2)
	return pts
}

func paletteForState(state string) catPalette {
	switch state {
	case "desktop":
		return catPalette{deskTop, deskMid, deskBot, deskTail, mintColor, mintDeep, mintColor}
	case "", "running":
		return catPalette{coatTopRun, coatMidRun, coatBotRun, tailRun, mintColor, mintGlow, mintColor}
	case "starting", "stopping":
		return catPalette{coatTopRun, coatMidRun, coatBotRun, tailRun, amberColor, amberGlow, amberColor}
	case "error":
		return catPalette{coatTopErr, coatMidErr, coatBotErr, coatBotErr, coralColor, coralGlow, coralColor}
	default:
		return catPalette{coatTopStop, coatMidStop, coatBotStop, coatBotStop, mutedColor, mutedGlow, mutedColor}
	}
}

func scalePts(pts []pt, ox, oy, sc float64) []pt {
	out := make([]pt, len(pts))
	for i, p := range pts {
		out[i] = pt{ox + p.x*sc, oy + p.y*sc}
	}
	return out
}

func drawCat(c *canvas, ox, oy, sc float64, pal catPalette, showDot bool) {
	// Curled Clash-style cat tail.
	var tail pathBuilder
	tail.move(16.5, 57.5)
	tail.cubic(7.0, 57.6, 3.2, 52.8, 4.8, 45.6)
	tail.cubic(5.8, 41.0, 8.4, 38.6, 10.6, 37.6)
	c.strokePoly(scalePts(tail.pts, ox, oy, sc), false, 4.8*sc, pal.tail)

	// Full-canvas Clash x Nyanpasu loaf-cat body with vertical gradient.
	var body pathBuilder
	body.move(22.0, 2.8)
	body.cubic(23.2, 2.6, 26.8, 8.8, 29.0, 12.6)
	body.quad(37.4, 11.0, 45.8, 12.6)
	body.cubic(48.0, 8.8, 51.6, 2.6, 52.8, 2.8)
	body.cubic(54.1, 3.0, 56.1, 12.8, 58.1, 27.6)
	body.cubic(59.9, 40.8, 61.1, 52.4, 61.2, 57.8)
	body.cubic(61.2, 59.9, 59.6, 60.7, 56.2, 60.8)
	body.quad(37.4, 61.6, 18.6, 60.8)
	body.cubic(15.2, 60.7, 13.6, 59.9, 13.6, 57.8)
	body.cubic(13.7, 52.4, 14.9, 40.8, 16.7, 27.6)
	body.cubic(18.7, 12.8, 20.7, 3.0, 22.0, 2.8)

	yMin := oy + 2.8*sc
	yMid := oy + 34.0*sc
	yMax := oy + 61.4*sc
	c.fillPolyGrad(scalePts(body.pts, ox, oy, sc), func(y float64) color.NRGBA {
		if y <= yMid {
			return lerpColor(pal.top, pal.mid, (y-yMin)/(yMid-yMin))
		}
		return lerpColor(pal.mid, pal.bot, (y-yMid)/(yMax-yMid))
	})

	// Classic round white eyes and dainty w mouth.
	c.fillEllipse(ox+27.2*sc, oy+26.0*sc, 3.1*sc, 3.1*sc, whiteColor)
	c.fillEllipse(ox+47.6*sc, oy+26.0*sc, 3.1*sc, 3.1*sc, whiteColor)

	var mouth pathBuilder
	mouth.move(33.8, 32.0)
	mouth.quad(35.6, 34.8, 37.4, 32.3)
	mouth.quad(39.2, 34.8, 41.0, 32.0)
	c.strokePoly(scalePts(mouth.pts, ox, oy, sc), false, 1.9*sc, whiteColor)

	// Kitten Meta mint collar ribbon and diamond charm.
	var collar pathBuilder
	collar.move(15.7, 44.4)
	collar.quad(37.4, 48.6, 59.1, 44.4)
	c.strokePoly(scalePts(collar.pts, ox, oy, sc), false, 2.0*sc, pal.collar)
	c.fillPoly(scalePts([]pt{{37.4, 46.2}, {40.3, 50.2}, {37.4, 54.2}, {34.5, 50.2}}, ox, oy, sc), pal.charm)

	if showDot {
		c.fillEllipse(53.6, 53.4, 9.0, 9.0, inkColor)
		c.fillEllipse(53.6, 53.4, 6.4, 6.4, pal.dot)
	}
}

// drawIcon renders the full-canvas tray state icon.
func drawIcon(size int, state string) *image.NRGBA {
	const ss = 4
	c := newCanvas(size, ss)
	drawCat(c, 0, 0, 1.0, paletteForState(state), state != "")
	return c.downsample(size, ss)
}

// drawDesktopIcon renders the Mint-Y / macOS rounded-rectangle framed desktop icon.
func drawDesktopIcon(size int) *image.NRGBA {
	const ss = 4
	c := newCanvas(size, ss)
	tile := roundedRectPoly(5, 5, 54, 54, 13)
	c.fillPolyGrad(tile, func(y float64) color.NRGBA {
		return lerpColor(tileTopColor, tileBotColor, (y-5.0)/54.0)
	})
	c.strokePoly(tile, true, 1.0, tileRimColor)
	drawCat(c, 8.64, 9.89, 0.67, paletteForState("desktop"), false)
	return c.downsample(size, ss)
}

func pointInPoly(px, py float64, pts []pt) bool {
	inside := false
	j := len(pts) - 1
	for i := 0; i < len(pts); i++ {
		xi, yi := pts[i].x, pts[i].y
		xj, yj := pts[j].x, pts[j].y
		if (yi > py) != (yj > py) {
			xint := (xj-xi)*(py-yi)/(yj-yi) + xi
			if px < xint {
				inside = !inside
			}
		}
		j = i
	}
	return inside
}

func distSegSq(px, py, ax, ay, bx, by float64) float64 {
	dx, dy := bx-ax, by-ay
	l2 := dx*dx + dy*dy
	if l2 == 0 {
		ex, ey := px-ax, py-ay
		return ex*ex + ey*ey
	}
	t := ((px-ax)*dx + (py-ay)*dy) / l2
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	cx, cy := ax+t*dx, ay+t*dy
	ex, ey := px-cx, py-cy
	return ex*ex + ey*ey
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

// argb32 converts NRGBA pixels into the network-byte-order ARGB32 format used
// by StatusNotifierItem IconPixmap.
func argb32(img *image.NRGBA) []byte {
	b := img.Bounds()
	out := make([]byte, b.Dx()*b.Dy()*4)
	off := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.NRGBAAt(x, y)
			binary.BigEndian.PutUint32(out[off:], uint32(c.A)<<24|uint32(c.R)<<16|uint32(c.G)<<8|uint32(c.B))
			off += 4
		}
	}
	return out
}

const iconSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64">
  <defs>
    <linearGradient id="tileBg" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0%" stop-color="#ffffff"/>
      <stop offset="100%" stop-color="#e5edf7"/>
    </linearGradient>
    <linearGradient id="clashCoat" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0%" stop-color="#2c70cc"/>
      <stop offset="55%" stop-color="#1c4a8d"/>
      <stop offset="100%" stop-color="#123161"/>
    </linearGradient>
    <linearGradient id="mintCollar" x1="0" y1="0" x2="1" y2="1">
      <stop offset="0%" stop-color="#9ff0cd"/>
      <stop offset="100%" stop-color="#60bd96"/>
    </linearGradient>
  </defs>
  <rect x="5" y="5" width="54" height="54" rx="13" ry="13" fill="url(#tileBg)" stroke="#c7d4e6" stroke-width="1"/>
  <g transform="translate(8.64, 9.89) scale(0.67)">
    <path d="M 16.5 57.5 C 7.0 57.6 3.2 52.8 4.8 45.6 C 5.8 41.0 8.4 38.6 10.6 37.6"
          fill="none" stroke="#15376d" stroke-width="4.8" stroke-linecap="round"/>
    <path d="M 22.0 2.8 C 23.2 2.6 26.8 8.8 29.0 12.6 Q 37.4 11.0 45.8 12.6 C 48.0 8.8 51.6 2.6 52.8 2.8 C 54.1 3.0 56.1 12.8 58.1 27.6 C 59.9 40.8 61.1 52.4 61.2 57.8 C 61.2 59.9 59.6 60.7 56.2 60.8 Q 37.4 61.6 18.6 60.8 C 15.2 60.7 13.6 59.9 13.6 57.8 C 13.7 52.4 14.9 40.8 16.7 27.6 C 18.7 12.8 20.7 3.0 22.0 2.8 Z"
          fill="url(#clashCoat)"/>
    <circle cx="27.2" cy="26.0" r="3.1" fill="#ffffff"/>
    <circle cx="47.6" cy="26.0" r="3.1" fill="#ffffff"/>
    <path d="M 33.8 32.0 Q 35.6 34.8 37.4 32.3 Q 39.2 34.8 41.0 32.0"
          fill="none" stroke="#ffffff" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"/>
    <path d="M 15.7 44.4 Q 37.4 48.6 59.1 44.4"
          fill="none" stroke="#7fd1ae" stroke-width="2.0" stroke-linecap="round"/>
    <path d="M 37.4 46.2 L 40.3 50.2 L 37.4 54.2 L 34.5 50.2 Z"
          fill="url(#mintCollar)"/>
  </g>
</svg>
`

// EnsureIcon installs the application icon into the user's hicolor theme so
// panels that only consume icon names can resolve "kitten-meta".
func EnsureIcon() {
	base := os.Getenv("XDG_DATA_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return
		}
		base = filepath.Join(home, ".local", "share")
	}
	base = filepath.Join(base, "icons", "hicolor")
	svgPath := filepath.Join(base, "scalable", "apps", "kitten-meta.svg")
	sizes := []int{32, 64, 128}
	svgUpToDate := false
	if old, err := os.ReadFile(svgPath); err == nil && bytes.Equal(old, []byte(iconSVG)) {
		svgUpToDate = true
		allPNGsExist := true
		for _, size := range sizes {
			pngPath := filepath.Join(base, strconv.Itoa(size)+"x"+strconv.Itoa(size), "apps", "kitten-meta.png")
			if st, err := os.Stat(pngPath); err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
				allPNGsExist = false
				break
			}
		}
		if allPNGsExist {
			return
		}
	}
	changed := false
	write := func(path string, data []byte) {
		if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
			return
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err == nil {
			if err := os.WriteFile(path, data, 0o644); err == nil {
				changed = true
			}
		}
	}
	if !svgUpToDate {
		write(svgPath, []byte(iconSVG))
	}
	for _, size := range sizes {
		var buf bytes.Buffer
		if err := png.Encode(&buf, drawDesktopIcon(size)); err == nil {
			write(filepath.Join(base, strconv.Itoa(size)+"x"+strconv.Itoa(size), "apps", "kitten-meta.png"), buf.Bytes())
		}
	}
	if changed {
		if _, err := exec.LookPath("gtk-update-icon-cache"); err == nil {
			_ = exec.Command("gtk-update-icon-cache", "-f", "-t", base).Run()
		}
	}
}
