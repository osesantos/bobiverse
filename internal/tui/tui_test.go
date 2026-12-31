package tui

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/osesantos/bobiverse/internal/commands"
	"github.com/osesantos/bobiverse/internal/game"
	"github.com/osesantos/bobiverse/internal/localstate"
	"github.com/osesantos/bobiverse/internal/mock"
	"github.com/osesantos/bobiverse/internal/replicant"
)

type memKeys struct{ token string }

func (k *memKeys) Load() (string, error) {
	if k.token == "" {
		return "", errors.New("no api token stored")
	}
	return k.token, nil
}
func (k *memKeys) Save(t string) error { k.token = strings.TrimSpace(t); return nil }
func (k *memKeys) Delete() error       { k.token = ""; return nil }

// stubAccounts is an in-memory Accounts; it never touches the network.
type stubAccounts struct {
	calls     []string
	err       error
	verifyErr error
	meErr     error
	markErr   error
	marked    [][]int64
	posts     []posted
	postErr   error
}

type posted struct {
	method string
	path   string
	body   map[string]any
}

func (a *stubAccounts) Send(_ context.Context, _, method, path string, body, out any) error {
	b, _ := body.(map[string]any)
	a.posts = append(a.posts, posted{method: method, path: path, body: b})
	if a.postErr != nil {
		return a.postErr
	}
	if o, ok := out.(*map[string]any); ok {
		*o = map[string]any{"status": "ok", "dry_run": b["dry_run"] == true}
	}
	return nil
}

func (a *stubAccounts) MarkRead(_ context.Context, _ string, ids []int64) error {
	a.marked = append(a.marked, ids)
	return a.markErr
}

func (a *stubAccounts) Register(_ context.Context, email, name, tz string) (string, error) {
	a.calls = append(a.calls, "register "+email+" "+name+" "+tz)
	return "Verification email sent.", a.err
}

func (a *stubAccounts) Recover(_ context.Context, email string) (string, error) {
	a.calls = append(a.calls, "recover "+email)
	return "If that email exists, a verification link has been sent", a.err
}

func (a *stubAccounts) Verify(_ context.Context, link string) (replicant.Verification, error) {
	a.calls = append(a.calls, "verify "+replicant.VerificationToken(link))
	if a.verifyErr != nil {
		return replicant.Verification{}, a.verifyErr
	}
	return replicant.Verification{Token: "stub-token-1234", ReplicantName: "bob-1", ReplicantCode: "C2AF4A82"}, a.err
}

func (a *stubAccounts) Me(_ context.Context, token string) (replicant.Me, error) {
	a.calls = append(a.calls, "me "+token)
	if a.meErr != nil {
		return replicant.Me{}, a.meErr
	}
	me := replicant.Me{Email: "bob@example.com", Name: "Bob", Timezone: "Europe/London"}
	me.Replicants = append(me.Replicants, struct {
		Code string `json:"replicant_code"`
		Name string `json:"name"`
		Star string `json:"current_star"`
	}{Code: "C2AF4A82", Name: "bob-1", Star: "SOL"})
	return me, nil
}

// drain runs a command chain synchronously, skipping timers and batches, like the Bubble Tea loop would.
func drain(m *Model, cmd tea.Cmd) {
	for cmd != nil && (m.checking || (m.acct != nil && m.acct.busy) || (m.cmdp != nil && (m.cmdp.busy || m.cmdp.loadingSites)) || (m.sysv != nil && (m.sysv.loading || len(m.sysv.fetching) > 0)) || (m.devp != nil && m.devp.loading) || (m.evp != nil && m.evp.loading)) {
		msg := cmd()
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, sub := range batch {
				drain(m, sub)
			}
			return
		}
		switch msg.(type) {
		case accountRequestedMsg, accountVerifiedMsg, keyPastedMsg, tokenCheckedMsg, markedReadMsg, cmdPreviewMsg, cmdSentMsg, cmdSitesMsg, cmdPlaceMsg, systemLoadedMsg, deviceLogsMsg, locationLoadedMsg, locationEventsMsg:
			_, cmd = m.Update(msg)
		default:
			return
		}
	}
}

// send types each key, then runs a pending account request synchronously, the way Bubble Tea would.
func send(m *Model, keys ...string) {
	for _, k := range keys {
		var msg tea.KeyPressMsg
		switch k {
		case "enter":
			msg = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "esc":
			msg = tea.KeyPressMsg{Code: tea.KeyEscape}
		case "tab":
			msg = tea.KeyPressMsg{Code: tea.KeyTab}
		case "right":
			msg = tea.KeyPressMsg{Code: tea.KeyRight}
		case "down":
			msg = tea.KeyPressMsg{Code: tea.KeyDown}
		case "left":
			msg = tea.KeyPressMsg{Code: tea.KeyLeft}
		case "up":
			msg = tea.KeyPressMsg{Code: tea.KeyUp}
		default:
			r := []rune(k)[0]
			msg = tea.KeyPressMsg{Code: r, Text: k}
		}
		_, cmd := m.Update(msg)
		drain(m, cmd)
	}
}

func typeText(m *Model, s string) { send(m, strings.Split(s, "")...) }

// lastSource records what mockSources was last asked to build.
var lastSource struct {
	cfg   localstate.Config
	token string
}

func mockSources(cfg localstate.Config, token string) Feed {
	lastSource.cfg, lastSource.token = cfg, token
	return mock.New(1, t0)
}

var t0 = time.Date(2026, 12, 28, 22, 0, 0, 0, time.UTC)

func testLocal(dir string) Local {
	cache := filepath.Join(dir, "cache")
	return Local{Reads: localstate.ReadMarks{Dir: dir}, ConfigDir: dir, Configs: localstate.Configs{Dir: dir}, StateDir: dir, CacheDir: cache, Profiles: localstate.Profiles{Dir: dir}, Cache: localstate.NewCache(cache, func() time.Time { return t0 })}
}

func newModel(t *testing.T, keys *memKeys) *Model {
	return newModelIn(t.TempDir(), keys)
}

func newModelIn(dir string, keys *memKeys) *Model {
	m := New(mockSources, keys, &stubAccounts{}, testLocal(dir), func() time.Time { return t0 }, "")
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	return m
}

func press(m *Model, keys ...string) {
	for _, k := range keys {
		var msg tea.KeyPressMsg
		switch k {
		case "enter":
			msg = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "esc":
			msg = tea.KeyPressMsg{Code: tea.KeyEscape}
		default:
			r := []rune(k)[0]
			msg = tea.KeyPressMsg{Code: r, Text: k}
		}
		m.Update(msg)
	}
}

func screen(m *Model) string { return ansi.Strip(m.View().Content) }

func TestEveryTabRendersInsideViewport(t *testing.T) {
	m := newModel(t, &memKeys{})
	for i, name := range tabNames {
		press(m, string(rune('1'+i)))
		out := screen(m)
		if !strings.Contains(out, name) {
			t.Errorf("tab %s: name missing", name)
		}
		lines := strings.Split(out, "\n")
		if len(lines) != 40 {
			t.Errorf("tab %s: %d lines, want 40", name, len(lines))
		}
		for n, l := range lines {
			if w := ansi.StringWidth(l); w > 140 {
				t.Errorf("tab %s line %d: width %d > 140", name, n, w)
			}
		}
	}
}

func TestStoreTokenNeverShowsIt(t *testing.T) {
	keys := &memKeys{}
	m := newModel(t, keys)
	press(m, "6", "enter")
	if !m.editing {
		t.Fatal("enter on UPLINK did not open the token input")
	}
	press(m, strings.Split("fake-token-for-test-9876", "")...)
	if strings.Contains(screen(m), "fake-token") {
		t.Fatal("token visible while typing")
	}
	press(m, "enter")
	if keys.token != "fake-token-for-test-9876" {
		t.Fatalf("keystore got %q", keys.token)
	}
	out := screen(m)
	if strings.Contains(out, "fake-token") || !strings.Contains(out, "9876") {
		t.Fatal("token should show masked, last 4 only")
	}
}

func TestDeleteTokenNeedsConfirmation(t *testing.T) {
	keys := &memKeys{token: "abcdefgh"}
	m := newModel(t, keys)
	press(m, "6", "d", "n")
	if keys.token == "" {
		t.Fatal("deleted without confirmation")
	}
	press(m, "d", "y")
	if keys.token != "" {
		t.Fatal("confirmed delete did not remove the token")
	}
}

func TestEscCancelsInputWithoutSaving(t *testing.T) {
	keys := &memKeys{}
	m := newModel(t, keys)
	press(m, "6", "enter", "x", "y", "esc")
	if keys.token != "" || m.editing {
		t.Fatal("esc should cancel without saving")
	}
}

func TestTooSmall(t *testing.T) {
	m := newModel(t, &memKeys{})
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 20})
	if !strings.Contains(screen(m), "too small") {
		t.Fatal("expected too-small notice")
	}
}

func omarchyFixture(t *testing.T, colors string) string {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "theme"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "theme", "colors.toml"), []byte(colors), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func hexOf(c color.Color) string {
	r, g, b, _ := c.RGBA()
	return fmt.Sprintf("#%02x%02x%02x", r>>8, g>>8, b>>8)
}

func TestOmarchyPaletteMapsColors(t *testing.T) {
	dir := omarchyFixture(t, `accent = "#ff9f0a"
background = "#1c1c1e"
foreground = "#f5f5f7"
red = "#ff5f4a"
`)
	p := ResolvePalette(dir)
	for name, got := range map[string]color.Color{"#ff9f0a": p.Primary, "#f5f5f7": p.Fg, "#ff5f4a": p.Red} {
		if hexOf(got) != name {
			t.Errorf("want %s, got %s", name, hexOf(got))
		}
	}
	if hexOf(p.Green) != "#ff9f0a" {
		t.Error("a missing colour should fall back to accent")
	}
}

func TestOmarchyPaletteFallsBackToGruvbox(t *testing.T) {
	if hexOf(ResolvePalette(t.TempDir()).Primary) != hexOf(Gruvbox.Primary) {
		t.Error("no colors.toml should give gruvbox")
	}
	bad := omarchyFixture(t, `accent = "orange"
background = "#000000"
foreground = "#ffffff"
`)
	if hexOf(ResolvePalette(bad).Primary) != hexOf(Gruvbox.Primary) {
		t.Error("an invalid accent should give gruvbox")
	}
}

func TestThemeSwitchRepaints(t *testing.T) {
	dir := omarchyFixture(t, `accent = "#111111"
background = "#000000"
foreground = "#ffffff"
`)
	m := New(mockSources, &memKeys{}, &stubAccounts{}, testLocal(t.TempDir()), func() time.Time { return t0 }, dir)
	if hexOf(pal.Primary) != "#111111" {
		t.Fatal("startup palette not taken from Omarchy")
	}
	_ = os.WriteFile(filepath.Join(dir, "theme", "colors.toml"), []byte(`accent = "#222222"
background = "#000000"
foreground = "#ffffff"
`), 0o644)
	m.Update(themeMsg{})
	if hexOf(pal.Primary) != "#222222" {
		t.Fatal("theme switch did not repaint")
	}
	usePalette(Gruvbox)
}

func stub(m *Model) *stubAccounts { return m.api.(*stubAccounts) }

func TestRegisterThenVerifyStoresToken(t *testing.T) {
	keys := &memKeys{}
	m := newModel(t, keys)
	send(m, "6", "r")
	if m.acct == nil || m.acct.mode != modeCreate {
		t.Fatal("r without a token should open the popup in create mode")
	}
	if !strings.Contains(screen(m), "CREATE ACCOUNT") || !strings.Contains(screen(m), "Timezone") {
		t.Fatal("create form not shown")
	}
	send(m, "tab")
	typeText(m, "bob@example.com")
	send(m, "tab")
	typeText(m, "Bob")
	send(m, "tab", "enter")
	if got := stub(m).calls; len(got) != 1 || !strings.HasPrefix(got[0], "register bob@example.com Bob ") {
		t.Fatalf("calls = %v", got)
	}
	if m.acct.stage != stageVerify || !strings.Contains(screen(m), "Verification link") {
		t.Fatal("did not move to the verify stage")
	}
	typeText(m, "https://api.replicant.space/v1/accounts/verify/abc")
	send(m, "enter")
	if keys.token != "stub-token-1234" || m.acct != nil {
		t.Fatalf("token %q stored, popup open %v", keys.token, m.acct != nil)
	}
	if out := screen(m); strings.Contains(out, "stub-token") || !strings.Contains(out, "C2AF4A82") {
		t.Fatal("token must stay hidden, replicant code should show")
	}
}

func TestToggleSwitchesToRotateForm(t *testing.T) {
	m := newModel(t, &memKeys{})
	send(m, "6", "r", "tab")
	typeText(m, "bob@example.com")
	send(m, "tab", "tab", "tab", "tab")
	m.acct.focus = 0
	send(m, "right")
	if m.acct.mode != modeRotate || len(m.acct.inputs) != 1 {
		t.Fatal("toggle did not switch to the rotate form")
	}
	if m.acct.value("Email") != "bob@example.com" {
		t.Fatal("email should survive the toggle")
	}
	out := screen(m)
	if strings.Contains(out, "Timezone") || !strings.Contains(out, "invalidates your current token") {
		t.Fatal("rotate form should drop name/timezone and warn")
	}
	send(m, "tab", "enter")
	if got := stub(m).calls; len(got) != 1 || got[0] != "recover bob@example.com" {
		t.Fatalf("calls = %v", got)
	}
}

func TestRotateIsDefaultWithToken(t *testing.T) {
	m := newModel(t, &memKeys{token: "existing"})
	send(m, "6", "r")
	if m.acct.mode != modeRotate {
		t.Fatal("with a stored token the popup should open on rotate")
	}
}

func TestInvalidEmailNeverCallsAPI(t *testing.T) {
	m := newModel(t, &memKeys{})
	send(m, "6", "r", "tab")
	typeText(m, "not-an-email")
	send(m, "tab", "tab", "enter")
	if len(stub(m).calls) != 0 || !strings.Contains(screen(m), "valid email") {
		t.Fatal("validation should block the request")
	}
}

func TestAPIErrorKeepsPopupOpen(t *testing.T) {
	m := newModel(t, &memKeys{})
	stub(m).err = errors.New("duplicate email")
	send(m, "6", "r", "tab")
	typeText(m, "bob@example.com")
	send(m, "tab")
	typeText(m, "Bob")
	send(m, "tab", "enter")
	if m.acct == nil || m.acct.stage != stageRequest || !strings.Contains(screen(m), "duplicate email") {
		t.Fatal("an API error should show in the popup and stay on the request stage")
	}
}

func TestEscClosesPopup(t *testing.T) {
	m := newModel(t, &memKeys{})
	send(m, "6", "r", "esc")
	if m.acct != nil {
		t.Fatal("esc should close the popup")
	}
}

func registerBob(m *Model) {
	send(m, "6", "r", "tab")
	typeText(m, "bob@example.com")
	send(m, "tab")
	typeText(m, "Bob")
	send(m, "tab", "enter")
}

func TestRequestSavesProfileAndResumesAfterRestart(t *testing.T) {
	dir := t.TempDir()
	m := newModelIn(dir, &memKeys{})
	registerBob(m)

	saved, _ := localstate.Profiles{Dir: dir}.Load()
	if saved.Email != "bob@example.com" || saved.Name != "Bob" {
		t.Fatalf("profile = %+v", saved)
	}

	restarted := newModelIn(dir, &memKeys{})
	send(restarted, "6")
	if !strings.Contains(screen(restarted), "waiting for verification") {
		t.Fatal("UPLINK should show the pending email")
	}
	send(restarted, "r")
	if restarted.acct.stage != stageVerify || !strings.Contains(screen(restarted), "bob@example.com") {
		t.Fatal("a pending request should reopen at the verify step")
	}
	send(restarted, "up")
	if restarted.acct.stage != stageRequest || restarted.acct.value("Email") != "bob@example.com" {
		t.Fatal("up should go back to the form with the email kept")
	}
}

func TestVerifySavesReplicantButNeverTheToken(t *testing.T) {
	dir := t.TempDir()
	m := newModelIn(dir, &memKeys{})
	registerBob(m)
	typeText(m, "abc")
	send(m, "enter")

	saved, _ := localstate.Profiles{Dir: dir}.Load()
	if saved.ReplicantCode != "C2AF4A82" || saved.VerifiedAt.IsZero() {
		t.Fatalf("profile = %+v", saved)
	}
	var p pendingAccount
	if _, ok, _ := m.local.Cache.Get(pendingKey, &p); ok {
		t.Fatal("pending request should be cleared after verify")
	}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if b, _ := os.ReadFile(path); strings.Contains(string(b), "stub-token") {
			t.Errorf("API token written to %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	send(m, "6")
	if !strings.Contains(screen(m), "bob-1 C2AF4A82") {
		t.Fatal("UPLINK should show the verified replicant")
	}
}

func TestPopupPrefillsFromProfile(t *testing.T) {
	dir := t.TempDir()
	_ = localstate.Profiles{Dir: dir}.Save(localstate.Profile{Email: "bob@example.com", Name: "Bob"})
	m := newModelIn(dir, &memKeys{})
	send(m, "6", "r")
	if m.acct.value("Email") != "bob@example.com" || m.acct.value("Name") != "Bob" {
		t.Fatal("popup should prefill email and name from the profile")
	}
}

func paste(m *Model, s string) { m.Update(tea.PasteMsg{Content: s}) }

func TestPasteIntoVerifyField(t *testing.T) {
	keys := &memKeys{}
	m := newModel(t, keys)
	registerBob(m)
	paste(m, "https://api.replicant.space/v1/accounts/verify/abc")
	if got := m.acct.inputs[0].Value(); got != "https://api.replicant.space/v1/accounts/verify/abc" {
		t.Fatalf("pasted value = %q", got)
	}
	send(m, "enter")
	if keys.token != "stub-token-1234" {
		t.Fatal("pasted link did not verify")
	}
}

func TestPasteIntoRequestFields(t *testing.T) {
	m := newModel(t, &memKeys{})
	send(m, "6", "r", "tab")
	paste(m, "bob@example.com")
	if m.acct.value("Email") != "bob@example.com" {
		t.Fatalf("email = %q", m.acct.value("Email"))
	}
}

func TestPasteIgnoredOnToggle(t *testing.T) {
	m := newModel(t, &memKeys{})
	send(m, "6", "r")
	paste(m, "junk")
	if m.acct.value("Email") != "" {
		t.Fatal("paste on the toggle row should go nowhere")
	}
}

func TestPasteTokenDirectly(t *testing.T) {
	keys := &memKeys{}
	m := newModel(t, keys)
	press(m, "6", "enter")
	paste(m, "fake-token-pasted-5678")
	press(m, "enter")
	if keys.token != "fake-token-pasted-5678" {
		t.Fatalf("token = %q", keys.token)
	}
}

func TestPastedTokenIsCheckedAndFillsProfile(t *testing.T) {
	dir := t.TempDir()
	keys := &memKeys{}
	m := newModelIn(dir, keys)
	registerBob(m)
	send(m, "esc", "enter")
	typeText(m, "fake-token-typed-1111")
	send(m, "enter")
	if keys.token != "fake-token-typed-1111" {
		t.Fatalf("token = %q", keys.token)
	}
	saved, _ := localstate.Profiles{Dir: dir}.Load()
	if saved.ReplicantCode != "C2AF4A82" || saved.VerifiedAt.IsZero() {
		t.Fatalf("profile = %+v", saved)
	}
	if strings.Contains(screen(m), "waiting for verification") {
		t.Fatal("a working token should clear the pending state")
	}
	var p pendingAccount
	if _, ok, _ := m.local.Cache.Get(pendingKey, &p); ok {
		t.Fatal("pending request should be gone")
	}
}

func TestAPIKeyPastedIntoVerifyIsAccepted(t *testing.T) {
	keys := &memKeys{}
	m := newModel(t, keys)
	stub(m).verifyErr = &replicant.APIError{Status: 404, Message: "Not Found"}
	registerBob(m)
	paste(m, "fake-api-key-9ZOx")
	send(m, "enter")
	if keys.token != "fake-api-key-9ZOx" || m.acct != nil {
		t.Fatalf("token %q, popup open %v", keys.token, m.acct != nil)
	}
	if !strings.Contains(screen(m), "API key itself") {
		t.Fatal("should explain that the key was stored")
	}
}

func TestBadVerifyInputExplainsWhatToPaste(t *testing.T) {
	keys := &memKeys{}
	m := newModel(t, keys)
	stub(m).verifyErr = &replicant.APIError{Status: 410, Message: "expired"}
	stub(m).meErr = &replicant.APIError{Status: 401, Message: "Unauthorized"}
	registerBob(m)
	paste(m, "garbage")
	send(m, "enter")
	if keys.token != "" || m.acct == nil || !strings.Contains(screen(m), "paste the API key") {
		t.Fatal("should keep the popup open with a hint, and store nothing")
	}
}

func TestRejectedTokenAsksToRotate(t *testing.T) {
	m := newModel(t, &memKeys{token: "old"})
	stub(m).meErr = &replicant.APIError{Status: 401}
	drain(m, m.checkToken())
	if !strings.Contains(screen(m), "rotate it") {
		t.Fatal("a 401 should tell the user to rotate")
	}
}

func TestStartupChecksTokenOnlyWhenProfileIsIncomplete(t *testing.T) {
	dir := t.TempDir()
	m := newModelIn(dir, &memKeys{token: "stored"})
	if m.checkToken() == nil || m.profile.ReplicantCode != "" {
		t.Fatal("a stored token with an empty profile should be checked")
	}
	drain(m, m.checkToken())
	if m.profile.ReplicantCode != "C2AF4A82" {
		t.Fatal("startup check should fill the profile")
	}
}

func TestSourceSwitchPersistsAndRebuildsFeed(t *testing.T) {
	dir := t.TempDir()
	m := newModelIn(dir, &memKeys{token: "tok"})
	if lastSource.cfg.Source != localstate.SourceLocal || lastSource.token != "tok" {
		t.Fatalf("startup source = %+v", lastSource)
	}
	send(m, "6", "s")
	if lastSource.cfg.Source != localstate.SourceBobd || !strings.Contains(screen(m), "via bobd at http://localhost:8080") {
		t.Fatal("s should switch to bobd")
	}
	if cfg, _ := (localstate.Configs{Dir: dir}).Load(); cfg.Source != localstate.SourceBobd {
		t.Fatal("the choice should be saved")
	}
	if newModelIn(dir, &memKeys{token: "tok"}).cfg.Source != localstate.SourceBobd {
		t.Fatal("a restart should keep bobd")
	}
	send(m, "s")
	if lastSource.cfg.Source != localstate.SourceLocal {
		t.Fatal("s again should switch back to local")
	}
}

func TestNewTokenRebuildsFeed(t *testing.T) {
	m := newModel(t, &memKeys{})
	press(m, "6")
	if lastSource.token != "" || !strings.Contains(screen(m), "MOCK data") {
		t.Fatal("without a token UPLINK should say the data is mock")
	}
	press(m, "enter")
	paste(m, "fake-token-abc")
	press(m, "enter")
	if lastSource.token != "fake-token-abc" {
		t.Fatal("storing a token should rebuild the feed with it")
	}
}

func TestUnknownEnergyRendersDash(t *testing.T) {
	if !strings.Contains(ansi.Strip(gaugeOrNA(game.Unknown, 6)), "—") {
		t.Fatal("unknown energy should render a dash")
	}
}

func TestResourceOrderKeepsUnknownTypes(t *testing.T) {
	got := resourceOrder(map[string]int{"carbon": 1, "zeta": 2, "exotics": 3})
	if got[len(got)-2] != "exotics" || got[len(got)-1] != "zeta" || got[0] != "structural" {
		t.Fatalf("order = %v", got)
	}
}

func longEvent() game.Event {
	return game.Event{ID: "9-9", Name: "message.new", Category: "message", Summary: "a long one",
		Detail: strings.Repeat("Bob, the Deltans need help with the gorilloids again. ", 60), CreatedAt: t0}
}

func TestEnterOpensFullMessageWithScroll(t *testing.T) {
	m := newModel(t, &memKeys{})
	m.snap.Events = append([]game.Event{longEvent()}, m.snap.Events...)
	send(m, "4", "enter")
	if m.msg == nil || m.msg.ev.ID != "9-9" {
		t.Fatal("enter on COMMS should open the selected message")
	}
	out := screen(m)
	if !strings.Contains(out, "TRANSMISSION") || !strings.Contains(out, "┃") || !strings.Contains(out, "of ") {
		t.Fatal("a long message should show a scrollbar and position")
	}
	for _, l := range strings.Split(out, "\n") {
		if ansi.StringWidth(l) > 140 {
			t.Fatalf("line wider than the screen: %d", ansi.StringWidth(l))
		}
	}
	send(m, "j", "j")
	if m.msg.offset != 2 {
		t.Fatalf("offset = %d, want 2", m.msg.offset)
	}
	send(m, "G")
	last := m.msg.offset
	send(m, "j")
	if m.msg.offset != last || last == 0 {
		t.Fatal("scrolling should stop at the end")
	}
	send(m, "g", "k")
	if m.msg.offset != 0 {
		t.Fatal("scrolling should stop at the top")
	}
	send(m, "1")
	if m.tab != tabComms {
		t.Fatal("keys must not leak to the tabs while the popup is open")
	}
	send(m, "esc")
	if m.msg != nil {
		t.Fatal("esc should close the popup")
	}
}

func TestShortMessageHasNoScrollbar(t *testing.T) {
	m := newModel(t, &memKeys{})
	m.snap.Events = []game.Event{{ID: "1-1", Name: "mining.started", Category: "mining", Summary: "short", CreatedAt: t0}}
	send(m, "4", "enter")
	if out := screen(m); strings.Contains(out, "┃") || !strings.Contains(out, "short") {
		t.Fatal("a short message should show fully, without a scrollbar")
	}
	send(m, "j")
	if m.msg.offset != 0 {
		t.Fatal("nothing to scroll")
	}
}

func TestScrollbarThumb(t *testing.T) {
	bar := scrollbar(100, 10, 90)
	if ansi.Strip(bar[9]) != "┃" || ansi.Strip(bar[0]) != "│" {
		t.Fatal("at the end the thumb should sit at the bottom")
	}
}

func TestTransmissionHeaderShowsFields(t *testing.T) {
	m := newModel(t, &memKeys{})
	m.snap.Events = []game.Event{{
		ID: "1798499319369-0", Name: "message.new", Category: "message",
		Summary: "Welcome to Replicant Space", Detail: "Welcome to Replicant Space\n\nYour Von Neumann probe is online.",
		Fields:    [][2]string{{"replicant", "46B758F7"}, {"message id", "1424618"}, {"message type", "account"}},
		CreatedAt: t0,
	}}
	send(m, "4", "enter")
	out := screen(m)
	for _, want := range []string{"message id   1424618", "message type account", "replicant    46B758F7", "category     message", "Your Von Neumann probe is online."} {
		if !strings.Contains(out, want) {
			t.Errorf("popup missing %q", want)
		}
	}
	if strings.Count(out, "Welcome to Replicant Space") != 1 {
		t.Error("the title should show once")
	}
	if strings.Contains(out, "device ") || strings.Contains(out, "body=") {
		t.Error("empty device and raw key=value must not show")
	}
}

func inbox(ids ...int64) []game.Event {
	var out []game.Event
	for i, id := range ids {
		out = append(out, game.Event{ID: fmt.Sprint(i, "-0"), Name: "message.new", Category: "message", Summary: fmt.Sprint("msg ", id), MessageID: id, CreatedAt: t0})
	}
	return out
}

// flush runs the batched read-mark flush the way its timer would.
func flush(m *Model) {
	_, cmd := m.Update(flushReadsMsg{})
	drain(m, cmd)
	if cmd != nil {
		m.Update(cmd())
	}
}

func TestOpeningMarksReadAndShowsCheck(t *testing.T) {
	dir := t.TempDir()
	m := newModelIn(dir, &memKeys{})
	m.snap.Events = inbox(0)
	m.snap.Events[0].MessageID = 0
	send(m, "4")
	if strings.Contains(screen(m), "✓") {
		t.Fatal("nothing is read yet")
	}
	send(m, "enter", "esc")
	if !strings.Contains(screen(m), "✓") {
		t.Fatal("an opened message should show ✓")
	}
	if ids, _ := (localstate.ReadMarks{Dir: dir}).Load(); len(ids) != 1 {
		t.Fatal("read mark should be saved")
	}
	again := newModelIn(dir, &memKeys{})
	if !again.read[m.snap.Events[0].ID] {
		t.Fatal("read marks should survive a restart")
	}
}

func TestReadMarksAreBatchedIntoOneAction(t *testing.T) {
	m := newModel(t, &memKeys{token: "tok"})
	m.snap.Events = inbox(11, 22, 33)
	send(m, "4", "enter", "esc", "j", "enter", "esc", "j", "enter", "esc", "k", "enter", "esc")
	if n := len(stub(m).marked); n != 0 {
		t.Fatalf("marks must wait for the batch, sent %d", n)
	}
	if !m.flushScheduled || len(m.pendingRead) != 3 {
		t.Fatalf("pending = %v", m.pendingRead)
	}
	flush(m)
	if got := stub(m).marked; len(got) != 1 || !slices.Equal(got[0], []int64{11, 22, 33}) {
		t.Fatalf("want one POST with every id, got %v", got)
	}
}

func TestRateLimitedBatchIsRequeued(t *testing.T) {
	m := newModel(t, &memKeys{token: "tok"})
	m.snap.Events = inbox(11)
	stub(m).markErr = &replicant.APIError{Status: 429, Local: true}
	send(m, "4", "enter", "esc")
	flush(m)
	if !slices.Equal(m.pendingRead, []int64{11}) || !m.flushScheduled {
		t.Fatalf("a 429 should put the ids back for the next batch, pending = %v", m.pendingRead)
	}
	stub(m).markErr = nil
	flush(m)
	if len(m.pendingRead) != 0 || len(stub(m).marked) != 2 {
		t.Fatal("the next flush should send them")
	}
}

func TestNoSyncWithoutTokenOrInBobdMode(t *testing.T) {
	m := newModel(t, &memKeys{})
	m.snap.Events = inbox(11)
	send(m, "4", "enter", "esc")
	if len(m.pendingRead) != 0 {
		t.Fatal("no token, nothing to sync")
	}
	b := newModel(t, &memKeys{token: "tok"})
	send(b, "6", "s", "4")
	b.snap.Events = inbox(11)
	send(b, "enter", "esc")
	if len(b.pendingRead) != 0 {
		t.Fatal("in bobd mode bobctl must not call the API itself")
	}
}

func TestQuitFlushesPendingMarks(t *testing.T) {
	m := newModel(t, &memKeys{token: "tok"})
	m.snap.Events = inbox(11)
	send(m, "4", "enter", "esc")
	m.FlushReadsNow()
	if len(stub(m).marked) != 1 {
		t.Fatal("quitting should send pending marks")
	}
}

// invalidatingFeed wraps the mock to record which cache keys a command cleared.
type invalidatingFeed struct {
	Feed
	keys []string
}

func (f *invalidatingFeed) Invalidate(keys ...string) { f.keys = append(f.keys, keys...) }

func (f *invalidatingFeed) DeviceLogs(ctx context.Context, code string) ([]game.Event, error) {
	return f.Feed.(DeviceLogSource).DeviceLogs(ctx, code)
}

func (f *invalidatingFeed) Location(ctx context.Context, code string) (game.Location, error) {
	return f.Feed.(LocationSource).Location(ctx, code)
}

func (f *invalidatingFeed) LocationEvents(ctx context.Context, code string) ([]game.Mission, error) {
	return f.Feed.(LocationEventSource).LocationEvents(ctx, code)
}

func (f *invalidatingFeed) System(ctx context.Context, star string) (game.System, error) {
	return f.Feed.(SystemSource).System(ctx, star)
}

func commandModel(t *testing.T) (*Model, *invalidatingFeed) {
	m := newModel(t, &memKeys{token: "tok"})
	f := &invalidatingFeed{Feed: m.feed}
	m.feed = f
	return m, f
}

func TestFleetDrillDownToDevices(t *testing.T) {
	m := newModel(t, &memKeys{})
	send(m, "2")
	if !strings.Contains(screen(m), "enter to select") {
		t.Fatal("level one should invite enter")
	}
	send(m, "enter", "j")
	if !m.fleetDev || m.devSel != 1 {
		t.Fatalf("enter should drill into devices and j move there (dev=%v sel=%d)", m.fleetDev, m.devSel)
	}
	if out := screen(m); !strings.Contains(out, "⬢ host") || !strings.Contains(out, "▸ ⛏ A1B2C3D4") {
		t.Fatal("devices should show the host vessel and the cursor")
	}
	send(m, "esc", "j")
	if m.fleetDev || m.sel != 1 || m.devSel != 0 {
		t.Fatal("esc should go back and j move between replicants again")
	}
}

func TestCommandMenusFollowSelection(t *testing.T) {
	m, _ := commandModel(t)
	send(m, "2", "a")
	if m.cmdp == nil || !slices.Equal(entryNames(m.cmdp.entries), []string{"travel", "scan", "print", "teleport", "transfer", "message", "edit_profile"}) {
		t.Fatal("a on a replicant should list replicant commands")
	}
	send(m, "esc", "enter", "j", "j", "j", "a")
	if m.cmdp == nil || !slices.Equal(entryNames(m.cmdp.entries), []string{"stow", "recall", "start_mining", "travel"}) {
		t.Fatalf("an idle drone offers catalogue ∩ available_commands, got %v", entryNames(m.cmdp.entries))
	}
}

func entryNames(es []cmdEntry) []string {
	var out []string
	for _, e := range es {
		out = append(out, e.cmd.Name)
	}
	return out
}

func names(cs []commands.Command) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Name)
	}
	return out
}

func TestCommandsNeedTokenAndLocal(t *testing.T) {
	m := newModel(t, &memKeys{})
	send(m, "2", "a")
	if m.cmdp != nil || !strings.Contains(screen(m), "add an API token") {
		t.Fatal("no token, no commands")
	}
	b := newModel(t, &memKeys{token: "tok"})
	send(b, "6", "s", "2", "a")
	if b.cmdp != nil || !strings.Contains(screen(b), "BOBD mode") {
		t.Fatal("bobd mode, no direct commands")
	}
}

func TestSafeDeviceCommandSendsOnceAndInvalidates(t *testing.T) {
	m, feed := commandModel(t)
	send(m, "2", "enter", "j", "a")
	typeText(m, "ret")
	send(m, "enter", "right", "right", "right", "enter")
	if m.cmdp.stage != stageReview || !strings.Contains(screen(m), `"resource_type": "carbon"`) {
		t.Fatal("review should show the exact request")
	}
	if len(stub(m).posts) != 0 {
		t.Fatal("nothing may be sent before y")
	}
	send(m, "y")
	p := stub(m).posts
	if len(p) != 1 || p[0].path != "/v1/devices/A1B2C3D4" || p[0].body["command"] != "retarget" || p[0].body["resource_type"] != "carbon" {
		t.Fatalf("posts = %+v", p)
	}
	if m.cmdp.stage != stageDone || !strings.Contains(screen(m), "retarget sent") {
		t.Fatal("the result should show")
	}
	if !slices.Contains(feed.keys, "devices") || !slices.Contains(feed.keys, "replicants/57F0F6C8") {
		t.Fatalf("invalidated = %v", feed.keys)
	}
	send(m, "enter")
	if m.cmdp != nil {
		t.Fatal("enter closes the result")
	}
}

func TestCostlyTravelRunsDryRunFirst(t *testing.T) {
	m, _ := commandModel(t)
	send(m, "2", "a")
	typeText(m, "tra")
	send(m, "enter")
	dest := m.cmdp.args()["destination"]
	send(m, "enter")
	p := stub(m).posts
	if len(p) != 1 || p[0].body["dry_run"] != true || p[0].path != "/v1/replicants/57F0F6C8/travel" {
		t.Fatalf("entering review should run only the dry run, posts = %+v", p)
	}
	if !strings.Contains(screen(m), "Dry run (nothing moved yet)") {
		t.Fatal("the dry run should show")
	}
	send(m, "y")
	p = stub(m).posts
	if len(p) != 2 || p[1].body["dry_run"] != nil || p[1].body["destination"] != dest {
		t.Fatalf("y should send the real travel without dry_run, posts = %+v", p)
	}
}

func TestEscAtReviewSendsNothing(t *testing.T) {
	m, _ := commandModel(t)
	send(m, "2", "a")
	typeText(m, "scan")
	send(m, "enter", "esc")
	if m.cmdp != nil || len(stub(m).posts) != 0 {
		t.Fatal("esc must cancel without sending")
	}
}

func TestMissingArgBlocksReview(t *testing.T) {
	m, _ := commandModel(t)
	send(m, "2", "a")
	typeText(m, "print")
	send(m, "enter", "enter")
	if m.cmdp.stage != stageForm || !strings.Contains(screen(m), "device_type is required") {
		t.Fatal("a required arg should block the review")
	}
}

func TestSendErrorIsShownNotRetried(t *testing.T) {
	m, _ := commandModel(t)
	stub(m).postErr = &replicant.APIError{Status: 400, Message: "Insufficient conductive resource"}
	send(m, "2", "a")
	typeText(m, "scan")
	send(m, "enter", "y")
	if len(stub(m).posts) != 1 || !strings.Contains(screen(m), "Insufficient conductive resource") {
		t.Fatal("an API error should show once, with no retry")
	}
}

func TestFleetColumnsAlign(t *testing.T) {
	m := newModel(t, &memKeys{})
	m.snap.Replicants[1].Energy = game.Unknown
	send(m, "2")
	var taskCols []int
	for _, l := range strings.Split(screen(m), "\n") {
		if i := strings.Index(l, "TASK"); i >= 0 && strings.Contains(l, "ENERGY") {
			taskCols = append(taskCols, ansi.StringWidth(l[:i]))
		}
		if i := strings.Index(l, "T-"); i >= 0 && strings.Contains(l, "Riker") {
			taskCols = append(taskCols, ansi.StringWidth(l[:i])-11)
		}
	}
	if len(taskCols) != 2 || taskCols[0] != taskCols[1] {
		t.Fatalf("TASK header and Riker's task should start in the same column, got %v", taskCols)
	}
}

func TestStarmapOpensSystemView(t *testing.T) {
	m := newModel(t, &memKeys{})
	send(m, "3", "enter")
	if m.sysv == nil || m.sysv.loading || len(m.sysv.sys.Bodies) < 5 {
		t.Fatal("enter on a visited star should load its system")
	}
	out := screen(m)
	for _, want := range []string{"SYSTEM · SOL", "✹", "━", "KUIPER", "habitable", "entry point"} {
		if !strings.Contains(out, want) {
			t.Errorf("system view missing %q", want)
		}
	}
	first := m.sysv.sys.Bodies[0].Designation
	if !strings.Contains(out, first) {
		t.Fatal("the first body should be selected and described")
	}
	send(m, "j", "down")
	if m.sysv.body != 2 || !strings.Contains(screen(m), m.sysv.sys.Bodies[2].Designation) {
		t.Fatal("j and down should move to the next body")
	}
	send(m, "k")
	if m.sysv.body != 1 {
		t.Fatal("k should move to the previous body")
	}
	for _, k := range []string{"right", "l", "tab"} {
		send(m, "3", k)
		if m.tab != tabComms {
			t.Fatalf("%s should switch stations, not bodies", k)
		}
	}
	for _, k := range []string{"left", "h"} {
		send(m, "3", k)
		if m.tab != tabFleet {
			t.Fatalf("%s should switch stations, not bodies", k)
		}
	}
	send(m, "3", "esc")
	if m.sysv != nil {
		t.Fatal("esc should go back to the starmap")
	}
}

func TestSystemViewWithoutSystemSource(t *testing.T) {
	m := newModel(t, &memKeys{})
	m.feed = struct{ Feed }{m.feed}
	send(m, "3", "enter")
	if !strings.Contains(screen(m), "not available from this data source") {
		t.Fatal("a feed without systems should say so")
	}
}

func TestTravelFromSystemIsPrefilled(t *testing.T) {
	m, _ := commandModel(t)
	send(m, "3", "enter", "j", "j")
	body := m.sysv.sys.Bodies[2].Designation
	send(m, "a")
	if m.cmdp == nil || entryNames(m.cmdp.entries)[0] != "travel" {
		t.Fatal("a in the system view should offer travel")
	}
	send(m, "enter", "enter")
	p := stub(m).posts
	if len(p) != 1 || p[0].body["destination"] != body || p[0].body["dry_run"] != true {
		t.Fatalf("travel should be prefilled with %s and dry-run first, posts = %+v", body, p)
	}
}

func TestScanResultOffersSystemAndRefreshesIt(t *testing.T) {
	m, feed := commandModel(t)
	send(m, "2", "a")
	typeText(m, "scan")
	send(m, "enter", "y")
	if !slices.Contains(feed.keys, "systems/SOL") || !strings.Contains(screen(m), "view the system map") {
		t.Fatalf("scan should invalidate the system and offer the map, keys = %v", feed.keys)
	}
	send(m, "v")
	if m.cmdp != nil || m.sysv == nil || m.sysv.star != "SOL" || m.tab != tabStarmap {
		t.Fatal("v should open SOL's system view")
	}
}

func TestLongCommandResultScrolls(t *testing.T) {
	m, _ := commandModel(t)
	send(m, "2", "a")
	typeText(m, "scan")
	send(m, "enter", "y")
	m.cmdp.result = strings.Repeat("line\n", 200)
	out := screen(m)
	if !strings.Contains(out, "j/k scroll") || !strings.Contains(out, "┃") {
		t.Fatal("a long result should scroll with a scrollbar")
	}
	for _, l := range strings.Split(out, "\n") {
		if ansi.StringWidth(l) > 140 {
			t.Fatal("scrolling popup overflowed the screen")
		}
	}
	send(m, "j", "j")
	if m.cmdp.offset != 2 {
		t.Fatalf("offset = %d", m.cmdp.offset)
	}
}

func TestOrreryOrdersBodiesOutwards(t *testing.T) {
	m := newModel(t, &memKeys{})
	m.sysv = &systemView{star: "X", sys: game.System{Star: "X", HabInner: 0.7, HabOuter: 1.2, Bodies: []game.Body{
		{Designation: "X-1", Kind: game.Planet, Type: "terrestrial", AU: 0.08},
		{Designation: "X-BELT-1", Kind: game.Belt, AU: 1.06, AUOuter: 1.6},
		{Designation: "X-KUIPER", Kind: game.Kuiper, AU: 19},
		{Designation: "X-OORT", Kind: game.Oort, AU: 2675},
	}}}
	orbit := strings.Split(ansi.Strip(m.orrery(100)), "\n")[1]
	p, b, k, o := strings.Index(orbit, "●"), strings.Index(orbit, "⁘"), strings.Index(orbit, "┊"), strings.Index(orbit, "⋯")
	if !(0 < p && p < b && b < k && k < o) {
		t.Fatalf("expected planet < belt < kuiper < oort on the line, got %d %d %d %d:\n%s", p, b, k, o, orbit)
	}
}

func TestDevicePopupDetailsAndLogs(t *testing.T) {
	m := newModel(t, &memKeys{})
	send(m, "2", "enter", "j", "enter")
	if m.devp == nil || m.devp.code != "A1B2C3D4" || m.devp.loaded {
		t.Fatal("enter on a device should open its details, without fetching logs yet")
	}
	out := strings.ReplaceAll(screen(m), "\u00a0", " ") // list separators use a non-breaking space
	for _, want := range []string{"DEVICE · A1B2C3D4", "DETAILS", "mining (carbon)", "condition", "cruise · mine · stow", "128 mined", "A sturdy drone with a drill"} {
		if !strings.Contains(out, want) {
			t.Errorf("details missing %q", want)
		}
	}
	send(m, "tab")
	if !m.devp.loaded || len(m.devp.logs) == 0 || !strings.Contains(screen(m), "Mining cycle complete") {
		t.Fatal("tab should load and show the logs")
	}
	send(m, "j", "enter")
	if m.msg == nil || m.msg.ev.Name != "device_cruise_arrived" || !strings.Contains(screen(m), "TRANSMISSION") {
		t.Fatal("enter on a log line should open it in full")
	}
	send(m, "esc")
	if m.msg != nil || m.devp == nil {
		t.Fatal("esc should return from the log entry to the device")
	}
	send(m, "esc")
	if m.devp != nil || !m.fleetDev {
		t.Fatal("esc should close the device and stay on the device list")
	}
}

func TestDetailsFollowTheLiveSnapshot(t *testing.T) {
	m := newModel(t, &memKeys{})
	send(m, "2", "enter", "j", "enter")
	m.snap.Replicants[0].Devices[1].Status = "recalling"
	if !strings.Contains(screen(m), "recalling") {
		t.Fatal("details should reflect the latest snapshot")
	}
	m.snap.Replicants[0].Devices = m.snap.Replicants[0].Devices[:1]
	if !strings.Contains(screen(m), "no longer in your fleet") {
		t.Fatal("a vanished device should say so")
	}
}

func TestDevicePopupOpensCommands(t *testing.T) {
	m, _ := commandModel(t)
	send(m, "2", "enter", "j", "enter", "a")
	if m.devp != nil || m.cmdp == nil || m.cmdp.target != "A1B2C3D4" {
		t.Fatal("a in the device popup should open that device's commands")
	}
}

func TestLogsWithoutSource(t *testing.T) {
	m := newModel(t, &memKeys{})
	m.feed = struct{ Feed }{m.feed}
	send(m, "2", "enter", "enter", "tab")
	if !strings.Contains(screen(m), "not available from this data source") {
		t.Fatal("a feed without logs should say so")
	}
}

func TestLogRefreshInvalidatesCache(t *testing.T) {
	m, feed := commandModel(t)
	send(m, "2", "enter", "enter", "tab", "r")
	if !slices.Contains(feed.keys, "logs/F54FA154") {
		t.Fatalf("r should drop the cached log, keys = %v", feed.keys)
	}
}

func TestCommsColumnsAlignWithoutDevice(t *testing.T) {
	m := newModel(t, &memKeys{})
	m.snap.Events = []game.Event{
		{ID: "1", Name: "experience.gained", Category: "experience", Summary: "SUMMARY-A", CreatedAt: t0},
		{ID: "2", Name: "mining.started", Category: "mining", DeviceCode: "8DADB435", Summary: "SUMMARY-B", CreatedAt: t0},
	}
	send(m, "4")
	var cols []int
	for _, l := range strings.Split(screen(m), "\n") {
		if i := strings.Index(l, "SUMMARY-"); i >= 0 && strings.Contains(l, "●") {
			cols = append(cols, ansi.StringWidth(l[:i]))
		}
	}
	if len(cols) != 2 || cols[0] != cols[1] {
		t.Fatalf("summaries should start in the same column with or without a device, got %v", cols)
	}
}

func TestBlueprintsShowAffordabilityAtLocation(t *testing.T) {
	m := newModel(t, &memKeys{})
	send(m, "5")
	out := screen(m)
	if !strings.Contains(out, "BLUEPRINTS · 8 known") || !strings.Contains(out, "Cost at SOL-BELT-1") {
		t.Fatal("blueprints tab should list the starter set and cost them at Bob-1's location")
	}
	for i, b := range m.snap.Blueprints {
		if b.DeviceType == "mining_drone" {
			m.bpSel = i
		}
	}
	if out := screen(m); !strings.Contains(out, "ready to print here") || !strings.Contains(out, "▸ mining_drone") {
		t.Fatal("Bob-1's belt has enough for a mining drone")
	}
	m.bpSel = 0
	if out := screen(m); !strings.Contains(out, "AUTOFACTORY") || !strings.Contains(out, "short") || !strings.Contains(out, "not enough resources") {
		t.Fatal("an autofactory should be short")
	}
	send(m, "]")
	if !strings.Contains(screen(m), "Cost at EPSILON-ERIDANI-OORT") {
		t.Fatal("] should cost against the next replicant's location")
	}
}

func TestShortfall(t *testing.T) {
	got := shortfall(map[string]int{"carbon": 25, "structural": 100}, map[string]int{"carbon": 30, "structural": 40})
	if len(got) != 1 || got["structural"] != 60 {
		t.Fatalf("shortfall = %v", got)
	}
	if game.Duration(100*time.Second) != "1m 40s" || game.Duration(80*time.Minute) != "1h 20m" || game.Duration(4*time.Hour) != "4h" {
		t.Fatal("print durations should read like the docs")
	}
}

func TestPrintFromBlueprintIsPrefilled(t *testing.T) {
	m, _ := commandModel(t)
	send(m, "5", "j", "a")
	if m.cmdp == nil || m.cmdp.stage != stageForm || m.cmdp.args()["device_type"] != m.snap.Blueprints[1].DeviceType {
		t.Fatal("a should open print with the blueprint filled in")
	}
	send(m, "enter", "y")
	p := stub(m).posts
	if len(p) != 1 || p[0].path != "/v1/replicants/57F0F6C8/print" || p[0].body["device_type"] != "compute_core" {
		t.Fatalf("posts = %+v", p)
	}
}

func TestUplinkIsTheLastStation(t *testing.T) {
	if tabUplink != tabCount-1 || tabNames[tabCount-1] != "UPLINK" {
		t.Fatal("UPLINK must stay the last station")
	}
}

func TestEnterAlsoConfirms(t *testing.T) {
	m, _ := commandModel(t)
	send(m, "2", "a")
	typeText(m, "scan")
	send(m, "enter")
	if m.cmdp.stage != stageReview || !strings.Contains(screen(m), "enter/y send") {
		t.Fatal("review should offer enter or y")
	}
	send(m, "enter")
	if len(stub(m).posts) != 1 || m.cmdp.stage != stageDone {
		t.Fatal("enter should send like y")
	}
}

func TestEnterWhileDryRunningSendsNothing(t *testing.T) {
	m, _ := commandModel(t)
	send(m, "2", "a")
	typeText(m, "tra")
	send(m, "enter")
	typeText(m, "SOL-BELT-1")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}) // opens review, dry run in flight
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}) // a quick second enter
	if !m.cmdp.busy || len(stub(m).posts) != 0 {
		t.Fatal("a second enter during the dry run must not send")
	}
}

func TestTransmissionHasNoRedundantKeyValueLine(t *testing.T) {
	m := newModel(t, &memKeys{})
	m.snap.Events = []game.Event{{ID: "1", Name: "mining.retargeted", Category: "mining", DeviceCode: "A7555A7A",
		Summary: "switched from rares to structural", Detail: "switched from rares to structural",
		Fields:    [][2]string{{"star", "CORJORYX"}, {"location", "CORJORYX-BELT-1"}, {"new resource", "structural"}},
		CreatedAt: t0}, {ID: "2", Name: "weird", Category: "x", Summary: "a=1 b=2", Fields: [][2]string{{"a", "1"}, {"b", "2"}}, CreatedAt: t0}}
	send(m, "4", "enter")
	if out := screen(m); strings.Count(out, "switched from rares to structural") != 1 || strings.Contains(out, "new_resource=") {
		t.Fatal("the sentence should show once and no key=value line")
	}
	send(m, "esc", "j", "enter")
	if strings.Contains(screen(m), "a=1 b=2") {
		t.Fatal("a key=value summary repeats the fields and must not show in the popup")
	}
}

func TestWireframeRendersAndSpins(t *testing.T) {
	d := game.Device{Type: "mining_drone", Features: []string{"cruise", "mine", "stow"}}
	a := renderMesh(deviceMesh(d), 0, 34, 11)
	rows := strings.Split(a, "\n")
	if len(rows) != 11 || ansi.StringWidth(rows[0]) != 34 {
		t.Fatalf("canvas should be 34×11, got %d rows of %d", len(rows), ansi.StringWidth(rows[0]))
	}
	if strings.Trim(a, "\u2800\n") == "" {
		t.Fatal("the model should draw something")
	}
	if renderMesh(deviceMesh(d), 0, 34, 11) != a || renderMesh(deviceMesh(d), 1, 34, 11) == a {
		t.Fatal("same angle should draw the same frame, another angle a different one")
	}
}

func TestFeaturesShapeTheModel(t *testing.T) {
	plain := deviceMesh(game.Device{Type: "beacon"})
	drill := deviceMesh(game.Device{Type: "beacon", Features: []string{"mine"}})
	vessel := deviceMesh(game.Device{Type: "unknown_vessel", Host: true})
	if len(drill.e) <= len(plain.e) {
		t.Fatal("mine should add a drill")
	}
	if vessel.v[7].x <= plain.v[7].x {
		t.Fatal("vessels should be built bigger than small devices")
	}
}

// modelledTypes are the device types in the game's blueprints and fleet, each drawn from its blueprint description.
var modelledTypes = []string{"ami_mining_controller", "ami_transport_controller", "autofactory", "cargo_freighter", "cargo_vessel",
	"compute_core", "empty_replicant_matrix", "replicant_matrix", "ftl_beacon", "ftl_relay", "heaven_vessel", "hull_plate",
	"maintenance_drone", "matrix_container", "mining_drone", "mobile_fleet", "racing_vessel", "surge_carrier", "surge_plate",
	"surge_platform", "survey_drone", "transport_drone", "transport_hauler"}

func TestEveryKnownDeviceHasItsOwnModel(t *testing.T) {
	seen := map[string]string{}
	for _, typ := range modelledTypes {
		frame := renderMesh(deviceMesh(game.Device{Type: typ}), 0.7, 34, 11)
		if frame == renderMesh(featureMesh(game.Device{Type: typ}), 0.7, 34, 11) {
			t.Errorf("%s falls back to the features model", typ)
		}
		if other, dup := seen[frame]; dup && !strings.HasSuffix(typ, "replicant_matrix") {
			t.Errorf("%s looks the same as %s", typ, other)
		}
		seen[frame] = typ
		m := deviceMesh(game.Device{Type: typ})
		for _, e := range m.e {
			if e[0] < 0 || e[1] < 0 || e[0] >= len(m.v) || e[1] >= len(m.v) {
				t.Fatalf("%s has an edge to a missing point", typ)
			}
		}
	}
}

func TestWireframeFitsEveryFrame(t *testing.T) {
	d := game.Device{Type: "heaven_vessel", Host: true, Features: []string{"surge", "cruise", "system_scan", "mine", "cradle", "print", "census", "stow"}}
	m := deviceMesh(d)
	b := newBraille(34, 11)
	s := fitScale(m, b.w, b.h)
	for i := range 64 {
		for _, p := range m.v {
			x, y := project(p, float64(i)*0.1)
			if px, py := b.w/2+int(x*s), b.h/2-int(y*s); px < 0 || py < 0 || px >= b.w || py >= b.h {
				t.Fatalf("frame %d: a point fell off the canvas at %d,%d", i, px, py)
			}
		}
	}
}

func TestDetailsShowTheModelAndStayInBounds(t *testing.T) {
	m := newModel(t, &memKeys{})
	send(m, "2", "enter", "j", "enter")
	out := screen(m)
	if !strings.ContainsAny(out, "⣿⠿⡇⢸") {
		t.Fatal("details should include the wireframe")
	}
	for _, l := range strings.Split(out, "\n") {
		if ansi.StringWidth(l) > 140 {
			t.Fatalf("line too wide: %d", ansi.StringWidth(l))
		}
	}
	before := out
	m.frame += 10
	if screen(m) == before {
		t.Fatal("the model should turn with the frame counter")
	}
}

func TestDepletionStandsOut(t *testing.T) {
	if eventStyle(game.Event{Name: "mining.resource_depleted", Category: "mining"}).Render("x") != sWarn.Render("x") {
		t.Fatal("depletion should use the warning colour")
	}
	if eventStyle(game.Event{Name: "mining.started", Category: "mining"}).Render("x") != sGood.Render("x") {
		t.Fatal("other mining events keep the mining colour")
	}
}

func TestLongCommandListWrapsInDetails(t *testing.T) {
	m := newModel(t, &memKeys{})
	d := &m.snap.Replicants[0].Devices[1]
	d.Type, d.Features = "survey_drone", []string{"cruise", "survey", "stow"}
	d.Commands = []string{"change_owner", "deactivate", "decommission", "deploy", "recall", "scan", "search", "stow", "travel"}
	send(m, "2", "enter", "j", "enter")
	out := screen(m)
	for _, c := range d.Commands {
		if !strings.Contains(out, c) {
			t.Errorf("command %q should be visible", c)
		}
	}
	if strings.Contains(out, "…") {
		t.Error("no list should be cut off")
	}
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(strings.TrimLeft(ansi.Strip(l), "│ "), "·") {
			t.Errorf("a wrapped line must not start with a separator: %q", l)
		}
	}
	if !strings.Contains(out, "bright ones are in the a menu") {
		t.Error("the legend should explain the two colours")
	}
	for _, l := range strings.Split(out, "\n") {
		if ansi.StringWidth(l) > 140 {
			t.Fatalf("line too wide: %d", ansi.StringWidth(l))
		}
	}
}

func TestListRowsAlignContinuationLines(t *testing.T) {
	rows := listRows("commands", []string{"aaaaaaaaaa", "bbbbbbbbbb", "cccccccccc"}, func(s string) string { return s }, 30)
	if len(rows) < 2 {
		t.Fatalf("a long list should wrap, got %q", rows)
	}
	if !strings.HasPrefix(ansi.Strip(rows[1]), strings.Repeat(" ", 11)) || strings.HasPrefix(ansi.Strip(rows[1]), strings.Repeat(" ", 12)) {
		t.Fatalf("continuation should sit under the first item: %q", ansi.Strip(rows[1]))
	}
}

func TestSystemTravelOffersEveryUnitThatCanTravel(t *testing.T) {
	m, _ := commandModel(t)
	send(m, "3", "enter", "j", "j")
	dest := m.sysv.sys.Bodies[2].Designation
	send(m, "a")
	var labels []string
	for _, e := range m.cmdp.entries {
		labels = append(labels, e.label)
	}
	joined := strings.Join(labels, "|")
	for _, want := range []string{"Bob-1 · heaven vessel", "Riker", "mining_drone B0C1E5A2"} {
		if !strings.Contains(joined, want) {
			t.Errorf("travel menu should offer %q, got %v", want, labels)
		}
	}
	if strings.Contains(joined, "A1B2C3D4") {
		t.Error("a drone whose available_commands lack travel must not be offered")
	}
	if !strings.HasPrefix(labels[0], "Bob-1") {
		t.Errorf("units already in this system should come first, got %v", labels)
	}
	if out := screen(m); !strings.Contains(out, "Destination  "+dest) {
		t.Error("the menu should name the destination")
	}
	typeText(m, "b0c1")
	if vis := m.cmdp.visible(); len(vis) != 1 || vis[0].target != "B0C1E5A2" {
		t.Fatalf("typing should filter by unit, got %v", vis)
	}
	send(m, "enter", "enter")
	p := stub(m).posts
	if len(p) != 1 || p[0].path != "/v1/devices/B0C1E5A2" || p[0].body["command"] != "travel" || p[0].body["destination"] != dest || p[0].body["dry_run"] != true {
		t.Fatalf("the drone should dry-run its own travel to %s, posts = %+v", dest, p)
	}
	send(m, "y")
	if p := stub(m).posts; len(p) != 2 || p[1].body["dry_run"] != nil {
		t.Fatalf("y should send the real travel, posts = %+v", p)
	}
}

func TestDeviceListShowsTasksAligned(t *testing.T) {
	m := newModel(t, &memKeys{})
	d := &m.snap.Replicants[0].Devices[3]
	d.Task = &game.Task{Label: "scan CORJORYX-5", StartedAt: t0, EndsAt: t0.Add(200 * time.Second)}
	send(m, "2", "enter")
	var header, row int = -1, -1
	for _, l := range strings.Split(screen(m), "\n") {
		plain := ansi.Strip(l)
		if strings.Contains(plain, "RESOURCE") {
			header = ansi.StringWidth(plain[:strings.Index(plain, "TASK")])
		}
		if strings.Contains(plain, d.Code) && strings.Contains(plain, "T-03:20") {
			row = ansi.StringWidth(plain[:strings.Index(plain, "T-03:20")]) - 11
		}
	}
	if header < 0 || row < 0 || header != row {
		t.Fatalf("device task should sit under the TASK header, header=%d row=%d", header, row)
	}
}

func TestFinishedTasksDisappear(t *testing.T) {
	m := newModel(t, &memKeys{})
	done := &game.Task{Label: "scan CORJORYX-5", StartedAt: t0.Add(-300 * time.Second), EndsAt: t0.Add(-time.Second)}
	m.snap.Replicants[0].Task = done
	m.snap.Replicants[0].Devices[3].Task = done
	for _, keys := range [][]string{{"1"}, {"2"}, {"2", "enter"}, {"2", "enter", "j", "j", "j", "enter"}} {
		m.devp, m.fleetDev = nil, false
		send(m, keys...)
		if out := screen(m); strings.Contains(out, "T-now") || strings.Contains(out, "scan CORJORYX-5") {
			t.Errorf("after %v a finished task should not show", keys)
		}
	}
}

func TestMissionCardInTransmission(t *testing.T) {
	m := newModel(t, &memKeys{})
	m.snap.Events = []game.Event{{ID: "1", Name: "event.discovered", Category: "event", Summary: "event found at CORJORYX-5: Electronics Shortage",
		Fields: [][2]string{{"location", "CORJORYX-5"}}, CreatedAt: t0, Mission: &game.Mission{
			Designation: "CORJORYX-5-EVT-001", Location: "CORJORYX-5", Title: "Electronics Shortage", Tier: 1,
			Broadcast: "...our communication networks are degrading...", Description: "A civilisation's conductive material reserves are exhausted.",
			Needs:    []game.Need{{Resource: "conductive", Have: 40, Required: 250}, {Resource: "silicates", Have: 100, Required: 100}},
			RewardXP: 500, RewardResources: map[string]int{"rares": 350}, RewardOther: [][2]string{{"civilisation points", "1"}},
		}}}
	send(m, "4", "enter")
	out := strings.ReplaceAll(screen(m), "\u00a0", " ")
	for _, want := range []string{"★ MISSION  Electronics Shortage", "tier 1", "“...our communication networks are degrading...”",
		"Needs at CORJORYX-5", "40 / 250", "100 / 100   ✓ 100 here", "+500 XP", "350 rares", "civilisation points 1"} {
		if !strings.Contains(out, want) {
			t.Errorf("mission card missing %q", want)
		}
	}
	if strings.ContainsAny(out, "{}") {
		t.Error("no JSON braces should remain")
	}
}

// countingSystems wraps the mock to count system reads and change the answer on demand.
type countingSystems struct {
	*invalidatingFeed
	reads   int
	scanned bool
}

func (c *countingSystems) System(ctx context.Context, star string) (game.System, error) {
	c.reads++
	s, err := c.invalidatingFeed.System(ctx, star)
	s.Bodies[0].Scanned = c.scanned
	return s, err
}

func TestSystemViewPicksUpNewDataAndKeepsSelection(t *testing.T) {
	m, inv := commandModel(t)
	c := &countingSystems{invalidatingFeed: inv}
	m.feed = c
	send(m, "3", "enter", "j", "j")
	if c.reads != 1 || m.sysv.body != 2 {
		t.Fatalf("reads = %d, body = %d", c.reads, m.sysv.body)
	}
	c.scanned = true
	for m.frame%systemReloadEvery != systemReloadEvery-1 {
		m.frame++
	}
	_, cmd := m.Update(tickMsg(t0))
	for _, sub := range cmd().(tea.BatchMsg) {
		if msg, ok := tryRun(sub); ok {
			m.Update(msg)
		}
	}
	if c.reads != 2 || !m.sysv.sys.Bodies[0].Scanned || m.sysv.body != 2 {
		t.Fatalf("the open view should re-read quietly and keep the selection (reads=%d body=%d)", c.reads, m.sysv.body)
	}
	_, cmd = m.Update(tea.KeyPressMsg{Code: 'r', Text: "r"})
	m.Update(cmd())
	if !slices.Contains(inv.keys, "systems/SOL") || c.reads != 3 || m.sysv.body != 2 {
		t.Fatalf("r should drop the cached system and re-read, keeping the selection (keys=%v reads=%d)", inv.keys, c.reads)
	}
}

func TestFailedReReadKeepsTheMap(t *testing.T) {
	m := newModel(t, &memKeys{})
	send(m, "3", "enter")
	bodies := len(m.sysv.sys.Bodies)
	m.systemLoaded(systemLoadedMsg{star: m.sysv.star, err: errors.New("HTTP 503")})
	if len(m.sysv.sys.Bodies) != bodies || strings.Contains(screen(m), "HTTP 503") {
		t.Fatal("a failed re-read should keep the last good map")
	}
}

// tryRun runs a command only if it returns at once; the tick command sleeps, so it is skipped by type.
func tryRun(cmd tea.Cmd) (tea.Msg, bool) {
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	select {
	case msg := <-done:
		_, isTick := msg.(tickMsg)
		return msg, !isTick
	case <-time.After(100 * time.Millisecond):
		return nil, false
	}
}

// countingLocations counts body reads on top of the mock.
type countingLocations struct {
	*invalidatingFeed
	reads []string
}

func (c *countingLocations) Location(ctx context.Context, code string) (game.Location, error) {
	c.reads = append(c.reads, code)
	return c.invalidatingFeed.Location(ctx, code)
}

func TestOpeningASystemReadsEveryBodyOnce(t *testing.T) {
	m, inv := commandModel(t)
	c := &countingLocations{invalidatingFeed: inv}
	m.feed = c
	send(m, "3", "enter")
	if len(c.reads) != len(m.sysv.sys.Bodies) {
		t.Fatalf("opening should read every body once, got %d reads for %d bodies", len(c.reads), len(m.sysv.sys.Bodies))
	}
	send(m, "down", "down", "down", "up")
	if len(c.reads) != len(m.sysv.sys.Bodies) {
		t.Fatal("switching bodies must not read again")
	}
	body := m.sysv.sys.Bodies[2]
	if body.Kind == game.Planet && !strings.Contains(screen(m), "gravity") {
		t.Fatal("details should already be there when switching")
	}
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'r', Text: "r"})
	if !slices.Contains(inv.keys, "locations/"+body.Designation) {
		t.Fatalf("r should drop the cached body details, keys = %v", inv.keys)
	}
	m.Update(cmd())
}

func TestBeltShowsScarcityAndPlanetShowsMoons(t *testing.T) {
	m := newModel(t, &memKeys{})
	send(m, "3", "enter")
	for i, b := range m.sysv.sys.Bodies {
		if b.Kind == game.Belt {
			m.sysv.body = i
		}
	}
	if out := screen(m); !strings.Contains(out, "resources · scarce → rich") || !strings.Contains(out, "rich") {
		t.Fatal("a belt should show its scarcity scale")
	}
	for i, b := range m.sysv.sys.Bodies {
		if b.Kind == game.Planet && b.Moons > 0 {
			m.sysv.body = i
			break
		}
	}
	if out := strings.ReplaceAll(screen(m), "\u00a0", " "); !strings.Contains(out, "moons") || !strings.Contains(out, "-1 rocky") {
		t.Fatal("a planet with moons should list them")
	}
}

func TestEventsPopupListsMissionsAtABody(t *testing.T) {
	m := newModel(t, &memKeys{})
	send(m, "3", "enter")
	for i, b := range m.sysv.sys.Bodies {
		if strings.HasSuffix(b.Designation, "-2") {
			m.sysv.body = i
		}
	}
	send(m, "enter")
	if m.evp == nil || len(m.evp.list) != 1 {
		t.Fatal("enter on a body should list its location events")
	}
	out := screen(m)
	for _, want := range []string{"EVENTS", "★ Electronics Shortage", "tier 1", "active", "resource trade"} {
		if !strings.Contains(out, want) {
			t.Errorf("events list missing %q", want)
		}
	}
	send(m, "enter")
	if m.msg == nil || !strings.Contains(screen(m), "★ MISSION  Electronics Shortage") {
		t.Fatal("enter on a row should open the mission card")
	}
	send(m, "esc")
	if m.msg != nil || m.evp == nil || !strings.Contains(screen(m), "EVENTS") {
		t.Fatal("esc should return to the list")
	}
	send(m, "esc")
	if m.evp != nil || m.sysv == nil {
		t.Fatal("esc again should return to the system view")
	}
}

func TestEventsPopupEmptyAndUnsupported(t *testing.T) {
	m := newModel(t, &memKeys{})
	send(m, "3", "enter", "enter")
	if !strings.Contains(screen(m), "No events found here yet") {
		t.Fatal("an empty body should say how to find events")
	}
	n := newModel(t, &memKeys{})
	send(n, "3", "enter")
	n.feed = struct{ Feed }{n.feed}
	send(n, "enter")
	if !strings.Contains(screen(n), "not available from this data source") {
		t.Fatal("a feed without events should say so")
	}
}

func TestMissionCardShowsWhereYourResourcesAre(t *testing.T) {
	m := newModel(t, &memKeys{})
	m.snap.LocalInventory = map[string]map[string]int{
		"CORJORYX-BELT-1": {"conductive": 285, "silicates": 125},
		"CORJORYX-5":      {"silicates": 100},
	}
	mi := game.Mission{Location: "CORJORYX-5", Title: "Electronics Shortage", Tier: 1,
		Needs: []game.Need{{Resource: "conductive", Required: 250}, {Resource: "silicates", Required: 100}}}
	m.snap.Events = []game.Event{{ID: "1", Name: "location event", Category: "event", CreatedAt: t0, Mission: &mi}}
	send(m, "4", "enter")
	out := strings.ReplaceAll(screen(m), "\u00a0", " ")
	for _, want := range []string{"Needs at CORJORYX-5", "285 at CORJORYX-BELT-1", "100 here", "move them to CORJORYX-5"} {
		if !strings.Contains(out, want) {
			t.Errorf("mission card missing %q", want)
		}
	}
	if strings.Contains(out, "125 at CORJORYX-BELT-1") {
		t.Error("a need already covered here should not point elsewhere")
	}
}

// missionSetup puts a transport drone at the belt holding the stock, and opens the mission card on COMMS.
func missionSetup(t *testing.T) (*Model, *invalidatingFeed, game.Mission) {
	m, feed := commandModel(t)
	m.snap.LocalInventory = map[string]map[string]int{"SOL-BELT-1": {"conductive": 285, "silicates": 125}}
	m.snap.Replicants[0].Devices = append(m.snap.Replicants[0].Devices, game.Device{Code: "7FE981A0", Type: "transport_drone",
		Location: "SOL-BELT-1", CargoUsed: 5, CargoCap: 20, Commands: []string{"collect_resources", "deposit_resources", "travel"}})
	mi := game.Mission{Designation: "SOL-2-EVT-001", Location: "SOL-2", Title: "Electronics Shortage", Tier: 1,
		Needs: []game.Need{{Resource: "conductive", Required: 250}, {Resource: "silicates", Required: 100}}}
	m.snap.Events = []game.Event{{ID: "1", Name: "location event", Category: "event", CreatedAt: t0, Mission: &mi}}
	send(m, "4", "enter")
	return m, feed, mi
}

func TestMissionActionsOfferResolveAndPrefilledTransport(t *testing.T) {
	m, _, _ := missionSetup(t)
	if !strings.Contains(screen(m), "a actions") {
		t.Fatal("the mission card should offer a")
	}
	send(m, "a")
	if m.cmdp == nil {
		t.Fatal("a on a mission should open its actions")
	}
	var names []string
	for _, e := range m.cmdp.entries {
		names = append(names, e.cmd.Name+" "+e.target)
	}
	want := []string{"resolve SOL-2/SOL-2-EVT-001", "collect_resources 7FE981A0", "deposit_resources 7FE981A0"}
	if !slices.Equal(names, want) {
		t.Fatalf("entries = %v, want %v", names, want)
	}
	out := screen(m)
	if !strings.Contains(out, "missing 250 conductive, 100 silicates") || !strings.Contains(out, "no replicant at SOL-2") {
		t.Fatal("resolve should say why it is not ready")
	}
	if got := m.cmdp.entries[1].prefill["resources"]; got != "15 conductive" {
		t.Fatalf("collect should prefill what is missing, capped by the 15 free cargo, got %q", got)
	}
}

func TestCollectFromMissionSendsThePrefill(t *testing.T) {
	m, feed, _ := missionSetup(t)
	send(m, "a", "down", "enter")
	if m.cmdp.stage != stageForm || m.cmdp.args()["resources"] != "15 conductive" {
		t.Fatalf("form should hold the prefill, got %v", m.cmdp.args())
	}
	send(m, "enter", "y")
	p := stub(m).posts
	res, _ := p[0].body["resources"].(map[string]int)
	if len(p) != 1 || p[0].path != "/v1/devices/7FE981A0" || p[0].body["command"] != "collect_resources" || res["conductive"] != 15 {
		t.Fatalf("posts = %+v", p)
	}
	if !slices.Contains(feed.keys, "inventory") {
		t.Fatal("moving cargo should refresh the inventory")
	}
}

func TestResolveFromMission(t *testing.T) {
	m, feed, _ := missionSetup(t)
	send(m, "a", "enter")
	if m.cmdp.stage != stageReview || !strings.Contains(screen(m), "POST /v1/locations/SOL-2/events/SOL-2-EVT-001") {
		t.Fatal("resolve should go straight to review with the exact request")
	}
	send(m, "y")
	if p := stub(m).posts; len(p) != 1 || p[0].path != "/v1/locations/SOL-2/events/SOL-2-EVT-001" {
		t.Fatalf("posts = %+v", p)
	}
	for _, k := range []string{"location-events/SOL-2", "locations/SOL-2", "inventory"} {
		if !slices.Contains(feed.keys, k) {
			t.Errorf("resolve should drop %s, got %v", k, feed.keys)
		}
	}
	send(m, "esc")
	if m.cmdp != nil || m.msg == nil {
		t.Fatal("esc after the result should return to the mission card")
	}
}

func TestBadAmountsAreRejectedInTheForm(t *testing.T) {
	m, _, _ := missionSetup(t)
	send(m, "a", "down", "enter")
	m.cmdp.stock = nil // the typed path, as when no stock is known where the transport stands
	m.cmdp.inputs[0].SetValue("250 gold")
	send(m, "enter")
	if m.cmdp.stage != stageForm || !strings.Contains(screen(m), "unknown resource") {
		t.Fatal("bad amounts should stay in the form with an error")
	}
}

func TestBeltShowsOneResourceListThatUpgradesInPlace(t *testing.T) {
	m := newModel(t, &memKeys{})
	send(m, "3", "enter")
	for i, b := range m.sysv.sys.Bodies {
		if b.Kind == game.Belt {
			m.sysv.body = i
		}
	}
	belt := m.sysv.sys.Bodies[m.sysv.body].Designation
	count := func() int { return strings.Count(screen(m), "structural  ") }
	if count() != 1 || !strings.Contains(screen(m), "scarce → rich") {
		t.Fatalf("a loaded belt should show one resource list, on the scarcity scale (got %d lists)", count())
	}
	delete(m.sysv.locs, belt)
	if count() != 1 || strings.Contains(screen(m), "scarce → rich") || strings.Contains(screen(m), "reading details") {
		t.Fatal("before its details arrive, a belt should show the system levels in the same place, without a loading line")
	}
}

// salvageFeed puts two salvage sites where the idle mock drone B0C1E5A2 sits.
type salvageFeed struct{ Feed }

func (salvageFeed) System(context.Context, string) (game.System, error) {
	return game.System{Star: "SOL", Bodies: []game.Body{{Designation: "SOL-BELT-1", Salvage: 2, SalvageSites: []string{"SOL-4-SAL-1", "SOL-4-SAL-2"}}}}, nil
}

func TestStartMiningPicksASalvageSite(t *testing.T) {
	m, _ := commandModel(t)
	m.feed = salvageFeed{m.feed}
	send(m, "2", "enter", "j", "j", "j", "a", "s", "t", "a", "r", "t", "enter")
	if out := screen(m); !strings.Contains(out, "◂ any site ▸") {
		t.Fatalf("the site field should start on any site:\n%s", out)
	}
	send(m, "tab", "right")
	if out := screen(m); !strings.Contains(out, "◂ SOL-4-SAL-1 ▸") {
		t.Fatalf("→ should choose the first salvage site:\n%s", out)
	}
	send(m, "right", "right")
	if got := m.cmdp.args()["target"]; got != "" {
		t.Fatalf("choices should wrap back to any site, got %q", got)
	}
	send(m, "left", "enter")
	if !strings.Contains(screen(m), `"target": "SOL-4-SAL-2"`) {
		t.Fatalf("the review should send the chosen site:\n%s", screen(m))
	}
}

func TestStartMiningTypesTheSiteWhenNoneAreKnown(t *testing.T) {
	m, _ := commandModel(t)
	send(m, "2", "enter", "j", "j", "j", "a", "s", "t", "a", "r", "t", "enter")
	if out := screen(m); strings.Contains(out, "any site") || !strings.Contains(out, "SOL-4-SAL-1") {
		t.Fatalf("with no known sites the field stays free text with its hint:\n%s", out)
	}
}

// beltSiteFeed lists two resource sites on the belt where the idle mock drone sits, and no salvage.
type beltSiteFeed struct{ Feed }

func (beltSiteFeed) System(context.Context, string) (game.System, error) {
	return game.System{Star: "SOL", Bodies: []game.Body{{Designation: "SOL-BELT-1", Kind: game.Belt}}}, nil
}

func (beltSiteFeed) Location(_ context.Context, code string) (game.Location, error) {
	return game.Location{Code: code, Sites: []game.Site{{Code: "SOL-BELT-1-SITE-0"}, {Code: "SOL-BELT-1-SITE-17"}}}, nil
}

func TestStartMiningPicksABeltResourceSite(t *testing.T) {
	m, _ := commandModel(t)
	m.feed = beltSiteFeed{m.feed}
	send(m, "2", "enter", "j", "j", "j", "a", "s", "t", "a", "r", "t", "enter", "tab", "left")
	if out := screen(m); !strings.Contains(out, "◂ SOL-BELT-1-SITE-17 ▸") {
		t.Fatalf("← from any site should wrap to the last belt site:\n%s", out)
	}
}

func TestLocationListsEachSiteWithItsResources(t *testing.T) {
	m := newModel(t, &memKeys{})
	m.w = 190
	m.sysv = &systemView{locs: map[string]game.Location{"CORJORYX-1": {Code: "CORJORYX-1", Sites: []game.Site{
		{Code: "CORJORYX-1-SAL-1", Kind: "wrecked relay", Resources: []game.SiteResource{sr("structural", "60/120", 0.5), sr("volatiles", "100%", 1), sr("rares", "0%", 0)}},
		{Code: "CORJORYX-1-SAL-2", Resources: []game.SiteResource{sr("carbon", "57", game.Unknown)}},
	}}}, locErr: map[string]string{}, fetching: map[string]bool{}}
	out := ansi.Strip(strings.Join(m.locationLines(game.Body{Designation: "CORJORYX-1"}), "\n"))
	want := "sites · left\nCORJORYX-1-SAL-1 · wrecked relay\nstructural  ▰▰▰▱▱ 60/120\nvolatiles   ▰▰▰▰▰ 100%\nrares       ▱▱▱▱▱ 0%\n" +
		"CORJORYX-1-SAL-2\ncarbon      57"
	if !strings.Contains(out, want) {
		t.Fatalf("want\n%s\nin:\n%s", want, out)
	}
}

func TestRepairPicksTheMostDamagedDeviceFirst(t *testing.T) {
	m, _ := commandModel(t)
	bob := &m.snap.Replicants[0]
	bob.Devices = append(slices.Clone(bob.Devices), game.Device{Code: "B448D4AC", Type: "maintenance_drone", Location: "SOL-BELT-1",
		Activity: game.Idle, Commands: []string{"repair"}, Capacity: 1})
	send(m, "2", "enter", "j", "j", "j", "j", "a", "r", "e", "p", "a", "i", "r", "enter")
	if out := screen(m); !strings.Contains(out, "◂ A473F411 mining_drone · 28% ▸") {
		t.Fatalf("repair should start on the most damaged device:\n%s", out)
	}
	send(m, "right")
	if got := m.cmdp.args()["target"]; got != "A1B2C3D4" {
		t.Fatalf("→ should move to the next most damaged, got %q", got)
	}
	if slices.Contains(m.cmdp.units, "B448D4AC") {
		t.Fatal("a maintenance drone is not offered to repair itself")
	}
	send(m, "enter")
	if !strings.Contains(screen(m), `"target": "A1B2C3D4"`) {
		t.Fatalf("the review should send the chosen device:\n%s", screen(m))
	}
}

func TestCarrierAttachesDevicesAtItsLocationAndPlatesTaxi(t *testing.T) {
	m, _ := commandModel(t)
	bob := &m.snap.Replicants[0]
	bob.Devices = append(slices.Clone(bob.Devices),
		game.Device{Code: "SP120A4F", Type: "surge_plate", Location: "SOL-BELT-1", Activity: game.Idle, Commands: []string{"attach", "detach", "travel"}, Capacity: 1},
		game.Device{Code: "C0FFEE01", Type: "survey_drone", Location: "SOL-3", Activity: game.Idle, Capacity: 1})
	send(m, "2", "enter", "j", "j", "j", "j", "a")
	if got := entryNames(m.cmdp.entries); !slices.Contains(got, "attach") || !slices.Contains(got, "detach") || !slices.Contains(got, "taxi_on") || !slices.Contains(got, "taxi_off") {
		t.Fatalf("a surge plate should offer attach, detach and taxi, got %v", got)
	}
	typeText(m, "attach")
	send(m, "enter")
	if slices.Contains(m.cmdp.options(0), "C0FFEE01") || slices.Contains(m.cmdp.options(0), "SP120A4F") || !slices.Contains(m.cmdp.options(0), "A1B2C3D4") {
		t.Fatalf("attach should offer the other devices at the plate's location only, got %v", m.cmdp.options(0))
	}
	m.cmdp = nil
	send(m, "a")
	typeText(m, "taxi_on")
	send(m, "enter", "y")
	p := stub(m).posts
	if len(p) != 1 || p[0].method != "PATCH" || p[0].path != "/v1/devices/SP120A4F" || fmt.Sprint(p[0].body) != "map[configuration:map[add_tags:[taxi]]]" {
		t.Fatalf("taxi_on should PATCH the plate's tags, posts = %+v", p)
	}
}

func TestCollectChoosesAnAmountPerResourceStockedHere(t *testing.T) {
	m, _ := commandModel(t)
	bob := &m.snap.Replicants[0]
	bob.Devices = append(slices.Clone(bob.Devices), game.Device{Code: "75A74A59", Type: "transport_drone", Location: "SOL-BELT-1",
		Commands: []string{"collect_resources", "deposit_resources"}, Capacity: 1, CargoUsed: 30, CargoCap: 100})
	m.snap.LocalInventory = map[string]map[string]int{"SOL-BELT-1": {"rares": 145, "structural": 20}}
	send(m, "2", "enter", "j", "j", "j", "j", "a", "c", "o", "l", "l", "enter")
	if got := m.cmdp.args()["resources"]; got != "20 structural, 50 rares" {
		t.Fatalf("rows should start with the stock that fits the 70 free, got %q", got)
	}
	out := screen(m)
	for _, want := range []string{"▸ structural  ◂   20 ▸  of 20 here", "  rares       ◂   50 ▸  of 145 here", "total 70 · 70 free"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q:\n%s", want, out)
		}
	}
	send(m, "down", "right")
	if got := m.cmdp.args()["resources"]; got != "20 structural, 50 rares" {
		t.Fatalf("→ must not pass the free cargo, got %q", got)
	}
	send(m, "left", "left")
	if got := m.cmdp.args()["resources"]; got != "20 structural, 30 rares" {
		t.Fatalf("← should take 10 each, got %q", got)
	}
	send(m, "4", "5")
	if got := m.cmdp.args()["resources"]; got != "20 structural, 45 rares" {
		t.Fatalf("digits should set the amount, got %q", got)
	}
	send(m, "up", "0", "enter")
	if out := screen(m); !strings.Contains(out, `"rares":45`) || strings.Contains(out, "structural") {
		t.Fatalf("the review should send only what was chosen:\n%s", out)
	}
}

func TestCollectWithNoStockKnownKeepsTheTextField(t *testing.T) {
	m, _ := commandModel(t)
	bob := &m.snap.Replicants[0]
	bob.Devices = append(slices.Clone(bob.Devices), game.Device{Code: "75A74A59", Type: "transport_drone", Location: "SOL-4",
		Commands: []string{"collect_resources"}, CargoCap: 100})
	send(m, "2", "enter", "j", "j", "j", "j", "a", "c", "o", "l", "l", "enter")
	if out := screen(m); !strings.Contains(out, "250 conductive, 100 silicates") || strings.Contains(out, "of 0 here") {
		t.Fatalf("with no stock here the field stays text with its hint:\n%s", out)
	}
}

func TestDepositDoesNotStartWithTheStock(t *testing.T) {
	m, _ := commandModel(t)
	bob := &m.snap.Replicants[0]
	bob.Devices = append(slices.Clone(bob.Devices), game.Device{Code: "75A74A59", Type: "transport_drone", Location: "SOL-BELT-1",
		Commands: []string{"collect_resources", "deposit_resources"}, Capacity: 1, CargoUsed: 30, CargoCap: 100})
	m.snap.LocalInventory = map[string]map[string]int{"SOL-BELT-1": {"rares": 145}}
	send(m, "2", "enter", "j", "j", "j", "j", "a", "d", "e", "p", "o", "enter")
	if got := m.cmdp.args()["resources"]; got != "" {
		t.Fatalf("deposit should start blank (empties the hold), got %q", got)
	}
}

func sr(resource, amount string, left float64) game.SiteResource {
	return game.SiteResource{Resource: resource, Amount: amount, Left: left}
}

// controllerModel adds a mining controller to the first replicant and opens its command menu on FLEET.
func controllerModel(t *testing.T) *Model {
	m, _ := commandModel(t)
	r := &m.snap.Replicants[0]
	r.Devices = append(r.Devices, game.Device{Code: "MC91FF22", Type: "ami_mining_controller", Location: r.Location, Features: []string{"ami"},
		Commands: []string{"adopt", "release", "launch", "withdraw", "set_directive", "clear_directive"}})
	send(m, "2", "enter")
	m.devSel = len(r.Devices) - 1
	send(m, "a")
	return m
}

func TestControllerMenuOffersItsDirectives(t *testing.T) {
	m := controllerModel(t)
	var titles []string
	for _, e := range m.cmdp.entries {
		titles = append(titles, e.cmd.Title())
	}
	if !slices.Contains(titles, "directive gather_evenly") || slices.Contains(titles, "directive delivery") || !slices.Contains(titles, "launch") {
		t.Fatalf("a mining controller should list mining directives only, got %v", titles)
	}
}

func TestAdoptIsAChecklistOfTheDevicesItCanRun(t *testing.T) {
	m := controllerModel(t)
	var drones []string
	for _, d := range m.snap.Replicants[0].Devices {
		if strings.Contains(d.Type, "mining_drone") {
			drones = append(drones, d.Code)
		}
	}
	send(m, "a", "d", "o", "p", "t", "enter")
	out := screen(m)
	if !strings.Contains(out, "[x] "+drones[0]) || strings.Contains(out, "heaven_vessel") || strings.Contains(out, "] MC91FF22") {
		t.Fatalf("adopt should list the mining drones ticked, without the vessel or the controller itself:\n%s", out)
	}
	send(m, "space")
	if !strings.Contains(screen(m), "[ ] "+drones[0]) {
		t.Fatal("space should untick the row")
	}
	send(m, "enter", "y")
	got := fmt.Sprint(stub(m).posts[0].body["devices"])
	if got != fmt.Sprint(drones[1:]) {
		t.Fatalf("adopt should send the ticked devices, got %s want %v", got, drones[1:])
	}
}

func TestReleaseListsTheManagedDevices(t *testing.T) {
	m := controllerModel(t)
	m.snap.Replicants[0].Devices[1].Manager = "MC91FF22"
	managed := m.snap.Replicants[0].Devices[1].Code
	send(m, "r", "e", "l", "e", "a", "enter")
	out := screen(m)
	if !strings.Contains(out, "[ ] "+managed) || strings.Count(out, "[ ] ") != 1 {
		t.Fatalf("release should list only the managed device, unticked:\n%s", out)
	}
}

func TestSetDirectiveFromTheMenu(t *testing.T) {
	m := controllerModel(t)
	for _, r := range "gather_salvage" {
		send(m, string(r))
	}
	send(m, "enter", "right")
	place := m.cmdp.args()["location"]
	send(m, "tab", "right", "enter")
	if !strings.Contains(screen(m), `"directive": "gather_salvage"`) {
		t.Fatalf("review should show the directive:\n%s", screen(m))
	}
	send(m, "y")
	p := stub(m).posts
	if len(p) != 1 || p[0].path != "/v1/devices/MC91FF22" || fmt.Sprint(p[0].body) != "map[command:set_directive configuration:map[location:"+place+" recall:false] directive:gather_salvage]" {
		t.Fatalf("posts = %+v", p)
	}
}

func deviceTravel(t *testing.T) *Model {
	m, _ := commandModel(t)
	r := m.snap.Replicants[0]
	send(m, "2", "enter")
	m.devSel = slices.IndexFunc(r.Devices, func(d game.Device) bool { return d.Code == "B0C1E5A2" })
	send(m, "a", "t", "r", "a", "v", "enter")
	return m
}

func TestDeviceTravelStepsLocationAndLagrangeInTheSystem(t *testing.T) {
	m := deviceTravel(t)
	pp := m.cmdp.places[0]
	if pp == nil || len(pp.locations) < 3 || pp.galaxy {
		t.Fatalf("travel should step through the system's locations, got %+v", pp)
	}
	out := screen(m)
	if strings.Contains(out, "system:") || !strings.Contains(out, "location:") {
		t.Fatalf("a system travel shows location, not system:\n%s", out)
	}
	planet := ""
	for _, l := range pp.locations {
		if pp.planets[l] {
			planet = l
			break
		}
	}
	for m.cmdp.places[0].loc != planet {
		send(m, "right")
	}
	if got := m.cmdp.args()["destination"]; got != planet+"-L4" {
		t.Fatalf("a planet should default to its L4, got %q", got)
	}
	if !strings.Contains(screen(m), "lagrange:") {
		t.Fatalf("a planet shows the lagrange stepper:\n%s", screen(m))
	}
	send(m, "down", "right")
	if got := m.cmdp.args()["destination"]; got != planet+"-L5" {
		t.Fatalf("→ on lagrange should pick L5, got %q", got)
	}
	send(m, "left", "left")
	if got := m.cmdp.args()["destination"]; got != planet {
		t.Fatalf("← past L4 should pick the planet itself, got %q", got)
	}
}

func TestReplicantTravelStepsThroughSystemsNearestFirst(t *testing.T) {
	m, _ := commandModel(t)
	send(m, "2", "a", "t", "r", "a", "v", "enter")
	pp := m.cmdp.places[0]
	r := m.snap.Replicants[0]
	if pp == nil || !pp.galaxy || pp.system != r.Star || pp.systems[0] != r.Star {
		t.Fatalf("replicant travel should start in the current system, got %+v", pp)
	}
	if !strings.Contains(screen(m), "system:") {
		t.Fatalf("a galaxy travel shows the system stepper:\n%s", screen(m))
	}
	if len(pp.systems) > 1 {
		send(m, "right")
		if pp.system != pp.systems[1] || !strings.HasPrefix(m.cmdp.args()["destination"], pp.systems[1]) {
			t.Fatalf("→ on system should move to the next star, got %s / %q", pp.system, m.cmdp.args()["destination"])
		}
	}
}

func TestLagrangeStepperOffersTheBodysSalvageSites(t *testing.T) {
	sys := game.System{Star: "SOL", Bodies: []game.Body{{Designation: "SOL-4", Kind: game.Planet, SalvageSites: []string{"SOL-4-SAL-1", "SOL-4-SAL-2"}}}}
	places, _, planets, sal := systemPlaces(sys, "")
	pp := newPlacePick(commands.Arg{Name: "destination", Kind: commands.Place}, "SOL", "")
	pp.useLocations(places, planets, sal)
	var got []string
	for range 8 {
		pp.lag = step(pp.points(), pp.lag, 1)
		got = append(got, pp.value())
	}
	want := []string{"SOL-4-L5", "SOL-4-L1", "SOL-4-L2", "SOL-4-L3", "SOL-4-SAL-1", "SOL-4-SAL-2", "SOL-4", "SOL-4-L4"}
	if !slices.Equal(got, want) {
		t.Fatalf("→ through the points = %v, want %v", got, want)
	}
}

func TestSplitPlace(t *testing.T) {
	for in, want := range map[string][2]string{"SOL-3-L4": {"SOL-3", "L4"}, "SOL-BELT-1": {"SOL-BELT-1", ""}, "SOL-L9": {"SOL-L9", ""}, "SOL-4-SAL-2": {"SOL-4", "SAL-2"}} {
		if a, b := splitPlace(in); a != want[0] || b != want[1] {
			t.Errorf("splitPlace(%q) = %q %q", in, a, b)
		}
	}
}

func TestDeviceColumnsStayAlignedWithLongTypes(t *testing.T) {
	m := newModel(t, &memKeys{})
	r := &m.snap.Replicants[0]
	r.Devices = append(r.Devices, game.Device{Code: "B448D4AC", Type: "maintenance_drone", Location: "SOL-BELT-1"})
	send(m, "2", "enter")
	col := -1
	for _, line := range strings.Split(ansi.Strip(screen(m)), "\n") {
		if i := strings.Index(line, r.Location); i >= 0 && strings.Contains(line, "drone") {
			if col >= 0 && ansi.StringWidth(line[:i]) != col {
				t.Fatalf("the location column moved:\n%s", line)
			}
			col = ansi.StringWidth(line[:i])
		}
	}
	if col < 0 {
		t.Fatal("no device rows found")
	}
}

func TestHaulerCollectShowsTheStockWhereItIs(t *testing.T) {
	m, _ := commandModel(t)
	r := &m.snap.Replicants[0]
	r.Devices = append(r.Devices, game.Device{Code: "BD4C4ADB", Type: "transport_hauler", Location: "SOL-1", CargoUsed: 57, CargoCap: 80,
		Commands: []string{"collect_resources", "deposit_resources", "travel"}})
	m.snap.LocalInventory = map[string]map[string]int{"SOL-1": {"structural": 108, "volatiles": 36, "silicates": 9}}
	send(m, "2", "enter")
	m.devSel = len(r.Devices) - 1
	send(m, "a", "c", "o", "l", "enter")
	if m.cmdp.stock == nil || !strings.Contains(screen(m), "of 108 here") {
		t.Fatalf("collect should list the stock at the hauler's location:\n%s", screen(m))
	}
}

func TestCollectSaysWhenNoStockIsKnown(t *testing.T) {
	m, _ := commandModel(t)
	r := &m.snap.Replicants[0]
	r.Devices = append(r.Devices, game.Device{Code: "BD4C4ADB", Type: "transport_hauler", Location: "SOL-1", Commands: []string{"collect_resources"}})
	m.snap.LocalInventory = nil
	send(m, "2", "enter")
	m.devSel = len(r.Devices) - 1
	send(m, "a", "enter")
	if !strings.Contains(screen(m), "no stock known at SOL-1") {
		t.Fatal("collect should say why it shows a text field")
	}
}

func TestFleetShowsTheActiveDirective(t *testing.T) {
	m, _ := commandModel(t)
	r := &m.snap.Replicants[0]
	r.Devices = append(r.Devices,
		game.Device{Code: "MC91FF22", Type: "mining_controller", DirectiveName: "gather_evenly", Directive: "active"},
		game.Device{Code: "B448D4AC", Type: "maintenance_drone", Directive: "active", Commands: []string{"set_directive"}})
	r.Devices[1].Manager = "MC91FF22"
	send(m, "2", "enter")
	out := screen(m)
	for _, want := range []string{"DIRECTIVE", "gather_evenly", "↳ MC91FF22"} {
		if !strings.Contains(out, want) {
			t.Fatalf("FLEET should show %q:\n%s", want, out)
		}
	}
	m.devSel = len(r.Devices) - 1
	send(m, "a")
	for _, k := range "patrol" {
		send(m, string(k))
	}
	send(m, "enter", "y", "esc")
	if !strings.Contains(screen(m), "patrol") {
		t.Fatal("a directive bobctl sent should show until a digest says otherwise")
	}
}

func TestFleetShowsEachDevicesHull(t *testing.T) {
	m := newModel(t, &memKeys{})
	r := &m.snap.Replicants[0]
	r.Devices[1].Capacity = 0.42
	send(m, "2", "enter")
	out := screen(m)
	if !strings.Contains(out, "HULL") || !strings.Contains(out, "42%") {
		t.Fatalf("each device should show its hull:\n%s", out)
	}
}

func TestReleaseWithoutDigestsStillOffersDevices(t *testing.T) {
	m := controllerModel(t)
	send(m, "r", "e", "l", "e", "a", "enter")
	if out := screen(m); !strings.Contains(out, "[ ] ") || strings.Contains(out, "[x] ") {
		t.Fatalf("with no digest, release should offer the devices unticked:\n%s", out)
	}
}

// galaxy gives the model three stars at known distances from the replicants' star.
func galaxy(m *Model) {
	home := m.snap.Replicants[0].Star
	m.snap.Stars = []game.Star{
		{Designation: "FAR", LX: 9, LY: 0, X: 0.9, Y: 0.2, Explored: true},
		{Designation: home, LX: 0, LY: 0, X: 0.1, Y: 0.5, Visited: true, Explored: true},
		{Designation: "KENUEL", LX: 1.2, LY: 0.5, X: 0.3, Y: 0.8},
	}
}

func TestStarmapListsEveryStarNearestFirstWithDistance(t *testing.T) {
	m, _ := commandModel(t)
	galaxy(m)
	send(m, "3")
	out := ansi.Strip(screen(m))
	home, near, far := strings.Index(out, m.snap.Replicants[0].Star+" "), strings.Index(out, "KENUEL"), strings.Index(out, "FAR ")
	if home < 0 || near < 0 || far < 0 || !(home < near && near < far) {
		t.Fatalf("stars should be listed nearest first:\n%s", out)
	}
	if !strings.Contains(out, "1.3 ly") || !strings.Contains(out, "9.0 ly") {
		t.Fatal("each star should show its distance")
	}
}

func TestTravelToAnotherSystemFromTheStarmap(t *testing.T) {
	m, _ := commandModel(t)
	galaxy(m)
	send(m, "3", "down", "enter")
	if m.sysv != nil || !strings.Contains(screen(m), "uncharted") {
		t.Fatal("enter on an uncharted star should explain instead of opening a system")
	}
	send(m, "a")
	if m.cmdp == nil || !strings.Contains(screen(m), "KENUEL") || !strings.Contains(screen(m), "1.3 ly") {
		t.Fatal("a on a star should offer travel there, with the distance")
	}
	send(m, "enter")
	if got := m.cmdp.args()["destination"]; got != "KENUEL" {
		t.Fatalf("destination should be the star, got %q", got)
	}
}

func TestMapLabelsExploredAndSelectedStars(t *testing.T) {
	m, _ := commandModel(t)
	galaxy(m)
	send(m, "3", "down")
	out := ansi.Strip(screen(m))
	if strings.Count(out, "FAR") < 2 || strings.Count(out, "KENUEL") < 2 {
		t.Fatalf("explored and selected stars should be named on the map too:\n%s", out)
	}
}

func TestSelectedStarIsBracketedOnBothSides(t *testing.T) {
	m, _ := commandModel(t)
	galaxy(m)
	send(m, "3", "down")
	for range 8 {
		if out := ansi.Strip(screen(m)); strings.Contains(out, "[·") || strings.Contains(out, "[◉") {
			if !strings.Contains(out, "KENUEL]") {
				t.Fatalf("the selected star should be closed with ]:\n%s", out)
			}
			return
		}
		m.frame++
	}
	t.Fatal("the selection never blinked on")
}

func TestRouteCellsRunFromOriginToDestination(t *testing.T) {
	cells, at := routeCells(0, 0, 10, 0, 0.5)
	if len(cells) != 9 || cells[0] != [2]int{1, 0} || cells[8] != [2]int{9, 0} {
		t.Fatalf("the route should cover the cells between the stars: %v", cells)
	}
	if at != [2]int{5, 0} {
		t.Fatalf("halfway should sit in the middle, got %v", at)
	}
	if _, at := routeCells(0, 0, 10, 0, 1); at != [2]int{9, 0} {
		t.Fatalf("arriving should sit next to the destination, got %v", at)
	}
}

func TestTravellingBetweenSystemsDrawsTheRoute(t *testing.T) {
	m, _ := commandModel(t)
	galaxy(m)
	r := &m.snap.Replicants[0]
	r.Activity, r.Destination = game.Traveling, "FAR-5-L4"
	r.Task = &game.Task{Label: "travel → FAR-5-L4", StartedAt: m.now.Add(-time.Minute), EndsAt: m.now.Add(time.Minute)}
	if got := m.destStar(*r); got != "FAR" {
		t.Fatalf("FAR-5-L4 is in FAR, got %q", got)
	}
	send(m, "3")
	before := ansi.Strip(screen(m))
	if strings.Count(before, "∙") < 3 {
		t.Fatalf("a route should be drawn between the stars:\n%s", before)
	}
	m.now = m.now.Add(50 * time.Second)
	if ansi.Strip(screen(m)) == before {
		t.Fatal("the replicant should move along the route as time passes")
	}
}

func TestMidSurgeRouteStartsFromTheOrigin(t *testing.T) {
	m, _ := commandModel(t)
	galaxy(m)
	r := &m.snap.Replicants[0]
	home := r.Star
	r.Star, r.Location, r.From = "", "", home
	r.Activity, r.Destination = game.Traveling, "KENUEL"
	r.Task = &game.Task{StartedAt: m.now.Add(-time.Minute), EndsAt: m.now.Add(time.Minute)}
	send(m, "3")
	out := ansi.Strip(screen(m))
	if strings.Count(out, "▲") == 0 || !strings.Contains(out, "1.3 ly") || !strings.Contains(out, "Bob-1 → KENUEL") {
		t.Fatalf("mid-surge, the route and distances should start from the origin:\n%s", out)
	}
}

func TestRenameNamesThePlanetNotALagrangePoint(t *testing.T) {
	pp := newPlacePick(commands.Catalogue[slices.IndexFunc(commands.Catalogue, func(c commands.Command) bool { return c.Name == "rename" })].Args[0], "SOL", "")
	pp.useLocations([]string{"SOL-3"}, map[string]bool{"SOL-3": true}, nil)
	if pp.value() != "SOL-3" || slices.Contains(pp.rows(), "lagrange") {
		t.Fatalf("rename should send the planet itself, got %q %v", pp.value(), pp.rows())
	}
}

func TestFerryStartsInTheSystemTheDeviceIsIn(t *testing.T) {
	m, _ := commandModel(t)
	r := &m.snap.Replicants[0]
	other := ""
	for _, st := range m.snap.Stars {
		if st.Designation != r.Star {
			other = st.Designation
			break
		}
	}
	r.Devices = append(r.Devices, game.Device{Code: "TC91FF22", Type: "ami_transport_controller", Location: other + "-1", Features: []string{"ami"},
		Commands: []string{"set_directive"}})
	send(m, "2", "enter")
	m.devSel = len(r.Devices) - 1
	send(m, "a")
	typeText(m, "ferry")
	send(m, "enter")
	pp := m.cmdp.places[0]
	if pp == nil || pp.system != other || pp.systems[0] != other {
		t.Fatalf("ferry should start in %s, where the controller is, got %+v", other, pp)
	}
}

func TestStartMiningStepsResourceAndSite(t *testing.T) {
	m, _ := commandModel(t)
	r := &m.snap.Replicants[0]
	r.Devices = append(r.Devices, game.Device{Code: "MD000001", Type: "mining_drone", Location: r.Location})
	send(m, "2", "enter")
	m.devSel = len(r.Devices) - 1
	send(m, "a")
	typeText(m, "start")
	send(m, "enter")
	m.cmdp.sites = []string{"SOL-4-SAL-1"}
	out := screen(m)
	if !strings.Contains(out, "resource: ◂ structural ▸") || !strings.Contains(out, "site:     ◂ any site ▸") {
		t.Fatalf("start_mining should show resource and site steppers:\n%s", out)
	}
	send(m, "right", "tab")
	if got := m.cmdp.args(); got["resource_type"] != commands.Resources[1] || got["target"] != "" {
		t.Fatalf("→ should step the resource and leave any site, got %v", got)
	}
}

func TestEveryChoiceArgIsAStepperRow(t *testing.T) {
	m := controllerModel(t)
	typeText(m, "gather_salvage")
	send(m, "enter")
	if out := screen(m); !strings.Contains(out, "recall:   ◂ yes ▸") {
		t.Fatalf("recall should be a stepper row like the place picker:\n%s", out)
	}
}
