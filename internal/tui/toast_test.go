package tui

import (
	"testing"

	"github.com/cx/kitten-meta/internal/config"
	"github.com/cx/kitten-meta/internal/controller"
)

// quietBackend only implements what actionDoneMsg reconciliation touches.
type quietBackend struct {
	Backend
}

func (quietBackend) Settings() config.Settings     { return config.Defaults() }
func (quietBackend) Snapshot() controller.Snapshot { return controller.Snapshot{} }

func TestActionDoneDoesNotToastRoutineSuccess(t *testing.T) {
	m := &Model{ctrl: quietBackend{}}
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

type toastTestError struct{}

func (toastTestError) Error() string { return "boom" }

var errTest = toastTestError{}
