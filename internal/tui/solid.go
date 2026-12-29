package tui

import (
	"image/color"
	"math"
	"slices"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/osesantos/bobiverse/internal/game"
)

// tri is one face of a solid model; c is the part's base colour before lighting.
type tri struct {
	a, b, c vec
	col     color.Color
}

// solid is a model made of lit faces.
type solid []tri

func quad(a, b, c, d vec, col color.Color) solid { return solid{{a, b, c, col}, {a, c, d, col}} }

func solidBox(c, s vec, col color.Color) solid {
	x0, x1, y0, y1, z0, z1 := c.x-s.x/2, c.x+s.x/2, c.y-s.y/2, c.y+s.y/2, c.z-s.z/2, c.z+s.z/2
	p := func(x, y, z float64) vec { return vec{x, y, z} }
	var out solid
	for _, f := range [][4]vec{
		{p(x0, y0, z1), p(x1, y0, z1), p(x1, y1, z1), p(x0, y1, z1)}, {p(x1, y0, z0), p(x0, y0, z0), p(x0, y1, z0), p(x1, y1, z0)},
		{p(x0, y1, z1), p(x1, y1, z1), p(x1, y1, z0), p(x0, y1, z0)}, {p(x0, y0, z0), p(x1, y0, z0), p(x1, y0, z1), p(x0, y0, z1)},
		{p(x1, y0, z1), p(x1, y0, z0), p(x1, y1, z0), p(x1, y1, z1)}, {p(x0, y0, z0), p(x0, y0, z1), p(x0, y1, z1), p(x0, y1, z0)},
	} {
		out = append(out, quad(f[0], f[1], f[2], f[3], col)...)
	}
	return out
}

// around returns n points on a circle of radius r around c, in the plane normal to axis.
func around(c vec, r float64, axis byte, n int) []vec {
	pts := make([]vec, n)
	for i := range pts {
		a := 2 * math.Pi * float64(i) / float64(n)
		u, v := r*math.Cos(a), r*math.Sin(a)
		pts[i] = map[byte]vec{'x': {c.x, c.y + u, c.z + v}, 'y': {c.x + u, c.y, c.z + v}, 'z': {c.x + u, c.y + v, c.z}}[axis]
	}
	return pts
}

// solidCone points along +x from a disc at c to a tip.
func solidCone(c vec, r, length float64, col color.Color) solid {
	base, tip := around(c, r, 'x', 10), vec{c.x + length, c.y, c.z}
	var out solid
	for i := range base {
		j := (i + 1) % len(base)
		out = append(out, tri{base[i], base[j], tip, col}, tri{base[j], base[i], c, col})
	}
	return out
}

// solidCylinder runs along axis x from c for length.
func solidCylinder(c vec, r, length float64, col color.Color) solid {
	a, b := around(c, r, 'x', 10), around(vec{c.x + length, c.y, c.z}, r, 'x', 10)
	var out solid
	for i := range a {
		j := (i + 1) % len(a)
		out = append(out, quad(a[i], a[j], b[j], b[i], col)...)
	}
	return out
}

// solidRing is a flat band around the x axis, like a surge ring.
func solidRing(r, width float64, col color.Color) solid {
	a, b := around(vec{-width / 2, 0, 0}, r, 'x', 18), around(vec{width / 2, 0, 0}, r, 'x', 18)
	var out solid
	for i := range a {
		j := (i + 1) % len(a)
		out = append(out, quad(a[i], a[j], b[j], b[i], col)...)
	}
	return out
}

func solidSphere(c vec, r float64, col color.Color) solid {
	const rings, segs = 5, 10
	pt := func(i, j int) vec {
		th, ph := math.Pi*float64(i)/rings, 2*math.Pi*float64(j)/segs
		return vec{c.x + r*math.Sin(th)*math.Cos(ph), c.y + r*math.Cos(th), c.z + r*math.Sin(th)*math.Sin(ph)}
	}
	var out solid
	for i := range rings {
		for j := range segs {
			out = append(out, quad(pt(i, j), pt(i, j+1), pt(i+1, j+1), pt(i+1, j), col)...)
		}
	}
	return out
}

// solidDish is an upturned bowl on a mast, for sensors.
func solidDish(c vec, r float64, col color.Color) solid {
	rim, base := around(vec{c.x, c.y + 0.25, c.z}, r, 'y', 10), vec{c.x, c.y, c.z}
	var out solid
	for i := range rim {
		j := (i + 1) % len(rim)
		out = append(out, tri{rim[i], rim[j], base, col}, tri{rim[j], rim[i], base, col})
	}
	return out
}

// deviceSolid builds a model from the device's features, so every type, even new ones, gets a fitting shape,
// with a theme colour per part: hull primary, drill orange, engines blue, surge ring aqua, matrix purple.
func deviceSolid(d game.Device) solid {
	big := d.Host || strings.Contains(d.Type, "vessel") || strings.Contains(d.Type, "factory")
	size := vec{1.2, 0.6, 0.8}
	if big {
		size = vec{2.4, 1.0, 1.2}
	}
	hx, hy, hz := size.x/2, size.y/2, size.z/2
	has := func(f string) bool { return slices.Contains(d.Features, f) }
	m := solidBox(vec{}, size, pal.Primary)
	if has("mine") {
		m = append(m, solidCone(vec{hx, 0, 0}, hy*0.8, 0.8, pal.Orange)...)
	}
	if has("cruise") {
		for _, z := range []float64{hz * 0.5, -hz * 0.5} {
			m = append(m, solidCylinder(vec{-hx - 0.3, 0, z}, hy*0.3, 0.3, pal.Blue)...)
		}
	}
	if has("surge") {
		m = append(m, solidRing(max(hy, hz)*1.6, 0.25, pal.Aqua)...)
	}
	if has("survey") || has("system_scan") || has("census") {
		m = append(m, solidBox(vec{0, hy + 0.2, 0}, vec{0.08, 0.4, 0.08}, pal.Muted)...)
		m = append(m, solidDish(vec{0, hy + 0.4, 0}, 0.35, pal.Fg)...)
	}
	if has("print") {
		m = append(m, solidBox(vec{hx * 0.5, hy + 0.2, hz}, vec{0.12, 0.4, 0.12}, pal.Muted)...)
		m = append(m, solidBox(vec{hx * 0.75, hy + 0.35, hz + 0.15}, vec{0.5, 0.1, 0.1}, pal.Muted)...)
	}
	if has("cradle") {
		m = append(m, solidSphere(vec{-hx * 0.3, -hy - 0.35, 0}, 0.35, pal.Purple)...)
	}
	if has("stow") {
		m = append(m, solidBox(vec{-hx * 0.2, hy + 0.02, 0}, vec{size.x * 0.4, 0.04, size.z * 0.6}, pal.Border)...)
	}
	if has("ami") || has("relay") {
		m = append(m, solidBox(vec{-hx * 0.6, hy + 0.45, -hz * 0.6}, vec{0.06, 0.9, 0.06}, pal.Muted)...)
	}
	return m
}

// camera rotates p into view space: spun by angle around the vertical axis, tilted towards the viewer.
func camera(p vec, angle float64) vec {
	sinA, cosA := math.Sin(angle), math.Cos(angle)
	sinT, cosT := math.Sin(tilt), math.Cos(tilt)
	x, z := p.x*cosA-p.z*sinA, p.x*sinA+p.z*cosA
	y, z := p.y*cosT-z*sinT, p.y*sinT+z*cosT
	return vec{x, y, z}
}

// renderSolid rasterises the model with a depth buffer and one light into half-block cells, two pixels per cell.
func renderSolid(m solid, angle float64, cols, rows int) string {
	w, h := cols, rows*2
	var pts []vec
	for _, t := range m {
		pts = append(pts, t.a, t.b, t.c)
	}
	s := fitScale(pts, w, h)
	px := make([]color.Color, w*h)
	depth := make([]float64, w*h)
	for i := range depth {
		depth[i] = math.Inf(1)
	}
	light := normalize(vec{-0.4, 0.7, -0.6})
	for _, t := range m {
		a, b, c := camera(t.a, angle), camera(t.b, angle), camera(t.c, angle)
		n := normalize(cross(sub(b, a), sub(c, a)))
		lum := 0.3 + 0.7*math.Abs(dot(n, light))
		col := shade(t.col, lum)
		scr := func(p vec) vec {
			f := s / (p.z + dist)
			return vec{float64(w)/2 + p.x*f, float64(h)/2 - p.y*f, p.z}
		}
		fill(scr(a), scr(b), scr(c), w, h, func(x, y int, z float64) {
			if i := y*w + x; z < depth[i] {
				depth[i], px[i] = z, col
			}
		})
	}
	var out strings.Builder
	for row := range rows {
		if row > 0 {
			out.WriteByte('\n')
		}
		for x := range w {
			top, bot := px[(row*2)*w+x], px[(row*2+1)*w+x]
			switch {
			case top != nil && bot != nil:
				out.WriteString(lipgloss.NewStyle().Foreground(top).Background(bot).Render("▀"))
			case top != nil:
				out.WriteString(lipgloss.NewStyle().Foreground(top).Render("▀"))
			case bot != nil:
				out.WriteString(lipgloss.NewStyle().Foreground(bot).Render("▄"))
			default:
				out.WriteByte(' ')
			}
		}
	}
	return out.String()
}

// fill rasterises a screen-space triangle, calling plot with each covered pixel and its interpolated depth.
func fill(a, b, c vec, w, h int, plot func(x, y int, z float64)) {
	minX, maxX := max(int(math.Floor(min(a.x, b.x, c.x))), 0), min(int(math.Ceil(max(a.x, b.x, c.x))), w-1)
	minY, maxY := max(int(math.Floor(min(a.y, b.y, c.y))), 0), min(int(math.Ceil(max(a.y, b.y, c.y))), h-1)
	area := (b.x-a.x)*(c.y-a.y) - (b.y-a.y)*(c.x-a.x)
	if math.Abs(area) < 1e-9 {
		return
	}
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			fx, fy := float64(x)+0.5, float64(y)+0.5
			w0 := ((b.x-fx)*(c.y-fy) - (b.y-fy)*(c.x-fx)) / area
			w1 := ((c.x-fx)*(a.y-fy) - (c.y-fy)*(a.x-fx)) / area
			w2 := 1 - w0 - w1
			if w0 >= 0 && w1 >= 0 && w2 >= 0 {
				plot(x, y, w0*a.z+w1*b.z+w2*c.z)
			}
		}
	}
}

// shade mixes a theme colour towards the background by the light falling on the face.
func shade(c color.Color, lum float64) color.Color {
	t := min(max(lum, 0), 1)
	r1, g1, b1, _ := pal.Bg.RGBA()
	r2, g2, b2, _ := c.RGBA()
	mix := func(a, b uint32) uint8 { return uint8((float64(a>>8)*(1-t) + float64(b>>8)*t) + 0.5) }
	return color.RGBA{mix(r1, r2), mix(g1, g2), mix(b1, b2), 255}
}

func sub(a, b vec) vec     { return vec{a.x - b.x, a.y - b.y, a.z - b.z} }
func dot(a, b vec) float64 { return a.x*b.x + a.y*b.y + a.z*b.z }
func cross(a, b vec) vec   { return vec{a.y*b.z - a.z*b.y, a.z*b.x - a.x*b.z, a.x*b.y - a.y*b.x} }
func normalize(v vec) vec {
	l := math.Sqrt(dot(v, v))
	if l == 0 {
		return v
	}
	return vec{v.x / l, v.y / l, v.z / l}
}
