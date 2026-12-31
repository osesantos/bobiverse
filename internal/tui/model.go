// Package tui is the bobctl terminal command center.
package tui

import (
	"cmp"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/osesantos/bobiverse/internal/commands"
	"github.com/osesantos/bobiverse/internal/game"
	"github.com/osesantos/bobiverse/internal/localstate"
)

const (
	minWidth  = 100
	minHeight = 28
	tickEvery = 250 * time.Millisecond
)

// Feed supplies fleet state without blocking: the mock, the live API, or bobd.
type Feed interface {
	Snapshot(now time.Time) game.Snapshot
}

// Sources builds the feed for a setting and token; it is called again whenever either changes.
type Sources func(cfg localstate.Config, token string) Feed

// ConfigStore persists user settings such as the data source.
type ConfigStore interface {
	Load() (localstate.Config, error)
	Save(localstate.Config) error
}

// ProfileStore persists the non-secret account facts.
type ProfileStore interface {
	Load() (localstate.Profile, error)
	Save(localstate.Profile) error
}

// Local is the on-disk state: settings in ConfigDir, profile in StateDir, cache in CacheDir.
type Local struct {
	ConfigDir string
	Configs   ConfigStore
	StateDir  string
	CacheDir  string
	Profiles  ProfileStore
	Cache     *localstate.Cache
	Reads     localstate.ReadMarks
}

// KeyStore persists the API token outside the repo and outside config files.
type KeyStore interface {
	Load() (string, error)
	Save(token string) error
	Delete() error
}

type tab int

const (
	tabBridge tab = iota
	tabFleet
	tabStarmap
	tabComms
	tabBlueprints
	tabUplink // settings stay last, whatever stations are added
	tabCount
)

var tabNames = [tabCount]string{"BRIDGE", "FLEET", "STARMAP", "COMMS", "BLUEPRINTS", "UPLINK"}

var commsFilters = []string{"all", "system", "travel", "mining", "print", "scan", "multiplayer", "experience"}

type tickMsg time.Time

type Model struct {
	sentDirectives map[string]string // device code → directive bobctl set this session, until a digest names one
	feed           Feed
	sources        Sources
	cfg            localstate.Config
	keys           KeyStore
	api            API
	local          Local
	profile        localstate.Profile
	clock          func() time.Time

	themeDir string
	themes   <-chan struct{}

	snap  game.Snapshot
	now   time.Time
	frame int
	w, h  int

	tab        tab
	sel        int
	starSel    int
	commsAt    int
	commsScope int

	token          string
	keyErr         string
	input          textinput.Model
	editing        bool
	confirmDelete  bool
	acct           *accountForm
	msg            *messageView
	cmdp           *cmdPopup
	sysv           *systemView
	devp           *devicePopup
	evp            *eventsPopup
	bpSel          int
	fleetDev       bool
	devSel         int
	readIDs        []string
	read           map[string]bool
	pendingRead    []int64
	flushScheduled bool
	checking       bool
	status         string
	statusUntil    time.Time
}

// New builds the model; themeDir is the Omarchy state dir, or "" to keep the built-in palette.
func New(sources Sources, keys KeyStore, api API, local Local, clock func() time.Time, themeDir string) *Model {
	usePalette(ResolvePalette(themeDir))
	in := textinput.New()
	in.Placeholder = "paste your Replicant Space API token"
	in.EchoMode = textinput.EchoPassword
	in.EchoCharacter = '•'
	in.CharLimit = 256
	m := &Model{sources: sources, keys: keys, api: api, local: local, clock: clock, input: in, themeDir: themeDir}
	m.now = clock()
	m.cfg, _ = local.Configs.Load()
	m.profile, _ = local.Profiles.Load()
	m.readIDs, _ = local.Reads.Load()
	m.read = make(map[string]bool, len(m.readIDs))
	for _, id := range m.readIDs {
		m.read[id] = true
	}
	m.loadToken()
	return m
}

// loadToken rereads the keyring and swaps the feed when the token changed.
func (m *Model) loadToken() {
	t, err := m.keys.Load()
	changed := m.feed == nil || t != m.token
	m.token, m.keyErr = t, ""
	if err != nil && t == "" {
		m.keyErr = err.Error()
	}
	if changed {
		m.switchFeed()
	}
}

func (m *Model) switchFeed() {
	m.Close()
	m.feed = m.sources(m.cfg, m.token)
	m.snap = m.feed.Snapshot(m.now)
	m.sel, m.starSel, m.commsAt = 0, 0, 0
}

// Close stops the current feed's background work, if it has any.
func (m *Model) Close() {
	if c, ok := m.feed.(io.Closer); ok {
		_ = c.Close()
	}
}

func (m *Model) toggleSource() {
	if m.cfg.Source == localstate.SourceBobd {
		m.cfg.Source = localstate.SourceLocal
	} else {
		m.cfg.Source = localstate.SourceBobd
	}
	err := m.local.Configs.Save(m.cfg)
	m.switchFeed()
	m.flash(err, "Data source: "+strings.ToUpper(m.cfg.Source))
}

func tick() tea.Cmd {
	return tea.Tick(tickEvery, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func (m *Model) Init() tea.Cmd {
	m.themes = watchTheme(m.themeDir)
	var check tea.Cmd
	if m.profile.ReplicantCode == "" {
		check = m.checkToken()
	}
	return tea.Batch(tick(), waitTheme(m.themes), check)
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case themeMsg:
		usePalette(ResolvePalette(m.themeDir))
		return m, waitTheme(m.themes)
	case tickMsg:
		m.now = m.clock()
		m.frame++
		m.snap = m.feed.Snapshot(m.now)
		if m.sysv != nil && !m.sysv.loading && m.frame%systemReloadEvery == 0 {
			m.sysv.locs, m.sysv.locErr = map[string]game.Location{}, map[string]string{}
			return m, tea.Batch(tick(), m.readSystem())
		}
		return m, tick()
	case deviceLogsMsg:
		m.logsLoaded(msg)
	case locationEventsMsg:
		m.eventsLoaded(msg)
	case locationLoadedMsg:
		m.locationLoaded(msg)
	case systemLoadedMsg:
		return m, m.systemLoaded(msg)
	case cmdPreviewMsg, cmdSentMsg:
		m.commandResult(msg)
	case cmdSitesMsg:
		m.sitesLoaded(msg)
	case cmdPlaceMsg:
		m.placeLoaded(msg)
	case flushReadsMsg:
		return m, m.flushReads()
	case markedReadMsg:
		return m, m.markedRead(msg)
	case tokenCheckedMsg:
		m.checking = false
		m.tokenChecked(msg)
	case accountRequestedMsg, accountVerifiedMsg, keyPastedMsg:
		return m, m.accountResult(msg)
	case tea.PasteMsg:
		return m, m.paste(msg)
	case tea.KeyPressMsg:
		if m.acct != nil {
			return m, m.updateAccount(msg)
		}
		if m.cmdp != nil {
			return m, m.updateCommand(msg)
		}
		if m.msg != nil {
			switch k := msg.String(); k {
			case "a":
				if mi := m.msg.ev.Mission; mi != nil {
					m.missionActions(*mi)
				}
			case "esc", "enter", "q":
				m.msg = nil
			default:
				m.scrollMessage(k)
			}
			return m, nil
		}
		if m.devp != nil {
			return m, m.updateDevice(msg.String())
		}
		if m.evp != nil {
			return m, m.updateEvents(msg.String())
		}
		// views underneath popups get keys last, so a popup always owns its keys
		if m.sysv != nil && m.tab == tabStarmap {
			if k := msg.String(); !strings.ContainsAny(k, "123456") || len(k) != 1 {
				return m, m.updateSystem(k)
			}
		}
		if m.editing {
			return m, m.updateInput(msg)
		}
		return m, m.updateKeys(msg.String())
	}
	return m, nil
}

func (m *Model) updateKeys(k string) tea.Cmd {
	if m.confirmDelete {
		m.confirmDelete = false
		if k == "y" {
			m.flash(m.keys.Delete(), "API token removed from the keyring")
			m.loadToken()
		}
		return nil
	}
	if m.tab == tabBlueprints {
		switch k {
		case "a", "enter":
			return m.printBlueprint()
		case "[":
			m.sel = clamp(m.sel-1, len(m.snap.Replicants))
			return nil
		case "]":
			m.sel = clamp(m.sel+1, len(m.snap.Replicants))
			return nil
		}
	}
	if m.tab == tabStarmap && (k == "enter" || k == "a") {
		stars := m.starList()
		if len(stars) == 0 {
			return nil
		}
		st := stars[clamp(m.starSel, len(stars))]
		switch {
		case k == "a":
			return m.travelMenu(st.Designation, st.Designation, fmt.Sprintf("%.1f ly", st.dist))
		case st.Visited || st.Explored:
			return m.openSystem(st.Designation)
		}
		m.flash(fmt.Errorf("%s is uncharted · press a to travel there", st.Designation), "")
		return nil
	}
	if m.tab == tabFleet {
		switch k {
		case "enter":
			if _, ok := m.selected(); ok && !m.fleetDev {
				m.fleetDev, m.devSel = true, 0
			} else if m.fleetDev {
				m.openDevice()
			}
			return nil
		case "esc":
			m.fleetDev = false
			return nil
		case "a":
			m.openCommands()
			return nil
		}
	}
	switch k {
	case "q", "ctrl+c":
		return tea.Quit
	case "tab", "l", "right":
		m.tab, m.fleetDev = (m.tab+1)%tabCount, false
	case "shift+tab", "h", "left":
		m.tab, m.fleetDev = (m.tab+tabCount-1)%tabCount, false
	case "1", "2", "3", "4", "5", "6":
		m.tab = tab(k[0] - '1')
		m.fleetDev = false
	case "j", "down":
		m.move(1)
	case "k", "up":
		m.move(-1)
	case "f":
		if m.tab == tabComms {
			m.commsScope = (m.commsScope + 1) % len(commsFilters)
			m.commsAt = 0
		}
	case "enter", "a":
		if m.tab == tabComms && k == "enter" {
			return m.openMessage()
		}
		if m.tab == tabUplink {
			m.editing = true
			m.input.SetValue("")
			return m.input.Focus()
		}
	case "s":
		if m.tab == tabUplink {
			m.toggleSource()
		}
	case "r":
		if m.tab == tabUplink {
			return m.openAccount()
		}
	case "d":
		if m.tab == tabUplink && m.token != "" {
			m.confirmDelete = true
		}
	}
	return nil
}

func (m *Model) move(d int) {
	switch m.tab {
	case tabFleet:
		if r, ok := m.selected(); ok && m.fleetDev {
			m.devSel = clamp(m.devSel+d, len(r.Devices))
			return
		}
		m.sel, m.devSel = clamp(m.sel+d, len(m.snap.Replicants)), 0
	case tabBridge:
		m.sel = clamp(m.sel+d, len(m.snap.Replicants))
	case tabBlueprints:
		m.bpSel = clamp(m.bpSel+d, len(m.snap.Blueprints))
	case tabStarmap:
		m.starSel = clamp(m.starSel+d, len(m.starList()))
	case tabComms:
		m.commsAt = clamp(m.commsAt+d, len(m.filteredEvents()))
	}
}

func clamp(i, n int) int { return min(max(i, 0), max(n-1, 0)) }

// paste routes bracketed-paste text, which Bubble Tea v2 sends apart from key presses, to the focused input.
func (m *Model) paste(msg tea.PasteMsg) tea.Cmd {
	var cmd tea.Cmd
	switch {
	case m.cmdp != nil:
		p := m.cmdp
		switch {
		case p.busy:
		case p.stage == stageForm && p.cmd.Args[p.focus].Kind != commands.Resource:
			p.inputs[p.focus], cmd = p.inputs[p.focus].Update(msg)
		case p.stage == stageReview && p.cmd.Tier == commands.Irreversible:
			p.confirm, cmd = p.confirm.Update(msg)
		}
	case m.acct != nil:
		f := m.acct
		if i := f.focus - f.fieldOffset(); !f.busy && i >= 0 {
			f.inputs[i], cmd = f.inputs[i].Update(msg)
		}
	case m.editing:
		m.input, cmd = m.input.Update(msg)
	}
	return cmd
}

func (m *Model) updateInput(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		m.editing = false
		m.input.Blur()
		m.input.SetValue("")
		return nil
	case "enter":
		m.editing = false
		m.input.Blur()
		err := m.keys.Save(m.input.Value())
		m.input.SetValue("")
		m.flash(err, "API token stored in the OS keyring, checking it…")
		m.loadToken()
		if err != nil {
			return nil
		}
		return m.checkToken()
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return cmd
}

func (m *Model) flash(err error, ok string) {
	m.status = ok
	if err != nil {
		m.status = "✘ " + err.Error()
	}
	m.statusUntil = m.now.Add(4 * time.Second)
}

func (m *Model) filteredEvents() []game.Event {
	scope := commsFilters[m.commsScope]
	if scope == "all" {
		return m.snap.Events
	}
	var out []game.Event
	for _, e := range m.snap.Events {
		if e.Category == scope {
			out = append(out, e)
		}
	}
	return out
}

type starRow struct {
	game.Star
	dist float64 // light years from the selected replicant's star
}

// starList is every known star, nearest first from the selected replicant's star (or the first visited one).
func (m *Model) starList() []starRow {
	ref := ""
	if r, ok := m.selected(); ok {
		ref = cmp.Or(r.Star, r.From)
	}
	return starsFrom(m.snap.Stars, ref)
}

// starsFrom is every star, nearest first from ref (or the first visited star when ref is unknown).
func starsFrom(stars []game.Star, ref string) []starRow {
	var from game.Star
	for _, st := range stars {
		if st.Designation == ref || ref == "" && st.Visited {
			from, ref = st, st.Designation
		}
	}
	out := make([]starRow, len(stars))
	for i, st := range stars {
		out[i] = starRow{st, math.Hypot(st.LX-from.LX, st.LY-from.LY)}
	}
	slices.SortStableFunc(out, func(a, b starRow) int {
		return cmp.Or(cmp.Compare(a.dist, b.dist), cmp.Compare(a.Designation, b.Designation))
	})
	return out
}
