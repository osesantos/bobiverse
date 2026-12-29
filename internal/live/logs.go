package live

import (
	"context"
	"net/url"
	"strconv"
	"time"

	"github.com/osesantos/bobiverse/internal/game"
)

// Device logs are only read while the LOGS tab is open, and kept briefly.
var ttlLogs = 15 * time.Second

type logsResp struct {
	Events []struct {
		ID         int64          `json:"id"`
		DeviceCode string         `json:"device_code"`
		DeviceType string         `json:"device_type"`
		EventType  string         `json:"event_type"`
		Message    string         `json:"message"`
		Payload    map[string]any `json:"payload"`
		CreatedAt  string         `json:"created_at"`
	} `json:"events"`
}

// DeviceLogs reads the latest 20 log entries for one device through the cache.
func (f *Feed) DeviceLogs(ctx context.Context, code string) ([]game.Event, error) {
	q := url.Values{"latest": {"true"}, "limit": {"20"}}
	r, err := fetch[logsResp](ctx, f, "logs/"+code, "/v1/devices/"+url.PathEscape(code)+"/logs", q, ttlLogs)
	return logEvents(r), err
}

// logEvents maps log entries onto events, newest first; the message is the summary and heads the detail.
func logEvents(r logsResp) []game.Event {
	out := make([]game.Event, 0, len(r.Events))
	for _, e := range r.Events {
		d := detail(e.Payload)
		switch {
		case e.Message != "" && d != "":
			d = e.Message + "\n\n" + d
		case e.Message != "":
			d = e.Message
		}
		out = append(out, game.Event{
			ID: strconv.FormatInt(e.ID, 10), Name: e.EventType, Category: "device", DeviceCode: e.DeviceCode,
			Summary: first(e.Message, summary(e.Payload)), Detail: d, Fields: fields("", "", "", e.Payload),
			CreatedAt: parseTime(e.CreatedAt),
		})
	}
	return out
}
