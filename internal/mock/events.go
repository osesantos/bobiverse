package mock

import (
	"context"
	"strings"

	"github.com/osesantos/bobiverse/internal/game"
)

// LocationEvents gives the second planet of every system one open mission, so the EVENTS popup works without a token.
func (f *Feed) LocationEvents(_ context.Context, code string) ([]game.Mission, error) {
	if !strings.HasSuffix(code, "-2") {
		return nil, nil
	}
	return []game.Mission{{Designation: code + "-EVT-001", Location: code, Title: "Electronics Shortage", Tier: 1, Status: "active",
		Category: "resource_trade", Broadcast: "...our communication networks are degrading. Any vessel carrying refined conductors, please respond...",
		Description: "A civilisation's conductive material reserves are exhausted.",
		Needs:       []game.Need{{Resource: "conductive", Required: 250}, {Resource: "silicates", Required: 100}},
		RewardXP:    500, RewardResources: map[string]int{"rares": 350}}}, nil
}
