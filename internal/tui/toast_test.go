package tui

import (
	"image/color"
	"os"
	"path/filepath"
	"testing"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/sanweiya/kitten-meta/internal/config"
	"github.com/sanweiya/kitten-meta/internal/controller"
	"github.com/sanweiya/kitten-meta/internal/mihomo"
)

// quietBackend only implements what actionDoneMsg reconciliation touches.
type quietBackend struct {
	Backend
	saved    string
	lastPage string
}

func (quietBackend) Settings() config.Settings       { return config.Defaults() }
func (quietBackend) Snapshot() controller.Snapshot   { return controller.Snapshot{} }
func (quietBackend) Events() <-chan controller.Event { return nil }
func (quietBackend) Profiles() []controller.ProfileSummary {
	return nil
}
func (q *quietBackend) SaveProfileContent(_, text string) error {
	q.saved = text
	return nil
}
func (q *quietBackend) SetLastPage(page string) error {
	q.lastPage = page
	return nil
}

func TestActionDoneDoesNotToastRoutineSuccess(t *testing.T) {
	m := &Model{ctrl: &quietBackend{}}
	updated, _ := m.Update(actionDoneMsg{label: "设置系统代理"})
	got := updated.(*Model)
	if !got.toast.Until.IsZero() {
		t.Fatalf("routine success toasted: %+v", got.toast)
	}

	updated, _ = m.Update(actionDoneMsg{label: "设置系统代理", err: errTest})
	if got = updated.(*Model); got.toast.Level != "error" {
		t.Fatalf("error toast missing: %+v", got.toast)
	}

	updated, _ = m.Update(actionDoneMsg{label: "测试延迟", info: "node-a · 42 ms"})
	if got = updated.(*Model); got.toast.Level != "info" || got.toast.Text == "" {
		t.Fatalf("info toast missing: %+v", got.toast)
	}
}

func TestFinishEditorAndViewDeclaresMouseMode(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "profile.yaml")
	if err := os.WriteFile(tmp, []byte("port: 7890\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	qb := &quietBackend{}
	m := &Model{ctrl: qb}
	done := m.finishEditor(execEditorMsg{path: tmp, id: "p1"}, nil)
	if qb.saved != "port: 7890\n" {
		t.Fatalf("saved content = %q", qb.saved)
	}
	_, _ = m.Update(done)
	if v := m.View(); !v.AltScreen || v.MouseMode != tea.MouseModeCellMotion {
		t.Fatalf("view after finishEditor did not declare altscreen+mouse: %+v", v)
	}

	errDone := m.finishEditor(execEditorMsg{path: tmp, id: "p1"}, errTest)
	_, _ = m.Update(errDone)
	if v := m.View(); v.MouseMode != tea.MouseModeCellMotion {
		t.Fatalf("view after finishEditor error did not keep mouse mode: %+v", v)
	}

	_, _ = m.Update(tea.ResumeMsg{})
	if v := m.View(); v.MouseMode != tea.MouseModeCellMotion {
		t.Fatalf("view after ResumeMsg did not keep mouse mode: %+v", v)
	}

	// Unchanged editor buffer must not call SaveProfileContent.
	tmp2 := filepath.Join(t.TempDir(), "unchanged.yaml")
	if err := os.WriteFile(tmp2, []byte("port: 7890\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	qb.saved = ""
	unchanged := m.finishEditor(execEditorMsg{path: tmp2, id: "p1", original: "port: 7890\n"}, nil)
	if qb.saved != "" {
		t.Fatalf("unchanged editor content was saved unexpectedly: %q", qb.saved)
	}
	_, _ = m.Update(unchanged)
	if v := m.View(); v.MouseMode != tea.MouseModeCellMotion {
		t.Fatalf("view after unchanged finishEditor did not keep mouse mode: %+v", v)
	}
}

func TestPendingRestartClearsOnlyAfterRealRestart(t *testing.T) {
	t0 := time.Now().Add(-time.Minute)
	m := &Model{
		ctrl: &quietBackend{},
		snap: controller.Snapshot{State: controller.StateRunning, PID: 100, StartedAt: t0},
	}
	m.Update(coreInstallMsg{path: "/bin/mihomo"})
	if !m.pendingRestart {
		t.Fatal("pendingRestart should be set after core install")
	}
	// Routine 1Hz tick for the same core process must not clear pendingRestart.
	m.Update(eventMsg(controller.Event{
		Type: controller.EventState,
		Data: controller.Snapshot{State: controller.StateRunning, PID: 100, StartedAt: t0},
	}))
	if !m.pendingRestart {
		t.Fatal("routine state tick cleared pendingRestart prematurely")
	}
	// A restarted process (new PID / StartedAt) clears pendingRestart.
	m.Update(eventMsg(controller.Event{
		Type: controller.EventState,
		Data: controller.Snapshot{State: controller.StateRunning, PID: 200, StartedAt: time.Now()},
	}))
	if m.pendingRestart {
		t.Fatal("pendingRestart was not cleared after core restart")
	}
}

func TestToastExpiresViaTimerMsg(t *testing.T) {
	m := &Model{ctrl: &quietBackend{}, page: PageLogs}
	_, cmd := m.Update(ToastMsg{Level: "info", Text: "saved"})
	if cmd == nil || m.toast.Until.IsZero() {
		t.Fatal("expected toast and expiry command")
	}
	m.toast.Until = time.Now().Add(-time.Millisecond)
	m.Update(toastExpireMsg(m.toastSeq))
	if !m.toast.Until.IsZero() {
		t.Fatalf("toast was not cleared by toastExpireMsg: %+v", m.toast)
	}
}

func TestCtrlCQuitsInsideModalAndSearch(t *testing.T) {
	m := &Model{ctrl: &quietBackend{}, modal: newHelpModal()}
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if cmd == nil || cmd() != tea.Quit() {
		t.Fatal("Ctrl+C did not quit from modal")
	}
	m = &Model{ctrl: &quietBackend{}, searchMode: true}
	_, cmd = m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if cmd == nil || cmd() != tea.Quit() {
		t.Fatal("Ctrl+C did not quit from searchMode")
	}
}

func TestNavigateRoundTripDoesNotPersistStalePage(t *testing.T) {
	qb := &quietBackend{}
	st := config.Defaults()
	st.LastPage = "overview"
	m := &Model{
		ctrl:     qb,
		settings: st,
		page:     PageOverview,
	}
	m.navigate(PageProfiles, true)
	seqProfiles := m.pageSaveSeq
	m.navigate(PageOverview, true)

	// Fire the stale timer from visiting Profiles after returning to Overview.
	m.Update(saveLastPageMsg{seq: seqProfiles, page: "profiles"})
	if m.settings.LastPage != "overview" {
		t.Fatalf("stale page tick overwrote LastPage to %q", m.settings.LastPage)
	}
	if qb.lastPage != "" {
		t.Fatalf("stale SetLastPage invoked with %q", qb.lastPage)
	}
}

func TestKeyAndMouseReleaseDoNotDoubleTrigger(t *testing.T) {
	m := &Model{ctrl: &quietBackend{}, page: PageOverview}
	m.Update(tea.KeyReleaseMsg{Code: '2', Text: "2"})
	if m.page != PageOverview {
		t.Fatalf("KeyReleaseMsg navigated page to %v", m.page)
	}
	m.modal = newConfirm("确认", "测试", func() tea.Cmd {
		t.Fatal("KeyReleaseMsg triggered confirm modal")
		return nil
	})
	m.Update(tea.KeyReleaseMsg{Code: 'y', Text: "y"})
	if m.modal == nil {
		t.Fatal("KeyReleaseMsg closed confirm modal")
	}

	m.modal = nil
	m.width, m.height, m.ready = 100, 30, true
	m.View()
	if len(m.mouseZones) == 0 {
		t.Fatal("expected mouse zones")
	}
	z := m.mouseZones[0]
	m.Update(tea.MouseReleaseMsg{Button: tea.MouseLeft, X: z.x + 1, Y: z.y})
	if m.modal != nil || m.page != PageOverview {
		t.Fatalf("MouseReleaseMsg triggered zone click: page=%v modal=%v", m.page, m.modal)
	}
}

func TestMouseWheelScrollsPagesAndHelpModal(t *testing.T) {
	m := testModel()
	m.page = PageLogs
	m.logFollow = true
	m.logScroll = 10
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp, X: 30, Y: 10})
	if m.logFollow || m.logScroll != 7 {
		t.Fatalf("wheel up on logs = (follow=%v, scroll=%d), want (false, 7)", m.logFollow, m.logScroll)
	}

	m.openHelp()
	m.modal.scroll = 0
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown, X: 30, Y: 10})
	if m.modal.scroll != 1 {
		t.Fatalf("wheel down on help modal scroll = %d, want 1", m.modal.scroll)
	}
}

func TestPasteMsgUpdatesPromptSearchAndCmdInputs(t *testing.T) {
	m := testModel()
	m.searchInput = textinput.New()
	m.cmdInput = textinput.New()
	m.modal = newPrompt("订阅", "hint", "", nil)
	m.Update(tea.PasteMsg{Content: "https://example.com/sub"})
	if got := m.modal.input.Value(); got != "https://example.com/sub" {
		t.Fatalf("prompt paste value = %q", got)
	}
	m.modal = nil

	m.searchMode = true
	m.searchInput.Focus()
	m.Update(tea.PasteMsg{Content: "hk-node"})
	if m.searchInput.Value() != "hk-node" || m.search != "hk-node" {
		t.Fatalf("search paste got input=%q search=%q", m.searchInput.Value(), m.search)
	}
	m.searchMode = false

	m.cmdMode = true
	m.cmdInput.Focus()
	m.Update(tea.PasteMsg{Content: "mode global"})
	if got := m.cmdInput.Value(); got != "mode global" {
		t.Fatalf("cmd paste value = %q", got)
	}
}

type themeTestBackend struct {
	quietBackend
}

func (themeTestBackend) Metrics() controller.Metrics          { return controller.Metrics{} }
func (themeTestBackend) History() []controller.Sample         { return nil }
func (themeTestBackend) Logs() []controller.LogEntry          { return nil }
func (themeTestBackend) Connections() []mihomo.Connection     { return nil }
func (themeTestBackend) Rules() []mihomo.Rule                 { return nil }
func (themeTestBackend) Proxies() controller.ProxiesView      { return controller.ProxiesView{} }

func TestAdaptiveBackgroundColorThemeSwitching(t *testing.T) {
	t.Cleanup(func() { applyTheme(true) })
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	m := New(Options{Controller: &themeTestBackend{}})
	if !m.darkBg {
		t.Fatal("default theme should be dark")
	}
	initCmd := m.Init()
	if initCmd == nil {
		t.Fatal("Init() returned nil cmd")
	}
	batchMsg, ok := initCmd().(tea.BatchMsg)
	if !ok {
		t.Fatalf("Init() msg = %T, want tea.BatchMsg", initCmd())
	}
	wantReq := tea.RequestBackgroundColor()
	hasReq := false
	for _, cmd := range batchMsg {
		if cmd != nil && cmd() == wantReq {
			hasReq = true
			break
		}
	}
	if !hasReq {
		t.Fatal("Init() batch did not include tea.RequestBackgroundColor")
	}

	m.modal = newPrompt("订阅", "hint", "", nil)
	darkFg := cFg
	darkMint := cMint

	// Light terminal background switches palette and input styles.
	m.Update(tea.BackgroundColorMsg{Color: color.RGBA{R: 250, G: 250, B: 250, A: 255}})
	if m.darkBg || currentThemeIsDark {
		t.Fatalf("expected light theme after white BackgroundColorMsg: m.darkBg=%v currentThemeIsDark=%v", m.darkBg, currentThemeIsDark)
	}
	if cFg == darkFg || cMint == darkMint {
		t.Fatal("palette did not change on light theme switch")
	}
	if m.searchInput.Styles().Cursor.Color != cMint || m.modal.input.Styles().Cursor.Color != cMint {
		t.Fatal("textinput cursor color was not synced with light theme")
	}

	// ResumeMsg re-requests terminal background color.
	_, resumeCmd := m.Update(tea.ResumeMsg{})
	if resumeCmd == nil || resumeCmd() != wantReq {
		t.Fatal("ResumeMsg did not re-request background color")
	}

	// Dark terminal background restores dark palette.
	m.Update(tea.BackgroundColorMsg{Color: color.RGBA{R: 15, G: 17, B: 23, A: 255}})
	if !m.darkBg || !currentThemeIsDark {
		t.Fatalf("expected dark theme after dark BackgroundColorMsg: m.darkBg=%v currentThemeIsDark=%v", m.darkBg, currentThemeIsDark)
	}
	if cFg != darkFg || cMint != darkMint {
		t.Fatal("palette did not restore dark colors")
	}
}

type toastTestError struct{}

func (toastTestError) Error() string { return "boom" }

var errTest = toastTestError{}
