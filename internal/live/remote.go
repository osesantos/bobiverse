package live

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/osesantos/bobiverse/internal/game"
)

// SnapshotPath is the contract bobd must serve: GET returns a game.Snapshot as JSON.
const SnapshotPath = "/api/v1/snapshot"

// Remote polls bobd for snapshots; bobd owns the API budget, cache and sync state.
type Remote struct {
	url   string
	http  *http.Client
	clock func() time.Time

	mu   sync.Mutex
	snap game.Snapshot

	once   sync.Once
	cancel context.CancelFunc
	done   chan struct{}
}

func NewRemote(baseURL string, clock func() time.Time) *Remote {
	r := &Remote{url: strings.TrimRight(baseURL, "/") + SnapshotPath, http: &http.Client{Timeout: 5 * time.Second}, clock: clock, done: make(chan struct{})}
	r.snap.Sync = game.Sync{Source: "bobd", LastError: "connecting to " + baseURL}
	return r
}

func (r *Remote) Snapshot(time.Time) game.Snapshot {
	r.once.Do(r.start)
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.snap
}

func (r *Remote) Close() error {
	r.once.Do(func() { close(r.done) })
	if r.cancel != nil {
		r.cancel()
		<-r.done
	}
	return nil
}

func (r *Remote) start() {
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	go func() {
		defer close(r.done)
		for {
			r.Refresh(ctx)
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
	}()
}

// Refresh polls once; on failure the last snapshot stays and the link is marked down.
func (r *Remote) Refresh(ctx context.Context) {
	s, err := r.get(ctx)
	r.mu.Lock()
	defer r.mu.Unlock()
	if err != nil {
		r.snap.Sync.Connected = false
		r.snap.Sync.LastError = err.Error()
		return
	}
	s.Sync.Source, s.Sync.Connected, s.Sync.LastError = "bobd", true, ""
	r.snap = s
}

func (r *Remote) get(ctx context.Context) (game.Snapshot, error) {
	var s game.Snapshot
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.url, nil)
	if err != nil {
		return s, err
	}
	res, err := r.http.Do(req)
	if err != nil {
		return s, fmt.Errorf("bobd unreachable: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return s, fmt.Errorf("bobd: HTTP %d", res.StatusCode)
	}
	return s, json.NewDecoder(res.Body).Decode(&s)
}
