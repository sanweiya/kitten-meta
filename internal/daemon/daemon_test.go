package daemon

import (
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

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
