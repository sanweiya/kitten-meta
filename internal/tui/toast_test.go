package tui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/cx/kitten-meta/internal/config"
	"github.com/cx/kitten-meta/internal/controller"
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

func hasEnableMouseCmd(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	want := tea.EnableMouseCellMotion()
	msg := cmd()
	if msg == want {
		return true
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, sub := range batch {
			if sub != nil && sub() == want {
				return true
			}
		}
	}
	return false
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

func TestFinishEditorAndResumeRestoreMouse(t *testing.T) {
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
	_, cmd := m.Update(done)
	if !hasEnableMouseCmd(cmd) {
		t.Fatal("finishEditor Update did not re-enable mouse cell motion")
	}

	errDone := m.finishEditor(execEditorMsg{path: tmp, id: "p1"}, errTest)
	if _, cmd = m.Update(errDone); !hasEnableMouseCmd(cmd) {
		t.Fatal("finishEditor error Update did not re-enable mouse cell motion")
	}

	if _, cmd = m.Update(tea.ResumeMsg{}); !hasEnableMouseCmd(cmd) {
		t.Fatal("ResumeMsg did not re-enable mouse cell motion")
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
	if _, cmd = m.Update(unchanged); !hasEnableMouseCmd(cmd) {
		t.Fatal("unchanged finishEditor did not re-enable mouse cell motion")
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
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if cmd == nil || cmd() != tea.Quit() {
		t.Fatal("Ctrl+C did not quit from modal")
	}
	m = &Model{ctrl: &quietBackend{}, searchMode: true}
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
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

type toastTestError struct{}

func (toastTestError) Error() string { return "boom" }

var errTest = toastTestError{}
