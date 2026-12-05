package app

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/sanweiya/kitten-meta/internal/config"
	"github.com/sanweiya/kitten-meta/internal/ipc"
	"github.com/sanweiya/kitten-meta/internal/paths"
)

func TestDesktopShouldOpenTUI(t *testing.T) {
	cases := []struct {
		page   string
		show   bool
		silent bool
		want   bool
	}{
		{"", false, true, false},
		{"", false, false, true},
		{"", true, true, true},
		{"settings", false, true, true},
		{"settings", false, false, true},
	}
	for _, c := range cases {
		if got := desktopShouldOpenTUI(c.page, c.show, c.silent); got != c.want {
			t.Fatalf("page=%q show=%v silent=%v got=%v want=%v", c.page, c.show, c.silent, got, c.want)
		}
	}
}

func TestDuplicateTUIRunDoesNotRotateActiveLog(t *testing.T) {
	base := t.TempDir()
	t.Setenv("KITTEN_META_HOME", filepath.Join(base, "home"))
	t.Setenv("KITTEN_META_CONFIG", filepath.Join(base, "cfg"))
	t.Setenv("KITTEN_META_RUNTIME", filepath.Join(base, "rt"))
	t.Setenv("KITTEN_META_SOCKET", filepath.Join(base, "rt", "control.sock"))
	// Isolate system.ActivateWindow from host wmctrl/xdotool binaries.
	t.Setenv("PATH", t.TempDir())

	p := paths.Resolve()
	if err := p.Ensure(); err != nil {
		t.Fatal(err)
	}
	oversized := make([]byte, (2<<20)+64)
	if err := os.WriteFile(p.TUILog, oversized, 0o600); err != nil {
		t.Fatal(err)
	}
	lock, err := acquireTUILock(p)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
		_ = lock.Close()
	}()

	if err := Run(Options{}); err != nil {
		t.Fatalf("duplicate Run returned %v", err)
	}
	if info, err := os.Stat(p.TUILog); err != nil || info.Size() != int64(len(oversized)) {
		t.Fatalf("active TUI log was rotated/modified: stat=(%v, %v)", info, err)
	}
	if _, err := os.Stat(p.TUILog + ".1"); !os.IsNotExist(err) {
		t.Fatalf("active TUI log unexpectedly rotated to .1: err=%v", err)
	}
}

func TestEnsureDaemonReportsBootFailureAndCleansBootLog(t *testing.T) {
	base := t.TempDir()
	t.Setenv("KITTEN_META_HOME", filepath.Join(base, "home"))
	t.Setenv("KITTEN_META_CONFIG", filepath.Join(base, "cfg"))
	t.Setenv("KITTEN_META_RUNTIME", filepath.Join(base, "rt"))
	t.Setenv("KITTEN_META_SOCKET", filepath.Join(base, "rt", "control.sock"))
	// Isolate system.ActivateWindow from host wmctrl/xdotool binaries.
	t.Setenv("PATH", t.TempDir())

	script := filepath.Join(base, "fail-daemon.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho 'boom early error' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KITTEN_META_DAEMON", script)

	p := paths.Resolve()
	if err := p.Ensure(); err != nil {
		t.Fatal(err)
	}
	err := ensureDaemon(p, Options{})
	if err == nil || !strings.Contains(err.Error(), "boom early error") {
		t.Fatalf("expected early boot failure details, got %v", err)
	}
	matches, _ := filepath.Glob(filepath.Join(p.Runtime, "daemon-boot-*.log"))
	if len(matches) != 0 {
		t.Fatalf("temporary boot logs leaked: %v", matches)
	}
}

func TestDesktopSilentStartQueriesTargetSocket(t *testing.T) {
	base := t.TempDir()
	cfgDir := filepath.Join(base, "cfg")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	localSettings := filepath.Join(cfgDir, "settings.json")
	st, err := config.LoadSettings(localSettings)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Set(func(s *config.Settings) { s.SilentStart = false }); err != nil {
		t.Fatal(err)
	}

	sock := filepath.Join(base, "remote.sock")
	srv, err := ipc.NewServer(sock, func(cmd string, args map[string]any) (any, error) {
		if cmd == "settings" {
			return config.Settings{SilentStart: true}, nil
		}
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	silent, err := desktopSilentStart(paths.Paths{Settings: localSettings, Socket: sock})
	if err != nil {
		t.Fatal(err)
	}
	if !silent {
		t.Fatal("expected desktopSilentStart to use target daemon's SilentStart=true over local false")
	}
}
