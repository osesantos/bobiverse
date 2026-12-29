package replicant

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// Documented per-token limits; the budget stays below them to leave headroom for other tools.
const (
	ReadLimit   = 120
	ActionLimit = 60
)

// Budget spaces requests to stay under the per-token limits and stops all calls while a 429 is in force.
// One Budget is shared by every caller of a Client, so the TUI and the live feed draw from the same buckets.
type Budget struct {
	reads, actions *rate.Limiter
	clock          func() time.Time

	mu          sync.Mutex
	pausedUntil time.Time
	readTimes   []time.Time
	actionTimes []time.Time
}

// NewBudget allows at most 100 reads and 50 actions a minute on average; reads may burst to 10, enough for one system.
func NewBudget(clock func() time.Time) *Budget {
	return &Budget{
		reads:   rate.NewLimiter(rate.Every(600*time.Millisecond), 10), // a burst loads a whole system at once
		actions: rate.NewLimiter(rate.Every(1200*time.Millisecond), 3),
		clock:   clock,
	}
}

func isRead(method string) bool { return method == http.MethodGet || method == http.MethodHead }

// wait blocks until the method's bucket allows a request, or refuses while paused by a 429.
func (b *Budget) wait(ctx context.Context, method string) error {
	b.mu.Lock()
	until := b.pausedUntil
	b.mu.Unlock()
	if now := b.clock(); now.Before(until) {
		return &APIError{Status: http.StatusTooManyRequests, Message: fmt.Sprintf("rate limited, waiting %ds", int(until.Sub(now).Seconds()+0.5)), RetryAfter: until.Sub(now), Local: true}
	}
	l := b.actions
	if isRead(method) {
		l = b.reads
	}
	if err := l.Wait(ctx); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if isRead(method) {
		b.readTimes = append(b.readTimes, b.clock())
	} else {
		b.actionTimes = append(b.actionTimes, b.clock())
	}
	return nil
}

func (b *Budget) pause(d time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.pausedUntil = b.clock().Add(max(d, 10*time.Second))
}

// Usage counts the requests sent in the last minute, per bucket.
func (b *Budget) Usage() (reads, actions int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.clock()
	old := func(t time.Time) bool { return now.Sub(t) > time.Minute }
	b.readTimes = slices.DeleteFunc(b.readTimes, old)
	b.actionTimes = slices.DeleteFunc(b.actionTimes, old)
	return len(b.readTimes), len(b.actionTimes)
}
