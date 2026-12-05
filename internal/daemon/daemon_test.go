package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/sanweiya/kitten-meta/internal/controller"
	"github.com/sanweiya/kitten-meta/internal/ipc"
	"github.com/sanweiya/kitten-meta/internal/paths"
)

func TestAcquireDaemonLockExclusive(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "daemon.lock")
	const workers = 12
	var okCount atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	held := make(chan *os.File, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			f, err := acquireDaemonLock(lockPath, "/tmp/test.sock")
			if err == nil {
				okCount.Add(1)
				held <- f
			}
		}()
	}
	close(start)
	wg.Wait()
	close(held)
	for f := range held {
		releaseDaemonLock(f)
	}
	if okCount.Load() != 1 {
		t.Fatalf("winners = %d, want 1", okCount.Load())
	}

	// Once released, another daemon should be able to acquire the lock.
	f2, err := acquireDaemonLock(lockPath, "/tmp/test.sock")
	if err != nil {
		t.Fatalf("expected lock to be acquirable after release: %v", err)
	}
	releaseDaemonLock(f2)
}

func TestRunReturnsNilWhenAlreadyLocked(t *testing.T) {
	base := t.TempDir()
	t.Setenv("KITTEN_META_HOME", filepath.Join(base, "home"))
	t.Setenv("KITTEN_META_CONFIG", filepath.Join(base, "cfg"))
	t.Setenv("KITTEN_META_RUNTIME", filepath.Join(base, "rt"))
	t.Setenv("KITTEN_META_SOCKET", filepath.Join(base, "rt", "control.sock"))
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(base, "xdg-runtime"))

	p := paths.Resolve()
	if err := p.Ensure(); err != nil {
		t.Fatal(err)
	}
	lock, err := acquireDaemonLock(p.DaemonLock, p.Socket)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseDaemonLock(lock)

	if err := Run(Options{NoTray: true}); err != nil {
		t.Fatalf("duplicate Run should return nil, got %v", err)
	}
}

func TestTrayManagerStopsAfterRepeatedFastFailures(t *testing.T) {
	base := t.TempDir()
	script := filepath.Join(base, "fake-tray.sh")
	counter := filepath.Join(base, "count.txt")
	body := "#!/bin/sh\necho x >> " + counter + "\nexit 1\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KITTEN_META_TRAY", script)
	t.Setenv("PATH", base)

	p := paths.Paths{
		Logs:    filepath.Join(base, "logs"),
		TrayLog: filepath.Join(base, "logs", "tray.log"),
		Socket:  filepath.Join(base, "control.sock"),
	}
	if err := os.MkdirAll(p.Logs, 0o755); err != nil {
		t.Fatal(err)
	}

	gaveUp := make(chan error, 1)
	tm := &trayManager{
		paths:       p,
		minUptime:   500 * time.Millisecond,
		baseBackoff: 10 * time.Millisecond,
		maxFailures: 3,
		onGiveUp: func(err error) {
			gaveUp <- err
		},
	}
	if err := tm.Start(); err != nil {
		t.Fatal(err)
	}
	defer tm.Stop()

	select {
	case err := <-gaveUp:
		if err == nil {
			t.Fatal("expected non-nil error in onGiveUp")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("trayManager did not stop retrying after repeated fast failures")
	}

	data, err := os.ReadFile(counter)
	if err != nil {
		t.Fatal(err)
	}
	lines := 0
	for _, b := range data {
		if b == '\n' {
			lines++
		}
	}
	if lines != 3 {
		t.Fatalf("spawn count = %d, want 3", lines)
	}
}

func TestRunRejectsDifferentSocketInSameRuntime(t *testing.T) {
	base := t.TempDir()
	t.Setenv("KITTEN_META_HOME", filepath.Join(base, "home"))
	t.Setenv("KITTEN_META_CONFIG", filepath.Join(base, "cfg"))
	t.Setenv("KITTEN_META_RUNTIME", filepath.Join(base, "rt"))
	t.Setenv("KITTEN_META_SOCKET", filepath.Join(base, "rt", "control.sock"))
	t.Setenv("XDG_CURRENT_DESKTOP", "KDE")
	t.Setenv("HOME", filepath.Join(base, "home"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "xdg"))
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(base, "xdg-runtime"))
	t.Setenv("PATH", filepath.Join(base, "bin"))

	sockA := filepath.Join(base, "rt", "control.sock")
	sockB := filepath.Join(base, "rt", "custom.sock")
	errChA := make(chan error, 1)
	go func() {
		errChA <- Run(Options{Socket: sockA, NoTray: true})
	}()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && !ipc.WaitForServer(sockA) {
		time.Sleep(20 * time.Millisecond)
	}
	if !ipc.WaitForServer(sockA) {
		t.Fatal("first daemon did not listen")
	}

	err := Run(Options{Socket: sockB, NoTray: true})
	if err == nil || !strings.Contains(err.Error(), "KITTEN_META_RUNTIME") {
		t.Fatalf("expected conflict error guiding isolated dirs, got %v", err)
	}
	if ipc.WaitForServer(sockB) {
		t.Fatalf("second daemon in same runtime unexpectedly started on %s", sockB)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = ipc.SendCommand(ctx, sockA, ipc.CmdQuit, nil)
	if err := <-errChA; err != nil {
		t.Fatalf("daemon A returned %v", err)
	}
}

func TestRunRejectsSharedDataAcrossDifferentRuntimes(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "home")
	cfg := filepath.Join(base, "cfg")
	rtA := filepath.Join(base, "rt-a")
	rtB := filepath.Join(base, "rt-b")
	sockA := filepath.Join(rtA, "control.sock")
	sockB := filepath.Join(rtB, "control.sock")

	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "xdg"))
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(base, "xdg-runtime"))
	t.Setenv("PATH", filepath.Join(base, "bin"))
	t.Setenv("XDG_CURRENT_DESKTOP", "KDE")
	t.Setenv("KITTEN_META_HOME", home)
	t.Setenv("KITTEN_META_CONFIG", cfg)
	t.Setenv("KITTEN_META_RUNTIME", rtA)
	t.Setenv("KITTEN_META_SOCKET", sockA)

	errChA := make(chan error, 1)
	go func() {
		errChA <- Run(Options{NoTray: true})
	}()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && !ipc.WaitForServer(sockA) {
		time.Sleep(20 * time.Millisecond)
	}
	if !ipc.WaitForServer(sockA) {
		t.Fatal("first daemon did not listen")
	}

	// A different runtime is not enough: sharing data/config would still
	// corrupt settings, profiles, and rotated logs.
	t.Setenv("KITTEN_META_RUNTIME", rtB)
	t.Setenv("KITTEN_META_SOCKET", sockB)
	err := Run(Options{Socket: sockB, NoTray: true})
	if err == nil || !strings.Contains(err.Error(), "数据/配置") {
		t.Fatalf("expected shared-directory conflict, got %v", err)
	}
	if ipc.WaitForServer(sockB) {
		t.Fatalf("daemon sharing data/config unexpectedly started on %s", sockB)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = ipc.SendCommand(ctx, sockA, ipc.CmdQuit, nil)
	if err := <-errChA; err != nil {
		t.Fatalf("daemon A returned %v", err)
	}
}

func TestRunAllowsIsolatedMultiInstance(t *testing.T) {
	base := t.TempDir()
	startInstance := func(name string) (paths.Paths, chan error) {
		inst := filepath.Join(base, name)
		p := paths.Paths{
			Data:       filepath.Join(inst, "home"),
			Config:     filepath.Join(inst, "cfg"),
			Cache:      filepath.Join(inst, "cache"),
			Runtime:    filepath.Join(inst, "rt"),
			Profiles:   filepath.Join(inst, "home", "profiles"),
			Logs:       filepath.Join(inst, "home", "logs"),
			Bin:        filepath.Join(inst, "home", "bin"),
			Geo:        filepath.Join(inst, "home", "geo"),
			State:      filepath.Join(inst, "home", "state"),
			Settings:   filepath.Join(inst, "cfg", "settings.json"),
			ProfileIdx: filepath.Join(inst, "cfg", "profiles.json"),
			RunConfig:  filepath.Join(inst, "rt", "config.yaml"),
			CoreLog:    filepath.Join(inst, "home", "logs", "core.log"),
			AppLog:     filepath.Join(inst, "home", "logs", "app.log"),
			CorePID:    filepath.Join(inst, "rt", "core.pid"),
			Socket:     filepath.Join(inst, "rt", "control.sock"),
			TrayLog:    filepath.Join(inst, "home", "logs", "tray.log"),
			DaemonLog:  filepath.Join(inst, "home", "logs", "daemon.log"),
			TUILog:     filepath.Join(inst, "home", "logs", "tui.log"),
			TUILock:    filepath.Join(inst, "rt", "tui.lock"),
			DaemonPID:  filepath.Join(inst, "rt", "daemon.pid"),
			DaemonLock: filepath.Join(inst, "rt", "daemon.lock"),
		}
		if err := p.Ensure(); err != nil {
			t.Fatal(err)
		}
		return p, make(chan error, 1)
	}

	pA, errChA := startInstance("a")
	pB, errChB := startInstance("b")

	t.Setenv("XDG_CURRENT_DESKTOP", "KDE")
	t.Setenv("HOME", filepath.Join(base, "home"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "xdg"))
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(base, "xdg-runtime"))
	t.Setenv("PATH", filepath.Join(base, "bin"))
	t.Setenv("KITTEN_META_HOME", pA.Data)
	t.Setenv("KITTEN_META_CONFIG", pA.Config)
	t.Setenv("KITTEN_META_RUNTIME", pA.Runtime)
	t.Setenv("KITTEN_META_SOCKET", pA.Socket)
	go func() {
		errChA <- Run(Options{NoTray: true})
	}()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && !ipc.WaitForServer(pA.Socket) {
		time.Sleep(20 * time.Millisecond)
	}
	if !ipc.WaitForServer(pA.Socket) {
		t.Fatal("daemon A did not listen")
	}

	t.Setenv("KITTEN_META_HOME", pB.Data)
	t.Setenv("KITTEN_META_CONFIG", pB.Config)
	t.Setenv("KITTEN_META_RUNTIME", pB.Runtime)
	t.Setenv("KITTEN_META_SOCKET", pB.Socket)
	go func() {
		errChB <- Run(Options{NoTray: true})
	}()
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && !ipc.WaitForServer(pB.Socket) {
		time.Sleep(20 * time.Millisecond)
	}
	if !ipc.WaitForServer(pB.Socket) {
		t.Fatal("isolated daemon B did not listen")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = ipc.SendCommand(ctx, pA.Socket, ipc.CmdQuit, nil)
	_ = ipc.SendCommand(ctx, pB.Socket, ipc.CmdQuit, nil)
	if err := <-errChA; err != nil {
		t.Fatalf("daemon A returned %v", err)
	}
	if err := <-errChB; err != nil {
		t.Fatalf("daemon B returned %v", err)
	}
	for _, f := range []string{pA.Settings, pA.ProfileIdx, pA.DaemonLog, pB.Settings, pB.ProfileIdx, pB.DaemonLog} {
		if _, err := os.Stat(f); err != nil {
			t.Fatalf("expected isolated file %s to exist: %v", f, err)
		}
	}
	for _, tc := range []struct {
		logPath string
		own     string
		other   string
	}{
		{pA.DaemonLog, pA.Socket, pB.Socket},
		{pB.DaemonLog, pB.Socket, pA.Socket},
	} {
		data, err := os.ReadFile(tc.logPath)
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		if !strings.Contains(text, "socket="+tc.own) {
			t.Fatalf("%s does not contain its own socket %s: %q", tc.logPath, tc.own, text)
		}
		if strings.Contains(text, tc.other) {
			t.Fatalf("%s leaked the other instance socket %s: %q", tc.logPath, tc.other, text)
		}
	}
	aSettings, err := os.ReadFile(pA.Settings)
	if err != nil {
		t.Fatal(err)
	}
	bSettings, err := os.ReadFile(pB.Settings)
	if err != nil {
		t.Fatal(err)
	}
	if string(aSettings) == string(bSettings) {
		t.Fatal("two isolated instances produced identical settings; they may share a config directory")
	}
}

func TestDaemonLockPathsGuardEachSharedRoot(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	base := t.TempDir()
	basePaths := paths.Paths{
		Data:    filepath.Join(base, "data"),
		Config:  filepath.Join(base, "cfg"),
		Runtime: filepath.Join(base, "rt"),
	}
	baseLocks := map[string]bool{}
	for _, lock := range daemonLockPaths(basePaths) {
		baseLocks[lock] = true
	}
	if len(baseLocks) != 3 {
		t.Fatalf("expected three root locks, got %v", baseLocks)
	}

	shared := []paths.Paths{
		{Data: basePaths.Data, Config: filepath.Join(base, "cfg2"), Runtime: filepath.Join(base, "rt2")},
		{Data: filepath.Join(base, "data2"), Config: basePaths.Config, Runtime: filepath.Join(base, "rt2")},
		{Data: filepath.Join(base, "data2"), Config: filepath.Join(base, "cfg2"), Runtime: basePaths.Runtime},
	}
	for _, p := range shared {
		overlap := false
		for _, lock := range daemonLockPaths(p) {
			if baseLocks[lock] {
				overlap = true
			}
		}
		if !overlap {
			t.Fatalf("paths %+v share a root but produced no common lock", p)
		}
	}

	distinct := paths.Paths{
		Data:    filepath.Join(base, "data3"),
		Config:  filepath.Join(base, "cfg3"),
		Runtime: filepath.Join(base, "rt3"),
	}
	for _, lock := range daemonLockPaths(distinct) {
		if baseLocks[lock] {
			t.Fatalf("fully distinct paths unexpectedly share lock %s", lock)
		}
	}
}

func TestRunDuplicateDoesNotRotateActiveDaemonLog(t *testing.T) {
	base := t.TempDir()
	t.Setenv("HOME", filepath.Join(base, "user-home"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "xdg-cfg"))
	t.Setenv("PATH", filepath.Join(base, "bin"))
	t.Setenv("KITTEN_META_HOME", filepath.Join(base, "home"))
	t.Setenv("KITTEN_META_CONFIG", filepath.Join(base, "cfg"))
	t.Setenv("KITTEN_META_RUNTIME", filepath.Join(base, "rt"))
	t.Setenv("KITTEN_META_SOCKET", filepath.Join(base, "rt", "control.sock"))
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(base, "xdg-runtime"))

	p := paths.Resolve()
	if err := p.Ensure(); err != nil {
		t.Fatal(err)
	}
	oversized := make([]byte, (2<<20)+64)
	if err := os.WriteFile(p.DaemonLog, oversized, 0o600); err != nil {
		t.Fatal(err)
	}
	lock, err := acquireDaemonLock(p.DaemonLock, p.Socket)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseDaemonLock(lock)

	if err := Run(Options{NoTray: true}); err != nil {
		t.Fatalf("duplicate Run returned %v", err)
	}
	if info, err := os.Stat(p.DaemonLog); err != nil || info.Size() != int64(len(oversized)) {
		t.Fatalf("active daemon log was modified/rotated: stat=(%v, %v)", info, err)
	}
	if _, err := os.Stat(p.DaemonLog + ".1"); !os.IsNotExist(err) {
		t.Fatalf("active daemon log unexpectedly rotated to .1: err=%v", err)
	}
}

func TestRunRejectsHeldLegacyLockFile(t *testing.T) {
	base := t.TempDir()
	rt := filepath.Join(base, "rt")
	sock := filepath.Join(rt, "custom.sock")
	t.Setenv("HOME", filepath.Join(base, "user-home"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "xdg-cfg"))
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(base, "xdg-runtime"))
	t.Setenv("PATH", filepath.Join(base, "bin"))
	t.Setenv("KITTEN_META_HOME", filepath.Join(base, "home"))
	t.Setenv("KITTEN_META_CONFIG", filepath.Join(base, "cfg"))
	t.Setenv("KITTEN_META_RUNTIME", rt)
	t.Setenv("KITTEN_META_SOCKET", sock)

	p := paths.Resolve()
	if err := p.Ensure(); err != nil {
		t.Fatal(err)
	}
	legacyLock := filepath.Join(p.Runtime, "control.sock.daemon.lock")
	f, err := os.OpenFile(legacyLock, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		t.Fatal(err)
	}
	defer func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}()

	err = Run(Options{Socket: sock, NoTray: true})
	if err == nil || !strings.Contains(err.Error(), "旧版本后台实例") {
		t.Fatalf("expected legacy lock conflict error, got %v", err)
	}
}

func TestRunSlowNotificationDoesNotDelaySocketAndDeliversRecoveryToast(t *testing.T) {
	base := t.TempDir()
	binDir := filepath.Join(base, "bin")
	cfgDir := filepath.Join(base, "cfg")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Simulate a stalled desktop notification daemon that blocks for 5s.
	notifyBin := filepath.Join(binDir, "notify-send")
	if err := os.WriteFile(notifyBin, []byte("#!/bin/sh\nsleep 5\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "settings.json"), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "profiles.json"), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}

	sock := filepath.Join(base, "rt", "control.sock")
	t.Setenv("HOME", filepath.Join(base, "user-home"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "xdg-cfg"))
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(base, "xdg-runtime"))
	t.Setenv("XDG_CURRENT_DESKTOP", "KDE")
	t.Setenv("PATH", binDir+":/bin:/usr/bin")
	t.Setenv("KITTEN_META_HOME", filepath.Join(base, "home"))
	t.Setenv("KITTEN_META_CONFIG", cfgDir)
	t.Setenv("KITTEN_META_RUNTIME", filepath.Join(base, "rt"))
	t.Setenv("KITTEN_META_SOCKET", sock)

	start := time.Now()
	errCh := make(chan error, 1)
	go func() {
		errCh <- Run(Options{NoTray: true})
	}()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !ipc.WaitForServer(sock) {
		time.Sleep(15 * time.Millisecond)
	}
	if !ipc.WaitForServer(sock) {
		t.Fatal("daemon socket did not become ready quickly under slow notify-send")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("socket readiness was delayed by notification: %v", elapsed)
	}

	// Connect a TUI RPC client and confirm queued recovery warnings are delivered as warn toasts.
	var mu sync.Mutex
	var warns []string
	client, err := ipc.DialRPC(sock, func(ev ipc.Event) {
		if ev.Type != string(controller.EventToast) {
			return
		}
		var toast controller.Toast
		if json.Unmarshal(ev.Data, &toast) == nil && toast.Level == "warn" {
			mu.Lock()
			warns = append(warns, toast.Text)
			mu.Unlock()
		}
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	waitDone := time.Now().Add(2 * time.Second)
	for time.Now().Before(waitDone) {
		mu.Lock()
		n := len(warns)
		mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	gotWarns := append([]string(nil), warns...)
	mu.Unlock()
	if len(gotWarns) < 2 {
		t.Fatalf("expected 2 queued recovery warn toasts upon TUI attach, got %v", gotWarns)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = ipc.SendCommand(ctx, sock, ipc.CmdQuit, nil)
	if err := <-errCh; err != nil {
		t.Fatalf("daemon returned %v", err)
	}
}

func TestTrayManagerRestartFailureCountsTowardGiveUp(t *testing.T) {
	base := t.TempDir()
	script := filepath.Join(base, "self-removing-tray.sh")
	body := "#!/bin/sh\n/bin/rm -f \"$0\"\nexit 1\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KITTEN_META_TRAY", script)
	t.Setenv("PATH", base)

	p := paths.Paths{
		Logs:    filepath.Join(base, "logs"),
		TrayLog: filepath.Join(base, "logs", "tray.log"),
		Socket:  filepath.Join(base, "control.sock"),
	}
	if err := os.MkdirAll(p.Logs, 0o755); err != nil {
		t.Fatal(err)
	}

	gaveUp := make(chan error, 1)
	tm := &trayManager{
		paths:       p,
		minUptime:   500 * time.Millisecond,
		baseBackoff: 10 * time.Millisecond,
		maxFailures: 3,
		onGiveUp: func(err error) {
			gaveUp <- err
		},
	}
	if err := tm.Start(); err != nil {
		t.Fatal(err)
	}
	defer tm.Stop()

	select {
	case err := <-gaveUp:
		if err == nil {
			t.Fatal("expected giveUp error after restart failures")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("trayManager stalled instead of counting restart failures")
	}
}
