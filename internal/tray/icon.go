package tray

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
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
	inkColor   = color.NRGBA{R: 24, G: 28, B: 38, A: 255}
	creamColor = color.NRGBA{R: 242, G: 232, B: 208, A: 255}
	mintColor  = color.NRGBA{R: 113, G: 201, B: 166, A: 255}
	coralColor = color.NRGBA{R: 224, G: 122, B: 95, A: 255}
	mutedColor = color.NRGBA{R: 108, G: 112, B: 134, A: 255}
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

func drawIcon(size int, state string) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	s := float64(size)
	cx, cy := s/2, s/2+1.2
	headR := s * 0.38

	// Ears.
	fillTriangle(img, pt{s * 0.18, s * 0.44}, pt{s * 0.26, s * 0.10}, pt{s * 0.48, s * 0.32}, creamColor)
	fillTriangle(img, pt{s * 0.82, s * 0.44}, pt{s * 0.74, s * 0.10}, pt{s * 0.52, s * 0.32}, creamColor)
	fillTriangle(img, pt{s * 0.26, s * 0.36}, pt{s * 0.30, s * 0.19}, pt{s * 0.42, s * 0.32}, color.NRGBA{R: 224, G: 154, B: 154, A: 255})
	fillTriangle(img, pt{s * 0.74, s * 0.36}, pt{s * 0.70, s * 0.19}, pt{s * 0.58, s * 0.32}, color.NRGBA{R: 224, G: 154, B: 154, A: 255})

	// Head.
	fillCircle(img, cx, cy, headR, creamColor)
	// Dark mask around the face's top to separate from the ears.
	fillCircle(img, cx, cy+s*0.06, headR*0.78, inkColor)

	// Eyes.
	eyeY := cy - s*0.01
	eyeR := s * 0.075
	fillCircle(img, cx-s*0.15, eyeY, eyeR, creamColor)
	fillCircle(img, cx+s*0.15, eyeY, eyeR, creamColor)
	fillCircle(img, cx-s*0.15, eyeY, eyeR*0.48, inkColor)
	fillCircle(img, cx+s*0.15, eyeY, eyeR*0.48, inkColor)

	// Nose and mouth.
	fillTriangle(img, pt{cx - s*0.04, cy + s*0.12}, pt{cx + s*0.04, cy + s*0.12}, pt{cx, cy + s*0.18}, coralColor)
	line(img, cx, cy+s*0.18, cx, cy+s*0.23, creamColor)
	line(img, cx, cy+s*0.23, cx-s*0.05, cy+s*0.27, creamColor)
	line(img, cx, cy+s*0.23, cx+s*0.05, cy+s*0.27, creamColor)

	// Status dot.
	var dot color.NRGBA
	switch state {
	case "running":
		dot = mintColor
	case "starting", "stopping":
		dot = color.NRGBA{R: 232, G: 184, B: 109, A: 255}
	case "error":
		dot = coralColor
	default:
		dot = mutedColor
	}
	dx, dy := s*0.80, s*0.80
	fillCircle(img, dx, dy, s*0.15, inkColor)
	fillCircle(img, dx, dy, s*0.10, dot)
	return img
}

type pt struct{ x, y float64 }

func fillCircle(img *image.NRGBA, cx, cy, r float64, c color.NRGBA) {
	minX, maxX := int(cx-r-1), int(cx+r+1)
	minY, maxY := int(cy-r-1), int(cy+r+1)
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			dx, dy := float64(x)+0.5-cx, float64(y)+0.5-cy
			if dx*dx+dy*dy <= r*r {
				img.SetNRGBA(x, y, c)
			}
		}
	}
}

func fillTriangle(img *image.NRGBA, a, b, c pt, col color.NRGBA) {
	minX := int(min3(a.x, b.x, c.x)) - 1
	maxX := int(max3(a.x, b.x, c.x)) + 1
	minY := int(min3(a.y, b.y, c.y)) - 1
	maxY := int(max3(a.y, b.y, c.y)) + 1
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			p := pt{float64(x) + 0.5, float64(y) + 0.5}
			if pointInTriangle(p, a, b, c) {
				img.SetNRGBA(x, y, col)
			}
		}
	}
}

func pointInTriangle(p, a, b, c pt) bool {
	d1 := sign(p, a, b)
	d2 := sign(p, b, c)
	d3 := sign(p, c, a)
	hasNeg := d1 < 0 || d2 < 0 || d3 < 0
	hasPos := d1 > 0 || d2 > 0 || d3 > 0
	return !(hasNeg && hasPos)
}

func sign(p1, p2, p3 pt) float64 {
	return (p1.x-p3.x)*(p2.y-p3.y) - (p2.x-p3.x)*(p1.y-p3.y)
}

func line(img *image.NRGBA, x0, y0, x1, y1 float64, c color.NRGBA) {
	steps := int(max3(abs(x1-x0), abs(y1-y0), 1)) * 2
	for i := 0; i <= steps; i++ {
		t := float64(i) / float64(steps)
		x := x0 + (x1-x0)*t
		y := y0 + (y1-y0)*t
		img.SetNRGBA(int(x), int(y), c)
	}
}

func min3(a, b, c float64) float64 {
	if a < b && a < c {
		return a
	}
	if b < c {
		return b
	}
	return c
}

func max3(a, b, c float64) float64 {
	if a > b && a > c {
		return a
	}
	if b > c {
		return b
	}
	return c
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// argb32 converts NRGBA pixels into the network-byte-order ARGB32 format used
// by StatusNotifierItem IconPixmap.
func argb32(img *image.NRGBA) []byte {
	b := img.Bounds()
	out := make([]byte, 0, b.Dx()*b.Dy()*4)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.NRGBAAt(x, y)
			var p [4]byte
			binary.BigEndian.PutUint32(p[:], uint32(c.A)<<24|uint32(c.R)<<16|uint32(c.G)<<8|uint32(c.B))
			out = append(out, p[:]...)
		}
	}
	return out
}

const iconSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64">
  <path d="M10 28 16 6 30 20Z" fill="#f2e8d0"/>
  <path d="M54 28 48 6 34 20Z" fill="#f2e8d0"/>
  <path d="M15 22 18 12 24 20Z" fill="#e09a9a"/>
  <path d="M49 22 46 12 40 20Z" fill="#e09a9a"/>
  <circle cx="32" cy="35" r="20" fill="#f2e8d0"/>
  <circle cx="32" cy="38" r="16" fill="#181c26"/>
  <circle cx="25" cy="34" r="3.2" fill="#f2e8d0"/>
  <circle cx="39" cy="34" r="3.2" fill="#f2e8d0"/>
  <circle cx="25" cy="34" r="1.6" fill="#181c26"/>
  <circle cx="39" cy="34" r="1.6" fill="#181c26"/>
  <path d="M29 42h6l-3 3z" fill="#e07a5f"/>
  <path d="M32 45v3m0 0-3 2m3-2 3 2" stroke="#f2e8d0" stroke-width="1.2" fill="none"/>
  <circle cx="52" cy="52" r="7" fill="#181c26"/>
  <circle cx="52" cy="52" r="4" fill="#71c9a6"/>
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
	write(filepath.Join(base, "scalable", "apps", "kitten-meta.svg"), []byte(iconSVG))
	for _, size := range []int{32, 64, 128} {
		var buf bytes.Buffer
		if err := png.Encode(&buf, drawIcon(size, "running")); err == nil {
			write(filepath.Join(base, strconv.Itoa(size)+"x"+strconv.Itoa(size), "apps", "kitten-meta.png"), buf.Bytes())
		}
	}
	if changed {
		if _, err := exec.LookPath("gtk-update-icon-cache"); err == nil {
			_ = exec.Command("gtk-update-icon-cache", "-f", "-t", base).Run()
		}
	}
}
