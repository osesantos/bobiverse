package mock

import (
	"context"
	"fmt"
	"hash/fnv"
	"math/rand/v2"

	"github.com/osesantos/bobiverse/internal/game"
)

// System invents a stable system per star name, so the SYSTEM view works without a token.
func (f *Feed) System(_ context.Context, star string) (game.System, error) {
	h := fnv.New64a()
	_, _ = h.Write([]byte(star))
	rng := rand.New(rand.NewPCG(h.Sum64(), 7))
	s := game.System{
		Star: star, Spectral: []string{"G", "K", "M", "F"}[rng.IntN(4)], TempK: 3500 + rng.IntN(3000),
		HabInner: 0.7 + rng.Float64()*0.3, HabOuter: 1.3 + rng.Float64()*0.4, Scanned: true,
		EntryPoint: star + "-1-L4", Life: rng.IntN(6) == 0, MiningBonus: float64(rng.IntN(3) * 5),
	}
	au := 0.25 + rng.Float64()*0.2
	planets := 3 + rng.IntN(4)
	for i := range planets {
		s.Bodies = append(s.Bodies, game.Body{
			Designation: fmt.Sprintf("%s-%d", star, i+1), Kind: game.Planet, Type: planetType(rng, au, s.HabOuter),
			AU: au, Moons: rng.IntN(4), Habitable: au >= s.HabInner && au <= s.HabOuter, Scanned: rng.IntN(2) == 0, Salvage: rng.IntN(2),
		})
		if i == 1 {
			s.Bodies = append(s.Bodies, game.Body{Designation: star + "-BELT-1", Kind: game.Belt, Type: "asteroid belt", AU: au * 1.25, AUOuter: au * 1.5,
				Density: "dense", Scanned: true, Resources: [][2]string{{"structural", "high"}, {"conductive", "moderate"}, {"silicates", "high"},
					{"carbon", "moderate"}, {"volatiles", "low"}, {"rares", "low"}}})
		}
		au *= 1.6 + rng.Float64()*0.6
	}
	s.Bodies = append(s.Bodies,
		game.Body{Designation: star + "-KUIPER", Kind: game.Kuiper, Type: "kuiper", AU: 20 + rng.Float64()*25},
		game.Body{Designation: star + "-OORT", Kind: game.Oort, Type: "oort", AU: 1500 + rng.Float64()*2000})
	if rng.IntN(3) == 0 {
		s.Stations = []string{star + " Waystation"}
	}
	return s, nil
}

// planetType keeps rocky worlds inside the habitable zone's outer edge and giants beyond it.
func planetType(rng *rand.Rand, au, habOuter float64) string {
	if au <= habOuter {
		return []string{"terrestrial", "ocean", "desert"}[rng.IntN(3)]
	}
	return []string{"gas_giant", "ice_giant"}[rng.IntN(2)]
}
