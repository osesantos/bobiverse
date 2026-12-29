package mock

import (
	"context"
	"strings"

	"github.com/osesantos/bobiverse/internal/game"
)

// Location invents body details from the invented system, so the SYSTEM body panel works without a token.
func (f *Feed) Location(ctx context.Context, code string) (game.Location, error) {
	star, _, _ := strings.Cut(code, "-")
	sys, _ := f.System(ctx, star)
	loc := game.Location{Code: code, Stock: map[string]int{}}
	for _, b := range sys.Bodies {
		if b.Designation != code {
			continue
		}
		switch b.Kind {
		case game.Planet:
			loc.Facts = [][2]string{{"kind", strings.ReplaceAll(b.Type, "_", " ")}, {"gravity", "0.94 g"}, {"surface", "−12 °C"}, {"atmosphere", "yes · 0.61 atm"}}
			loc.LifeStage, loc.Tags = "none", []string{"cratered"}
			for i := range b.Moons {
				loc.Moons = append(loc.Moons, game.Moon{Designation: code + "-" + string(rune('1'+i)), Type: "rocky"})
			}
		case game.Belt:
			loc.Density = b.Density
			loc.Scarcity = [][2]string{{"structural", "rich"}, {"conductive", "moderate"}, {"silicates", "moderate"}, {"carbon", "low"}, {"volatiles", "scarce"}, {"rares", "scarce"}}
		}
	}
	return loc, nil
}
