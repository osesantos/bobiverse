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

// cyl is a tube along +x from c, with n struts between its end rings.
func cyl(c vec, r, length float64, n int) mesh {
	m := ring(c, r, 'x', n).add(ring(vec{c.x + length, c.y, c.z}, r, 'x', n))
	for i := range n {
		if i%2 == 0 {
			m.e = append(m.e, [2]int{i, i + n})
		}
	}
	return m
}

// orb is three crossed rings, a sphere squashed to sy vertically.
func orb(c vec, r, sy float64) mesh {
	m := ring(c, r, 'y', 12)
	for _, a := range []byte{'x', 'z'} {
		o := ring(vec{}, r, a, 12)
		for i := range o.v {
			o.v[i] = vec{c.x + o.v[i].x, c.y + o.v[i].y*sy, c.z + o.v[i].z}
		}
		m = m.add(o)
	}
	return m
}

func join(ms ...mesh) mesh {
	out := mesh{}
	for _, m := range ms {
		out = out.add(m)
	}
	return out
}

// spread repeats part at each offset.
func spread(part func(vec) mesh, at ...vec) mesh {
	out := mesh{}
	for _, p := range at {
		out = out.add(part(p))
	}
	return out
}

// around returns n points on a circle of radius r around the x axis at x.
func around(x, r float64, n int, phase float64) []vec {
	out := make([]vec, n)
	for i := range out {
		a := phase + 2*math.Pi*float64(i)/float64(n)
		out[i] = vec{x, r * math.Cos(a), r * math.Sin(a)}
	}
	return out
}

func grid(xs, zs []float64, y float64) []vec {
	var out []vec
	for _, x := range xs {
		for _, z := range zs {
			out = append(out, vec{x, y, z})
		}
	}
	return out
}

func drive(r float64) func(vec) mesh {
	return func(p vec) mesh { return cone(p, r, -r*1.2) }
}

func post(h float64) func(vec) mesh {
	return func(p vec) mesh { return line(p, vec{p.x, p.y + h, p.z}) }
}

// typeMeshes draw each known device type from its blueprint description; the nose points along +x.
var typeMeshes = map[string]func() mesh{
	// elongated probe: surge engine at the base, spined antennae at the tip, cradle and coolant loops mid-ship
	"heaven_vessel": func() mesh {
		return join(cyl(vec{-1.6, 0, 0}, 0.35, 3.2, 8), cone(vec{-1.6, 0, 0}, 0.45, -0.6), orb(vec{0, 0, 0}, 0.5, 1),
			spread(func(p vec) mesh { return line(vec{1.6, 0, 0}, p) }, vec{2.4, 0.3, 0}, vec{2.4, -0.3, 0}, vec{2.4, 0, 0.3}, vec{2.4, 0, -0.3}))
	},
	// narrow hull, three surge drives at the stern, micro-thrusters mid-frame, matrix at the bow
	"racing_vessel": func() mesh {
		return join(cyl(vec{-1.4, 0, 0}, 0.25, 2.4, 8), cone(vec{1, 0, 0}, 0.25, 1), spread(drive(0.18), around(-1.4, 0.3, 3, 0)...),
			spread(func(p vec) mesh { return line(vec{0, 0, 0}, p) }, vec{0, 0.5, 0}, vec{0, -0.5, 0}, vec{0, 0, 0.5}, vec{0, 0, -0.5}))
	},
	// rounded ablation shield bow, dense flat-bottomed hull, a ring of surge drives around the cargo door
	"cargo_vessel": func() mesh {
		return join(box(vec{-0.2, 0, 0}, vec{2.2, 1.1, 1.3}), ring(vec{0.9, 0, 0}, 0.55, 'x', 12), ring(vec{1.2, 0, 0}, 0.4, 'x', 10),
			ring(vec{1.4, 0, 0}, 0.2, 'x', 8), ring(vec{-1.3, 0, 0}, 0.3, 'x', 10), spread(drive(0.14), around(-1.3, 0.45, 6, 0)...))
	},
	// wide long hull of reinforced holds, a bank of surge drives at the stern, gantries on both sides
	"cargo_freighter": func() mesh {
		return join(box(vec{}, vec{3, 0.8, 1.6}), box(vec{-0.5, 0, 0}, vec{1, 0.8, 1.6}), box(vec{0.5, 0, 0}, vec{1, 0.8, 1.6}),
			spread(drive(0.2), grid([]float64{-1.5}, []float64{-0.5, 0, 0.5}, 0)...),
			spread(func(p vec) mesh { return line(p, vec{p.x, p.y + 0.4, p.z * 1.6}) }, grid([]float64{-0.8, 0, 0.8}, []float64{-0.8, 0.8}, 0.4)...))
	},
	// print bays and storage pallets around a structural spine, booms reaching out
	"autofactory": func() mesh {
		return join(box(vec{}, vec{3.2, 0.2, 0.2}), spread(func(p vec) mesh { return box(p, vec{0.6, 0.5, 0.5}) }, grid([]float64{-1.1, 0, 1.1}, []float64{-0.5, 0.5}, 0)...),
			line(vec{0.5, 0.1, 0}, vec{1.2, 0.9, 0.3}), line(vec{-0.6, 0.1, 0}, vec{-1.4, 0.8, -0.3}), box(vec{1.7, 0, 0}, vec{0.2, 0.7, 0.7}))
	},
	// rugged floating computer: boards, heat pipes sticking out
	"ami_mining_controller": func() mesh {
		return join(box(vec{}, vec{1.2, 0.9, 0.9}), box(vec{0, 0.55, 0}, vec{0.9, 0.05, 0.7}), box(vec{0, -0.55, 0}, vec{0.9, 0.05, 0.7}),
			spread(func(p vec) mesh { return line(p, vec{p.x * 1.6, p.y, p.z * 1.6}) }, grid([]float64{-0.6, 0.6}, []float64{-0.45, 0.45}, 0.2)...))
	},
	// insulated frame, tight-beam laser at the prow, antenna jutting at an awkward angle
	"ami_transport_controller": func() mesh {
		return join(box(vec{}, vec{1.2, 0.7, 0.7}), cyl(vec{0.6, 0, 0}, 0.12, 0.9, 6), ring(vec{1.5, 0, 0}, 0.2, 'x', 8),
			line(vec{0, 0.35, 0.35}, vec{-0.4, 1, 0.9}), ring(vec{-0.4, 1, 0.9}, 0.15, 'y', 8))
	},
	// compact slab of stacked circuit planes
	"compute_core": func() mesh {
		return spread(func(p vec) mesh { return box(p, vec{1.4, 0.08, 1}) }, vec{0, -0.3, 0}, vec{0, -0.1, 0}, vec{0, 0.1, 0}, vec{0, 0.3, 0})
	},
	// sealed cube with processor knots folded inside
	"empty_replicant_matrix": matrixCube,
	"replicant_matrix":       matrixCube,
	// tiny core, folded antenna vanes
	"ftl_beacon": func() mesh {
		return join(orb(vec{}, 0.3, 1), spread(func(p vec) mesh { return line(vec{}, p) }, vec{0.6, 0.6, 0}, vec{-0.6, 0.6, 0}, vec{0, 0.6, 0.6}, vec{0, 0.6, -0.6}, vec{0, -0.7, 0}))
	},
	// rack-like cabinet of stacked planes, antenna spines on top
	"ftl_relay": func() mesh {
		return join(box(vec{}, vec{0.8, 1.6, 0.8}), spread(func(p vec) mesh { return box(p, vec{0.8, 0.01, 0.8}) }, vec{0, -0.4, 0}, vec{0, 0, 0}, vec{0, 0.4, 0}),
			spread(post(0.6), vec{0.3, 0.8, 0.3}, vec{-0.3, 0.8, -0.3}, vec{0.3, 0.8, -0.3}))
	},
	// flat armour slab with interlocking flanges
	"hull_plate": func() mesh {
		return join(box(vec{}, vec{1.6, 0.12, 1.2}), box(vec{0.85, 0.08, 0}, vec{0.1, 0.12, 1.2}), box(vec{0, 0.08, 0.65}, vec{1.6, 0.12, 0.1}))
	},
	// metal box, a pair of sensor lenses on top, an articulated arm either side
	"maintenance_drone": func() mesh {
		arm := func(z float64) mesh {
			return join(line(vec{0, 0, z}, vec{0.3, -0.1, z * 1.8}), line(vec{0.3, -0.1, z * 1.8}, vec{0.7, -0.3, z * 1.6}))
		}
		return join(box(vec{}, vec{0.8, 0.8, 0.8}), spread(post(0.25), vec{0.2, 0.4, 0.15}, vec{0.2, 0.4, -0.15}),
			ring(vec{0.2, 0.7, 0.15}, 0.1, 'x', 6), ring(vec{0.2, 0.7, -0.15}, 0.1, 'x', 6), arm(0.4), arm(-0.4))
	},
	// oblate spheroid with a concave base and a small cruise drive underneath
	"matrix_container": func() mesh {
		return join(orb(vec{}, 0.9, 0.55), ring(vec{0, 0.35, 0}, 0.65, 'y', 12), ring(vec{0, -0.35, 0}, 0.45, 'y', 10), cone(vec{0, -0.55, 0}, 0.15, -0.3))
	},
	// circular frame with six robotic arms tipped with cutting heads
	"mining_drone": func() mesh {
		return join(ring(vec{-0.5, 0, 0}, 0.5, 'x', 12), ring(vec{-0.7, 0, 0}, 0.3, 'x', 8),
			spread(func(p vec) mesh {
				tip := vec{p.x + 0.9, p.y * 1.4, p.z * 1.4}
				return join(line(p, tip), cone(tip, 0.06, 0.2))
			}, around(-0.5, 0.5, 6, 0)...))
	},
	// enormous structural cage, hardpoints on every surface, engines behind
	"mobile_fleet": func() mesh {
		return join(box(vec{}, vec{2.6, 1.4, 1.4}), box(vec{}, vec{0.9, 1.4, 1.4}),
			line(vec{-1.3, -0.7, -0.7}, vec{1.3, 0.7, 0.7}), line(vec{-1.3, 0.7, -0.7}, vec{1.3, -0.7, 0.7}),
			spread(drive(0.25), grid([]float64{-1.3}, []float64{-0.4, 0.4}, 0.35)...), spread(drive(0.25), grid([]float64{-1.3}, []float64{-0.4, 0.4}, -0.35)...))
	},
	// reinforced hull, three-by-three hardpoints on the deck, twin surge drives, radiator flanks
	"surge_carrier": func() mesh {
		return join(box(vec{}, vec{2.2, 0.5, 1.4}), spread(post(0.3), grid([]float64{-0.6, 0, 0.6}, []float64{-0.45, 0, 0.45}, 0.25)...),
			spread(drive(0.2), vec{-1.1, 0, 0.35}, vec{-1.1, 0, -0.35}), box(vec{0, 0, 1}, vec{1.6, 0.05, 0.5}), box(vec{0, 0, -1}, vec{1.6, 0.05, 0.5}))
	},
	// flat oblong slab, one clamp on top, a surge drive folded underneath
	"surge_plate": func() mesh {
		return join(box(vec{}, vec{1.6, 0.12, 0.7}), post(0.3)(vec{0, 0.06, 0}), ring(vec{0, 0.4, 0}, 0.15, 'y', 8), cone(vec{-0.6, -0.15, 0}, 0.12, -0.3))
	},
	// open frame, four hardpoints round a central surge drive, vanes on the sides
	"surge_platform": func() mesh {
		return join(box(vec{}, vec{1.6, 0.3, 1.6}), cyl(vec{-0.3, 0, 0}, 0.25, 0.6, 8), spread(post(0.35), grid([]float64{-0.55, 0.55}, []float64{-0.55, 0.55}, 0.15)...),
			box(vec{0, 0, 1.05}, vec{1.2, 0.04, 0.5}), box(vec{0, 0, -1.05}, vec{1.2, 0.04, 0.5}))
	},
	// light chassis, lenses and sensor cores, three attitude thrusters
	"survey_drone": func() mesh {
		return join(box(vec{}, vec{0.6, 0.3, 0.6}), ring(vec{0.4, 0, 0}, 0.22, 'x', 10), ring(vec{0.5, 0, 0}, 0.12, 'x', 8), orb(vec{0, 0.35, 0}, 0.15, 1),
			spread(drive(0.08), around(-0.3, 0.3, 3, math.Pi/2)...))
	},
	// syringe: two rows of ten hoppers, antenna spine at the tip, cruise drive at the rear
	"transport_drone": func() mesh {
		x := make([]float64, 10)
		for i := range x {
			x[i] = -1 + float64(i)*0.22
		}
		return join(cyl(vec{-1.2, 0, 0}, 0.12, 2.4, 6), spread(func(p vec) mesh { return ring(p, 0.1, 'y', 4) }, grid(x, []float64{-0.22, 0.22}, 0)...),
			line(vec{1.2, 0, 0}, vec{2, 0, 0}), cone(vec{-1.2, 0, 0}, 0.15, -0.3))
	},
	// heavy frame wrapped in a helix of hoppers, twin cruise drives
	"transport_hauler": func() mesh {
		var hoppers []vec
		for i := range 40 {
			a := float64(i) * 0.55
			hoppers = append(hoppers, vec{-1.2 + float64(i)*0.06, 0.55 * math.Cos(a), 0.55 * math.Sin(a)})
		}
		return join(cyl(vec{-1.3, 0, 0}, 0.3, 2.6, 8), spread(func(p vec) mesh { return ring(p, 0.07, 'x', 4) }, hoppers...),
			spread(drive(0.18), vec{-1.3, 0, 0.25}, vec{-1.3, 0, -0.25}))
	},
}

func matrixCube() mesh {
	return join(box(vec{}, vec{1, 1, 1}), box(vec{}, vec{0.5, 0.5, 0.5}), orb(vec{}, 0.15, 1))
}

// deviceMesh draws a known type from its description, and anything else from its features.
func deviceMesh(d game.Device) mesh {
	if f, ok := typeMeshes[d.Type]; ok {
		return f()
	}
	return featureMesh(d)
}

// featureMesh builds a model from the device's features, so every type, even new ones, gets a fitting shape.
func featureMesh(d game.Device) mesh {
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
