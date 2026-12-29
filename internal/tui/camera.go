package tui

import "math"

type vec struct{ x, y, z float64 }

const (
	tilt = 0.45 // radians the model leans towards the viewer
	dist = 9.0  // camera distance; larger is flatter perspective
)

// project rotates p around the vertical axis by angle, applies the tilt, and returns unit-scale screen coordinates.
func project(p vec, angle float64) (float64, float64) {
	c := camera(p, angle)
	return c.x / (c.z + dist), c.y / (c.z + dist)
}

// fitScale sizes a model by its widest reach over a whole turn, so it fills the canvas without pulsing as it spins.
func fitScale(pts []vec, w, h int) float64 {
	rx, ry := 1e-6, 1e-6
	for i := range 16 {
		a := float64(i) * math.Pi / 8
		for _, p := range pts {
			x, y := project(p, a)
			rx, ry = max(rx, math.Abs(x)), max(ry, math.Abs(y))
		}
	}
	return min(0.95*float64(w)/2/rx, 0.95*float64(h)/2/ry)
}
