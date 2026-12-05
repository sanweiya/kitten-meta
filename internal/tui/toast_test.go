package tui

import (
	"os"
	"path/filepath"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/cx/kitten-meta/internal/config"
	"github.com/cx/kitten-meta/internal/controller"
)

// quietBackend only implements what actionDoneMsg reconciliation touches.
type quietBackend struct {
	Backend
	saved string
}

func (quietBackend) Settings() config.Settings     { return config.Defaults() }
func (quietBackend) Snapshot() controller.Snapshot { return controller.Snapshot{} }
func (q *quietBackend) SaveProfileContent(_, text string) error {
	q.saved = text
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
}

type toastTestError struct{}

func (toastTestError) Error() string { return "boom" }

var errTest = toastTestError{}
