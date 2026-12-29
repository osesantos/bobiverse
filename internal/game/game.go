// Package game holds the read-only view of the fleet that clients render.
package game

import (
	"fmt"
	"time"
)

// Resource names come from the Replicant Space docs; the list is not yet complete.
var Resources = []string{"structural", "conductive", "carbon", "silicates", "volatiles", "rares"}

type Activity string

const (
	Idle      Activity = "idle"
	Traveling Activity = "traveling"
	Mining    Activity = "mining"
	Printing  Activity = "printing"
	Scanning  Activity = "scanning"
	Repairing Activity = "repairing"
)

// Task is a timed job with a known ETA, as travel and print responses report.
type Task struct {
	Label     string
	StartedAt time.Time
	EndsAt    time.Time
}

// Progress returns the fraction of the task done at now, clamped to [0, 1].
func (t Task) Progress(now time.Time) float64 {
	total := t.EndsAt.Sub(t.StartedAt)
	if total <= 0 {
		return 1
	}
	return min(max(float64(now.Sub(t.StartedAt))/float64(total), 0), 1)
}

type Device struct {
	Code     string
	Type     string
	Location string
	Activity Activity
	Resource string
	Host     bool     // the vessel hosting the replicant
	Commands []string // the server's available_commands; nil when unknown

	Status    string  // the API's own status text, such as "mining (carbon)"
	Capacity  float64 // operational capacity 0..1, or Unknown; drops with wear
	Features  []string
	CargoUsed int
	CargoCap  int
	StowUsed  int
	StowCap   int
	Mined     int
	Directive string // AMI directive status, for controllers
	// DirectiveName is the running directive, from AMI digests; Manager is the controller that adopted this device.
	DirectiveName string
	Manager       string
	Tags          []string
	Description   string
	Task          *Task
}

// Unknown marks a gauge the data source cannot fill, such as energy from the live API.
const Unknown = -1.0

type Replicant struct {
	Code     string
	Name     string
	Location string
	Star     string
	Activity Activity
	Hull     float64
	Energy   float64 // Unknown when the source has no value
	Task     *Task
	Devices  []Device
	// Destination is where a travelling replicant is heading: a star or any location in one.
	Destination string
	// From is the star a replicant left, while mid-surge it is in no star (Star is empty).
	From string
}

// Need is one requirement of a mission: how much of a resource is delivered and how much it takes.
type Need struct {
	Resource       string
	Have, Required int
}

// Mission is a location event: a civilisation's request with requirements and rewards.
type Mission struct {
	Designation     string
	Location        string
	Title           string
	Type            string
	Category        string
	Status          string
	Broadcast       string
	Description     string
	Tier            int
	Met             bool
	Needs           []Need
	RewardXP        int
	RewardResources map[string]int
	RewardItems     []string    // blueprints and devices
	RewardOther     [][2]string // anything else the rewards list, such as civilisation points
}

// Event mirrors the shared envelope of /v1/events and the SSE stream.
type Event struct {
	ID         string
	Name       string
	Category   string
	DeviceCode string
	Star       string
	Location   string
	Summary    string
	Detail     string      // full text for the message popup; may span many lines
	Fields     [][2]string // extra label/value pairs shown in the popup header, in order
	MessageID  int64       // inbox message behind a message event, 0 when none
	Mission    *Mission    // the location event inside the payload, when there is one
	CreatedAt  time.Time
}

type Star struct {
	Designation string
	X, Y        float64 // projected onto the map, 0..1
	LX, LY      float64 // galactic position in light years
	Explored    bool
	Visited     bool
}

type Sync struct {
	Source       string
	Connected    bool
	LastSync     time.Time
	APICalls     int
	CacheHits    int
	CacheMisses  int
	RateUsed     int // reads in the last minute
	RateLimit    int
	ActionsUsed  int // writes in the last minute
	ActionLimit  int
	EventsSeen   int
	StreamCursor string
	LastError    string
}

// HitRatio returns cache hits over all lookups, or 0 with no lookups yet.
func (s Sync) HitRatio() float64 {
	if total := s.CacheHits + s.CacheMisses; total > 0 {
		return float64(s.CacheHits) / float64(total)
	}
	return 0
}

type Objective struct {
	Title string
	Done  bool
}

// Blueprint is a device the account knows how to print; Cost is per resource.
type Blueprint struct {
	DeviceType  string
	Short       string
	Description string
	Features    []string
	Directives  []string
	PrintTime   time.Duration
	Cost        map[string]int
	Cargo       int
	Stow        int
	Attach      int
}

// Snapshot is everything a client needs to draw one frame.
type Snapshot struct {
	Account    string
	Replicants []Replicant
	Inventory  map[string]int
	// LocalInventory is resources per location; printing draws only on the printer's location.
	LocalInventory map[string]map[string]int
	Blueprints     []Blueprint
	Stars          []Star
	Events         []Event
	Objectives     []Objective
	Sync           Sync
}

// Duration reads like the game's own docs: "45s", "3m 20s", "1h 20m", "4h".
func Duration(d time.Duration) string {
	h, m, s := int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60
	switch {
	case h > 0 && m > 0:
		return fmt.Sprintf("%dh %dm", h, m)
	case h > 0:
		return fmt.Sprintf("%dh", h)
	case m > 0 && s > 0:
		return fmt.Sprintf("%dm %ds", m, s)
	case m > 0:
		return fmt.Sprintf("%dm", m)
	}
	return fmt.Sprintf("%ds", s)
}
