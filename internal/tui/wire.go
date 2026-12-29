package tui

import (
	"math"
	"slices"
	"strings"

	"github.com/osesantos/bobiverse/internal/game"
)

type vec struct{ x, y, z float64 }

// mesh is a wireframe: points and the edges between them.
type mesh struct {
	v []vec
	e [][2]int
}

func (m mesh) add(o mesh) mesh {
	base := len(m.v)
	out := mesh{v: append(slices.Clone(m.v), o.v...), e: slices.Clone(m.e)}
	for _, e := range o.e {
		out.e = append(out.e, [2]int{e[0] + base, e[1] + base})
	}
	return out
}

func box(c, s vec) mesh {
	var v []vec
	for _, dx := range []float64{-1, 1} {
		for _, dy := range []float64{-1, 1} {
			for _, dz := range []float64{-1, 1} {
				v = append(v, vec{c.x + dx*s.x/2, c.y + dy*s.y/2, c.z + dz*s.z/2})
			}
		}
	}
	return mesh{v: v, e: [][2]int{{0, 1}, {2, 3}, {4, 5}, {6, 7}, {0, 2}, {1, 3}, {4, 6}, {5, 7}, {0, 4}, {1, 5}, {2, 6}, {3, 7}}}
}

// ring is a circle of n points around axis "x", "y" or "z".
func ring(c vec, r float64, axis byte, n int) mesh {
	m := mesh{}
	for i := range n {
		a := 2 * math.Pi * float64(i) / float64(n)
		p := map[byte]vec{'x': {0, r * math.Cos(a), r * math.Sin(a)}, 'y': {r * math.Cos(a), 0, r * math.Sin(a)}, 'z': {r * math.Cos(a), r * math.Sin(a), 0}}[axis]
		m.v = append(m.v, vec{c.x + p.x, c.y + p.y, c.z + p.z})
		m.e = append(m.e, [2]int{i, (i + 1) % n})
	}
	return m
}

// cone points along +x from base c to tip, with a ring base.
func cone(c vec, r, length float64) mesh {
	m := ring(c, r, 'x', 8)
	m.v = append(m.v, vec{c.x + length, c.y, c.z})
	for i := range 8 {
		if i%2 == 0 {
			m.e = append(m.e, [2]int{i, 8})
		}
	}
	return m
}

func line(a, b vec) mesh { return mesh{v: []vec{a, b}, e: [][2]int{{0, 1}}} }

// deviceMesh builds a model from the device's features, so every type, even new ones, gets a fitting shape.
func deviceMesh(d game.Device) mesh {
	size := map[bool]vec{true: {2.4, 1.0, 1.2}, false: {1.2, 0.6, 0.8}}[d.Host || strings.Contains(d.Type, "vessel") || strings.Contains(d.Type, "factory")]
	m := box(vec{}, size)
	hx, hy, hz := size.x/2, size.y/2, size.z/2
	has := func(f string) bool { return slices.Contains(d.Features, f) }
	if has("mine") {
		m = m.add(cone(vec{hx, 0, 0}, hy*0.8, 0.8))
	}
	if has("cruise") {
		m = m.add(ring(vec{-hx - 0.1, 0, hz * 0.5}, hy*0.35, 'x', 8)).add(ring(vec{-hx - 0.1, 0, -hz * 0.5}, hy*0.35, 'x', 8))
	}
	if has("surge") {
		m = m.add(ring(vec{}, max(hy, hz)*1.6, 'x', 16))
	}
	if has("survey") || has("system_scan") || has("census") {
		m = m.add(line(vec{0, hy, 0}, vec{0, hy + 0.4, 0})).add(ring(vec{0, hy + 0.5, 0}, 0.35, 'y', 10))
	}
	if has("print") {
		m = m.add(line(vec{hx * 0.4, hy, hz}, vec{hx * 0.4, hy + 0.5, hz + 0.3})).add(line(vec{hx * 0.4, hy + 0.5, hz + 0.3}, vec{hx * 0.9, hy + 0.3, hz + 0.5}))
	}
	if has("cradle") {
		c := vec{-hx * 0.3, -hy - 0.35, 0}
		m = m.add(ring(c, 0.35, 'x', 10)).add(ring(c, 0.35, 'y', 10)).add(ring(c, 0.35, 'z', 10))
	}
	if has("stow") {
		m = m.add(box(vec{-hx * 0.2, hy + 0.01, 0}, vec{size.x * 0.4, 0.02, size.z * 0.6}))
	}
	if has("ami") || has("relay") {
		m = m.add(line(vec{-hx * 0.6, hy, -hz * 0.6}, vec{-hx * 0.6, hy + 0.9, -hz * 0.6}))
	}
	return m
}

// braille draws on a grid of dots, two wide and four tall per terminal cell.
type braille struct {
	w, h int
	dots [][]bool
}

func newBraille(cols, rows int) *braille {
	b := &braille{w: cols * 2, h: rows * 4, dots: make([][]bool, rows*4)}
	for i := range b.dots {
		b.dots[i] = make([]bool, cols*2)
	}
	return b
}

func (b *braille) set(x, y int) {
	if x >= 0 && y >= 0 && x < b.w && y < b.h {
		b.dots[y][x] = true
	}
}

// lineTo draws a straight dot line between two points (Bresenham).
func (b *braille) lineTo(x0, y0, x1, y1 int) {
	dx, dy := abs(x1-x0), -abs(y1-y0)
	sx, sy := sign(x1-x0), sign(y1-y0)
	err := dx + dy
	for {
		b.set(x0, y0)
		if x0 == x1 && y0 == y1 {
			return
		}
		if e2 := 2 * err; e2 >= dy {
			err += dy
			x0 += sx
		} else {
			err += dx
			y0 += sy
		}
	}
}

// String maps each 2×4 block of dots to one braille character.
func (b *braille) String() string {
	bits := [4][2]rune{{0x01, 0x08}, {0x02, 0x10}, {0x04, 0x20}, {0x40, 0x80}}
	var out strings.Builder
	for row := 0; row < b.h; row += 4 {
		if row > 0 {
			out.WriteByte('\n')
		}
		for col := 0; col < b.w; col += 2 {
			r := rune(0x2800)
			for dy := range 4 {
				for dx := range 2 {
					if b.dots[row+dy][col+dx] {
						r |= bits[dy][dx]
					}
				}
			}
			out.WriteRune(r)
		}
	}
	return out.String()
}

const (
	tilt = 0.45 // radians the model leans towards the viewer
	dist = 9.0  // camera distance; larger is flatter perspective
)

// project rotates p around the vertical axis by angle, applies the tilt, and returns unit-scale screen coordinates.
func project(p vec, angle float64) (float64, float64) {
	sinA, cosA := math.Sin(angle), math.Cos(angle)
	sinT, cosT := math.Sin(tilt), math.Cos(tilt)
	x, z := p.x*cosA-p.z*sinA, p.x*sinA+p.z*cosA
	y, z := p.y*cosT-z*sinT, p.y*sinT+z*cosT
	return x / (z + dist), y / (z + dist)
}

// fitScale sizes the model by its widest reach over a whole turn, so it fills the canvas without pulsing as it spins.
func fitScale(m mesh, w, h int) float64 {
	rx, ry := 1e-6, 1e-6
	for i := range 16 {
		a := float64(i) * math.Pi / 8
		for _, p := range m.v {
			x, y := project(p, a)
			rx, ry = max(rx, math.Abs(x)), max(ry, math.Abs(y))
		}
	}
	return min(0.95*float64(w)/2/rx, 0.95*float64(h)/2/ry)
}

// renderMesh draws the wireframe spun by angle onto a cols×rows braille canvas.
func renderMesh(m mesh, angle float64, cols, rows int) string {
	b := newBraille(cols, rows)
	s := fitScale(m, b.w, b.h)
	pts := make([][2]int, len(m.v))
	for i, p := range m.v {
		x, y := project(p, angle)
		pts[i] = [2]int{b.w/2 + int(x*s), b.h/2 - int(y*s)}
	}
	for _, e := range m.e {
		a, c := pts[e[0]], pts[e[1]]
		b.lineTo(a[0], a[1], c[0], c[1])
	}
	return b.String()
}

func abs(v int) int { return max(v, -v) }

func sign(v int) int {
	switch {
	case v > 0:
		return 1
	case v < 0:
		return -1
	}
	return 0
}
