package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/osesantos/bobiverse/internal/localstate"
	"github.com/osesantos/bobiverse/internal/replicant"
)

// API is what the TUI calls on Replicant Space directly: account setup, token checks and marking messages read.
type API interface {
	Register(ctx context.Context, email, name, timezone string) (string, error)
	Recover(ctx context.Context, email string) (string, error)
	Verify(ctx context.Context, linkOrToken string) (replicant.Verification, error)
	Me(ctx context.Context, token string) (replicant.Me, error)
	MarkRead(ctx context.Context, token string, ids []int64) error
	Send(ctx context.Context, token, method, path string, body, out any) error
}

type accountMode int

const (
	modeCreate accountMode = iota
	modeRotate
)

type accountStage int

const (
	stageRequest accountStage = iota
	stageVerify
)

const accountTimeout = 20 * time.Second

type accountRequestedMsg struct {
	message string
	err     error
}

type accountVerifiedMsg struct {
	v     replicant.Verification
	err   error
	input string
}

// tokenCheckedMsg is the answer to GET /v1/accounts/me for the stored token.
type tokenCheckedMsg struct {
	me  replicant.Me
	err error
}

// keyPastedMsg is the fallback when the Verify field held the API key itself rather than the email link.
type keyPastedMsg struct {
	me        replicant.Me
	token     string
	err       error
	verifyErr error
}

const meKey = "accounts/me"

// accountForm is the register / rotate popup; focus 0 is the mode toggle in the request stage.
type accountForm struct {
	mode   accountMode
	stage  accountStage
	focus  int
	labels []string
	inputs []textinput.Model
	busy   bool
	info   string
	err    string
	email  string
	name   string
}

// pendingAccount is cached between the request and the verify step, so a restart resumes at verify.
type pendingAccount struct {
	Mode        accountMode `json:"mode"`
	Email       string      `json:"email"`
	Message     string      `json:"message"`
	RequestedAt time.Time   `json:"requested_at"`
}

const (
	pendingKey = "account/pending"
	pendingTTL = time.Hour
)

func newInput(placeholder, value string, secret bool) textinput.Model {
	in := textinput.New()
	in.Placeholder = placeholder
	in.SetValue(value)
	in.CharLimit = 512
	in.SetWidth(42)
	if secret {
		in.EchoMode = textinput.EchoPassword
		in.EchoCharacter = '•'
	}
	return in
}

func newAccountForm(mode accountMode, pr localstate.Profile) *accountForm {
	f := &accountForm{mode: mode, email: pr.Email, name: pr.Name}
	f.build(pr.Email)
	return f
}

// build lays out the inputs for the current mode and stage, keeping a typed email across the toggle.
func (f *accountForm) build(email string) {
	switch {
	case f.stage == stageVerify:
		f.labels = []string{"Verification link"}
		f.inputs = []textinput.Model{newInput("paste the link or token from the email", "", true)}
		f.focus = 0
	case f.mode == modeCreate:
		f.labels = []string{"Email", "Name", "Timezone"}
		f.inputs = []textinput.Model{
			newInput("bob@example.com", email, false),
			newInput("Bob", f.name, false),
			newInput("Europe/London or +02:00", localTimezone(), false),
		}
	default:
		f.labels = []string{"Email"}
		f.inputs = []textinput.Model{newInput("the email on your account", email, false)}
	}
}

// fieldOffset is 1 when the toggle row takes focus slot 0.
func (f *accountForm) fieldOffset() int {
	if f.stage == stageRequest {
		return 1
	}
	return 0
}

func (f *accountForm) focusCmd() tea.Cmd {
	var cmd tea.Cmd
	for i := range f.inputs {
		if i+f.fieldOffset() == f.focus {
			cmd = f.inputs[i].Focus()
		} else {
			f.inputs[i].Blur()
		}
	}
	return cmd
}

func (f *accountForm) value(label string) string {
	for i, l := range f.labels {
		if l == label {
			return strings.TrimSpace(f.inputs[i].Value())
		}
	}
	return ""
}

func (f *accountForm) validate() string {
	if f.stage == stageVerify {
		if replicant.VerificationToken(f.inputs[0].Value()) == "" {
			return "paste the verification link from the email"
		}
		return ""
	}
	if e := f.value("Email"); !strings.Contains(e, "@") || !strings.Contains(e, ".") {
		return "enter a valid email"
	}
	if f.mode == modeCreate && f.value("Name") == "" {
		return "enter a name for your replicant account"
	}
	return ""
}

// localTimezone reads the IANA zone from $TZ or the /etc/localtime link, else UTC.
func localTimezone() string {
	if tz := os.Getenv("TZ"); tz != "" {
		return strings.TrimPrefix(tz, ":")
	}
	if target, err := os.Readlink("/etc/localtime"); err == nil {
		if _, zone, ok := strings.Cut(target, "zoneinfo/"); ok {
			return filepath.Clean(zone)
		}
	}
	return "UTC"
}

func (m *Model) openAccount() tea.Cmd {
	mode := modeCreate
	if m.token != "" {
		mode = modeRotate
	}
	m.acct = newAccountForm(mode, m.profile)
	var p pendingAccount
	if e, ok, _ := m.local.Cache.Get(pendingKey, &p); ok && e.Fresh {
		f := m.acct
		f.mode, f.email, f.stage = p.Mode, p.Email, stageVerify
		f.info = fmt.Sprintf("%s (sent to %s %s ago)", p.Message, p.Email, ago(m.now, p.RequestedAt))
		f.build("")
	}
	return m.acct.focusCmd()
}

func (m *Model) updateAccount(msg tea.KeyPressMsg) tea.Cmd {
	f := m.acct
	if f.busy {
		return nil
	}
	last := f.fieldOffset() + len(f.inputs) - 1
	k := msg.String()
	onToggle := f.stage == stageRequest && f.focus == 0
	switch {
	case k == "esc":
		m.acct = nil
		return nil
	case k == "tab" || k == "down":
		f.focus = min(f.focus+1, last)
		return f.focusCmd()
	case (k == "shift+tab" || k == "up") && f.stage == stageVerify:
		f.stage, f.err, f.info = stageRequest, "", ""
		f.focus = 0
		f.build(f.email)
		_ = m.local.Cache.Delete(pendingKey)
		return f.focusCmd()
	case k == "shift+tab" || k == "up":
		f.focus = max(f.focus-1, 0)
		return f.focusCmd()
	case onToggle && (k == "left" || k == "right" || k == "h" || k == "l" || k == "space"):
		f.mode = 1 - f.mode
		f.err = ""
		f.build(f.value("Email"))
		return nil
	case k == "enter" && f.focus < last:
		f.focus++
		return f.focusCmd()
	case k == "enter":
		if f.err = f.validate(); f.err != "" {
			return nil
		}
		f.busy = true
		return m.submitAccount()
	case onToggle:
		return nil
	}
	i := f.focus - f.fieldOffset()
	var cmd tea.Cmd
	f.inputs[i], cmd = f.inputs[i].Update(msg)
	return cmd
}

func (m *Model) submitAccount() tea.Cmd {
	f, api := m.acct, m.api
	if f.stage == stageVerify {
		link := f.inputs[0].Value()
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), accountTimeout)
			defer cancel()
			v, err := api.Verify(ctx, link)
			return accountVerifiedMsg{v: v, err: err, input: link}
		}
	}
	email, name, tz, mode := f.value("Email"), f.value("Name"), f.value("Timezone"), f.mode
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), accountTimeout)
		defer cancel()
		var msg string
		var err error
		if mode == modeCreate {
			msg, err = api.Register(ctx, email, name, tz)
		} else {
			msg, err = api.Recover(ctx, email)
		}
		return accountRequestedMsg{message: msg, err: err}
	}
}

func (m *Model) accountResult(msg tea.Msg) tea.Cmd {
	f := m.acct
	if f == nil {
		return nil
	}
	f.busy = false
	switch msg := msg.(type) {
	case accountRequestedMsg:
		if msg.err != nil {
			f.err = msg.err.Error()
			return nil
		}
		f.email = f.value("Email")
		m.rememberRequest(f, msg.message)
		f.err, f.info, f.stage = "", msg.message, stageVerify
		f.build("")
		return f.focusCmd()
	case accountVerifiedMsg:
		if replicant.IsStatus(msg.err, 404, 410) {
			f.busy = true
			return m.tryAsKey(msg.input, msg.err)
		}
		if msg.err != nil {
			f.err = msg.err.Error()
			return nil
		}
		err := m.keys.Save(msg.v.Token)
		m.loadToken()
		if err == nil {
			err = m.rememberVerified(msg.v)
		}
		m.acct = nil
		ok := "API token stored in the OS keyring"
		if msg.v.ReplicantCode != "" {
			ok += fmt.Sprintf(" · replicant %s (%s)", msg.v.ReplicantName, msg.v.ReplicantCode)
		}
		m.flash(err, ok)
		if err == nil {
			return m.checkToken()
		}
	case keyPastedMsg:
		if msg.err != nil {
			f.err = msg.verifyErr.Error() + ". If you already opened the link in a browser, paste the API key it showed."
			return nil
		}
		m.acct = nil
		err := m.keys.Save(msg.token)
		m.loadToken()
		if err == nil {
			err = m.applyMe(msg.me)
		}
		m.flash(err, "That was the API key itself, so it is stored"+m.replicantSuffix())
	}
	return nil
}

// tryAsKey checks whether text pasted into Verify is really an API key, using one read-only call.
func (m *Model) tryAsKey(input string, verifyErr error) tea.Cmd {
	api, tok := m.api, strings.TrimSpace(input)
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), accountTimeout)
		defer cancel()
		me, err := api.Me(ctx, tok)
		return keyPastedMsg{me: me, token: tok, err: err, verifyErr: verifyErr}
	}
}

// checkToken confirms the stored token with GET /v1/accounts/me; nil when no token is stored.
func (m *Model) checkToken() tea.Cmd {
	if m.token == "" {
		return nil
	}
	api, tok := m.api, m.token
	m.checking = true
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), accountTimeout)
		defer cancel()
		me, err := api.Me(ctx, tok)
		return tokenCheckedMsg{me: me, err: err}
	}
}

func (m *Model) tokenChecked(msg tokenCheckedMsg) {
	switch {
	case replicant.IsStatus(msg.err, 401, 403):
		m.flash(fmt.Errorf("Replicant Space rejected the stored token, rotate it with r"), "")
	case msg.err != nil:
		m.flash(fmt.Errorf("could not check the token: %w", msg.err), "")
	default:
		m.flash(m.applyMe(msg.me), "Token works"+m.replicantSuffix())
	}
}

// applyMe records the account behind a working token and clears any pending request.
func (m *Model) applyMe(me replicant.Me) error {
	p := &m.profile
	p.Email, p.Name, p.Timezone = me.Email, me.Name, me.Timezone
	if len(me.Replicants) > 0 {
		p.ReplicantCode, p.ReplicantName = me.Replicants[0].Code, me.Replicants[0].Name
	}
	if p.VerifiedAt.IsZero() {
		p.VerifiedAt = m.now
	}
	p.UpdatedAt = m.now
	_ = m.local.Cache.Delete(pendingKey)
	_ = m.local.Cache.Put(meKey, me, 5*time.Minute)
	return m.local.Profiles.Save(m.profile)
}

func (m *Model) replicantSuffix() string {
	if m.profile.ReplicantCode == "" {
		return ""
	}
	return fmt.Sprintf(" · replicant %s (%s)", m.profile.ReplicantName, m.profile.ReplicantCode)
}

func (m *Model) accountPopup() string {
	f := m.acct
	w := 72
	var lines []string
	if f.stage == stageRequest {
		tab := func(label string, on bool) string {
			if on {
				return sTabOn.Render(label)
			}
			return sTabOff.Render(label)
		}
		cursor := "  "
		if f.focus == 0 {
			cursor = sPrimary.Render("▸ ")
		}
		lines = append(lines, cursor+tab("CREATE ACCOUNT", f.mode == modeCreate)+" "+tab("ROTATE TOKEN", f.mode == modeRotate), "")
		if f.mode == modeCreate {
			lines = append(lines, sMuted.Render("Registers a new account. You get a verification email."))
		} else {
			lines = append(lines, sMuted.Render("Emails a new verification link for an existing account."),
				sWarn.Render("⚠ Verifying it invalidates your current token."))
		}
	} else {
		lines = append(lines, sGood.Render("✔ "+f.info), "",
			sMuted.Render("Paste the link from the email. It works for 10 minutes."),
			sMuted.Render("The API token goes straight to the keyring."))
	}
	lines = append(lines, "")
	for i, l := range f.labels {
		label := sMuted.Render(fmt.Sprintf("%-18s", l))
		if i+f.fieldOffset() == f.focus {
			label = sPrimary.Render(fmt.Sprintf("%-18s", l))
		}
		lines = append(lines, label+f.inputs[i].View())
	}
	lines = append(lines, "")
	switch {
	case f.busy:
		spin := []string{"◐", "◓", "◑", "◒"}[m.frame%4]
		lines = append(lines, sInfo.Render(spin+" transmitting to Replicant Space…"))
	case f.err != "":
		lines = append(lines, strings.Split(sBad.Width(w-4).Render("✘ "+f.err), "\n")...)
	default:
		lines = append(lines, "")
	}
	hints := "tab next · enter send · esc close"
	if f.stage == stageVerify {
		hints = "↑ back to the form · " + hints
	}
	if f.stage == stageRequest {
		hints = "←/→ switch mode · " + hints
	}
	lines = append(lines, "", sMuted.Render(hints))
	title := "UPLINK · ACCOUNT"
	if f.stage == stageVerify {
		title = "UPLINK · VERIFY"
	}
	return panel(title, strings.Join(lines, "\n"), w, len(lines)+2, true)
}

func (m *Model) accountOverlay(h int) string {
	return lipgloss.Place(m.w, h, lipgloss.Center, lipgloss.Center, m.accountPopup())
}

// rememberRequest saves what the user typed and the pending verify step; failures only cost the convenience.
func (m *Model) rememberRequest(f *accountForm, message string) {
	m.profile.Email = f.value("Email")
	if f.mode == modeCreate {
		m.profile.Name, m.profile.Timezone = f.value("Name"), f.value("Timezone")
	}
	m.profile.UpdatedAt = m.now
	_ = m.local.Profiles.Save(m.profile)
	_ = m.local.Cache.Put(pendingKey, pendingAccount{Mode: f.mode, Email: f.email, Message: message, RequestedAt: m.now}, pendingTTL)
}

func (m *Model) rememberVerified(v replicant.Verification) error {
	m.profile.ReplicantCode, m.profile.ReplicantName = v.ReplicantCode, v.ReplicantName
	m.profile.VerifiedAt, m.profile.UpdatedAt = m.now, m.now
	_ = m.local.Cache.Delete(pendingKey)
	return m.local.Profiles.Save(m.profile)
}
