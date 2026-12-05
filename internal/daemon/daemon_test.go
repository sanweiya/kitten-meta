package daemon

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cx/kitten-meta/internal/ipc"
	"github.com/cx/kitten-meta/internal/paths"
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
			f, err := acquireDaemonLock(lockPath)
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
	f2, err := acquireDaemonLock(lockPath)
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

	p := paths.Resolve()
	if err := p.Ensure(); err != nil {
		t.Fatal(err)
	}
	lock, err := acquireDaemonLock(p.DaemonLock)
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

func TestRunAllowsCustomSocketAlongsideDefaultLock(t *testing.T) {
	base := t.TempDir()
	t.Setenv("KITTEN_META_HOME", filepath.Join(base, "home"))
	t.Setenv("KITTEN_META_CONFIG", filepath.Join(base, "cfg"))
	t.Setenv("KITTEN_META_RUNTIME", filepath.Join(base, "rt"))
	t.Setenv("KITTEN_META_SOCKET", filepath.Join(base, "rt", "control.sock"))
	t.Setenv("XDG_CURRENT_DESKTOP", "KDE")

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

	errChB := make(chan error, 1)
	go func() {
		errChB <- Run(Options{Socket: sockB, NoTray: true})
	}()
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && !ipc.WaitForServer(sockB) {
		time.Sleep(20 * time.Millisecond)
	}
	if !ipc.WaitForServer(sockB) {
		t.Fatal("custom socket daemon blocked by default runtime daemon")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = ipc.SendCommand(ctx, sockA, ipc.CmdQuit, nil)
	_ = ipc.SendCommand(ctx, sockB, ipc.CmdQuit, nil)

	if err := <-errChA; err != nil {
		t.Fatalf("daemon A returned %v", err)
	}
	if err := <-errChB; err != nil {
		t.Fatalf("daemon B returned %v", err)
	}
}

func TestRunDuplicateDoesNotRotateActiveDaemonLog(t *testing.T) {
	base := t.TempDir()
	t.Setenv("KITTEN_META_HOME", filepath.Join(base, "home"))
	t.Setenv("KITTEN_META_CONFIG", filepath.Join(base, "cfg"))
	t.Setenv("KITTEN_META_RUNTIME", filepath.Join(base, "rt"))
	t.Setenv("KITTEN_META_SOCKET", filepath.Join(base, "rt", "control.sock"))

	p := paths.Resolve()
	if err := p.Ensure(); err != nil {
		t.Fatal(err)
	}
	oversized := make([]byte, (2<<20)+64)
	if err := os.WriteFile(p.DaemonLog, oversized, 0o600); err != nil {
		t.Fatal(err)
	}
	lock, err := acquireDaemonLock(p.DaemonLock)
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
