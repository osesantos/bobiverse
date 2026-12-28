package mock

import (
	"testing"
	"time"
)

func TestSnapshotAdvancesAndIsolates(t *testing.T) {
	t0 := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	f := New(1, t0)

	a := f.Snapshot(t0)
	b := f.Snapshot(t0.Add(3 * time.Minute))

	if !b.Sync.LastSync.After(a.Sync.LastSync) {
		t.Fatal("sync time did not advance")
	}
	if b.Sync.EventsSeen <= a.Sync.EventsSeen {
		t.Fatal("no new events after 3 minutes")
	}
	a.Inventory["structural"] = -1
	a.Replicants[0].Devices[0].Code = "MUTATED"
	if c := f.Snapshot(t0.Add(3 * time.Minute)); c.Inventory["structural"] < 0 || c.Replicants[0].Devices[0].Code == "MUTATED" {
		t.Fatal("snapshot shares memory with the feed")
	}
}

func TestDeterministic(t *testing.T) {
	t0 := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	a := New(7, t0).Snapshot(t0.Add(time.Minute))
	b := New(7, t0).Snapshot(t0.Add(time.Minute))
	if a.Sync.StreamCursor != b.Sync.StreamCursor || a.Inventory["carbon"] != b.Inventory["carbon"] {
		t.Fatal("same seed produced different universes")
	}
}
