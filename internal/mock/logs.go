package mock

import (
	"context"
	"fmt"
	"time"

	"github.com/osesantos/bobiverse/internal/game"
)

// DeviceLogs invents a short, stable log for any device, newest first.
func (f *Feed) DeviceLogs(_ context.Context, code string) ([]game.Event, error) {
	msgs := []struct{ name, msg string }{
		{"mining_cycle_complete", "Mining cycle complete: +6 units released to the location"},
		{"device_cruise_arrived", "Arrived at SOL-BELT-1"},
		{"device_cruise_departed", "Cruising to SOL-BELT-1"},
		{"device_deployed", "Deployed from the vessel hold"},
	}
	var out []game.Event
	for i, m := range msgs {
		at := f.born.Add(-time.Duration(i*90+30) * time.Second)
		out = append(out, game.Event{ID: fmt.Sprintf("%s-%d", code, i), Name: m.name, Category: "device", DeviceCode: code,
			Summary: m.msg, Detail: m.msg, Fields: [][2]string{{"location", "SOL-BELT-1"}}, CreatedAt: at})
	}
	return out, nil
}
