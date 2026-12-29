package mock

import (
	"time"

	"github.com/osesantos/bobiverse/internal/game"
)

// starterBlueprints is the starter set from https://replicant.space/docs/concepts/blueprints/.
var starterBlueprints = []game.Blueprint{
	{DeviceType: "autofactory", Short: "Large in-system manufacturing rig.", Features: []string{"cruise", "print", "modular"}, PrintTime: 40 * time.Minute,
		Cost: map[string]int{"carbon": 150, "conductive": 400, "rares": 80, "silicates": 200, "structural": 800, "volatiles": 50}},
	{DeviceType: "compute_core", Features: []string{"stow"}, PrintTime: 200 * time.Second,
		Cost: map[string]int{"carbon": 2, "conductive": 35, "rares": 15, "silicates": 55, "structural": 8}},
	{DeviceType: "empty_replicant_matrix", Features: []string{"stow"}, PrintTime: 4 * time.Hour,
		Cost: map[string]int{"carbon": 50, "conductive": 400, "rares": 200, "silicates": 100, "structural": 200, "volatiles": 50}},
	{DeviceType: "ftl_beacon", Features: []string{"stow"}, PrintTime: 100 * time.Second,
		Cost: map[string]int{"conductive": 15, "rares": 5, "silicates": 10, "structural": 20}},
	{DeviceType: "heaven_vessel", Features: []string{"surge", "cruise", "system_scan", "mine", "cradle", "print", "census"}, PrintTime: 8 * time.Hour,
		Cost: map[string]int{"carbon": 400, "conductive": 1000, "rares": 300, "silicates": 500, "structural": 2000, "volatiles": 200}},
	{DeviceType: "matrix_container", Features: []string{"cruise", "cradle"}, PrintTime: 80 * time.Minute,
		Cost: map[string]int{"carbon": 80, "conductive": 200, "rares": 60, "silicates": 100, "structural": 400, "volatiles": 40}},
	{DeviceType: "mining_drone", Short: "Mines a resource at a belt site.", Features: []string{"cruise", "mine", "stow"}, PrintTime: 10 * time.Minute,
		Description: "A sturdy drone with a drill head and a small hold. Point it at a belt site and it releases resources to the location every cycle.",
		Cost:        map[string]int{"carbon": 25, "conductive": 50, "silicates": 25, "structural": 100}},
	{DeviceType: "survey_drone", Features: []string{"cruise", "survey", "stow"}, PrintTime: 5 * time.Minute,
		Cost: map[string]int{"carbon": 10, "conductive": 30, "rares": 5, "silicates": 15, "structural": 60}},
}
